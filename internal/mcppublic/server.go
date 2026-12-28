package mcppublic

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"time"

	"simpleAI/internal/mcpaccess"
)

type Server struct {
	cfg       Config
	people    mcpaccess.Store
	grants    *grants
	mcp       http.Handler
	logger    *slog.Logger
	now       func() time.Time
	hashSlots chan struct{}
	guesses   loginGuesses
}

func New(cfg Config, mcpHandler http.Handler, logger *slog.Logger) (*Server, error) {
	if !cfg.Enabled || cfg.addr == "" || cfg.origin == "" || mcpHandler == nil {
		return nil, errors.New("public MCP is disabled or incomplete")
	}
	people := mcpaccess.Store{Dir: cfg.dir}
	list, err := people.List()
	if err != nil || len(list) == 0 {
		return nil, errors.New("public MCP needs a valid users.json with at least one login")
	}
	grants, err := openGrants(cfg.dir)
	if err != nil {
		return nil, err
	}
	return &Server{
		cfg: cfg, people: people, grants: grants, mcp: mcpHandler, logger: logger, now: time.Now,
		hashSlots: make(chan struct{}, 2),
	}, nil
}

func (s *Server) active(id string) (bool, error) {
	people, err := s.people.List()
	if err != nil {
		return false, err
	}
	for _, p := range people {
		if p.ID == id {
			return true, nil
		}
	}
	return false, nil
}

func (s *Server) Handler() http.Handler { return http.HandlerFunc(s.serveHTTP) }

func (s *Server) serveHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Pragma", "no-cache")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if r.URL.Path == "/mcp" {
		s.serveMCP(w, r)
		return
	}
	switch r.URL.Path {
	case resourceMetadata, "/.well-known/oauth-protected-resource":
		if allowMethod(w, r, http.MethodGet) {
			s.protectedResource(w)
		}
	case "/.well-known/oauth-authorization-server":
		if allowMethod(w, r, http.MethodGet) {
			s.authorizationServer(w)
		}
	case "/register":
		if allowMethod(w, r, http.MethodPost) {
			r.Body = http.MaxBytesReader(w, r.Body, formLimit)
			s.register(w, r)
		}
	case "/authorize":
		// All login submissions must use the path covered by the edge rate limit.
		if r.Method == http.MethodPost && r.URL.EscapedPath() != "/authorize" {
			http.NotFound(w, r)
			return
		}
		if allowMethod(w, r, http.MethodGet, http.MethodPost) {
			r.Body = http.MaxBytesReader(w, r.Body, formLimit)
			s.authorize(w, r)
		}
	case "/token":
		if allowMethod(w, r, http.MethodPost) {
			r.Body = http.MaxBytesReader(w, r.Body, formLimit)
			s.token(w, r)
		}
	default:
		http.NotFound(w, r)
	}
}

func allowMethod(w http.ResponseWriter, r *http.Request, methods ...string) bool {
	for _, method := range methods {
		if r.Method == method {
			return true
		}
	}
	w.Header().Set("Allow", strings.Join(methods, ", "))
	http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
	return false
}

func (s *Server) serveMCP(w http.ResponseWriter, r *http.Request) {
	headers := r.Header.Values("Authorization")
	var user string
	if len(headers) == 1 {
		scheme, secret, ok := strings.Cut(headers[0], " ")
		if ok && strings.EqualFold(scheme, "Bearer") {
			user = s.grants.accessUser(strings.TrimLeft(secret, " "), s.cfg.resource(), s.now())
		}
	}
	if user != "" {
		active, err := s.active(user)
		if err != nil {
			http.Error(w, "Service Unavailable", http.StatusServiceUnavailable)
			return
		}
		if !active {
			user = ""
		}
	}
	if user == "" {
		challenge := `Bearer resource_metadata="` + s.cfg.origin + resourceMetadata + `"`
		if len(headers) > 0 {
			challenge += `, error="invalid_token"`
		}
		w.Header().Set("WWW-Authenticate", challenge)
		http.Error(w, "Unauthorized", http.StatusUnauthorized)
		return
	}
	if origins := r.Header.Values("Origin"); len(origins) > 0 &&
		(len(origins) != 1 || (origins[0] != s.cfg.origin && origins[0] != "https://chatgpt.com")) {
		http.Error(w, "Forbidden", http.StatusForbidden)
		return
	}
	if !allowMethod(w, r, http.MethodPost) {
		return
	}
	// Let a write finish if the remote client closes the connection.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 150*time.Second)
	defer cancel()
	r = r.Clone(ctx)
	r.Header.Del("Authorization")
	r.URL.RawQuery, r.RequestURI = "", "/mcp"
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	s.mcp.ServeHTTP(w, r)
}

func (s *Server) Run(ctx context.Context) error {
	listener, err := (&net.ListenConfig{}).Listen(ctx, "tcp", s.cfg.addr)
	if err != nil {
		return errors.New("cannot bind public MCP listener")
	}
	srv := &http.Server{
		Handler: s.Handler(), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 20 * time.Second,
		WriteTimeout: 180 * time.Second, IdleTimeout: 30 * time.Second, MaxHeaderBytes: 16 << 10,
	}
	done := make(chan error, 1)
	go func() { done <- srv.Serve(listener) }()
	s.logger.Info("public MCP listening", "addr", s.cfg.addr)
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		shutdown, cancel := context.WithTimeout(context.Background(), 155*time.Second)
		defer cancel()
		return srv.Shutdown(shutdown)
	}
}
