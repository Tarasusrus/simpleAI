package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/pbkdf2"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"simpleAI/internal/plugin"
)

const (
	publicOrigin    = "https://mcp.example.test"
	chatGPTCallback = "https://chatgpt.com/connector_platform_oauth_redirect"
	fixtureToolID   = "fixture_lookup"
	fixtureData     = "fixture-shared-budget:"
	ownerPassword   = "quad-7trf-2gnx-xdmc"
	wifePassword    = "tzyw-h9dq-prux-9xht"
	pkceVerifier    = "test-verifier-0123456789-abcdefghijklmnopqrstuvwxyz"
	listTools       = `{"jsonrpc":"2.0","id":2,"method":"tools/list"}`
	initializeMCP   = `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"fixture","version":"1"}}}`
)

// Run only the app's MCP entry in a fresh process, without the database and bot.
// The overlay keeps the fixture out of the normal build and lets existing tests
// run while the entry point is still missing.
var publicFixtureBuildDir string

func TestMain(m *testing.M) {
	code := m.Run()
	if publicFixtureBuildDir != "" {
		_ = os.RemoveAll(publicFixtureBuildDir)
	}
	os.Exit(code)
}

var buildPublicFixture = sync.OnceValues(func() (string, error) {
	cwd, err := os.Getwd()
	if err != nil {
		return "", err
	}
	dir, err := os.MkdirTemp("", "simpleai-mcp-test-")
	if err != nil {
		return "", err
	}
	publicFixtureBuildDir = dir
	binary := filepath.Join(dir, "mcp.test")
	overlay := filepath.Join(dir, "overlay.json")
	data, err := json.Marshal(map[string]map[string]string{"Replace": {
		filepath.Join(cwd, "mcp_public_fixture_test.go"): filepath.Join(cwd, "testdata", "mcp_public_fixture.go"),
	}})
	if err != nil {
		return "", err
	}
	if err := os.WriteFile(overlay, data, 0600); err != nil {
		return "", err
	}
	cmd := exec.Command("go", "test", "-vet=off", "-c", "-overlay", overlay, "-o", binary, ".")
	if out, err := cmd.CombinedOutput(); err != nil {
		return "", fmt.Errorf("building app MCP fixture: %w\n%s", err, out)
	}
	return binary, nil
})

type fixtureSkill struct{}

func (fixtureSkill) Manifest() plugin.Manifest {
	return plugin.Manifest{ID: fixtureToolID, Description: "Read fixture data"}
}

func (fixtureSkill) Run(_ context.Context, input string) (string, error) {
	return fixtureData + input, nil
}

func fixtureRegistry(t *testing.T) *plugin.Registry {
	t.Helper()
	registry := plugin.NewRegistry()
	if err := registry.Register(fixtureSkill{}); err != nil {
		t.Fatal(err)
	}
	return registry
}

type publicEntry struct {
	base   string
	client *http.Client
}

type fixtureProcess struct {
	entry   publicEntry
	cmd     *exec.Cmd
	logPath string
	done    chan struct{}
	err     error
}

func fixtureSettings(t *testing.T) map[string]string {
	t.Helper()
	dir := t.TempDir()
	writeFixtureUsers(t, dir, true)
	return map[string]string{
		"MCP_PUBLIC_ENABLED": "true", "MCP_PUBLIC_URL": publicOrigin,
		"MCP_PUBLIC_DIR": dir, "MCP_PUBLIC_ADDR": freeLoopback(t),
		"MCP_PUBLIC_REDIRECT_URIS": "", "MCP_ADDR": "",
	}
}

func freeLoopback(t *testing.T) string {
	t.Helper()
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	return listener.Addr().String()
}

func writeFixtureUsers(t *testing.T, dir string, includeWife bool) {
	t.Helper()
	users := []map[string]string{}
	for login, password := range map[string]string{"owner": ownerPassword, "wife": wifePassword} {
		if login == "wife" && !includeWife {
			continue
		}
		salt := []byte("fixture-salt-for-" + login)
		normalized := strings.ReplaceAll(password, "-", "")
		key, err := pbkdf2.Key(sha256.New, normalized, salt, 600000, 32)
		if err != nil {
			t.Fatal(err)
		}
		hash := fmt.Sprintf("pbkdf2-sha256:600000:%s:%s", hex.EncodeToString(salt), hex.EncodeToString(key))
		users = append(users, map[string]string{
			"id":    map[string]string{"owner": "7ca4cf94-6a85-4aa8-9bda-a2eccc02730f", "wife": "d04e318a-048d-4ba3-b677-31a3f2078255"}[login],
			"login": login, "password_hash": hash, "created_at": time.Now().UTC().Format(time.RFC3339),
		})
	}
	body, err := json.Marshal(users)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "users.json")
	if err := os.WriteFile(path+".tmp", body, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(path+".tmp", path); err != nil {
		t.Fatal(err)
	}
}

func launchPublicFixture(t *testing.T, settings map[string]string) *fixtureProcess {
	t.Helper()
	binary, err := buildPublicFixture()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(binary, "-test.run=^TestServePublicMCPFixture$")
	for _, value := range os.Environ() {
		name, _, _ := strings.Cut(value, "=")
		if _, overridden := settings[name]; !overridden {
			cmd.Env = append(cmd.Env, value)
		}
	}
	for name, value := range settings {
		cmd.Env = append(cmd.Env, name+"="+value)
	}
	log, err := os.CreateTemp(t.TempDir(), "app-")
	if err != nil {
		t.Fatal(err)
	}
	defer log.Close()
	cmd.Stdout, cmd.Stderr = log, log
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	p := &fixtureProcess{
		entry: publicEntry{base: "http://" + settings["MCP_PUBLIC_ADDR"], client: &http.Client{
			Timeout:       3 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		}},
		cmd: cmd, logPath: log.Name(), done: make(chan struct{}),
	}
	go func() { p.err = cmd.Wait(); close(p.done) }()
	t.Cleanup(func() { p.stop(t) })
	return p
}

func (p *fixtureProcess) stop(t *testing.T) {
	t.Helper()
	select {
	case <-p.done:
		return
	default:
	}
	_ = p.cmd.Process.Signal(os.Interrupt)
	select {
	case <-p.done:
	case <-time.After(6 * time.Second):
		_ = p.cmd.Process.Kill()
		<-p.done
		t.Error("public MCP fixture did not stop on cancellation")
	}
}

func (p *fixtureProcess) start(t *testing.T) publicEntry {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); {
		select {
		case <-p.done:
			t.Fatalf("public MCP entry stopped before listening: %v", p.err)
		default:
		}
		res, err := p.entry.client.Get(p.entry.base + "/.well-known/oauth-protected-resource/mcp")
		if err == nil {
			res.Body.Close()
			return p.entry
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("public MCP entry did not listen")
	return publicEntry{}
}

type wireReply struct {
	status int
	header http.Header
	body   []byte
}

func (e publicEntry) request(t *testing.T, method, target, contentType, payload, bearer string) wireReply {
	t.Helper()
	if strings.HasPrefix(target, publicOrigin+"/") {
		target = strings.TrimPrefix(target, publicOrigin)
	}
	if !strings.HasPrefix(target, "/") {
		t.Fatal("unexpected endpoint outside test origin")
	}
	req, err := http.NewRequest(method, e.base+target, strings.NewReader(payload))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Accept", "application/json, text/event-stream")
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	res, err := e.client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	body, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	return wireReply{res.StatusCode, res.Header, body}
}

func (r wireReply) want(t *testing.T, status int) {
	t.Helper()
	if r.status != status {
		t.Fatalf("HTTP status = %d, want %d", r.status, status)
	}
}

func (r wireReply) decode(t *testing.T, target any) {
	t.Helper()
	if err := json.Unmarshal(r.body, target); err != nil {
		t.Fatalf("invalid response JSON: %v", err)
	}
}

func (e publicEntry) mcp(t *testing.T, method, route, message, token string) wireReply {
	t.Helper()
	return e.request(t, method, route, "application/json", message, token)
}

func (e publicEntry) postForm(t *testing.T, route string, form url.Values) wireReply {
	t.Helper()
	return e.request(t, http.MethodPost, route, "application/x-www-form-urlencoded", form.Encode(), "")
}

type oauthEndpoints struct {
	Issuer        string   `json:"issuer"`
	Authorization string   `json:"authorization_endpoint"`
	Token         string   `json:"token_endpoint"`
	Registration  string   `json:"registration_endpoint"`
	PKCE          []string `json:"code_challenge_methods_supported"`
}

func (e publicEntry) discover(t *testing.T) oauthEndpoints {
	t.Helper()
	resource := e.request(t, http.MethodGet, "/.well-known/oauth-protected-resource/mcp", "", "", "")
	resource.want(t, 200)
	var meta struct {
		Resource string   `json:"resource"`
		Servers  []string `json:"authorization_servers"`
	}
	resource.decode(t, &meta)
	if meta.Resource != publicOrigin+"/mcp" || len(meta.Servers) != 1 || meta.Servers[0] != publicOrigin {
		t.Fatal("discovery did not advertise the configured HTTPS resource and issuer")
	}
	r := e.request(t, http.MethodGet, meta.Servers[0]+"/.well-known/oauth-authorization-server", "", "", "")
	r.want(t, 200)
	var endpoints oauthEndpoints
	r.decode(t, &endpoints)
	if endpoints.Issuer != publicOrigin || len(endpoints.PKCE) != 1 || endpoints.PKCE[0] != "S256" {
		t.Fatal("authorization metadata did not advertise the configured issuer and S256")
	}
	return endpoints
}

func (e publicEntry) register(t *testing.T, endpoint, callback string) string {
	t.Helper()
	payload, err := json.Marshal(map[string]any{"redirect_uris": []string{callback}, "token_endpoint_auth_method": "none"})
	if err != nil {
		t.Fatal(err)
	}
	r := e.request(t, http.MethodPost, endpoint, "application/json", string(payload), "")
	r.want(t, 201)
	var registration struct {
		ID         string `json:"client_id"`
		Secret     string `json:"client_secret"`
		AuthMethod string `json:"token_endpoint_auth_method"`
	}
	r.decode(t, &registration)
	if registration.ID == "" || registration.Secret != "" || registration.AuthMethod != "none" {
		t.Fatal("registration did not create an OAuth public client")
	}
	return registration.ID
}

func authorizeForm(clientID, callback string) url.Values {
	challenge := sha256.Sum256([]byte(pkceVerifier))
	return url.Values{
		"client_id": {clientID}, "redirect_uri": {callback}, "response_type": {"code"},
		"code_challenge_method": {"S256"}, "code_challenge": {base64.RawURLEncoding.EncodeToString(challenge[:])},
		"state": {"client-csrf-state"}, "scope": {"simpleai"}, "resource": {publicOrigin + "/mcp"},
	}
}

func (e publicEntry) login(t *testing.T, endpoint, clientID, login, password string) string {
	t.Helper()
	form := authorizeForm(clientID, chatGPTCallback)
	form.Set("login", login)
	form.Set("password", password)
	r := e.postForm(t, endpoint, form)
	r.want(t, 303)
	location, err := url.Parse(r.header.Get("Location"))
	if err != nil {
		t.Fatal("unparseable authorization redirect")
	}
	query := location.Query()
	location.RawQuery = ""
	if location.String() != chatGPTCallback || query.Get("state") != form.Get("state") || query.Get("code") == "" {
		t.Fatal("authorization redirect did not return a code and state to the registered callback")
	}
	return query.Get("code")
}

func exchangeForm(id, code, verifier string) url.Values {
	return url.Values{
		"grant_type": {"authorization_code"}, "client_id": {id}, "code": {code},
		"redirect_uri": {chatGPTCallback}, "code_verifier": {verifier}, "resource": {publicOrigin + "/mcp"},
	}
}

func refreshForm(id, refresh string) url.Values {
	return url.Values{"grant_type": {"refresh_token"}, "client_id": {id}, "refresh_token": {refresh}, "resource": {publicOrigin + "/mcp"}}
}

type tokenPair struct {
	Access  string `json:"access_token"`
	Refresh string `json:"refresh_token"`
	Type    string `json:"token_type"`
	Expires int    `json:"expires_in"`
}

func (r wireReply) tokens(t *testing.T) tokenPair {
	t.Helper()
	r.want(t, 200)
	var pair tokenPair
	r.decode(t, &pair)
	if pair.Access == "" || pair.Refresh == "" || !strings.EqualFold(pair.Type, "Bearer") || pair.Expires <= 0 ||
		!strings.Contains(r.header.Get("Cache-Control"), "no-store") {
		t.Fatal("token response did not provide an expiring bearer token and a refresh token with no-store")
	}
	return pair
}

func (r wireReply) unauthorized(t *testing.T, invalid bool) {
	t.Helper()
	r.want(t, 401)
	auth := r.header.Get("WWW-Authenticate")
	if !strings.HasPrefix(auth, "Bearer ") || !strings.Contains(auth, `resource_metadata="`+publicOrigin+`/.well-known/oauth-protected-resource/mcp"`) ||
		strings.Contains(auth, `error="invalid_token"`) != invalid {
		t.Error("missing or incorrect bearer challenge")
	}
	if bytes.Contains(r.body, []byte(fixtureToolID)) || bytes.Contains(r.body, []byte(fixtureData)) || bytes.Contains(r.body, []byte(`"result"`)) {
		t.Error("unauthenticated response disclosed MCP content")
	}
}

func (r wireReply) mcpResult(t *testing.T, expected string) {
	t.Helper()
	r.want(t, 200)
	var message struct {
		Result json.RawMessage `json:"result"`
	}
	r.decode(t, &message)
	if !bytes.Contains(message.Result, []byte(expected)) {
		t.Errorf("MCP result did not contain %q", expected)
	}
}

func TestPublicMCPGuardsLoopback(t *testing.T) {
	e := launchPublicFixture(t, fixtureSettings(t)).start(t)
	for _, method := range []string{http.MethodPost, http.MethodGet, http.MethodDelete} {
		e.mcp(t, method, "/mcp", listTools, "").unauthorized(t, false)
	}
	e.mcp(t, http.MethodPost, "/mcp", listTools, "unknown-bearer").unauthorized(t, true)
	e.request(t, http.MethodGet, "/sse", "", "", "").want(t, 404)
}

func TestPublicMCPOAuthToolAndRefresh(t *testing.T) {
	settings := fixtureSettings(t)
	p := launchPublicFixture(t, settings)
	e := p.start(t)
	endpoints := e.discover(t)
	id := e.register(t, endpoints.Registration, chatGPTCallback)
	e.mcp(t, http.MethodPost, "/mcp", listTools, id).unauthorized(t, true)
	page := e.request(t, http.MethodGet, endpoints.Authorization+"?"+authorizeForm(id, chatGPTCallback).Encode(), "", "", "")
	page.want(t, 200)
	html := strings.ToLower(string(page.body))
	for _, hint := range []string{"lang=\"ru\"", "viewport", "current-password", "username"} {
		if !strings.Contains(html, hint) {
			t.Errorf("login page missing %q", hint)
		}
	}
	code := e.login(t, endpoints.Authorization, id, "owner", ownerPassword)
	first := e.postForm(t, endpoints.Token, exchangeForm(id, code, pkceVerifier)).tokens(t)
	e.mcp(t, http.MethodPost, "/mcp?access_token="+url.QueryEscape(first.Access), listTools, "").unauthorized(t, false)
	e.mcp(t, http.MethodPost, "/mcp", initializeMCP, first.Access).mcpResult(t, "protocolVersion")
	e.mcp(t, http.MethodPost, "/mcp", listTools, first.Access).mcpResult(t, fixtureToolID)
	call := `{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"fixture_lookup","arguments":{"input":"request-42"}}}`
	e.mcp(t, http.MethodPost, "/mcp", call, first.Access).mcpResult(t, fixtureData+"request-42")
	second := e.postForm(t, endpoints.Token, refreshForm(id, first.Refresh)).tokens(t)
	if second.Refresh == first.Refresh || second.Access == first.Access {
		t.Error("refresh did not rotate the token pair")
	}
	e.mcp(t, http.MethodPost, "/mcp", listTools, second.Access).mcpResult(t, fixtureToolID)
	p.stop(t)
	for _, path := range []string{p.logPath, filepath.Join(settings["MCP_PUBLIC_DIR"], "state.json"), filepath.Join(settings["MCP_PUBLIC_DIR"], "users.json")} {
		content, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		for name, value := range map[string]string{
			"password": ownerPassword, "normalized password": strings.ReplaceAll(ownerPassword, "-", ""),
			"authorization code": code, "PKCE verifier": pkceVerifier, "access token": first.Access,
			"refresh token": first.Refresh, "rotated access token": second.Access, "rotated refresh token": second.Refresh,
		} {
			if bytes.Contains(content, []byte(value)) {
				t.Errorf("%s contains a plaintext %s", filepath.Base(path), name)
			}
		}
	}
}

func TestPublicMCPRejectsOAuthMisuse(t *testing.T) {
	e := launchPublicFixture(t, fixtureSettings(t)).start(t)
	endpoints := e.discover(t)
	id := e.register(t, endpoints.Registration, chatGPTCallback)
	t.Run("unregistered callback", func(t *testing.T) {
		// This callback is allowed for registration, but is outside this client's registration.
		form := authorizeForm(id, "http://127.0.0.1:56565/callback")
		get := e.request(t, http.MethodGet, endpoints.Authorization+"?"+form.Encode(), "", "", "")
		get.want(t, 400)
		form.Set("login", "owner")
		form.Set("password", ownerPassword)
		post := e.postForm(t, endpoints.Authorization, form)
		post.want(t, 400)
		if get.header.Get("Location") != "" || post.header.Get("Location") != "" {
			t.Error("unregistered callback received an authorization redirect")
		}
	})
	t.Run("PKCE and replay", func(t *testing.T) {
		plain := authorizeForm(id, chatGPTCallback)
		plain.Set("code_challenge_method", "plain")
		plain.Set("code_challenge", pkceVerifier)
		plain.Set("login", "owner")
		plain.Set("password", ownerPassword)
		r := e.postForm(t, endpoints.Authorization, plain)
		redirect, err := url.Parse(r.header.Get("Location"))
		if err != nil || redirect.Query().Get("code") != "" || (r.status < 400 && redirect.Query().Get("error") == "") {
			t.Error("authorization accepted the plain PKCE method")
		}
		code := e.login(t, endpoints.Authorization, id, "owner", ownerPassword)
		e.postForm(t, endpoints.Token, exchangeForm(id, code, pkceVerifier+"wrong")).want(t, 400)
		code = e.login(t, endpoints.Authorization, id, "owner", ownerPassword)
		form := exchangeForm(id, code, pkceVerifier)
		e.postForm(t, endpoints.Token, form).tokens(t)
		e.postForm(t, endpoints.Token, form).want(t, 400)
	})
	t.Run("wrong credentials and guess limit", func(t *testing.T) {
		form := authorizeForm(id, chatGPTCallback)
		form.Set("login", "third-person")
		form.Set("password", ownerPassword)
		wrong := e.postForm(t, endpoints.Authorization, form)
		wrong.want(t, 401)
		form.Set("login", "wife")
		form.Set("password", ownerPassword)
		for i := 0; i < 5; i++ {
			r := e.postForm(t, endpoints.Authorization, form)
			r.want(t, 401)
			if r.header.Get("Location") != "" {
				t.Error("failed login was redirected to the client")
			}
		}
		form.Set("password", wifePassword)
		e.postForm(t, endpoints.Authorization, form).want(t, 429)
	})
}

func TestPublicMCPRestartAndRevocation(t *testing.T) {
	settings := fixtureSettings(t)
	p := launchPublicFixture(t, settings)
	e := p.start(t)
	endpoints := e.discover(t)
	id := e.register(t, endpoints.Registration, chatGPTCallback)
	ownerCode := e.login(t, endpoints.Authorization, id, "owner", ownerPassword)
	owner := e.postForm(t, endpoints.Token, exchangeForm(id, ownerCode, pkceVerifier)).tokens(t)
	wifeCode := e.login(t, endpoints.Authorization, id, "wife", wifePassword)
	wife := e.postForm(t, endpoints.Token, exchangeForm(id, wifeCode, pkceVerifier)).tokens(t)
	e.mcp(t, http.MethodPost, "/mcp", listTools, wife.Access).mcpResult(t, fixtureToolID)
	p.stop(t)
	p = launchPublicFixture(t, settings)
	e = p.start(t)
	e.mcp(t, http.MethodPost, "/mcp", listTools, wife.Access).mcpResult(t, fixtureToolID)
	owner = e.postForm(t, endpoints.Token, refreshForm(id, owner.Refresh)).tokens(t)
	writeFixtureUsers(t, settings["MCP_PUBLIC_DIR"], false)
	e.mcp(t, http.MethodPost, "/mcp", listTools, wife.Access).unauthorized(t, true)
	e.postForm(t, endpoints.Token, refreshForm(id, wife.Refresh)).want(t, 400)
	e.mcp(t, http.MethodPost, "/mcp", listTools, owner.Access).mcpResult(t, fixtureToolID)
}

func TestPublicMCPRejectsExpiredToken(t *testing.T) {
	settings := fixtureSettings(t)
	p := launchPublicFixture(t, settings)
	e := p.start(t)
	endpoints := e.discover(t)
	id := e.register(t, endpoints.Registration, chatGPTCallback)
	code := e.login(t, endpoints.Authorization, id, "owner", ownerPassword)
	pair := e.postForm(t, endpoints.Token, exchangeForm(id, code, pkceVerifier)).tokens(t)
	e.mcp(t, http.MethodPost, "/mcp", listTools, pair.Access).mcpResult(t, fixtureToolID)
	p.stop(t)

	// Age the persisted tokens without sleeping for their full lifetime.
	path := filepath.Join(settings["MCP_PUBLIC_DIR"], "state.json")
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var state map[string]json.RawMessage
	if err := json.Unmarshal(body, &state); err != nil {
		t.Fatal(err)
	}
	var tokens []map[string]json.RawMessage
	if err := json.Unmarshal(state["tokens"], &tokens); err != nil {
		t.Fatal(err)
	}
	if len(tokens) < 2 {
		t.Fatal("persisted state is missing token entries")
	}
	past, err := json.Marshal(time.Now().Add(-time.Hour).UTC())
	if err != nil {
		t.Fatal(err)
	}
	for _, token := range tokens {
		token["expires_at"] = past
	}
	state["tokens"], err = json.Marshal(tokens)
	if err != nil {
		t.Fatal(err)
	}
	body, err = json.Marshal(state)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, body, 0600); err != nil {
		t.Fatal(err)
	}
	e = launchPublicFixture(t, settings).start(t)
	e.mcp(t, http.MethodPost, "/mcp", listTools, pair.Access).unauthorized(t, true)
	e.postForm(t, endpoints.Token, refreshForm(id, pair.Refresh)).want(t, 400)
}

func TestPublicMCPStaysClosed(t *testing.T) {
	for _, tc := range []struct{ name, key, value string }{
		{"disabled by default", "MCP_PUBLIC_ENABLED", ""},
		{"missing origin", "MCP_PUBLIC_URL", ""},
		{"insecure origin", "MCP_PUBLIC_URL", "http://mcp.example.test"},
		{"non-loopback listener", "MCP_PUBLIC_ADDR", "0.0.0.0:0"},
		{"missing people store", "MCP_PUBLIC_DIR", "missing-people-store"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			settings := fixtureSettings(t)
			settings[tc.key] = tc.value
			if tc.name == "non-loopback listener" {
				_, port, err := net.SplitHostPort(freeLoopback(t))
				if err != nil {
					t.Fatal(err)
				}
				settings[tc.key] = "0.0.0.0:" + port
			}
			if tc.name == "missing people store" {
				settings[tc.key] = t.TempDir()
			}
			p := launchPublicFixture(t, settings)
			select {
			case <-p.done:
				if tc.name == "disabled by default" && p.err != nil {
					t.Errorf("disabled entry reported an error: %v", p.err)
				}
			case <-time.After(time.Second):
				t.Error("public MCP runner did not return with the listener closed")
			}
			err := tcpConnectionError(settings["MCP_PUBLIC_ADDR"])
			if err == nil {
				t.Error("public MCP accepted a TCP connection with disabled or invalid configuration")
			}
		})
	}
}

func tcpConnectionError(addr string) error {
	_, port, err := net.SplitHostPort(addr)
	if err != nil {
		return err
	}
	conn, err := net.DialTimeout("tcp4", "127.0.0.1:"+port, 100*time.Millisecond)
	if err == nil {
		conn.Close()
	}
	return err
}

func TestLegacyMCPStillListsToolsWithoutLogin(t *testing.T) {
	addr := freeLoopback(t)
	t.Setenv("MCP_ADDR", addr)
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	done := make(chan error, 1)
	registry := fixtureRegistry(t)
	go func() { done <- runMCP(ctx, slog.New(slog.NewTextHandler(io.Discard, nil)), registry) }()
	defer func() {
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Error(err)
			}
		case <-time.After(6 * time.Second):
			t.Error("legacy MCP did not shut down")
		}
	}()
	for tcpConnectionError(addr) != nil && ctx.Err() == nil {
		time.Sleep(15 * time.Millisecond)
	}
	base := "http://" + addr
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/sse", nil)
	if err != nil {
		t.Fatal(err)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != 200 || !strings.HasPrefix(res.Header.Get("Content-Type"), "text/event-stream") {
		t.Fatalf("legacy SSE without token returned %d", res.StatusCode)
	}
	sse := bufio.NewScanner(res.Body)
	endpoint := legacySSEData(t, sse, "endpoint")
	uri, err := url.Parse(endpoint)
	if err != nil {
		t.Fatal(err)
	}
	uri.Scheme, uri.Host = "http", addr
	for _, message := range []string{initializeMCP, listTools} {
		post, err := http.NewRequestWithContext(ctx, http.MethodPost, uri.String(), strings.NewReader(message))
		if err != nil {
			t.Fatal(err)
		}
		post.Header.Set("Content-Type", "application/json")
		response, err := http.DefaultClient.Do(post)
		if err != nil {
			t.Fatal(err)
		}
		response.Body.Close()
		if response.StatusCode != 202 {
			t.Fatalf("legacy MCP message returned %d", response.StatusCode)
		}
		data := legacySSEData(t, sse, "message")
		if message == listTools && !strings.Contains(data, fixtureToolID) {
			t.Error("legacy MCP did not list its registered fixture tool")
		}
	}
}

func legacySSEData(t *testing.T, sse *bufio.Scanner, event string) string {
	t.Helper()
	for sse.Scan() {
		if sse.Text() == "event: "+event && sse.Scan() {
			if data, ok := strings.CutPrefix(sse.Text(), "data: "); ok {
				return data
			}
		}
	}
	t.Fatalf("legacy SSE stream did not emit %s: %v", event, sse.Err())
	return ""
}

func TestPublicMCPInstructionsLinkedFromReadme(t *testing.T) {
	root := filepath.Join("..", "..")
	readme, err := os.ReadFile(filepath.Join(root, "README.md"))
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"mcp-connect.md", "mcp-public-setup.md"} {
		t.Run(name, func(t *testing.T) {
			path := "docs/" + name
			body, err := os.ReadFile(filepath.Join(root, path))
			if err != nil {
				t.Fatal(err)
			}
			if !strings.ContainsAny(string(body), "абвгдежзийклмнопрстуфхцчшщъыьэюя") || !bytes.Contains(body, []byte("mcp.example.ts.net")) {
				t.Error("guide is missing Russian text or the documented public hostname")
			}
			if !bytes.Contains(readme, []byte("]("+path+")")) {
				t.Error("README does not link directly to the guide")
			}
		})
	}
}
