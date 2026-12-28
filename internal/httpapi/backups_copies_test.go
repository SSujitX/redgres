package httpapi

import (
	"bufio"
	"encoding/json"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SSujitX/redgres/internal/backup"
	"github.com/SSujitX/redgres/internal/backupwork"
	"github.com/SSujitX/redgres/internal/copies"
	"github.com/SSujitX/redgres/internal/copystore"
	"github.com/SSujitX/redgres/internal/postgresadmin"
)

const storageSecret = "the secret key of the storage"

// copiesHelper stands in for the helper of root. It says answers one after the other, the
// last one again and again, and keeps what it was asked.
type copiesHelper struct {
	mu      sync.Mutex
	answers []string
	asked   []map[string]any
}

func (h *copiesHelper) says(answers ...string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.answers, h.asked = answers, nil
}

func (h *copiesHelper) calls() []map[string]any {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.asked
}

func (f *backupsFixture) copiesHelper() *copiesHelper {
	f.Helper()
	dir, err := os.MkdirTemp("", "ch") // the path of a socket is short
	if err != nil {
		f.Fatal(err)
	}
	path := filepath.Join(dir, "s")
	listener, err := net.Listen("unix", path)
	if err != nil {
		f.Fatal(err)
	}
	f.Cleanup(func() { _ = listener.Close(); _ = os.RemoveAll(dir) })
	h := &copiesHelper{answers: []string{`{}`}}
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			line, _ := bufio.NewReader(conn).ReadString('\n')
			var asked map[string]any
			_ = json.Unmarshal([]byte(line), &asked)
			h.mu.Lock()
			h.asked = append(h.asked, asked)
			answer := h.answers[0]
			if len(h.answers) > 1 {
				h.answers = h.answers[1:]
			}
			h.mu.Unlock()
			_, _ = io.WriteString(conn, answer+"\n")
			_ = conn.Close()
		}
	}()
	f.srv.backups.host.copiesSocket = path
	return h
}

const s3Choice = `"place":{"kind":"s3","address":" https://S3.example.com/ ","bucket":"shop-backups","region":"","folder":"","key_id":"AKIA1","secret":"` + storageSecret + `"},` +
	`"file_password":"` + filePassword + `","keep_days":14,"after_own":true`

func (f *backupsFixture) saveCopies(fields string) *httptest.ResponseRecorder {
	return f.call(http.MethodPut, backupsPath+"/copies", "{"+fields+`,"owner_password":"`+ownerPassword+`"}`)
}

// sent is what the helper has written after a copy of a backup.
func sentRecord(id string, madeAt time.Time) backupwork.Copies {
	ended := madeAt.Add(20 * time.Minute)
	copied := backupwork.SentCopy{Backup: id, MadeAt: madeAt, Name: "redgres-db1-2026-12-28-024100-1f2e3d4c.age", StartedAt: madeAt.Add(time.Minute), EndedAt: &ended, Bytes: 900, Sent: 900, Tries: 1}
	good := copied
	return backupwork.Copies{Kind: copystore.KindS3, Address: "s3.example.com", Bucket: "shop-backups", KeepDays: 14, AfterOwn: true, Since: madeAt, Last: &copied, Good: &good, BootID: thisBoot}
}

// aHostKey is what a server with SFTP shows, and what the owner compares.
func aHostKey(t *testing.T) (line, fingerprint string) {
	t.Helper()
	_, public, err := copystore.NewKey("")
	if err != nil {
		t.Fatal(err)
	}
	line = strings.TrimSpace(public)
	if fingerprint = copystore.Fingerprint(line); !strings.HasPrefix(fingerprint, "SHA256:") {
		t.Fatalf("%q has the fingerprint %q", line, fingerprint)
	}
	return line, fingerprint
}

func TestThePageShowsTheCopiesWithoutSecrets(t *testing.T) {
	f := newBackupsFixture(t)
	if got := f.list().Copies; got == nil || got.Available || got.On || got.Place != nil || got.Last != nil {
		t.Fatalf("without a helper: %+v", got)
	}
	f.copiesHelper()
	if got := f.list().Copies; !got.Available || got.On {
		t.Fatalf("without a place: %+v", got)
	}

	made := daysAgo(1)
	record := sentRecord(setA, made)
	f.say(f.srv.backups.host.copies, record)
	got := f.list().Copies
	if !got.On || got.Place.Kind != "s3" || got.Place.Bucket != "shop-backups" || got.KeepDays != 14 || !got.AfterOwn || got.Place.Fingerprint != "" {
		t.Fatalf("%+v %+v", got, got.Place)
	}
	if last := got.Last; last.BackupID != setA || !last.BackupAt.Equal(made) || last.Running || last.Failed != "" || last.Bytes != 900 || !last.EndedAt.Equal(*got.Good.EndedAt) {
		t.Fatalf("%+v", last)
	}

	record.Last = &backupwork.SentCopy{Backup: setB, MadeAt: made, StartedAt: time.Now(), Bytes: 1000, Sent: 300}
	record.NotDeleted = copystore.DeleteRefused
	f.say(f.srv.backups.host.copies, record)
	if got := f.list().Copies; !got.Last.Running || got.Last.Sent != 300 || got.Good.BackupID != setA || got.NotDeleted != "delete_refused" {
		t.Fatalf("under way: %+v %+v", got, got.Last)
	}
	record.BootID = "an earlier start"
	f.say(f.srv.backups.host.copies, record)
	if got := f.list().Copies; got.Last.Running || got.Last.Failed != backupwork.CopyInterrupted {
		t.Fatalf("cut off by a restart: %+v", got.Last)
	}

	line, fingerprint := aHostKey(t)
	f.say(f.srv.backups.host.copies, backupwork.Copies{Kind: copystore.KindSFTP, Address: "backup.example.com:23", User: "u1", SignIn: copystore.SignInKey, HostKey: line, BootID: thisBoot})
	if got := f.list().Copies; got.Place.User != "u1" || got.Place.Fingerprint != fingerprint || got.Last != nil || got.Good != nil {
		t.Fatalf("SFTP: %+v", got.Place)
	}

	f.write(f.srv.backups.host.copies, "{")
	if got := f.list().Copies; got.On || !strings.Contains(f.log.String(), "copies") {
		t.Fatalf("a damaged record: %+v", got)
	}
}

func TestChoosingThePlaceForCopies(t *testing.T) {
	f := newBackupsFixture(t)
	helper := f.copiesHelper()
	rec := f.saveCopies(s3Choice)
	if rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), storageSecret) {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	asked := helper.calls()
	if len(asked) != 1 || asked[0]["op"] != "save" || asked[0]["password"] != ownerPassword || asked[0]["actor"] != "admin" || asked[0]["client"] != "127.0.0.1" {
		t.Fatalf("%v", asked)
	}
	choice := asked[0]["choice"].(map[string]any)
	place := choice["place"].(map[string]any)
	if place["address"] != "s3.example.com" || place["secret"] != storageSecret || choice["file_password"] != filePassword || choice["keep_days"] != 14.0 || choice["after_own"] != true {
		t.Fatalf("%v", choice)
	}
	const meta = ` {"after_own":true,"keep_days":14,"kind":"s3","new_lock":true}`
	const at = "admin backup.copies [shop-backups at s3.example.com] "
	f.waitForAudit(at+"started"+meta, at+"success"+meta)

	helper.says(`{}`)
	if rec := f.post("/copies/off", ""); rec.Code != http.StatusOK {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	if asked := helper.calls(); len(asked) != 1 || asked[0]["op"] != "off" || asked[0]["password"] != ownerPassword {
		t.Fatalf("%v", asked)
	}
	helper.says(`{"refused":"off"}`)
	if rec := f.post("/copies/off", ""); rec.Code != http.StatusOK { // it is what the owner wants
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	f.noSecrets(storageSecret, filePassword, ownerPassword, "AKIA1")
}

// What cannot be right, and who may not ask, never gets to the helper.
func TestAChoiceThatIsRefusedAtOnce(t *testing.T) {
	f := newBackupsFixture(t)
	helper := f.copiesHelper()
	with := func(from, to string) string { return strings.Replace(s3Choice, from, to, 1) }

	wrong := f.call(http.MethodPut, backupsPath+"/copies", "{"+s3Choice+`,"owner_password":"not this one at all"}`)
	f.refused(wrong, http.StatusForbidden, CodeReauthRequired, "")
	got := f.refused(f.saveCopies(with(`"keep_days":14`, `"keep_days":-1`)), http.StatusBadRequest, CodeValidationError, "")
	if got.Fields["keep_days"] != "invalid" {
		t.Fatalf("%+v", got)
	}
	f.refused(f.saveCopies(with(`"keep_days":14`, `"keep_days":3651`)), http.StatusBadRequest, CodeValidationError, "")
	got = f.refused(f.saveCopies(with(filePassword, "short")), http.StatusBadRequest, CodeValidationError, "")
	if got.Fields["file_password"] == "" {
		t.Fatalf("%+v", got)
	}
	f.refused(f.saveCopies(s3Choice+`,"command":"/bin/sh"`), http.StatusBadRequest, CodeValidationError, "")

	// An address as a password manager gives it. Neither the test nor the save may put it in
	// the audit log, which is part of every backup.
	pasted := strings.Replace(s3Choice, `"kind":"s3","address":" https://S3.example.com/ "`, `"kind":"sftp","address":"sftp://backup:`+storageSecret+`@box.example.com","user":"backup","sign_in":"password"`, 1)
	for _, rec := range []*httptest.ResponseRecorder{f.saveCopies(pasted), f.call(http.MethodPost, backupsPath+"/copies/test", "{"+pasted+"}")} {
		if got := f.refused(rec, http.StatusBadRequest, CodeValidationError, ""); got.Fields["address"] != "invalid" {
			t.Fatalf("%+v", got)
		}
	}
	f.noSecrets(storageSecret)

	// The passwords would be readable on the way.
	for _, path := range []string{"/copies", "/copies/test"} {
		method := http.MethodPost
		if path == "/copies" {
			method = http.MethodPut
		}
		req := f.request(method, backupsPath+path, "{"+s3Choice+`,"owner_password":"`+ownerPassword+`"}`)
		req.Host, req.RemoteAddr = "203.0.113.5:8989", "198.51.100.7:40000"
		rec := httptest.NewRecorder()
		f.h.ServeHTTP(rec, req)
		if rec.Code != http.StatusForbidden || errorOf(t, rec).Fields["reason"] != "not_encrypted" {
			t.Errorf("%s without HTTPS: %d %s", path, rec.Code, rec.Body)
		}
	}
	rec := httptest.NewRecorder()
	f.h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, backupsPath+"/copies/send", nil))
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("without a session: %d", rec.Code)
	}
	if asked := helper.calls(); len(asked) != 0 {
		t.Fatalf("the helper was asked: %v", asked)
	}
}

func TestWhatTheHelperForTheCopiesRefuses(t *testing.T) {
	f := newBackupsFixture(t)
	helper := f.copiesHelper()
	line, fingerprint := aHostKey(t)
	for _, c := range []struct {
		answer string
		status int
		code   string
		fields map[string]string
	}{
		{`{"refused":"place","code":"clock","detail":"16 minutes"}`, http.StatusConflict, CodeConflict, map[string]string{"place": "clock", "detail": "16 minutes"}},
		{`{"refused":"place","code":"host_key_new","detail":"` + line + `"}`, http.StatusConflict, CodeConflict, map[string]string{"place": "host_key_new", "host_key": line, "fingerprint": fingerprint}},
		{`{"refused":"choice","field":"bucket"}`, http.StatusBadRequest, CodeValidationError, map[string]string{"bucket": "invalid"}},
		{`{"refused":"choice","field":"file_password"}`, http.StatusBadRequest, CodeValidationError, map[string]string{"file_password": "invalid"}},
		{`{"refused":"password"}`, http.StatusForbidden, CodeReauthRequired, map[string]string{"password": "older"}},
		{`{"refused":"password","wait_seconds":60}`, http.StatusForbidden, CodeReauthRequired, nil},
		{`{"refused":"locked","wait_seconds":120}`, http.StatusTooManyRequests, CodeRateLimited, nil},
		{`{"refused":"failed"}`, http.StatusServiceUnavailable, CodeDependencyUnavailable, nil},
		{`no answer`, http.StatusServiceUnavailable, CodeDependencyUnavailable, nil},
	} {
		helper.says(c.answer)
		rec := f.saveCopies(s3Choice)
		got := errorOf(t, rec)
		if rec.Code != c.status || got.Code != c.code || len(got.Fields) != len(c.fields) {
			t.Errorf("%s: %d %s", c.answer, rec.Code, rec.Body)
			continue
		}
		for name, want := range c.fields {
			if got.Fields[name] != want {
				t.Errorf("%s: %s is %q, want %q", c.answer, name, got.Fields[name], want)
			}
		}
		if wait := rec.Header().Get("Retry-After"); (wait != "") != strings.Contains(c.answer, "wait_seconds") {
			t.Errorf("%s: Retry-After = %q", c.answer, wait)
		}
	}
	if log := strings.Join(f.audited(), "\n"); !strings.Contains(log, `failure {"after_own":true,"keep_days":14,"kind":"s3","new_lock":true,"reason":"clock"}`) || !strings.Contains(log, "rate_limited") {
		t.Errorf("audit = %s", log)
	}
	f.noSecrets(storageSecret, filePassword, ownerPassword)
}

func TestTestingAndSendingACopy(t *testing.T) {
	f := newBackupsFixture(t)
	f.refused(f.call(http.MethodPost, backupsPath+"/copies/send", ""), http.StatusServiceUnavailable, CodeDependencyUnavailable, "") // not installed
	helper := f.copiesHelper()

	helper.says(`{"key":"ssh-ed25519 AAAA redgres"}`)
	rec := f.call(http.MethodPost, backupsPath+"/copies/key", "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"key":"ssh-ed25519 AAAA redgres"`) {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}

	helper.says(`{}`)
	rec = f.call(http.MethodPost, backupsPath+"/copies/test", "{"+s3Choice+"}")
	if asked := helper.calls(); rec.Code != http.StatusOK || len(asked) != 1 || asked[0]["op"] != "test" || asked[0]["password"] != nil {
		t.Fatalf("%d %s, %v", rec.Code, rec.Body, asked)
	}
	helper.says(`{"refused":"place","code":"key_refused"}`)
	rec = f.call(http.MethodPost, backupsPath+"/copies/test", "{"+s3Choice+"}")
	if got := errorOf(t, rec); rec.Code != http.StatusConflict || got.Fields["place"] != "key_refused" {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}

	helper.says(`{}`)
	rec = f.call(http.MethodPost, backupsPath+"/copies/send", "")
	if asked := helper.calls(); rec.Code != http.StatusAccepted || len(asked) != 1 || asked[0]["op"] != "send" || asked[0]["backup"] != nil {
		t.Fatalf("%d %s, %v", rec.Code, rec.Body, asked)
	}
	for answer, reason := range map[string]string{"off": "off", "there": "there", "running": "running", "nothing": "no_backup"} {
		helper.says(`{"refused":"` + answer + `"}`)
		f.refused(f.call(http.MethodPost, backupsPath+"/copies/send", ""), http.StatusConflict, CodeConflict, reason)
	}
	log := f.audited()
	if !slices.Contains(log, `admin backup.copies.test [shop-backups at s3.example.com] failure {"kind":"s3","reason":"key_refused"}`) || !slices.Contains(log, "admin backup.copies.send [copies away from this server] success {}") {
		t.Errorf("audit = %q", log)
	}
	f.noSecrets(storageSecret, filePassword)
}

func (f *backupsFixture) status() (body backupBody) {
	f.Helper()
	rec := f.call(http.MethodGet, "/api/v1/backup", "")
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || rec.Code != http.StatusOK {
		f.Fatalf("%d %s", rec.Code, rec.Body)
	}
	return body
}

// The status puts together the command of the owner and the copies of Redgres.
func TestTheStatusKnowsTheCopies(t *testing.T) {
	f := newBackupsFixture(t)
	made := daysAgo(0).Add(-3 * time.Hour)
	older := daysAgo(2)
	status := backup.Status{LastBackup: &backup.BackupStatus{CompletedAt: made, FailedDatabases: []backup.FailedDatabase{}}, OffHost: backup.OffHostStatus{LastGoodAt: &older, Failed: backup.OffHostCommandFailed}}
	f.say(filepath.Join(f.catalog, backup.StatusName), status)
	if got := f.status().OffHost; got.Configured || got.Completed || !got.LastGoodAt.Equal(older) || got.Failed != "command_failed" {
		t.Fatalf("the command alone: %+v", got)
	}

	record := sentRecord(setA, made)
	f.say(f.srv.backups.host.copies, record)
	if got := f.status().OffHost; !got.CommandAt.Equal(older) {
		t.Fatalf("the command and a copy: %+v", got)
	}
	if got := f.status().OffHost; !got.Configured || !got.Completed || !got.CopiedAt.Equal(*record.Good.EndedAt) || !got.LastGoodAt.Equal(*record.Good.EndedAt) || got.Failed != "command_failed" {
		t.Fatalf("with a copy: %+v", got)
	}

	status.OffHost = backup.OffHostStatus{}
	f.say(filepath.Join(f.catalog, backup.StatusName), status)
	record.Good.MadeAt = older // and the one of today did not work
	record.Last.Failed = copystore.NoRoom
	f.say(f.srv.backups.host.copies, record)
	if got := f.status().OffHost; got.CommandAt != nil || !got.Configured || got.Completed || got.CopiedAt != nil || !got.LastGoodAt.Equal(*record.Good.EndedAt) || got.Failed != "no_room" {
		t.Fatalf("a failed copy: %+v", got)
	}
}

func TestACopyThatIsTooOld(t *testing.T) {
	f := newBackupsFixture(t)
	const day = 24 * time.Hour
	now := time.Now()
	installed := func(ago time.Duration) {
		t.Helper()
		if _, err := f.srv.db.Exec(`UPDATE schema_migrations SET applied_at = ?`, now.Add(-ago).UTC().Format(time.RFC3339Nano)); err != nil {
			t.Fatal(err)
		}
	}
	late := func(what string, want bool) {
		t.Helper()
		if got := f.status().CopyLate; got != want {
			t.Errorf("%s: late is %v", what, got)
		}
	}
	copied := func(ago time.Duration) {
		f.say(f.srv.backups.host.copies, sentRecord(setA, now.Add(-ago)))
	}
	installed(30 * day)
	late("without any backup", false)
	f.say(filepath.Join(f.catalog, backup.StatusName), backup.Status{LastBackup: &backup.BackupStatus{CompletedAt: now}})
	late("no copy in 30 days", true)
	installed(2 * day)
	late("a new server", false)
	installed(30 * day)
	copied(6 * day)
	late("a copy of six days ago", false)
	copied(8 * day)
	late("a copy of eight days ago", true)
	if err := os.WriteFile(f.srv.backups.host.schedule, []byte(`{"enabled":true,"days":["sun"],"time":"02:30","keep_days":30}`), 0o600); err != nil {
		t.Fatal(err)
	}
	copied(7*day + 12*time.Hour)
	late("one backup in a week", false)
	copied(9 * day)
	late("one backup in a week, and none came", true)

	f.add(testSet{id: setA, at: now.Add(-time.Hour)})
	if rec := f.call(http.MethodGet, backupsPath+"/download/"+f.ticket(setA).Ticket, ""); rec.Code != http.StatusOK {
		t.Fatal(rec.Body)
	}
	late("downloaded just now", false)
}

// Root says that the copy is complete, so the owner confirms nothing.
func TestACopyLetsTheOwnerDeleteADatabase(t *testing.T) {
	f := newBackupsFixture(t)
	f.srv.cfg.FeaturePostgresDrop = true
	f.cat.Rows = append(f.cat.Rows, postgresadmin.CatalogRow{Name: "other", Owner: "app_other", AllowConn: true})
	made := time.Now().Add(-2 * time.Hour)
	dir := f.add(testSet{id: setA, at: made})
	manifest, err := backup.ParseManifest(dir, setManifest)
	if err != nil {
		t.Fatal(err)
	}
	for i := range manifest.Artifacts {
		manifest.Artifacts[i].Path = setsFolder + "/" + setA + "/" + manifest.Artifacts[i].Path
	}
	f.say(filepath.Join(f.catalog, "current.json"), manifest)
	drop := func(name string) *httptest.ResponseRecorder {
		return f.call(http.MethodDelete, "/api/v1/postgres/databases/"+name, `{"database_confirmation":"`+name+`","owner_password":"`+ownerPassword+`"}`)
	}
	f.refused(drop("storefront"), http.StatusForbidden, CodeForbidden, "not_downloaded")
	f.say(f.srv.backups.host.copies, sentRecord(setB, made))
	f.refused(drop("storefront"), http.StatusForbidden, CodeForbidden, "not_downloaded") // that is another backup
	// One without a restore test has gone since, as with several backups a day.
	record := sentRecord(setB, made.Add(time.Hour))
	record.Tested = sentRecord(setA, made).Good
	f.say(f.srv.backups.host.copies, record)
	if rec := drop("other"); rec.Code == http.StatusOK {
		t.Fatal("deleted a database that is not in the backup")
	}
	if rec := drop("storefront"); rec.Code != http.StatusOK || f.cat.DropCalls != 1 {
		t.Fatalf("%d %s, %d drops", rec.Code, rec.Body, f.cat.DropCalls)
	}
}

// The helper has a hash of its own, so it must hear of a new password.
func TestOwnerPasswordChangeReachesTheCopies(t *testing.T) {
	const next = "quite another password of the owner"
	for answer, want := range map[string]string{
		`{}`:                                     terminalFollowed,
		`{"refused":"off"}`:                      terminalNotOn,
		`{"refused":"password"}`:                 terminalUnchanged,
		`{"refused":"locked","wait_seconds":60}`: terminalUnchanged,
		`?`:                                      terminalUnknown,
	} {
		f := newBackupsFixture(t)
		helper := f.copiesHelper()
		helper.says(answer)
		rec := f.call(http.MethodPost, "/api/v1/auth/password", changePasswordJSON(ownerPassword, next))
		var body map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || rec.Code != http.StatusOK || body["copies"] != want {
			t.Errorf("%s: %d %s, want %s", answer, rec.Code, rec.Body, want)
		}
		if asked := helper.calls(); len(asked) != 1 || asked[0]["op"] != "password" || asked[0]["password"] != ownerPassword || asked[0]["new_password"] != next {
			t.Errorf("%s: asked %v", answer, asked)
		}
		if log := f.audited(); (len(log) == 1) != (want != terminalNotOn) {
			t.Errorf("%s: audit = %q", answer, log)
		}
		f.noSecrets(ownerPassword, next)
	}
	f := newBackupsFixture(t)
	if rec := f.call(http.MethodPost, "/api/v1/auth/password", changePasswordJSON(ownerPassword, next)); !strings.Contains(rec.Body.String(), `"copies":"off"`) {
		t.Fatalf("without a helper: %s", rec.Body)
	}
}

// A copy holds what a download holds. Two pieces of code read the same folder for it.
func TestACopyIsTheSameFileAsADownload(t *testing.T) {
	two := map[string]string{"storefront": strings.Repeat("rows ", 4000), "shop_old": "bad"}
	for name, c := range map[string]struct {
		testSet
		tested string
	}{
		"one failed its test": {testSet{databases: two, failed: []string{"shop_old"}}, "failed"},
		"one had no room for its test": {testSet{databases: two, failed: []string{"shop_old"}, change: func(in *backupwork.Inventory) {
			in.Untested = []backup.Gap{{Part: backup.PartDatabase, Name: "shop_old", Reason: backup.UntestedNoRoom}, {Part: "made up"}}
		}}, "passed"},
		"nobody tested it":                   {testSet{databases: two, untested: true}, "not_tested"},
		"without Redis and without the rest": {testSet{without: []string{backup.PartRedis, backup.PartRecords}}, "passed"},
	} {
		t.Run(name, func(t *testing.T) {
			f := newBackupsFixture(t)
			c.id, c.at = setA, daysAgo(1)
			f.add(c.testSet)
			size := *f.item(setA).FileBytes
			rec := f.call(http.MethodGet, backupsPath+"/download/"+f.ticket(setA).Ticket, "")
			reader, _ := openBackupFile(t, rec.Body.Bytes())

			set, err := copies.OpenSet(f.catalog, setA, func() ([]byte, error) { return []byte("the key of the vault\n"), nil }, func(fs.FileInfo) error { return nil })
			if err != nil {
				t.Fatal(err)
			}
			defer set.Close()
			if set.Size != size {
				t.Errorf("%d bytes, a download has %d", set.Size, size)
			}
			if got := set.Source.Contents.Tested; got != c.tested || set.Passed != (c.tested == "passed") {
				t.Errorf("the test says %q, %v", got, set.Passed)
			}
			one, _ := json.Marshal(set.Source.Contents)
			other, _ := json.Marshal(reader.Contents())
			if string(one) != string(other) {
				t.Errorf("a copy says\n%s\na download says\n%s", one, other)
			}
		})
	}
}
