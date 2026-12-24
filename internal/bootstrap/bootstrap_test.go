package bootstrap

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

func okHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	})
}

func dial(t *testing.T, addr string) {
	t.Helper()
	conn, err := net.DialTimeout("tcp", addr, time.Second)
	if err != nil {
		t.Fatalf("dial %s: %v", addr, err)
	}
	conn.Close()
}

// assertRefused waits briefly until addr stops accepting connections.
func assertRefused(t *testing.T, addr string) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		conn, err := net.DialTimeout("tcp", addr, 200*time.Millisecond)
		if err != nil {
			return
		}
		conn.Close()
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("address %s still accepts connections after close", addr)
}

func TestStartServesAndImmediateClose(t *testing.T) {
	l := New(okHandler(), "127.0.0.1:0", time.Minute)
	if err := l.Start(); err != nil {
		t.Fatalf("Start: %v", err)
	}
	addr := l.Addr()
	if addr == "" || addr == "127.0.0.1:0" {
		t.Fatalf("Addr = %q after Start", addr)
	}
	dial(t, addr)

	if err := l.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	assertRefused(t, addr)

	// Close is idempotent.
	if err := l.Close(); err != nil {
		t.Fatalf("second Close: %v", err)
	}
}

func TestTimerCloses(t *testing.T) {
	l := New(okHandler(), "127.0.0.1:0", 300*time.Millisecond)
	if err := l.Start(); err != nil {
		t.Fatalf("Start: %v", err)
	}
	addr := l.Addr()
	dial(t, addr)
	// The timer must close the listener without an explicit Close.
	assertRefused(t, addr)
}

func TestCloseDropsActiveConnection(t *testing.T) {
	l := New(okHandler(), "127.0.0.1:0", time.Minute)
	if err := l.Start(); err != nil {
		t.Fatalf("Start: %v", err)
	}
	addr := l.Addr()
	conn, err := net.DialTimeout("tcp", addr, time.Second)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}

	start := time.Now()
	if err := l.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("Close blocked %v with an active connection", elapsed)
	}
	conn.Close()
	assertRefused(t, addr)
}

func TestShutdownFinishesInFlightHandler(t *testing.T) {
	if runtime.GOOS == "windows" {
		// Windows can reset the socket when the server closes it right after the
		// response, which discards data the client has not read yet. Redgres
		// serves on Linux, where 600 consecutive runs deliver the body.
		t.Skip("Windows resets the connection on close")
	}
	started := make(chan struct{})
	release := make(chan struct{})
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(started)
		<-release
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"ok":true}`))
	})
	l := New(h, "127.0.0.1:0", time.Minute)
	if err := l.Start(); err != nil {
		t.Fatalf("Start: %v", err)
	}
	addr := l.Addr()

	errCh := make(chan error, 1)
	bodyCh := make(chan []byte, 1)
	go func() {
		resp, err := http.Get("http://" + addr + "/")
		if err != nil {
			errCh <- err
			return
		}
		defer resp.Body.Close()
		b, err := io.ReadAll(resp.Body)
		if err != nil {
			errCh <- err
			return
		}
		if resp.StatusCode != http.StatusOK {
			errCh <- errors.New("unexpected status")
			return
		}
		bodyCh <- b
		errCh <- nil
	}()

	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("handler did not start")
	}

	done := make(chan error, 1)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		done <- l.Shutdown(ctx)
	}()

	time.Sleep(50 * time.Millisecond)
	close(release)

	select {
	case err := <-errCh:
		if err != nil {
			t.Fatalf("client: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("client did not finish")
	}
	select {
	case body := <-bodyCh:
		if string(body) != `{"ok":true}` {
			t.Fatalf("body = %q", body)
		}
	default:
		t.Fatal("missing body")
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Shutdown: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Shutdown did not finish")
	}
	assertRefused(t, addr)
}

func TestStartFailsClosedOnBadAddress(t *testing.T) {
	l := New(okHandler(), "not-a-valid-addr", time.Minute)
	if err := l.Start(); err == nil {
		t.Fatal("Start should fail on an invalid address")
	}
	// Close is safe and idempotent even after a failed Start.
	if err := l.Close(); err != nil {
		t.Fatalf("Close after failed Start: %v", err)
	}
}

func TestTTLDefault(t *testing.T) {
	for _, ttl := range []time.Duration{0, -time.Minute} {
		l := New(okHandler(), "127.0.0.1:0", ttl)
		if l.ttl != DefaultTTL {
			t.Fatalf("New with %s: ttl = %s, want default %s", ttl, l.ttl, DefaultTTL)
		}
		_ = l.Close()
	}
}

func TestNoLimitNeedsChosenAddresses(t *testing.T) {
	const ttl = 200 * time.Millisecond
	chosen := []netip.Prefix{netip.MustParsePrefix("203.0.113.7/32")}
	for name, tc := range map[string]struct {
		sources []netip.Prefix
		noLimit bool
		open    bool
	}{
		"chosen addresses, no limit": {chosen, true, true},
		"chosen addresses":           {chosen, false, false},
		"everybody, no limit":        {nil, true, false},
	} {
		t.Run(name, func(t *testing.T) {
			sqlitePath := filepath.Join(t.TempDir(), "redgres.db")
			l := New(okHandler(), "127.0.0.1:0", ttl)
			l.SetSQLitePath(sqlitePath)
			l.Restrict(tc.sources)
			if tc.noLimit {
				l.NoLimit()
			}
			if err := l.Start(); err != nil {
				t.Fatal(err)
			}
			defer l.Close()
			if !tc.open {
				assertRefused(t, l.Addr())
				return
			}
			time.Sleep(3 * ttl)
			dial(t, l.Addr())
			if !l.Open() || MarkerPresent(sqlitePath) {
				t.Fatalf("open = %v, marker = %v", l.Open(), MarkerPresent(sqlitePath))
			}
			if err := l.Close(); err != nil {
				t.Fatal(err)
			}
			assertRefused(t, l.Addr())
		})
	}
}

func TestTimerNotArmedBeforeStart(t *testing.T) {
	l := New(okHandler(), "127.0.0.1:0", 300*time.Millisecond)
	// Sleep past the TTL before Start: the timer must not fire (or close the
	// listener) until Start has bound the port.
	time.Sleep(400 * time.Millisecond)
	if err := l.Start(); err != nil {
		t.Fatalf("Start after ttl elapsed (timer must arm on Start, not New): %v", err)
	}
	addr := l.Addr()
	dial(t, addr)
	_ = l.Close()
}

func TestWriteClosedStateAndMarkerPresent(t *testing.T) {
	dir := t.TempDir()
	sqlitePath := filepath.Join(dir, "redgres.db")
	if MarkerPresent(sqlitePath) {
		t.Fatal("missing marker must not skip bootstrap")
	}
	if err := WriteClosedState(sqlitePath); err != nil {
		t.Fatalf("WriteClosedState: %v", err)
	}
	if !MarkerPresent(sqlitePath) {
		t.Fatal("marker should be present after WriteClosedState")
	}
	if _, err := os.Lstat(UFWRemoveRequestPath(sqlitePath)); err != nil {
		t.Fatalf("ufw request: %v", err)
	}
	if err := WriteClosedState(sqlitePath); err != nil {
		t.Fatalf("idempotent WriteClosedState: %v", err)
	}
}

// The marker says that the firewall was asked. When the time is over it is also the only
// thing that keeps the port closed, so there it must not wait for the request.
func TestClosingWhenAFileCannotBeWritten(t *testing.T) {
	defer func() { writeFile = os.WriteFile }()
	for _, tc := range []struct {
		name, refused string
		close         func(string) error
		marker, asked bool
	}{
		{"by hand, no request", ufwRequestName, WriteClosedState, false, false},
		{"by hand, no marker", closedMarkerName, WriteClosedState, false, true},
		{"by time, no request", ufwRequestName, closeByTime, true, false},
		{"by time, no marker", closedMarkerName, closeByTime, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sqlitePath := filepath.Join(t.TempDir(), "redgres.db")
			writeFile = func(path string, data []byte, mode os.FileMode) error {
				if filepath.Base(path) == tc.refused {
					return errors.New("no space left on device")
				}
				return os.WriteFile(path, data, mode)
			}
			if err := tc.close(sqlitePath); err == nil {
				t.Error("no error")
			}
			_, err := os.Lstat(UFWRemoveRequestPath(sqlitePath))
			if MarkerPresent(sqlitePath) != tc.marker || (err == nil) != tc.asked {
				t.Errorf("marker %v, request %v", MarkerPresent(sqlitePath), err == nil)
			}
			// The next start, with room on the disk again.
			writeFile = os.WriteFile
			if err := tc.close(sqlitePath); err != nil || !MarkerPresent(sqlitePath) {
				t.Errorf("again: %v, marker %v", err, MarkerPresent(sqlitePath))
			}
		})
	}
}

func TestTimerPersistsClosedState(t *testing.T) {
	dir := t.TempDir()
	sqlitePath := filepath.Join(dir, "redgres.db")
	l := New(okHandler(), "127.0.0.1:0", 200*time.Millisecond)
	l.SetSQLitePath(sqlitePath)
	if err := l.Start(); err != nil {
		t.Fatalf("Start: %v", err)
	}
	assertRefused(t, l.Addr())
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if MarkerPresent(sqlitePath) {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("TTL close did not persist bootstrap.closed")
}

func TestProcessCloseDoesNotPersist(t *testing.T) {
	dir := t.TempDir()
	sqlitePath := filepath.Join(dir, "redgres.db")
	l := New(okHandler(), "127.0.0.1:0", time.Minute)
	l.SetSQLitePath(sqlitePath)
	if err := l.Start(); err != nil {
		t.Fatalf("Start: %v", err)
	}
	if err := l.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if MarkerPresent(sqlitePath) {
		t.Fatal("SIGTERM Close must not persist closed (restart during setup must reopen bootstrap)")
	}
}
