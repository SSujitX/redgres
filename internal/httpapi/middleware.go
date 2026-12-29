package httpapi

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
)

const (
	requestIDHeader = "X-Request-ID"
	maxBodyBytes    = 64 * 1024

	contentSecurityPolicy = "default-src 'self'; script-src 'self'; style-src 'self'; font-src 'self'; img-src 'self' data:; connect-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'"
	permissionsPolicy     = "accelerometer=(), autoplay=(), camera=(), display-capture=(), encrypted-media=(), fullscreen=(), geolocation=(), gyroscope=(), magnetometer=(), microphone=(), midi=(), payment=(), picture-in-picture=(), screen-wake-lock=(), usb=(), xr-spatial-tracking=()"
)

type ctxKey string

const ctxRequestID ctxKey = "request_id"

func (s *Server) withRequestID(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id, err := newRequestID()
		if err != nil {
			s.writeError(w, r, http.StatusInternalServerError, CodeInternal, "Internal server error")
			return
		}
		w.Header().Set(requestIDHeader, id)
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), ctxRequestID, id)))
	})
}

func (s *Server) securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Security-Policy", contentSecurityPolicy)
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Permissions-Policy", permissionsPolicy)
		if !openerPolicyIgnored(r) {
			w.Header().Set("Cross-Origin-Opener-Policy", "same-origin")
		}
		if credentialBearingRequest(r) {
			w.Header().Set("Cache-Control", "no-store, max-age=0")
			w.Header().Set("Pragma", "no-cache")
		}
		next.ServeHTTP(w, r)
	})
}

// openerPolicyIgnored reports whether the browser came over plain http to an IP address, as
// to the setup address. There it ignores Cross-Origin-Opener-Policy and only writes an error
// about it on every page. Each sign of HTTPS keeps the header, because one too many is better
// than one missing: the tunnel, SSH and a proxy on this server come over loopback, a proxy
// elsewhere names the way, and browsers send Sec-Fetch-* only where they trust the address,
// which is also where they obey this header.
func openerPolicyIgnored(r *http.Request) bool {
	host, err := url.Parse("//" + r.Host)
	if err != nil {
		return false
	}
	name, err := netip.ParseAddr(host.Hostname())
	if err != nil || name.Unmap().IsLoopback() {
		return false
	}
	peer, err := netip.ParseAddrPort(r.RemoteAddr)
	if err != nil || peer.Addr().Unmap().IsLoopback() || r.TLS != nil {
		return false
	}
	for header := range r.Header {
		if header == "Forwarded" || strings.HasPrefix(header, "X-Forwarded-") || strings.HasPrefix(header, "Sec-Fetch-") {
			return false
		}
	}
	return true
}

func credentialBearingRequest(r *http.Request) bool {
	path := strings.TrimSuffix(r.URL.Path, "/")
	if r.Method == http.MethodGet {
		return path == "/api/v1/session"
	}
	if r.Method != http.MethodPost {
		return false
	}
	switch path {
	case "/api/v1/auth/login", "/api/v1/auth/login/code", "/api/v1/auth/password", "/api/v1/auth/confirm",
		"/api/v1/auth/two-step/start", "/api/v1/auth/two-step/on", "/api/v1/auth/two-step/off", "/api/v1/auth/two-step/recovery-codes",
		"/api/v1/setup", "/api/v1/setup/check", "/api/v1/setup/file", "/api/v1/redis/users", "/api/v1/postgres/databases", "/api/v1/tools/pgadmin/credentials/reveal", "/api/v1/terminal/open", "/api/v1/api-keys":
		return true
	}
	if strings.HasPrefix(path, "/api/v1/redis/users/") {
		return strings.HasSuffix(path, "/credentials/rotate") || strings.HasSuffix(path, "/connection/reveal")
	}
	if strings.HasPrefix(path, "/api/v1/postgres/databases/") {
		return strings.HasSuffix(path, "/connection/reveal") ||
			strings.HasSuffix(path, "/credentials/rotate") ||
			strings.HasSuffix(path, "/duplicate")
	}
	if strings.HasPrefix(path, "/api/v1/backups/") {
		return strings.HasSuffix(path, "/download")
	}
	if strings.HasPrefix(path, "/api/v1/tools/") {
		return strings.HasSuffix(path, "/launch") || strings.HasSuffix(path, "/credentials/reveal")
	}
	return false
}

// boundedBody is a body that ends at the limit for all routes. The ones that take
// a piece of a file set another limit on the whole one.
type boundedBody struct {
	io.ReadCloser
	whole io.ReadCloser
}

func (s *Server) limitBody(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Body != nil {
			r.Body = boundedBody{ReadCloser: http.MaxBytesReader(w, r.Body, maxBodyBytes), whole: r.Body}
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) recoverer(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if rec := recover(); rec != nil {
				if rec == http.ErrAbortHandler { // the answer has to break off
					panic(rec)
				}
				s.log.Error("panic", slog.String("type", fmt.Sprintf("%T", rec)), slog.String("request_id", requestID(r)))
				s.writeError(w, r, http.StatusInternalServerError, CodeInternal, "Internal server error")
			}
		}()
		next.ServeHTTP(w, r)
	})
}

func requestID(r *http.Request) string {
	if v, ok := r.Context().Value(ctxRequestID).(string); ok {
		return v
	}
	return ""
}

func newRequestID() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}
