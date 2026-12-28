package mcppublic

import (
	"errors"
	"net"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"simpleAI/internal/mcpaccess"
)

const (
	defaultAddr      = "127.0.0.1:8091"
	resourceMetadata = "/.well-known/oauth-protected-resource/mcp"
	scope            = "simpleai"
	offlineScope     = "offline_access"
	chatGPTCallback  = "https://chatgpt.com/connector_platform_oauth_redirect"
)

var hostLabel = regexp.MustCompile(`^[a-zA-Z0-9](?:[a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?$`)

type Config struct {
	Enabled           bool
	addr, origin, dir string
	redirects         []string
}

func ConfigFromEnv(reserved ...string) (Config, error) {
	var cfg Config
	switch strings.TrimSpace(os.Getenv("MCP_PUBLIC_ENABLED")) {
	case "", "false":
		return cfg, nil
	case "true":
		cfg.Enabled = true
	default:
		return cfg, errors.New("invalid MCP_PUBLIC_ENABLED")
	}
	cfg.origin = strings.TrimSpace(os.Getenv("MCP_PUBLIC_URL"))
	u, err := url.Parse(cfg.origin)
	if err != nil || !validHTTPS(u) || !strings.Contains(u.Hostname(), ".") || net.ParseIP(u.Hostname()) != nil ||
		(u.Port() != "" && u.Port() != "443") || cfg.origin != "https://"+u.Host {
		return cfg, errors.New("MCP_PUBLIC_URL must be a public HTTPS origin on port 443")
	}
	cfg.addr = strings.TrimSpace(os.Getenv("MCP_PUBLIC_ADDR"))
	if cfg.addr == "" {
		cfg.addr = defaultAddr
	}
	host, port, err := net.SplitHostPort(cfg.addr)
	portNumber, portErr := net.LookupPort("tcp", port)
	if err != nil || portErr != nil || !net.ParseIP(host).IsLoopback() || !validPort(port) {
		return cfg, errors.New("MCP_PUBLIC_ADDR must use a loopback IP and a numeric port")
	}
	if portNumber == 443 || portNumber == 8080 || portNumber == 8090 || portNumber == 8443 {
		return cfg, errors.New("MCP_PUBLIC_ADDR uses a reserved port")
	}
	for _, addr := range reserved {
		_, other, err := net.SplitHostPort(addr)
		if otherPort, lookupErr := net.LookupPort("tcp", other); err == nil && lookupErr == nil && otherPort == portNumber {
			return cfg, errors.New("MCP_PUBLIC_ADDR uses a reserved port")
		}
	}
	cfg.dir = mcpaccess.DirFromEnv()
	if redirects := strings.TrimSpace(os.Getenv("MCP_PUBLIC_REDIRECT_URIS")); redirects != "" {
		for _, raw := range strings.Split(redirects, ",") {
			raw = strings.TrimSpace(raw)
			u := parseRedirect(raw)
			if u == nil || (!validHTTPS(u) && !loopbackRedirect(u)) {
				return cfg, errors.New("invalid MCP_PUBLIC_REDIRECT_URIS entry")
			}
			cfg.redirects = append(cfg.redirects, raw)
		}
	}
	return cfg, nil
}

func validPort(port string) bool {
	n, err := strconv.ParseUint(port, 10, 16)
	return err == nil && n > 0
}

func validHTTPS(u *url.URL) bool {
	if u.Scheme != "https" || (u.Port() != "" && !validPort(u.Port())) || strings.HasSuffix(u.Host, ":") {
		return false
	}
	for _, label := range strings.Split(u.Hostname(), ".") {
		if !hostLabel.MatchString(label) {
			return false
		}
	}
	return true
}

func parseRedirect(raw string) *url.URL {
	if raw == "" || len(raw) > 512 || strings.ContainsAny(raw, "#\\ \t\r\n") {
		return nil
	}
	u, err := url.Parse(raw)
	if err != nil || u.User != nil || u.Opaque != "" || u.Host == "" || u.Path == "" {
		return nil
	}
	query, err := url.ParseQuery(u.RawQuery)
	if err != nil || query.Has("code") || query.Has("error") || query.Has("state") || query.Has("iss") {
		return nil
	}
	return u
}

func loopbackRedirect(u *url.URL) bool {
	return u.Scheme == "http" && validPort(u.Port()) && (u.Hostname() == "127.0.0.1" || u.Hostname() == "localhost")
}

func (cfg Config) redirect(raw string) *url.URL {
	u := parseRedirect(raw)
	if u == nil {
		return nil
	}
	if raw == chatGPTCallback || slices.Contains(cfg.redirects, raw) {
		return u
	}
	return nil
}

func (cfg Config) resource() string { return cfg.origin + "/mcp" }
