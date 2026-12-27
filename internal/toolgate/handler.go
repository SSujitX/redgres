package toolgate

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/SSujitX/redgres/internal/securefile"
)

// liveCheckInterval bounds how long an open WebSocket outlives its session.
const liveCheckInterval = 15 * time.Second

// secretHeader is the name pgAdmin 9.20 expects (WEBSERVER_SHARED_SECRET_HEADER).
const secretHeader = "X-Pgadmin-Webserver-Secret"

const maxSecretBytes = 4096

// Gate reverse-proxies one expert tool after a valid launch cookie.
type Gate struct {
	Tool       string
	Upstream   *url.URL
	Store      *Memory
	Secure     bool
	Origin     *Origin
	RemoteUser string
	// SecretFile holds what proves to pgAdmin that a request came through this gate. Any
	// program of the server reaches pgAdmin on loopback and could name the owner itself.
	SecretFile string
	checkEvery time.Duration
}

func NewGate(tool, upstream string, store *Memory, secure bool, consoleURL string) (*Gate, error) {
	if !ValidTool(tool) {
		return nil, ErrInvalidTool
	}
	parsed, err := url.Parse(upstream)
	if err != nil || parsed.Host == "" {
		return nil, ErrNotConfigured
	}
	if parsed.Scheme == "" {
		parsed.Scheme = "http"
	}
	return &Gate{
		Tool:     tool,
		Upstream: parsed,
		Store:    store,
		Secure:   secure,
		Origin:   NewOrigin(PreferredConsoleURL(consoleURL, "")),

		checkEvery: liveCheckInterval,
	}, nil
}

func (g *Gate) UseOrigin(origin *Origin) {
	if origin != nil {
		g.Origin = origin
	}
}

func (g *Gate) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == LaunchPath {
		g.consumeLaunch(w, r)
		return
	}
	cookie, err := r.Cookie(CookieName)
	if err != nil || !g.Store.ValidSession(cookie.Value, g.Tool) {
		g.deny(w, r)
		return
	}
	if r.Header.Get("Upgrade") != "" {
		// An upgraded connection is checked only once, when it opens. Cancelling
		// the request context makes ReverseProxy close it.
		ctx, cancel := context.WithCancel(r.Context())
		defer cancel()
		go g.cancelWhenRevoked(ctx, cancel, cookie.Value)
		r = r.WithContext(ctx)
	}
	secret := ""
	if g.SecretFile != "" {
		// Read for every request: --repair can write a new one while the console runs.
		if secret = readSecret(g.SecretFile); secret == "" {
			w.Header().Set("Cache-Control", "no-store")
			http.Error(w, "Redgres cannot read its secret for this tool. Run the installer again with --repair.", http.StatusServiceUnavailable)
			return
		}
	}
	proxy := httputil.NewSingleHostReverseProxy(g.Upstream)
	director := proxy.Director
	proxy.Director = func(req *http.Request) {
		director(req)
		req.Header.Del("X-Forwarded-User")
		req.Header.Del("Remote-User")
		req.Header.Del(secretHeader)
		if g.RemoteUser != "" {
			req.Header.Set("X-Forwarded-User", g.RemoteUser)
			req.Header.Set("Remote-User", g.RemoteUser)
		}
		if secret != "" {
			req.Header.Set(secretHeader, secret)
		}
	}
	proxy.ServeHTTP(w, r)
}

func readSecret(path string) string {
	file, err := securefile.OpenRegular(path, os.O_RDONLY, 0)
	if err != nil {
		return ""
	}
	defer file.Close()
	raw, err := io.ReadAll(io.LimitReader(file, maxSecretBytes+1))
	if err != nil || len(raw) > maxSecretBytes {
		return ""
	}
	return strings.TrimSpace(string(raw))
}

func (g *Gate) cancelWhenRevoked(ctx context.Context, cancel context.CancelFunc, token string) {
	ticker := time.NewTicker(g.checkEvery)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if !g.Store.ValidSession(token, g.Tool) {
				cancel()
				return
			}
		}
	}
}

func (g *Gate) consumeLaunch(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	ticket := strings.TrimSpace(r.URL.Query().Get("ticket"))
	token, err := g.Store.Consume(ticket, g.Tool)
	if err != nil {
		g.deny(w, r)
		return
	}
	http.SetCookie(w, &http.Cookie{
		Name:     CookieName,
		Value:    token,
		Path:     "/",
		HttpOnly: true,
		// The settings of the start may be older than the domain.
		Secure:   g.Secure || r.Header.Get("X-Forwarded-Proto") == "https",
		SameSite: http.SameSiteStrictMode,
		Expires:  time.Now().UTC().Add(sessionTTL),
	})
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

func (g *Gate) deny(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	console := ""
	if g.Origin != nil {
		console = g.Origin.Get()
	}
	console = PreferredConsoleURL(console, "")
	if console != "" {
		http.Redirect(w, r, console+"/", http.StatusSeeOther)
		return
	}
	http.Error(w, "Open this tool from the Redgres console.", http.StatusForbidden)
}

// ListenAndServe binds a loopback-only gate.
func ListenAndServe(addr string, handler http.Handler) error {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return err
	}
	ip := net.ParseIP(host)
	if ip == nil || !ip.IsLoopback() {
		return ErrNotConfigured
	}
	srv := &http.Server{
		Addr:              addr,
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
	}
	return srv.ListenAndServe()
}
