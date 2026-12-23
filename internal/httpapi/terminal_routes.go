package httpapi

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"

	"github.com/SSujitX/redgres/internal/auth"
	"github.com/SSujitX/redgres/internal/hostterm"
	"github.com/SSujitX/redgres/internal/roothelper"
)

const (
	terminalProtocol   = "redgres.terminal.v1"
	terminalTarget     = "root"
	terminalMaxMessage = 16 << 10
	terminalMaxStreams = 8

	terminalStateInsecure = "insecure"
	terminalStateMissing  = "missing"

	terminalReasonSignedOut = "signed_out"
	terminalReasonDenied    = "denied"

	terminalPasswordMessage = "This is not your Redgres password"
	terminalOlderMessage    = "This is your Redgres password, but the terminal still has an older one. Give it this one on the server: sudo /opt/redgres/current/redgres terminal on"
	terminalLockedMessage   = "Too many wrong passwords for the terminal. Try again later."
	terminalOffMessage      = "The terminal is off. Turn it on on the server: sudo /opt/redgres/current/redgres terminal on"
	terminalInsecureMessage = "The terminal opens over HTTPS only, or from the server itself"
	terminalMissingMessage  = "The terminal helper on the server does not answer"
	terminalSizeMessage     = "The size of the terminal is not valid"
)

// What a change of the owner password did to the terminal, as API.md names it.
const (
	terminalFollowed  = "changed"
	terminalNotOn     = "off"
	terminalUnchanged = "unchanged"
	terminalUnknown   = "unknown"

	terminalChangeTimeout = 10 * time.Second
)

// terminalTimes are the intervals of one stream. Tests shorten them.
type terminalTimes struct {
	attach  time.Duration // until the first message
	write   time.Duration
	ping    time.Duration
	session time.Duration // between two looks at the console session
	touch   time.Duration // typing keeps the console session alive, at most this often
}

var defaultTerminalTimes = terminalTimes{
	attach: 10 * time.Second, write: 30 * time.Second, ping: 20 * time.Second,
	session: 10 * time.Second, touch: time.Minute,
}

func (s *Server) terminalClient() hostterm.Client {
	return hostterm.Client{Path: s.cfg.TerminalSocket}
}

// waySecure reports whether what the owner types arrives encrypted: the
// console was opened under its HTTPS address, or on a loopback address by this
// server itself or an SSH port forward. The first-run address on port 8989 is
// neither.
func (s *Server) waySecure(r *http.Request) bool {
	host, err := url.Parse("//" + r.Host)
	if err != nil || host.Host == "" {
		return false
	}
	if loopbackHost(host.Hostname()) {
		return localPeer(r) // anyone can send the name localhost
	}
	// The tunnel says how the visitor came. With http the first part of the way was open.
	for _, way := range r.Header.Values("X-Forwarded-Proto") {
		if !strings.EqualFold(way, "https") {
			return false
		}
	}
	for _, base := range []string{s.liveConfig().BaseURL, s.configuredConsoleOrigin(r.Context())} {
		if origin, err := url.Parse(base); err == nil && origin.Scheme == "https" && strings.EqualFold(origin.Host, r.Host) {
			return true
		}
	}
	return false
}

// terminalOwner names the console session to the helper. The helper gives the
// key of a shell back to the same session only.
func terminalOwner(sess auth.Session) string {
	sum := sha256.Sum256(sess.TokenHash)
	return hex.EncodeToString(sum[:])
}

func terminalCaller(r *http.Request) hostterm.Caller {
	return hostterm.Caller{Actor: sessionFrom(r).Username, Client: requestClientIP(r)}
}

func (s *Server) handleTerminal(w http.ResponseWriter, r *http.Request) {
	body := map[string]any{"state": terminalStateInsecure}
	if s.waySecure(r) {
		status, err := s.terminalClient().Status(r.Context())
		switch {
		case errors.Is(err, roothelper.ErrUnavailable):
			body["state"] = terminalStateMissing
		case err != nil:
			s.terminalFailed(r, "status", err)
			s.writeError(w, r, http.StatusServiceUnavailable, CodeDependencyUnavailable, terminalMissingMessage)
			return
		default:
			body["state"] = status.State
			if status.State == hostterm.StateReady {
				body["user"], body["host"] = status.User, status.Host
				body["wait_seconds"], body["session"] = status.WaitSeconds, status.Session
			}
		}
	}
	s.writeJSON(w, r, http.StatusOK, map[string]any{"terminal": body, "request_id": requestID(r)})
}

func (s *Server) terminalFailed(r *http.Request, call string, err error) {
	s.log.Error("terminal."+call, slog.String("request_id", requestID(r)), slog.String("error", err.Error()))
}

func (s *Server) handleTerminalOpen(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Password string `json:"password"`
		Cols     int    `json:"cols"`
		Rows     int    `json:"rows"`
	}
	if err := decodeJSON(r, &body); err != nil {
		s.writeDecodeError(w, r, err)
		return
	}
	if !hostterm.SizeOK(body.Cols, body.Rows) {
		s.writeError(w, r, http.StatusBadRequest, CodeValidationError, terminalSizeMessage)
		return
	}
	if body.Password == "" || len(body.Password) > auth.MaxPasswordBytes {
		s.writeErrorFields(w, r, http.StatusBadRequest, CodeValidationError, "Enter your Redgres password", map[string]string{"password": "required"})
		return
	}
	caller := terminalCaller(r)
	record := func(outcome string, resumed bool) error {
		return s.audit.Record(caller.Actor, "terminal.open", terminalTarget, outcome, requestID(r), caller.Client, map[string]any{"resumed": resumed})
	}
	if !s.waySecure(r) {
		_ = record("failure", false)
		s.writeError(w, r, http.StatusForbidden, CodeForbidden, terminalInsecureMessage)
		return
	}
	opened, err := s.terminalClient().Open(r.Context(), caller, terminalOwner(sessionFrom(r)), body.Password, body.Cols, body.Rows)
	if err != nil {
		s.refuseTerminal(w, r, err, body.Password, record)
		return
	}
	if err := record("success", opened.Resumed); err != nil {
		// No root shell without a trace of it.
		if !opened.Resumed {
			_, _ = s.terminalClient().End(r.Context(), caller)
		}
		s.writeError(w, r, http.StatusServiceUnavailable, CodeDependencyUnavailable, storageUnavailable)
		return
	}
	s.writeJSON(w, r, http.StatusOK, map[string]any{
		"terminal": map[string]any{
			"key": opened.Key, "resumed": opened.Resumed, "user": opened.User, "host": opened.Host, "started_at": opened.StartedAt,
		},
		"request_id": requestID(r),
	})
}

func (s *Server) refuseTerminal(w http.ResponseWriter, r *http.Request, err error, password string, record func(string, bool) error) {
	var locked hostterm.LockedError
	if errors.As(err, &locked) {
		_ = record("rate_limited", false)
		retryAfter(w, locked.Wait)
		s.writeError(w, r, http.StatusTooManyRequests, CodeRateLimited, terminalLockedMessage)
		return
	}
	_ = record("failure", false)
	var wrong hostterm.PasswordError
	switch {
	case errors.As(err, &wrong):
		if wrong.Wait > 0 {
			// This attempt was one too many: the terminal is locked from now on.
			retryAfter(w, wrong.Wait)
		} else if s.isOwnerPassword(r, password) {
			// The one case in which trying again never helps.
			s.writeErrorFields(w, r, http.StatusForbidden, CodeReauthRequired, terminalOlderMessage, map[string]string{"password": "older"})
			return
		}
		s.writeError(w, r, http.StatusForbidden, CodeReauthRequired, terminalPasswordMessage)
	case errors.Is(err, hostterm.ErrOff):
		s.writeError(w, r, http.StatusConflict, CodeConflict, terminalOffMessage)
	default:
		s.terminalFailed(r, "open", err)
		s.writeError(w, r, http.StatusServiceUnavailable, CodeDependencyUnavailable, terminalMissingMessage)
	}
}

// isOwnerPassword is asked only after the helper has counted the same password as
// wrong, so it gives nobody more attempts than the helper does.
func (s *Server) isOwnerPassword(r *http.Request, password string) bool {
	owner, err := auth.LookupOwnerByUsername(s.db, sessionFrom(r).Username)
	return err == nil && auth.Verify(owner.PasswordHash, password) == nil
}

// changeTerminalPassword gives the terminal the password the owner has just
// chosen. The owner password is changed already and stays so, whatever happens here.
func (s *Server) changeTerminalPassword(r *http.Request, current, next string) string {
	// The owner may close the page, and the change still has to arrive.
	ctx, stop := context.WithTimeout(context.WithoutCancel(r.Context()), terminalChangeTimeout)
	defer stop()
	caller := terminalCaller(r)
	err := s.terminalClient().ChangePassword(ctx, caller, current, next)
	state, outcome := terminalUnchanged, "failure"
	var locked hostterm.LockedError
	switch {
	case err == nil:
		state, outcome = terminalFollowed, "success"
	case errors.Is(err, hostterm.ErrOff), errors.Is(err, roothelper.ErrUnavailable) && !s.terminalInstalled():
		return terminalNotOn
	case errors.As(err, &locked):
		outcome = "rate_limited"
	case errors.Is(err, roothelper.ErrUnavailable):
		state = terminalUnknown
	}
	if err != nil {
		s.terminalFailed(r, "password", err)
	}
	if err := s.audit.Record(caller.Actor, "terminal.password", terminalTarget, outcome, requestID(r), caller.Client, nil); err != nil {
		s.terminalFailed(r, "password", err)
	}
	return state
}

// terminalInstalled reports whether the helper ever ran here. When it is silent,
// that is all the web process can tell: the directory is for root alone.
func (s *Server) terminalInstalled() bool {
	_, err := os.Lstat(s.terminalDir)
	return !errors.Is(err, fs.ErrNotExist)
}

func retryAfter(w http.ResponseWriter, wait time.Duration) {
	w.Header().Set("Retry-After", strconv.Itoa(max(1, int(wait.Seconds()))))
}

func (s *Server) handleTerminalEnd(w http.ResponseWriter, r *http.Request) {
	caller := terminalCaller(r)
	_, err := s.terminalClient().End(r.Context(), caller)
	outcome := "success"
	if err != nil {
		outcome = "failure"
	}
	auditErr := s.audit.Record(caller.Actor, "terminal.end", terminalTarget, outcome, requestID(r), caller.Client, nil)
	switch {
	case err != nil:
		s.terminalFailed(r, "end", err)
		s.writeError(w, r, http.StatusServiceUnavailable, CodeDependencyUnavailable, terminalMissingMessage)
	case auditErr != nil:
		s.writeError(w, r, http.StatusServiceUnavailable, CodeDependencyUnavailable, storageUnavailable)
	default:
		s.writeJSON(w, r, http.StatusOK, map[string]any{"request_id": requestID(r)})
	}
}

// handleTerminalStream joins a page to the shell. A browser lets any page open
// a WebSocket to any host and sends the cookie from a sibling host too, so the
// Origin header is the check that counts here. The key is asked for as well.
func (s *Server) handleTerminalStream(w http.ResponseWriter, r *http.Request) {
	origin, err := url.Parse(r.Header.Get("Origin"))
	if err != nil || origin.Host == "" || !strings.EqualFold(origin.Host, r.Host) || !s.originAllowed(r) || !s.waySecure(r) {
		s.writeError(w, r, http.StatusForbidden, CodeForbidden, originFailedMessage)
		return
	}
	cookie, err := r.Cookie(sessionCookieName)
	if err != nil {
		s.writeError(w, r, http.StatusUnauthorized, CodeUnauthorized, authRequiredMessage)
		return
	}
	if s.terminalStreams.Add(1) > terminalMaxStreams {
		s.terminalStreams.Add(-1)
		s.writeError(w, r, http.StatusTooManyRequests, CodeRateLimited, "Too many terminal connections")
		return
	}
	defer s.terminalStreams.Add(-1)

	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{
		Subprotocols: []string{terminalProtocol},
		// The origin is checked above, and more strictly: Accept compares it
		// with the Host header, which the caller chooses.
		InsecureSkipVerify: true,
	})
	if err != nil {
		return // Accept has answered
	}
	defer conn.CloseNow()
	if conn.Subprotocol() != terminalProtocol {
		_ = conn.Close(websocket.StatusPolicyViolation, "subprotocol required")
		return
	}
	conn.SetReadLimit(terminalMaxMessage)

	// The context of the request ends in unexpected ways after the upgrade.
	ctx, cancel := context.WithCancel(context.WithoutCancel(r.Context()))
	defer cancel()
	page := &terminalPage{
		s: s, conn: conn, cancel: cancel, times: s.terminalTimes,
		session: sessionFrom(r), cookie: cookie.Value,
	}
	page.run(ctx, terminalCaller(r))
}

// terminalPage is one WebSocket.
type terminalPage struct {
	s       *Server
	conn    *websocket.Conn
	cancel  context.CancelFunc
	times   terminalTimes
	session auth.Session
	cookie  string
	typed   atomic.Bool
	leaving atomic.Bool // watch is saying goodbye

	mu   sync.Mutex
	done bool // the last message is out
}

type terminalMessage struct {
	Type   string `json:"type"`
	Key    string `json:"key"`
	Cols   int    `json:"cols"`
	Rows   int    `json:"rows"`
	After  int64  `json:"after"`
	Offset int64  `json:"offset"`
}

func (p *terminalPage) run(ctx context.Context, caller hostterm.Caller) {
	first, stop := context.WithTimeout(ctx, p.times.attach)
	hello, ok := p.readMessage(first)
	stop()
	if !ok || hello.Type != "attach" || !hostterm.SizeOK(hello.Cols, hello.Rows) || hello.After < 0 {
		_ = p.conn.Close(websocket.StatusPolicyViolation, "attach expected")
		return
	}
	stream, err := p.s.terminalClient().Attach(ctx, caller, terminalOwner(p.session), hello.Key, hello.Cols, hello.Rows, hello.After)
	if errors.Is(err, hostterm.ErrKey) {
		p.last(ctx, hostterm.Closed{Reason: terminalReasonDenied})
		return
	}
	if err != nil {
		// Without a last message the page tries again.
		p.s.log.Error("terminal.attach", slog.String("error", err.Error()))
		_ = p.conn.Close(websocket.StatusTryAgainLater, "")
		return
	}
	defer stream.Close()
	defer context.AfterFunc(ctx, stream.Close)()
	if !p.sendJSON(ctx, map[string]any{
		"type": "ready", "offset": stream.Offset, "replay": stream.Replay, "reset": stream.Reset,
		"started_at": stream.StartedAt, "ends_at": stream.EndsAt,
	}) {
		return
	}

	var tasks sync.WaitGroup
	tasks.Go(func() { defer p.cancel(); p.fromPage(ctx, stream) })
	tasks.Go(func() { defer p.cancel(); p.watch(ctx, stream) })
	p.toPage(ctx, stream)
	if !p.leaving.Load() {
		p.cancel()
	}
	tasks.Wait()
}

// toPage carries the output of the shell until the shell or the page is gone.
func (p *terminalPage) toPage(ctx context.Context, stream *hostterm.Stream) {
	for {
		event, err := stream.Next()
		switch {
		case err != nil:
			return
		case event.Closed != nil:
			p.last(ctx, *event.Closed)
			return
		case event.Output != nil:
			if !p.send(ctx, websocket.MessageBinary, event.Output) {
				return
			}
		default:
			if !p.sendJSON(ctx, map[string]any{"type": "skip", "offset": event.Skip}) {
				return
			}
		}
	}
}

func (p *terminalPage) fromPage(ctx context.Context, stream *hostterm.Stream) {
	for {
		kind, content, err := p.conn.Read(ctx)
		if err != nil {
			return
		}
		if kind == websocket.MessageBinary {
			p.typed.Store(true)
			if stream.Input(content) != nil {
				return
			}
			continue
		}
		var message terminalMessage
		if json.Unmarshal(content, &message) != nil {
			return
		}
		switch message.Type {
		case "resize":
			err = stream.Resize(message.Cols, message.Rows)
		case "ack":
			err = stream.Drawn(message.Offset)
		default:
			return
		}
		if err != nil {
			return
		}
	}
}

// watch ends the stream when the console session is over and notices a page
// that is gone without a word. Typing counts as use of the console.
func (p *terminalPage) watch(ctx context.Context, stream *hostterm.Stream) {
	ping, session := time.NewTicker(p.times.ping), time.NewTicker(p.times.session)
	defer ping.Stop()
	defer session.Stop()
	touched := time.Now()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ping.C:
			answer, stop := context.WithTimeout(ctx, p.times.ping)
			err := p.conn.Ping(answer)
			stop()
			// A page cannot see a ping, and has to notice as well when the other side is gone.
			if err != nil || !p.sendJSON(ctx, map[string]any{"type": "alive"}) {
				return
			}
		case now := <-session.C:
			_, err := auth.LookupSession(p.s.db, p.cookie, now.UTC())
			if errors.Is(err, auth.ErrSessionNotFound) || errors.Is(err, auth.ErrSessionExpired) {
				// The shell takes nothing more from here on, however long
				// the page needs for its last message.
				p.leaving.Store(true)
				stream.Lock()
				p.last(ctx, hostterm.Closed{Reason: terminalReasonSignedOut})
				return
			}
			if err == nil && now.Sub(touched) >= p.times.touch && p.typed.Swap(false) {
				touched = now
				_ = auth.TouchSession(p.s.db, p.session.ID, p.s.cfg.SessionTTL, now.UTC())
			}
		}
	}
}

func (p *terminalPage) readMessage(ctx context.Context) (message terminalMessage, ok bool) {
	kind, content, err := p.conn.Read(ctx)
	if err != nil || kind != websocket.MessageText {
		return message, false
	}
	return message, json.Unmarshal(content, &message) == nil
}

func (p *terminalPage) sendJSON(ctx context.Context, value any) bool {
	content, err := json.Marshal(value)
	return err == nil && p.send(ctx, websocket.MessageText, content)
}

func (p *terminalPage) send(ctx context.Context, kind websocket.MessageType, content []byte) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return !p.done && p.write(ctx, kind, content)
}

func (p *terminalPage) write(ctx context.Context, kind websocket.MessageType, content []byte) bool {
	ctx, stop := context.WithTimeout(ctx, p.times.write)
	defer stop()
	return p.conn.Write(ctx, kind, content) == nil
}

// last tells the page why this was the end. Nothing is sent after it.
func (p *terminalPage) last(ctx context.Context, closed hostterm.Closed) {
	content, err := json.Marshal(map[string]any{"type": "closed", "reason": closed.Reason, "code": closed.Code})
	p.mu.Lock()
	sent := err == nil && !p.done && p.write(ctx, websocket.MessageText, content)
	p.done = true
	p.mu.Unlock()
	if sent {
		_ = p.conn.Close(websocket.StatusNormalClosure, "")
	}
}
