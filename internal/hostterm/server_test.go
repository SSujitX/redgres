package hostterm

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SSujitX/redgres/internal/auth"
	"github.com/SSujitX/redgres/internal/roothelper"
)

var caller = Caller{Actor: "admin", Client: "198.51.100.7"}

type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

type helper struct {
	*Server
	Client
	log    *syncBuffer
	served chan error
	stop   context.CancelFunc

	mu     sync.Mutex
	shells []*fakeShell
}

func (h *helper) last() *fakeShell {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.shells[len(h.shells)-1]
}

// startHelper runs the server on a socket of its own, with shells the test plays.
func startHelper(t *testing.T, change func(*Server)) *helper {
	t.Helper()
	// Not t.TempDir: the path of a socket is limited to about 100 bytes.
	dir, err := os.MkdirTemp("", "rt")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	path := filepath.Join(dir, "s")
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	h := &helper{log: &syncBuffer{}, served: make(chan error, 1), Client: Client{Path: path}}
	h.Server = NewServer(newPasswords(t), slog.New(slog.NewJSONHandler(h.log, nil)))
	h.Check = func(*net.UnixConn) error { return nil }
	h.Start = func(cols, rows int) (Shell, error) {
		sh := newFakeShell()
		_ = sh.Resize(cols, rows)
		h.mu.Lock()
		defer h.mu.Unlock()
		h.shells = append(h.shells, sh)
		return sh, nil
	}
	if change != nil {
		change(h.Server)
	}
	ctx, stop := context.WithCancel(context.Background())
	h.stop = stop
	go func() { h.served <- h.Serve(ctx, listener) }()
	t.Cleanup(func() {
		stop()
		select {
		case <-h.served:
		case <-time.After(10 * time.Second):
			t.Error("the helper does not stop")
		}
	})
	return h
}

func (h *helper) mustOpen(t *testing.T) Opened {
	t.Helper()
	opened, err := h.Open(context.Background(), caller, owner, goodPassword, 120, 32)
	if err != nil {
		t.Fatal(err)
	}
	return opened
}

func (h *helper) mustAttach(t *testing.T, key string, after int64) *Stream {
	t.Helper()
	stream, err := h.Attach(context.Background(), caller, owner, key, 120, 32, after)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(stream.Close)
	return stream
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(30 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatalf("%s did not happen", what)
}

func readOutput(t *testing.T, s *Stream, size int) string {
	t.Helper()
	var got strings.Builder
	for got.Len() < size {
		event, err := s.Next()
		if err != nil || event.Output == nil {
			t.Fatalf("after %q: %+v, %v", got.String(), event, err)
		}
		got.Write(event.Output)
	}
	return got.String()
}

func TestHelperCarriesAShell(t *testing.T) {
	t.Parallel()
	h := startHelper(t, nil)
	ctx := context.Background()

	status, err := h.Status(ctx)
	if err != nil || status.State != StateReady || status.User != "root" || status.Session != nil {
		t.Fatalf("status = %+v, %v", status, err)
	}
	opened := h.mustOpen(t)
	if opened.Resumed || len(opened.Key) != 43 || opened.StartedAt.IsZero() {
		t.Fatalf("opened = %+v", opened)
	}
	sh := h.last()
	_, _ = sh.print.Write([]byte("root@db1:~# "))
	stream := h.mustAttach(t, opened.Key, 0)
	if stream.EndsAt.Sub(stream.StartedAt) != 24*time.Hour {
		t.Fatalf("stream = %+v", stream)
	}
	if got := readOutput(t, stream, 12); got != "root@db1:~# " {
		t.Fatalf("page shows %q", got)
	}
	if err := stream.Drawn(12); err != nil {
		t.Fatal(err)
	}
	if err := stream.Resize(80, 24); err != nil {
		t.Fatal(err)
	}
	if err := stream.Input([]byte("uptime\r")); err != nil {
		t.Fatal(err)
	}
	eventually(t, "typing", func() bool { return sh.input() == "uptime\r" })
	sh.mu.Lock()
	size := sh.size
	sh.mu.Unlock()
	if size != [2]int{80, 24} {
		t.Fatalf("size = %v", size)
	}
	if status, _ = h.Status(ctx); status.Session == nil || !status.Session.Attached || status.Session.Busy {
		t.Fatalf("session = %+v", status.Session)
	}

	// The network goes. The same key brings the page back.
	stream.Close()
	eventually(t, "the loss", func() bool {
		status, _ := h.Status(ctx)
		return status.Session != nil && !status.Session.Attached
	})
	stream = h.mustAttach(t, opened.Key, 12)
	if stream.Offset != 12 || stream.Replay != 0 || stream.Reset {
		t.Fatalf("stream = %+v", stream)
	}

	// Opening on another page takes the shell over.
	second := h.mustOpen(t)
	if !second.Resumed || !second.StartedAt.Equal(opened.StartedAt) {
		t.Fatalf("second = %+v", second)
	}
	if event, err := stream.Next(); err != nil || event.Closed == nil || event.Closed.Reason != ReasonReplaced {
		t.Fatalf("event = %+v, %v", event, err)
	}
	if _, err := h.Attach(ctx, caller, owner, opened.Key, 80, 24, 0); !errors.Is(err, ErrKey) {
		t.Fatalf("old key: %v", err)
	}
	if _, err := h.Attach(ctx, caller, "someone-else", second.Key, 80, 24, 0); !errors.Is(err, ErrKey) {
		t.Fatalf("key of another session: %v", err)
	}

	stream = h.mustAttach(t, second.Key, 0)
	if ended, err := h.End(ctx, caller); err != nil || !ended {
		t.Fatalf("end = %v, %v", ended, err)
	}
	readOutput(t, stream, 12)
	if event, err := stream.Next(); err != nil || event.Closed == nil || event.Closed.Reason != ReasonEnded {
		t.Fatalf("event = %+v, %v", event, err)
	}
	if ended, err := h.End(ctx, caller); err != nil || ended {
		t.Fatalf("second end = %v, %v", ended, err)
	}
	// The next one is a new shell.
	if third := h.mustOpen(t); third.Resumed {
		t.Fatal("the ended shell was opened again")
	}

	journal := h.log.String()
	for _, want := range []string{"terminal opened", "terminal connected", "terminal end requested", "198.51.100.7", `"resumed":true`} {
		if !strings.Contains(journal, want) {
			t.Fatalf("journal misses %q:\n%s", want, journal)
		}
	}
	for _, secret := range []string{goodPassword, opened.Key, second.Key, "uptime", "db1:~#", owner} {
		if strings.Contains(journal, secret) {
			t.Fatalf("journal holds %q:\n%s", secret, journal)
		}
	}
}

func TestHelperRefuses(t *testing.T) {
	t.Parallel()
	h := startHelper(t, nil)
	ctx := context.Background()
	for range freeAttempts {
		if _, err := h.Open(ctx, caller, owner, "wrong password", 80, 24); !errors.Is(err, ErrPassword) {
			t.Fatalf("err = %v", err)
		}
	}
	var locked LockedError
	if _, err := h.Open(ctx, caller, owner, goodPassword, 80, 24); !errors.As(err, &locked) || locked.Wait <= 50*time.Second || locked.Wait > time.Minute {
		t.Fatalf("err = %v, wait %v", err, locked.Wait)
	}
	if status, err := h.Status(ctx); err != nil || status.WaitSeconds < 50 || status.WaitSeconds > 60 {
		t.Fatalf("status = %+v, %v", status, err)
	}
	if len(h.shells) != 0 {
		t.Fatal("a refused opening started a shell")
	}
	if journal := h.log.String(); strings.Count(journal, `"reason":"password"`) != 5 || !strings.Contains(journal, `"reason":"locked"`) {
		t.Fatalf("journal:\n%s", journal)
	}
	if err := h.Passwords.Remove(); err != nil {
		t.Fatal(err)
	}
	if status, err := h.Status(ctx); err != nil || status.State != StateOff {
		t.Fatalf("status = %+v, %v", status, err)
	}
	if _, err := h.Open(ctx, caller, owner, goodPassword, 80, 24); !errors.Is(err, ErrOff) {
		t.Fatalf("err = %v", err)
	}
}

func TestHelperIgnoresNonsense(t *testing.T) {
	t.Parallel()
	h := startHelper(t, nil)
	for name, line := range map[string]string{
		"unknown call":        `{"op":"exec","password":"x"}`,
		"no call":             `{}`,
		"unknown field":       `{"op":"status","command":"id"}`,
		"no session":          `{"op":"open","password":"` + goodPassword + `","cols":80,"rows":24}`,
		"no size":             `{"op":"open","password":"` + goodPassword + `","owner":"x"}`,
		"not JSON":            `GET / HTTP/1.1`,
		"no new password":     `{"op":"password","password":"` + goodPassword + `"}`,
		"a weak new password": `{"op":"password","password":"` + goodPassword + `","new_password":"short"}`,
	} {
		conn, err := roothelper.Dial(context.Background(), h.Path)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = io.WriteString(conn, line+"\n")
		reply, err := bufio.NewReader(conn).ReadString('\n')
		_ = conn.Close()
		if err != nil || !strings.Contains(reply, `"refused":"request"`) {
			t.Fatalf("%s: %q, %v", name, reply, err)
		}
	}
	if len(h.shells) != 0 {
		t.Fatal("nonsense started a shell")
	}
	if err := h.Passwords.Check(goodPassword, time.Now()); err != nil {
		t.Fatalf("nonsense changed the password: %v", err)
	}

	opened := h.mustOpen(t)
	for name, frame := range map[string][]byte{
		"unknown kind":    {'z', 0, 0, 0, 0},
		"too long":        {frameInput, 0, 2, 0, 0},
		"size too small":  {frameResize, 0, 0, 0, 4, 0, 1, 0, 0},
		"half a size":     {frameResize, 0, 0, 0, 2, 0, 80},
		"negative offset": {frameAck, 0, 0, 0, 8, 255, 0, 0, 0, 0, 0, 0, 0},
	} {
		stream := h.mustAttach(t, opened.Key, 0)
		if _, err := stream.conn.Write(frame); err != nil {
			t.Fatal(err)
		}
		if event, err := stream.Next(); err == nil {
			t.Fatalf("%s: the stream goes on with %+v", name, event)
		}
	}
}

func TestHelperChecksTheCaller(t *testing.T) {
	t.Parallel()
	h := startHelper(t, func(s *Server) {
		s.Check = func(*net.UnixConn) error { return roothelper.ErrCaller }
	})
	if _, err := h.Status(context.Background()); !errors.Is(err, roothelper.ErrUnavailable) {
		t.Fatalf("err = %v", err)
	}
	if err := h.ChangePassword(context.Background(), caller, goodPassword, "the next long password"); !errors.Is(err, roothelper.ErrUnavailable) {
		t.Fatalf("err = %v", err)
	}
	if err := h.Passwords.Check(goodPassword, time.Now()); err != nil {
		t.Fatalf("a stranger changed the password: %v", err)
	}
	eventually(t, "the journal entry", func() bool { return strings.Contains(h.log.String(), "terminal caller refused") })
}

func TestLockSendsThePageAway(t *testing.T) {
	t.Parallel()
	h := startHelper(t, nil)
	opened := h.mustOpen(t)
	stream := h.mustAttach(t, opened.Key, 0)
	if err := h.Lock(context.Background(), caller); err != nil {
		t.Fatal(err)
	}
	if event, err := stream.Next(); err != nil || event.Closed == nil || event.Closed.Reason != ReasonLocked {
		t.Fatalf("event = %+v, %v", event, err)
	}
	if _, err := h.Attach(context.Background(), caller, owner, opened.Key, 80, 24, 0); !errors.Is(err, ErrKey) {
		t.Fatalf("err = %v", err)
	}
	if !h.mustOpen(t).Resumed {
		t.Fatal("the shell did not go on")
	}
}

func TestChangePassword(t *testing.T) {
	t.Parallel()
	const next = "the next long password"
	h := startHelper(t, nil)
	ctx := context.Background()
	opened := h.mustOpen(t)
	stream := h.mustAttach(t, opened.Key, 0)

	if err := h.ChangePassword(ctx, caller, "wrong password", next); !errors.Is(err, ErrPassword) {
		t.Fatalf("err = %v", err)
	}
	if err := h.Passwords.Check(goodPassword, time.Now()); err != nil {
		t.Fatalf("a wrong password changed it: %v", err)
	}
	if err := h.ChangePassword(ctx, caller, goodPassword, next); err != nil {
		t.Fatal(err)
	}
	if event, err := stream.Next(); err != nil || event.Closed == nil || event.Closed.Reason != ReasonLocked {
		t.Fatalf("event = %+v, %v", event, err)
	}
	if _, err := h.Open(ctx, caller, owner, goodPassword, 80, 24); !errors.Is(err, ErrPassword) {
		t.Fatalf("the old password: %v", err)
	}
	if again, err := h.Open(ctx, caller, owner, next, 80, 24); err != nil || !again.Resumed {
		t.Fatalf("the shell did not go on: %+v, %v", again, err)
	}

	for range freeAttempts {
		if err := h.ChangePassword(ctx, caller, "wrong password", goodPassword); !errors.Is(err, ErrPassword) {
			t.Fatal(err)
		}
	}
	var locked LockedError
	if err := h.ChangePassword(ctx, caller, next, goodPassword); !errors.As(err, &locked) || locked.Wait <= 0 {
		t.Fatalf("after five wrong ones: %v", err)
	}
	if _, err := h.Open(ctx, caller, owner, next, 80, 24); !errors.As(err, &locked) {
		t.Fatalf("the opening has a count of its own: %v", err)
	}

	if err := h.Passwords.Remove(); err != nil {
		t.Fatal(err)
	}
	if err := h.ChangePassword(ctx, caller, next, goodPassword); !errors.Is(err, ErrOff) {
		t.Fatalf("while it is off: %v", err)
	}
	if _, err := h.Passwords.On(); !errors.Is(err, ErrOff) {
		t.Fatal("a change turned the terminal on")
	}
	journal := h.log.String()
	for _, want := range []string{"terminal password changed", "terminal password change refused", `"reason":"locked"`} {
		if !strings.Contains(journal, want) {
			t.Fatalf("the journal lacks %s:\n%s", want, journal)
		}
	}
	if strings.Contains(journal, goodPassword) || strings.Contains(journal, next) {
		t.Fatal("the journal holds a password")
	}
}

// Written as JSON, such a password is six times as long.
func TestLongestPasswordsFitIntoACall(t *testing.T) {
	t.Parallel()
	h := startHelper(t, nil)
	first, second := strings.Repeat("<", auth.MaxPasswordBytes), strings.Repeat(">", auth.MaxPasswordBytes)
	if err := h.Passwords.Set(first, time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := h.ChangePassword(context.Background(), caller, first, second); err != nil {
		t.Fatal(err)
	}
}

// The web process can hold every connection, so that no command from the server
// gets through. The password file still rules.
func TestPasswordFileRulesWithoutACall(t *testing.T) {
	t.Parallel()
	h := startHelper(t, func(s *Server) { s.limits.tick = 10 * time.Millisecond })
	opened := h.mustOpen(t)
	stream := h.mustAttach(t, opened.Key, 0)
	if err := h.Passwords.Set("another long terminal password", time.Now().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	if event, err := stream.Next(); err != nil || event.Closed == nil || event.Closed.Reason != ReasonLocked {
		t.Fatalf("after a new password: event = %+v, %v", event, err)
	}
	if h.last().gone() {
		t.Fatal("a new password ended the shell")
	}
	if err := h.Passwords.Remove(); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the end of the shell", func() bool {
		h.Server.mu.Lock() // h.mu is the one of the shells
		defer h.Server.mu.Unlock()
		return h.session == nil
	})
}

func TestSignedOutPageCannotComeBack(t *testing.T) {
	t.Parallel()
	h := startHelper(t, nil)
	opened := h.mustOpen(t)
	stream := h.mustAttach(t, opened.Key, 0)
	stream.Lock()
	stream.Close()
	eventually(t, "the loss", func() bool {
		status, _ := h.Status(context.Background())
		return status.Session != nil && !status.Session.Attached
	})
	if _, err := h.Attach(context.Background(), caller, owner, opened.Key, 80, 24, 0); !errors.Is(err, ErrKey) {
		t.Fatalf("err = %v", err)
	}
}

func TestStoppedHelperTellsThePage(t *testing.T) {
	t.Parallel()
	h := startHelper(t, nil)
	stream := h.mustAttach(t, h.mustOpen(t).Key, 0)
	h.stop()
	if event, err := stream.Next(); err != nil || event.Closed == nil || event.Closed.Reason != ReasonEnded {
		t.Fatalf("event = %+v, %v", event, err)
	}
	if err := <-h.served; err != nil {
		t.Fatal(err)
	}
	h.served <- nil
	if !h.last().gone() {
		t.Fatal("the shell was left behind")
	}
}

func TestIdleHelperGoes(t *testing.T) {
	t.Parallel()
	h := startHelper(t, func(s *Server) {
		s.limits.tick, s.limits.idleExit = 10*time.Millisecond, 300*time.Millisecond
	})
	h.mustOpen(t)
	time.Sleep(500 * time.Millisecond)
	if len(h.served) != 0 {
		t.Fatal("the helper left its shell")
	}
	h.last().exit(0)
	select {
	case err := <-h.served:
		if err != nil {
			t.Fatal(err)
		}
		h.served <- nil
	case <-time.After(5 * time.Second):
		t.Fatal("the helper stays without anything to do")
	}
}

func TestFewConnectionsAtATime(t *testing.T) {
	t.Parallel()
	h := startHelper(t, func(s *Server) { s.limits.connections = 2 })
	var held []net.Conn
	for range 2 {
		conn, err := roothelper.Dial(context.Background(), h.Path)
		if err != nil {
			t.Fatal(err)
		}
		held = append(held, conn)
	}
	eventually(t, "a refused connection", func() bool {
		_, err := h.Status(context.Background())
		return errors.Is(err, roothelper.ErrUnavailable)
	})
	for _, conn := range held {
		_ = conn.Close()
	}
	eventually(t, "the next answer", func() bool {
		_, err := h.Status(context.Background())
		return err == nil
	})
}
