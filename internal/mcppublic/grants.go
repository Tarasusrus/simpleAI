package mcppublic

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sync"
	"time"

	"simpleAI/internal/mcpaccess"
)

const (
	accessLifetime  = time.Hour
	refreshLifetime = 90 * 24 * time.Hour
	codeLifetime    = time.Minute
	stateFile       = "state.json"
	stateLimit      = 8 << 20
)

var (
	verifierPattern = regexp.MustCompile(`^[A-Za-z0-9._~-]{43,128}$`)
	errInvalidGrant = errors.New("invalid grant")
)

type grant struct {
	ID        string    `json:"id"`
	UserID    string    `json:"user_id"`
	ClientID  string    `json:"client_id"`
	Resource  string    `json:"resource"`
	Scope     string    `json:"scope"`
	CreatedAt time.Time `json:"created_at"`
}

type tokenRecord struct {
	Hash       string     `json:"sha256"`
	Kind       string     `json:"kind"`
	GrantID    string     `json:"grant_id"`
	ExpiresAt  time.Time  `json:"expires_at"`
	ReplacedAt *time.Time `json:"replaced_at,omitempty"`
}

type tokenPair struct {
	Access    string `json:"access_token"`
	Refresh   string `json:"refresh_token"`
	Type      string `json:"token_type"`
	ExpiresIn int    `json:"expires_in"`
	Scope     string `json:"scope"`
}

type diskState struct {
	Version    int           `json:"version"`
	SigningKey []byte        `json:"signing_key"`
	Grants     []grant       `json:"grants"`
	Tokens     []tokenRecord `json:"tokens"`
}

type authCode struct {
	UserID, ClientID, RedirectURI, Challenge string
	Resource, Scope                          string
	ExpiresAt                                time.Time
}

type grants struct {
	mu    sync.Mutex
	dir   string
	key   []byte
	state diskState
	codes map[string]authCode
}

func openGrants(dir string) (*grants, error) {
	g := &grants{dir: dir, codes: make(map[string]authCode)}
	err := mcpaccess.ReadJSON(filepath.Join(dir, stateFile), stateLimit, &g.state)
	switch {
	case errors.Is(err, os.ErrNotExist):
		g.state = diskState{Version: 1, SigningKey: make([]byte, 32)}
		rand.Read(g.state.SigningKey)
	case err != nil || !g.state.valid():
		return nil, errors.New("cannot load public MCP state")
	}
	g.key = g.state.SigningKey
	// Verify the state can be replaced before opening the listener.
	if err := g.save(g.state, time.Now()); err != nil {
		return nil, err
	}
	return g, nil
}

func (s diskState) valid() bool {
	if s.Version != 1 || len(s.SigningKey) != 32 {
		return false
	}
	ids, hashes := make(map[string]bool), make(map[string]bool)
	for _, gr := range s.Grants {
		if gr.ID == "" || gr.UserID == "" || gr.ClientID == "" || gr.CreatedAt.IsZero() || ids[gr.ID] {
			return false
		}
		ids[gr.ID] = true
	}
	for _, token := range s.Tokens {
		hash, err := hex.DecodeString(token.Hash)
		if err != nil || len(hash) != sha256.Size || hashes[token.Hash] || !ids[token.GrantID] || token.ExpiresAt.IsZero() ||
			(token.Kind != "refresh" && (token.Kind != "access" || token.ReplacedAt != nil)) {
			return false
		}
		hashes[token.Hash] = true
	}
	return true
}

func randomSecret() string {
	var bytes [32]byte
	rand.Read(bytes[:])
	return base64.RawURLEncoding.EncodeToString(bytes[:])
}

func digest(secret string) string {
	hash := sha256.Sum256([]byte(secret))
	return hex.EncodeToString(hash[:])
}

// save runs under the grant lock during HTTP requests. Its slices must be owned
// by next, so a failed write leaves the current credentials usable.
func (g *grants) save(next diskState, now time.Time) error {
	live := make(map[string]bool)
	for _, t := range next.Tokens {
		if t.ReplacedAt == nil && t.ExpiresAt.After(now) {
			live[t.GrantID] = true
		}
	}
	// Keep replay markers for as long as any credential in the grant is live.
	next.Tokens = slices.DeleteFunc(next.Tokens, func(t tokenRecord) bool {
		return !live[t.GrantID] || (t.ReplacedAt == nil && !t.ExpiresAt.After(now))
	})
	next.Grants = slices.DeleteFunc(next.Grants, func(gr grant) bool { return !live[gr.ID] })
	if err := mcpaccess.WriteJSON(g.dir, stateFile, stateLimit, next); err != nil {
		return errors.New("cannot save public MCP state")
	}
	g.state = next
	return nil
}

func (g *grants) newCode(code authCode, now time.Time) (string, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	for hash, old := range g.codes {
		if !old.ExpiresAt.After(now) {
			delete(g.codes, hash)
		}
	}
	if len(g.codes) >= 256 {
		return "", false
	}
	secret := randomSecret()
	code.ExpiresAt = now.Add(codeLifetime)
	g.codes[digest(secret)] = code
	return secret, true
}

func (g *grants) redeem(secret, clientID, redirect, verifier, resource, requestedScope string, now time.Time, active func(string) (bool, error)) (tokenPair, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	hash := digest(secret)
	code := g.codes[hash]
	delete(g.codes, hash)
	challenge := sha256.Sum256([]byte(verifier))
	if !code.ExpiresAt.After(now) || code.ClientID != clientID || code.Resource != resource || code.RedirectURI != redirect || !verifierPattern.MatchString(verifier) ||
		subtle.ConstantTimeCompare([]byte(code.Challenge), []byte(base64.RawURLEncoding.EncodeToString(challenge[:]))) != 1 {
		return tokenPair{}, errInvalidGrant
	}
	issuedScope, err := tokenScope(code.Scope, requestedScope)
	if err != nil {
		return tokenPair{}, err
	}
	if ok, err := active(code.UserID); err != nil {
		return tokenPair{}, err
	} else if !ok {
		return tokenPair{}, errInvalidGrant
	}
	id := randomSecret()
	next := g.copyState()
	next.Grants = append(next.Grants, grant{
		ID: id, UserID: code.UserID, ClientID: clientID, Resource: resource, Scope: code.Scope, CreatedAt: now,
	})
	return g.issue(next, id, issuedScope, now)
}

func (g *grants) copyState() diskState {
	next := g.state
	next.Tokens = slices.Clone(next.Tokens)
	next.Grants = slices.Clone(next.Grants)
	return next
}

func (g *grants) issue(next diskState, id, issuedScope string, now time.Time) (tokenPair, error) {
	pair := tokenPair{Access: randomSecret(), Refresh: randomSecret(), Type: "Bearer", ExpiresIn: int(accessLifetime.Seconds()), Scope: issuedScope}
	next.Tokens = append(next.Tokens,
		tokenRecord{Hash: digest(pair.Access), Kind: "access", GrantID: id, ExpiresAt: now.Add(accessLifetime)},
		tokenRecord{Hash: digest(pair.Refresh), Kind: "refresh", GrantID: id, ExpiresAt: now.Add(refreshLifetime)})
	if err := g.save(next, now); err != nil {
		return tokenPair{}, err
	}
	return pair, nil
}

func (g *grants) lookup(secret, kind, resource string, now time.Time) (tokenRecord, grant) {
	if len(secret) != 43 {
		return tokenRecord{}, grant{}
	}
	hash := digest(secret)
	for _, t := range g.state.Tokens {
		if t.Kind == kind && t.Hash == hash && (t.ReplacedAt != nil || t.ExpiresAt.After(now)) {
			for _, gr := range g.state.Grants {
				if gr.ID == t.GrantID && gr.Resource == resource {
					return t, gr
				}
			}
		}
	}
	return tokenRecord{}, grant{}
}

func (g *grants) accessUser(secret, resource string, now time.Time) string {
	g.mu.Lock()
	defer g.mu.Unlock()
	_, gr := g.lookup(secret, "access", resource, now)
	return gr.UserID
}

func (g *grants) refresh(secret, clientID, resource, requestedScope string, now time.Time, active func(string) (bool, error)) (tokenPair, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	token, gr := g.lookup(secret, "refresh", resource, now)
	if gr.ID == "" || gr.ClientID != clientID {
		return tokenPair{}, errInvalidGrant
	}
	if token.ReplacedAt != nil {
		next := g.copyState()
		next.Tokens = slices.DeleteFunc(next.Tokens, func(record tokenRecord) bool { return record.GrantID == gr.ID })
		if err := g.save(next, now); err != nil {
			return tokenPair{}, err
		}
		return tokenPair{}, errInvalidGrant
	}
	if ok, err := active(gr.UserID); err != nil {
		return tokenPair{}, err
	} else if !ok {
		return tokenPair{}, errInvalidGrant
	}
	issuedScope, err := tokenScope(gr.Scope, requestedScope)
	if err != nil {
		return tokenPair{}, err
	}
	next := g.copyState()
	for i, record := range next.Tokens {
		if record.Hash == token.Hash {
			next.Tokens[i].ReplacedAt = &now
			break
		}
	}
	return g.issue(next, gr.ID, issuedScope, now)
}
