package toolgate

import (
	"bufio"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestGateRequiresLaunch(t *testing.T) {
	t.Parallel()
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "tool-ok")
	}))
	t.Cleanup(upstream.Close)
	store := NewMemory(signedIn)
	gate, err := NewGate(ToolPgAdmin, upstream.URL, store, false, "https://console.example.com")
	if err != nil {
		t.Fatal(err)
	}

	denied := httptest.NewRecorder()
	gate.ServeHTTP(denied, httptest.NewRequest(http.MethodGet, "/", nil))
	if denied.Code != http.StatusSeeOther || denied.Header().Get("Location") != "https://console.example.com/" {
		t.Fatalf("deny = %d %s", denied.Code, denied.Header().Get("Location"))
	}

	raw, err := store.Issue(ToolPgAdmin, "console")
	if err != nil {
		t.Fatal(err)
	}
	launch := httptest.NewRecorder()
	gate.ServeHTTP(launch, httptest.NewRequest(http.MethodGet, LaunchPath+"?ticket="+raw, nil))
	if launch.Code != http.StatusSeeOther {
		t.Fatalf("launch = %d", launch.Code)
	}
	var cookie *http.Cookie
	for _, c := range launch.Result().Cookies() {
		if c.Name == CookieName {
			cookie = c
		}
	}
	if cookie == nil {
		t.Fatal("missing tool cookie")
	}
	if cookie.SameSite != http.SameSiteStrictMode || !cookie.HttpOnly || cookie.Domain != "" || cookie.Secure {
		t.Fatalf("tool cookie flags = %+v", cookie)
	}
	raw, err = store.Issue(ToolPgAdmin, "console")
	if err != nil {
		t.Fatal(err)
	}
	overDomain := httptest.NewRequest(http.MethodGet, LaunchPath+"?ticket="+raw, nil)
	overDomain.Header.Set("X-Forwarded-Proto", "https")
	launch = httptest.NewRecorder()
	gate.ServeHTTP(launch, overDomain)
	if set := launch.Result().Cookies(); len(set) != 1 || !set[0].Secure {
		t.Fatalf("tool cookie over the domain = %+v", set)
	}

	ok := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.AddCookie(cookie)
	gate.ServeHTTP(ok, req)
	if ok.Code != http.StatusOK || ok.Body.String() != "tool-ok" {
		t.Fatalf("proxied = %d %s", ok.Code, ok.Body.String())
	}
}

func TestGateDenyNeverUsesBootstrapOrigin(t *testing.T) {
	t.Parallel()
	store := NewMemory(signedIn)
	gate, err := NewGate(ToolPgAdmin, "http://127.0.0.1:5052", store, false, "http://203.0.113.10:8989")
	if err != nil {
		t.Fatal(err)
	}
	denied := httptest.NewRecorder()
	gate.ServeHTTP(denied, httptest.NewRequest(http.MethodGet, "/", nil))
	if denied.Code != http.StatusForbidden {
		t.Fatalf("bootstrap deny = %d %s", denied.Code, denied.Header().Get("Location"))
	}
	if loc := denied.Header().Get("Location"); strings.Contains(loc, "8989") || strings.Contains(loc, "203.0.113.10") {
		t.Fatalf("redirected to bootstrap: %s", loc)
	}
}

func TestGateDenyFollowsLiveOrigin(t *testing.T) {
	t.Parallel()
	store := NewMemory(signedIn)
	gate, err := NewGate(ToolPgAdmin, "http://127.0.0.1:5052", store, false, "http://203.0.113.10:8989")
	if err != nil {
		t.Fatal(err)
	}
	origin := NewOrigin("")
	gate.UseOrigin(origin)
	denied := httptest.NewRecorder()
	gate.ServeHTTP(denied, httptest.NewRequest(http.MethodGet, "/", nil))
	if denied.Code != http.StatusForbidden {
		t.Fatalf("empty origin deny = %d", denied.Code)
	}
	origin.Set("https://console.redgres.com")
	again := httptest.NewRecorder()
	gate.ServeHTTP(again, httptest.NewRequest(http.MethodGet, "/", nil))
	if again.Code != http.StatusSeeOther || again.Header().Get("Location") != "https://console.redgres.com/" {
		t.Fatalf("live origin deny = %d %s", again.Code, again.Header().Get("Location"))
	}
}

func TestGateInjectsRemoteUserAfterCookie(t *testing.T) {
	t.Parallel()
	var gotUser, gotSpoof string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotUser = r.Header.Get("X-Forwarded-User")
		gotSpoof = r.Header.Get("Remote-User")
		_, _ = io.WriteString(w, "ok")
	}))
	t.Cleanup(upstream.Close)
	store := NewMemory(signedIn)
	gate, err := NewGate(ToolPgAdmin, upstream.URL, store, false, "https://console.example.com")
	if err != nil {
		t.Fatal(err)
	}
	gate.RemoteUser = "admin@redgres.com"
	raw, err := store.Issue(ToolPgAdmin, "console")
	if err != nil {
		t.Fatal(err)
	}
	launch := httptest.NewRecorder()
	gate.ServeHTTP(launch, httptest.NewRequest(http.MethodGet, LaunchPath+"?ticket="+raw, nil))
	var cookie *http.Cookie
	for _, c := range launch.Result().Cookies() {
		if c.Name == CookieName {
			cookie = c
		}
	}
	if cookie == nil {
		t.Fatal("missing tool cookie")
	}
	ok := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set("X-Forwarded-User", "attacker@evil.example")
	req.AddCookie(cookie)
	gate.ServeHTTP(ok, req)
	if ok.Code != http.StatusOK {
		t.Fatalf("proxied = %d", ok.Code)
	}
	if gotUser != "admin@redgres.com" || gotSpoof != "admin@redgres.com" {
		t.Fatalf("remote user = %q spoof=%q", gotUser, gotSpoof)
	}
}

func TestGateProvesItselfToPgAdmin(t *testing.T) {
	t.Parallel()
	var got http.Header
	calls := 0
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Header.Clone()
		calls++
		_, _ = io.WriteString(w, "ok")
	}))
	t.Cleanup(upstream.Close)
	secret := filepath.Join(t.TempDir(), "pgadmin.gate")
	write := func(text string) {
		t.Helper()
		if err := os.WriteFile(secret, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	ask := func(gate *Gate) *httptest.ResponseRecorder {
		t.Helper()
		raw, err := gate.Store.Issue(gate.Tool, "console")
		if err != nil {
			t.Fatal(err)
		}
		launch := httptest.NewRecorder()
		gate.ServeHTTP(launch, httptest.NewRequest(http.MethodGet, LaunchPath+"?ticket="+raw, nil))
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req.Header.Set("X-Pgadmin-Webserver-Secret", "guessed")
		for _, c := range launch.Result().Cookies() {
			req.AddCookie(c)
		}
		rec := httptest.NewRecorder()
		gate.ServeHTTP(rec, req)
		return rec
	}
	gate, err := NewGate(ToolPgAdmin, upstream.URL, NewMemory(signedIn), false, "https://console.example.com")
	if err != nil {
		t.Fatal(err)
	}
	gate.RemoteUser = "admin@redgres.com"
	gate.SecretFile = secret
	account, listens := uint32(pgAdminAccount), true
	gate.listener = func(at netip.AddrPort) (uint32, bool) {
		if "http://"+at.String() != upstream.URL {
			t.Errorf("asked who listens at %s", at)
		}
		return account, listens
	}

	write("first-canary\n")
	if rec := ask(gate); rec.Code != http.StatusOK || got.Get("X-Pgadmin-Webserver-Secret") != "first-canary" || got.Get("X-Forwarded-User") != "admin@redgres.com" {
		t.Fatalf("status = %d, headers named %d, right secret %t", rec.Code, len(got), got.Get("X-Pgadmin-Webserver-Secret") == "first-canary")
	}
	// --repair made a new one while the console runs.
	write("second-canary\n")
	if rec := ask(gate); rec.Code != http.StatusOK || got.Get("X-Pgadmin-Webserver-Secret") != "second-canary" {
		t.Fatalf("after a new secret = %d", rec.Code)
	}
	before := calls
	for _, text := range []string{"", " \n", strings.Repeat("x", maxSecretBytes+1)} {
		write(text)
		if rec := ask(gate); rec.Code != http.StatusServiceUnavailable || calls != before || rec.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("with a secret of %d bytes = %d, asked pgAdmin %t", len(text), rec.Code, calls != before)
		}
	}
	// The port of pgAdmin while it is away: a website that listens there gets nothing.
	write("third-canary\n")
	for name, c := range map[string]struct {
		account uint32
		listens bool
		says    string
	}{
		"another program":    {33, true, "ss -ltnp 'sport = :"},
		"root":               {0, true, "Another program"},
		"nobody, or unknown": {pgAdminAccount, false, "pgAdmin does not answer."},
	} {
		account, listens = c.account, c.listens
		if rec := ask(gate); rec.Code != http.StatusServiceUnavailable || calls != before || rec.Header().Get("Cache-Control") != "no-store" ||
			!strings.Contains(rec.Body.String(), c.says) || strings.Contains(rec.Body.String(), "canary") {
			t.Errorf("%s = %d %s, asked it %t", name, rec.Code, rec.Body, calls != before)
		}
	}
	account, listens = pgAdminAccount, true
	if rec := ask(gate); rec.Code != http.StatusOK {
		t.Fatalf("with pgAdmin again = %d", rec.Code)
	}
	before = calls
	gate.SecretFile = filepath.Join(filepath.Dir(secret), "missing")
	// upgrade.sh takes --repair, install.sh does not.
	if rec := ask(gate); rec.Code != http.StatusServiceUnavailable || calls != before || strings.Contains(rec.Body.String(), "missing") || !strings.Contains(rec.Body.String(), "Run upgrade.sh with --repair") {
		t.Fatalf("without the file = %d %s", rec.Code, rec.Body)
	}

	// Redis Insight has no secret, and never gets one that a browser sends.
	other, err := NewGate(ToolRedisInsight, upstream.URL, NewMemory(signedIn), false, "https://console.example.com")
	if err != nil {
		t.Fatal(err)
	}
	if rec := ask(other); rec.Code != http.StatusOK || got.Get("X-Pgadmin-Webserver-Secret") != "" {
		t.Fatalf("the other tool = %d", rec.Code)
	}
}

// Redis Insight asks nobody for a password. So the gate goes through the socket that only the console
// can open, and never to the port, where any program of the server can wait, or could go in itself.
func TestGateReachesRedisInsightThroughItsSocketOnly(t *testing.T) {
	t.Parallel()
	port := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("the port was asked for %s", r.URL)
	}))
	t.Cleanup(port.Close)
	path := filepath.Join(t.TempDir(), "h.sock")
	listener, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	tool := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Upgrade") == "" {
			_, _ = io.WriteString(w, r.Host+r.URL.Path)
			return
		}
		conn, rw, err := http.NewResponseController(w).Hijack()
		if err != nil {
			t.Error(err)
			return
		}
		defer conn.Close()
		_, _ = rw.WriteString("HTTP/1.1 101 Switching Protocols\r\nConnection: Upgrade\r\nUpgrade: websocket\r\n\r\n")
		_ = rw.Flush()
		line, _ := rw.ReadString('\n')
		_, _ = io.WriteString(conn, "back "+line)
	})}
	go func() { _ = tool.Serve(listener) }()
	t.Cleanup(func() { _ = tool.Close() })

	gate, err := NewGate(ToolRedisInsight, port.URL, NewMemory(signedIn), false, "https://console.example.com")
	if err != nil {
		t.Fatal(err)
	}
	gate.UseSocket(path)
	front := httptest.NewServer(gate)
	t.Cleanup(front.Close)
	raw, err := gate.Store.Issue(ToolRedisInsight, "console")
	if err != nil {
		t.Fatal(err)
	}
	token, err := gate.Store.Consume(raw, ToolRedisInsight)
	if err != nil {
		t.Fatal(err)
	}
	send := func(more string) (net.Conn, *bufio.Reader, *http.Response) {
		t.Helper()
		conn, err := net.Dial("tcp", strings.TrimPrefix(front.URL, "http://"))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = conn.Close() })
		_ = conn.SetDeadline(time.Now().Add(10 * time.Second))
		if _, err := io.WriteString(conn, "GET /browser HTTP/1.1\r\nHost: redis.example.com\r\n"+more+"\r\n"); err != nil {
			t.Fatal(err)
		}
		reader := bufio.NewReader(conn)
		res, err := http.ReadResponse(reader, nil)
		if err != nil {
			t.Fatal(err)
		}
		return conn, reader, res
	}
	cookie := "Cookie: " + CookieName + "=" + token + "\r\n"
	if _, _, res := send(""); res.StatusCode != http.StatusSeeOther {
		t.Errorf("without the cookie = %d", res.StatusCode)
	}
	_, _, res := send(cookie)
	if body, _ := io.ReadAll(res.Body); res.StatusCode != http.StatusOK || string(body) != "redis.example.com/browser" {
		t.Errorf("page = %d %s", res.StatusCode, body)
	}
	conn, reader, res := send(cookie + "Connection: Upgrade\r\nUpgrade: websocket\r\n")
	if res.StatusCode != http.StatusSwitchingProtocols {
		t.Fatalf("WebSocket = %d", res.StatusCode)
	}
	_, _ = io.WriteString(conn, "there\n")
	if line, _ := reader.ReadString('\n'); line != "back there\n" {
		t.Errorf("over the WebSocket: %q", line)
	}
	_ = conn.Close()

	// Without its door it does not answer, whatever stands at the port.
	_ = tool.Close()
	_, _, res = send(cookie)
	body, _ := io.ReadAll(res.Body)
	if res.StatusCode != http.StatusServiceUnavailable || res.Header.Get("Cache-Control") != "no-store" || !strings.Contains(string(body), "docker restart redgres-redisinsight") {
		t.Errorf("without its door = %d %s", res.StatusCode, body)
	}
}

func TestGateHeadDoesNotConsumeTicket(t *testing.T) {
	t.Parallel()
	store := NewMemory(signedIn)
	gate, err := NewGate(ToolPgAdmin, "http://127.0.0.1:5052", store, false, "https://console.example.com")
	if err != nil {
		t.Fatal(err)
	}
	raw, err := store.Issue(ToolPgAdmin, "console")
	if err != nil {
		t.Fatal(err)
	}
	head := httptest.NewRecorder()
	gate.ServeHTTP(head, httptest.NewRequest(http.MethodHead, LaunchPath+"?ticket="+raw, nil))
	if head.Code != http.StatusMethodNotAllowed {
		t.Fatalf("HEAD launch = %d", head.Code)
	}
	get := httptest.NewRecorder()
	gate.ServeHTTP(get, httptest.NewRequest(http.MethodGet, LaunchPath+"?ticket="+raw, nil))
	if get.Code != http.StatusSeeOther {
		t.Fatalf("GET after HEAD = %d", get.Code)
	}
}

func TestGateClosesOpenWebSocketAfterSignOut(t *testing.T) {
	t.Parallel()
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, rw, err := http.NewResponseController(w).Hijack()
		if err != nil {
			t.Error(err)
			return
		}
		defer conn.Close()
		_, _ = rw.WriteString("HTTP/1.1 101 Switching Protocols\r\nConnection: Upgrade\r\nUpgrade: websocket\r\n\r\nhello")
		_ = rw.Flush()
		_, _ = io.Copy(io.Discard, conn)
	}))
	t.Cleanup(upstream.Close)
	var signedOut atomic.Bool
	store := NewMemory(func(string) bool { return !signedOut.Load() })
	gate, err := NewGate(ToolPgAdmin, upstream.URL, store, false, "https://console.example.com")
	if err != nil {
		t.Fatal(err)
	}
	gate.checkEvery = 20 * time.Millisecond
	front := httptest.NewServer(gate)
	t.Cleanup(front.Close)
	raw, err := store.Issue(ToolPgAdmin, "console")
	if err != nil {
		t.Fatal(err)
	}
	token, err := store.Consume(raw, ToolPgAdmin)
	if err != nil {
		t.Fatal(err)
	}

	conn, err := net.Dial("tcp", strings.TrimPrefix(front.URL, "http://"))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(10 * time.Second))
	if _, err := io.WriteString(conn, "GET / HTTP/1.1\r\nHost: tool\r\nConnection: Upgrade\r\nUpgrade: websocket\r\nCookie: "+CookieName+"="+token+"\r\n\r\n"); err != nil {
		t.Fatal(err)
	}
	reader := bufio.NewReader(conn)
	res, err := http.ReadResponse(reader, nil)
	if err != nil || res.StatusCode != http.StatusSwitchingProtocols {
		t.Fatalf("upgrade = %v err = %v", res, err)
	}
	greeting := make([]byte, 5)
	if _, err := io.ReadFull(reader, greeting); err != nil || string(greeting) != "hello" {
		t.Fatalf("greeting = %q err = %v", greeting, err)
	}
	signedOut.Store(true)
	if _, err := reader.ReadByte(); err == nil {
		t.Fatal("received data after sign-out")
	} else if ne, ok := err.(net.Error); ok && ne.Timeout() {
		t.Fatal("the WebSocket stayed open after sign-out")
	}
}
