package httpapi

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/SSujitX/redgres/internal/backupwork"
	"github.com/SSujitX/redgres/internal/bootstrap"
)

const setupFilePath = "/api/v1/setup/file"

// newServerFixture is a server whose setup link is still open: there is no owner.
func newServerFixture(t *testing.T) (*backupsFixture, *setupFixture) {
	t.Helper()
	f := newBackupsFixture(t)
	for _, table := range []string{"sessions", "owners"} {
		execSQL(t, f.srv, `DELETE FROM `+table)
	}
	return f, &setupFixture{t: t, srv: f.srv, h: f.h}
}

// setupFileBody asks for the file that is there when size is 0.
func setupFileBody(token string, size int64) map[string]any {
	if size == 0 {
		return map[string]any{"token": token}
	}
	return map[string]any{"token": token, "name": fileName, "size_bytes": size}
}

func withUploadKey(method, query, key, body string) *http.Request {
	req := setupHTTP(setupFilePath+query, body)
	req.Method = method
	req.Header.Set(uploadKeyHeader, key)
	return req
}

// answers is expect for the routes that return no key.
func (f *setupFixture) answers(what string, rec *httptest.ResponseRecorder, status int, code string) {
	f.t.Helper()
	if rec.Code != status || code != "" && errorOf(f.t, rec).Code != code || !strings.HasPrefix(rec.Header().Get("Cache-Control"), "no-store") {
		f.t.Errorf("%s: %d %s", what, rec.Code, rec.Body)
	}
}

func (f *setupFixture) beginFile(token string, size int64) beganBody {
	f.t.Helper()
	return f.beginWith(setupFileBody(token, size))
}

func (f *setupFixture) beginWith(request map[string]any) beganBody {
	f.t.Helper()
	rec := f.send(setupHTTP(setupFilePath, request))
	f.expect("begin", rec, http.StatusOK, "")
	var body beganBody
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || !backupwork.ValidID(body.ID) || body.PieceBytes != backupwork.PieceBytes || len(body.Key) != 43 {
		f.t.Fatalf("%s", rec.Body)
	}
	return body
}

type setupFileState struct {
	State         string             `json:"state"`
	ReceivedBytes int64              `json:"received_bytes"`
	SizeBytes     int64              `json:"size_bytes"`
	Step          string             `json:"step"`
	Done          int                `json:"done"`
	Total         int                `json:"total"`
	Failed        string             `json:"failed"`
	Databases     []restoredDatabase `json:"databases"`
	Parts         []partBody         `json:"parts"`
	LeftCount     int                `json:"left_count"`
	Account       bool               `json:"account"`
}

func (f *setupFixture) state(key string) (state setupFileState) {
	f.t.Helper()
	rec := f.send(withUploadKey(http.MethodGet, "", key, ""))
	f.answers("state", rec, http.StatusOK, "")
	if err := json.Unmarshal(rec.Body.Bytes(), &state); err != nil || state.Databases == nil || state.Parts == nil {
		f.t.Fatalf("%v %s", err, rec.Body)
	}
	return state
}

func TestTheFirstPageSendsABackupFile(t *testing.T) {
	f, setup := newServerFixture(t)
	token := setup.link(time.Now())
	setup.expect("no file yet", setup.send(setupHTTP(setupFilePath, setupFileBody(token, 0))), http.StatusNotFound, CodeNotFound)
	began := setup.beginFile(token, 8)
	if got := setup.state(began.Key); got.State != fileSending || got.SizeBytes != 8 || got.ReceivedBytes != 0 {
		t.Fatalf("%+v", got)
	}
	setup.answers("a piece", setup.send(withUploadKey(http.MethodPut, "?offset=0", began.Key, "0123")), http.StatusOK, "")
	got := errorOf(t, setup.send(withUploadKey(http.MethodPut, "?offset=0", began.Key, "0123")))
	if got.Code != CodeConflict || got.Fields["received_bytes"] != "4" {
		t.Fatalf("%+v", got)
	}

	// The page is opened again: it goes on, and the key before is over.
	again := setup.beginFile(token, 8)
	if again.ID != began.ID || again.ReceivedBytes != 4 || again.Key == began.Key {
		t.Fatalf("%+v", again)
	}
	setup.answers("the key before", setup.send(withUploadKey(http.MethodPut, "?offset=4", began.Key, "4567")), http.StatusForbidden, CodeSetupLinkInvalid)
	// It does not have to name a file to learn which one is here.
	again = setup.beginFile(token, 0)
	if again.ID != began.ID || again.ReceivedBytes != 4 || again.Name != fileName || again.SizeBytes != 8 {
		t.Fatalf("%+v", again)
	}
	// The link is over, the key is not.
	execSQL(t, f.srv, `DELETE FROM setup_link`)
	setup.answers("the rest", setup.send(withUploadKey(http.MethodPut, "?offset=4", again.Key, "4567")), http.StatusOK, "")
	if got := setup.state(again.Key); got.State != fileComplete || got.ReceivedBytes != 8 || got.Account {
		t.Fatalf("%+v", got)
	}
	// Root reads this file. Its name is the only thing that is told about it.
	if data, err := os.ReadFile(f.srv.incomingPath(again.ID, endingFile)); err != nil || string(data) != "01234567" {
		t.Fatalf("%q %v", data, err)
	}
	var kept string
	if err := f.srv.db.QueryRow(`SELECT hex(key_hash) || file FROM backup_setup_file`).Scan(&kept); err != nil || strings.Contains(kept, again.Key) {
		t.Fatalf("%q %v", kept, err)
	}
	if strings.Contains(f.log.String(), again.Key) || strings.Contains(f.log.String(), token) {
		t.Fatal("the log holds a key")
	}
	if setup.count("owners") != 0 {
		t.Fatal("an owner")
	}
	execSQL(t, f.srv, `UPDATE backup_setup_file SET made_at = made_at - 86401`)
	setup.answers("after a day", setup.send(withUploadKey(http.MethodGet, "", again.Key, "")), http.StatusForbidden, CodeSetupLinkInvalid)
}

// The page goes on with the key alone, so it has to know which file is here. What it is told
// ends before the key that is locked with the password.
func TestTheFirstPageLearnsWhichFileIsHere(t *testing.T) {
	_, setup := newServerFixture(t)
	token := setup.link(time.Now())
	first, second := lockedFile(t, nil), lockedFile(t, nil)
	sends := func(file []byte) map[string]any {
		body := setupFileBody(token, int64(len(file)))
		body["begins"] = file[:256]
		return body
	}
	began := setup.beginWith(sends(first))
	if began.Begins == nil || len(began.Begins) != 0 {
		t.Fatalf("nothing is here, and it begins with %q", began.Begins)
	}
	setup.answers("a piece", setup.send(withUploadKey(http.MethodPut, "?offset=0", began.Key, string(first[:300]))), http.StatusOK, "")
	alone := setupFileBody(token, 0)
	alone["begins"] = second[:256]
	told := regexp.MustCompile(`^age-encryption\.org/v1\n-> scrypt [A-Za-z0-9+/]{22}$`)
	for what, body := range map[string]map[string]any{"the same file": sends(first), "the link alone": alone} {
		if again := setup.beginWith(body); again.ID != began.ID || !told.Match(again.Begins) || !bytes.HasPrefix(first, again.Begins) {
			t.Errorf("%s: %+v, begins %q", what, again, again.Begins)
		}
	}
	if other := setup.beginWith(sends(second)); other.ID == began.ID || other.ReceivedBytes != 0 || len(other.Begins) != 0 {
		t.Errorf("the other file goes on with %+v", other)
	}
}

func TestWhoMaySendAFileBeforeThereIsAnOwner(t *testing.T) {
	f, setup := newServerFixture(t)
	token := setup.link(time.Now())
	key := setup.beginFile(token, 8).Key
	bodies := map[string]func() *http.Request{
		"begin": func() *http.Request { return setupHTTP(setupFilePath, setupFileBody(token, 8)) },
		"piece": func() *http.Request { return withUploadKey(http.MethodPut, "?offset=0", key, "0123") },
	}
	for name, request := range bodies {
		for what, change := range map[string]func(*http.Request){
			"another page": func(r *http.Request) { r.Header.Set("Origin", "https://evil.example") },
			"no origin":    func(r *http.Request) { r.Header.Del("Origin") },
		} {
			req := request()
			change(req)
			setup.answers(name+", "+what, setup.send(req), http.StatusForbidden, CodeCSRFInvalid)
		}
		req := request()
		req.Header.Set("Authorization", "Bearer rgk_"+strings.Repeat("A", 43))
		setup.answers(name+", an API key", setup.send(req), http.StatusForbidden, CodeConsoleOnly)
	}
	// It opens nothing else.
	req := f.request(http.MethodGet, backupsPath, "")
	req.Header.Del("Cookie")
	req.Header.Set(uploadKeyHeader, key)
	setup.answers("the page Backup and restore", setup.send(req), http.StatusUnauthorized, CodeUnauthorized)

	for _, body := range []any{map[string]any{"token": token, "name": fileName}, map[string]any{"token": token, "name": "", "size_bytes": 5}, `{"token":`} {
		setup.expect("a bad file", setup.send(setupHTTP(setupFilePath, body)), http.StatusBadRequest, CodeValidationError)
	}
	f.free.Store(diskReserve)
	f.refused(setup.send(setupHTTP(setupFilePath, setupFileBody(token, 8000))), http.StatusConflict, CodeConflict, backupwork.FailedNoSpace)

	// The page has other words for a server that has no backups at all.
	catalog := f.srv.cfg.BackupCatalogDir
	f.srv.cfg.BackupCatalogDir = ""
	f.refused(setup.send(setupHTTP(setupFilePath, setupFileBody(token, 8))), http.StatusServiceUnavailable, CodeDependencyUnavailable, problemOff)
	f.srv.cfg.BackupCatalogDir = catalog

	// With an owner the page Backup and restore is the way.
	seedOwner(t, f.srv)
	setup.answers("a piece with an owner", setup.send(withUploadKey(http.MethodPut, "?offset=0", key, "0123")), http.StatusForbidden, CodeSetupLinkInvalid)
	setup.expect("begin with an owner", setup.send(setupHTTP(setupFilePath, setupFileBody(token, 8))), http.StatusForbidden, CodeSetupLinkInvalid)
	if names := f.folder(f.srv.backups.host.incoming); len(names) != 1 {
		t.Fatal(names)
	}
}

func TestGuessingTheKeyOfAFileIsLimited(t *testing.T) {
	_, setup := newServerFixture(t)
	token := setup.link(time.Now())
	key := setup.beginFile(token, 1<<20).Key
	for i := range 20 { // the right one never counts
		setup.answers("a piece", setup.send(withUploadKey(http.MethodPut, fmt.Sprintf("?offset=%d", i), key, "x")), http.StatusOK, "")
		setup.state(key)
	}
	for range 10 { // an image on another page asks like this, and must not use up the count
		req := httptest.NewRequest(http.MethodGet, setupFilePath, nil)
		mine := setupHTTP(setupFilePath, "")
		req.Host, req.RemoteAddr = mine.Host, mine.RemoteAddr
		req.Header.Set("Sec-Fetch-Site", "cross-site")
		setup.answers("without a key", setup.send(req), http.StatusForbidden, CodeSetupLinkInvalid)
	}
	// Its maker points the name of a page to this server. For the browser both are the same
	// origin then, and it sends a key as well.
	for range 10 {
		for _, sent := range []string{"x", key} {
			req := withUploadKey(http.MethodGet, "", sent, "")
			req.Host = "evil.example:8790"
			req.Header.Set("Origin", "http://"+req.Host)
			setup.answers("a page with another name", setup.send(req), http.StatusForbidden, CodeCSRFInvalid)
		}
	}
	setup.expect("the link of the owner", setup.check(token), http.StatusNoContent, "")
	for i := range 5 {
		req := withUploadKey([]string{http.MethodGet, http.MethodPut}[i%2], "?offset=20", strings.Repeat("A", 43), "")
		setup.answers("a wrong key", setup.send(req), http.StatusForbidden, CodeSetupLinkInvalid)
	}
	setup.answers("one too many", setup.send(withUploadKey(http.MethodGet, "", "x", "")), http.StatusTooManyRequests, CodeRateLimited)
	setup.expect("the same count as the link", setup.check("x"), http.StatusTooManyRequests, CodeRateLimited)
	other := withUploadKey(http.MethodGet, "", "x", "")
	other.RemoteAddr = "203.0.113.77:1"
	setup.answers("another address", setup.send(other), http.StatusForbidden, CodeSetupLinkInvalid)
}

func TestNobodyMakesAnAccountDuringARestoreOfEverything(t *testing.T) {
	f, setup := newServerFixture(t)
	token := setup.link(time.Now())
	key := setup.beginFile(token, 4).Key
	setup.answers("the file", setup.send(withUploadKey(http.MethodPut, "?offset=0", key, "0123")), http.StatusOK, "")
	started, ended := time.Now().UTC().Add(time.Second), time.Now().UTC().Add(2*time.Second)
	run := backupwork.RestoreRun{Request: backupwork.Request{ID: runA, What: backupwork.WhatEverything}, StartedAt: started, Step: backupwork.StepDatabases, Done: 3, Total: 12, BootID: thisBoot,
		Databases: []backupwork.Outcome{{Name: "storefront"}, {Name: "shop", Failed: backupwork.FailedExtension, Detail: "vector"}}}
	closed := func(what string) {
		t.Helper()
		setup.expect(what+": check", setup.check(token), http.StatusConflict, CodeOperationInProgress)
		setup.expect(what+": create", setup.create(token, "admin", setupPassword), http.StatusConflict, CodeOperationInProgress)
		setup.expect(what+": begin", setup.send(setupHTTP(setupFilePath, setupFileBody(token, 8))), http.StatusConflict, CodeOperationInProgress)
		setup.answers(what+": piece", setup.send(withUploadKey(http.MethodPut, "?offset=0", key, "0123")), http.StatusConflict, CodeOperationInProgress)
		if setup.count("owners") != 0 {
			t.Fatal("an owner")
		}
	}

	f.say(f.srv.backups.host.restoreRun, run)
	closed("while it runs")
	got := setup.state(key)
	if got.State != fileRestoring || got.Step != string(backupwork.StepDatabases) || got.Done != 3 || got.Total != 12 || got.ReceivedBytes != 4 || len(got.Databases) != 2 || got.Databases[1].Detail != "vector" {
		t.Fatalf("%+v", got)
	}
	run.BootID = "of-another-boot-000000000000000000"
	f.say(f.srv.backups.host.restoreRun, run)
	closed("cut off")

	run.Failed, run.EndedAt = backupwork.FailedInterrupted, &ended
	f.say(f.srv.backups.host.restoreRun, run)
	setup.expect("after it failed", setup.check(token), http.StatusNoContent, "")
	if got := setup.state(key); got.State != fileFailed || got.Failed != backupwork.FailedInterrupted {
		t.Fatalf("%+v", got)
	}

	// Root has removed the file, and an account is here. The page says that it is another
	// one, and not to everybody how that is called.
	run.Failed, run.Parts, run.LeftCount = "", []backupwork.Outcome{{Name: "account", Failed: backupwork.FailedNotAllowed, Detail: "bob"}}, 2
	f.say(f.srv.backups.host.restoreRun, run)
	if err := os.RemoveAll(f.srv.backups.host.incoming); err != nil {
		t.Fatal(err)
	}
	f.restart()
	setup.expect("a new link after it", setup.check(token), http.StatusNoContent, "")
	seedOwner(t, f.srv)
	if got := setup.state(key); got.State != fileDone || got.Failed != "" || !got.Account || !slices.Equal([]string{got.Databases[0].Name, got.Databases[1].Failed}, []string{"storefront", backupwork.FailedExtension}) ||
		!slices.Equal(got.Parts, []partBody{{Name: "account", Failed: backupwork.FailedNotAllowed}}) || got.LeftCount != 2 {
		t.Fatalf("%+v", got)
	}

	// Then root adds a database, and the last run knows only that one. The page may have slept.
	run.Backup, run.Databases = setA, []backupwork.Outcome{{Name: "shop"}}
	f.say(f.srv.backups.host.moved, backupwork.Moved{Backup: setA, EndedAt: ended, Parts: run.Parts, LeftCount: 2,
		Databases: []backupwork.Outcome{{Name: "storefront"}, {Name: "shop"}, {Name: "wiki", Failed: backupwork.FailedMissing}}})
	run.Parts, run.LeftCount = nil, 0
	f.say(f.srv.backups.host.restoreRun, run)
	if got := setup.state(key); got.State != fileDone || len(got.Databases) != 3 || got.Databases[2].Failed != backupwork.FailedMissing ||
		!slices.Equal(got.Parts, []partBody{{Name: "account", Failed: backupwork.FailedNotAllowed}}) || got.LeftCount != 2 {
		t.Fatalf("after a run for one database: %+v", got)
	}

	// One that cannot be read may be under way.
	execSQL(t, f.srv, `DELETE FROM owners`)
	f.write(f.srv.backups.host.restoreRun, "{")
	setup.expect("a broken record", setup.create(token, "admin", setupPassword), http.StatusServiceUnavailable, CodeDependencyUnavailable)
}

// An ordinary restore on a server that has no owner any more is not in the way, and
// an older one is not taken for the one of this file.
func TestAnotherRestoreSaysNothingAboutTheFile(t *testing.T) {
	f, setup := newServerFixture(t)
	token := setup.link(time.Now())
	started, ended := time.Now().UTC().Add(-time.Hour), time.Now().UTC().Add(-50*time.Minute)
	for _, run := range []backupwork.RestoreRun{
		{Request: backupwork.Request{ID: runA, What: backupwork.WhatDatabase}, StartedAt: started, BootID: thisBoot},
		{Request: backupwork.Request{ID: runA, What: backupwork.WhatEverything}, StartedAt: started, EndedAt: &ended, BootID: thisBoot},
	} {
		f.say(f.srv.backups.host.restoreRun, run)
		if got := setup.state(setup.beginFile(token, 8).Key); got.State != fileSending {
			t.Fatalf("%+v", got)
		}
	}
}

func TestTheFileOnTheFirstRunPort(t *testing.T) {
	f, setup := newServerFixture(t)
	listener := bootstrap.New(f.h, "127.0.0.1:0", time.Minute)
	listener.Restrict([]netip.Prefix{netip.MustParsePrefix("203.0.113.9/32")}) // and loopback
	if err := listener.Start(); err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	base := "http://" + listener.Addr()
	f.srv.cfg.BaseURL = base
	ask := func(method, query, key string, body io.Reader) *http.Response {
		t.Helper()
		req, _ := http.NewRequestWithContext(t.Context(), method, base+setupFilePath+query, body)
		req.Header.Set("Origin", base)
		req.Header.Set(uploadKeyHeader, key)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = res.Body.Close() })
		if res.StatusCode != http.StatusOK {
			raw, _ := io.ReadAll(res.Body)
			t.Fatalf("%s: %d %s", method, res.StatusCode, raw)
		}
		return res
	}
	raw, _ := json.Marshal(setupFileBody(setup.link(time.Now()), backupwork.PieceBytes+1))
	var began beganBody
	if err := json.NewDecoder(ask(http.MethodPost, "", "", strings.NewReader(string(raw))).Body).Decode(&began); err != nil {
		t.Fatal(err)
	}
	ask(http.MethodPut, "?offset=0", began.Key, strings.NewReader(strings.Repeat("x", backupwork.PieceBytes)))
	ask(http.MethodPut, fmt.Sprintf("?offset=%d", backupwork.PieceBytes), began.Key, strings.NewReader("x"))
	var state setupFileState
	if err := json.NewDecoder(ask(http.MethodGet, "", began.Key, nil).Body).Decode(&state); err != nil || state.State != fileComplete {
		t.Fatalf("%+v %v", state, err)
	}
}
