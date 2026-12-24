package httpapi

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SSujitX/redgres/internal/hostlogs"
)

// logsHelper is a helper that gives one fixed answer and keeps the requests.
type logsHelper struct {
	mu       sync.Mutex
	answer   string
	requests []string
}

func (h *logsHelper) set(answer string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.answer, h.requests = answer, nil
}

func (h *logsHelper) last() string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return strings.Join(h.requests, "|")
}

func logsSession(t *testing.T) (*Server, *logsHelper, *bytes.Buffer, func(path string) *httptest.ResponseRecorder) {
	t.Helper()
	srv, cookie := auditSession(t)
	helper, log := &logsHelper{}, &bytes.Buffer{}
	socket := filepath.Join(t.TempDir(), "l.sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			line, _ := bufio.NewReader(conn).ReadString('\n')
			helper.mu.Lock()
			helper.requests = append(helper.requests, strings.TrimSpace(line))
			answer := helper.answer
			helper.mu.Unlock()
			_, _ = conn.Write([]byte(answer))
			_ = conn.Close()
		}
	}()
	srv.logs = hostlogs.Client{Socket: socket}
	srv.log = slog.New(slog.NewTextHandler(log, nil))
	return srv, helper, log, func(path string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, authed(http.MethodGet, path, cookie, "", ""))
		if rec.Header().Get("Cache-Control") != "no-store" {
			t.Errorf("%s: Cache-Control = %q", path, rec.Header().Get("Cache-Control"))
		}
		return rec
	}
}

func TestLogsNeedSessionAndCapability(t *testing.T) {
	srv, _ := testServer(t, nil)
	for _, path := range []string{"/api/v1/logs", "/api/v1/logs/postgres"} {
		rec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != http.StatusUnauthorized {
			t.Errorf("%s: %d", path, rec.Code)
		}
	}
	if !hasCapability("platform.logs") {
		t.Error("platform.logs must be a default capability")
	}
}

func TestLogSources(t *testing.T) {
	_, helper, _, get := logsSession(t)
	var list []string
	for _, id := range []string{"redgres", "backup", "terminal", "tunnel", "certificates", "postgres", "pgbouncer", "redis", "pgadmin", "redisinsight", "system", "kernel", "sign-ins", "firewall", "packages", "docker"} {
		list = append(list, fmt.Sprintf(`{"id":%q,"available":true,"origin":"x"}`, id))
	}
	sources := `"sources":[` + strings.Join(list, ",") + `]`
	helper.set("{" + sources + "}\n")
	rec := get("/api/v1/logs")
	if rec.Code != http.StatusOK || !strings.HasPrefix(rec.Body.String(), "{"+sources+`,"request_id":"`) {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	if helper.last() != `{"op":"sources"}` {
		t.Fatalf("asked %s", helper.last())
	}
	helper.set(`{"sources":[]}` + "\n")
	if rec := get("/api/v1/logs"); rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("no sources: %d %s", rec.Code, rec.Body)
	}
}

func TestLogRead(t *testing.T) {
	_, helper, _, get := logsSession(t)
	const page = `"entries":[{"id":"f9.1","time":"2026-12-23T10:00:00.123456Z","level":"error","origin":"app@storefront","text":"a \u003cb\u003e","cut":false}],"older":"f1.0011223344556677","newest":"f9.0011223344556677","partial":true`
	helper.set("{" + page + "}\n")
	rec := get("/api/v1/logs/postgres")
	if rec.Code != http.StatusOK || !strings.HasPrefix(rec.Body.String(), "{"+page+`,"request_id":"`) {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	if want := `{"op":"read","source":"postgres","limit":200}`; helper.last() != want {
		t.Fatalf("asked %s", helper.last())
	}
	get("/api/v1/logs/sign-ins?limit=500&level=warning&q=%2D-file%3D%2Fx+%C3%A4&since=7d&after=f9.0011223344556677&path=/etc/shadow")
	if want := `|{"op":"read","source":"sign-ins","limit":500,"level":"warning","q":"--file=/x ä","since":"7d","after":"f9.0011223344556677"}`; !strings.HasSuffix(helper.last(), want) {
		t.Fatalf("asked %s", helper.last())
	}
	helper.set(`{"entries":[],"older":"","newest":"","partial":false}` + "\n")
	if rec := get("/api/v1/logs/redis"); rec.Code != http.StatusOK || !strings.HasPrefix(rec.Body.String(), `{"entries":[],"older":"","newest":"","partial":false,`) {
		t.Fatalf("empty: %d %s", rec.Code, rec.Body)
	}
}

func TestFollowingALogDoesNotKeepTheSession(t *testing.T) {
	srv, helper, _, get := logsSession(t)
	helper.set(`{"entries":[],"older":"","newest":"f9.0011223344556677","partial":false}` + "\n")
	idle := func() (at string) {
		t.Helper()
		if err := srv.db.QueryRow(`SELECT idle_expires_at FROM sessions`).Scan(&at); err != nil {
			t.Fatal(err)
		}
		return at
	}
	before := idle()
	time.Sleep(20 * time.Millisecond)
	if rec := get("/api/v1/logs/redis?after=f9.0011223344556677"); rec.Code != http.StatusOK || idle() != before {
		t.Fatalf("a page that only watches keeps the session alive: %d", rec.Code)
	}
	if get("/api/v1/logs/redis"); idle() == before {
		t.Fatal("reading a log does not keep the session alive")
	}
	if _, err := srv.db.Exec(`UPDATE sessions SET idle_expires_at = ?`, time.Now().Add(-time.Minute).UTC().Format(time.RFC3339Nano)); err != nil {
		t.Fatal(err)
	}
	if rec := get("/api/v1/logs/redis?after=f9.0011223344556677"); rec.Code != http.StatusUnauthorized {
		t.Fatalf("an expired session follows a log: %d", rec.Code)
	}
}

func TestLogReadRefusesBeforeAsking(t *testing.T) {
	_, helper, _, get := logsSession(t)
	helper.set(`{"entries":[]}` + "\n")
	for query, field := range map[string]string{
		"limit=0": "limit", "limit=501": "limit", "limit=-1": "limit", "limit=1e3": "limit", "limit=99999999999999999999": "limit",
		"level=fatal": "level", "level=--x": "level", "since=2h": "since", "since=-1h": "since",
		"q=a%0Ab": "q", "q=a%00b": "q", "q=%FF": "q", "q=" + strings.Repeat("a", 201): "q",
		"before=../x": "before", "before=j1%3B2": "before", "before=" + strings.Repeat("a", 300): "before", "after=--file": "after",
		"before=f1.0011223344556677&after=f1.0011223344556677": "before",
	} {
		rec := get("/api/v1/logs/system?" + query)
		var body errorBody
		if json.Unmarshal(rec.Body.Bytes(), &body) != nil || rec.Code != http.StatusBadRequest || body.Error.Code != CodeValidationError || body.Error.Fields[field] != "invalid" {
			t.Errorf("%.60s: %d %s", query, rec.Code, rec.Body)
		}
	}
	if rec := get("/api/v1/logs/system?q=%zz"); rec.Code != http.StatusBadRequest {
		t.Errorf("broken query: %d", rec.Code)
	}
	for _, source := range []string{"nginx", "Redis", "%2e%2e", "..%2Fsystem", "system%00", "--unit", "system%2Fx"} {
		if rec := get("/api/v1/logs/" + source); rec.Code != http.StatusNotFound && rec.Code != http.StatusOK || rec.Code == http.StatusOK && !strings.Contains(rec.Body.String(), "sources") {
			t.Errorf("%s: %d %s", source, rec.Code, rec.Body)
		}
	}
	if strings.Contains(helper.last(), "read") {
		t.Fatalf("asked %s", helper.last())
	}
	helper.set(`{"entries":[]}` + "\n")
	if rec := get("/api/v1/logs/system?q=" + strings.Repeat("%C3%A4", 200)); rec.Code != http.StatusOK {
		t.Errorf("200 characters: %d %s", rec.Code, rec.Body)
	}
}

func TestLogHelperFailures(t *testing.T) {
	srv, helper, log, get := logsSession(t)
	for _, test := range []struct {
		name, path, answer string
		status             int
		code               string
	}{
		{"unknown source", "/api/v1/logs/system", `{"error":"unknown_source"}`, 404, CodeNotFound},
		{"bad position", "/api/v1/logs/system?after=f1.0011223344556677", `{"error":"bad_position"}`, 400, CodeValidationError},
		{"failed", "/api/v1/logs/redis", `{"error":"failed","detail":"docker: cannot connect canary-detail"}`, 503, CodeDependencyUnavailable},
		{"no answer", "/api/v1/logs/redis", ``, 503, CodeDependencyUnavailable},
		{"not JSON", "/api/v1/logs/redis", `canary-detail`, 503, CodeDependencyUnavailable},
		{"no page", "/api/v1/logs/redis", `{}`, 503, CodeDependencyUnavailable},
		{"too long", "/api/v1/logs/redis", `{"older":"` + strings.Repeat("canary-detail ", 100_000) + `","entries":[]}`, 503, CodeDependencyUnavailable},
	} {
		helper.set(strings.TrimPrefix(test.answer+"\n", "\n"))
		rec := get(test.path)
		var body errorBody
		if json.Unmarshal(rec.Body.Bytes(), &body) != nil || rec.Code != test.status || body.Error.Code != test.code || strings.Contains(rec.Body.String(), "canary-detail") {
			t.Errorf("%s: %d %.300s", test.name, rec.Code, rec.Body)
		}
	}
	// The page asks again every two seconds; the log gets the reason once.
	log.Reset()
	helper.set(`{"error":"failed","detail":"docker: cannot connect"}` + "\n")
	for range 5 {
		get("/api/v1/logs/redis")
	}
	if n := strings.Count(log.String(), "cannot connect"); n != 1 {
		t.Errorf("logged %d times:\n%s", n, log)
	}
	srv.logs = hostlogs.Client{Socket: filepath.Join(t.TempDir(), "none.sock")}
	if rec := get("/api/v1/logs"); rec.Code != http.StatusServiceUnavailable || strings.Contains(rec.Body.String(), "sock") {
		t.Errorf("no helper: %d %s", rec.Code, rec.Body)
	}
}
