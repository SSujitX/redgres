package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/SSujitX/redgres/internal/apikeys"
	"github.com/SSujitX/redgres/internal/hostlogs"
	"github.com/SSujitX/redgres/internal/retention"
)

// usageHelper is a logs helper that only says how much space the logs take.
type usageHelper struct {
	logsReader
	usage func(ctx context.Context) (hostlogs.Usage, error)
}

func (h usageHelper) Usage(ctx context.Context) (hostlogs.Usage, error) { return h.usage(ctx) }

type storageFixture struct {
	*testing.T
	srv          *Server
	h            http.Handler
	cookie, csrf string
	log          strings.Builder
}

func newStorageFixture(t *testing.T) *storageFixture {
	t.Helper()
	srv, _ := testServer(t, nil)
	f := &storageFixture{T: t, srv: srv}
	srv.log = slog.New(slog.NewTextHandler(&f.log, nil))
	srv.logs = usageHelper{usage: func(context.Context) (hostlogs.Usage, error) {
		return hostlogs.Usage{SystemBytes: 300 << 20, DatabaseBytes: 7}, nil
	}}
	seedOwner(t, srv)
	f.h = srv.Handler()
	f.cookie, f.csrf = login(t, f.h)
	return f
}

func (f *storageFixture) put(target, body string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	f.h.ServeHTTP(rec, authed(http.MethodPut, "/api/v1/storage/"+target, f.cookie, f.csrf, body))
	return rec
}

func (f *storageFixture) get() (storageBody, string) {
	f.Helper()
	rec := httptest.NewRecorder()
	f.h.ServeHTTP(rec, authed(http.MethodGet, "/api/v1/storage", f.cookie, "", ""))
	var body storageBody
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || rec.Code != http.StatusOK {
		f.Fatalf("%d %s", rec.Code, rec.Body)
	}
	return body, rec.Body.String()
}

func (f *storageFixture) audited() []string {
	f.Helper()
	rows, err := f.srv.db.Query(`SELECT actor || ' ' || COALESCE(target, '') || ' ' || outcome || ' ' || metadata FROM audit_events WHERE action = 'settings.storage' AND ` + ownWords + ` ORDER BY id`)
	if err != nil {
		f.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var event string
		if err := rows.Scan(&event); err != nil {
			f.Fatal(err)
		}
		out = append(out, event)
	}
	return out
}

// event writes an audit event from days ago.
func (f *storageFixture) event(action string, days int) {
	f.Helper()
	if _, err := f.srv.db.Exec(`INSERT INTO audit_events (action, outcome, request_id, created_at) VALUES (?, 'success', '', ?)`,
		action, time.Now().UTC().AddDate(0, 0, -days).Format(time.RFC3339Nano)); err != nil {
		f.Fatal(err)
	}
}

func (f *storageFixture) limitFile() string {
	raw, _ := os.ReadFile(filepath.Join(f.srv.stateDir(), retention.LogLimitFile))
	return strings.TrimSpace(string(raw))
}

func TestStorage(t *testing.T) {
	f := newStorageFixture(t)
	f.srv.logs = usageHelper{usage: func(ctx context.Context) (hostlogs.Usage, error) {
		if until, ok := ctx.Deadline(); !ok || time.Until(until) > 5*time.Second {
			t.Error("the answer waits too long for the helper")
		}
		return hostlogs.Usage{SystemBytes: 300 << 20, DatabaseBytes: 7}, nil
	}}
	if _, err := f.srv.db.Exec(`DELETE FROM audit_events`); err != nil {
		t.Fatal(err)
	}
	got, raw := f.get()
	const start = `"logs":{"limit_mb":1024,"choices_mb":[256,512,1024,2048,5120],"used":{"system_bytes":314572800,"database_bytes":7}},` +
		`"audit":{"keep_days":365,"choices_days":[30,90,180,365],"max_events":100000,"events":0,"oldest_at":null},"installed_at":"`
	if !strings.Contains(raw, start) {
		t.Fatalf("start = %s", raw)
	}
	if runtime.GOOS == "linux" {
		if got.Disk == nil || got.Disk.FreeBytes <= 0 || got.Disk.TotalBytes < got.Disk.FreeBytes {
			t.Fatalf("disk = %s", raw)
		}
	} else if !strings.HasPrefix(raw, `{"disk":null,`) {
		t.Fatalf("disk = %s", raw)
	}
	f.event("new", 1)
	f.event("old", 12)
	got, raw = f.get()
	if got.Audit.Events != 2 || got.Audit.OldestAt == nil {
		t.Fatalf("audit = %s", raw)
	}
	if at, err := time.Parse(time.RFC3339, *got.Audit.OldestAt); err != nil || time.Since(at).Round(time.Hour) != 12*24*time.Hour {
		t.Fatalf("oldest = %s", raw)
	}
	// The log of an old server can come here, and this one is as young as before.
	if at, err := time.Parse(time.RFC3339, got.InstalledAt); err != nil || time.Since(at) > time.Hour {
		t.Fatalf("installed = %s", raw)
	}
}

func TestStorageWithoutTheLogsHelper(t *testing.T) {
	f := newStorageFixture(t)
	f.srv.logs = usageHelper{usage: func(context.Context) (hostlogs.Usage, error) {
		return hostlogs.Usage{SystemBytes: 9}, errors.New("canary: no helper")
	}}
	for range 3 {
		if got, raw := f.get(); got.Logs.Used != nil || got.Logs.LimitMB != 1024 || got.Audit.Events == 0 || strings.Contains(raw, "canary") {
			t.Fatalf("answer = %s", raw)
		}
	}
	if n := strings.Count(f.log.String(), "canary"); n != 1 {
		t.Fatalf("logged %d times: %s", n, f.log.String())
	}
	// Every place taken by other pages.
	for range cap(f.srv.logsSlots) {
		f.srv.logsSlots <- struct{}{}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if got := f.srv.logsUsage(httptest.NewRequest("GET", "/", nil).WithContext(ctx)); got != nil {
		t.Fatalf("used = %+v", got)
	}
}

func TestLowerLimitsNeedTheOwnerPassword(t *testing.T) {
	f := newStorageFixture(t)
	f.srv.WriteLogLimit()
	if got := f.limitFile(); got != "1024" {
		t.Fatalf("file at start = %q", got)
	}
	const canary = "not-the-password-canary"
	for _, step := range []struct {
		target, body string
		status       int
		answer       string
		limit, days  int
	}{
		{"logs", `{"limit_mb":512}`, 403, CodeReauthRequired, 1024, 365},
		{"logs", `{"limit_mb":512,"owner_password":"` + canary + `"}`, 403, CodeReauthRequired, 1024, 365},
		{"logs", `{"limit_mb":512,"owner_password":"` + ownerPassword + `"}`, 200, `{"limit_mb":512,"request_id":"`, 512, 365},
		{"logs", `{"limit_mb":512}`, 200, `{"limit_mb":512,`, 512, 365},
		{"logs", `{"limit_mb":5120}`, 200, `{"limit_mb":5120,`, 5120, 365},
		{"audit", `{"keep_days":90}`, 403, CodeReauthRequired, 5120, 365},
		{"audit", `{"keep_days":90,"owner_password":"` + ownerPassword + `"}`, 200, `{"keep_days":90,"request_id":"`, 5120, 90},
		{"audit", `{"keep_days":180}`, 200, `{"keep_days":180,`, 5120, 180},
	} {
		rec := f.put(step.target, step.body)
		if rec.Code != step.status || !strings.Contains(rec.Body.String(), step.answer) || strings.Contains(rec.Body.String(), canary) {
			t.Fatalf("%s: %d %s", step.body, rec.Code, rec.Body)
		}
		if got, raw := f.get(); got.Logs.LimitMB != step.limit || got.Audit.KeepDays != step.days {
			t.Fatalf("after %s: %s", step.body, raw)
		}
		if got := retention.ReadLogLimit(f.srv.stateDir()); got != step.limit {
			t.Fatalf("after %s the job has %d", step.body, got)
		}
	}
	want := []string{
		`admin logs, 1024 to 512 MB failure {"from":1024,"to":512}`, `admin logs, 1024 to 512 MB failure {"from":1024,"to":512}`, `admin logs, 1024 to 512 MB success {"from":1024,"to":512}`,
		`admin logs, 512 to 512 MB success {"from":512,"to":512}`, `admin logs, 512 to 5120 MB success {"from":512,"to":5120}`,
		`admin audit log, 365 to 90 days failure {"from":365,"to":90}`, `admin audit log, 365 to 90 days success {"from":365,"to":90}`, `admin audit log, 90 to 180 days success {"from":90,"to":180}`,
	}
	if got := f.audited(); !slices.Equal(got, want) {
		t.Fatalf("audit = %q", got)
	}
}

func TestStorageRefusals(t *testing.T) {
	f := newStorageFixture(t)
	tx, err := f.srv.db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	_, key, err := apikeys.CreateTx(tx, "everything", apikeys.Grantable, 30, time.Now())
	if err = errors.Join(err, tx.Commit()); err != nil {
		t.Fatal(err)
	}
	for target, field := range map[string]string{"logs": "limit_mb", "audit": "keep_days"} {
		good := map[string]string{"logs": `{"limit_mb":2048}`, "audit": `{"keep_days":365}`}[target]
		for name, tc := range map[string]struct {
			body   string
			change func(*http.Request)
			status int
			code   string
			field  string
		}{
			"no session":    {good, func(r *http.Request) { r.Header.Del("Cookie") }, 401, CodeUnauthorized, ""},
			"no csrf":       {good, func(r *http.Request) { r.Header.Del(csrfHeader) }, 403, CodeCSRFInvalid, ""},
			"other origin":  {good, func(r *http.Request) { r.Header.Set("Origin", "https://evil.example") }, 403, CodeCSRFInvalid, ""},
			"not listed":    {`{"` + field + `":300}`, nil, 400, CodeValidationError, field},
			"zero":          {`{"` + field + `":0,"owner_password":"` + ownerPassword + `"}`, nil, 400, CodeValidationError, field},
			"negative":      {`{"` + field + `":-30,"owner_password":"` + ownerPassword + `"}`, nil, 400, CodeValidationError, field},
			"no value":      {`{"owner_password":"` + ownerPassword + `"}`, nil, 400, CodeValidationError, field},
			"text":          {`{"` + field + `":"512"}`, nil, 400, CodeValidationError, ""},
			"unknown field": {strings.TrimSuffix(good, "}") + `,"now":true}`, nil, 400, CodeValidationError, ""},
			"no body":       {``, nil, 400, CodeValidationError, ""},
			"a key with every right": {good, func(r *http.Request) {
				r.Header.Set("Authorization", "Bearer "+key)
				r.Host, r.RemoteAddr = "127.0.0.1:8790", "127.0.0.1:12345"
			}, 403, CodeConsoleOnly, ""},
		} {
			req := authed(http.MethodPut, "/api/v1/storage/"+target, f.cookie, f.csrf, tc.body)
			if tc.change != nil {
				tc.change(req)
			}
			rec := httptest.NewRecorder()
			f.h.ServeHTTP(rec, req)
			if rec.Code != tc.status {
				t.Errorf("%s, %s: %d %s", target, name, rec.Code, rec.Body)
				continue
			}
			if got := errorOf(t, rec); got.Code != tc.code || (tc.field != "" && got.Fields[tc.field] != "invalid") {
				t.Errorf("%s, %s: %+v", target, name, got)
			}
		}
	}
	if got, raw := f.get(); got.Logs.LimitMB != 1024 || got.Audit.KeepDays != 365 || len(f.audited()) != 0 || f.limitFile() != "" {
		t.Fatalf("a refused request changed something: %s %q", raw, f.audited())
	}
	// The same key may read.
	req := keyRequest(http.MethodGet, "/api/v1/storage", key, "")
	rec := httptest.NewRecorder()
	if f.h.ServeHTTP(rec, req); rec.Code != http.StatusOK {
		t.Fatalf("read with a key: %d %s", rec.Code, rec.Body)
	}
}

func TestLimitThatCannotBeWrittenIsNotStored(t *testing.T) {
	f := newStorageFixture(t)
	file := filepath.Join(f.srv.stateDir(), retention.LogLimitFile)
	if err := os.MkdirAll(filepath.Join(file, "in the way"), 0o700); err != nil {
		t.Fatal(err)
	}
	rec := f.put("logs", `{"limit_mb":2048}`)
	if rec.Code != http.StatusServiceUnavailable || errorOf(t, rec).Message != logLimitUnwritten {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	if got, raw := f.get(); got.Logs.LimitMB != 1024 {
		t.Fatalf("the console shows a limit the job does not have: %s", raw)
	}
	if got := f.audited(); !slices.Equal(got, []string{`admin logs, 1024 to 2048 MB failure {"from":1024,"to":2048}`}) {
		t.Fatalf("audit = %q", got)
	}
	if !strings.Contains(f.log.String(), "log limit not written") {
		t.Fatalf("log = %s", f.log.String())
	}
	if left, _ := filepath.Glob(filepath.Join(f.srv.stateDir(), ".log-limit-*")); len(left) != 0 {
		t.Fatalf("left behind: %q", left)
	}
	if err := os.RemoveAll(file); err != nil {
		t.Fatal(err)
	}
	if rec := f.put("logs", `{"limit_mb":2048}`); rec.Code != http.StatusOK || f.limitFile() != "2048" {
		t.Fatalf("%d %s, file %q", rec.Code, rec.Body, f.limitFile())
	}
	// The next start repairs a file that was lost.
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	if f.srv.WriteLogLimit(); f.limitFile() != "2048" {
		t.Fatalf("file after a start = %q", f.limitFile())
	}
}

func TestFailedCommitGivesTheJobTheOldLimit(t *testing.T) {
	f := newStorageFixture(t)
	f.srv.WriteLogLimit()
	// A foreign key that is checked at the commit makes the commit fail.
	if _, err := f.srv.db.Exec(`CREATE TABLE spoil (id INTEGER REFERENCES owners(id) DEFERRABLE INITIALLY DEFERRED);
CREATE TRIGGER spoil_commit AFTER INSERT ON audit_events BEGIN INSERT INTO spoil VALUES (-1); END`); err != nil {
		t.Fatal(err)
	}
	if rec := f.put("logs", `{"limit_mb":2048}`); rec.Code != http.StatusServiceUnavailable || f.limitFile() != "1024" {
		t.Fatalf("%d %s, file %q", rec.Code, rec.Body, f.limitFile())
	}
}

func TestFewerDaysDeleteOldEventsAtOnce(t *testing.T) {
	f := newStorageFixture(t)
	count := func(action string) (n int) {
		t.Helper()
		if err := f.srv.db.QueryRow(`SELECT count(*) FROM audit_events WHERE action = ?`, action).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	gone := func(action string) {
		t.Helper()
		for until := time.Now().Add(10 * time.Second); count(action) > 0; time.Sleep(5 * time.Millisecond) {
			if time.Now().After(until) {
				t.Fatalf("%q is still there", action)
			}
		}
	}
	for name, days := range map[string]int{"400": 400, "200": 200, "60": 60, "20": 20} {
		f.event(name, days)
	}
	ctx, cancel := context.WithCancel(context.Background())
	ended := make(chan struct{})
	go func() {
		defer close(ended)
		f.srv.KeepAuditLogShort(ctx)
	}()
	gone("400")
	for _, days := range []string{"180", "90", "30"} {
		if rec := f.put("audit", `{"keep_days":`+days+`,"owner_password":"`+ownerPassword+`"}`); rec.Code != http.StatusOK {
			t.Fatalf("%d %s", rec.Code, rec.Body)
		}
		gone("200")
		if days != "30" && count("60") != 1 {
			t.Fatalf("%s days: an event from 60 days ago is gone", days)
		}
	}
	gone("60")
	if count("20") != 1 {
		t.Fatal("an event from 20 days ago is gone")
	}
	cancel()
	select {
	case <-ended:
	case <-time.After(10 * time.Second):
		t.Fatal("the loop goes on")
	}
}
