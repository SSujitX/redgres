package httpapi

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/SSujitX/redgres/internal/backup"
	"github.com/SSujitX/redgres/internal/backupwork"
)

// A backup says what it lacks and what nobody tried, here, in its file, and on the server
// that opens the file (ADR-034).
func TestABackupSaysWhatItLacks(t *testing.T) {
	f := newBackupsFixture(t)
	two := map[string]string{"shop_old": "b", "storefront": "a"}
	f.add(testSet{id: setA, at: daysAgo(1), databases: two, without: []string{backup.PartRedis}})
	f.add(testSet{id: setB, at: daysAgo(2), databases: two, without: []string{backup.PartRecords}, failed: []string{"shop_old"}, change: func(in *backupwork.Inventory) {
		in.Untested = []backup.Gap{{Part: backup.PartDatabase, Name: "shop_old", Reason: backup.UntestedNoRoom}, {Part: backup.PartRedis, Reason: "of 1.7"}}
	}})
	f.add(testSet{id: setC, at: daysAgo(3), databases: two, untested: true, change: func(in *backupwork.Inventory) {
		in.Untested = []backup.Gap{{Part: backup.PartDatabases, Reason: backup.UntestedOnceADay}, {Part: backup.PartRedis, Reason: backup.UntestedOnceADay}}
	}})
	f.add(testSet{id: setD, at: daysAgo(4), without: []string{backup.PartRedis}, change: func(in *backupwork.Inventory) { in.Without = nil }})

	if n := len(f.list().Backups); n != 3 {
		t.Errorf("%d backups: one that lost a part without a word is not whole", n)
	}
	if status := f.call(http.MethodGet, "/api/v1/backup", "").Body.String(); !strings.Contains(status, `"outside":["legacy"]`) {
		t.Errorf("Overview hears nothing of the database that no file has: %s", status)
	}
	for _, null := range []string{`"without":null`, `"untested":null`} {
		if strings.Contains(f.call(http.MethodGet, backupsPath, "").Body.String(), null) {
			t.Error(null)
		}
	}
	for id, want := range map[string]struct {
		without, untested string
		redis             bool
		tests             [3]string // of the backup, shop_old and storefront
		readme            string
	}{
		setA: {"[{redis  redis_unavailable}]", "[]", false, [3]string{testPassed, testPassed, testPassed}, "Without Redis: it did not run or did not answer"},
		setB: {"[{records  redis_unavailable}]", "[{database shop_old no_room}]", true, [3]string{testPassed, testNone, testPassed}, `The database "shop_old": not tested, there was not enough room for the test`},
		setC: {"[]", "[{databases  once_a_day} {redis  once_a_day}]", true, [3]string{testNone, testNone, testNone}, "The databases: not tested, one backup of each day is"},
	} {
		check := func(where string, item backupItem) {
			t.Helper()
			if got := fmt.Sprint(item.Without); got != want.without {
				t.Errorf("%s %s: without %s, want %s", where, id, got, want.without)
			}
			if got := fmt.Sprint(item.Untested); got != want.untested {
				t.Errorf("%s %s: untested %s, want %s", where, id, got, want.untested)
			}
			if got := [3]string{item.Test, item.Databases[0].Test, item.Databases[1].Test}; got != want.tests || (item.Redis != nil) != want.redis {
				t.Errorf("%s %s: %v and Redis %v", where, id, got, item.Redis)
			}
		}
		check("here", f.item(id))
		file := f.call(http.MethodGet, backupsPath+"/download/"+f.ticket(id).Ticket, "").Body.Bytes()
		_, dir := openBackupFile(t, file)
		if readme, err := os.ReadFile(filepath.Join(dir, "README.txt")); err != nil || !strings.Contains(string(readme), want.readme) {
			t.Errorf("the README of %s: %v\n%s", id, err, readme)
		}
		other := newBackupsFixture(t)
		if failed := other.opened(other.arrived(fileName, file)); failed != nil {
			t.Fatalf("%+v", failed)
		}
		check("on another server", other.item(id))
	}
	// There is no Redis in it that could come back.
	f.refused(f.post("/restore", restoreFields(setA, "redis", "", "replace")), http.StatusConflict, CodeConflict, backupwork.FailedMissing)
}

// What has to go is what the owner read, and goes only with the password.
func TestBackupsThatMakeRoom(t *testing.T) {
	f := newBackupsFixture(t)
	ago := func(hours int) time.Time { return time.Now().Add(-time.Duration(hours) * time.Hour) }
	for i, id := range []string{setA, setB, setC, setD} {
		f.add(testSet{id: id, at: ago(i + 1)})
	}
	f.say(f.srv.backups.host.schedule, backupwork.Schedule{Enabled: true, Days: backupwork.WeekDays, Time: "02:30", KeepDays: 1})
	size, ended := f.item(setD).SizeBytes, ago(1)
	needs := func(least, want int64) *backupRoom {
		t.Helper()
		f.say(f.srv.backups.host.backupRun, backupwork.BackupRun{ID: runA, By: backupwork.ByTimer, StartedAt: ended, EndedAt: &ended, Backup: setA, LeastBytes: least, WantBytes: want, BootID: thisBoot})
		return f.list().Room
	}
	f.free.Store(1000)
	for _, tc := range []struct {
		least, want int64
		goes        []string
	}{
		{0, 0, nil}, // nobody knows it yet
		{900, 1000, nil},
		{900, 1001, []string{setD}}, // the oldest first
		{1001, 1000 + size + 1, []string{setD, setC}},
		{1001, 1000 + 9*size, []string{setD}}, // the test does not fit in any case
		{900, 1000 + 9*size, nil},
		{1000 + 9*size, 1000 + 9*size, nil}, // none for nothing
	} {
		if got := needs(tc.least, tc.want); !slices.Equal(got.Goes, tc.goes) || got.LeastBytes != tc.least || got.WantBytes != tc.want {
			t.Errorf("%+v: %+v", tc, got)
		}
	}
	needs(1001, 1000)
	run := func(body string) int { return f.call(http.MethodPost, backupsPath+"/run", body).Code }
	f.refused(f.call(http.MethodPost, backupsPath+"/run", `{"remove":["../x"]}`), http.StatusBadRequest, CodeValidationError, "")
	f.refused(f.post("/run", `"remove":["`+setC+`"]`), http.StatusConflict, CodeConflict, "changed") // no longer, or never
	if code := run(`{"remove":["` + setD + `"]}`); code != http.StatusForbidden {
		t.Errorf("without the password: %d", code)
	}
	f.gone(f.srv.backups.host.backupRequest)
	if rec := f.post("/run", `"remove":["`+setD+`"]`); rec.Code != http.StatusAccepted {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	request, _, err := readCareFile[backupwork.BackupRequest](f.srv.backups.host.backupRequest, 1<<10)
	if err != nil || !slices.Equal(request.Remove, []string{setD}) {
		t.Errorf("%+v %v", request, err)
	}
	if got := f.audited(); len(got) != 2 || !strings.Contains(got[0], "failure") || got[1] != `admin backup.run [server] started {"remove":1}` {
		t.Errorf("audit = %q", got)
	}
	f.noSecrets(ownerPassword)
}

// The deletion of a database asks for the newest backup that was tested, and says why one
// was not.
func TestTheDeletionOfADatabaseThatNobodyTested(t *testing.T) {
	f := newBackupsFixture(t)
	f.srv.cfg.FeaturePostgresDrop = true
	current := func(set testSet) {
		t.Helper()
		manifest, err := backup.ParseManifest(f.add(set), setManifest)
		if err != nil {
			t.Fatal(err)
		}
		for i := range manifest.Artifacts {
			manifest.Artifacts[i].Path = setsFolder + "/" + set.id + "/" + manifest.Artifacts[i].Path
		}
		f.say(filepath.Join(f.catalog, "current.json"), manifest)
	}
	drop := func() apiError {
		return errorOf(t, f.call(http.MethodDelete, "/api/v1/postgres/databases/storefront", `{"database_confirmation":"storefront","owner_password":"`+ownerPassword+`"}`))
	}
	now := time.Now().Add(-time.Hour)
	for id, reason := range map[string]string{setA: backup.UntestedOnceADay, setB: backup.UntestedNoRoom, setC: backup.UntestedTurnedOff} {
		current(testSet{id: id, at: now, untested: true, change: func(in *backupwork.Inventory) {
			in.Untested = []backup.Gap{{Part: backup.PartDatabases, Reason: reason}}
		}})
		if got := drop(); got.Fields["reason"] != "not_tested" || got.Fields["why"] != reason || got.Message != postgresDropUntested {
			t.Errorf("%s: %+v", reason, got)
		}
		if got := f.list().DropBackupID; got != id {
			t.Errorf("%s is the one that it asks for", got)
		}
	}
	current(testSet{id: setD, at: now, databases: map[string]string{"shop": "a", "storefront": "b"}, failed: []string{"storefront"}, change: func(in *backupwork.Inventory) {
		in.Untested = []backup.Gap{{Part: backup.PartDatabase, Name: "storefront", Reason: backup.UntestedNoRoom}}
	}})
	if got := drop(); got.Fields["reason"] != "not_tested" || got.Fields["why"] != backup.UntestedNoRoom {
		t.Errorf("%+v", got)
	}
	// A backup without Redis is as good for a database as any other.
	current(testSet{id: runA, at: now, without: []string{backup.PartRedis, backup.PartRecords}})
	if got := drop(); got.Fields["reason"] != "not_downloaded" {
		t.Errorf("%+v", got)
	}
}
