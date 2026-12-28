package mcppublic

import (
	"crypto/sha256"
	_ "embed"
	"html/template"
	"maps"
	"net/http"
	"net/netip"
	"sync"
	"time"
)

//go:embed login.html
var loginHTML string

var loginTemplate = template.Must(template.New("login").Parse(loginHTML))

type loginField struct{ Name, Value string }

type loginPage struct {
	Error, Receiver, RedirectOrigin string
	Fields                          []loginField
}

func showLogin(w http.ResponseWriter, status int, page loginPage) {
	policy := "default-src 'none'; style-src 'unsafe-inline'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'"
	if page.RedirectOrigin != "" {
		policy += " " + page.RedirectOrigin
	}
	w.Header().Set("Content-Security-Policy", policy)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	_ = loginTemplate.Execute(w, page)
}

const (
	guessLimit      = 5
	guessWindow     = 15 * time.Minute
	maxGuessBuckets = 1024
)

type guessKey struct {
	peer  netip.Addr
	login [sha256.Size]byte
}

type guessBucket struct {
	used    int
	expires time.Time
}

type loginGuesses struct {
	mu      sync.Mutex
	buckets map[guessKey]*guessBucket
}

// Reserve before hashing so concurrent requests share the same allowance.
// Unknown logins get their own buckets too, so a refusal does not reveal who exists.
// Only the TCP peer supplies the IP.
func (g *loginGuesses) reserve(peer, login string, now time.Time) func(bool) {
	addr, _ := netip.ParseAddrPort(peer)
	key := guessKey{peer: addr.Addr().Unmap(), login: sha256.Sum256([]byte(login))}
	g.mu.Lock()
	defer g.mu.Unlock()
	bucket := g.buckets[key]
	if bucket == nil || !now.Before(bucket.expires) {
		maps.DeleteFunc(g.buckets, func(_ guessKey, b *guessBucket) bool {
			return !now.Before(b.expires)
		})
		if g.buckets == nil {
			g.buckets = make(map[guessKey]*guessBucket)
		}
		// Passwords are random, so forgetting one bucket is safer than refusing people.
		for old := range g.buckets {
			if len(g.buckets) < maxGuessBuckets {
				break
			}
			delete(g.buckets, old)
		}
		bucket = &guessBucket{expires: now.Add(guessWindow)}
		g.buckets[key] = bucket
	}
	if bucket.used >= guessLimit {
		return nil
	}
	bucket.used++
	return func(matched bool) {
		if matched {
			g.mu.Lock()
			bucket.used--
			g.mu.Unlock()
		}
	}
}
