package httpapi

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/SSujitX/redgres/internal/auth"
	"github.com/SSujitX/redgres/internal/buildinfo"
)

const (
	sessionCookieName = "redgres_session"
	csrfHeader        = "X-CSRF-Token"

	loginGenericMessage  = "Invalid username or password."
	authRequiredMessage  = "Authentication required"
	originFailedMessage  = "Origin check failed"
	csrfInvalidMessage   = "CSRF token is invalid"
	storageUnavailable   = "Control-plane storage is unavailable"
	noRecordsMessage     = "The server cannot write its own records, most often because its disk is full. Make room on it as root, then try again."
	rateLimitedMessage   = "Too many login attempts. Try again later."
	reauthLimitedMessage = "Too many wrong passwords. Try again later."
)

type ctxSessionKey struct{}

var defaultCapabilities = []string{
	"platform.read", "platform.network", "platform.settings", "platform.terminal", "platform.logs", "platform.keys", "audit.read",
	"postgres.read", "postgres.provision", "postgres.credentials", "postgres.destructive",
	"redis.read", "redis.provision", "redis.credentials", "redis.destructive",
}

// withSession lets signed-in requests through. A request the owner did not cause,
// because a page repeats it by itself, does not count as use of the session.
func (s *Server) withSession(next http.Handler, isUse func(*http.Request) bool) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := r.Cookie(sessionCookieName)
		if err != nil || c.Value == "" {
			s.writeError(w, r, http.StatusUnauthorized, CodeUnauthorized, authRequiredMessage)
			return
		}
		sess, err := auth.LookupSession(s.db, c.Value, time.Now().UTC())
		if err != nil {
			if errors.Is(err, auth.ErrSessionNotFound) || errors.Is(err, auth.ErrSessionExpired) {
				s.writeSessionGone(w, r, c.Value)
				return
			}
			s.writeError(w, r, http.StatusServiceUnavailable, CodeDependencyUnavailable, storageUnavailable)
			return
		}
		if isUse(r) {
			// With a full disk nothing can be written. Who is signed in should still see what is
			// wrong: the session only ends sooner. A change is refused, for no record would be left.
			if err := auth.TouchSession(s.db, sess.ID, s.cfg.SessionTTL, time.Now().UTC()); err != nil && r.Method != http.MethodGet {
				s.writeNoRecords(w, r)
				return
			}
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), ctxSessionKey{}, sess)))
	})
}

func hasCapability(name string) bool {
	for _, item := range defaultCapabilities {
		if item == name {
			return true
		}
	}
	return false
}

func (s *Server) requireCapability(name string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if !hasCapability(name) {
				s.writeError(w, r, http.StatusForbidden, CodeForbidden, "Forbidden")
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// requireMutation stops requests that another page made the owner's browser
// send. A browser never adds the header of an API key by itself.
func (s *Server) requireMutation(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, byKey := keyFrom(r); byKey {
			next.ServeHTTP(w, r)
			return
		}
		if !s.originAllowed(r) {
			s.writeError(w, r, http.StatusForbidden, CodeCSRFInvalid, originFailedMessage)
			return
		}
		sess := sessionFrom(r)
		if !auth.CSRFValid(sess.CSRFHash, r.Header.Get(csrfHeader)) {
			s.writeError(w, r, http.StatusForbidden, CodeCSRFInvalid, csrfInvalidMessage)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func sessionFrom(r *http.Request) auth.Session {
	sess, _ := r.Context().Value(ctxSessionKey{}).(auth.Session)
	return sess
}

// writeSignedIn hands a new session to the browser.
func (s *Server) writeSignedIn(w http.ResponseWriter, r *http.Request, issued auth.IssuedSession) {
	s.setSessionCookie(w, r, issued.RawToken, issued.AbsoluteExpiresAt)
	s.writeJSON(w, r, http.StatusOK, map[string]any{
		"owner":      map[string]any{"username": issued.Username},
		"csrf_token": issued.RawCSRF,
		"request_id": requestID(r),
	})
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	sess := sessionFrom(r)
	if err := s.audit.Record(sess.Username, "owner.logout", sess.Username, "success", requestID(r), requestClientIP(r), map[string]any{"username": sess.Username}); err != nil {
		s.writeError(w, r, http.StatusServiceUnavailable, CodeDependencyUnavailable, storageUnavailable)
		return
	}
	if err := auth.DeleteSession(s.db, sess.ID); err != nil {
		s.writeError(w, r, http.StatusServiceUnavailable, CodeDependencyUnavailable, storageUnavailable)
		return
	}
	s.backups.download.stop()
	s.clearSessionCookie(w, r)
	s.writeJSON(w, r, http.StatusOK, map[string]any{"ok": true, "request_id": requestID(r)})
}

func (s *Server) handleSession(w http.ResponseWriter, r *http.Request) {
	sess := sessionFrom(r)
	// With a full disk no new token can be written. The console opens without one, for looking
	// only, and gets one with the first change after there is room again.
	raw, err := auth.RotateCSRF(s.db, sess.ID)
	if err != nil {
		raw = ""
	}
	before, err := auth.SignInBefore(s.db, sess)
	if err != nil {
		s.writeStorageError(w, r)
		return
	}
	s.writeJSON(w, r, http.StatusOK, map[string]any{
		"owner":        map[string]any{"username": sess.Username},
		"csrf_token":   raw,
		"sign_in":      signInBefore(before),
		"capabilities": defaultCapabilities,
		"tool_links":   s.sessionToolLinks(),
		"expert_tools": s.sessionExpertTools(),
		"version":      buildinfo.Version,
		"system":       s.system,
		"request_id":   requestID(r),
	})
}

// signInBefore is null for the first one.
func signInBefore(last auth.LastSignIn) any {
	if last.At == "" {
		return nil
	}
	return map[string]any{"at": last.At, "address": last.ClientIP, "failed": last.Failed, "had_password": last.HadPassword}
}

func (s *Server) handleOwnerChangePassword(w http.ResponseWriter, r *http.Request) {
	sess := sessionFrom(r)
	var body struct {
		CurrentPassword string `json:"current_password"`
		NewPassword     string `json:"new_password"`
	}
	if err := decodeJSON(r, &body); err != nil {
		s.writeDecodeError(w, r, err)
		return
	}

	ip := requestClientIP(r)
	now := time.Now().UTC()
	reqID := requestID(r)

	err := auth.ChangeOwnerPassword(s.db, sess.Username, body.CurrentPassword, body.NewPassword, ip, visitorFrom(r).counted(), reqID, now)
	if err != nil {
		if remaining := auth.RateLimitRemaining(err); remaining > 0 {
			w.Header().Set("Retry-After", strconv.Itoa(int(remaining.Seconds())+1))
			_ = s.audit.Record(sess.Username, "owner.password_change", sess.Username, "rate_limited", reqID, ip, map[string]any{"username": sess.Username})
			s.writeError(w, r, http.StatusTooManyRequests, CodeRateLimited, reauthLimitedMessage)
			return
		}
		switch {
		case errors.Is(err, auth.ErrReauthRequired):
			_ = s.audit.Record(sess.Username, "owner.password_change", sess.Username, "failure", reqID, ip, map[string]any{"username": sess.Username})
			s.writeError(w, r, http.StatusForbidden, CodeReauthRequired, "Current password is incorrect")
		case errors.Is(err, auth.ErrSamePassword):
			_ = s.audit.Record(sess.Username, "owner.password_change", sess.Username, "failure", reqID, ip, map[string]any{"username": sess.Username})
			s.writeErrorFields(w, r, http.StatusUnprocessableEntity, CodeValidationError, "New password must differ from the current password", map[string]string{"new_password": "same_as_current"})
		case errors.Is(err, auth.ErrWeakPassword):
			_ = s.audit.Record(sess.Username, "owner.password_change", sess.Username, "failure", reqID, ip, map[string]any{"username": sess.Username})
			s.writeErrorFields(w, r, http.StatusUnprocessableEntity, CodeValidationError, "New password does not meet the strength policy", map[string]string{"new_password": "too_weak"})
		case errors.Is(err, auth.ErrPasswordTooLong):
			_ = s.audit.Record(sess.Username, "owner.password_change", sess.Username, "failure", reqID, ip, map[string]any{"username": sess.Username})
			s.writeErrorFields(w, r, http.StatusUnprocessableEntity, CodeValidationError, "New password is too long", map[string]string{"new_password": "too_long"})
		default:
			s.writeError(w, r, http.StatusServiceUnavailable, CodeDependencyUnavailable, storageUnavailable)
		}
		return
	}

	// Success: the audit was recorded in the same transaction as the hash update
	// and session deletion, so clear the cookie only after that commit succeeded.
	s.clearSessionCookie(w, r)
	terminal := s.changeTerminalPassword(r, body.CurrentPassword, body.NewPassword)
	copies := s.changeCopiesPassword(r, body.CurrentPassword, body.NewPassword)
	s.writeJSON(w, r, http.StatusOK, map[string]any{"ok": true, "terminal": terminal, "copies": copies, "request_id": reqID})
}

func (s *Server) sessionToolLinks() map[string]string {
	links := map[string]string{}
	cfg := s.liveConfig()
	if cfg.PgAdminURL != "" {
		links["pgadmin"] = cfg.PgAdminURL
	}
	if cfg.RedisInsightURL != "" {
		links["redisinsight"] = cfg.RedisInsightURL
	}
	return links
}

func (s *Server) sessionExpertTools() map[string]any {
	out := map[string]any{}
	if strings.TrimSpace(s.cfg.PgAdminEmail) != "" && strings.TrimSpace(s.cfg.PgAdminPasswordFile) != "" {
		out["pgadmin_login"] = true
	}
	return out
}

// secureCookie is true also when the settings do not know the domain yet: the setup
// address can have closed by its time limit before a domain was there.
func (s *Server) secureCookie(r *http.Request) bool {
	return s.liveConfig().CookieSecure || strings.HasPrefix(r.Header.Get("Origin"), "https://")
}

func (s *Server) setSessionCookie(w http.ResponseWriter, r *http.Request, raw string, expires time.Time) {
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    raw,
		Path:     "/",
		HttpOnly: true,
		Secure:   s.secureCookie(r),
		SameSite: http.SameSiteStrictMode,
		Expires:  expires,
	})
}

func (s *Server) clearSessionCookie(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		Secure:   s.secureCookie(r),
		SameSite: http.SameSiteStrictMode,
		MaxAge:   -1,
	})
}
