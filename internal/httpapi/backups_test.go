package httpapi

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/SSujitX/redgres/internal/backup"
	"github.com/SSujitX/redgres/internal/backupwork"
	"github.com/SSujitX/redgres/internal/config"
	"github.com/SSujitX/redgres/internal/postgresadmin"
)

const (
	backupsPath  = "/api/v1/backups"
	filePassword = "a password for the file"
	setA         = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	setB         = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	setC         = "cccccccccccccccccccccccccccccccc"
	setD         = "dddddddddddddddddddddddddddddddd"
	keptA        = "0000000000000000000000000000000a"
	runA         = "1111111111111111111111111111111a"
)

// logText can be written while a test reads it.
type logText struct {
	mu   sync.Mutex
	text strings.Builder
}

func (l *logText) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.text.Write(p)
}

func (l *logText) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.text.String()
}

// backupsFixture is a server with backups and both jobs installed. The test is the
// jobs.
type backupsFixture struct {
	*testing.T
	srv          *Server
	h            http.Handler
	cat          *postgresadmin.MemoryCatalog
	cookie, csrf string
	catalog      string
	runs         map[string]*atomic.Bool // by unit
	free         atomic.Int64
	log          logText
}

func newBackupsFixture(t *testing.T) *backupsFixture {
	t.Helper()
	cat := &postgresadmin.MemoryCatalog{VersionNum: 180007, SystemIdentifierValue: dropGateSystemID, Rows: []postgresadmin.CatalogRow{
		{Name: "storefront", Owner: "app_storefront", AllowConn: true},
		{Name: "by_hand", Owner: "root_like", AllowConn: true, IsTemplate: true, OwnerIsSuperuser: true},
		{Name: "postgres", Owner: "postgres", AllowConn: true},
	}}
	srv := testServerWithPostgres(t, signedInPostgres(cat, postgresadmin.NewPolicy(config.Config{PostgresDatabase: "postgres", PostgresUser: "redgres_admin"})))
	f := &backupsFixture{T: t, srv: srv, cat: cat, runs: map[string]*atomic.Bool{backupUnit: {}, restoreUnit: {}}}
	srv.log = slog.New(slog.NewJSONHandler(&f.log, nil))
	dir := t.TempDir()
	state := filepath.Join(dir, "state")
	root := filepath.Join(dir, "root")
	f.catalog = filepath.Join(state, "backups")
	for _, folder := range []string{f.catalog, filepath.Join(f.catalog, setsFolder), root} {
		if err := os.MkdirAll(folder, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	srv.cfg.BackupCatalogDir, srv.cfg.BackupKeep = f.catalog, 7
	srv.cfg.PostgresHost, srv.cfg.PostgresDatabase, srv.cfg.PostgresUser, srv.cfg.PostgresPasswordFile = "127.0.0.1", "postgres", "redgres_admin", "/secret"
	srv.cfg.RedisAdminURLFile = "/secret"
	srv.cfg.LegacyVaultSecretFile = filepath.Join(dir, "vault")
	f.write(srv.cfg.LegacyVaultSecretFile, "the key of the vault\n")
	f.free.Store(100 << 30)
	unitFile := filepath.Join(root, "unit.path")
	f.write(unitFile, "[Path]\n")
	timer, timerOn := filepath.Join(root, "redgres-backup.timer"), filepath.Join(root, "timer.on")
	f.write(timer, "[Timer]\n")
	f.write(timerOn, "")
	srv.backups.host = backupHost{
		unitFiles:     []string{unitFile},
		backupRequest: filepath.Join(state, "backup.request"), restoreRequest: filepath.Join(state, "restore.request"), stop: filepath.Join(state, "backup.stop"),
		backupRun: filepath.Join(root, "backup.json"), restoreRun: filepath.Join(root, "restore.json"), kept: filepath.Join(root, "kept.json"), deleted: filepath.Join(root, "deleted.json"),
		moved:  filepath.Join(root, "moved.json"),
		opened: filepath.Join(state, "opened"), incoming: filepath.Join(state, "incoming"),
		schedule: filepath.Join(state, "backup-schedule.json"), timer: timer, timerOn: timerOn,
		copies: filepath.Join(root, "copies.json"), copiesSocket: filepath.Join(root, "copies.sock"),
		boot: func() (string, time.Time) { return thisBoot, time.Now().Add(-24 * time.Hour) },
		job:  func(unit string) (bool, bool) { return f.runs[unit].Load(), true },
		free: func(string) *int64 { free := f.free.Load(); return &free },
	}
	srv.backups.times.poll = 5 * time.Millisecond
	seedOwner(t, srv)
	f.h = srv.Handler()
	f.cookie, f.csrf = login(t, f.h)
	return f
}

func (f *backupsFixture) write(path, text string) {
	f.Helper()
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		f.Fatal(err)
	}
}

// say replaces a file as a job does. Windows refuses that for a moment while the
// console reads the old one.
func (f *backupsFixture) say(path string, value any) {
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

// testSet says what differs from a good backup of storefront and Redis.
type testSet struct {
	id        string
	at        time.Time
	databases map[string]string // name to the content of its dump
	failed    []string          // these did not pass their test, and the others did
	broken    bool              // the test itself did not work
	untested  bool
	old       bool     // from before 1.4.0
	without   []string // parts that were not saved
	change    func(*backupwork.Inventory)
}

func (f *backupsFixture) add(set testSet) string {
	f.Helper()
	if set.databases == nil {
		set.databases = map[string]string{"storefront": "the dump of storefront"}
	}
	dir := filepath.Join(f.catalog, setsFolder, set.id)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		f.Fatal(err)
	}
	outcome := backup.RestoreOutcomeSucceeded
	if set.broken {
		outcome = backup.RestoreOutcomeFailed
	}
	if set.untested {
		outcome = ""
	}
	manifest := backup.Manifest{SchemaVersion: backup.SchemaVersion, BackupSetID: set.id, CompletedAt: set.at.UTC(),
		Cluster: backup.ClusterIdentity{SystemIdentifier: dropGateSystemID},
		Restore: backup.RestoreEvidence{Isolated: outcome == backup.RestoreOutcomeSucceeded, Outcome: outcome, BackupSetID: set.id, CompletedAt: set.at.Add(time.Minute).UTC()}}
	artifact := func(kind, name, path, content string) {
		f.write(filepath.Join(dir, path), content)
		sum := sha256.Sum256([]byte(content))
		manifest.Artifacts = append(manifest.Artifacts, backup.Artifact{Kind: kind, Name: name, Path: path, SizeBytes: int64(len(content)), SHA256: hex.EncodeToString(sum[:])})
	}
	inventory := testInventory(set.at)
	names := make([]string, 0, len(set.databases))
	for name := range set.databases {
		names = append(names, name)
	}
	slices.Sort(names)
	for i, name := range names {
		file, kind := fmt.Sprintf("postgres-%04d.dump", i+1), backup.ArtifactKindPostgresDatabase
		if slices.Contains(set.failed, name) {
			kind = backup.ArtifactKindPostgresUnverified
		}
		artifact(kind, name, file, set.databases[name])
		inventory.Databases = append(inventory.Databases, testDatabase(name, file))
	}
	artifact(backup.ArtifactKindPostgresGlobals, "globals", "postgres-globals.sql", "passwords of the administrator")
	if !slices.Contains(set.without, backup.PartRedis) {
		artifact(backup.ArtifactKindRedisRDB, "rdb", redisDataFile, "all keys")
		artifact(backup.ArtifactKindRedisACL, "acl", redisUsersFile, "all users")
	}
	if !slices.Contains(set.without, backup.PartRecords) {
		artifact(backup.ArtifactKindRedgresSQLite, "state", recordsFile, "the records")
	}
	for _, part := range set.without {
		inventory.Without = append(inventory.Without, backup.Gap{Part: part, Reason: backup.FailureRedisUnavailable})
	}
	if set.change != nil {
		set.change(inventory)
	}
	if !set.old {
		f.say(filepath.Join(dir, backupwork.InventoryName), inventory)
	}
	f.say(filepath.Join(dir, setManifest), manifest)
	return dir
}

func testInventory(at time.Time) *backupwork.Inventory {
	return &backupwork.Inventory{Kind: backupwork.InventoryKind, Version: 1, MadeAt: at.UTC(), By: backupwork.ByTimer, Server: "DB1.example.com", PostgreSQL: 180007, Redis: "8.2.9",
		Roles: []backupwork.Role{{Name: "app", Login: true, ConnectionLimit: -1}}, RedisData: backupwork.RedisData{Keys: 48210, Users: 4},
		Missing: []backupwork.Forgotten{{Name: "metrics", Reason: backup.ReasonDumpFailed}, {Name: "x", Reason: "made up"}},
		Outside: []backupwork.Outside{{Kind: "database", Name: "legacy"}, {Kind: "script", Name: "x"}}}
}

func testDatabase(name, file string) backupwork.Database {
	return backupwork.Database{Name: name, File: file, Owner: "app", Bytes: 838860800, Encoding: "UTF8", Provider: "libc", Collate: "C", Ctype: "C", ConnectionLimit: -1}
}

func (f *backupsFixture) request(method, path, body string) *http.Request {
	req := authed(method, path, f.cookie, f.csrf, body)
	req.Host, req.RemoteAddr = "127.0.0.1:8790", "127.0.0.1:40000" // through an SSH tunnel
	return req
}

func (f *backupsFixture) call(method, path, body string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	f.h.ServeHTTP(rec, f.request(method, path, body))
	return rec
}

// post adds the owner password to the fields.
func (f *backupsFixture) post(path, fields string) *httptest.ResponseRecorder {
	if fields != "" {
		fields += ","
	}
	return f.call(http.MethodPost, backupsPath+path, "{"+fields+`"owner_password":"`+ownerPassword+`"}`)
}

func (f *backupsFixture) refused(rec *httptest.ResponseRecorder, status int, code, reason string) apiError {
	f.Helper()
	got := errorOf(f.T, rec)
	if rec.Code != status || got.Code != code || got.Fields["reason"] != reason {
		f.Fatalf("%d %s, want %d %s %s", rec.Code, rec.Body, status, code, reason)
	}
	return got
}

func (f *backupsFixture) list() backupsBody {
	f.Helper()
	rec := f.call(http.MethodGet, backupsPath, "")
	var body backupsBody
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || rec.Code != http.StatusOK {
		f.Fatalf("%d %s", rec.Code, rec.Body)
	}
	return body
}

func (f *backupsFixture) item(id string) backupItem {
	f.Helper()
	for _, item := range f.list().Backups {
		if item.ID == id {
			return item
		}
	}
	f.Fatalf("%s is not in the list", id)
	return backupItem{}
}

func (f *backupsFixture) gone(path string) {
	f.Helper()
	if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
		f.Fatalf("%s is still there: %v", path, err)
	}
}

func (f *backupsFixture) audited() []string {
	f.Helper()
	rows, err := f.srv.db.Query(`SELECT COALESCE(actor, '') || ' ' || action || ' [' || COALESCE(target, '') || '] ' || outcome || ' ' || metadata FROM audit_events WHERE action LIKE 'backup.%' AND ` + ownWords + ` ORDER BY id`)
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

func (f *backupsFixture) waitForAudit(want ...string) {
	f.Helper()
	var got []string
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		if got = f.audited(); slices.Equal(got, want) {
			return
		}
	}
	f.Fatalf("audit = %q, want %q", got, want)
}

// noSecrets looks where a password must never be.
func (f *backupsFixture) noSecrets(secrets ...string) {
	f.Helper()
	places := map[string]string{"log": f.log.String(), "audit": strings.Join(f.audited(), "\n")}
	rows, err := f.srv.db.Query(`SELECT request || meta FROM backup_requests`)
	if err != nil {
		f.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var row string
		if err := rows.Scan(&row); err != nil {
			f.Fatal(err)
		}
		places["requests"] += row
	}
	for where, text := range places {
		for _, secret := range secrets {
			if strings.Contains(text, secret) {
				f.Fatalf("%s holds %q: %s", where, secret, text)
			}
		}
	}
}

func (f *backupsFixture) watch() (stop func()) {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { f.srv.WatchBackups(ctx); close(done) }()
	return func() { cancel(); <-done }
}

func daysAgo(days int) time.Time {
	return time.Now().UTC().Truncate(time.Second).Add(-time.Duration(days) * 24 * time.Hour)
}

func TestBackupsListSaysWhatIsInEachBackup(t *testing.T) {
	f, yesterday := newBackupsFixture(t), daysAgo(1)
	f.add(testSet{id: setA, at: yesterday, databases: map[string]string{"storefront": "new", "shop_old": "its last dump"}})
	f.add(testSet{id: setB, at: daysAgo(2), failed: []string{"storefront"}, databases: map[string]string{"storefront": "bad", "by_hand": "x"}})
	f.add(testSet{id: setC, at: daysAgo(9), old: true, databases: map[string]string{"storefront": "old", "older": "y", "postgres": "z"}})
	present := time.Now().Add(-time.Hour)
	f.say(f.srv.backups.host.kept, backupwork.KeptList{Kept: []backupwork.Kept{
		{ID: keptA, What: backupwork.WhatDatabase, State: backupwork.Before, Name: "storefront_before_20261225", Of: "storefront", StateAt: present, PresentAt: daysAgo(1), MadeAt: present, Bytes: 5},
		{ID: "../etc", What: backupwork.WhatDatabase, Name: "x", Of: "storefront"},
	}})
	pause := time.Now().Add(5 * time.Minute)
	ended := time.Now().Add(-time.Minute)
	f.say(f.srv.backups.host.backupRun, backupwork.BackupRun{ID: runA, By: backupwork.ByOwner, StartedAt: ended.Add(-time.Minute), EndedAt: &ended, Backup: setA, Seconds: 360, PauseUntil: &pause, BootID: thisBoot})

	rec := f.call(http.MethodGet, backupsPath, "")
	for _, null := range []string{`"last_of":null`, `"databases":null`, `"missing":null`, `"outside":null`, `"deleted":null`, `"kept":null`, `"backups":null`} {
		if strings.Contains(rec.Body.String(), null) {
			t.Errorf("a list is %s", null)
		}
	}
	body := f.list()
	if !body.Available || body.Problem != "" || body.KeepDays != 7 || body.UsualSeconds != 360 || body.WaitSeconds < 290 || body.WaitSeconds > 300 {
		t.Fatalf("%+v", body)
	}
	if b := body.Backup; b == nil || b.Running || b.Waiting || b.BackupID != setA || b.EndedAt == nil || b.Step != "" {
		t.Fatalf("run = %+v", b)
	}
	if body.Restore != nil || body.File != nil || body.Downloaded != nil {
		t.Fatalf("%+v", body)
	}
	var ids []string
	for _, item := range body.Backups {
		ids = append(ids, item.ID)
	}
	if !slices.Equal(ids, []string{setA, setB, setC}) {
		t.Fatalf("order = %v", ids)
	}

	a := body.Backups[0]
	if a.By != backupwork.ByTimer || a.Server != "" || a.Until != nil || a.Test != testPassed || !a.NewestGood || a.FileBytes == nil || !a.MadeAt.Equal(yesterday) {
		t.Errorf("a = %+v", a)
	}
	if !slices.Equal(a.LastOf, []string{"shop_old"}) || len(a.Databases) != 2 || a.Databases[1].Restore != "" || *a.Databases[1].SizeBytes != 838860800 {
		t.Errorf("a = %+v", a)
	}
	if len(a.Missing) != 1 || a.Missing[0].Name != "metrics" || len(a.Outside) != 1 || a.Outside[0].Name != "legacy" || a.Redis == nil || a.Redis.Keys != 48210 || a.Redis.Users != 4 {
		t.Errorf("a = %+v", a)
	}
	b := body.Backups[1]
	if b.Test != testFailed || b.NewestGood || b.Databases[1].Test != testFailed || b.Databases[0].Restore != "not_allowed" || b.Databases[0].Test != testPassed {
		t.Errorf("b = %+v", b)
	}
	c := body.Backups[2]
	if c.By != backupwork.ByUnknown || c.FileBytes != nil || c.Redis != nil || len(c.Databases) != 2 || c.Databases[0].Restore != oldBackup || c.Databases[0].SizeBytes != nil || c.Databases[1].Restore != "" {
		t.Errorf("c = %+v", c)
	}
	if !slices.Equal(c.LastOf, []string{"older"}) {
		t.Errorf("c is the last of %v", c.LastOf)
	}
	// The one from before 1.4.0 cannot bring back a database that is gone.
	if len(body.Deleted) != 1 || body.Deleted[0].Name != "shop_old" || body.Deleted[0].BackupID != setA {
		t.Errorf("deleted = %+v", body.Deleted)
	}
	if len(body.Kept) != 1 || body.Kept[0].ID != keptA || body.Kept[0].PresentAt == nil {
		t.Errorf("kept = %+v", body.Kept)
	}
	if body.Room == nil || body.Room.FreeBytes != 100<<30 || body.Room.BackupsBytes != a.SizeBytes+b.SizeBytes+c.SizeBytes {
		t.Errorf("room = %+v", body.Room)
	}
	if body.Postgres == nil || *body.Postgres != (backupPostgres{Version: "18.7", Ready: true, Needed: "18.7"}) {
		t.Errorf("postgres = %+v", body.Postgres)
	}
}

// The last good backup can be much older than the end of its database.
func TestTheLastBackupStaysFromWhenADatabaseWasMissed(t *testing.T) {
	f, made, missed := newBackupsFixture(t), daysAgo(20), daysAgo(3)
	f.add(testSet{id: setA, at: made, databases: map[string]string{"shop_old": "a"}})
	until := func() time.Time {
		t.Helper()
		deleted := f.list().Deleted
		if len(deleted) != 1 || !deleted[0].At.Equal(made) {
			t.Fatalf("%+v", deleted)
		}
		return deleted[0].Until
	}
	fromNow := func(why string) {
		t.Helper()
		if left := time.Until(until()); left > backupwork.DeletedLife || left < backupwork.DeletedLife-time.Minute {
			t.Errorf("%s: %s left", why, left)
		}
	}
	path := f.srv.backups.host.deleted
	fromNow("no backup since")
	f.say(path, backupwork.DeletedList{Since: map[string]time.Time{"older": daysAgo(3)}})
	fromNow("missed another one")
	f.say(path, backupwork.DeletedList{Since: map[string]time.Time{"shop_old": daysAgo(-2)}})
	fromNow("from the future")
	f.say(path, backupwork.DeletedList{Since: map[string]time.Time{"shop_old": missed}})
	if got := until(); !got.Equal(missed.Add(backupwork.DeletedLife)) {
		t.Errorf("until %s", got)
	}
	f.write(path, "[")
	fromNow("unreadable")
	if !strings.Contains(f.log.String(), `"what":"deleted"`) {
		t.Error("nothing about it in the log")
	}
}

func TestBackupsWithThreeKeptDatabasesAndAnOldPostgreSQL(t *testing.T) {
	f := newBackupsFixture(t)
	f.add(testSet{id: setA, at: daysAgo(1)})
	f.threeKept()
	for version, want := range map[int]backupPostgres{
		170011: {Version: "17.11", Needed: "17.12"},
		170012: {Version: "17.12", Ready: true, Needed: "17.12"},
		180006: {Version: "18.6", Needed: "18.7"},
		190000: {Version: "19.0", Ready: true, Needed: "19.0"},
		200000: {Version: "20.0"},
	} {
		f.cat.VersionNum = version
		body, reason := f.list(), "too_many_kept"
		if version < 180000 { // the backup is from 18, and no other way to get room helps
			reason = "postgres_differs"
		}
		if body.Postgres == nil || *body.Postgres != want {
			t.Errorf("PostgreSQL %d: %+v", version, body.Postgres)
		}
		if got := body.Backups[0]; got.Postgres != "18.7" || got.Databases[0].Restore != reason {
			t.Errorf("a backup of %s on %d: restore = %q", got.Postgres, version, got.Databases[0].Restore)
		}
	}
	f.cat.Err = errors.New("gone")
	body := f.list()
	if body.Postgres != nil || len(body.Deleted) != 0 || len(body.Backups) != 1 {
		t.Errorf("without PostgreSQL: %+v", body)
	}
}

func (f *backupsFixture) threeKept() {
	var kept []backupwork.Kept
	for i := range 3 {
		kept = append(kept, backupwork.Kept{ID: fmt.Sprintf("%032d", i), What: backupwork.WhatDatabase, State: backupwork.Copy, Name: fmt.Sprintf("storefront_from_%d", i), Of: "storefront", StateAt: daysAgo(1), MadeAt: daysAgo(1)})
	}
	f.say(f.srv.backups.host.kept, backupwork.KeptList{Kept: kept})
}

func TestBackupsSayWhyThereAreNone(t *testing.T) {
	f := newBackupsFixture(t)
	f.add(testSet{id: setA, at: daysAgo(1)})
	if err := os.Remove(f.srv.backups.host.unitFiles[0]); err != nil {
		t.Fatal(err)
	}
	if body := f.list(); body.Available || body.Problem != problemJobMissing || len(body.Backups) != 1 {
		t.Errorf("without the jobs: %+v", body)
	}
	f.refused(f.call(http.MethodPost, backupsPath+"/run", "{}"), http.StatusServiceUnavailable, CodeDependencyUnavailable, problemJobMissing)
	f.srv.cfg.BackupCatalogDir = ""
	if body := f.list(); body.Available || body.Problem != problemOff || len(body.Backups) != 0 || body.Backups == nil {
		t.Errorf("without a catalog: %+v", body)
	}
	f.srv.cfg.PostgresHost = "10.0.0.5"
	if body := f.list(); body.Available || body.Problem != problemAppOnly {
		t.Errorf("with PostgreSQL elsewhere: %+v", body)
	}
	f.refused(f.post("/"+setA+"/delete", ""), http.StatusServiceUnavailable, CodeDependencyUnavailable, problemAppOnly)
}

// The job goes on when one database does not restore, and its evidence speaks for the
// others.
func TestATestSaysOnlyWhatItSaw(t *testing.T) {
	f := newBackupsFixture(t)
	two := map[string]string{"storefront": "a", "shop_old": "b"}
	f.add(testSet{id: setA, at: daysAgo(1), databases: two, failed: []string{"shop_old"}})
	f.add(testSet{id: setB, at: daysAgo(2), databases: two, broken: true})
	f.add(testSet{id: setC, at: daysAgo(3), databases: two, untested: true})
	f.add(testSet{id: setD, at: daysAgo(4), databases: two})
	for id, want := range map[string][3]string{ // of the backup, shop_old and storefront
		setA: {testFailed, testFailed, testPassed},
		setB: {testFailed, testNone, testNone},
		setC: {testNone, testNone, testNone},
		setD: {testPassed, testPassed, testPassed},
	} {
		item := f.item(id)
		if got := [3]string{item.Test, item.Databases[0].Test, item.Databases[1].Test}; got != want {
			t.Errorf("%s = %v, want %v", id, got, want)
		}
		// Another server repeats what stands in the file.
		file := f.call(http.MethodGet, backupsPath+"/download/"+f.ticket(id).Ticket, "").Body.Bytes()
		reader, _ := openBackupFile(t, file)
		contents := reader.Contents()
		if contents.Tested != want[0] || contents.Files[1].Verified != (want[1] == testPassed) || contents.Files[2].Verified != (want[2] == testPassed) {
			t.Errorf("the file of %s says %+v", id, contents)
		}
		other := newBackupsFixture(t)
		if failed := other.opened(other.arrived(fileName, file)); failed != nil {
			t.Fatalf("%+v", failed)
		}
		item = other.item(id)
		if item.Test != want[0] || (item.Databases[0].Test == testPassed) != (want[1] == testPassed) || (item.Databases[1].Test == testPassed) != (want[2] == testPassed) {
			t.Errorf("on another server %s = %+v", id, item)
		}
	}
	// The one that the job keeps as the newest good one.
	if !f.item(setA).NewestGood {
		t.Error("one bad database takes the evidence for the others away")
	}
}

func TestAnUntestedBackupIsNoGoodCopy(t *testing.T) {
	f := newBackupsFixture(t)
	both := map[string]string{"storefront": "a", "shop_old": "b"}
	tested := f.add(testSet{id: setA, at: daysAgo(5), databases: both})
	f.add(testSet{id: setB, at: daysAgo(4), databases: both, untested: true})
	f.add(testSet{id: setC, at: daysAgo(3), databases: both, broken: true})
	f.add(testSet{id: setD, at: daysAgo(1)})
	if got := f.item(setA).LastOf; !slices.Equal(got, []string{"shop_old"}) {
		t.Errorf("the last tested one is the last of %v", got)
	}
	if b, c := f.item(setB).LastOf, f.item(setC).LastOf; len(b)+len(c) != 0 {
		t.Errorf("last of %v, %v", b, c)
	}
	if deleted := f.list().Deleted; len(deleted) != 1 || deleted[0].BackupID != setA {
		t.Errorf("deleted = %+v", deleted)
	}
	f.refused(f.post("/"+setA+"/delete", `"last_of":[]`), http.StatusConflict, CodeConflict, "changed")
	// Without a tested one, the newest of any kind counts.
	if err := os.RemoveAll(tested); err != nil {
		t.Fatal(err)
	}
	if got := f.item(setC).LastOf; !slices.Equal(got, []string{"shop_old"}) {
		t.Errorf("the newest one is the last of %v", got)
	}
}

func TestADateThatNobodyCanWriteDownIsRefused(t *testing.T) {
	f := newBackupsFixture(t)
	f.add(testSet{id: setA, at: daysAgo(1)})
	dir := f.add(testSet{id: setB, at: daysAgo(2)})
	manifest, err := os.ReadFile(filepath.Join(dir, setManifest))
	if err != nil {
		t.Fatal(err)
	}
	const late = "9999-12-31T23:59:59-23:59" // the year 10000 in UTC
	f.write(filepath.Join(dir, setManifest), strings.Replace(string(manifest), daysAgo(2).Format(time.RFC3339), late, 1))
	if body := f.list(); len(body.Backups) != 1 || body.Backups[0].ID != setA {
		t.Fatalf("%+v", body.Backups)
	}
}

func TestAnAnswerThatCannotBeWritten(t *testing.T) {
	f := newBackupsFixture(t)
	rec := httptest.NewRecorder()
	f.srv.writeJSON(rec, f.request(http.MethodGet, backupsPath, ""), http.StatusOK, map[string]any{"at": time.Date(10000, 1, 1, 0, 0, 0, 0, time.UTC)})
	if got := errorOf(t, rec); rec.Code != http.StatusInternalServerError || got.Code != CodeInternal || strings.Contains(got.Message, "PostgreSQL") {
		t.Errorf("%d %+v", rec.Code, got)
	}
	if !strings.Contains(f.log.String(), "answer not written") || !strings.Contains(f.log.String(), "year") {
		t.Errorf("log = %s", f.log.String())
	}
}

// A disk can fail once. What was wrong for a moment is not wrong until the next start.
func TestABrokenBackupIsTriedAgain(t *testing.T) {
	f := newBackupsFixture(t)
	dir := f.add(testSet{id: setA, at: daysAgo(1)})
	path := filepath.Join(dir, setManifest)
	good, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	put := func(content []byte) { // the same file as before, for whoever does not read it
		t.Helper()
		f.write(path, string(content))
		if err := os.Chtimes(path, info.ModTime(), info.ModTime()); err != nil {
			t.Fatal(err)
		}
	}
	put([]byte("[" + string(good[1:])))
	now := time.Now()
	for _, later := range []time.Duration{0, time.Second, 2 * brokenLife, 4 * brokenLife} {
		if got := f.srv.storedBackups(nil, false, now.Add(later)); len(got) != 0 {
			t.Fatalf("after %s: %+v", later, got)
		}
	}
	if lines := strings.Count(f.log.String(), "left out"); lines != 1 {
		t.Errorf("%d lines in the log", lines)
	}
	put(good)
	if got := f.srv.storedBackups(nil, false, now.Add(4*brokenLife+time.Second)); len(got) != 0 {
		t.Error("it is read every time")
	}
	if got := f.srv.storedBackups(nil, false, now.Add(6*brokenLife)); len(got) != 1 {
		t.Error("it is not tried again")
	}
}

// The job hands a backup over one file after the other. That changes neither their
// size nor their time.
func TestFilesThatStillBelongToRoot(t *testing.T) {
	if runtime.GOOS != "linux" || os.Geteuid() == 0 {
		t.Skip("needs Linux and a user who cannot read everything")
	}
	f := newBackupsFixture(t)
	dir := f.add(testSet{id: setA, at: daysAgo(1), databases: map[string]string{"shop": "a", "storefront": "b"}, failed: []string{"shop"}})
	old := f.add(testSet{id: setC, at: daysAgo(9), old: true, databases: map[string]string{"storefront": "c"}})
	f.cat.Rows = append(f.cat.Rows, postgresadmin.CatalogRow{Name: "shop", Owner: "app_shop", AllowConn: true})
	mode := func(path string, mode os.FileMode) {
		t.Helper()
		if err := os.Chmod(path, mode); err != nil {
			t.Fatal(err)
		}
	}
	mode(filepath.Join(old, redisDataFile), 0)
	for _, name := range []string{backupwork.InventoryName, setManifest} {
		mode(filepath.Join(dir, name), 0)
		f.restart()
		for range 3 {
			if got := f.list().Backups; len(got) != 1 {
				t.Fatalf("without %s: %+v", name, got)
			}
		}
		if lines := strings.Count(f.log.String(), name+" cannot be opened"); lines != 1 {
			t.Errorf("%d lines about %s", lines, name)
		}
		mode(filepath.Join(dir, name), 0o600)
		if got := f.list().Backups; len(got) != 2 {
			t.Fatalf("%s is there again: %+v", name, got)
		}
	}

	dump := filepath.Join(dir, "postgres-0001.dump")
	mode(dump, 0)
	f.restart()
	item := f.item(setA)
	if item.FileBytes != nil || item.Databases[0].Restore != backupwork.FailedDamaged || item.Databases[1].Restore != "" {
		t.Errorf("%+v", item)
	}
	f.refused(f.post("/restore", restoreFields(setA, "database", "shop", "beside")), http.StatusConflict, CodeConflict, "backup_damaged")
	f.refused(f.post("/restore", restoreFields(setC, "redis", "", "replace")), http.StatusConflict, CodeConflict, "backup_damaged")
	f.refused(f.askDownload(setA), http.StatusServiceUnavailable, CodeDependencyUnavailable, "")
	if got := f.audited(); len(got) != 0 {
		t.Errorf("the password was asked for nothing: %q", got)
	}
	mode(dump, 0o600)
	if item := f.item(setA); item.FileBytes == nil || item.Databases[0].Restore != "" {
		t.Errorf("%+v", item)
	}
	if rec := f.askDownload(setA); rec.Code != http.StatusOK {
		t.Error(rec.Body)
	}
}

func TestABrokenBackupIsLeftOutAndReadOnce(t *testing.T) {
	f := newBackupsFixture(t)
	good := f.add(testSet{id: setA, at: daysAgo(1)})
	broken := f.add(testSet{id: setB, at: daysAgo(2)})
	f.write(filepath.Join(broken, setManifest), `{"schema_version":1,"password":"x"}`)
	strange := f.add(testSet{id: setC, at: daysAgo(3)})
	f.write(filepath.Join(strange, backupwork.InventoryName), `{"kind":"redgres.inventory","version":9}`)
	f.add(testSet{id: setD, at: daysAgo(3), change: func(in *backupwork.Inventory) { in.Databases[0].File = "postgres-9999.dump" }})
	if err := os.Mkdir(filepath.Join(f.catalog, setsFolder, "notes"), 0o700); err != nil {
		t.Fatal(err)
	}
	if body := f.list(); len(body.Backups) != 1 || body.Backups[0].ID != setA {
		t.Fatalf("%+v", body.Backups)
	}
	first := f.srv.backups.sets.folder[good].backup
	before := strings.Count(f.log.String(), "left out")
	f.list()
	if again := f.srv.backups.sets.folder[good].backup; again != first {
		t.Error("the same backup was read again")
	}
	if again := strings.Count(f.log.String(), "left out"); before != 3 || again != before {
		t.Errorf("%d lines in the log, then %d", before, again)
	}
	f.add(testSet{id: setB, at: daysAgo(2)})
	f.add(testSet{id: setA, at: daysAgo(1), failed: []string{"storefront"}})
	if body := f.list(); len(body.Backups) != 2 || body.Backups[0].Test != testFailed {
		t.Fatalf("after a change: %+v", body.Backups)
	}
}

func TestTheBackupThatIsBeingTestedIsInTheList(t *testing.T) {
	f := newBackupsFixture(t)
	// A folder of root cannot be opened. One without a manifest is as unreadable.
	folder := filepath.Join(f.catalog, setsFolder, setB)
	if err := os.Mkdir(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS == "linux" {
		if err := os.Chmod(folder, 0); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(folder, 0o700) })
	}
	f.runs[backupUnit].Store(true)
	f.say(f.srv.backups.host.backupRun, backupwork.BackupRun{ID: runA, By: backupwork.ByTimer, StartedAt: time.Now().Add(-time.Minute), Step: backupwork.StepTesting, Done: 3, Total: 12, Backup: setB, BootID: thisBoot})
	body := f.list()
	if len(body.Backups) != 1 || body.Backups[0].ID != setB || body.Backups[0].Test != testRunning || body.Backups[0].FileBytes != nil || body.Backups[0].NewestGood {
		t.Fatalf("%+v", body.Backups)
	}
	if b := body.Backup; !b.Running || b.Step != backupwork.StepTesting || b.Done != 3 || b.Total != 12 || b.EndedAt != nil {
		t.Fatalf("%+v", b)
	}
	f.refused(f.post("/"+setB+"/download", `"file_password":"`+filePassword+`"`), http.StatusNotFound, CodeNotFound, "")
	f.runs[backupUnit].Store(false)
	body = f.list()
	if len(body.Backups) != 0 || body.Backup.Running || body.Backup.Failed != backupwork.FailedInterrupted || body.Backup.EndedAt == nil {
		t.Fatalf("after the job is gone: %+v %+v", body.Backups, body.Backup)
	}
}

func TestBackupRunAsksTheJobAndRecordsItsEnd(t *testing.T) {
	f := newBackupsFixture(t)
	defer f.watch()()
	host := f.srv.backups.host
	f.refused(f.call(http.MethodPost, backupsPath+"/run", `{"now":true}`), http.StatusBadRequest, CodeValidationError, "")
	rec := f.call(http.MethodPost, backupsPath+"/run", "{}")
	request, _, err := readCareFile[backupwork.BackupRequest](host.backupRequest, 1<<10)
	if rec.Code != http.StatusAccepted || err != nil || request.Validate() != nil || !strings.Contains(rec.Body.String(), request.ID) {
		t.Fatalf("%d %s, %+v %v", rec.Code, rec.Body, request, err)
	}
	if b := f.list().Backup; !b.Waiting || b.Running || b.By != backupwork.ByOwner || b.ID != request.ID {
		t.Fatalf("%+v", b)
	}
	f.refused(f.call(http.MethodPost, backupsPath+"/run", "{}"), http.StatusConflict, CodeOperationInProgress, "")

	// The job takes it.
	f.runs[backupUnit].Store(true)
	run := backupwork.BackupRun{ID: request.ID, By: backupwork.ByOwner, StartedAt: time.Now(), Step: backupwork.StepDatabases, Total: 2, BootID: thisBoot}
	f.say(host.backupRun, run)
	if err := os.Remove(host.backupRequest); err != nil {
		t.Fatal(err)
	}
	if b := f.list().Backup; !b.Running || b.Waiting || b.Step != backupwork.StepDatabases {
		t.Fatalf("%+v", b)
	}
	ended, pause := time.Now(), time.Now().Add(backupwork.BackupPause)
	run.EndedAt, run.PauseUntil, run.Backup, run.Step = &ended, &pause, setA, ""
	f.say(host.backupRun, run)
	f.runs[backupUnit].Store(false)
	f.waitForAudit("admin backup.run [server] started {}", `admin backup.run [server] success {"backup":"`+setA+`"}`)
	got := f.refused(f.call(http.MethodPost, backupsPath+"/run", "{}"), http.StatusConflict, CodeConflict, "")
	if wait := got.Fields["wait_seconds"]; wait != "600" && wait != "599" {
		t.Fatalf("wait_seconds = %q", wait)
	}
}

func TestABackupRequestThatNobodyTakesIsWithdrawn(t *testing.T) {
	f := newBackupsFixture(t)
	f.srv.backups.times.start = 50 * time.Millisecond
	defer f.watch()()
	if rec := f.call(http.MethodPost, backupsPath+"/run", "{}"); rec.Code != http.StatusAccepted {
		t.Fatal(rec.Body)
	}
	f.waitForAudit("admin backup.run [server] started {}", `admin backup.run [server] failure {"failed":"not_started"}`)
	f.gone(f.srv.backups.host.backupRequest)
	if b := f.list().Backup; b.Failed != backupwork.FailedNotStarted || b.EndedAt == nil || b.Waiting {
		t.Fatalf("%+v", b)
	}
}

// The clock of a server goes back a little when it is corrected.
func TestACorrectedClockGivesNoRequestUp(t *testing.T) {
	f := newBackupsFixture(t)
	if rec := f.call(http.MethodPost, backupsPath+"/run", "{}"); rec.Code != http.StatusAccepted {
		t.Fatal(rec.Body)
	}
	settle := func(back time.Duration) jobView {
		t.Helper()
		f.srv.backups.mu.Lock()
		defer f.srv.backups.mu.Unlock()
		run, _, err := f.srv.settleJobs(time.Now().Add(-back))
		if err != nil {
			t.Fatal(err)
		}
		return run
	}
	if run := settle(4 * time.Second); !run.asked.waiting {
		t.Fatalf("%+v", run.asked)
	}
	// Set back by more, it says nothing about the time that a request waits.
	if run := settle(time.Hour); run.asked.waiting || run.asked.failed != backupwork.FailedNotStarted {
		t.Fatalf("%+v", run.asked)
	}
}

func TestStopNamesTheRunForTheJob(t *testing.T) {
	f := newBackupsFixture(t)
	host := f.srv.backups.host
	stop := func(id string) *httptest.ResponseRecorder {
		return f.call(http.MethodPost, backupsPath+"/stop", `{"id":"`+id+`"}`)
	}
	f.refused(stop("nothing"), http.StatusBadRequest, CodeValidationError, "")
	f.refused(stop(runA), http.StatusConflict, CodeConflict, "")
	f.runs[backupUnit].Store(true)
	f.say(host.backupRun, backupwork.BackupRun{ID: runA, StartedAt: time.Now(), BootID: thisBoot})
	f.refused(stop(setA), http.StatusConflict, CodeConflict, "")
	if rec := stop(runA); rec.Code != http.StatusAccepted {
		t.Fatal(rec.Body)
	}
	if raw, err := os.ReadFile(host.stop); err != nil || string(raw) != runA {
		t.Fatalf("%q %v", raw, err)
	}
	f.runs[backupUnit].Store(false)
	f.runs[restoreUnit].Store(true)
	run := backupwork.RestoreRun{Request: backupwork.Request{ID: setB, At: time.Now(), Action: backupwork.Restore, What: backupwork.WhatRedis}, StartedAt: time.Now(), Step: backupwork.StepExchanging, BootID: thisBoot}
	f.say(host.restoreRun, run)
	f.refused(stop(setB), http.StatusConflict, CodeConflict, "")
	run.CanStop = true
	f.say(host.restoreRun, run)
	if rec := stop(setB); rec.Code != http.StatusAccepted {
		t.Fatal(rec.Body)
	}
	f.waitForAudit("admin backup.stop [backup] success {}", "admin backup.stop [restore] success {}")
}

func restoreFields(backup, what, database, way string) string {
	return fmt.Sprintf(`"backup_id":"%s","what":"%s","database":"%s","way":"%s"`, backup, what, database, way)
}

func TestRestoreAsksTheJobAndTellsHowItWent(t *testing.T) {
	f := newBackupsFixture(t)
	defer f.watch()()
	at := daysAgo(1)
	f.add(testSet{id: setA, at: at})
	host := f.srv.backups.host
	// It waits for a backup by itself.
	f.runs[backupUnit].Store(true)
	f.say(host.backupRun, backupwork.BackupRun{ID: runA, StartedAt: time.Now(), BootID: thisBoot})
	fields := restoreFields(setA, "database", "storefront", "replace")

	wrong := f.call(http.MethodPost, backupsPath+"/restore", "{"+fields+`,"owner_password":"no"}`)
	f.refused(wrong, http.StatusForbidden, CodeReauthRequired, "")
	f.gone(host.restoreRequest)

	rec := f.post("/restore", fields)
	request, _, err := readCareFile[backupwork.Request](host.restoreRequest, 1<<10)
	if rec.Code != http.StatusAccepted || err != nil || request.Validate() != nil {
		t.Fatalf("%d %s, %+v %v", rec.Code, rec.Body, request, err)
	}
	if request.Backup != setA || request.Opened || request.Database != "storefront" || request.Way != backupwork.Replace || !strings.Contains(rec.Body.String(), request.ID) {
		t.Fatalf("%+v", request)
	}
	if r := f.list().Restore; !r.Waiting || r.Action != "restore" || r.Database != "storefront" || r.BackupID != setA || r.Way != backupwork.Replace || r.LeftOut == nil || r.Databases == nil {
		t.Fatalf("%+v", r)
	}
	f.refused(f.post("/restore", fields), http.StatusConflict, CodeOperationInProgress, "")
	f.refused(f.post("/kept/"+keptA+"/exchange", ""), http.StatusConflict, CodeOperationInProgress, "")
	f.refused(f.post("/"+setA+"/delete", ""), http.StatusConflict, CodeOperationInProgress, "")
	f.refused(f.call(http.MethodPost, backupsPath+"/run", "{}"), http.StatusConflict, CodeOperationInProgress, "")

	f.runs[restoreUnit].Store(true)
	run := backupwork.RestoreRun{Request: *request, StartedAt: time.Now(), Step: backupwork.StepRestoring, CanStop: true, BackupAt: at, BootID: thisBoot}
	f.say(host.restoreRun, run)
	if err := os.Remove(host.restoreRequest); err != nil {
		t.Fatal(err)
	}
	if r := f.list().Restore; !r.Running || r.Step != backupwork.StepRestoring || !r.CanStop || r.BackupAt == nil || !r.BackupAt.Equal(at) {
		t.Fatalf("%+v", r)
	}
	ended := time.Now()
	run.EndedAt, run.CanStop, run.Name, run.Kept = &ended, false, "storefront", "storefront_before_20261225"
	run.LeftOut, run.LeftCount = []backupwork.Left{{Kind: "EVENT TRIGGER", Name: "audit_ddl"}}, 1
	f.say(host.restoreRun, run)
	f.runs[restoreUnit].Store(false)
	meta := `"backup":"` + setA + `",`
	made := `"made_at":"` + at.Format(time.RFC3339) + `"`
	f.waitForAudit(
		"admin backup.restore [storefront] failure {"+meta+made+`,"way":"replace"}`,
		"admin backup.restore [storefront] started {"+meta+made+`,"way":"replace"}`,
		"admin backup.restore [storefront] success {"+meta+`"kept":"storefront_before_20261225",`+made+`,"name":"storefront","way":"replace"}`)
	if r := f.list().Restore; r.Running || r.Failed != "" || r.KeptName != "storefront_before_20261225" || r.LeftCount != 1 || r.LeftOut[0].Name != "audit_ddl" || r.Step != "" {
		t.Fatalf("%+v", r)
	}
	f.noSecrets(ownerPassword)
}

func TestARestoreNamesAllMissingExtensions(t *testing.T) {
	f := newBackupsFixture(t)
	ended := time.Now().UTC()
	run := backupwork.RestoreRun{Request: backupwork.Request{ID: runA, Action: backupwork.Restore, Backup: setA, What: backupwork.WhatDatabase, Database: "maps", Way: backupwork.Beside},
		StartedAt: ended.Add(-time.Minute), EndedAt: &ended, Failed: backupwork.FailedExtension, Detail: "vector", MissingExtensions: []string{"vector", "postgis"}, BootID: thisBoot}
	f.say(f.srv.backups.host.restoreRun, run)
	if r := f.list().Restore; r.Failed != backupwork.FailedExtension || r.Detail != "vector" || !slices.Equal(r.Missing, []string{"vector", "postgis"}) {
		t.Fatalf("%+v", r)
	}
	run.MissingExtensions = nil // from 1.6.0
	f.say(f.srv.backups.host.restoreRun, run)
	if r := f.list().Restore; !slices.Equal(r.Missing, []string{"vector"}) {
		t.Fatalf("%+v", r)
	}
	run.Failed, run.Detail = backupwork.FailedRefused, "TABLE x"
	f.say(f.srv.backups.host.restoreRun, run)
	if body := f.call(http.MethodGet, backupsPath, "").Body.String(); !strings.Contains(body, `"detail":"TABLE x","missing_extensions":[]`) {
		t.Fatal(body)
	}
}

func TestHowEverythingCameHereOutlivesTheNextRestore(t *testing.T) {
	f := newBackupsFixture(t)
	if f.list().Moved != nil {
		t.Fatal("nothing came here")
	}
	came := time.Now().UTC().Add(-2 * time.Hour).Truncate(time.Second)
	f.say(f.srv.backups.host.moved, backupwork.Moved{Backup: setC, BackupAt: came.Add(-time.Hour), EndedAt: came, FilesUntil: came.Add(backupwork.EverythingLife),
		Databases: []backupwork.Outcome{{Name: "billing", NewPassword: true}, {Name: "crm", Failed: backupwork.FailedExtension, Detail: strings.Repeat("v", 300)}, {Name: "storefront", Failed: backupwork.FailedExtension, Detail: "vector", NewPassword: true},
			{Name: "maps", Failed: backupwork.FailedExtension, Detail: "vector", MissingExtensions: []string{"vector", "postgis", strings.Repeat("v", 300)}}},
		Parts:   []backupwork.Outcome{{Name: "account", Failed: backupwork.FailedNotAllowed, Detail: "bob"}},
		LeftOut: []backupwork.Left{{Kind: "EVENT TRIGGER", Name: "audit_ddl", Database: "billing"}}, LeftCount: 51})
	ended := time.Now().UTC()
	f.say(f.srv.backups.host.restoreRun, backupwork.RestoreRun{Request: backupwork.Request{ID: runA, Action: backupwork.Restore, Backup: setC, What: backupwork.WhatEverything},
		StartedAt: ended.Add(-time.Minute), EndedAt: &ended, Failed: backupwork.FailedNoSpace, BootID: thisBoot})
	moved := f.list().Moved
	if moved == nil || moved.BackupID != setC || !moved.EndedAt.Equal(came) || !moved.BackupAt.Equal(came.Add(-time.Hour)) || !moved.FilesUntil.Equal(came.Add(24*time.Hour)) || moved.LeftCount != 51 || len(moved.LeftOut) != 1 {
		t.Fatalf("%+v", moved)
	}
	// The record of crm is one of 1.6.0, which named the first one only.
	want := []restoredDatabase{{Name: "billing", Missing: []string{}, NewPassword: true},
		{Name: "crm", Failed: backupwork.FailedExtension, Detail: strings.Repeat("v", 200), Missing: []string{strings.Repeat("v", 200)}},
		{Name: "storefront", Missing: []string{}, NewPassword: true}, // it is here by now
		{Name: "maps", Failed: backupwork.FailedExtension, Detail: "vector", Missing: []string{"vector", "postgis", strings.Repeat("v", 200)}}}
	if !reflect.DeepEqual(moved.Databases, want) || !slices.Equal(moved.Parts, []partBody{{"account", backupwork.FailedNotAllowed, "bob"}}) {
		t.Fatalf("%+v", moved)
	}
	// Every server has a database postgres. That it is here does not say that the tables of
	// the old one are.
	f.say(f.srv.backups.host.moved, backupwork.Moved{Backup: setC, EndedAt: came, Databases: []backupwork.Outcome{{Name: "postgres", Failed: backupwork.FailedOutside}, {Name: "storefront", Failed: backupwork.FailedOutside}}})
	if moved := f.list().Moved; moved.Databases[0].Failed != backupwork.FailedOutside || moved.Databases[1].Failed != "" || moved.Parts == nil {
		t.Fatalf("%+v", moved)
	}
	// A foreign file can name as many as one can hold, and as many without a dump.
	long := backupwork.Moved{Backup: setC, EndedAt: came}
	for i := range 2 * backupwork.MaxFiles {
		long.Databases = append(long.Databases, backupwork.Outcome{Name: fmt.Sprintf("%s%05d", strings.Repeat("<", backupwork.MaxName-5), i), Failed: backupwork.FailedMissing, Detail: strings.Repeat("<", backupwork.MaxName)})
	}
	f.say(f.srv.backups.host.moved, long)
	if moved := f.list().Moved; moved == nil || len(moved.Databases) != len(long.Databases) {
		t.Errorf("a long list is not shown: %s", f.log.String())
	}
	f.write(f.srv.backups.host.moved, "{")
	if f.list().Moved != nil || !strings.Contains(f.log.String(), "moved") {
		t.Fatal("a broken record")
	}
}

func TestRestoreRefusesWhatCannotWork(t *testing.T) {
	f := newBackupsFixture(t)
	f.add(testSet{id: setA, at: daysAgo(1), databases: map[string]string{"storefront": "a", "shop_old": "b", "by_hand": "c"}})
	f.add(testSet{id: setC, at: daysAgo(9), old: true, databases: map[string]string{"older": "y", "storefront": "z"}})
	for name, tc := range map[string]struct {
		fields, reason string
	}{
		"an unknown backup":                    {restoreFields(setD, "database", "storefront", "beside"), "backup_missing"},
		"a database that is not in it":         {restoreFields(setA, "database", "metrics", "back"), "backup_missing"},
		"back, and it is there":                {restoreFields(setA, "database", "storefront", "back"), "name_taken"},
		"in place of one that is gone":         {restoreFields(setA, "database", "shop_old", "replace"), "database_missing"},
		"beside one that is gone":              {restoreFields(setA, "database", "shop_old", "beside"), "database_missing"},
		"one that Redgres does not manage":     {restoreFields(setA, "database", "by_hand", "beside"), "not_allowed"},
		"a database of the server":             {restoreFields(setA, "database", "postgres", "beside"), "not_allowed"},
		"back from a backup without inventory": {restoreFields(setC, "database", "older", "back"), oldBackup},
	} {
		if got := errorOf(t, f.post("/restore", tc.fields)); got.Code != CodeConflict || got.Fields["reason"] != tc.reason || got.Message == "" {
			t.Errorf("%s: %+v, want %s", name, got, tc.reason)
		}
	}
	// What the list says about a database is what a restore of it is refused with.
	var said []string
	for _, item := range f.list().Backups {
		for _, db := range item.Databases {
			if db.Restore != "" {
				way := "beside"
				if db.Restore == oldBackup {
					way = "back"
				}
				said = append(said, db.Restore)
				f.refused(f.post("/restore", restoreFields(item.ID, "database", db.Name, way)), http.StatusConflict, CodeConflict, db.Restore)
			}
		}
	}
	if !slices.Equal(said, []string{notOnThisServer, oldBackup}) {
		t.Errorf("the list says %q", said)
	}
	for field, fields := range map[string]string{
		"backup_id": restoreFields("x", "database", "storefront", "beside"),
		"what":      restoreFields(setA, "everything", "", "replace"),
		"database":  restoreFields(setA, "redis", "storefront", "replace"),
		"way":       restoreFields(setA, "redis", "", "beside"),
	} {
		if got := errorOf(t, f.post("/restore", fields)); got.Code != CodeValidationError || got.Fields[field] != "invalid" {
			t.Errorf("%s: %+v", field, got)
		}
	}
	f.threeKept()
	f.refused(f.post("/restore", restoreFields(setA, "database", "storefront", "beside")), http.StatusConflict, CodeConflict, "too_many_kept")
	f.cat.VersionNum = 180006
	f.refused(f.post("/restore", restoreFields(setA, "database", "storefront", "beside")), http.StatusConflict, CodeConflict, "postgres_too_old")
	f.cat.VersionNum = 170012
	f.refused(f.post("/restore", restoreFields(setA, "database", "storefront", "beside")), http.StatusConflict, CodeConflict, "postgres_differs")
	f.cat.Err = errors.New("gone")
	f.refused(f.post("/restore", restoreFields(setA, "database", "storefront", "beside")), http.StatusConflict, CodeConflict, "postgres_unavailable")
	f.gone(f.srv.backups.host.restoreRequest)
	// Redis does not need PostgreSQL, and has three of its own.
	var kept []backupwork.Kept
	for i := range backupwork.MaxKept {
		kept = append(kept, backupwork.Kept{ID: fmt.Sprintf("%032x", i+1), What: backupwork.WhatRedis, State: backupwork.Before, Name: keptRedisName, MadeAt: daysAgo(1)})
	}
	f.say(f.srv.backups.host.kept, backupwork.KeptList{Kept: kept})
	f.refused(f.post("/restore", restoreFields(setA, "redis", "", "replace")), http.StatusConflict, CodeConflict, "too_many_kept")
	f.say(f.srv.backups.host.kept, backupwork.KeptList{Kept: kept[1:]})
	if rec := f.post("/restore", restoreFields(setA, "redis", "", "replace")); rec.Code != http.StatusAccepted {
		t.Fatal(rec.Body)
	}
}

func TestARestoreWithoutAJobGetsTimeToCleanUp(t *testing.T) {
	f := newBackupsFixture(t)
	f.srv.backups.times.again = 200 * time.Millisecond
	f.say(f.srv.backups.host.restoreRun, backupwork.RestoreRun{Request: backupwork.Request{ID: setB, Action: backupwork.Restore, What: backupwork.WhatRedis}, StartedAt: time.Now().Add(-time.Hour), BootID: oldBoot})
	if r := f.list().Restore; !r.Running {
		t.Fatalf("given up at once: %+v", r)
	}
	time.Sleep(300 * time.Millisecond)
	if r := f.list().Restore; r.Running || r.Failed != backupwork.FailedInterrupted {
		t.Fatalf("%+v", r)
	}
	f.runs[restoreUnit].Store(true)
	if r := f.list().Restore; !r.Running {
		t.Fatalf("the job is there again: %+v", r)
	}
}

func TestKeptOnesChangePlacesOrAreDeleted(t *testing.T) {
	f := newBackupsFixture(t)
	defer f.watch()()
	host := f.srv.backups.host
	at := daysAgo(1)
	redis, copied := "0000000000000000000000000000000b", "0000000000000000000000000000000c"
	f.say(host.kept, backupwork.KeptList{Kept: []backupwork.Kept{
		{ID: keptA, What: backupwork.WhatDatabase, State: backupwork.Before, Name: "storefront_before_20261225", Of: "storefront", StateAt: at, MadeAt: at},
		{ID: redis, What: backupwork.WhatRedis, State: backupwork.Before, StateAt: at, MadeAt: at, Keys: 9},
		{ID: copied, What: backupwork.WhatRedis, State: backupwork.Copy, StateAt: at, MadeAt: at, Keys: 12},
	}})
	f.refused(f.post("/kept/nothing/exchange", ""), http.StatusNotFound, CodeNotFound, "")
	f.refused(f.post("/kept/"+setA+"/exchange", ""), http.StatusConflict, CodeConflict, "kept_missing")
	got := f.refused(f.post("/kept/"+keptA+"/delete", `"name_confirmation":"storefront"`), http.StatusBadRequest, CodeValidationError, "")
	if got.Fields["name_confirmation"] != "invalid" {
		t.Fatalf("%+v", got)
	}
	f.gone(host.restoreRequest)
	about := func(action string, what backupwork.What, database, keptName string, state backupwork.State) {
		t.Helper()
		if r := f.list().Restore; r.Action != action || r.What != what || r.Database != database || r.KeptName != keptName || r.KeptState != string(state) {
			t.Fatalf("%+v", r)
		}
	}
	if rec := f.post("/kept/"+keptA+"/exchange", ""); rec.Code != http.StatusAccepted {
		t.Fatal(rec.Body)
	}
	about("exchange", backupwork.WhatDatabase, "storefront", "", backupwork.Before)
	take := func(action backupwork.Action, kept string) {
		t.Helper()
		request, _, err := readCareFile[backupwork.Request](host.restoreRequest, 1<<10)
		if err != nil || request.Validate() != nil || request.Action != action || request.Kept != kept {
			t.Fatalf("%+v %v", request, err)
		}
		ended := time.Now()
		f.say(host.restoreRun, backupwork.RestoreRun{Request: *request, StartedAt: ended, EndedAt: &ended, Failed: backupwork.FailedInUse, BootID: thisBoot})
		if err := os.Remove(host.restoreRequest); err != nil {
			t.Fatal(err)
		}
	}
	take(backupwork.Exchange, keptA)
	if r := f.list().Restore; r.Action != "exchange" || r.KeptID != keptA || r.Failed != "in_use" {
		t.Fatalf("%+v", r)
	}
	about("exchange", backupwork.WhatDatabase, "storefront", "", backupwork.Before)
	if rec := f.post("/kept/"+redis+"/delete", `"name_confirmation":"redis"`); rec.Code != http.StatusAccepted {
		t.Fatal(rec.Body)
	}
	about("delete", backupwork.WhatRedis, "", "redis", backupwork.Before)
	take(backupwork.Forget, redis)
	about("delete", backupwork.WhatRedis, "", "redis", backupwork.Before)
	if rec := f.post("/kept/"+keptA+"/delete", `"name_confirmation":"storefront_before_20261225"`); rec.Code != http.StatusAccepted {
		t.Fatal(rec.Body)
	}
	take(backupwork.Forget, keptA)
	about("delete", backupwork.WhatDatabase, "storefront", "storefront_before_20261225", backupwork.Before)
	// Which of the two states of Redis came back is known only from the request.
	if rec := f.post("/kept/"+copied+"/exchange", ""); rec.Code != http.StatusAccepted {
		t.Fatal(rec.Body)
	}
	take(backupwork.Exchange, copied)
	about("exchange", backupwork.WhatRedis, "", "", backupwork.Copy)
	made, before := `"made_at":"`+at.Format(time.RFC3339)+`"`, `"state":"before"}`
	f.waitForAudit(
		"admin backup.exchange [storefront_before_20261225] started {"+made+`,"of":"storefront",`+before,
		`admin backup.exchange [storefront_before_20261225] failure {"failed":"in_use",`+made+`,"of":"storefront",`+before,
		"admin backup.kept.delete [redis] started {"+made+","+before,
		`admin backup.kept.delete [redis] failure {"failed":"in_use",`+made+","+before,
		"admin backup.kept.delete [storefront_before_20261225] started {"+made+`,"of":"storefront",`+before,
		`admin backup.kept.delete [storefront_before_20261225] failure {"failed":"in_use",`+made+`,"of":"storefront",`+before,
		"admin backup.exchange [redis] started {"+made+`,"state":"copy"}`,
		`admin backup.exchange [redis] failure {"failed":"in_use",`+made+`,"state":"copy"}`)
}

// The request has only a number, and the kept one is gone from the list when it is over.
func TestARestartOfTheConsoleForgetsNotWhatWasUndone(t *testing.T) {
	f := newBackupsFixture(t)
	host, at := f.srv.backups.host, daysAgo(1)
	f.say(host.kept, backupwork.KeptList{Kept: []backupwork.Kept{
		{ID: keptA, What: backupwork.WhatDatabase, State: backupwork.Before, Name: "storefront_before_20261225", Of: "storefront", StateAt: at, MadeAt: at},
	}})
	if rec := f.post("/kept/"+keptA+"/exchange", ""); rec.Code != http.StatusAccepted {
		t.Fatal(rec.Body)
	}
	request, _, err := readCareFile[backupwork.Request](host.restoreRequest, 1<<10)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(host.restoreRequest); err != nil {
		t.Fatal(err)
	}
	ended := time.Now()
	f.say(host.kept, backupwork.KeptList{})
	f.say(host.restoreRun, backupwork.RestoreRun{Request: *request, StartedAt: ended, EndedAt: &ended, Name: "storefront", Kept: "storefront_from_20261224", BootID: thisBoot})
	f.restart()
	if r := f.list().Restore; r.Running || r.What != backupwork.WhatDatabase || r.Database != "storefront" || r.KeptName != "storefront_from_20261224" || r.KeptState != "before" {
		t.Fatalf("%+v", r)
	}
	// A run that this console did not ask for, because its own state is another one.
	f, request.ID = newBackupsFixture(t), runA
	f.say(f.srv.backups.host.restoreRun, backupwork.RestoreRun{Request: *request, StartedAt: ended, EndedAt: &ended, Kept: "redis", BootID: thisBoot})
	if r := f.list().Restore; r.ID != runA || r.What != backupwork.WhatRedis || r.Database != "" || r.KeptState != "" {
		t.Fatalf("%+v", r)
	}
}

// A database from a file can be called like an address with a password in it. The audit
// log refuses such a text, and a request without an end would stop all others.
func TestNoNameOfADatabaseStopsTheNextRequest(t *testing.T) {
	const name = "redis://shop"
	f := newBackupsFixture(t)
	host, at := f.srv.backups.host, daysAgo(1)
	f.add(testSet{id: setA, at: at, databases: map[string]string{name: "a"}})
	f.say(host.kept, backupwork.KeptList{Kept: []backupwork.Kept{
		{ID: keptA, What: backupwork.WhatDatabase, State: backupwork.Copy, Name: name + "_from_20261225", Of: name, StateAt: at, MadeAt: at},
	}})
	var want []string
	made := `"made_at":"` + at.Format(time.RFC3339) + `"`
	for _, one := range []struct{ path, fields, says string }{
		{"/restore", restoreFields(setA, "database", name, "back"), "backup.restore [" + name + `] %s {"backup":"` + setA + `",` + made + `,"way":"back"}`},
		{"/kept/" + keptA + "/exchange", "", "backup.exchange [" + name + "_from_20261225] %s {" + made + `,"state":"copy"}`},
		{"/kept/" + keptA + "/delete", `"name_confirmation":"` + name + `_from_20261225"`, "backup.kept.delete [" + name + "_from_20261225] %s {" + made + `,"state":"copy"}`},
	} {
		if rec := f.post(one.path, one.fields); rec.Code != http.StatusAccepted {
			t.Fatalf("%s: %d %s", one.path, rec.Code, rec.Body)
		}
		request, _, err := readCareFile[backupwork.Request](host.restoreRequest, 1<<10)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.Remove(host.restoreRequest); err != nil {
			t.Fatal(err)
		}
		ended := time.Now()
		f.say(host.restoreRun, backupwork.RestoreRun{Request: *request, StartedAt: ended, EndedAt: &ended, Name: name, Kept: name + "_before_20261225", Failed: "postgres://" + name, BootID: thisBoot})
		want = append(want, "admin "+fmt.Sprintf(one.says, "started"), "admin "+fmt.Sprintf(one.says, "failure"))
	}
	if rec := f.call(http.MethodPost, backupsPath+"/run", `{}`); rec.Code != http.StatusAccepted {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	if got := f.audited(); !slices.Equal(got, append(want, "admin backup.run [server] started {}")) {
		t.Fatalf("audit = %q", got)
	}
}

func TestDeleteABackup(t *testing.T) {
	f := newBackupsFixture(t)
	newest := f.add(testSet{id: setA, at: daysAgo(1)})
	bad := f.add(testSet{id: setB, at: daysAgo(0), broken: true})
	last := f.add(testSet{id: setC, at: daysAgo(3), databases: map[string]string{"shop_old": "x", "storefront": "y"}})
	outside := filepath.Join(f.TempDir(), "outside")
	f.write(outside, "keep")

	f.refused(f.post("/"+setD+"/delete", ""), http.StatusNotFound, CodeNotFound, "")
	f.refused(f.post("/..%2f..%2fetc/delete", ""), http.StatusNotFound, CodeNotFound, "")
	f.refused(f.post("/"+setA+"/delete", ""), http.StatusConflict, CodeConflict, "newest_good")
	f.refused(f.post("/"+setC+"/delete", ""), http.StatusConflict, CodeConflict, "changed")
	f.refused(f.post("/"+setC+"/delete", `"last_of":["storefront"]`), http.StatusConflict, CodeConflict, "changed")
	wrong := f.call(http.MethodPost, backupsPath+"/"+setB+"/delete", `{"owner_password":"no"}`)
	f.refused(wrong, http.StatusForbidden, CodeReauthRequired, "")
	f.cat.Err = errors.New("gone")
	f.refused(f.post("/"+setC+"/delete", ""), http.StatusServiceUnavailable, CodeDependencyUnavailable, "")
	f.cat.Err = nil
	f.runs[backupUnit].Store(true)
	f.say(f.srv.backups.host.backupRun, backupwork.BackupRun{ID: runA, StartedAt: time.Now(), BootID: thisBoot})
	f.refused(f.post("/"+setB+"/delete", ""), http.StatusConflict, CodeOperationInProgress, "")
	f.runs[backupUnit].Store(false)
	time.Sleep(10 * time.Millisecond)

	for _, dir := range []string{newest, bad, last} {
		if _, err := os.Stat(filepath.Join(dir, setManifest)); err != nil {
			t.Fatal(err)
		}
	}
	if rec := f.post("/"+setB+"/delete", ""); rec.Code != http.StatusOK {
		t.Fatal(rec.Body)
	}
	if rec := f.post("/"+setC+"/delete", `"last_of":["shop_old"]`); rec.Code != http.StatusOK {
		t.Fatal(rec.Body)
	}
	entries, err := os.ReadDir(filepath.Join(f.catalog, setsFolder))
	if err != nil || len(entries) != 1 || entries[0].Name() != setA {
		t.Fatalf("%v %v", entries, err)
	}
	if body := f.list(); len(body.Backups) != 1 || len(body.Deleted) != 0 {
		t.Fatalf("%+v", body)
	}
	got := f.audited()
	if len(got) != 3 || !strings.Contains(got[1], `success {"backup":"`+setB+`","last_of":0}`) || !strings.Contains(got[2], `success {"backup":"`+setC+`","last_of":1}`) {
		t.Fatalf("%q", got)
	}
}

// The timer does not ask the console, and checking the password takes a moment.
func TestABackupStaysWhenAJobBeginsDuringThePassword(t *testing.T) {
	f := newBackupsFixture(t)
	f.add(testSet{id: setA, at: daysAgo(1)})
	dir := f.add(testSet{id: setB, at: daysAgo(2)})
	f.say(f.srv.backups.host.backupRun, backupwork.BackupRun{ID: runA, StartedAt: time.Now().Add(-time.Minute), BootID: thisBoot})
	looks := 0
	f.srv.backups.host.job = func(unit string) (bool, bool) {
		if unit != backupUnit {
			return false, true
		}
		looks++
		return looks > 1, true
	}
	f.refused(f.post("/"+setB+"/delete", ""), http.StatusConflict, CodeOperationInProgress, "")
	if _, err := os.Stat(filepath.Join(dir, setManifest)); err != nil || looks != 2 {
		t.Fatalf("looked %d times: %v", looks, err)
	}
}

func TestABackupFromTheFutureIsNotTheNewestGoodOne(t *testing.T) {
	f := newBackupsFixture(t)
	f.add(testSet{id: setA, at: daysAgo(-400)})
	if !f.item(setA).NewestGood {
		t.Error("the only good one can be deleted")
	}
	f.add(testSet{id: setB, at: daysAgo(1)})
	if f.item(setA).NewestGood || !f.item(setB).NewestGood {
		t.Fatal("a clock that was wrong decides what is kept")
	}
	// The page takes the first one that fits, and a file can claim any date.
	if got := f.opened(f.arrived(fileName, newBackupsFixture(t).downloaded(testSet{id: setC, at: daysAgo(-300000)}))); got != nil {
		t.Fatalf("%+v", got)
	}
	if list := f.list().Backups; len(list) != 3 || list[0].ID != setB || list[1].ID != setC {
		t.Fatalf("%+v", list)
	}
}

// An inventory can have 32 MiB, and only the size of each database is shown.
func TestTheListRemembersOnlyWhatItShows(t *testing.T) {
	heap := func() int64 {
		runtime.GC()
		runtime.GC()
		var m runtime.MemStats
		runtime.ReadMemStats(&m)
		return int64(m.HeapAlloc)
	}
	f := newBackupsFixture(t)
	dir := f.add(testSet{id: setA, at: daysAgo(1), change: func(in *backupwork.Inventory) {
		tables := map[string]int64{}
		for n := range 5000 {
			tables[fmt.Sprintf("%0900d", n)] = 1
		}
		in.Databases[0].Tables = tables
	}})
	opened := filepath.Join(f.srv.backups.host.opened, setB)
	if err := os.MkdirAll(opened, 0o700); err != nil {
		t.Fatal(err)
	}
	inventory, err := os.ReadFile(filepath.Join(dir, backupwork.InventoryName))
	if err != nil || len(inventory) < 4<<20 {
		t.Fatalf("%d bytes, %v", len(inventory), err)
	}
	f.write(filepath.Join(opened, backupwork.InventoryName), string(inventory))
	sum := strings.Repeat("0", 64)
	f.say(filepath.Join(opened, backupwork.ContentsName), backupwork.Contents{Kind: backupwork.ContentsKind, Version: 1, Backup: setB, MadeAt: daysAgo(1),
		Files: []backupwork.File{{Name: backupwork.InventoryName, Bytes: 1, SHA256: sum}, {Name: "postgres-0001.dump", Bytes: 1, SHA256: sum, Database: "storefront"}}})
	for what, read := range map[string]func() (*storedBackup, error){
		"one of this server": func() (*storedBackup, error) { return readStoredSet(dir, setA) },
		"one from a file":    func() (*storedBackup, error) { return readOpenedBackup(opened, setB) },
	} {
		before := heap()
		one, err := read()
		if err != nil {
			t.Fatal(err)
		}
		if kept := heap() - before; kept > 1<<20 || *one.databases[0].bytes != 838860800 {
			t.Errorf("%s keeps %d KB, %+v", what, kept>>10, one.databases)
		}
		runtime.KeepAlive(one)
	}
}

func TestBackupActionsNeedSessionAndCSRF(t *testing.T) {
	f := newBackupsFixture(t)
	for _, e := range f.srv.endpoints() {
		if !strings.HasPrefix(e.path, backupsPath) {
			continue
		}
		if e.console != consoleBackups || e.keys || e.public || !slices.Equal(e.capabilities, []string{"platform.settings"}) {
			t.Errorf("%s %s is open", e.method, e.path)
		}
		path := strings.NewReplacer("{id}", setA, "{ticket}", setA).Replace(e.path)
		rec := httptest.NewRecorder()
		f.h.ServeHTTP(rec, authed(e.method, path, "", "", "{}"))
		if rec.Code != http.StatusUnauthorized {
			t.Errorf("%s %s without a session: %d", e.method, e.path, rec.Code)
		}
		if e.method == http.MethodGet {
			continue
		}
		rec = httptest.NewRecorder()
		f.h.ServeHTTP(rec, authed(e.method, path, f.cookie, "", "{}"))
		if rec.Code != http.StatusForbidden || errorOf(t, rec).Code != CodeCSRFInvalid {
			t.Errorf("%s %s without a CSRF token: %d", e.method, e.path, rec.Code)
		}
	}
}
