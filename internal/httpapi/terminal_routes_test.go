package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/SSujitX/redgres/internal/audit"
	"github.com/SSujitX/redgres/internal/auth"
	"github.com/SSujitX/redgres/internal/hostterm"
)

// terminalPassword is the owner password as far as these tests go, except where
// one says that the terminal still has an older one.
const terminalPassword = "terminal-canary-password"

// echoShell prints what is typed, and "size C R" on a resize.
type echoShell struct {
	r    *io.PipeReader
	w    *io.PipeWriter
	once sync.Once
	gone chan int
}

func (e *echoShell) Read(b []byte) (int, error)  { return e.r.Read(b) }
func (e *echoShell) Write(b []byte) (int, error) { return e.w.Write(b) }
func (e *echoShell) Resize(cols, rows int) error { return nil }
func (e *echoShell) Busy() bool                  { return false }
func (e *echoShell) Wait() int                   { return <-e.gone }
func (e *echoShell) Hangup()                     { e.exit(129) }
func (e *echoShell) exit(code int) {
	e.once.Do(func() {
		_ = e.w.CloseWithError(io.EOF)
		e.gone <- code
	})
}

type terminalFixture struct {
	t      *testing.T
	srv    *Server
	web    *httptest.Server
	host   string
	cookie string
	csrf   string
	shells chan *echoShell
	helper *hostterm.Server
}

func newTerminalFixture(t *testing.T) *terminalFixture {
	t.Helper()
	// Not t.TempDir: the path of a socket is limited to about 100 bytes.
	dir, err := os.MkdirTemp("", "rh")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	path := filepath.Join(dir, "s")
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	passwords := hostterm.Passwords{Dir: filepath.Join(dir, "p")}
	if err := passwords.Set(terminalPassword, time.Now()); err != nil {
		t.Fatal(err)
	}
	f := &terminalFixture{t: t, shells: make(chan *echoShell, 10)}
	f.helper = hostterm.NewServer(passwords, slog.New(slog.DiscardHandler))
	f.helper.Check = func(*net.UnixConn) error { return nil }
	f.helper.Start = func(int, int) (hostterm.Shell, error) {
		r, w := io.Pipe()
		sh := &echoShell{r: r, w: w, gone: make(chan int, 1)}
		f.shells <- sh
		return sh, nil
	}
	ctx, stop := context.WithCancel(context.Background())
	served := make(chan struct{})
	go func() { defer close(served); _ = f.helper.Serve(ctx, listener) }()
	t.Cleanup(func() { stop(); <-served })

	f.srv, _ = testServer(t, nil)
	seedOwner(t, f.srv)
	f.srv.cfg.TerminalSocket, f.srv.terminalDir = path, passwords.Dir
	f.web = httptest.NewServer(f.srv.Handler())
	t.Cleanup(f.web.Close)
	f.srv.cfg.BaseURL = f.web.URL
	f.host = strings.TrimPrefix(f.web.URL, "http://")
	f.signIn()
	return f
}

func (f *terminalFixture) signIn() {
	f.t.Helper()
	res := f.do(http.MethodPost, "/api/v1/auth/login", `{"username":"admin","password":"`+ownerPassword+`"}`, nil)
	for _, c := range res.cookies {
		if c.Name == sessionCookieName {
			f.cookie = c.Value
		}
	}
	f.csrf, _ = res.body["csrf_token"].(string)
	if f.cookie == "" || f.csrf == "" {
		f.t.Fatalf("login: %d %v", res.code, res.body)
	}
}

type terminalReply struct {
	code    int
	header  http.Header
	cookies []*http.Cookie
	raw     string
	body    map[string]any
}

func (r terminalReply) terminal() map[string]any {
	terminal, _ := r.body["terminal"].(map[string]any)
	return terminal
}

func (f *terminalFixture) do(method, path, body string, change func(*http.Request)) terminalReply {
	f.t.Helper()
	req, err := http.NewRequest(method, f.web.URL+path, strings.NewReader(body))
	if err != nil {
		f.t.Fatal(err)
	}
	req.Header.Set("Origin", f.web.URL)
	req.Header.Set(csrfHeader, f.csrf)
	if f.cookie != "" {
		req.AddCookie(&http.Cookie{Name: sessionCookieName, Value: f.cookie})
	}
	if change != nil {
		change(req)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		f.t.Fatal(err)
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(res.Body)
	reply := terminalReply{code: res.StatusCode, header: res.Header, cookies: res.Cookies(), raw: string(raw)}
	_ = json.Unmarshal(raw, &reply.body)
	return reply
}

func (f *terminalFixture) open() (key string) {
	f.t.Helper()
	reply := f.do(http.MethodPost, "/api/v1/terminal/open", `{"password":"`+terminalPassword+`","cols":120,"rows":32}`, nil)
	key, _ = reply.terminal()["key"].(string)
	if reply.code != http.StatusOK || key == "" {
		f.t.Fatalf("open: %d %s", reply.code, reply.raw)
	}
	return key
}

func (f *terminalFixture) dial(change func(http.Header)) (*websocket.Conn, *http.Response, error) {
	f.t.Helper()
	header := http.Header{"Origin": {f.web.URL}, "Cookie": {sessionCookieName + "=" + f.cookie}}
	if change != nil {
		change(header)
	}
	ctx, stop := context.WithTimeout(context.Background(), 5*time.Second)
	defer stop()
	conn, res, err := websocket.Dial(ctx, f.web.URL+"/api/v1/terminal/stream", &websocket.DialOptions{
		HTTPHeader: header, Subprotocols: []string{terminalProtocol}, Host: header.Get("Host"),
	})
	if err == nil {
		conn.SetReadLimit(1 << 20)
		f.t.Cleanup(func() { _ = conn.CloseNow() })
	}
	return conn, res, err
}

func (f *terminalFixture) attach(key string, after int64) (*websocket.Conn, map[string]any) {
	f.t.Helper()
	conn, _, err := f.dial(nil)
	if err != nil {
		f.t.Fatal(err)
	}
	f.write(conn, websocket.MessageText, `{"type":"attach","key":"`+key+`","cols":80,"rows":24,"after":`+jsonNumber(after)+`}`)
	return conn, f.message(conn)
}

func jsonNumber(n int64) string {
	raw, _ := json.Marshal(n)
	return string(raw)
}

func (f *terminalFixture) write(conn *websocket.Conn, kind websocket.MessageType, content string) {
	f.t.Helper()
	ctx, stop := context.WithTimeout(context.Background(), 5*time.Second)
	defer stop()
	if err := conn.Write(ctx, kind, []byte(content)); err != nil {
		f.t.Fatal(err)
	}
}

func (f *terminalFixture) read(conn *websocket.Conn) (websocket.MessageType, string, error) {
	ctx, stop := context.WithTimeout(context.Background(), 10*time.Second)
	defer stop()
	kind, content, err := conn.Read(ctx)
	return kind, string(content), err
}

func (f *terminalFixture) message(conn *websocket.Conn) map[string]any {
	f.t.Helper()
	kind, content, err := f.read(conn)
	var message map[string]any
	if err != nil || kind != websocket.MessageText || json.Unmarshal([]byte(content), &message) != nil {
		f.t.Fatalf("message = %v %q, %v", kind, content, err)
	}
	return message
}

func (f *terminalFixture) output(conn *websocket.Conn, want string) {
	f.t.Helper()
	got := ""
	for len(got) < len(want) {
		kind, content, err := f.read(conn)
		if err != nil || kind != websocket.MessageBinary {
			f.t.Fatalf("after %q: %v %q, %v", got, kind, content, err)
		}
		got += content
	}
	if got != want {
		f.t.Fatalf("output = %q, want %q", got, want)
	}
}

func (f *terminalFixture) closed(conn *websocket.Conn, reason string) map[string]any {
	f.t.Helper()
	message := f.message(conn)
	if message["type"] != "closed" || message["reason"] != reason {
		f.t.Fatalf("last message = %v, want %s", message, reason)
	}
	if _, _, err := f.read(conn); websocket.CloseStatus(err) != websocket.StatusNormalClosure {
		f.t.Fatalf("after the last message: %v", err)
	}
	return message
}

func (f *terminalFixture) events(action string) []audit.Event {
	f.t.Helper()
	rows, err := f.srv.db.Query(`SELECT COALESCE(actor,''), COALESCE(target,''), outcome, COALESCE(client_ip,''), metadata FROM audit_events WHERE action = ? AND `+ownWords+` ORDER BY id`, action)
	if err != nil {
		f.t.Fatal(err)
	}
	defer rows.Close()
	var events []audit.Event
	for rows.Next() {
		var event audit.Event
		var meta string
		if err := rows.Scan(&event.Actor, &event.Target, &event.Outcome, &event.ClientIP, &meta); err != nil {
			f.t.Fatal(err)
		}
		_ = json.Unmarshal([]byte(meta), &event.Metadata)
		events = append(events, event)
	}
	return events
}

func TestTerminalFromStartToEnd(t *testing.T) {
	f := newTerminalFixture(t)
	status := f.do(http.MethodGet, "/api/v1/terminal", "", nil).terminal()
	if status["state"] != "ready" || status["user"] != "root" || status["session"] != nil || status["wait_seconds"] != 0.0 {
		t.Fatalf("status = %v", status)
	}

	reply := f.do(http.MethodPost, "/api/v1/terminal/open", `{"password":"`+terminalPassword+`","cols":120,"rows":32}`, nil)
	key, _ := reply.terminal()["key"].(string)
	if reply.code != http.StatusOK || key == "" || reply.terminal()["resumed"] != false {
		t.Fatalf("open: %d %s", reply.code, reply.raw)
	}
	if got := reply.header.Get("Cache-Control"); !strings.Contains(got, "no-store") {
		t.Fatalf("Cache-Control = %q", got)
	}

	conn, ready := f.attach(key, 0)
	if ready["type"] != "ready" || ready["offset"] != 0.0 || ready["replay"] != 0.0 || ready["reset"] != false || ready["ends_at"] == nil {
		t.Fatalf("ready = %v", ready)
	}
	f.write(conn, websocket.MessageBinary, "uptime\r")
	f.output(conn, "uptime\r")
	f.write(conn, websocket.MessageText, `{"type":"ack","offset":7}`)
	f.write(conn, websocket.MessageText, `{"type":"resize","cols":90,"rows":30}`)

	// A lost connection: the same key goes on where the page stopped.
	_ = conn.CloseNow()
	conn, ready = f.attach(key, 3)
	if ready["offset"] != 3.0 || ready["replay"] != 4.0 {
		t.Fatalf("ready = %v", ready)
	}
	f.output(conn, "ime\r")
	if session, _ := f.do(http.MethodGet, "/api/v1/terminal", "", nil).terminal()["session"].(map[string]any); session["attached"] != true || session["busy"] != false {
		t.Fatalf("session = %v", session)
	}

	// Another page takes over.
	second := f.open()
	f.closed(conn, "replaced")
	conn, _ = f.attach(key, 0)
	denied := f.dialAndDeny(key)
	if denied != "denied" {
		t.Fatalf("old key: %s", denied)
	}
	_ = conn.CloseNow()

	conn, _ = f.attach(second, 0)
	f.output(conn, "uptime\r")
	(<-f.shells).exit(3)
	if last := f.closed(conn, "exit"); last["code"] != 3.0 {
		t.Fatalf("last = %v", last)
	}

	events := f.events("terminal.open")
	if len(events) != 2 || events[0].Outcome != "success" || events[0].Metadata["resumed"] != false || events[1].Metadata["resumed"] != true ||
		events[0].Actor != "admin" || events[0].ClientIP != "127.0.0.1" {
		t.Fatalf("audit = %+v", events)
	}
	var secrets int
	if err := f.srv.db.QueryRow(`SELECT count(*) FROM audit_events WHERE metadata LIKE '%' || ? || '%' OR metadata LIKE '%' || ? || '%'`, key, terminalPassword).Scan(&secrets); err != nil || secrets != 0 {
		t.Fatalf("audit holds a secret: %d, %v", secrets, err)
	}
}

func (f *terminalFixture) dialAndDeny(key string) string {
	f.t.Helper()
	_, message := f.attach(key, 0)
	reason, _ := message["reason"].(string)
	return reason
}

func TestTerminalEnd(t *testing.T) {
	f := newTerminalFixture(t)
	conn, _ := f.attach(f.open(), 0)
	if reply := f.do(http.MethodPost, "/api/v1/terminal/end", "", nil); reply.code != http.StatusOK {
		t.Fatalf("end: %d %s", reply.code, reply.raw)
	}
	f.closed(conn, "ended")
	if reply := f.do(http.MethodPost, "/api/v1/terminal/end", "", nil); reply.code != http.StatusOK {
		t.Fatalf("end without a shell: %d %s", reply.code, reply.raw)
	}
	if events := f.events("terminal.end"); len(events) != 2 || events[0].Outcome != "success" {
		t.Fatalf("audit = %+v", events)
	}
}

func TestTerminalOpenRefusals(t *testing.T) {
	f := newTerminalFixture(t)
	const good = `{"password":"` + terminalPassword + `","cols":120,"rows":32}`
	for _, test := range []struct {
		name, body, code string
		status           int
		change           func(*http.Request)
	}{
		{"no session", good, CodeUnauthorized, 401, func(r *http.Request) { r.Header.Del("Cookie") }},
		{"no CSRF token", good, CodeCSRFInvalid, 403, func(r *http.Request) { r.Header.Del(csrfHeader) }},
		{"other origin", good, CodeCSRFInvalid, 403, func(r *http.Request) { r.Header.Set("Origin", "https://evil.example") }},
		{"no size", `{"password":"x"}`, CodeValidationError, 400, nil},
		{"no password", `{"password":"","cols":80,"rows":24}`, CodeValidationError, 400, nil},
		{"a command", `{"password":"x","cols":80,"rows":24,"command":"id"}`, CodeValidationError, 400, nil},
		{"owner password the terminal does not have yet", `{"password":"` + ownerPassword + `","cols":80,"rows":24}`, CodeReauthRequired, 403, nil},
		{"plain HTTP", good, CodeForbidden, 403, func(r *http.Request) { r.Host = "203.0.113.10:8989" }},
	} {
		reply := f.do(http.MethodPost, "/api/v1/terminal/open", test.body, test.change)
		if reply.code != test.status || !strings.Contains(reply.raw, `"`+test.code+`"`) {
			t.Fatalf("%s: %d %s", test.name, reply.code, reply.raw)
		}
	}
	for attempt := 2; attempt <= 5; attempt++ { // the owner password was the first wrong one
		reply := f.do(http.MethodPost, "/api/v1/terminal/open", `{"password":"wrong","cols":80,"rows":24}`, nil)
		// The fifth one locks the terminal, and its answer says so.
		wait, _ := strconv.Atoi(reply.header.Get("Retry-After"))
		if locks := attempt == 5; reply.code != http.StatusForbidden || locks != (wait > 0) || wait > 60 {
			t.Fatalf("attempt %d: %d, Retry-After %q", attempt, reply.code, reply.header.Get("Retry-After"))
		}
	}
	reply := f.do(http.MethodPost, "/api/v1/terminal/open", good, nil)
	if reply.code != http.StatusTooManyRequests || reply.header.Get("Retry-After") == "" {
		t.Fatalf("locked: %d %s", reply.code, reply.raw)
	}
	if wait, _ := f.do(http.MethodGet, "/api/v1/terminal", "", nil).terminal()["wait_seconds"].(float64); wait < 50 {
		t.Fatalf("wait_seconds = %v", wait)
	}
	if err := f.helper.Passwords.Remove(); err != nil {
		t.Fatal(err)
	}
	if reply := f.do(http.MethodPost, "/api/v1/terminal/open", good, nil); reply.code != http.StatusConflict || !strings.Contains(reply.raw, "redgres terminal on") {
		t.Fatalf("off: %d %s", reply.code, reply.raw)
	}
	if status := f.do(http.MethodGet, "/api/v1/terminal", "", nil).terminal(); status["state"] != "off" || len(status) != 1 {
		t.Fatalf("status = %v", status)
	}
	if len(f.shells) != 0 {
		t.Fatal("a refused opening started a shell")
	}
	var outcomes []string
	for _, event := range f.events("terminal.open") {
		outcomes = append(outcomes, event.Outcome)
	}
	if got := strings.Join(outcomes, " "); got != "failure failure failure failure failure failure rate_limited failure" {
		t.Fatalf("audit = %s", got)
	}
}

func TestTerminalWithoutHelper(t *testing.T) {
	f := newTerminalFixture(t)
	f.srv.cfg.TerminalSocket = filepath.Join(t.TempDir(), "none")
	if status := f.do(http.MethodGet, "/api/v1/terminal", "", nil).terminal(); status["state"] != "missing" {
		t.Fatalf("status = %v", status)
	}
	if reply := f.do(http.MethodPost, "/api/v1/terminal/open", `{"password":"x","cols":80,"rows":24}`, nil); reply.code != http.StatusServiceUnavailable {
		t.Fatalf("open: %d %s", reply.code, reply.raw)
	}
	if reply := f.do(http.MethodPost, "/api/v1/terminal/end", "", nil); reply.code != http.StatusServiceUnavailable {
		t.Fatalf("end: %d %s", reply.code, reply.raw)
	}
}

func TestTerminalWayIsEncrypted(t *testing.T) {
	srv, _ := testServer(t, nil)
	if err := (domainStore{srv.db}).Save(context.Background(), deployment{ZoneName: "example.com", ConsoleHostname: "console.example.com"}); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		base, host string
		want       bool
	}{
		{"http://203.0.113.10:8989", "203.0.113.10:8989", false},
		{"http://203.0.113.10:8989", "console.example.com", true},
		{"http://203.0.113.10:8989", "CONSOLE.example.com", true},
		{"http://203.0.113.10:8989", "console.example.com:8989", false},
		{"http://203.0.113.10:8989", "pgadmin.example.com", false},
		{"http://203.0.113.10:8989", "127.0.0.1:9000", true},
		{"http://203.0.113.10:8989", "localhost:9000", true},
		{"http://203.0.113.10:8989", "[::1]:9000", true},
		{"http://203.0.113.10:8989", "127.0.0.1.example.com", false},
		{"http://203.0.113.10:8989", "", false},
		{"https://panel.example.org", "panel.example.org", true},
		{"http://panel.example.org", "panel.example.org", false},
	} {
		srv.cfg.BaseURL = test.base
		req := httptest.NewRequest(http.MethodGet, "/api/v1/terminal", nil)
		req.Host, req.RemoteAddr = test.host, "127.0.0.1:12345"
		if got := srv.waySecure(req); got != test.want {
			t.Errorf("base %s, host %q: secure = %v", test.base, test.host, got)
		}
	}
	// Whoever sends the name localhost from elsewhere, or through the tunnel, is not this server.
	req := httptest.NewRequest(http.MethodGet, "/api/v1/terminal", nil)
	req.Host, req.RemoteAddr = "localhost:8989", "198.51.100.7:12345"
	if srv.waySecure(req) {
		t.Error("another computer is taken for this server")
	}
	req.RemoteAddr = "127.0.0.1:12345"
	req.Header.Set("CF-Connecting-IP", "198.51.100.7")
	if srv.waySecure(req) {
		t.Error("the tunnel is taken for this server")
	}
	req.Header.Set("CF-Connecting-IP", "")
	if srv.waySecure(req) {
		t.Error("an empty address of the tunnel is taken for no tunnel")
	}
	// The tunnel says when the visitor came to it over http.
	req.Host = "console.example.com"
	for _, test := range []struct {
		ways []string
		want bool
	}{{nil, true}, {[]string{"https"}, true}, {[]string{"HTTPS"}, true}, {[]string{"http"}, false}, {[]string{"https, http"}, false}, {[]string{"https", "http"}, false}, {[]string{"", "http"}, false}} {
		req.Header["X-Forwarded-Proto"] = test.ways
		if got := srv.waySecure(req); got != test.want {
			t.Errorf("a visitor over %q: secure = %v", test.ways, got)
		}
	}
}

func TestTerminalStreamRefusesOtherPages(t *testing.T) {
	f := newTerminalFixture(t)
	key := f.open()
	for name, change := range map[string]func(http.Header){
		"no origin":       func(h http.Header) { h.Del("Origin") },
		"only a referer":  func(h http.Header) { h.Del("Origin"); h.Set("Referer", f.web.URL+"/terminal") },
		"null origin":     func(h http.Header) { h.Set("Origin", "null") },
		"other site":      func(h http.Header) { h.Set("Origin", "https://evil.example") },
		"other port":      func(h http.Header) { h.Set("Origin", "http://127.0.0.1:1") },
		"other scheme":    func(h http.Header) { h.Set("Origin", "https://"+f.host) },
		"rebound name":    func(h http.Header) { h.Set("Origin", "http://evil.example"); h.Set("Host", "evil.example") },
		"other host":      func(h http.Header) { h.Set("Host", "203.0.113.10:8989") },
		"no session":      func(h http.Header) { h.Del("Cookie") },
		"unknown session": func(h http.Header) { h.Set("Cookie", sessionCookieName+"=abc") },
	} {
		_, res, err := f.dial(change)
		if err == nil || res == nil || (res.StatusCode != http.StatusForbidden && res.StatusCode != http.StatusUnauthorized) {
			t.Fatalf("%s: %v, %v", name, res, err)
		}
	}
	// The right page still works, so the refusals above were not by accident.
	if _, ready := f.attach(key, 0); ready["type"] != "ready" {
		t.Fatalf("ready = %v", ready)
	}
}

func TestTerminalStreamNeedsItsKey(t *testing.T) {
	f := newTerminalFixture(t)
	key := f.open()
	for _, wrong := range []string{"", "x", strings.Repeat("A", 43), strings.Repeat("A", 4000)} {
		if reason := f.dialAndDeny(wrong); reason != "denied" {
			t.Fatalf("key %q: %s", wrong, reason)
		}
	}
	// Signing in again makes a new console session. The key belongs to the old one.
	f.signIn()
	if reason := f.dialAndDeny(key); reason != "denied" {
		t.Fatalf("key of an earlier session: %s", reason)
	}
}

func TestTerminalStreamClosesOnNonsense(t *testing.T) {
	f := newTerminalFixture(t)
	key := f.open()
	for name, first := range map[string]string{
		"not JSON": "id", "other type": `{"type":"resize","cols":80,"rows":24}`, "no size": `{"type":"attach","key":"` + key + `"}`,
		"negative position": `{"type":"attach","key":"` + key + `","cols":80,"rows":24,"after":-1}`,
	} {
		conn, _, err := f.dial(nil)
		if err != nil {
			t.Fatal(err)
		}
		f.write(conn, websocket.MessageText, first)
		if _, _, err := f.read(conn); websocket.CloseStatus(err) != websocket.StatusPolicyViolation {
			t.Fatalf("%s: %v", name, err)
		}
	}
	for name, next := range map[string]string{
		"unknown type": `{"type":"exec"}`, "size": `{"type":"resize","cols":1,"rows":0}`, "position": `{"type":"ack","offset":-5}`,
	} {
		conn, ready := f.attach(key, 0)
		if ready["type"] != "ready" {
			t.Fatalf("ready = %v", ready)
		}
		f.write(conn, websocket.MessageText, next)
		if kind, content, err := f.read(conn); err == nil {
			t.Fatalf("%s: the stream goes on with %v %q", name, kind, content)
		}
	}
	conn, _ := f.attach(key, 0)
	f.write(conn, websocket.MessageBinary, strings.Repeat("x", terminalMaxMessage+1))
	// Windows may cut the connection before the reason arrives, because the message was not read to its end.
	if _, _, err := f.read(conn); err == nil {
		t.Fatal("a large message is accepted")
	}
}

func TestTerminalStreamEndsWithTheSession(t *testing.T) {
	f := newTerminalFixture(t)
	f.srv.terminalTimes.session = 20 * time.Millisecond
	key := f.open()
	conn, _ := f.attach(key, 0)
	if err := auth.DeleteOwnerSessions(f.srv.db, 1); err != nil {
		t.Fatal(err)
	}
	f.closed(conn, "signed_out")
	f.signIn()
	if reason := f.dialAndDeny(key); reason != "denied" {
		t.Fatalf("the key after the sign-out: %s", reason)
	}
	if session, _ := f.do(http.MethodGet, "/api/v1/terminal", "", nil).terminal()["session"].(map[string]any); session["attached"] != false {
		t.Fatalf("the shell did not go on: %v", session)
	}
}

func TestTerminalTypingKeepsTheSession(t *testing.T) {
	f := newTerminalFixture(t)
	f.srv.terminalTimes.session, f.srv.terminalTimes.touch = 20*time.Millisecond, 0
	conn, _ := f.attach(f.open(), 0)
	idle := func() string {
		var at string
		if err := f.srv.db.QueryRow(`SELECT idle_expires_at FROM sessions`).Scan(&at); err != nil {
			t.Fatal(err)
		}
		return at
	}
	before := idle()
	time.Sleep(150 * time.Millisecond)
	if idle() != before {
		t.Fatal("a page that only watches keeps the session alive")
	}
	f.write(conn, websocket.MessageBinary, "x")
	f.output(conn, "x")
	for end := time.Now().Add(5 * time.Second); idle() == before; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("typing does not keep the session alive")
		}
	}
}

func TestTerminalStreamNoticesADeadPage(t *testing.T) {
	f := newTerminalFixture(t)
	f.srv.terminalTimes.ping = 50 * time.Millisecond
	f.attach(f.open(), 0) // this client does not read any more, so it answers no ping
	for end := time.Now().Add(5 * time.Second); f.srv.terminalStreams.Load() != 0; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("the stream of a dead page stays")
		}
	}
}

func TestTerminalStreamSaysThatItIsAlive(t *testing.T) {
	f := newTerminalFixture(t)
	f.srv.terminalTimes.ping = 300 * time.Millisecond // a busy PC has to answer a ping in that time
	conn, _ := f.attach(f.open(), 0)
	for range 3 {
		if message := f.message(conn); message["type"] != "alive" {
			t.Fatalf("message = %v", message)
		}
	}
}

func TestTerminalStreamsAreFew(t *testing.T) {
	f := newTerminalFixture(t)
	for range terminalMaxStreams {
		if _, _, err := f.dial(nil); err != nil {
			t.Fatal(err)
		}
	}
	if _, res, err := f.dial(nil); err == nil || res == nil || res.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("one more: %v, %v", res, err)
	}
}

func TestTerminalLargeOutput(t *testing.T) {
	f := newTerminalFixture(t)
	conn, _ := f.attach(f.open(), 0)
	sh := <-f.shells
	const size = 3 << 20
	go func() { _, _ = sh.w.Write(bytes.Repeat([]byte("0123456789abcdef"), size/16)) }()
	var got int64
	for got < size {
		kind, content, err := f.read(conn)
		if err != nil || kind != websocket.MessageBinary {
			t.Fatalf("after %d: %v %q, %v", got, kind, content, err)
		}
		if content[0] != "0123456789abcdef"[got%16] {
			t.Fatalf("a byte is missing before %d", got)
		}
		got += int64(len(content))
		f.write(conn, websocket.MessageText, `{"type":"ack","offset":`+jsonNumber(got)+`}`)
	}
}
