package hostterm

import (
	"bufio"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"log/slog"
	"math"
	"net"
	"os"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/SSujitX/redgres/internal/auth"
	"github.com/SSujitX/redgres/internal/roothelper"
)

const accountName = "root"

// Server is the helper that runs as root. It serves one shell at a time.
type Server struct {
	Passwords Passwords
	// Log goes to the journal, which the web process cannot change. Nothing
	// that is typed or printed is written to it.
	Log *slog.Logger
	// Start opens the shell and Check looks at who calls. Tests replace them.
	Start func(cols, rows int) (Shell, error)
	Check func(*net.UnixConn) error

	limits limits
	now    func() time.Time

	verifying sync.Mutex // one password at a time

	mu      sync.Mutex
	session *session
	since   time.Time // when the password was set that opened the shell last
	open    int       // connections
	idle    time.Time // since when there is neither a shell nor a connection
}

func NewServer(passwords Passwords, log *slog.Logger) *Server {
	return &Server{
		Passwords: passwords, Log: log,
		Start: startShell, Check: roothelper.CheckCaller, limits: defaultLimits, now: time.Now,
	}
}

// Serve answers until ctx ends, or until there has been nothing to do for a
// while: systemd starts the helper again with the next connection.
func (h *Server) Serve(ctx context.Context, listener *net.UnixListener) error {
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	h.idle = h.now()

	var tasks sync.WaitGroup
	tasks.Go(func() {
		defer listener.Close()
		ticker := time.NewTicker(h.limits.tick)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if h.tick() {
					stop()
				}
			}
		}
	})

	var failed error
	for {
		conn, err := listener.AcceptUnix()
		if err != nil {
			if ctx.Err() == nil {
				failed = err
				stop()
			}
			break
		}
		if !h.enter() {
			_ = conn.Close()
			continue
		}
		tasks.Go(func() {
			defer h.leave()
			defer conn.Close()
			// Ends the calls that wait, when the helper is stopped.
			defer context.AfterFunc(ctx, func() { _ = conn.SetDeadline(time.Now().Add(time.Second)) })()
			h.handle(conn)
		})
	}
	h.stopShell()
	tasks.Wait()
	return failed
}

func (h *Server) enter() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.open >= h.limits.connections {
		return false
	}
	h.open++
	return true
}

func (h *Server) leave() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.open--
	h.idle = h.now()
}

// tick applies the time limits. It reports whether the helper can go.
//
// It also looks at the password file. `redgres terminal off` asks the helper to
// end the shell, but that call can fail: the socket may be turned off, or the web
// process may hold every connection.
func (h *Server) tick() bool {
	h.mu.Lock()
	s, opened := h.session, h.since
	now := h.now()
	idle := s == nil && h.open == 0 && now.Sub(h.idle) >= h.limits.idleExit
	h.mu.Unlock()
	if s != nil {
		reason := s.expire(now)
		since, err := h.Passwords.On()
		switch {
		case errors.Is(err, ErrOff):
			reason = ReasonEnded
		case err == nil && !since.Equal(opened):
			s.lock(now)
		}
		if reason != "" {
			s.hangup(reason)
		}
	}
	return idle
}

// stopShell ends the shell and waits a moment for it.
func (h *Server) stopShell() {
	h.mu.Lock()
	s := h.session
	h.mu.Unlock()
	if s == nil {
		return
	}
	s.hangup(reasonStopped)
	select {
	case <-s.done:
	case <-time.After(h.limits.stop):
	}
}

func (h *Server) handle(conn *net.UnixConn) {
	if err := h.Check(conn); err != nil {
		h.Log.Warn("terminal caller refused", slog.String("error", err.Error()))
		return
	}
	_ = conn.SetDeadline(time.Now().Add(h.limits.handshake))
	r := bufio.NewReader(conn)
	var req request
	if err := roothelper.ReadRequest(r, &req); err != nil {
		_ = roothelper.WriteLine(conn, answer{Refused: refusedRequest})
		return
	}
	// Passwords are checked one after the other, which takes a moment each.
	_ = conn.SetDeadline(time.Now().Add(time.Minute))
	switch req.Op {
	case opStatus:
		_ = roothelper.WriteLine(conn, h.status())
	case opOpen:
		_ = roothelper.WriteLine(conn, h.openShell(req))
	case opLock:
		h.lock(req)
		_ = roothelper.WriteLine(conn, answer{})
	case opEnd:
		_ = roothelper.WriteLine(conn, answer{Ended: h.end(req)})
	case opChange:
		_ = roothelper.WriteLine(conn, h.changePassword(req))
	case opAttach:
		h.attach(conn, r, req)
	default:
		_ = roothelper.WriteLine(conn, answer{Refused: refusedRequest})
	}
}

func (h *Server) status() answer {
	if _, err := h.Passwords.On(); err != nil {
		return h.refusal(err)
	}
	wait, err := h.Passwords.Wait(h.now())
	if err != nil {
		return h.refusal(err)
	}
	reply := answer{State: StateReady, User: accountName, Host: hostName(), WaitSeconds: seconds(wait)}
	if s := h.current(); s != nil {
		running := s.now()
		reply.Session = &running
	}
	return reply
}

// refusal turns an error into what the web process may know. The rest goes to
// the journal.
func (h *Server) refusal(err error) answer {
	var wrong PasswordError
	var locked LockedError
	switch {
	case errors.Is(err, ErrOff):
		return answer{State: StateOff, Refused: refusedOff}
	case errors.As(err, &wrong):
		return answer{Refused: refusedPassword, WaitSeconds: seconds(wrong.Wait)}
	case errors.As(err, &locked):
		return answer{Refused: refusedLocked, WaitSeconds: seconds(locked.Wait)}
	case errors.Is(err, errKey):
		return answer{Refused: refusedKey}
	default:
		h.Log.Error("terminal failed", slog.String("error", err.Error()))
		return answer{Refused: refusedFailed}
	}
}

func (h *Server) openShell(req request) answer {
	if !SizeOK(req.Cols, req.Rows) || req.Owner == "" {
		return answer{Refused: refusedRequest}
	}
	h.verifying.Lock()
	since, err := h.Passwords.On()
	if err == nil {
		err = h.Passwords.Check(req.Password, h.now())
	}
	h.verifying.Unlock()
	if err != nil {
		reply := h.refusal(err)
		h.note(slog.LevelWarn, "terminal opening refused", req, slog.String("reason", reply.Refused))
		return reply
	}
	s, resumed, err := h.shell(req.Cols, req.Rows, since)
	if err != nil {
		return h.refusal(err)
	}
	key, err := s.issueKey(req.Owner, h.now())
	if err != nil {
		return h.refusal(err)
	}
	h.note(slog.LevelInfo, "terminal opened", req, slog.Bool("resumed", resumed))
	return answer{
		Key: key, Resumed: resumed, User: accountName, Host: hostName(),
		StartedAt: s.started, EndsAt: s.started.Add(h.limits.total),
	}
}

// changePassword follows a change of the owner password in the console. The web
// process has to show that it knows the current one. With that it could open the
// terminal anyway, so a process under foreign control gains nothing here.
func (h *Server) changePassword(req request) answer {
	if auth.ValidatePassword(req.NewPassword, "") != nil {
		return answer{Refused: refusedRequest}
	}
	h.verifying.Lock()
	err := h.Passwords.Change(req.Password, req.NewPassword, h.now())
	h.verifying.Unlock()
	if err != nil {
		reply := h.refusal(err)
		if reply.Refused != refusedOff {
			h.note(slog.LevelWarn, "terminal password change refused", req, slog.String("reason", reply.Refused))
		}
		return reply
	}
	h.note(slog.LevelInfo, "terminal password changed", req)
	h.lock(req)
	return answer{}
}

// shell returns the running shell, or starts one.
func (h *Server) shell(cols, rows int, since time.Time) (s *session, resumed bool, err error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.since = since
	if h.session != nil && !h.session.over() {
		return h.session, true, nil
	}
	sh, err := h.Start(cols, rows)
	if err != nil {
		return nil, false, err
	}
	s = newSession(sh, h.limits, h.now())
	h.session = s
	go func() {
		closed := s.run()
		h.Log.Info("terminal ended", slog.String("reason", closed.Reason), slog.Int("code", closed.Code))
		h.mu.Lock()
		defer h.mu.Unlock()
		if h.session == s {
			h.session, h.idle = nil, h.now()
		}
	}()
	return s, false, nil
}

func (h *Server) current() *session {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.session != nil && h.session.over() {
		return nil
	}
	return h.session
}

func (h *Server) lock(req request) {
	if s := h.current(); s != nil {
		s.lock(h.now())
		h.note(slog.LevelInfo, "terminal locked", req)
	}
}

func (h *Server) end(req request) bool {
	s := h.current()
	if s == nil {
		return false
	}
	h.note(slog.LevelInfo, "terminal end requested", req)
	s.hangup(ReasonEnded)
	return true
}

// attach joins a page and the shell until one of them goes.
func (h *Server) attach(conn *net.UnixConn, r *bufio.Reader, req request) {
	s := h.current()
	if s == nil || !SizeOK(req.Cols, req.Rows) || req.After < 0 {
		_ = roothelper.WriteLine(conn, answer{Refused: refusedKey})
		return
	}
	v, reply, err := s.attach(req.Key, req.Owner, req.After, h.now())
	if err != nil {
		h.note(slog.LevelWarn, "terminal key refused", req)
		_ = roothelper.WriteLine(conn, h.refusal(err))
		return
	}
	h.note(slog.LevelInfo, "terminal connected", req)
	s.resize(v, req.Cols, req.Rows)
	if err := roothelper.WriteLine(conn, reply); err != nil {
		s.detach(v, false, h.now())
		return
	}
	_ = conn.SetDeadline(time.Time{})

	read := make(chan struct{})
	go func() {
		defer close(read)
		s.detach(v, h.readPage(s, v, r), h.now())
	}()
	h.writePage(s, v, conn)
	_ = conn.Close()
	<-read
}

// readPage takes the frames of the page until the connection ends. It reports
// whether the page may come back without a password.
func (h *Server) readPage(s *session, v *viewer, r *bufio.Reader) (lock bool) {
	for {
		kind, content, err := readFrame(r)
		if err != nil {
			return false
		}
		switch kind {
		case frameInput:
			if s.input(v, content, h.now()) != nil {
				return false
			}
		case frameResize:
			cols, rows, err := parseSize(content)
			if err != nil {
				return false
			}
			s.resize(v, cols, rows)
		case frameAck:
			offset, err := parseOffset(content)
			if err != nil {
				return false
			}
			s.drawn(v, offset)
		case frameLock:
			return true
		default:
			return false
		}
	}
}

func (h *Server) writePage(s *session, v *viewer, conn *net.UnixConn) {
	send := func(kind byte, content []byte) bool {
		_ = conn.SetWriteDeadline(time.Now().Add(h.limits.frameWrite))
		return writeFrame(conn, kind, content) == nil
	}
	for {
		chunk, skip, closed, gone := s.next(v)
		switch {
		case gone:
			return
		case closed != nil:
			last := *closed
			if last.Reason == reasonStopped {
				last.Reason = ReasonEnded
			}
			content, _ := json.Marshal(last)
			send(FrameClosed, content)
			return
		case chunk != nil:
			if !send(FrameOutput, chunk) {
				return
			}
		default:
			if !send(FrameSkip, binary.BigEndian.AppendUint64(nil, uint64(skip))) {
				return
			}
		}
	}
}

// note writes who did something. Actor and client are what the web process says.
func (h *Server) note(level slog.Level, message string, req request, more ...slog.Attr) {
	attrs := append([]slog.Attr{
		slog.String("actor", short(req.Actor)), slog.String("client", short(req.Client)),
	}, more...)
	h.Log.LogAttrs(context.Background(), level, message, attrs...)
}

func short(text string) string {
	const most = 128
	if len(text) <= most {
		return text
	}
	cut := most
	for cut > 0 && !utf8.RuneStart(text[cut]) {
		cut--
	}
	return text[:cut]
}

func hostName() string {
	name, err := os.Hostname()
	if err != nil {
		return ""
	}
	return name
}

func seconds(d time.Duration) int { return int(math.Ceil(d.Seconds())) }
