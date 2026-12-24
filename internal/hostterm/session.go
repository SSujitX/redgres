package hostterm

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"io"
	"sync"
	"time"
)

// Shell is a process on a pseudo-terminal.
type Shell interface {
	io.ReadWriter
	Resize(cols, rows int) error
	// Busy reports whether a command runs in the foreground.
	Busy() bool
	// Hangup closes the terminal, as a lost line does, and makes sure the shell goes.
	Hangup()
	// Wait returns the exit code once the shell is gone.
	Wait() int
}

// limits are the times and sizes of ADR-016. Tests shorten them.
type limits struct {
	attachFirst time.Duration // from opening to the first stream
	attachAgain time.Duration // from a lost connection to the next stream
	untyped     time.Duration // without typing, until the password is needed again
	unattended  time.Duration // without a page, until an idle shell ends
	total       time.Duration
	idleExit    time.Duration // without a shell, until the helper itself ends
	tick        time.Duration
	stall       time.Duration // a page that does not draw holds the shell back this long
	drain       time.Duration // output after the shell has ended
	handshake   time.Duration
	frameWrite  time.Duration
	stop        time.Duration // for the shell to go when the helper is stopped
	history     int           // bytes kept for a page that comes back
	unseen      int           // bytes sent ahead of what the page has drawn
	unread      int           // bytes typed ahead of what the shell has read
	connections int
}

var defaultLimits = limits{
	attachFirst: time.Minute,
	attachAgain: 2 * time.Minute,
	untyped:     30 * time.Minute,
	unattended:  time.Hour,
	total:       24 * time.Hour,
	idleExit:    time.Minute,
	tick:        5 * time.Second,
	stall:       5 * time.Second,
	drain:       250 * time.Millisecond,
	handshake:   10 * time.Second,
	frameWrite:  30 * time.Second,
	stop:        6 * time.Second,
	history:     1 << 20,
	unseen:      512 << 10,
	unread:      256 << 10,
	connections: 16,
}

// session is the one shell that can be open, with the output a page may still
// need and the page that shows it.
type session struct {
	limits  limits
	shell   Shell
	started time.Time

	mu      sync.Mutex
	changed *sync.Cond

	// history holds the output up to position end.
	history []byte
	end     int64

	keyHash  [sha256.Size]byte
	owner    string
	keyUntil time.Time // zero while a page is attached
	keyGood  bool

	viewer     *viewer
	unattended time.Time // since when no page is attached
	typed      time.Time
	pending    []byte // typed, and not yet taken by the shell

	leaving bool    // the shell is gone or going: nothing waits any more
	closed  *Closed // why the shell ended; the page gets it after the output
	done    chan struct{}
}

// viewer is the stream of one page. Its fields are guarded by the session.
type viewer struct {
	sent, drawn int64
	stalled     bool
	bye         *Closed // why this page has to go although the shell goes on
	gone        bool    // the connection is lost
}

var errKey = errors.New("terminal key is not valid")

func newSession(sh Shell, l limits, now time.Time) *session {
	s := &session{limits: l, shell: sh, started: now, unattended: now, typed: now, done: make(chan struct{})}
	s.changed = sync.NewCond(&s.mu)
	return s
}

// run moves the output of the shell into the history until the shell is gone.
// It returns when nothing more will come.
func (s *session) run() Closed {
	defer close(s.done)
	read := make(chan struct{})
	go func() {
		defer close(read)
		buffer := make([]byte, 32<<10)
		for {
			n, err := s.shell.Read(buffer)
			if n > 0 {
				s.output(buffer[:n])
			}
			if err != nil {
				return
			}
		}
	}()
	go s.feed()
	code := s.shell.Wait()
	s.leave("")
	// A process left in the background can keep the terminal open for ever, so
	// the last output of the shell is given a moment and not more.
	select {
	case <-read:
	case <-time.After(s.limits.drain):
	}
	s.shell.Hangup()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed == nil {
		s.closed = &Closed{Reason: ReasonExit, Code: code}
	}
	s.changed.Broadcast()
	return *s.closed
}

func (s *session) output(chunk []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.history = append(s.history, chunk...)
	if over := len(s.history) - s.limits.history; over > 0 {
		// Drops in larger steps, so that a full history is not moved for every chunk.
		if keep := s.limits.history * 3 / 4; len(s.history) > keep {
			over = len(s.history) - keep
		}
		s.history = append(s.history[:0], s.history[over:]...)
	}
	s.end += int64(len(chunk))
	s.changed.Broadcast()
	s.holdBack()
}

// feed hands the shell what was typed. A program that does not read would
// otherwise hold up everything else the page sends.
func (s *session) feed() {
	for {
		s.mu.Lock()
		for len(s.pending) == 0 && !s.leaving {
			s.changed.Wait()
		}
		typed := s.pending
		s.pending = nil
		s.changed.Broadcast()
		leaving := s.leaving
		s.mu.Unlock()
		if leaving {
			return
		}
		if _, err := s.shell.Write(typed); err != nil {
			return
		}
	}
}

// leave releases everything that waits. A reason is kept as the end of the
// shell unless there is one already.
func (s *session) leave(reason string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.leaving = true
	if reason != "" && s.closed == nil {
		s.closed = &Closed{Reason: reason}
	}
	s.changed.Broadcast()
}

// holdBack makes the shell wait for a page that draws slower than it writes.
// A page that has stopped, such as one on a sleeping laptop, does not hold up
// the command: after a while its output is dropped instead.
func (s *session) holdBack() {
	v := s.viewer
	if v == nil || v.stalled || s.end-v.sent <= int64(s.limits.history/2) {
		return
	}
	timer := time.AfterFunc(s.limits.stall, func() {
		s.mu.Lock()
		v.stalled = true
		s.mu.Unlock()
		s.changed.Broadcast()
	})
	defer timer.Stop()
	for s.viewer == v && !v.stalled && !v.gone && v.bye == nil && !s.leaving &&
		s.end-v.sent > int64(s.limits.history/4) {
		s.changed.Wait()
	}
}

// issueKey gives out a key and ends every earlier one. A page that is attached
// is told that the shell was opened elsewhere.
func (s *session) issueKey(owner string, now time.Time) (string, error) {
	raw := make([]byte, keyBytes)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	key := base64.RawURLEncoding.EncodeToString(raw)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.dismiss(ReasonReplaced, now)
	s.keyHash, s.owner, s.keyGood = sha256.Sum256([]byte(key)), owner, true
	s.keyUntil = now.Add(s.limits.attachFirst)
	s.typed = now
	return key, nil
}

// attach gives the shell to the page that has the key. It answers with the
// position the stream starts at and how much of it is old output.
func (s *session) attach(key, owner string, after int64, now time.Time) (*viewer, answer, error) {
	hash := sha256.Sum256([]byte(key))
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.keyGood || subtle.ConstantTimeCompare(hash[:], s.keyHash[:]) != 1 || owner == "" ||
		subtle.ConstantTimeCompare([]byte(owner), []byte(s.owner)) != 1 ||
		(!s.keyUntil.IsZero() && now.After(s.keyUntil)) {
		return nil, answer{}, errKey
	}
	if s.viewer != nil {
		// The same page comes back before the loss of its old connection was noticed.
		s.viewer.gone = true
	}
	first := s.end - int64(len(s.history))
	from := after
	if after < first || after > s.end {
		from = first
	}
	v := &viewer{sent: from, drawn: from}
	s.viewer, s.keyUntil = v, time.Time{}
	s.changed.Broadcast()
	return v, answer{
		Offset: from, Replay: s.end - from, Reset: from != after,
		StartedAt: s.started, EndsAt: s.started.Add(s.limits.total),
	}, nil
}

// next waits for something to send to this page. Exactly one of the results is
// set: output, a new position after dropped output, or the end.
func (s *session) next(v *viewer) (chunk []byte, skip int64, closed *Closed, gone bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for {
		if v.gone || s.viewer != v {
			return nil, 0, v.bye, true
		}
		if v.bye != nil {
			return nil, 0, v.bye, false
		}
		if v.sent < s.end && v.sent-v.drawn < int64(s.limits.unseen) {
			// The page confirms the new position like output it has drawn, so a
			// page that has stopped is not sent one gap after the other.
			if first := s.end - int64(len(s.history)); v.sent < first {
				v.sent = first
				return nil, first, nil, false
			}
			waiting := s.history[len(s.history)-int(s.end-v.sent):]
			chunk = append([]byte(nil), waiting[:min(len(waiting), 32<<10)]...)
			v.sent += int64(len(chunk))
			s.changed.Broadcast()
			return chunk, 0, nil, false
		}
		if s.closed != nil {
			return nil, 0, s.closed, false
		}
		s.changed.Wait()
	}
}

func (s *session) drawn(v *viewer, offset int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if offset > v.drawn && offset <= v.sent {
		v.drawn, v.stalled = offset, false
		s.changed.Broadcast()
	}
}

// input takes what the page typed. It is refused once the page has to go.
func (s *session) input(v *viewer, typed []byte, now time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for {
		if s.viewer != v || v.gone || v.bye != nil || s.leaving {
			return errKey
		}
		if len(s.pending) == 0 || len(s.pending)+len(typed) <= s.limits.unread {
			break
		}
		s.changed.Wait()
	}
	s.typed = now
	s.pending = append(s.pending, typed...)
	s.changed.Broadcast()
	return nil
}

func (s *session) resize(v *viewer, cols, rows int) {
	s.mu.Lock()
	ok := s.viewer == v && !v.gone && v.bye == nil
	s.mu.Unlock()
	if ok {
		_ = s.shell.Resize(cols, rows)
	}
}

// detach notes that the connection of this page is gone. Its key stays good
// for a while, unless the page was sent away or the shell is locked.
func (s *session) detach(v *viewer, lock bool, now time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v.gone = true
	if s.viewer != v {
		return
	}
	s.viewer, s.unattended = nil, now
	s.keyUntil = now.Add(s.limits.attachAgain)
	if lock {
		s.keyGood = false
	}
	s.changed.Broadcast()
}

// dismiss sends the page away while the shell goes on. The caller holds mu.
func (s *session) dismiss(reason string, now time.Time) {
	s.keyGood = false
	if s.viewer != nil {
		s.viewer.bye = &Closed{Reason: reason}
		s.unattended = now
		s.changed.Broadcast()
	}
}

// lock sends the page away and makes its key useless. The shell goes on.
func (s *session) lock(now time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.dismiss(ReasonLocked, now)
}

// over reports whether this shell can no longer be opened.
func (s *session) over() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.leaving
}

// expire applies the time limits. It answers why the shell has to end, or "".
func (s *session) expire(now time.Time) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if now.Sub(s.started) >= s.limits.total {
		return ReasonLimit
	}
	if s.viewer != nil && s.viewer.bye == nil {
		if now.Sub(s.typed) >= s.limits.untyped {
			s.dismiss(ReasonLocked, now)
		}
		return ""
	}
	if now.Sub(s.unattended) >= s.limits.unattended && !s.shell.Busy() {
		return reasonIdle
	}
	return ""
}

// hangup ends the shell for this reason. run returns when it is gone.
func (s *session) hangup(reason string) {
	s.leave(reason)
	s.shell.Hangup()
}

func (s *session) now() RunningNow {
	busy := s.shell.Busy()
	s.mu.Lock()
	defer s.mu.Unlock()
	return RunningNow{StartedAt: s.started, Attached: s.viewer != nil && s.viewer.bye == nil, Busy: busy}
}
