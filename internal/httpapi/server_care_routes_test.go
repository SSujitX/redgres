package httpapi

import (
	"context"
	"encoding/json"
	"io/fs"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"

	"github.com/SSujitX/redgres/internal/buildinfo"
	"github.com/SSujitX/redgres/internal/servercare"
)

const (
	carePath = "/api/v1/server/care"
	thisBoot = "11111111-1111-4111-8111-111111111111"
	oldBoot  = "00000000-0000-4000-8000-000000000000"
	carePlan = "0123456789abcdef0123456789abcdef"
)

// careFixture is a server with the root job installed. The test is the job.
type careFixture struct {
	*testing.T
	srv          *Server
	h            http.Handler
	cookie, csrf string
	jobRuns      atomic.Bool
	log          strings.Builder
}

func newCareFixture(t *testing.T) *careFixture {
	t.Helper()
	srv, _ := testServer(t, nil)
	f := &careFixture{T: t, srv: srv}
	srv.log = slog.New(slog.NewJSONHandler(&f.log, nil))
	dir := t.TempDir()
	srv.care = careHost{
		unitFile: filepath.Join(dir, "redgres-care.path"), request: filepath.Join(dir, "request"),
		state: filepath.Join(dir, "state.json"), run: filepath.Join(dir, "run.json"), output: filepath.Join(dir, "run.log"),
		boot:  func() (string, time.Time) { return thisBoot, time.Now().Add(-24 * time.Hour) },
		job:   func() (bool, bool) { return f.jobRuns.Load(), true },
		cache: func() int64 { return 4242 },
	}
	srv.careTimes.poll = 5 * time.Millisecond
	f.write(srv.care.unitFile, "[Path]\n")
	f.say(srv.care.state, servercare.State{At: time.Now(), Plan: carePlan, Release: servercare.Release{Installed: "1.0.0", Latest: "1.1.0", Newer: true}})
	seedOwner(t, srv)
	f.h = srv.Handler()
	f.cookie, f.csrf = login(t, f.h)
	return f
}

func (f *careFixture) write(path, text string) {
	f.Helper()
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		f.Fatal(err)
	}
}

// say replaces a file as the job does. Windows refuses that for a moment while
// the console reads the old one.
func (f *careFixture) say(path string, value any) {
	f.Helper()
	body, err := json.Marshal(value)
	if err != nil {
		f.Fatal(err)
	}
	f.write(path+".new", string(body))
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(time.Millisecond) {
		if err = os.Rename(path+".new", path); err == nil {
			return
		}
		if time.Now().After(deadline) {
			f.Fatal(err)
		}
	}
}

func (f *careFixture) call(method, path, body string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	f.h.ServeHTTP(rec, authed(method, path, f.cookie, f.csrf, body))
	return rec
}

// ask sends an action with the owner password; fields is the rest of the body.
func (f *careFixture) ask(action, fields string) *httptest.ResponseRecorder {
	if fields != "" {
		fields += ","
	}
	return f.call(http.MethodPost, carePath+"/"+action, "{"+fields+`"owner_password":"`+ownerPassword+`"}`)
}

func (f *careFixture) refused(rec *httptest.ResponseRecorder, status int, code string) apiError {
	f.Helper()
	got := errorOf(f.T, rec)
	if rec.Code != status || got.Code != code {
		f.Fatalf("%d %s, want %d %s", rec.Code, rec.Body, status, code)
	}
	return got
}

// accepted returns the request that lies ready for the job.
func (f *careFixture) accepted(rec *httptest.ResponseRecorder) servercare.Request {
	f.Helper()
	var body map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || rec.Code != http.StatusAccepted || len(body) != 2 || body["request_id"] == "" {
		f.Fatalf("%d %s", rec.Code, rec.Body)
	}
	raw, err := os.ReadFile(f.srv.care.request)
	if err != nil {
		f.Fatal(err)
	}
	if strings.Contains(string(raw), ownerPassword) {
		f.Fatal("the request holds the owner password")
	}
	var request servercare.Request
	if err := json.Unmarshal(raw, &request); err != nil || request.Validate() != nil || request.ID != body["id"] {
		f.Fatalf("request = %s, %v", raw, err)
	}
	return request
}

func (f *careFixture) noRequest() {
	f.Helper()
	if _, err := os.Stat(f.srv.care.request); !os.IsNotExist(err) {
		f.Fatalf("a request was written: %v", err)
	}
}

func (f *careFixture) read() serverCareBody {
	f.Helper()
	rec := f.call(http.MethodGet, carePath, "")
	var body serverCareBody
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || rec.Code != http.StatusOK {
		f.Fatalf("%d %s", rec.Code, rec.Body)
	}
	return body
}

func (f *careFixture) output() (text string, cut bool) {
	f.Helper()
	rec := f.call(http.MethodGet, carePath+"/output", "")
	var body struct {
		Text *string `json:"text"`
		Cut  *bool   `json:"cut"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || rec.Code != http.StatusOK || body.Text == nil || body.Cut == nil {
		f.Fatalf("%d %s", rec.Code, rec.Body)
	}
	return *body.Text, *body.Cut
}

func (f *careFixture) audited() []string {
	f.Helper()
	rows, err := f.srv.db.Query(`SELECT actor || ' ' || action || ' [' || COALESCE(target, '') || '] ' || outcome || ' ' || metadata FROM audit_events WHERE (action LIKE 'server.%' OR action LIKE 'postgres.extension.%') AND ` + ownWords + ` ORDER BY id`)
	if err != nil {
		f.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var row string
		if err := rows.Scan(&row); err != nil {
			f.Fatal(err)
		}
		out = append(out, row)
	}
	return out
}

func (f *careFixture) waitForAudit(want ...string) {
	f.Helper()
	var got []string
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		if got = f.audited(); slices.Equal(got, want) {
			return
		}
	}
	f.Fatalf("audit = %q, want %q", got, want)
}

// watch runs the watcher until the returned function is called.
func watchCare(srv *Server) (stop func()) {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { srv.WatchServerCare(ctx); close(done) }()
	return func() { cancel(); <-done }
}

func TestServerCareUpdate(t *testing.T) {
	f := newCareFixture(t)
	defer watchCare(f.srv)()
	const update = `"plan":"` + carePlan + `","scope":"all","databases":true`

	f.refused(f.call(http.MethodPost, carePath+"/update", "{"+update+`,"owner_password":"wrong"}`), http.StatusForbidden, CodeReauthRequired)
	f.noRequest()
	wrong := `admin server.update [all] failure {"databases":true}`
	f.waitForAudit(wrong)

	asked := f.accepted(f.ask("update", update))
	if asked.Action != servercare.Update || asked.Plan != carePlan || asked.Scope != servercare.AllUpdates || !asked.Databases || time.Since(asked.At) > time.Minute {
		t.Fatalf("request = %+v", asked)
	}
	started := `admin server.update [all] started {"databases":true}`
	f.waitForAudit(wrong, started)
	if run := f.read().Run; run == nil || run.ID != asked.ID || !run.Waiting || run.Running || run.EndedAt != nil || !run.StartedAt.Equal(asked.At) {
		t.Fatalf("waiting: %+v", run)
	}
	f.refused(f.ask("restart", `"service":"redis"`), http.StatusConflict, CodeOperationInProgress)
	f.refused(f.call(http.MethodPost, carePath+"/check", ""), http.StatusConflict, CodeOperationInProgress)

	f.jobRuns.Store(true)
	run := servercare.Run{Request: asked, StartedAt: time.Now(), Step: servercare.StepInstalling, BootID: thisBoot}
	f.write(f.srv.care.output, "Setting up curl\n")
	f.say(f.srv.care.run, run)
	if got := f.read().Run; got.Waiting || !got.Running || got.Step != servercare.StepInstalling || !got.StartedAt.Equal(run.StartedAt) || got.Scope != servercare.AllUpdates || !got.Databases {
		t.Fatalf("running: %+v", got)
	}
	f.refused(f.ask("reboot", ""), http.StatusConflict, CodeOperationInProgress)
	if text, cut := f.output(); text != "Setting up curl\n" || cut {
		t.Fatalf("output = %q %v", text, cut)
	}

	ended := time.Now()
	run.EndedAt, run.Step, run.Updated = &ended, "", 12
	f.say(f.srv.care.run, run)
	f.jobRuns.Store(false)
	if got := f.read().Run; got.Running || got.Waiting || got.EndedAt == nil || got.Failed != "" || got.Updated != 12 {
		t.Fatalf("ended: %+v", got)
	}
	f.waitForAudit(wrong, started, `admin server.update [all] success {"databases":true,"updated":12}`)
	time.Sleep(50 * time.Millisecond)
	if got := f.audited(); len(got) != 3 {
		t.Fatalf("audit = %q", got)
	}
	f.accepted(f.ask("restart", `"service":"redis"`))
	// Windows also refuses to read a file while say replaces it.
	if f.log.Len() > 0 && runtime.GOOS != "windows" {
		t.Fatalf("log: %s", f.log.String())
	}
}

// Every action becomes the request that the job knows, and nothing else gets
// that far.
func TestServerCareRequests(t *testing.T) {
	f := newCareFixture(t)
	for _, tc := range []struct{ action, fields, target, meta string }{
		{"clean", `"plan":"` + carePlan + `","parts":["packages","crashes"]`, "packages crashes", `{"freed":4096,"removed":3}`},
		{"clean", `"plan":"` + carePlan + `","parts":["crashes","memory"]`, "crashes memory", `{"freed":4096,"freed_memory":8192,"removed":3}`},
		{"restart", `"service":"pgbouncer"`, "pgbouncer", `{}`},
		{"upgrade", `"version":"1.1.0"`, "1.1.0", `{}`},
		{"reboot", ``, "server", `{}`},
	} {
		asked := f.accepted(f.ask(tc.action, tc.fields))
		if string(asked.Action) != tc.action {
			t.Fatalf("%s asks for %s", tc.action, asked.Action)
		}
		ended := time.Now()
		f.say(f.srv.care.run, servercare.Run{Request: asked, StartedAt: ended, EndedAt: &ended, BootID: thisBoot, Removed: 3, Freed: 4096, FreedMemory: 8192})
		if _, open, err := f.srv.settleCare(time.Now()); open || err != nil {
			t.Fatalf("%s: %v %v", tc.action, open, err)
		}
		event := "admin server." + tc.action + " [" + tc.target + "] "
		if got := f.audited(); !slices.Equal(got[len(got)-2:], []string{event + "started {}", event + "success " + tc.meta}) {
			t.Fatalf("%s: audit = %q", tc.action, got)
		}
	}
	events := len(f.audited())
	if asked := f.accepted(f.call(http.MethodPost, carePath+"/check", "")); asked.Action != servercare.Check {
		t.Fatalf("request = %+v", asked)
	}
	f.srv.careTimes.start = 0
	if _, open, err := f.srv.settleCare(time.Now()); open || err != nil || len(f.audited()) != events {
		t.Fatalf("a look is in the audit log: %v %v %q", open, err, f.audited())
	}
	f.accepted(f.call(http.MethodPost, carePath+"/check", "{}"))
}

// How much memory can go changes by the second, so it is measured for each answer.
func TestServerCareMeasuresTheMemory(t *testing.T) {
	f := newCareFixture(t)
	f.say(f.srv.care.state, servercare.State{At: time.Now(), Plan: carePlan, Clean: []servercare.Unused{
		{Part: servercare.PartCrashes, Bytes: 5, Count: 1}, {Part: servercare.PartMemory, Bytes: 7, Count: 1}}})
	if got := f.read().State.Clean; len(got) != 2 || got[0].Bytes != 5 || got[1].Bytes != 4242 {
		t.Fatalf("clean = %+v", got)
	}
	// Where the job cannot do it, nothing is on offer.
	f.say(f.srv.care.state, servercare.State{At: time.Now(), Plan: carePlan, Clean: []servercare.Unused{{Part: servercare.PartMemory}}})
	if got := f.read().State.Clean; len(got) != 1 || got[0].Bytes != 0 {
		t.Fatalf("clean = %+v", got)
	}
}

func TestServerCareRefusals(t *testing.T) {
	f := newCareFixture(t)
	const plan = `"plan":"` + carePlan + `"`
	const other = `"plan":"ffffffffffffffffffffffffffffffff"`
	for _, tc := range []struct {
		action, fields string
		status         int
		code, field    string
	}{
		{"update", `"scope":"all"`, 400, CodeValidationError, "plan"},
		{"update", `"plan":"../x","scope":"all"`, 400, CodeValidationError, "plan"},
		{"update", plan, 400, CodeValidationError, "scope"},
		{"update", plan + `,"scope":"curl"`, 400, CodeValidationError, "scope"},
		{"update", plan + `,"scope":"all","service":"redis"`, 400, CodeValidationError, "scope"},
		{"update", plan + `,"scope":"all","packages":["curl"]`, 400, CodeValidationError, ""},
		{"update", other + `,"scope":"all"`, 409, CodeConflict, ""},
		{"clean", plan, 400, CodeValidationError, "parts"},
		{"clean", plan + `,"parts":[]`, 400, CodeValidationError, "parts"},
		{"clean", plan + `,"parts":["images","images"]`, 400, CodeValidationError, "parts"},
		{"clean", plan + `,"parts":["/etc"]`, 400, CodeValidationError, "parts"},
		{"clean", `"parts":["images"]`, 400, CodeValidationError, "plan"},
		{"clean", other + `,"parts":["images"]`, 409, CodeConflict, ""},
		{"restart", ``, 400, CodeValidationError, "service"},
		{"restart", `"service":"ssh"`, 400, CodeValidationError, "service"},
		{"restart", `"service":"redis; reboot"`, 400, CodeValidationError, "service"},
		{"upgrade", ``, 400, CodeValidationError, "version"},
		{"upgrade", `"version":"latest"`, 400, CodeValidationError, "version"},
		{"upgrade", `"version":"1.2.0"`, 409, CodeConflict, ""},
		{"reboot", `"service":"redis"`, 400, CodeValidationError, ""},
		// The extensions of PostgreSQL: a name of the fixed list, and nothing else about it.
		{"extension-install", plan, 400, CodeValidationError, "extension"},
		{"extension-install", `"extension":"vector"`, 400, CodeValidationError, "plan"},
		{"extension-install", `"extension":"vector","plan":"../x"`, 400, CodeValidationError, "plan"},
		{"extension-install", `"extension":"pg_cron",` + plan, 400, CodeValidationError, "extension"},
		{"extension-install", `"extension":"pg_trgm",` + plan, 400, CodeValidationError, "extension"}, // it comes with PostgreSQL
		{"extension-install", `"extension":"postgresql-19-pgvector",` + plan, 400, CodeValidationError, "extension"},
		{"extension-install", `"extension":"vector","database":"shop",` + plan, 400, CodeValidationError, "extension"},
		{"extension-install", `"extension":"vector","package":"curl",` + plan, 400, CodeValidationError, ""},
		{"extension-install", `"extension":"vector",` + plan, 409, CodeConflict, ""}, // no look found what it would bring
		{"extension-on", `"database":"shop"`, 400, CodeValidationError, "extension"},
		{"extension-on", `"extension":"vector"`, 400, CodeValidationError, "database"},
		{"extension-on", `"extension":"vector","database":"shop\n; DROP DATABASE shop"`, 400, CodeValidationError, "database"},
		{"extension-on", `"extension":"dblink","database":"shop"`, 400, CodeValidationError, "extension"},
		{"extension-on", `"extension":"vector\" CASCADE; --","database":"shop"`, 400, CodeValidationError, "extension"},
		{"extension-on", `"extension":"vector","database":"shop","sql":"CREATE EXTENSION dblink"`, 400, CodeValidationError, ""},
		{"extension-on", `"extension":"vector","database":"postgres"`, 403, CodeProtectedResource, ""},
		{"extension-on", `"extension":"vector","database":"shop"`, 503, CodeDependencyUnavailable, ""}, // this server has no PostgreSQL
		{"extension-off", `"extension":"vector"`, 400, CodeValidationError, "database"},
		{"extension-off", `"extension":"plpgsql","database":"shop"`, 400, CodeValidationError, "extension"},
		{"extension-off", `"extension":"vector","database":"shop",` + plan, 400, CodeValidationError, "extension"},
		{"extension-off", `"extension":"vector","database":"database_console_vault"`, 403, CodeProtectedResource, ""},
		{"extension-off", `"extension":"vector","database":"redgres_restore_0a1b2c3d"`, 403, CodeProtectedResource, ""},
		{"extension-load", ``, 400, CodeValidationError, "extension"},
		{"extension-load", `"extension":"vector"`, 400, CodeValidationError, "extension"}, // it needs no library at the start
		{"extension-load", `"extension":"pg_stat_statements","database":"shop"`, 400, CodeValidationError, "extension"},
		{"extension-load", `"extension":"pg_stat_statements","service":"postgresql"`, 400, CodeValidationError, "extension"},
		{"extension-update", `"version":"1.0.0","targets":["shop"]`, 400, CodeValidationError, "extension"},
		{"extension-update", `"extension":"dblink","version":"1.2","targets":["shop"]`, 400, CodeValidationError, "extension"},
		{"extension-update", `"extension":"vector","targets":["shop"]`, 400, CodeValidationError, "version"},
		{"extension-update", `"extension":"postgis","version":"ANY","targets":["shop"]`, 400, CodeValidationError, "version"},
		{"extension-update", `"extension":"vector","version":"1.0.0"`, 400, CodeValidationError, "targets"},
		{"extension-update", `"extension":"vector","version":"1.0.0","targets":[]`, 400, CodeValidationError, "targets"},
		{"extension-update", `"extension":"vector","version":"1.0.0","targets":["shop","shop"]`, 400, CodeValidationError, "targets"},
		{"extension-update", `"extension":"vector","version":"1.0.0","targets":["shop","shop\n; DROP DATABASE shop"]`, 400, CodeValidationError, "targets"},
		{"extension-update", `"extension":"vector","version":"1.0.0","targets":"shop"`, 400, CodeValidationError, ""},
		{"extension-update", `"extension":"vector","version":"1.0.0","targets":["shop","redgres_restore_0a1b2c3d"]`, 403, CodeProtectedResource, ""},
		{"extension-update", `"extension":"vector","version":"1.0.0","targets":["shop"]`, 503, CodeDependencyUnavailable, ""}, // this server has no PostgreSQL
	} {
		rec := f.ask(tc.action, tc.fields)
		got := errorOf(t, rec)
		if rec.Code != tc.status || got.Code != tc.code || tc.code == CodeValidationError && (tc.field == "") != (len(got.Fields) == 0) || tc.field != "" && got.Fields[tc.field] == "" {
			t.Errorf("%s {%s}: %d %s, want %d %s %s", tc.action, tc.fields, rec.Code, rec.Body, tc.status, tc.code, tc.field)
		}
	}
	for _, action := range []string{"update", "clean", "restart", "reboot", "upgrade", "extension-install", "extension-on", "extension-off", "extension-load", "extension-update"} {
		if rec := f.call(http.MethodPost, carePath+"/"+action, ""); rec.Code != http.StatusBadRequest {
			t.Errorf("%s without a body: %d %s", action, rec.Code, rec.Body)
		}
	}
	// A version that is not newer is not one to install.
	f.say(f.srv.care.state, servercare.State{Plan: carePlan, Release: servercare.Release{Installed: "1.1.0", Latest: "1.1.0"}})
	f.refused(f.ask("upgrade", `"version":"1.1.0"`), http.StatusConflict, CodeConflict)
	if err := os.Remove(f.srv.care.state); err != nil {
		t.Fatal(err)
	}
	f.refused(f.ask("update", plan+`,"scope":"all"`), http.StatusConflict, CodeConflict)
	f.noRequest()
	if got := f.audited(); len(got) != 0 {
		t.Fatalf("audit = %q", got)
	}
}

func TestServerCareIsForTheOwner(t *testing.T) {
	f := newCareFixture(t)
	send := func(method, path, cookie, csrf string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		f.h.ServeHTTP(rec, authed(method, path, cookie, csrf, `{"service":"redis","owner_password":"`+ownerPassword+`"}`))
		return rec
	}
	for _, path := range []string{"/check", "/update", "/clean", "/restart", "/reboot", "/upgrade", "/extension-install", "/extension-on", "/extension-off", "/extension-load", "/extension-update"} {
		if rec := send(http.MethodPost, carePath+path, "", ""); rec.Code != http.StatusUnauthorized {
			t.Errorf("%s without a session: %d", path, rec.Code)
		}
		if rec := send(http.MethodPost, carePath+path, f.cookie, ""); rec.Code != http.StatusForbidden || errorOf(t, rec).Code != CodeCSRFInvalid {
			t.Errorf("%s without a CSRF token: %d %s", path, rec.Code, rec.Body)
		}
	}
	for _, path := range []string{"", "/output"} {
		if rec := send(http.MethodGet, carePath+path, "", ""); rec.Code != http.StatusUnauthorized {
			t.Errorf("GET %s without a session: %d", path, rec.Code)
		}
	}
	f.noRequest()
}

func TestServerCareWithoutTheJob(t *testing.T) {
	f := newCareFixture(t)
	f.say(f.srv.care.run, servercare.Run{Request: servercare.Request{ID: carePlan, Action: servercare.Check}, StartedAt: time.Now()})
	if err := os.Remove(f.srv.care.unitFile); err != nil {
		t.Fatal(err)
	}
	if rec := f.call(http.MethodGet, carePath, ""); rec.Code != http.StatusOK || !strings.HasPrefix(rec.Body.String(), `{"available":false,"state":null,"run":null,"request_id":"`) {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	f.refused(f.ask("reboot", ""), http.StatusServiceUnavailable, CodeDependencyUnavailable)
	f.refused(f.call(http.MethodPost, carePath+"/check", ""), http.StatusServiceUnavailable, CodeDependencyUnavailable)
	f.noRequest()
	if got := f.audited(); len(got) != 0 {
		t.Fatalf("audit = %q", got)
	}
}

func TestServerCareShowsWhatTheJobWrote(t *testing.T) {
	f := newCareFixture(t)
	f.write(f.srv.care.state, `{"at":"2026-12-24T10:00:00Z","plan":"`+carePlan+`","settings_wait":true,"clean":[{"part":"images","bytes":7,"count":1}],"release":{"installed":"1.0.0"}}`)
	f.write(f.srv.care.run, `{"id":"`+carePlan+`","at":"2026-12-24T09:59:00Z","action":"clean","parts":["images"],"started_at":"2026-12-24T09:59:01Z","ended_at":"2026-12-24T09:59:30+00:00","failed":"no_space","boot_id":"`+thisBoot+`","removed":2,"freed":5}`)
	want := `{"available":true,"state":{"at":"2026-12-24T10:00:00Z","outdated":true,"plan":"` + carePlan + `","packages":[],"package_count":0,"security_count":0,"held_back":[],"automatic":false,"reboot_needed":false,"reboot_for":[],"restart_needed":[],"settings_wait":true,"services":[],` +
		`"clean":[{"part":"images","bytes":7,"count":1,"items":[]}],"release":{"installed":"1.0.0","newer":false,"notes":[]},"extensions":[]},` +
		`"run":{"id":"` + carePlan + `","action":"clean","running":false,"waiting":false,"step":"","failed":"no_space","started_at":"2026-12-24T09:59:01Z","ended_at":"2026-12-24T09:59:30Z","scope":"","databases":false,"parts":["images"],"service":"","version":"","extension":"","database":"","targets":null,"refused":null,` +
		`"updated":0,"removed":2,"freed":5,"freed_memory":0,"left_out":null,"done":0,"total":0},"request_id":"`
	if rec := f.call(http.MethodGet, carePath, ""); rec.Code != http.StatusOK || !strings.HasPrefix(rec.Body.String(), want) {
		t.Fatalf("%d %s\nwant %s", rec.Code, rec.Body, want)
	}
	if f.log.Len() > 0 {
		t.Fatalf("log: %s", f.log.String())
	}
	// Broken files count as none, and the log says so once.
	for range 3 {
		f.write(f.srv.care.state, `{"at":`)
		f.write(f.srv.care.run, "\x00\x00")
		if got := f.read(); !got.Available || got.State != nil || got.Run != nil {
			t.Fatalf("broken files: %+v", got)
		}
	}
	if n := strings.Count(f.log.String(), "\n"); n != 2 {
		t.Fatalf("%d lines: %s", n, f.log.String())
	}
	f.accepted(f.call(http.MethodPost, carePath+"/check", ""))
}

// The state is from before an upgrade by hand. The console knows which version it is,
// so it does not offer the one that already runs.
func TestServerCareKnowsItsOwnVersion(t *testing.T) {
	f := newCareFixture(t)
	old := buildinfo.Version
	t.Cleanup(func() { buildinfo.Version = old })
	notes := []servercare.ReleaseNotes{
		{Version: "1.2.0", At: time.Date(2027, 1, 20, 8, 0, 0, 0, time.UTC), Summary: []servercare.Span{{Text: "Two."}}, Cut: true,
			Sections: []servercare.NoteSection{{Kind: servercare.NoteUpgrade, Items: [][]servercare.Span{{{Text: "Run "}, {Text: "it", Code: true}, {Text: "now", Bold: true, Link: "https://redgres.com/changelog/"}}}}}},
		{Version: "1.1.0"}, {Version: "1.0.0"},
	}
	f.say(f.srv.care.state, servercare.State{At: time.Now(), Plan: carePlan, Release: servercare.Release{Installed: "1.0.0", Latest: "1.2.0", Newer: true, Notes: notes}})
	for _, tc := range []struct{ runs, from, versions, answer string }{
		{"dev", "", "1.2.0 1.1.0 1.0.0", ""},
		{"1.0.0", "", "1.2.0 1.1.0 1.0.0", `"release":{"installed":"1.0.0","latest":"1.2.0","newer":true,"notes":[{"version":"1.2.0","at":"2027-01-20T08:00:00Z","summary":[{"text":"Two."}],"sections":[{"kind":"upgrade","items":[[{"text":"Run "},{"text":"it","code":true},{"text":"now","bold":true,"link":"https://redgres.com/changelog/"}]]}],"cut":true},{"version":"1.1.0"},{"version":"1.0.0"}]}`},
		{"1.1.0", "1.0.0", "1.2.0 1.1.0", `"newer":true,"from":"1.0.0"`},
		{"1.2.0", "1.0.0", "1.2.0 1.1.0", `"newer":false,"from":"1.0.0"`},
	} {
		buildinfo.Version = tc.runs
		if body := f.call(http.MethodGet, carePath, "").Body.String(); !strings.Contains(body, tc.answer) {
			t.Errorf("%s: %s", tc.runs, body)
		}
		var got []string
		release := f.read().State.Release
		for _, n := range release.Notes {
			got = append(got, n.Version)
		}
		if strings.Join(got, " ") != tc.versions || release.From != tc.from {
			t.Errorf("%s: %+v", tc.runs, release)
		}
	}
	f.refused(f.ask("upgrade", `"version":"1.2.0"`), http.StatusConflict, CodeConflict)
	buildinfo.Version = "1.1.0"
	if q := f.accepted(f.ask("upgrade", `"version":"1.2.0"`)); q.Version != "1.2.0" {
		t.Errorf("%+v", q)
	}
}

// The browser gets seconds, because its clock can be wrong. A wait that is over, or
// longer than any, is none.
func TestServerCareSaysHowLongTheMemoryWaits(t *testing.T) {
	f := newCareFixture(t)
	for name, c := range map[string]struct {
		left     time.Duration
		from, to int
	}{
		"waits":              {7 * time.Minute, 415, 420},
		"almost over":        {4100 * time.Millisecond, 1, 5},
		"over":               {-time.Second, 0, 0},
		"the clock was back": {time.Hour, 0, 0},
	} {
		after := time.Now().Add(c.left)
		f.say(f.srv.care.state, servercare.State{At: time.Now(), Plan: carePlan, Clean: []servercare.Unused{{Part: servercare.PartMemory, Bytes: 1, Count: 1, After: &after}}})
		rec := f.call(http.MethodGet, carePath, "")
		var body serverCareBody
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || body.State == nil {
			t.Fatalf("%s: %d %s", name, rec.Code, rec.Body)
		}
		got := body.State.Clean[0].WaitSeconds
		if got < c.from || got > c.to || strings.Contains(rec.Body.String(), `"after"`) || got == 0 && strings.Contains(rec.Body.String(), "wait_seconds") {
			t.Errorf("%s: %s", name, rec.Body)
		}
	}
	// A state from before there was this field.
	f.write(f.srv.care.state, `{"at":"2026-12-24T10:00:00Z","plan":"`+carePlan+`","clean":[{"part":"memory","bytes":7,"count":1,"items":[]}]}`)
	if rec := f.call(http.MethodGet, carePath, ""); !strings.Contains(rec.Body.String(), `"clean":[{"part":"memory","bytes":4242,"count":1,"items":[]}]`) {
		t.Error(rec.Body)
	}
	f.write(f.srv.care.run, `{"id":"`+carePlan+`","at":"2026-12-24T09:59:00Z","action":"clean","parts":["images","memory"],"started_at":"2026-12-24T09:59:01Z","ended_at":"2026-12-24T09:59:30Z","boot_id":"`+thisBoot+`","removed":2,"left_out":["memory"]}`)
	if rec := f.call(http.MethodGet, carePath, ""); !strings.Contains(rec.Body.String(), `"left_out":["memory"]`) {
		t.Error(rec.Body)
	}
}

// Only the job of the release that runs knows the image of Redis that belongs to it.
func TestServerCareSaysWhoLooked(t *testing.T) {
	f := newCareFixture(t)
	old := buildinfo.Version
	t.Cleanup(func() { buildinfo.Version = old })
	for _, tc := range []struct {
		runs, by string
		outdated bool
	}{
		{"dev", "1.0.0", false}, {"1.0.0", "1.0.0", false}, {"1.1.0", "1.0.0", true},
		{"1.0.0", "", true}, // by a job from before there was this field
	} {
		buildinfo.Version = tc.runs
		f.say(f.srv.care.state, servercare.State{At: time.Now(), By: tc.by, Plan: carePlan, Release: servercare.Release{Installed: "1.0.0"}})
		body := f.call(http.MethodGet, carePath, "").Body.String()
		if strings.Contains(body, `"outdated":true`) != tc.outdated || strings.Contains(body, `"by"`) {
			t.Errorf("%+v: %s", tc, body)
		}
	}
}

// Redis is one of the updates, though it is no package of the system.
func TestServerCareUpdatesRedis(t *testing.T) {
	f := newCareFixture(t)
	f.say(f.srv.care.state, servercare.State{At: time.Now(), By: "1.0.0", Plan: carePlan, PackageCount: 2, SecurityCount: 1, HeldBack: []string{},
		Packages: []servercare.Package{
			{Name: servercare.RedisName, From: "8.2.9", To: "8.2.13", Security: true, Restarts: []servercare.Service{servercare.ServiceRedis}, Image: true},
			{Name: "curl", From: "8.5.0-1", To: "8.5.0-2"},
		},
		Release: servercare.Release{Installed: "1.0.0"}})
	body := f.call(http.MethodGet, carePath, "").Body.String()
	if want := `"packages":[{"name":"Redis","from":"8.2.9","to":"8.2.13","security":true,"restarts":["redis"],"image":true},{"name":"curl","from":"8.5.0-1","to":"8.5.0-2","security":false}]`; !strings.Contains(body, want) {
		t.Fatalf("%s\nwant %s", body, want)
	}
	// Without an answer of Redis the console has to know that, and only then.
	if strings.Contains(body, "redis_unknown") {
		t.Errorf("%s", body)
	}
	f.say(f.srv.care.state, servercare.State{At: time.Now(), By: "1.0.0", Plan: carePlan, RedisUnknown: true, Release: servercare.Release{Installed: "1.0.0"}})
	if body := f.call(http.MethodGet, carePath, "").Body.String(); !strings.Contains(body, `"package_count":0,"security_count":0,"held_back":[],"redis_unknown":true`) {
		t.Errorf("%s", body)
	}
	asked := f.accepted(f.ask("update", `"plan":"`+carePlan+`","scope":"security","databases":true`))
	for _, failed := range []string{servercare.FailedRedis, servercare.FailedRedisDown, servercare.FailedRedisBusy} {
		ended := time.Now()
		f.say(f.srv.care.run, servercare.Run{Request: asked, StartedAt: ended, EndedAt: &ended, BootID: thisBoot, Failed: failed, Updated: 3})
		if got := f.read().Run; got.Failed != failed || got.Updated != 3 {
			t.Errorf("%+v", got)
		}
	}
	if _, open, err := f.srv.settleCare(time.Now()); open || err != nil {
		t.Fatal(open, err)
	}
	if got := f.audited(); got[len(got)-1] != `admin server.update [security] failure {"databases":true,"failed":"redis_busy","updated":3}` {
		t.Errorf("audit = %q", got)
	}
}

func TestServerCareOutput(t *testing.T) {
	f := newCareFixture(t)
	if text, cut := f.output(); text != "" || cut {
		t.Fatalf("before anything ran: %q %v", text, cut)
	}
	f.write(f.srv.care.output, "Unpacking libssl3t64\r\n\x1b[1mSetting up\x1b[0m postgres://admin:hunter22@127.0.0.1/db\npassword=hunter22\nDone\n")
	if text, _ := f.output(); text != "" {
		t.Fatalf("no action is known, but there is output: %q", text)
	}
	ended := time.Now()
	run := servercare.Run{Request: servercare.Request{ID: carePlan, Action: servercare.Upgrade}, StartedAt: ended, EndedAt: &ended, BootID: thisBoot}
	f.say(f.srv.care.run, run)
	text, cut := f.output()
	if cut || strings.Contains(text, "hunter22") || strings.ContainsAny(text, "\x1b\r") || !strings.HasPrefix(text, "Unpacking libssl3t64\nSetting up ") || !strings.HasSuffix(text, "\nDone\n") {
		t.Fatalf("output = %q %v", text, cut)
	}
	// What an action printed that waits is not there yet; the file is an old one.
	f.accepted(f.ask("restart", `"service":"redis"`))
	if text, _ := f.output(); text != "" {
		t.Fatalf("output of the action before: %q", text)
	}
	f.say(f.srv.care.run, servercare.Run{Request: f.waiting(), StartedAt: time.Now(), BootID: thisBoot})
	f.jobRuns.Store(true)
	// The cut falls into a secret; the rest of that line must not show.
	line := "password=" + strings.Repeat("s3cret", 20) + "\n"
	f.write(f.srv.care.output, strings.Repeat(line, 2000)+"The end\n")
	text, cut = f.output()
	if !cut || strings.Contains(text, "s3cret") || strings.Contains(text, "cret") || !strings.HasSuffix(text, "\nThe end\n") || len(text) > maxCareOutput {
		t.Fatalf("%v %d bytes: %.200q", cut, len(text), text)
	}
	if err := os.Remove(f.srv.care.output); err != nil {
		t.Fatal(err)
	}
	if text, cut := f.output(); text != "" || cut {
		t.Fatalf("without a file: %q %v", text, cut)
	}
}

// waiting reads the waiting request again.
func (f *careFixture) waiting() (request servercare.Request) {
	f.Helper()
	raw, err := os.ReadFile(f.srv.care.request)
	if err == nil {
		err = json.Unmarshal(raw, &request)
	}
	if err != nil {
		f.Fatal(err)
	}
	return request
}

// A request that the job did not take must not begin hours later.
func TestServerCareNotStarted(t *testing.T) {
	f := newCareFixture(t)
	f.srv.careTimes.start = 100 * time.Millisecond
	defer watchCare(f.srv)()
	f.jobRuns.Store(true) // the look of the timer goes first
	asked := f.accepted(f.ask("reboot", ""))
	time.Sleep(time.Until(asked.At.Add(2 * f.srv.careTimes.start)))
	if run := f.read().Run; !run.Waiting {
		t.Fatalf("behind another job: %+v", run)
	}
	f.jobRuns.Store(false)
	f.waitForAudit("admin server.reboot [server] started {}", `admin server.reboot [server] failure {"failed":"not_started"}`)
	f.noRequest()
	if run := f.read().Run; run.Waiting || run.Running || run.Failed != careNotStarted || run.EndedAt == nil {
		t.Fatalf("not started: %+v", run)
	}
	// Behind another job again, or this one is withdrawn before the test can read it.
	f.jobRuns.Store(true)
	f.accepted(f.ask("restart", `"service":"tunnel"`))
}

// Whoever removes the request decides, so there is one answer and not two.
func TestServerCareTakenAtTheLastMoment(t *testing.T) {
	const started, failed = "admin server.reboot [server] started {}", `admin server.reboot [server] failure {"failed":"not_started"}`
	late := func(f *careFixture) (asked servercare.Request, at time.Time) {
		asked = f.accepted(f.ask("reboot", ""))
		if err := os.Remove(f.srv.care.request); err != nil {
			t.Fatal(err)
		}
		return asked, asked.At.Add(f.srv.careTimes.start + time.Second)
	}
	settle := func(f *careFixture, now time.Time, open bool, events ...string) {
		t.Helper()
		_, got, err := f.srv.settleCare(now)
		if err != nil || got != open || !slices.Equal(f.audited(), events) {
			t.Fatalf("open %v, %v, audit %q", got, err, f.audited())
		}
	}
	done := func(asked servercare.Request) servercare.Run {
		return servercare.Run{Request: asked, StartedAt: asked.At, EndedAt: &asked.At, BootID: thisBoot}
	}

	// The job has the request, and its record comes a moment later.
	f := newCareFixture(t)
	asked, now := late(f)
	f.jobRuns.Store(true)
	settle(f, now, true, started)
	if ask, _ := loadCareAsked(f.srv.db); ask != nil {
		if run, _ := f.srv.careNow(ask, now); !run.Waiting {
			t.Fatalf("%+v", run)
		}
	}
	f.say(f.srv.care.run, done(asked))
	settle(f, now, false, started, "admin server.reboot [server] success {}")

	// It was quicker than the console, from the beginning to the end.
	f = newCareFixture(t)
	asked, now = late(f)
	looks := 0
	f.srv.care.job = func() (bool, bool) {
		if looks++; looks == 2 {
			f.say(f.srv.care.run, done(asked))
		}
		return false, true
	}
	settle(f, now, false, started, "admin server.reboot [server] success {}")

	// It ended without a record, so it did nothing.
	f = newCareFixture(t)
	_, now = late(f)
	settle(f, now, false, started, failed)

	// Nobody can tell whether it runs. After the life of a request it cannot begin.
	f = newCareFixture(t)
	asked, now = late(f)
	f.srv.care.job = func() (bool, bool) { return false, false }
	settle(f, now, true, started)
	settle(f, asked.At.Add(servercare.RequestLife+f.srv.careTimes.start), false, started, failed)
}

func TestServerCareRequestThatCannotBeWritten(t *testing.T) {
	f := newCareFixture(t)
	f.srv.care.request = filepath.Join(t.TempDir(), "gone", "request")
	f.refused(f.ask("reboot", ""), http.StatusServiceUnavailable, CodeDependencyUnavailable)
	if got, want := f.audited(), []string{"admin server.reboot [server] started {}", `admin server.reboot [server] failure {"failed":"not_started"}`}; !slices.Equal(got, want) {
		t.Fatalf("audit = %q", got)
	}
	if run := f.read().Run; run.busy() || run.Failed != careNotStarted {
		t.Fatalf("run = %+v", run)
	}
}

// The console restarts while the job works, as it does when it is upgraded.
func TestServerCareAuditOverARestart(t *testing.T) {
	f := newCareFixture(t)
	again := func() *Server {
		srv := New(f.srv.cfg, f.srv.db, fstest.MapFS{}, nil, nil, nil)
		srv.care, srv.careTimes = f.srv.care, f.srv.careTimes
		return srv
	}
	stop := watchCare(f.srv)
	f.jobRuns.Store(true)
	asked := f.accepted(f.ask("upgrade", `"version":"1.1.0"`))
	run := servercare.Run{Request: asked, StartedAt: time.Now(), BootID: thisBoot}
	f.say(f.srv.care.run, run)
	time.Sleep(20 * time.Millisecond)
	stop()

	started, succeeded := "admin server.upgrade [1.1.0] started {}", "admin server.upgrade [1.1.0] success {}"
	stop = watchCare(again())
	time.Sleep(50 * time.Millisecond)
	f.waitForAudit(started)
	ended := time.Now()
	run.EndedAt = &ended
	f.say(f.srv.care.run, run)
	f.waitForAudit(started, succeeded)
	stop()

	stop = watchCare(again())
	time.Sleep(50 * time.Millisecond)
	stop()
	f.waitForAudit(started, succeeded)

	var sources int
	if err := f.srv.db.QueryRow(`SELECT COUNT(DISTINCT request_id || client_ip) FROM audit_events WHERE action = 'server.upgrade'`).Scan(&sources); err != nil || sources != 1 {
		t.Fatalf("the two events name %d requests, %v", sources, err)
	}
}

// A rollback can come in the middle of an action. Release 1.5.1 cannot record the end of
// one that it does not know, and begins nothing else before that. It finds a look.
func TestServerCareRequestForTheReleaseBefore(t *testing.T) {
	f, _ := newExtensionFixture(t)
	asked := f.accepted(f.ask("extension-update", `"extension":"hypopg","version":"1.4.2","targets":["shop"]`))
	var stored string
	if err := f.srv.db.QueryRow(`SELECT request FROM server_care_request`).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	var before servercare.Request
	if err := json.Unmarshal([]byte(stored), &before); err != nil || before.Action != servercare.Check || before.ID != asked.ID {
		t.Fatalf("%s: %v", stored, err)
	}
	// This release goes on with what it is, also after a restart.
	ended := time.Now()
	f.say(f.srv.care.run, servercare.Run{Request: asked, StartedAt: ended, EndedAt: &ended, BootID: thisBoot, Done: 1, Total: 1})
	ask, open, err := f.srv.settleCare(time.Now())
	if open || err != nil || ask.request.Action != servercare.ExtensionUpdate || !slices.Equal(ask.request.Targets, []string{"shop"}) {
		t.Fatalf("%+v %v %v", ask, open, err)
	}
	if got := f.audited(); len(got) != 2 || !strings.HasPrefix(got[1], "admin postgres.extension.update [hypopg in shop] success {") {
		t.Fatalf("audit = %q", got)
	}
	// What it always knew stands there under its own name.
	f.accepted(f.ask("extension-on", `"extension":"hypopg","database":"blog"`))
	if err := f.srv.db.QueryRow(`SELECT request FROM server_care_request`).Scan(&stored); err != nil || !strings.Contains(stored, `"action":"extension-on"`) || strings.Contains(stored, `"as"`) {
		t.Fatalf("%s: %v", stored, err)
	}
}

// The same with this release as the one that comes back: it ends what a later one began.
func TestServerCareRequestOfALaterRelease(t *testing.T) {
	f := newCareFixture(t)
	const event = `INSERT INTO audit_events (actor, action, target, outcome, request_id, client_ip, metadata, created_at) VALUES ('admin', 'server.defragment', 'shop', 'started', 'req-9', '203.0.113.9', '{"new":true}', '2027-01-01T00:00:00Z')`
	const row = `INSERT INTO server_care_request (one, request, actor, request_id, client_ip) VALUES (1, '{"id":"` + carePlan + `","at":"2027-01-01T00:00:00Z","action":"defragment","table":"x"}', 'admin', 'req-9', '203.0.113.9')`
	for _, statement := range []string{event, row} {
		if _, err := f.srv.db.Exec(statement); err != nil {
			t.Fatal(err)
		}
	}
	ended := time.Now()
	f.say(f.srv.care.run, servercare.Run{Request: servercare.Request{ID: carePlan, Action: "defragment"}, StartedAt: ended, EndedAt: &ended, BootID: thisBoot, Failed: servercare.FailedInterrupted})
	f.accepted(f.ask("restart", `"service":"redis"`))
	want := []string{`admin server.defragment [shop] started {"new":true}`, `admin server.defragment [shop] failure {"new":true}`, `admin server.restart [redis] started {}`}
	if got := f.audited(); !slices.Equal(got, want) {
		t.Fatalf("audit = %q", got)
	}
}

func TestServerCareNow(t *testing.T) {
	f := newCareFixture(t)
	now := time.Date(2026, 12, 24, 10, 0, 0, 0, time.UTC)
	ago := func(d time.Duration) time.Time { return now.Add(-d) }
	at := func(d time.Duration) *time.Time { t := ago(d); return &t }
	asked := func(action servercare.Action, d time.Duration) *careAsked {
		return &careAsked{request: servercare.Request{ID: "asked", Action: action, At: ago(d)}}
	}
	run := func(id string, action servercare.Action, boot string, started time.Duration, ended *time.Time, failed string) *servercare.Run {
		step := servercare.StepInstalling
		if action == servercare.Reboot {
			step = servercare.StepRestarting
		}
		return &servercare.Run{Request: servercare.Request{ID: id, Action: action, At: ago(started)}, BootID: boot, StartedAt: ago(started), EndedAt: ended, Failed: failed, Step: step}
	}
	closed := func(action servercare.Action, d time.Duration) *careAsked {
		a := asked(action, d)
		a.endedAt, a.failed = at(d-time.Second), "offline"
		return a
	}
	const m, h = time.Minute, time.Hour
	f.write(f.srv.care.request, "nobody took it")
	for name, tc := range map[string]struct {
		ask                *careAsked
		run                *servercare.Run
		jobRuns, jobKnown  bool
		up                 time.Duration
		wantAsk, wantShown string
	}{
		"nothing yet":                        {nil, nil, false, true, 24 * h, "", ""},
		"a look of the timer":                {nil, run("timer", "check", thisBoot, m, nil, ""), true, true, 24 * h, "", "timer running"},
		"just asked":                         {asked("update", time.Second), nil, false, true, 24 * h, "asked waiting", "asked waiting"},
		"asked, the old one shows no more":   {asked("update", time.Second), run("before", "clean", thisBoot, h, at(m), ""), false, true, 24 * h, "asked waiting", "asked waiting"},
		"asked behind a look":                {asked("update", m), run("timer", "check", thisBoot, m, nil, ""), true, true, 24 * h, "asked waiting", "timer running"},
		"asked behind a look for too long":   {asked("update", 2*m), run("timer", "check", thisBoot, 2*m, nil, ""), true, true, 24 * h, "asked not_started", "timer running"},
		"nobody took it":                     {asked("update", 31*time.Second), nil, false, true, 24 * h, "asked not_started", "asked not_started"},
		"it runs":                            {asked("update", h), run("asked", "update", thisBoot, h, nil, ""), true, true, 24 * h, "asked running", "asked running"},
		"it runs, seen by nobody":            {asked("update", h), run("asked", "update", thisBoot, h, nil, ""), false, false, 24 * h, "asked running", "asked running"},
		"it was killed":                      {asked("update", h), run("asked", "update", thisBoot, h, nil, ""), false, true, 24 * h, "asked interrupted", "asked interrupted"},
		"it runs far too long":               {asked("update", 4*h), run("asked", "update", thisBoot, 4*h, nil, ""), false, false, 24 * h, "asked interrupted", "asked interrupted"},
		"the server went down":               {asked("update", h), run("asked", "update", oldBoot, h, nil, ""), true, true, m, "asked interrupted", "asked interrupted"},
		"it worked":                          {asked("update", h), run("asked", "update", oldBoot, h, at(m), ""), false, true, 24 * h, "asked ended", "asked ended"},
		"it failed":                          {asked("update", h), run("asked", "update", thisBoot, h, at(m), "offline"), false, true, 24 * h, "asked offline", "asked offline"},
		"a restart goes down":                {asked("reboot", m), run("asked", "reboot", thisBoot, m, nil, ""), false, true, 24 * h, "asked running", "asked running"},
		"a restart that hangs":               {asked("reboot", 6*m), run("asked", "reboot", thisBoot, 6*m, nil, ""), false, true, 24 * h, "asked interrupted", "asked interrupted"},
		"a restart worked":                   {asked("reboot", 2*m), run("asked", "reboot", oldBoot, 2*m, nil, ""), false, true, m, "asked ended", "asked ended"},
		"a restart that the job calls cut":   {asked("reboot", 2*m), run("asked", "reboot", oldBoot, 2*m, at(m), servercare.FailedInterrupted), false, true, m, "asked ended", "asked ended"},
		"a restart was refused":              {asked("reboot", 2*m), run("asked", "reboot", oldBoot, 2*m, at(m), servercare.FailedTooSoon), false, true, m, "asked too_soon", "asked too_soon"},
		"a restart, then a look":             {asked("reboot", 5*m), run("timer", "check", thisBoot, m, nil, ""), true, true, 4 * m, "asked ended", "timer running"},
		"a restart, then a look that ended":  {closed("reboot", 5*m), run("timer", "check", thisBoot, m, at(0), ""), false, true, 4 * m, "asked offline", "timer ended"},
		"closed, the job wrote nothing":      {closed("update", h), nil, false, true, 24 * h, "asked offline", "asked offline"},
		"closed, an older run is still here": {closed("update", h), run("before", "clean", thisBoot, 2*h, at(2*h), ""), false, true, 24 * h, "asked offline", "asked offline"},
		"the clock was put back":             {asked("update", -h), nil, false, true, 24 * h, "asked not_started", "asked not_started"},
		"put back, and another job runs":     {asked("update", -h), run("timer", "check", thisBoot, m, nil, ""), true, true, 24 * h, "asked not_started", "timer running"},
		"put back after a kill":              {asked("update", -h), run("asked", "update", thisBoot, -h, nil, ""), false, true, 24 * h, "asked interrupted", "asked interrupted"},
		"put back, seen by nobody":           {asked("update", -h), run("asked", "update", thisBoot, -h, nil, ""), false, false, 24 * h, "asked interrupted", "asked interrupted"},
		"put back, and it still runs":        {asked("update", -h), run("asked", "update", thisBoot, -h, nil, ""), true, true, 24 * h, "asked running", "asked running"},
		"closed, but it began after all":     {closed("update", h), run("asked", "update", thisBoot, m, nil, ""), true, true, 24 * h, "asked running", "asked running"},
	} {
		t.Run(name, func(t *testing.T) {
			f.srv.care.boot = func() (string, time.Time) { return thisBoot, ago(tc.up) }
			f.srv.care.job = func() (bool, bool) { return tc.jobRuns, tc.jobKnown }
			if err := os.Remove(f.srv.care.run); err != nil && !os.IsNotExist(err) {
				t.Fatal(err)
			}
			if tc.run != nil {
				f.say(f.srv.care.run, tc.run)
				if err := os.Chtimes(f.srv.care.run, tc.run.StartedAt, tc.run.StartedAt); err != nil {
					t.Fatal(err)
				}
			}
			say := func(run *careRun) string {
				switch {
				case run == nil:
					return ""
				case run.Running == (run.EndedAt != nil) && !run.Waiting, run.Waiting && (run.Running || run.EndedAt != nil), !run.Running && run.Step != "":
					t.Errorf("contradicts itself: %+v", run)
				}
				switch {
				case run.Waiting:
					return run.ID + " waiting"
				case run.Running:
					return run.ID + " running"
				case run.Failed != "":
					return run.ID + " " + run.Failed
				}
				return run.ID + " ended"
			}
			gotAsk, gotShown := f.srv.careNow(tc.ask, now)
			if say(gotAsk) != tc.wantAsk || say(gotShown) != tc.wantShown {
				t.Fatalf("%q, %q, want %q, %q", say(gotAsk), say(gotShown), tc.wantAsk, tc.wantShown)
			}
		})
	}
}

// Before the server goes down, the job waits until Redis has written its file, and for a backup,
// for half an hour at most.
func TestARestartOfTheServerWaitsForABackup(t *testing.T) {
	f := newCareFixture(t)
	now := time.Now()
	f.srv.care.boot = func() (string, time.Time) { return thisBoot, now.Add(-24 * time.Hour) }
	for name, c := range map[string]struct {
		step    string
		word    time.Duration // since the last word of the job
		jobRuns bool
		failed  string
	}{
		"it waits":                  {servercare.StepBackup, 20 * time.Minute, true, ""},
		"it was killed meanwhile":   {servercare.StepBackup, 20 * time.Minute, false, servercare.FailedInterrupted},
		"Redis writes its file":     {"", 20 * time.Minute, true, ""},
		"the server goes down then": {servercare.StepRestarting, time.Minute, false, ""},
		"and hangs":                 {servercare.StepRestarting, 6 * time.Minute, true, servercare.FailedInterrupted},
	} {
		began, word := now.Add(-25*time.Minute), now.Add(-c.word)
		f.say(f.srv.care.run, servercare.Run{Request: servercare.Request{ID: "asked", Action: servercare.Reboot, At: began}, BootID: thisBoot, StartedAt: began, Step: c.step})
		if err := os.Chtimes(f.srv.care.run, word, word); err != nil {
			t.Fatal(err)
		}
		f.srv.care.job = func() (bool, bool) { return c.jobRuns, true }
		if _, run := f.srv.careNow(nil, now); run.Failed != c.failed || run.Running != (c.failed == "") {
			t.Errorf("%s: %+v", name, run)
		}
	}
}

func TestServerCareRequestFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "server-care.request")
	for _, action := range []servercare.Action{servercare.Check, servercare.Reboot} {
		if err := writeCareRequest(path, servercare.Request{ID: carePlan, At: time.Now(), Action: action}); err != nil {
			t.Fatal(err)
		}
	}
	entries, err := fs.ReadDir(os.DirFS(filepath.Dir(path)), ".")
	if err != nil || len(entries) != 1 {
		t.Fatalf("%v %v", entries, err)
	}
	raw, err := os.ReadFile(path)
	if err != nil || !strings.HasSuffix(string(raw), `"action":"reboot"}`+"\n") {
		t.Fatalf("%q %v", raw, err)
	}
}
