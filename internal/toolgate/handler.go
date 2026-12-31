package toolgate

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httputil"
	"net/netip"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/SSujitX/redgres/internal/lastanswer"
	"github.com/SSujitX/redgres/internal/localpeer"
	"github.com/SSujitX/redgres/internal/securefile"
)

// liveCheckInterval bounds how long an open WebSocket outlives its session.
const liveCheckInterval = 15 * time.Second

// secretHeader is the name pgAdmin 9.20 expects (WEBSERVER_SHARED_SECRET_HEADER).
const secretHeader = "X-Pgadmin-Webserver-Secret"

const maxSecretBytes = 4096

// pgAdminAccount is the account of pgAdmin in its container, which is the same number on the server.
const pgAdminAccount = 5050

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
	listener   func(netip.AddrPort) (uint32, bool)
	socket     http.RoundTripper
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
		listener:   localpeer.Listener,
	}, nil
}

func (g *Gate) UseOrigin(origin *Origin) {
	if origin != nil {
		g.Origin = origin
	}
}

// UseSocket sends every request to this socket, and none to the address of the tool. Redis Insight
// asks nobody for a password, so nothing else on the server may reach it.
func (g *Gate) UseSocket(path string) {
	if path != "" {
		g.socket = SocketTransport(path)
	}
}

const socketTimeout = 5 * time.Second

// SocketTransport reaches a tool through its socket, whatever address a request names.
func SocketTransport(path string) *http.Transport {
	return &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return dialSocket(ctx, path)
		},
		MaxIdleConns:    16,
		IdleConnTimeout: time.Minute,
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
			refuse(w, "Redgres cannot read its secret for this tool. Run upgrade.sh with --repair, then try again.")
			return
		}
		if problem := g.notPgAdmin(); problem != "" {
			refuse(w, problem)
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
	if g.socket != nil {
		proxy.Transport = g.socket
		proxy.ErrorHandler = func(w http.ResponseWriter, _ *http.Request, _ error) {
			refuse(w, "Redis Insight does not answer. If it started just now, try again in a minute. Otherwise start it again on the server, as root: docker restart redgres-redisinsight. If that does not help, run upgrade.sh with --repair.")
		}
	}
	proxy.ServeHTTP(w, r)
}

// notPgAdmin says why the secret stays here, or nothing. While pgAdmin is away, for example
// during an update, any program of the server can take its port, wait there for the secret,
// and sign in with it later.
func (g *Gate) notPgAdmin() string {
	at, err := netip.ParseAddrPort(g.Upstream.Host)
	account, ok := uint32(0), false
	if err == nil {
		account, ok = g.listener(at)
	}
	switch {
	case !ok:
		return "pgAdmin does not answer. If it started just now, try again in a minute. Otherwise start it again on the server, as root: docker restart redgres-pgadmin"
	case account != pgAdminAccount:
		return fmt.Sprintf("Another program of this server has taken the port of pgAdmin. Redgres sent it nothing. This names it, as root: ss -ltnp 'sport = :%d'. End it, then run: docker restart redgres-pgadmin", at.Port())
	}
	return ""
}

func refuse(w http.ResponseWriter, message string) {
	w.Header().Set("Cache-Control", "no-store")
	http.Error(w, message, http.StatusServiceUnavailable)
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

// Listen opens the port of a loopback-only gate. listen is net.Listen, or gives the port
// that root holds (ADR-038).
func Listen(addr string, listen func(network, address string) (net.Listener, error)) (net.Listener, error) {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, err
	}
	ip := net.ParseIP(host)
	if ip == nil || !ip.IsLoopback() {
		return nil, ErrNotConfigured
	}
	return listen("tcp", addr)
}

// NewServer answers on the port of a gate.
func NewServer(gate http.Handler) *lastanswer.Server {
	return lastanswer.New(&http.Server{
		Handler:           gate,
		ReadHeaderTimeout: 5 * time.Second,
	})
}
