package mcppublic

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"simpleAI/internal/mcpaccess"
)

const (
	codeGrant    = "authorization_code"
	refreshGrant = "refresh_token"
	formLimit    = 64 << 10
	maxClientID  = 4096
)

var grantTypes = []string{codeGrant, refreshGrant}

var errInvalidScope = errors.New("invalid scope")

type clientRegistration struct {
	Redirects []string `json:"redirect_uris"`
	IssuedAt  int64    `json:"issued_at"`
	Nonce     string   `json:"nonce"`
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

func oauthError(w http.ResponseWriter, status int, name string) {
	writeJSON(w, status, map[string]string{"error": name})
}

func (s *Server) protectedResource(w http.ResponseWriter) {
	writeJSON(w, http.StatusOK, map[string]any{
		"resource": s.cfg.resource(), "authorization_servers": []string{s.cfg.origin},
		"scopes_supported": []string{scope}, "bearer_methods_supported": []string{"header"},
	})
}

func (s *Server) authorizationServer(w http.ResponseWriter) {
	origin := s.cfg.origin
	writeJSON(w, http.StatusOK, map[string]any{
		"issuer": origin, "authorization_endpoint": origin + "/authorize", "token_endpoint": origin + "/token",
		"registration_endpoint": origin + "/register", "response_types_supported": []string{"code"},
		"grant_types_supported": grantTypes, "code_challenge_methods_supported": []string{"S256"},
		"token_endpoint_auth_methods_supported": []string{"none"}, "scopes_supported": []string{scope, offlineScope},
		"authorization_response_iss_parameter_supported": true,
	})
}

func (s *Server) clientMAC(payload string) []byte {
	mac := hmac.New(sha256.New, s.grants.key)
	mac.Write([]byte(payload))
	return mac.Sum(nil)
}

func (s *Server) client(id string) *clientRegistration {
	if len(id) > maxClientID {
		return nil
	}
	payload, signature, ok := strings.Cut(id, ".")
	mac, err := base64.RawURLEncoding.Strict().DecodeString(signature)
	if !ok || err != nil || !hmac.Equal(mac, s.clientMAC(payload)) {
		return nil
	}
	data, err := base64.RawURLEncoding.Strict().DecodeString(payload)
	var client clientRegistration
	if err != nil || json.Unmarshal(data, &client) != nil || !s.validRedirects(client.Redirects) {
		return nil
	}
	return &client
}

func (s *Server) validRedirects(redirects []string) bool {
	if len(redirects) == 0 || len(redirects) > 5 {
		return false
	}
	for _, raw := range redirects {
		if s.cfg.redirect(raw) == nil {
			return false
		}
	}
	return true
}

func (s *Server) register(w http.ResponseWriter, r *http.Request) {
	media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || media != "application/json" {
		oauthError(w, http.StatusBadRequest, "invalid_client_metadata")
		return
	}
	data, err := io.ReadAll(r.Body)
	var client clientRegistration
	if err != nil || json.Unmarshal(data, &client) != nil {
		oauthError(w, http.StatusBadRequest, "invalid_client_metadata")
		return
	}
	if !s.validRedirects(client.Redirects) {
		for _, raw := range client.Redirects {
			if s.cfg.redirect(raw) != nil {
				continue
			}
			if u, err := url.Parse(raw); err == nil && u.Host != "" {
				const fieldLimit = 256
				path := u.EscapedPath()
				s.logger.Warn("public MCP registration refused callback",
					"host", u.Host[:min(len(u.Host), fieldLimit)], "path", path[:min(len(path), fieldLimit)])
			}
			break
		}
		oauthError(w, http.StatusBadRequest, "invalid_redirect_uri")
		return
	}
	client.IssuedAt = s.now().Unix()
	client.Nonce = randomSecret()
	data, _ = json.Marshal(client)
	payload := base64.RawURLEncoding.EncodeToString(data)
	id := payload + "." + base64.RawURLEncoding.EncodeToString(s.clientMAC(payload))
	if len(id) > maxClientID {
		oauthError(w, http.StatusBadRequest, "invalid_client_metadata")
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{
		"client_id": id, "client_id_issued_at": client.IssuedAt, "redirect_uris": client.Redirects,
		"token_endpoint_auth_method": "none", "grant_types": grantTypes, "response_types": []string{"code"},
	})
}

func requestForm(r *http.Request) (url.Values, bool) {
	var values url.Values
	if r.Method == http.MethodGet {
		query, err := url.ParseQuery(r.URL.RawQuery)
		if err != nil {
			return nil, false
		}
		values = query
	} else {
		media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if err != nil || media != "application/x-www-form-urlencoded" || r.ParseForm() != nil || r.URL.RawQuery != "" {
			return nil, false
		}
		values = r.PostForm
	}
	for _, v := range values {
		if len(v) != 1 {
			return nil, false
		}
	}
	return values, true
}

func (s *Server) validResource(v url.Values) bool {
	return !v.Has("resource") || v.Get("resource") == s.cfg.resource() || v.Get("resource") == s.cfg.resource()+"/"
}

// An omitted scope selects the default on authorization and the grant's
// existing scopes on refresh. An explicit scope must include MCP access.
func requestedScope(v url.Values) (string, error) {
	if !v.Has("scope") {
		return "", nil
	}
	var mcp, offline bool
	for _, name := range strings.Split(v.Get("scope"), " ") {
		switch name {
		case scope:
			mcp = true
		case offlineScope:
			offline = true
		default:
			return "", errInvalidScope
		}
	}
	if !mcp {
		return "", errInvalidScope
	}
	if offline {
		return scope + " " + offlineScope, nil
	}
	return scope, nil
}

func tokenScope(granted, requested string) (string, error) {
	if requested == "" || requested == granted {
		return granted, nil
	}
	if requested == scope {
		return scope, nil
	}
	return "", errInvalidScope
}

var authorizationFields = []string{"client_id", "redirect_uri", "response_type", "code_challenge", "code_challenge_method", "state", "scope", "resource"}

func (s *Server) authorize(w http.ResponseWriter, r *http.Request) {
	v, ok := requestForm(r)
	redirect := s.cfg.redirect(v.Get("redirect_uri"))
	client := s.client(v.Get("client_id"))
	if !ok || redirect == nil || client == nil || !slices.Contains(client.Redirects, v.Get("redirect_uri")) {
		showLogin(w, http.StatusBadRequest, loginPage{Error: "Ссылка для входа недействительна. Начни подключение заново."})
		return
	}
	challenge, err := base64.RawURLEncoding.Strict().DecodeString(v.Get("code_challenge"))
	authorizedScope, scopeErr := requestedScope(v)
	switch {
	case v.Get("response_type") != "code":
		s.returnToClient(w, r, redirect, v, "error", "unsupported_response_type")
		return
	case v.Get("code_challenge_method") != "S256" || err != nil || len(challenge) != sha256.Size || len(v.Get("state")) > 2048:
		s.returnToClient(w, r, redirect, v, "error", "invalid_request")
		return
	case !s.validResource(v):
		s.returnToClient(w, r, redirect, v, "error", "invalid_target")
		return
	case scopeErr != nil:
		s.returnToClient(w, r, redirect, v, "error", "invalid_scope")
		return
	}
	if authorizedScope == "" {
		authorizedScope = scope
	}
	page := loginPage{Receiver: redirect.Host + redirect.EscapedPath(), RedirectOrigin: redirect.Scheme + "://" + redirect.Host}
	for _, name := range authorizationFields {
		if v.Has(name) {
			page.Fields = append(page.Fields, loginField{Name: name, Value: v.Get(name)})
		}
	}
	if r.Method == http.MethodGet {
		showLogin(w, http.StatusOK, page)
		return
	}
	person, status := s.checkLogin(r.RemoteAddr, v.Get("login"), v.Get("password"))
	switch status {
	case http.StatusOK:
		code, ok := s.grants.newCode(authCode{
			UserID: person.ID, ClientID: v.Get("client_id"), RedirectURI: v.Get("redirect_uri"), Challenge: v.Get("code_challenge"),
			Resource: s.cfg.resource(), Scope: authorizedScope,
		}, s.now())
		if ok {
			s.returnToClient(w, r, redirect, v, "code", code)
			return
		}
		status = http.StatusServiceUnavailable
		fallthrough
	case http.StatusServiceUnavailable:
		page.Error = "Вход временно недоступен. Попробуй ещё раз чуть позже."
	case http.StatusTooManyRequests:
		w.Header().Set("Retry-After", "900")
		page.Error = "Слишком много попыток входа. Попробуй снова через 15 минут."
	case http.StatusUnauthorized:
		page.Error = "Неверный логин или пароль."
	}
	showLogin(w, status, page)
}

func (s *Server) returnToClient(w http.ResponseWriter, r *http.Request, redirect *url.URL, v url.Values, name, value string) {
	query := redirect.Query()
	query.Set(name, value)
	query.Set("iss", s.cfg.origin)
	if v.Has("state") {
		query.Set("state", v.Get("state"))
	}
	redirect.RawQuery = query.Encode()
	http.Redirect(w, r, redirect.String(), http.StatusSeeOther)
}

func (s *Server) token(w http.ResponseWriter, r *http.Request) {
	v, ok := requestForm(r)
	if !ok || v.Get("grant_type") == "" || r.Header.Get("Authorization") != "" || v.Has("client_secret") {
		oauthError(w, http.StatusBadRequest, "invalid_request")
		return
	}
	clientID := v.Get("client_id")
	if s.client(clientID) == nil {
		oauthError(w, http.StatusBadRequest, "invalid_client")
		return
	}
	if !s.validResource(v) {
		oauthError(w, http.StatusBadRequest, "invalid_target")
		return
	}
	requested, scopeErr := requestedScope(v)
	if scopeErr != nil {
		oauthError(w, http.StatusBadRequest, "invalid_scope")
		return
	}
	var pair tokenPair
	var err error
	switch v.Get("grant_type") {
	case codeGrant:
		pair, err = s.grants.redeem(v.Get("code"), clientID, v.Get("redirect_uri"), v.Get("code_verifier"), s.cfg.resource(), requested, s.now(), s.active)
	case refreshGrant:
		pair, err = s.grants.refresh(v.Get("refresh_token"), clientID, s.cfg.resource(), requested, s.now(), s.active)
	default:
		oauthError(w, http.StatusBadRequest, "unsupported_grant_type")
		return
	}
	switch {
	case errors.Is(err, errInvalidScope):
		oauthError(w, http.StatusBadRequest, "invalid_scope")
	case errors.Is(err, errInvalidGrant):
		oauthError(w, http.StatusBadRequest, "invalid_grant")
	case err != nil:
		s.logger.Error("public MCP token state unavailable")
		oauthError(w, http.StatusInternalServerError, "server_error")
	default:
		writeJSON(w, http.StatusOK, pair)
	}
}

func (s *Server) checkLogin(peer, login, password string) (mcpaccess.Person, int) {
	select {
	case s.hashSlots <- struct{}{}:
		defer func() { <-s.hashSlots }()
	default:
		return mcpaccess.Person{}, http.StatusServiceUnavailable
	}
	people, err := s.people.List()
	if err != nil {
		return mcpaccess.Person{}, http.StatusServiceUnavailable
	}
	login = mcpaccess.NormalizeLogin(login)
	var person mcpaccess.Person
	for _, p := range people {
		if p.Login == login {
			person = p
		}
	}
	finish := s.guesses.reserve(peer, login, s.now())
	if finish == nil {
		return mcpaccess.Person{}, http.StatusTooManyRequests
	}
	matched := person.Matches(password)
	finish(matched)
	if !matched {
		return mcpaccess.Person{}, http.StatusUnauthorized
	}
	return person, http.StatusOK
}
