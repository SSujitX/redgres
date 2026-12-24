package hostterm

import (
	"bytes"
	"errors"
	"io"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"
)

// fakeShell prints and exits when the test says so.
type fakeShell struct {
	printed *io.PipeReader
	print   *io.PipeWriter

	mu     sync.Mutex
	typed  bytes.Buffer
	size   [2]int
	busy   bool
	hungUp bool
	deaf   chan struct{} // while set and open, nothing typed is taken
	code   chan int
}

func newFakeShell() *fakeShell {
	r, w := io.Pipe()
	return &fakeShell{printed: r, print: w, code: make(chan int, 1)}
}

func (f *fakeShell) Read(b []byte) (int, error) { return f.printed.Read(b) }

func (f *fakeShell) Write(b []byte) (int, error) {
	f.mu.Lock()
	deaf := f.deaf
	f.mu.Unlock()
	if deaf != nil {
		<-deaf
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.typed.Write(b)
}

func (f *fakeShell) Resize(cols, rows int) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.size = [2]int{cols, rows}
	return nil
}

func (f *fakeShell) Busy() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.busy
}

func (f *fakeShell) Hangup() {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.hungUp {
		f.hungUp = true
		_ = f.print.CloseWithError(io.EOF)
		f.exit(129)
	}
}

func (f *fakeShell) gone() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.hungUp
}

func (f *fakeShell) Wait() int { return <-f.code }

func (f *fakeShell) exit(code int) {
	select {
	case f.code <- code:
	default:
	}
}

func (f *fakeShell) input() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.typed.String()
}

const owner = "owner-session"

func startSession(t *testing.T, l limits) (*session, *fakeShell) {
	t.Helper()
	sh := newFakeShell()
	s := newSession(sh, l, time.Now())
	go s.run()
	t.Cleanup(func() {
		s.hangup(reasonStopped)
		<-s.done
	})
	return s, sh
}

func mustKey(t *testing.T, s *session) string {
	t.Helper()
	key, err := s.issueKey(owner, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	return key
}

func mustAttach(t *testing.T, s *session, key string, after int64) (*viewer, answer) {
	t.Helper()
	v, reply, err := s.attach(key, owner, after, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	return v, reply
}

// show reads what a page gets until this many bytes have come, and draws them.
func show(t *testing.T, s *session, v *viewer, size int) string {
	t.Helper()
	var got strings.Builder
	for got.Len() < size {
		chunk, skip, closed, gone := s.next(v)
		if chunk == nil {
			t.Fatalf("after %d bytes: skip %d, closed %v, gone %v", got.Len(), skip, closed, gone)
		}
		got.Write(chunk)
		s.drawn(v, v.sent)
	}
	return got.String()
}

func TestPageGoesOnWhereItStopped(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		s, sh := startSession(t, defaultLimits)
		key := mustKey(t, s)
		_, _ = sh.print.Write([]byte("login\r\n"))
		synctest.Wait()

		v, reply := mustAttach(t, s, key, 0)
		if reply.Offset != 0 || reply.Replay != 7 || reply.Reset {
			t.Fatalf("first attach = %+v", reply)
		}
		if got := show(t, s, v, 7); got != "login\r\n" {
			t.Fatalf("page shows %q", got)
		}

		// The connection is lost. The shell prints on.
		s.detach(v, false, time.Now())
		_, _ = sh.print.Write([]byte("more"))
		synctest.Wait()
		v, reply = mustAttach(t, s, key, 7)
		if reply.Offset != 7 || reply.Replay != 4 || reply.Reset {
			t.Fatalf("second attach = %+v", reply)
		}
		if got := show(t, s, v, 4); got != "more" {
			t.Fatalf("page shows %q", got)
		}

		// A position this shell never reached is not trusted.
		s.detach(v, false, time.Now())
		_, reply = mustAttach(t, s, key, 1<<40)
		if reply.Offset != 0 || reply.Replay != 11 || !reply.Reset {
			t.Fatalf("third attach = %+v", reply)
		}
	})
}

func TestKeyWorksForItsPageOnly(t *testing.T) {
	t.Parallel()
	refused := func(t *testing.T, s *session, key, by, when string) {
		t.Helper()
		if _, _, err := s.attach(key, by, 0, time.Now()); !errors.Is(err, errKey) {
			t.Fatalf("%s: err = %v, want a refused key", when, err)
		}
	}
	synctest.Test(t, func(t *testing.T) {
		s, _ := startSession(t, defaultLimits)
		refused(t, s, "", owner, "before any key")
		refused(t, s, "", "", "before any key, without a session")

		key := mustKey(t, s)
		refused(t, s, key, "another-session", "from another console session")
		refused(t, s, key, "", "without a session")
		refused(t, s, key+"A", owner, "with a changed key")

		time.Sleep(61 * time.Second)
		refused(t, s, key, owner, "a minute after opening")

		key = mustKey(t, s)
		v, _ := mustAttach(t, s, key, 0)
		time.Sleep(10 * time.Minute) // attached all the time
		s.detach(v, false, time.Now())
		time.Sleep(119 * time.Second)
		v, _ = mustAttach(t, s, key, 0)
		s.detach(v, false, time.Now())
		time.Sleep(121 * time.Second)
		refused(t, s, key, owner, "two minutes after the connection was lost")

		key = mustKey(t, s)
		v, _ = mustAttach(t, s, key, 0)
		s.detach(v, true, time.Now())
		refused(t, s, key, owner, "after the console session ended")
	})
}

func TestOpeningElsewhereSendsThePageAway(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		s, sh := startSession(t, defaultLimits)
		first := mustKey(t, s)
		v, _ := mustAttach(t, s, first, 0)
		second := mustKey(t, s)
		if _, _, closed, gone := s.next(v); gone || closed == nil || closed.Reason != ReasonReplaced {
			t.Fatalf("closed = %v, gone = %v", closed, gone)
		}
		if s.input(v, []byte("rm"), time.Now()) == nil {
			t.Fatal("the page that was sent away can still type")
		}
		if _, _, err := s.attach(first, owner, 0, time.Now()); !errors.Is(err, errKey) {
			t.Fatalf("old key: err = %v", err)
		}
		next, _ := mustAttach(t, s, second, 0)
		// The old connection is noticed late. It must not disturb the new page.
		s.detach(v, true, time.Now())
		if err := s.input(next, []byte("ls\r"), time.Now()); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		if got := sh.input(); got != "ls\r" {
			t.Fatalf("shell got %q", got)
		}
	})
}

func TestTheSamePageComesBackEarly(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		s, _ := startSession(t, defaultLimits)
		key := mustKey(t, s)
		old, _ := mustAttach(t, s, key, 0)
		fresh, _ := mustAttach(t, s, key, 0)
		if _, _, closed, gone := s.next(old); !gone || closed != nil {
			t.Fatalf("closed = %v, gone = %v", closed, gone)
		}
		s.detach(old, false, time.Now())
		if s.viewer != fresh {
			t.Fatal("the new connection was dropped with the old one")
		}
	})
}

func TestSlowPageHoldsTheShellBackAndThenMissesOutput(t *testing.T) {
	t.Parallel()
	l := defaultLimits
	l.history, l.unseen = 64<<10, 32<<10
	synctest.Test(t, func(t *testing.T) {
		s, sh := startSession(t, l)
		v, _ := mustAttach(t, s, mustKey(t, s), 0)
		printed := make(chan int, 1)
		go func() {
			total := 0
			for range 100 {
				n, _ := sh.print.Write(bytes.Repeat([]byte("x"), 8<<10))
				total += n
			}
			printed <- total
		}()

		// The page takes what it is allowed to and draws nothing.
		got := 0
		for got < l.unseen {
			chunk, _, _, _ := s.next(v)
			got += len(chunk)
		}
		synctest.Wait()
		select {
		case <-printed:
			t.Fatal("the shell did not wait for the page")
		default:
		}
		begin := time.Now()
		total := <-printed
		if waited := time.Since(begin); waited != l.stall {
			t.Fatalf("the shell waited %v, want %v once", waited, l.stall)
		}
		synctest.Wait()
		if len(s.history) > l.history {
			t.Fatalf("history holds %d bytes", len(s.history))
		}

		// One gap, then the rest without another one.
		s.drawn(v, v.sent)
		chunk, skip, _, _ := s.next(v)
		if chunk != nil || skip != s.end-int64(len(s.history)) {
			t.Fatalf("got %d bytes, skip %d", len(chunk), skip)
		}
		s.drawn(v, skip)
		if rest := show(t, s, v, len(s.history)); skip+int64(len(rest)) != int64(total) {
			t.Fatalf("the page ends at %d of %d", skip+int64(len(rest)), total)
		}
	})
}

func TestGapWaitsUntilThePageDraws(t *testing.T) {
	t.Parallel()
	l := defaultLimits
	l.history, l.unseen, l.stall = 64<<10, 32<<10, time.Millisecond
	synctest.Test(t, func(t *testing.T) {
		s, sh := startSession(t, l)
		v, _ := mustAttach(t, s, mustKey(t, s), 0)
		events := make(chan int64, 100)
		go func() {
			for {
				chunk, skip, _, gone := s.next(v)
				if gone {
					return
				}
				if chunk == nil {
					events <- skip
				}
			}
		}()
		for range 100 {
			_, _ = sh.print.Write(bytes.Repeat([]byte("x"), 8<<10))
		}
		synctest.Wait()
		if len(events) != 0 {
			t.Fatalf("a page that draws nothing was sent %d gaps", len(events))
		}
		s.mu.Lock()
		sent := v.sent
		s.mu.Unlock()
		s.drawn(v, sent)
		synctest.Wait()
		if len(events) != 1 {
			t.Fatalf("%d gaps, want 1", len(events))
		}
		s.detach(v, false, time.Now())
	})
}

func TestLastOutputComesBeforeTheEnd(t *testing.T) {
	t.Parallel()
	for name, lasting := range map[string]bool{"terminal closed": false, "background process keeps it open": true} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				s, sh := startSession(t, defaultLimits)
				v, _ := mustAttach(t, s, mustKey(t, s), 0)
				_, _ = sh.print.Write([]byte("bye"))
				if !lasting {
					_ = sh.print.Close()
				}
				sh.exit(3)
				<-s.done
				if got := show(t, s, v, 3); got != "bye" {
					t.Fatalf("page shows %q", got)
				}
				_, _, closed, _ := s.next(v)
				if closed == nil || *closed != (Closed{Reason: ReasonExit, Code: 3}) {
					t.Fatalf("closed = %v", closed)
				}
			})
		})
	}
}

func TestEndedShellSaysWhy(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		s, _ := startSession(t, defaultLimits)
		v, _ := mustAttach(t, s, mustKey(t, s), 0)
		s.hangup(ReasonEnded)
		<-s.done
		if _, _, closed, _ := s.next(v); closed == nil || closed.Reason != ReasonEnded {
			t.Fatalf("closed = %v", closed)
		}
		if !s.over() {
			t.Fatal("an ended shell can be opened again")
		}
	})
}

func TestTypingDoesNotWaitForAProgramThatDoesNotRead(t *testing.T) {
	t.Parallel()
	l := defaultLimits
	l.unread = 1000
	synctest.Test(t, func(t *testing.T) {
		s, sh := startSession(t, l)
		sh.mu.Lock()
		sh.deaf = make(chan struct{})
		sh.mu.Unlock()
		v, _ := mustAttach(t, s, mustKey(t, s), 0)
		chunk := bytes.Repeat([]byte("y"), 600)
		for range 2 { // the first is with the program, the second waits
			if err := s.input(v, chunk, time.Now()); err != nil {
				t.Fatal(err)
			}
			synctest.Wait()
		}
		third := make(chan error, 1)
		go func() { third <- s.input(v, chunk, time.Now()) }()
		synctest.Wait()
		if len(third) != 0 {
			t.Fatal("more than the limit is kept")
		}
		close(sh.deaf)
		if err := <-third; err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		if got := len(sh.input()); got != 1800 {
			t.Fatalf("shell got %d bytes", got)
		}
	})
}

func TestTakingOverReleasesAPageThatWaits(t *testing.T) {
	t.Parallel()
	l := defaultLimits
	l.unread = 10
	synctest.Test(t, func(t *testing.T) {
		s, sh := startSession(t, l)
		sh.mu.Lock()
		sh.deaf = make(chan struct{})
		sh.mu.Unlock()
		defer close(sh.deaf)
		v, _ := mustAttach(t, s, mustKey(t, s), 0)
		stuck := make(chan error, 1)
		go func() {
			for {
				if err := s.input(v, []byte("yyyyyyyy"), time.Now()); err != nil {
					stuck <- err
					return
				}
			}
		}()
		synctest.Wait()
		mustKey(t, s)
		<-stuck
	})
}

func TestTimeLimits(t *testing.T) {
	t.Parallel()
	expect := func(t *testing.T, s *session, want, when string) {
		t.Helper()
		if got := s.expire(time.Now()); got != want {
			t.Fatalf("%s: end = %q, want %q", when, got, want)
		}
	}
	t.Run("page without typing is locked, the shell goes on", func(t *testing.T) {
		t.Parallel()
		synctest.Test(t, func(t *testing.T) {
			s, _ := startSession(t, defaultLimits)
			key := mustKey(t, s)
			v, _ := mustAttach(t, s, key, 0)
			time.Sleep(29 * time.Minute)
			expect(t, s, "", "after 29 minutes")
			_ = s.input(v, []byte("x"), time.Now())
			time.Sleep(29 * time.Minute)
			expect(t, s, "", "29 minutes after the last key")
			if !s.now().Attached {
				t.Fatal("the page was sent away too early")
			}
			time.Sleep(time.Minute)
			expect(t, s, "", "30 minutes after the last key")
			if _, _, closed, _ := s.next(v); closed == nil || closed.Reason != ReasonLocked {
				t.Fatalf("closed = %v", closed)
			}
			s.detach(v, false, time.Now())
			if _, _, err := s.attach(key, owner, 0, time.Now()); !errors.Is(err, errKey) {
				t.Fatalf("the key still works after the lock: %v", err)
			}
		})
	})
	t.Run("idle shell without a page ends", func(t *testing.T) {
		t.Parallel()
		synctest.Test(t, func(t *testing.T) {
			s, sh := startSession(t, defaultLimits)
			v, _ := mustAttach(t, s, mustKey(t, s), 0)
			time.Sleep(3 * time.Minute)
			s.detach(v, false, time.Now())
			sh.mu.Lock()
			sh.busy = true
			sh.mu.Unlock()
			time.Sleep(3 * time.Hour)
			expect(t, s, "", "while a command runs")
			sh.mu.Lock()
			sh.busy = false
			sh.mu.Unlock()
			expect(t, s, reasonIdle, "when the command is done")
		})
	})
	t.Run("every shell ends after a day", func(t *testing.T) {
		t.Parallel()
		synctest.Test(t, func(t *testing.T) {
			s, sh := startSession(t, defaultLimits)
			sh.busy = true
			time.Sleep(24*time.Hour - time.Second)
			expect(t, s, "", "just before")
			time.Sleep(time.Second)
			expect(t, s, ReasonLimit, "after 24 hours")
		})
	})
}
