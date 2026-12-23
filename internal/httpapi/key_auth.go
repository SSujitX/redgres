package httpapi

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/SSujitX/redgres/internal/apikeys"
)

const (
	keyInvalidMessage   = "The API key is not valid"
	keyInsecureMessage  = "An API key works over HTTPS, or from the server itself. Nothing else hides it on the way."
	keyWrongMessage     = "Too many wrong API keys. Try again later."
	keyRateMessage      = "This API key is used too often. Try again later."
	keyPasswordMessage  = "Leave out owner_password. A key never needs it."
	keyCapabilityFormat = "This API key does not have the capability "
	consoleOnlyMessage  = "Only the console can do this."

	keyFailWindow = 15 * time.Minute
	keyFailLimit  = 20
	keyRateWindow = time.Minute
	keyRateLimit  = 240
	keyConcurrent = 8

	keyUseNotice     = 24 * time.Hour
	keyUseAddresses  = 20
	keyRefusedNotice = time.Hour
)

type (
	ctxAPIKey    struct{}
	ctxInProcess struct{}
)

// keyFrom returns the API key that signed this request.
func keyFrom(r *http.Request) (apikeys.Key, bool) {
	key, ok := r.Context().Value(ctxAPIKey{}).(apikeys.Key)
	return key, ok
}

// actorFrom names who acts, for the audit log: the owner or an API key.
func actorFrom(r *http.Request) string {
	if key, ok := keyFrom(r); ok {
		return key.Actor()
	}
	return sessionFrom(r).Username
}

// bearerToken returns the token of the Authorization header. A request that has
// one is never treated as the owner's session, whatever cookie it carries.
func bearerToken(r *http.Request) (token string, present bool) {
	values := r.Header.Values("Authorization")
	for _, value := range values {
		scheme, rest, _ := strings.Cut(strings.TrimSpace(value), " ")
		if !strings.EqualFold(scheme, "Bearer") {
			continue
		}
		if len(values) > 1 {
			return "", true
		}
		return strings.TrimSpace(rest), true
	}
	return "", false
}

// authenticateKey checks the way, the origin, the key and its limits. It answers
// the request and returns false when the key may not act. release must be called
// when the request is done.
func (s *Server) authenticateKey(w http.ResponseWriter, r *http.Request, token string) (key apikeys.Key, release func(), ok bool) {
	if !s.waySecure(r) {
		s.writeError(w, r, http.StatusForbidden, CodeInsecureTransport, keyInsecureMessage)
		return key, nil, false
	}
	// No page may use a key: a browser names the page it sends for.
	if len(r.Header.Values("Origin")) > 0 && !s.originAllowed(r) {
		s.writeError(w, r, http.StatusForbidden, CodeCSRFInvalid, originFailedMessage)
		return key, nil, false
	}
	now, clientIP := time.Now(), requestClientIP(r)
	store := apikeys.Store{DB: s.db}
	key, err := store.Lookup(token, now)
	if errors.Is(err, apikeys.ErrUnknown) {
		s.writeKeyUnknown(w, r, clientIP, now)
		return key, nil, false
	}
	if err != nil {
		s.writeError(w, r, http.StatusServiceUnavailable, CodeDependencyUnavailable, storageUnavailable)
		return key, nil, false
	}
	// A tool call is one more trip through the router for a request that was
	// already counted.
	if r.Context().Value(ctxInProcess{}) != nil {
		return key, func() {}, true
	}
	release, wait := s.keyUse.take(key.ID, now)
	if release == nil {
		writeRetryAfter(w, wait)
		s.writeError(w, r, http.StatusTooManyRequests, CodeRateLimited, keyRateMessage)
		return key, nil, false
	}
	if err := store.Touch(key, clientIP, now); err != nil {
		s.log.Error("apikey.touch", slog.String("error", err.Error()), slog.String("request_id", requestID(r)))
	}
	s.noteKeyUse(r, key, clientIP, now)
	return key, release, true
}

// noteKeyUse records the first use of a key from each address once a day. A key
// that comes from very many addresses must not fill the control database, so
// the last row is one that says so: whoever holds the key could otherwise use up
// the rows and then come from an address that nobody sees.
func (s *Server) noteKeyUse(r *http.Request, key apikeys.Key, clientIP string, now time.Time) {
	switch s.keyAddresses.note(key.ID, clientIP, now) {
	case addressNew:
		_ = s.audit.Record(key.Actor(), "apikey.use", key.Name, "success", requestID(r), clientIP, map[string]any{"name": key.Name})
	case addressTooMany:
		_ = s.audit.Record(key.Actor(), "apikey.many_addresses", key.Name, "success", requestID(r), clientIP, map[string]any{"name": key.Name})
	}
}

func (s *Server) writeKeyUnknown(w http.ResponseWriter, r *http.Request, clientIP string, now time.Time) {
	if wrong, wait := s.keyFailures.add(clientIP, now, keyFailWindow); wrong > keyFailLimit {
		if s.keyNotices.first("wrong|"+clientIP, now, wait) {
			_ = s.audit.Record("", "apikey.refused", "", "rate_limited", requestID(r), clientIP, nil)
		}
		writeRetryAfter(w, wait)
		s.writeError(w, r, http.StatusTooManyRequests, CodeRateLimited, keyWrongMessage)
		return
	}
	w.Header().Set("WWW-Authenticate", `Bearer realm="Redgres"`)
	s.writeError(w, r, http.StatusUnauthorized, CodeUnauthorized, keyInvalidMessage)
}

func writeRetryAfter(w http.ResponseWriter, wait time.Duration) {
	w.Header().Set("Retry-After", strconv.Itoa(int(wait.Seconds())+1))
}

// admit decides who may use an endpoint. It is closed to keys unless the
// catalogue opens it.
func (s *Server) admit(e endpoint) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		isUse := e.isUse
		if isUse == nil {
			isUse = func(*http.Request) bool { return true }
		}
		owner := next
		for _, name := range e.capabilities {
			owner = s.requireCapability(name)(owner)
		}
		owner = s.withSession(owner, isUse)
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			token, byKey := bearerToken(r)
			if !byKey {
				owner.ServeHTTP(w, r)
				return
			}
			key, release, ok := s.authenticateKey(w, r, token)
			if !ok {
				return
			}
			defer release()
			if !e.keys {
				message := e.console
				if message == "" {
					message = consoleOnlyMessage
				}
				s.keyRefused(r, key, "console")
				s.writeError(w, r, http.StatusForbidden, CodeConsoleOnly, message)
				return
			}
			for _, name := range e.capabilities {
				if !key.Can(name) {
					s.keyRefused(r, key, name)
					s.writeErrorFields(w, r, http.StatusForbidden, CodeForbidden, keyCapabilityFormat+name, map[string]string{"capability": name})
					return
				}
			}
			next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), ctxAPIKey{}, key)))
		})
	}
}

// keyRefused records what a key tried, once an hour for each capability.
func (s *Server) keyRefused(r *http.Request, key apikeys.Key, capability string) {
	if s.keyNotices.first(key.ID+"|refused|"+capability, time.Now(), keyRefusedNotice) {
		_ = s.audit.Record(key.Actor(), "apikey.refused", key.Name, "failure", requestID(r), requestClientIP(r), map[string]any{"name": key.Name, "capability": capability})
	}
}

type addressNote int

const (
	addressSeen addressNote = iota
	addressNew
	addressTooMany
)

// keyAddressBook knows from where each key was used in the last day. A restart
// forgets it.
type keyAddressBook struct {
	mu   sync.Mutex
	keys map[string]*keyAddressDay
}

type keyAddressDay struct {
	start   time.Time
	seen    map[string]bool
	tooMany bool
}

func (b *keyAddressBook) note(id, address string, now time.Time) addressNote {
	address = addressOwner(address)
	b.mu.Lock()
	defer b.mu.Unlock()
	day := b.keys[id]
	if day == nil || now.Sub(day.start) >= keyUseNotice {
		for other, old := range b.keys {
			if now.Sub(old.start) >= keyUseNotice {
				delete(b.keys, other)
			}
		}
		if b.keys == nil {
			b.keys = map[string]*keyAddressDay{}
		}
		day = &keyAddressDay{start: now, seen: map[string]bool{}}
		b.keys[id] = day
	}
	switch {
	case day.seen[address] || day.tooMany:
		return addressSeen
	case len(day.seen) >= keyUseAddresses:
		day.tooMany = true
		return addressTooMany
	}
	day.seen[address] = true
	return addressNew
}

// addressOwner is what one customer of a provider has: an IPv4 address, or the
// first half of an IPv6 address, whose second half anyone can change at will.
func addressOwner(address string) string {
	ip, err := netip.ParseAddr(address)
	if err != nil || ip.Is4() || ip.Is4In6() {
		return address
	}
	network, err := ip.Prefix(64)
	if err != nil {
		return address
	}
	return network.String()
}

// keyLimiter counts what each key does. A restart forgets it.
type keyLimiter struct {
	mu   sync.Mutex
	keys map[string]*keyWindow
}

type keyWindow struct {
	start   time.Time
	count   int
	running int
}

// take admits one request. A nil release means no, and says how long to wait.
func (l *keyLimiter) take(id string, now time.Time) (release func(), wait time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.keys == nil {
		l.keys = map[string]*keyWindow{}
	}
	use := l.keys[id]
	if use == nil {
		for other, idle := range l.keys {
			if idle.running == 0 && now.Sub(idle.start) >= keyRateWindow {
				delete(l.keys, other)
			}
		}
		use = &keyWindow{start: now}
		l.keys[id] = use
	}
	if now.Sub(use.start) >= keyRateWindow {
		use.start, use.count = now, 0
	}
	if use.count >= keyRateLimit {
		return nil, use.start.Add(keyRateWindow).Sub(now)
	}
	if use.running >= keyConcurrent {
		return nil, time.Second
	}
	use.count++
	use.running++
	return func() {
		l.mu.Lock()
		defer l.mu.Unlock()
		use.running--
	}, 0
}

const maxCounted = 4096

// countWindow counts events for each name, such as wrong keys for each client
// address, and starts again when the window is over.
type countWindow struct {
	mu   sync.Mutex
	seen map[string]*keyWindow
}

// add counts one event. It returns how many there are in this window, and how
// long the window goes on.
func (c *countWindow) add(name string, now time.Time, window time.Duration) (count int, left time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.seen == nil {
		c.seen = map[string]*keyWindow{}
	}
	seen := c.seen[name]
	if seen == nil || now.Sub(seen.start) >= window {
		if len(c.seen) >= maxCounted {
			for other, old := range c.seen {
				if now.Sub(old.start) >= window {
					delete(c.seen, other)
				}
			}
			if len(c.seen) >= maxCounted {
				clear(c.seen)
			}
		}
		seen = &keyWindow{start: now}
		c.seen[name] = seen
	}
	seen.count++
	return seen.count, seen.start.Add(window).Sub(now)
}
