// Package bootstrap provides the temporary HTTP listener for the first setup of
// the console (PRD OPS-008, ADR-012). It binds a public address until Close or
// Shutdown ends it, or its timer. Only a listener that answers nobody but chosen
// addresses can do without the timer (ADR-024).
package bootstrap

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/SSujitX/redgres/internal/lastanswer"
)

// DefaultTTL is the hard-cap auto-close used when the caller supplies a
// non-positive TTL.
const DefaultTTL = 30 * time.Minute

// Listener is a temporary HTTP listener for first-run bootstrap.
//
// Start binds the configured address, arms the hard-cap timer (so the exposure
// window is measured from bind, not construction), and serves handler. Close
// force-closes the listener immediately (dropping active connections) and is
// idempotent. The timer calls Close after ttl as a failsafe; NoLimit is the only
// way to go without it.
type Listener struct {
	server  *lastanswer.Server
	ttl     time.Duration
	noLimit bool

	mu       sync.Mutex
	addr     string
	listener net.Listener
	closed   bool
	timer    *time.Timer

	closeOnce sync.Once
	closeErr  error

	sqlitePath string
	sources    []netip.Prefix
	listen     func(network, address string) (net.Listener, error)
}

// New prepares a bootstrap listener. A non-positive ttl falls back to
// DefaultTTL. The hard-cap timer is armed by Start, not here, so the exposure
// clock starts when the port opens.
func New(handler http.Handler, addr string, ttl time.Duration) *Listener {
	if ttl <= 0 {
		ttl = DefaultTTL
	}
	return &Listener{
		server: lastanswer.New(&http.Server{
			Handler:           handler,
			ReadHeaderTimeout: 5 * time.Second,
			ReadTimeout:       15 * time.Second,
			WriteTimeout:      30 * time.Second,
			IdleTimeout:       60 * time.Second,
			MaxHeaderBytes:    16 << 10,
		}),
		addr:   addr,
		ttl:    ttl,
		listen: net.Listen,
	}
}

// Start binds addr, arms the hard-cap timer (but see NoLimit), and serves handler
// in a goroutine. It fails closed: on a bind error it returns without arming a
// timer or binding any fallback address.
func (l *Listener) Start() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closed {
		return errors.New("bootstrap listener already closed")
	}
	ln, err := l.listen("tcp", l.addr)
	if err != nil {
		return err
	}
	l.listener = ln
	l.addr = ln.Addr().String()
	if len(l.sources) > 0 {
		ln = sourceFilter{Listener: ln, allowed: l.sources}
	}
	sqlitePath := l.sqlitePath
	// Arm the timer only now that the port is open: the exposure window is the
	// port-open window. The timer is stored under mu so the callback observes a
	// synchronized value. TTL persist writes the closed sentinel so a later
	// systemd restart cannot reopen :8989 (process SIGTERM Close does not).
	if limit := l.limit(); limit > 0 {
		l.timer = time.AfterFunc(limit, func() {
			_ = closeByTime(sqlitePath)
			_ = l.Close()
		})
	}
	go func() { _ = l.server.Serve(ln) }()
	return nil
}

// Restrict limits the listener to these sources plus loopback. It is a second
// lock behind the host firewall, which a server may not have at all. Call it
// before Start; no sources means unrestricted.
func (l *Listener) Restrict(sources []netip.Prefix) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.sources = sources
}

// ListenWith takes the port from listen in the place of net.Listen, because root may hold it
// (ADR-038). Call it before Start.
func (l *Listener) ListenWith(listen func(network, address string) (net.Listener, error)) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.listen = listen
}

// NoLimit takes the timer away from a listener that Restrict limits to chosen
// addresses. One that answers everybody keeps its timer all the same. Call it
// before Start.
func (l *Listener) NoLimit() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.noLimit = true
}

// Limit is how long Start leaves the listener open. Zero is no limit.
func (l *Listener) Limit() time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.limit()
}

func (l *Listener) limit() time.Duration {
	if l.noLimit && len(l.sources) > 0 {
		return 0
	}
	return l.ttl
}

// OpenToAll reports whether Restrict chose nobody.
func (l *Listener) OpenToAll() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.sources) == 0
}

// sourceFilter drops connections by TCP peer address, before any HTTP parsing
// and before a header could claim a different client.
type sourceFilter struct {
	net.Listener
	allowed []netip.Prefix
}

func (f sourceFilter) Accept() (net.Conn, error) {
	for {
		conn, err := f.Listener.Accept()
		if err != nil {
			return nil, err
		}
		if f.permits(conn.RemoteAddr()) {
			return conn, nil
		}
		_ = conn.Close()
	}
}

func (f sourceFilter) permits(remote net.Addr) bool {
	tcp, ok := remote.(*net.TCPAddr)
	if !ok {
		return false
	}
	ip := tcp.AddrPort().Addr().Unmap().WithZone("")
	if ip.IsLoopback() {
		return true
	}
	for _, prefix := range f.allowed {
		if prefix.Contains(ip) {
			return true
		}
	}
	return false
}

const (
	closedMarkerName = "bootstrap.closed"
	ufwRequestName   = "bootstrap-ufw-remove.requested"
)

// SetSQLitePath records the control-state path so the TTL callback can persist
// "already closed" next to SQLite. Process Close/SIGTERM does not persist.
func (l *Listener) SetSQLitePath(sqlitePath string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.sqlitePath = sqlitePath
}

// ClosedMarkerPath is the sentinel next to the SQLite file.
func ClosedMarkerPath(sqlitePath string) string {
	if sqlitePath == "" {
		return ""
	}
	return filepath.Join(filepath.Dir(sqlitePath), closedMarkerName)
}

// UFWRemoveRequestPath is the systemd path-unit trigger next to SQLite.
func UFWRemoveRequestPath(sqlitePath string) string {
	if sqlitePath == "" {
		return ""
	}
	return filepath.Join(filepath.Dir(sqlitePath), ufwRequestName)
}

// MarkerPresent reports whether a closed sentinel exists. Any existing
// filesystem object counts so a restart cannot reopen the public port.
func MarkerPresent(sqlitePath string) bool {
	path := ClosedMarkerPath(sqlitePath)
	if path == "" {
		return false
	}
	_, err := os.Lstat(path)
	return err == nil
}

// WriteClosedState writes the UFW-remove request and the closed sentinel. Empty
// sqlitePath is a no-op. Existing files are left in place (idempotent). The settings
// have no address any more when it is called, so they keep the port closed. The
// marker is last: when it is there, the request was written too, and without it the
// next start tries again.
func WriteClosedState(sqlitePath string) error {
	if err := writeState(sqlitePath, ufwRequestName); err != nil {
		return err
	}
	return writeState(sqlitePath, closedMarkerName)
}

// closeByTime writes the same two files when the time is over. The settings still name
// the address then, so the marker alone keeps the port closed after a restart: it comes
// first, and whatever becomes of the request.
func closeByTime(sqlitePath string) error {
	return errors.Join(writeState(sqlitePath, closedMarkerName), writeState(sqlitePath, ufwRequestName))
}

var writeFile = os.WriteFile // a test puts a full disk here

func writeState(sqlitePath, name string) error {
	if sqlitePath == "" {
		return nil
	}
	dir := filepath.Dir(sqlitePath)
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return err
	}
	path := filepath.Join(dir, name)
	if _, err := os.Lstat(path); err == nil {
		return nil
	}
	return writeFile(path, []byte("1\n"), 0o600)
}

// Addr returns the bound address after Start. A ":0" address resolves to the
// actual ephemeral port.
func (l *Listener) Addr() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.addr
}

// Open reports whether the bootstrap port is still accepting connections.
func (l *Listener) Open() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return !l.closed && l.listener != nil
}

// Close force-closes the bootstrap listener and stops the timer. It is
// idempotent and safe to call concurrently (including from the timer). It never
// leaves the port open: it stops the timer, captures the listener, closes the
// server (dropping active connections), and force-closes the listener directly
// even if Serve has not yet registered it.
func (l *Listener) Close() error {
	l.closeOnce.Do(func() {
		l.finishClose(false, context.Background())
	})
	return l.closeErr
}

// Shutdown stops accepting new connections, answers those it has (up to ctx),
// then closes the listener. Prefer this when closing from a
// request served on this listener so the success body can flush. Idempotent with
// Close (whichever runs first wins via closeOnce). The hard-cap timer still uses
// force Close.
func (l *Listener) Shutdown(ctx context.Context) error {
	l.closeOnce.Do(func() {
		l.finishClose(true, ctx)
	})
	return l.closeErr
}

func (l *Listener) finishClose(graceful bool, ctx context.Context) {
	l.mu.Lock()
	if l.timer != nil {
		l.timer.Stop()
		l.timer = nil
	}
	ln := l.listener
	l.listener = nil
	l.closed = true
	l.mu.Unlock()

	var err error
	if graceful {
		err = l.server.Shutdown(ctx)
	} else {
		err = l.server.Close()
	}
	if err != nil && !errors.Is(err, http.ErrServerClosed) {
		l.closeErr = err
	}
	if ln != nil {
		_ = ln.Close()
	}
}
