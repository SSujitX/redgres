package backupops

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/SSujitX/redgres/internal/backup"
	"github.com/SSujitX/redgres/internal/backupwork"
	"github.com/SSujitX/redgres/internal/secrets"
)

func TestAFileFromANewerRedgresIsKnown(t *testing.T) {
	for _, tc := range []struct {
		here, file string
		older      bool
	}{
		{"1.5.0", "1.5.0", false},
		{"1.5.0", "1.4.9", false},
		{"1.5.0", "1.5.1", true},
		{"1.9.0", "1.10.0", true},
		{"v1.5.0", "2.0.0", true},
		{"1.5.0-rc.1", "1.5.0", true},
		{"1.5.0", "1.5.0-rc.1", false},
		{"dev", "99.0.0", false},
		{"1.5.0", "a newer one", false},
	} {
		if got := olderVersion(tc.here, tc.file); got != tc.older {
			t.Errorf("%s here and %s in the file: %t", tc.here, tc.file, got)
		}
	}
}

func TestTheSameLocaleIsWrittenInTwoWays(t *testing.T) {
	if localeName("en_US.UTF-8") != localeName("en_US.utf8") || localeName("de_DE.UTF-8") == localeName("de_AT.UTF-8") {
		t.Error("the names of locales are not compared")
	}
}

func TestOnlyPasswordsOfUsersThatAreBackAreSaved(t *testing.T) {
	key := secrets.DeriveVaultKey("one")
	row := func(kind, name, key string) backupwork.Saved {
		token, err := secrets.Encrypt(key, []byte("p"))
		if err != nil {
			t.Fatal(err)
		}
		return backupwork.Saved{Kind: kind, Name: name, Password: token}
	}
	in := &backupwork.Inventory{Vault: []backupwork.Saved{row(savedRedis, "shop", key), row(savedRedis, "gone", key), row(savedPostgres, "shop", key), row(savedRedis, "other", secrets.DeriveVaultKey("two"))}}
	got := redisPasswords(in, []string{"shop", "other"}, key)
	if !slices.Equal(got, in.Vault[:1]) {
		t.Errorf("saved: %+v", got)
	}
}

func TestAFileOfRootIsReplacedInOneStep(t *testing.T) {
	path := filepath.Join(t.TempDir(), "key")
	if err := os.WriteFile(path, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	before, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := replaceFile(path, []byte("new")); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	after, err2 := os.Stat(path)
	if err != nil || err2 != nil || string(raw) != "new" || after.Mode() != before.Mode() {
		t.Errorf("%q, %v, %v %v", raw, after, err, err2)
	}
	if left, _ := filepath.Glob(filepath.Join(filepath.Dir(path), "*")); len(left) != 1 {
		t.Errorf("left behind: %v", left)
	}
}

// The console shows how the whole server came here, also after single databases of it
// were added.
func TestWhatCameLaterIsAddedToWhatCameFirst(t *testing.T) {
	first, second, third := time.Unix(100, 0).UTC(), time.Unix(200, 0).UTC(), time.Unix(300, 0).UTC()
	trigger := func(database string) backupwork.Left {
		return backupwork.Left{Kind: "EVENT TRIGGER", Name: "audit_ddl", Database: database}
	}
	var e everything
	e.add(backupwork.RestoreRun{Request: backupwork.Request{Backup: "b"}, BackupAt: first, EndedAt: &second, Keys: 8,
		Databases: []backupwork.Outcome{{Name: "billing", NewPassword: true}, {Name: "crm", Failed: backupwork.FailedExtension}, {Name: "wiki", Failed: backupwork.FailedRows}},
		Parts:     []backupwork.Outcome{{Name: "account", Failed: backupwork.FailedNotStarted}},
		LeftOut:   []backupwork.Left{trigger("billing"), trigger("wiki")}, LeftCount: 60})
	e.Order.Only = []string{"crm", "wiki"}
	e.add(backupwork.RestoreRun{Request: backupwork.Request{Backup: "b"}, BackupAt: first, EndedAt: &third,
		Databases: []backupwork.Outcome{{Name: "crm"}, {Name: "wiki", Failed: backupwork.FailedNoSpace}, {Name: "billing", Failed: backupwork.FailedName}},
		LeftOut:   []backupwork.Left{trigger("crm"), trigger("wiki")}, LeftCount: 2})
	if want := []backupwork.Outcome{{Name: "billing", NewPassword: true}, {Name: "crm"}, {Name: "wiki", Failed: backupwork.FailedNoSpace}}; !e.Whole || !reflect.DeepEqual(e.All, want) || e.Keys != 8 {
		t.Errorf("%t %+v, %d keys", e.Whole, e.All, e.Keys)
	}
	want := backupwork.Moved{Backup: "b", BackupAt: first, EndedAt: second, Parts: []backupwork.Outcome{{Name: "account", Failed: backupwork.FailedNotStarted}}, LeftOut: []backupwork.Left{trigger("billing"), trigger("wiki"), trigger("crm")}, LeftCount: 61}
	if !reflect.DeepEqual(e.Moved, want) {
		t.Errorf("%+v", e.Moved)
	}
}

// A server on which nothing came back is as empty as before, and so is one that was
// emptied since. Only this tells them apart.
func TestSomethingCameBackWhenItCanBeSeenOnTheServer(t *testing.T) {
	lost := []backupwork.Outcome{{Name: "crm", Failed: backupwork.FailedExtension}}
	for _, one := range []struct {
		e    everything
		want bool
	}{
		{everything{}, false},
		{everything{All: lost}, false},
		{everything{All: lost, Keys: 1}, true},
		{everything{All: append(lost, backupwork.Outcome{Name: "shop"})}, true},
	} {
		if got := one.e.brought(); got != one.want {
			t.Errorf("%+v: %t", one.e, got)
		}
	}
}

// The console may not hear of the end at once, because the disk is full. Each try to tell
// it is about the same end.
func TestTheEndIsCountedOnce(t *testing.T) {
	if _, err := os.Lstat(backupwork.Dir); err == nil {
		t.Skip("there are backups of this server")
	}
	over := time.Now().UTC()
	e := &everything{Order: backupwork.Order{ID: "a", Only: []string{"crm"}}, Whole: true, Stage: len(laterDatabases), Moved: backupwork.Moved{LeftCount: 63},
		Run: backupwork.RestoreRun{EndedAt: &over, LeftCount: 60, Databases: []backupwork.Outcome{{Name: "crm"}}}}
	j := &restoreJob{log: slog.New(slog.DiscardHandler)}
	for range 3 {
		if err := j.goOn(t.Context(), e); err == nil {
			t.Fatal("it was written")
		}
	}
	if e.Moved.LeftCount != 63 || !e.Run.EndedAt.Equal(over) {
		t.Errorf("%d things are left out, and it ended at %v", e.Moved.LeftCount, e.Run.EndedAt)
	}
}

// Nothing is taken back any more when the log or the account fails. So the restore goes on
// without it, and has to say so.
func TestAPartThatIsGivenUpIsNamed(t *testing.T) {
	for _, tc := range []struct {
		step  backupwork.Step
		only  []string
		named bool
	}{
		{backupwork.StepRecords, nil, true},
		{backupwork.StepAccount, nil, true},
		{backupwork.StepCleaning, nil, false},
		{backupwork.StepRecords, []string{"crm"}, false}, // the log came before
	} {
		e := &everything{Order: backupwork.Order{ID: "a", Only: tc.only}, Stuck: stuckTries - 2}
		e.Stage = slices.IndexFunc(stagesOf(e), func(s stage) bool { return s.step == tc.step })
		j := &restoreJob{log: slog.New(slog.DiscardHandler)}
		at := e.Stage
		_ = j.stuck(e, errors.New("the disk is full"))
		if e.Stage != at || len(j.run.Parts) > 0 {
			t.Errorf("%s: given up too early", tc.step)
		}
		_ = j.stuck(e, errors.New("the disk is full"))
		if e.Stage != at+1 || e.GivenUp != nil {
			t.Errorf("%s: it does not go on without it", tc.step)
		}
		var want []backupwork.Outcome
		if tc.named {
			want = []backupwork.Outcome{{Name: string(tc.step), Failed: backupwork.FailedInternal}}
		}
		if !reflect.DeepEqual(j.run.Parts, want) || !reflect.DeepEqual(e.Run.Parts, want) {
			t.Errorf("%s, only %q: %+v", tc.step, tc.only, j.run.Parts)
		}
	}
}

func TestTheOldServerHasDatabasesThatTheFileHasNot(t *testing.T) {
	odd := strings.Repeat("x", backupwork.MaxName+1)
	c := &chosen{inventory: &backupwork.Inventory{Databases: []backupwork.Database{{Name: "shop"}},
		Missing: []backupwork.Forgotten{{Name: "wiki"}, {Name: "shop"}, {Name: "wiki"}, {Name: odd}},
		Outside: []backupwork.Outside{{Kind: "database", Name: "legacy"}, {Kind: "role", Name: "ops"}, {Kind: "database", Name: "wiki"}, {Kind: "database", Name: "shop"}, {Kind: "database", Name: odd}, {Kind: "database", Name: "legacy"}}}}
	want := []backupwork.Outcome{{Name: "wiki", Failed: backupwork.FailedMissing}, {Name: "legacy", Failed: backupwork.FailedOutside}}
	if got := c.unsaved(); !reflect.DeepEqual(got, want) {
		t.Errorf("%+v", got)
	}
}

// A part that the old server could not save does not end the restore. One that only is gone
// does.
func TestAPartThatTheBackupLacks(t *testing.T) {
	c := &chosen{inventory: &backupwork.Inventory{
		Without:  []backup.Gap{{Part: backup.PartRedis, Reason: backup.FailureRedisUnavailable}, {Part: backup.PartRecords, Reason: "made up"}},
		Untested: []backup.Gap{{Part: backup.PartDatabase, Name: "shop", Reason: backup.UntestedNoRoom}, {Part: backup.PartDatabase, Name: "wiki", Reason: "made up"}}}}
	if !c.lacks(backup.PartRedis) || c.lacks(backup.PartRecords) || (&chosen{}).lacks(backup.PartRedis) {
		t.Error("what it lacks")
	}
	if !c.untried("shop") || c.untried("wiki") || c.untried("other") {
		t.Error("what nobody tried")
	}
	if err := c.complete(); err == nil {
		t.Error("the records are gone, and nothing says why")
	}
	c.inventory.Without[1].Reason = backup.FailureDiskFull
	if err := c.complete(); err != nil {
		t.Error(err)
	}
	j := &restoreJob{log: slog.New(slog.DiscardHandler)}
	if err := j.bringRedis(t.Context(), &everything{}, c); err != nil || !reflect.DeepEqual(j.run.Parts, []backupwork.Outcome{{Name: string(backupwork.StepRedis), Failed: backupwork.FailedMissing}}) {
		t.Errorf("%v, %+v", err, j.run.Parts)
	}
}

// A database that somebody made by hand and that could not be saved stands in both lists,
// but only once in the record.
func TestADatabaseThatIsNotInTheFileCountsOnce(t *testing.T) {
	for _, tc := range []struct {
		both, missing, saved int
		good                 bool
	}{
		{both: backupwork.MaxFiles, good: true},
		{both: backupwork.MaxFiles, missing: 1},
		{saved: backupwork.MaxFiles, good: true},
		{saved: backupwork.MaxFiles + 1},
	} {
		in := &backupwork.Inventory{}
		for i := range tc.both + tc.missing {
			name := fmt.Sprintf("away_%d", i)
			in.Missing = append(in.Missing, backupwork.Forgotten{Name: name})
			if i < tc.both {
				in.Outside = append(in.Outside, backupwork.Outside{Kind: "database", Name: name})
			}
		}
		for i := range tc.saved {
			in.Databases = append(in.Databases, backupwork.Database{Name: fmt.Sprintf("shop_%d", i)})
		}
		if err := (&chosen{inventory: in}).bounded(); (err == nil) != tc.good {
			t.Errorf("%+v: %v", tc, err)
		}
	}
}

// Root may press Enter at the password of an account that is here from the first restore of
// the same file.
func TestAnAccountThatIsHereAlreadyIsNotMissed(t *testing.T) {
	alice := &backupwork.Owner{Name: "alice", Hash: "h"}
	for _, tc := range []struct {
		order backupwork.Order
		old   string
		same  bool
		want  string
	}{
		{backupwork.Order{Owner: alice}, "alice", false, ""},
		{backupwork.Order{}, "alice", false, backupwork.FailedNotStarted},
		{backupwork.Order{}, "alice", true, ""},
		{backupwork.Order{}, "", false, backupwork.FailedMissing},
		{backupwork.Order{Only: []string{"crm"}}, "alice", false, ""}, // that is about the first one
	} {
		p := &planned{Plan: backupwork.Plan{OldOwner: tc.old}, same: tc.same}
		if got := p.withoutAccount(tc.order); got != tc.want {
			t.Errorf("%+v: %q", tc, got)
		}
	}
}

// The next start of the job can read each record that was written, or it would never get
// any further.
func TestARecordThatIsTooLargeDoesNotReplaceTheLastOne(t *testing.T) {
	dir, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	write := func(size int) error {
		return writeJSON(dir, noteName, strings.Repeat("x", size), 0o600, nil, small(dir))
	}
	const frame = 3 // the quotes and the end of the line
	if err := errors.Join(write(1), write(backupwork.MaxRecord-frame)); err != nil {
		t.Fatal(err)
	}
	if err := write(backupwork.MaxRecord - frame + 1); err == nil {
		t.Error("it was written")
	}
	if info, err := dir.Stat(noteName); err != nil || info.Size() != backupwork.MaxRecord {
		t.Errorf("the last one is gone: %v %v", info, err)
	}
	if entries, err := fs.ReadDir(dir.FS(), "."); err != nil || len(entries) != 1 {
		t.Errorf("the folder has %v %v", entries, err)
	}
}

// The journal has room for one, and only it knows the name of what a run made.
func TestADatabaseWaitsUntilTheOneBeforeIsCleanedUp(t *testing.T) {
	j := &restoreJob{}
	j.journal.Run.ID = "of before"
	if err := j.restoreFrom(t.Context(), backupwork.Request{ID: "next"}, nil, nil); reasonOf(err).code != backupwork.FailedInternal || j.journal.Run.ID != "of before" {
		t.Errorf("%v, and the journal is of %q", err, j.journal.Run.ID)
	}
}

// What stands in the record has to be the same after it was read again: the next start
// of the job knows nothing else.
func TestTheRecordOfARestoreOfEverythingComesBackWhole(t *testing.T) {
	e := everything{Order: backupwork.Order{ID: "a", Owner: &backupwork.Owner{Name: "sujit", Hash: "h"}}, Whole: true, Stage: 4, Tries: 2, Series: true, Restart: true,
		Before: &vaultBefore{Key: []byte("key\n"), Rows: []backupwork.Saved{{Kind: savedPostgres, Name: "shop", Password: "g"}}},
		Redis:  &redisChange{Folder: "f", Inode: "7"}, NewPasswords: map[string]bool{"shop": true}, GivenUp: &givenUp{Failed: "no_space", MissingExtensions: []string{"vector", "postgis"}, Need: 2, Free: 1},
		Run: backupwork.RestoreRun{Parts: []backupwork.Outcome{{Name: "records", Failed: "internal"}}},
		All: []backupwork.Outcome{{Name: "shop", Failed: "damaged"}}, Keys: 5, Moved: backupwork.Moved{Backup: "b", EndedAt: time.Unix(1, 0).UTC(), LeftCount: 3}}
	raw, err := json.Marshal(e)
	if err != nil {
		t.Fatal(err)
	}
	var again everything
	if err := json.Unmarshal(raw, &again); err != nil {
		t.Fatal(err)
	}
	if second, _ := json.Marshal(again); string(second) != string(raw) || string(again.Before.Key) != "key\n" || again.Redis.Inode != "7" || again.Keys != 5 || len(again.Run.Parts) != 1 {
		t.Errorf("%s\ninstead of\n%s", second, raw)
	}
}
