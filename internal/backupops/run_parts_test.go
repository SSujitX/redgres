package backupops

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/SSujitX/redgres/internal/backup"
	"github.com/SSujitX/redgres/internal/backupwork"
)

// ADR-034: what one failure costs, how many backups stay, and what goes when there is no
// room.

// fakePart is Redis or the records of Redgres.
type fakePart struct {
	name                            string
	files                           [][2]string // kind and name
	need                            space
	prepareErr, captureErr, testErr error
	captured, tested                int
}

func fakeRedis() *fakePart {
	return &fakePart{name: backup.PartRedis, files: [][2]string{{backup.ArtifactKindRedisRDB, "redis.rdb"}, {backup.ArtifactKindRedisACL, "redis-users.acl"}}}
}

func fakeRecords() *fakePart {
	return &fakePart{name: backup.PartRecords, files: [][2]string{{backup.ArtifactKindRedgresSQLite, "redgres.sqlite"}}}
}

func (f *fakePart) part() string                           { return f.name }
func (f *fakePart) prepare(context.Context) (space, error) { return f.need, f.prepareErr }

// capture fails after its first file, as when Redis ends in the middle.
func (f *fakePart) capture(ctx context.Context, set *backupSet, _ string) error {
	f.captured++
	for _, file := range f.files {
		if _, err := set.add(ctx, file[0], f.name, file[1], func(_ context.Context, to *os.File) error { _, err := to.WriteString(f.name); return err }); err != nil {
			return err
		}
		if f.captureErr != nil {
			return f.captureErr
		}
	}
	return nil
}

func (f *fakePart) restoreTest(context.Context, *backupSet, string, guard) error {
	f.tested++
	return f.testErr
}

func TestWhatRedisOrTheRecordsCostTheDatabases(t *testing.T) {
	stopped := failuref(backup.FailureRedisUnavailable, "the container is not running")
	ended := failuref(backup.FailureRedisBackup, "save Redis: %w", errors.New("connection reset"))
	broken := failuref(backup.FailureSQLiteBackup, "it is damaged")
	for name, c := range map[string]struct {
		redis, records fakePart
		without        []backup.Gap
		code           string
		files          []string
	}{
		"Redis does not run": {redis: fakePart{prepareErr: stopped}, without: []backup.Gap{{Part: "redis", Reason: backup.FailureRedisUnavailable}},
			code: backup.FailureRedisUnavailable, files: []string{"redgres.sqlite"}},
		"Redis ends while it is saved": {redis: fakePart{captureErr: ended}, without: []backup.Gap{{Part: "redis", Reason: backup.FailureRedisBackup}},
			code: backup.FailureRedisBackup, files: []string{"redgres.sqlite"}},
		"Redis takes too long": {redis: fakePart{captureErr: failuref(backup.FailureRedisBackup, "save Redis: %w", context.DeadlineExceeded)},
			without: []backup.Gap{{Part: "redis", Reason: backup.FailureRedisBackup}}, code: backup.FailureRedisBackup, files: []string{"redgres.sqlite"}},
		"its data does not fit": {redis: fakePart{captureErr: failuref(backup.FailureRedisBackup, "copy: %w", syscall.ENOSPC)},
			without: []backup.Gap{{Part: "redis", Reason: backup.FailureDiskFull}}, code: backup.FailureDiskFull, files: []string{"redgres.sqlite"}},
		"the records are damaged": {records: fakePart{captureErr: broken}, without: []backup.Gap{{Part: "records", Reason: backup.FailureSQLiteBackup}},
			code: backup.FailureSQLiteBackup, files: []string{"redis-users.acl", "redis.rdb"}},
		"both": {redis: fakePart{prepareErr: stopped}, records: fakePart{prepareErr: broken},
			without: []backup.Gap{{Part: "redis", Reason: backup.FailureRedisUnavailable}, {Part: "records", Reason: backup.FailureSQLiteBackup}},
			code:    backup.FailureRedisUnavailable},
	} {
		t.Run(name, func(t *testing.T) {
			redis, records := fakeRedis(), fakeRecords()
			redis.prepareErr, redis.captureErr = c.redis.prepareErr, c.redis.captureErr
			records.prepareErr, records.captureErr = c.records.prepareErr, c.records.captureErr
			r := testRunner(t, &fakeSource{})
			r.sources, r.offHost = append(r.sources, redis, records), copyNothing
			wantFailure(t, r, r.run(t.Context()), c.code)

			current := loadCurrent(t, r)
			if got := gate(current); !got.Allowed {
				t.Errorf("the database is saved and tested, but: %+v", got)
			}
			var files []string
			for _, artifact := range current.Artifacts {
				if !strings.HasPrefix(artifact.Kind, "postgres.") {
					files = append(files, artifact.Path[strings.LastIndex(artifact.Path, "/")+1:])
				}
			}
			slices.Sort(files)
			if !slices.Equal(files, c.files) {
				t.Errorf("files = %v, want %v", files, c.files)
			}
			for _, name := range []string{"redis.rdb", "redis-users.acl", "redgres.sqlite"} {
				_, err := os.Lstat(filepath.Join(r.catalogDir, setsName, current.BackupSetID, name))
				if errors.Is(err, fs.ErrNotExist) == slices.Contains(c.files, name) {
					t.Errorf("%s: %v", name, err)
				}
			}
			status := loadStatus(t, r)
			if !slices.Equal(status.LastBackup.Without, c.without) || status.LastBackup.DatabaseCount != 1 || status.LastRestoreTest.Outcome != backup.OutcomeSucceeded {
				t.Errorf("status = %+v, %+v", status.LastBackup, status.LastRestoreTest)
			}
			in := readInventory(t, r, current.BackupSetID)
			if !slices.Equal(in.Without, c.without) || len(in.Untested) != 0 {
				t.Errorf("inventory: without %+v, not tested %+v", in.Without, in.Untested)
			}
			for _, part := range []*fakePart{redis, records} {
				if gone := slices.ContainsFunc(c.without, func(g backup.Gap) bool { return g.Part == part.name }); part.tested == 1 == gone {
					t.Errorf("%s: tested %d times", part.name, part.tested)
				}
			}
		})
	}
}

// Redis writes its own dump first, and nothing could stop it before the disk is full.
func TestRedisIsNotAskedToSaveWithoutRoom(t *testing.T) {
	const free = 1 << 30
	redis, records, taken := fakeRedis(), fakeRecords(), int64(0)
	redis.need, records.need = space{set: free / 2}, space{set: 1 << 20}
	r := testRunner(t, &fakeSource{onCapture: func() { atomic.StoreInt64(&taken, free/2) }}) // by something else, during the dumps
	r.sources = append(r.sources, redis, records)
	r.free = func(string) (int64, uint64, error) { return free - atomic.LoadInt64(&taken), 1, nil }
	wantFailure(t, r, r.run(t.Context()), backup.FailureDiskFull)
	last := loadStatus(t, r).LastBackup
	if want := (backup.Gap{Part: backup.PartRedis, Reason: backup.FailureDiskFull}); redis.captured != 0 || records.captured != 1 || !slices.Equal(last.Without, []backup.Gap{want}) {
		t.Errorf("Redis was asked %d times, the records %d times, without %+v", redis.captured, records.captured, last.Without)
	}
}

// Only PostgreSQL ends a run.
func TestWithoutPostgreSQLThereIsNoBackup(t *testing.T) {
	r := testRunner(t, &fakeSource{prepareErr: failuref(backup.FailurePostgresUnavailable, "it does not run")})
	r.sources = append(r.sources, fakeRedis(), fakeRecords())
	wantFailure(t, r, r.run(t.Context()), backup.FailurePostgresUnavailable)
	if names := setNames(t, r); len(names) != 0 {
		t.Errorf("sets = %v", names)
	}
}

func TestTheOwnerCanEndARunWhileRedisIsSaved(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	redis := fakeRedis()
	redis.captureErr = errors.New("x")
	r := testRunner(t, &fakeSource{onCapture: cancel})
	r.sources = append(r.sources, redis)
	wantFailure(t, r, r.run(ctx), backup.FailureCancelled)
	if names := setNames(t, r); len(names) != 0 {
		t.Errorf("sets = %v", names)
	}
}

func TestTheTestOfRedisSaysNothingAboutTheDatabases(t *testing.T) {
	for reason, c := range map[string]struct {
		err  error
		code string
	}{
		backup.UntestedNoMemory:    {err: fmt.Errorf("%w to load it", errNoMemory)},
		backup.UntestedNoRoom:      {err: &roomError{"restore test", 2, 1}},
		backup.ReasonRestoreFailed: {err: errors.New("the throwaway Redis could not load the dump"), code: backup.FailureRestoreTest},
	} {
		redis := fakeRedis()
		redis.testErr = c.err
		r := testRunner(t, &fakeSource{})
		r.sources, r.offHost = append(r.sources, redis), copyNothing
		if err := r.run(t.Context()); c.code != "" {
			wantFailure(t, r, err, c.code)
		} else if err != nil {
			t.Fatalf("%s: %v", reason, err)
		}
		current, want := loadCurrent(t, r), []backup.Gap{{Part: backup.PartRedis, Reason: reason}}
		if got := gate(current); !got.Allowed {
			t.Errorf("%s: the gate = %+v", reason, got)
		}
		if got := readInventory(t, r, current.BackupSetID).Untested; !slices.Equal(got, want) {
			t.Errorf("%s: inventory = %+v", reason, got)
		}
		if status := loadStatus(t, r); !slices.Equal(status.LastBackup.Untested, want) || status.LastRestoreTest.Outcome != backup.OutcomeSucceeded {
			t.Errorf("%s: status = %+v, %+v", reason, status.LastBackup, status.LastRestoreTest)
		}
		// The status goes on naming what did not restore, until another test has run.
		var parts []string
		if reason == backup.ReasonRestoreFailed {
			parts = []string{backup.PartRedis}
		}
		r.testLater = true
		mustRun(t, r)
		if status := loadStatus(t, r); !slices.Equal(status.LastRestoreTest.Parts, parts) || status.LastBackup.Untested[0].Reason != backup.UntestedOnceADay {
			t.Errorf("%s, one backup later: %+v, %+v", reason, status.LastBackup, status.LastRestoreTest)
		}
		r.testLater, redis.testErr = false, nil
		mustRun(t, r)
		if status := loadStatus(t, r); len(status.LastRestoreTest.Parts) != 0 {
			t.Errorf("%s, and then it passed: %+v", reason, status.LastRestoreTest)
		}
	}
}

// A backup without Redis, or without memory for its test, proves nothing about a Redis that
// did not restore the last time.
func TestAFailedTestOfRedisStays(t *testing.T) {
	for name, next := range map[string]struct{ prepareErr, testErr error }{
		"no memory for the next test": {testErr: fmt.Errorf("%w to load it", errNoMemory)},
		"Redis is stopped then":       {prepareErr: failuref(backup.FailureRedisUnavailable, "the container is not running")},
	} {
		t.Run(name, func(t *testing.T) {
			redis := fakeRedis()
			redis.testErr = errors.New("the throwaway Redis could not load the dump")
			r := testRunner(t, &fakeSource{})
			r.sources = append(r.sources, redis)
			wantFailure(t, r, r.run(t.Context()), backup.FailureRestoreTest)
			redis.prepareErr, redis.testErr = next.prepareErr, next.testErr
			_ = r.run(t.Context())
			if status := loadStatus(t, r); !slices.Equal(status.LastRestoreTest.Parts, []string{backup.PartRedis}) || status.LastRestoreTest.Outcome != backup.OutcomeSucceeded {
				t.Errorf("status = %+v, %+v", status.LastBackup, status.LastRestoreTest)
			}
			redis.prepareErr, redis.testErr = nil, nil
			mustRun(t, r)
			if status := loadStatus(t, r); len(status.LastRestoreTest.Parts) != 0 {
				t.Errorf("then it passed: %+v", status.LastRestoreTest)
			}
		})
	}
}

// eachTest runs the real loop over the databases. free is the room for tests, sizes what
// each database takes, and fails names the ones that do not restore.
func eachTest(t *testing.T, free int64, sizes map[string]int64, fails ...string) (*backupSet, []string, error) {
	t.Helper()
	set := &backupSet{}
	p := &postgresSource{dumped: map[string]dumpedDatabase{}, logf: t.Logf}
	for _, name := range slices.Sorted(func(yield func(string) bool) {
		for name := range sizes {
			if !yield(name) {
				return
			}
		}
	}) {
		p.dumped[name] = dumpedDatabase{bytes: sizes[name]}
		set.manifest.Artifacts = append(set.manifest.Artifacts, backup.Artifact{Kind: backup.ArtifactKindPostgresDatabase, Name: name})
	}
	var order []string
	guarded := func(ctx context.Context, need int64, step func(context.Context) error) error {
		if free < need {
			return &roomError{"restore test", need, free}
		}
		return step(ctx)
	}
	err := p.testEach(t.Context(), set, guarded, func(_ context.Context, artifact backup.Artifact) (error, error) {
		order = append(order, artifact.Name)
		if slices.Contains(fails, artifact.Name) {
			return errors.New("pg_restore failed"), nil
		}
		return nil, nil
	})
	return set, order, err
}

func TestTheDatabasesThatFitAreTested(t *testing.T) {
	sizes := map[string]int64{"a big one": 9 << 30, "middle": 2 << 30, "small": 1 << 20}
	verified := func(set *backupSet) (names []string) {
		for _, artifact := range set.artifacts(backup.ArtifactKindPostgresDatabase) {
			names = append(names, artifact.Name)
		}
		return names
	}
	set, order, err := eachTest(t, 5<<30, sizes)
	if err != nil || !slices.Equal(order, []string{"small", "middle"}) {
		t.Fatalf("tested %v, %v; want the smallest first and not the big one", order, err)
	}
	if got := verified(set); !slices.Equal(got, []string{"middle", "small"}) || set.failedErr() != nil ||
		!slices.Equal(set.untested, []backup.Gap{{Part: backup.PartDatabase, Name: "a big one", Reason: backup.UntestedNoRoom}}) {
		t.Errorf("verified %v, not tested %+v, %v", got, set.untested, set.failedErr())
	}

	// Nothing was tried, so the dumps stay what they are and only the evidence is missing.
	set, order, err = eachTest(t, 1<<20, sizes)
	if err != nil || len(order) != 0 || len(verified(set)) != 3 || set.noneTested() != backup.UntestedNoRoom {
		t.Errorf("no room at all: tested %v, verified %v, %+v, %v", order, verified(set), set.untested, err)
	}

	// The only one that was tried failed, so nothing in this set is proved.
	set, _, err = eachTest(t, 1<<30, sizes, "small")
	if err == nil || set.noneTested() != "" || len(verified(set)) != 0 || len(set.untested) != 2 {
		t.Errorf("the only one failed: verified %v, %+v, %v", verified(set), set.untested, err)
	}
}

// One whose test had no room is saved. It opens no gate, and nothing calls it failed.
func TestADatabaseThatWasNotTestedIsSaved(t *testing.T) {
	src := &fakeSource{others: []string{"big"}}
	r := testRunner(t, src)
	r.offHost = copyNothing
	r.sources = []source{&partlyTested{src}}
	current := mustRun(t, r)
	if app, big := gateFor(current, "app"), gateFor(current, "big"); !app.Allowed || big.Allowed {
		t.Errorf("gate for app = %+v, for big = %+v", app, big)
	}
	status := loadStatus(t, r)
	if last := status.LastBackup; last.DatabaseCount != 2 || len(last.FailedDatabases) != 0 || len(last.Untested) != 1 || last.Untested[0].Name != "big" ||
		status.LastRestoreTest.Outcome != backup.OutcomeSucceeded || status.LastRun.Outcome != backup.OutcomeSucceeded {
		t.Errorf("status = %+v, %+v", status.LastBackup, status.LastRestoreTest)
	}
}

type partlyTested struct{ *fakeSource }

func (p *partlyTested) restoreTest(_ context.Context, set *backupSet, _ string, _ guard) error {
	set.leaveUntested("big")
	return nil
}

// Its test had no room for a month, but the database is there. So its last good backup is not
// one of a deleted database, whose days are counted.
func TestADatabaseThatWasNotTestedIsNotDeleted(t *testing.T) {
	src := &fakeSource{others: []string{"big"}}
	r := testRunner(t, src)
	r.keep = days(1)
	good := placeSet(t, r, day(40, 1), true, "app", "big")
	r.sources = []source{&partlyTested{src}}
	for range 2 {
		mustRun(t, r)
		list := backupwork.DeletedList{}
		if err := readRecord(r.deletedFile, &list); err != nil || len(list.Since) != 0 {
			t.Fatalf("deleted = %+v, %v", list, err)
		}
		if !slices.Contains(setNames(t, r), good) {
			t.Fatal("the last good backup of the database went")
		}
		// What a version without this wrote does not count either.
		if err := writeRecord(r.deletedFile, backupwork.DeletedList{Since: map[string]time.Time{"big": time.Now().AddDate(0, 0, -31)}}); err != nil {
			t.Fatal(err)
		}
	}
}

func TestTheRoomForTheTestIsNotDemanded(t *testing.T) {
	const gib = 1 << 30
	r := testRunner(t, &fakeSource{need: space{set: 10 * gib, scratch: 20 * gib}})
	r.free = func(string) (int64, uint64, error) { return 11 * gib, 1, nil }
	mustRun(t, r)
	if r.need != 10*gib+spareBytes || r.want != 30*gib+spareBytes {
		t.Errorf("need %d, want %d", r.need, r.want)
	}
	r.free = func(path string) (int64, uint64, error) {
		if path == r.catalogDir {
			return 11 * gib, 1, nil
		}
		return 0, 2, nil
	}
	mustRun(t, r)
	if r.want != r.need {
		t.Errorf("the test has a disk of its own, but %d is wanted on this one", r.want)
	}
	r.free = func(string) (int64, uint64, error) { return 10 * gib, 1, nil }
	wantFailure(t, r, r.run(t.Context()), backup.FailureDiskFull)
}

func TestABackupThatNobodyTestedAndTheGate(t *testing.T) {
	src := &fakeSource{}
	r := testRunner(t, src)
	r.offHost = copyNothing
	tested := mustRun(t, r)
	r.testLater, r.tested = true, false
	if current := mustRun(t, r); current.BackupSetID != tested.BackupSetID || !gate(current).Allowed {
		t.Fatal("the backup that was tested today does not open the gate any more")
	}
	status := loadStatus(t, r)
	if status.LastBackup.Untested[0].Reason != backup.UntestedOnceADay || !status.LastRestoreTest.CompletedAt.Equal(tested.Restore.CompletedAt) || r.tested {
		t.Errorf("status = %+v, %+v", status.LastBackup, status.LastRestoreTest)
	}

	// From here on the one that was tested cannot open it, whatever comes.
	for name, change := range map[string]func(*backup.Manifest){
		"it is too old":         func(m *backup.Manifest) { m.CompletedAt = m.CompletedAt.Add(-25 * time.Hour) },
		"it is from the future": func(m *backup.Manifest) { m.CompletedAt = m.CompletedAt.Add(time.Hour) },
		"another cluster":       func(m *backup.Manifest) { m.Cluster.SystemIdentifier = "1" },
		"nobody has it":         func(m *backup.Manifest) { m.BackupSetID = strings.Repeat("a", 32) },
	} {
		root, err := os.OpenRoot(r.catalogDir)
		if err != nil {
			t.Fatal(err)
		}
		current := tested
		change(&current)
		if err := errors.Join(writeJSON(root, currentName, current, 0o600, nil, nil), root.Close()); err != nil {
			t.Fatal(err)
		}
		if got := mustRun(t, r); got.BackupSetID == current.BackupSetID || gate(got).Allowed {
			t.Errorf("%s: current is %s, gate %+v", name, got.BackupSetID, gate(got))
		}
	}
}

func hoursAgo(n int) time.Time { return time.Now().Add(-time.Duration(n) * time.Hour) }

func TestTheOwnerDoesNotPushOutTheBackupOfTheNight(t *testing.T) {
	r := testRunner(t, &fakeSource{})
	r.keep = days(3)
	const timer, owner = backupwork.ByTimer, backupwork.ByOwner
	var want []string
	for _, s := range []struct {
		by   backupwork.By
		at   time.Time
		kept bool
	}{
		{owner, hoursAgo(1), true}, {owner, hoursAgo(2), true}, {timer, hoursAgo(3), true}, {timer, hoursAgo(4), true}, {owner, hoursAgo(47), true},
		{owner, day(1, 15), false}, {owner, day(1, 14), false}, {timer, day(1, 3), true}, {timer, day(1, 1), false},
		{timer, day(2, 9), false}, {timer, day(2, 20), true},
		{owner, day(3, 9), false}, {owner, day(3, 20), false}, // the days are used up
	} {
		id := placeSetBy(t, r, s.by, s.at, true, "app")
		if s.kept {
			want = append(want, id)
		}
	}
	r.keep = days(2 + len(calendarDays(1, 2, 3, 4, 47)))
	c, err := openCatalog(r.catalogDir, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer c.close()
	if _, _, err := c.prune(t.Context(), r.keep(), nil, nil); err != nil {
		t.Fatal(err)
	}
	got := setNames(t, r)
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("%d are left, want %d", len(got), len(want))
	}
}

func calendarDays(hours ...int) map[string]bool {
	out := map[string]bool{}
	for _, n := range hours {
		out[hoursAgo(n).Format(time.DateOnly)] = true
	}
	return out
}

func TestADayWithoutTheTimerKeepsTheOneOfTheOwner(t *testing.T) {
	r := testRunner(t, &fakeSource{})
	newest := []string{placeSetBy(t, r, backupwork.ByTimer, day(0, 4), true, "app"), placeSetBy(t, r, backupwork.ByTimer, day(1, 4), true, "app")}
	last := placeSetBy(t, r, backupwork.ByOwner, day(2, 20), true, "app")
	first := placeSetBy(t, r, backupwork.ByOwner, day(2, 9), true, "app")
	c, err := openCatalog(r.catalogDir, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer c.close()
	if removed, _, err := c.prune(t.Context(), 3, nil, nil); err != nil || !slices.Equal(removed, []string{first}) {
		t.Errorf("removed %v, %v; want %s and not %v nor %s", removed, err, first, newest, last)
	}
}

// Redis was stopped for a month. The last backup that has it stays.
func TestTheNewestWithRedisStays(t *testing.T) {
	r := testRunner(t, &fakeSource{})
	r.sources = append(r.sources, fakeRedis(), fakeRecords())
	r.keep = days(1)
	whole := mustRun(t, r).BackupSetID
	ageSets(t, r, 10)
	r.sources = r.sources[:1]
	for range 3 {
		mustRun(t, r)
		ageSets(t, r, 10)
	}
	mustRun(t, r)
	if names := setNames(t, r); len(names) != 3 || !slices.Contains(names, whole) {
		t.Errorf("sets = %v, want the two newest and %s", names, whole)
	}
}

// Its data does not load any more, night after night. The databases pass, so each new backup
// is a tested one with Redis. The last one whose Redis did load is still the only one.
func TestTheLastRedisThatLoadedStays(t *testing.T) {
	for name, part := range map[string]*fakePart{"Redis": fakeRedis(), "the records": fakeRecords()} {
		t.Run(name, func(t *testing.T) {
			r := testRunner(t, &fakeSource{})
			r.sources = append(r.sources, part)
			r.keep = days(2)
			good := mustRun(t, r).BackupSetID
			for night := range 6 {
				ageSets(t, r, 1)
				part.testErr = errors.New("it does not load")
				// Those that nobody tests say nothing about it.
				if r.testLater = night%2 == 1; r.run(t.Context()) == nil != r.testLater {
					t.Fatal("a test that failed is no failure")
				}
			}
			if names := setNames(t, r); !slices.Contains(names, good) {
				t.Fatalf("the last good one went; left are %d", len(names))
			}
			// Another one that passed takes its place.
			part.testErr, r.testLater = nil, false
			mustRun(t, r)
			if names := setNames(t, r); slices.Contains(names, good) {
				t.Errorf("%d backups, and it is still there", len(names))
			}
		})
	}
}

// roomFor makes a disk on which every backup takes one unit and free units are left.
func roomFor(t *testing.T, r *runner, unit, free int64) {
	t.Helper()
	before := int64(len(setNames(t, r)))
	r.free = func(string) (int64, uint64, error) {
		entries, _ := os.ReadDir(filepath.Join(r.catalogDir, setsName))
		return free*unit + (before-int64(len(entries)))*unit, 1, nil
	}
}

// Backups that go make no room on another disk. When the run can write nothing there, they
// would go for nothing.
func TestNoneGoesForAnotherDisk(t *testing.T) {
	const unit = spareBytes
	r := testRunner(t, &fakeSource{need: space{set: unit}})
	for hour := 6; hour > 0; hour-- {
		resizeSet(t, r, placeSetBy(t, r, backupwork.ByTimer, hoursAgo(hour), true, "app"), unit)
	}
	roomFor(t, r, unit, 1)
	before, own := setNames(t, r), r.free
	r.scratchRoot = filepath.Join(r.scratchRoot, "nothing can be written here")
	r.free = func(path string) (int64, uint64, error) {
		free, device, err := own(path)
		if path == r.scratchRoot {
			device++
		}
		return free, device, err
	}
	if err := r.run(t.Context()); err == nil || !slices.Equal(setNames(t, r), before) {
		t.Fatalf("%d backups before, %d after, %v", len(before), len(setNames(t, r)), err)
	}
	if err := os.Mkdir(r.scratchRoot, 0o755); err != nil {
		t.Fatal(err)
	}
	mustRun(t, r)
	if names := setNames(t, r); len(names) != len(before) || slices.Equal(names, before) {
		t.Errorf("the oldest one makes room for the new one, but there are %d of %d", len(names), len(before))
	}
}

func TestWhatGoesWhenThereIsNoRoom(t *testing.T) {
	const unit = spareBytes
	for name, c := range map[string]struct {
		free       int64
		need, test int64
		remove     func(ids []string) func(string) bool
		gone       []int // of the hourly ones, the oldest is 0
		fails      bool
	}{
		"there is room":                           {free: 9, need: 1, test: 1},
		"the oldest one goes for the backup":      {free: 1, need: 1, gone: []int{0}},
		"two go for the backup":                   {free: 0, need: 1, gone: []int{0, 1}},
		"they go for the test as well":            {free: 2, need: 1, test: 2, gone: []int{0, 1}},
		"the test needs more than there can be":   {free: 2, need: 1, test: 99},
		"the backup needs more than there can be": {free: 1, need: 99, fails: true},
		"by hand, without a word to the owner":    {free: 1, need: 1, remove: func([]string) func(string) bool { return func(string) bool { return false } }, fails: true},
		"by hand, the owner agreed to one": {free: 1, need: 1, gone: []int{1},
			remove: func(ids []string) func(string) bool { return func(id string) bool { return id == ids[1] } }},
		"by hand, he agreed to one that is not enough": {free: 0, need: 1, fails: true,
			remove: func(ids []string) func(string) bool { return func(id string) bool { return id == ids[1] } }},
	} {
		t.Run(name, func(t *testing.T) {
			src := &fakeSource{need: space{set: c.need * unit, scratch: c.test * unit}}
			r := testRunner(t, src)
			night := placeSetBy(t, r, backupwork.ByTimer, hoursAgo(80), true, "app", "gone")
			// Each of them says that it takes one unit. The files are small.
			var hourly []string
			for hour := 12; hour > 5; hour-- {
				id := placeSetBy(t, r, backupwork.ByTimer, hoursAgo(hour), hour == 6, "app")
				resizeSet(t, r, id, unit)
				hourly = append(hourly, id)
			}
			slices.Reverse(hourly)
			spare := spareOf(t, r)
			if len(spare) < 3 || slices.Contains(spare, night) || slices.Contains(spare, hourly[0]) || slices.Contains(spare, hourly[1]) {
				t.Fatalf("spare = %v of %v", spare, hourly)
			}
			if c.remove != nil {
				r.remove = c.remove(spare)
			}
			roomFor(t, r, unit, c.free)
			err := r.run(t.Context())
			if (err != nil) != c.fails {
				t.Fatalf("run = %v", err)
			}
			if c.fails && failureCode(err) != backup.FailureDiskFull {
				t.Errorf("failed with %v", err)
			}
			left := setNames(t, r)
			for i, id := range spare {
				if slices.Contains(left, id) == slices.Contains(c.gone, i) {
					t.Errorf("number %d of %d: there %v", i, len(spare), slices.Contains(left, id))
				}
			}
			for _, id := range []string{night, hourly[0], hourly[1]} {
				if !slices.Contains(left, id) {
					t.Errorf("the last good one %s went", id)
				}
			}
		})
	}
}

// A backup that is being sent or downloaded frees nothing when it is deleted. The next one
// has to go. One whose room only shows a moment later, as on XFS, is enough.
func TestRoomThatDoesNotComeBackAtOnce(t *testing.T) {
	const unit = spareBytes
	for name, c := range map[string]struct {
		held bool
		gone int
	}{
		"the first one is being sent":       {held: true, gone: 2},
		"its room shows some moments later": {gone: 1},
	} {
		t.Run(name, func(t *testing.T) {
			r := testRunner(t, &fakeSource{need: space{set: unit}})
			for hour := 12; hour > 5; hour-- {
				resizeSet(t, r, placeSetBy(t, r, backupwork.ByTimer, hoursAgo(hour), hour == 6, "app"), unit)
			}
			spare := spareOf(t, r)
			before, looks := len(setNames(t, r)), 0
			r.free = func(string) (int64, uint64, error) {
				gone := 0
				if entries, err := os.ReadDir(filepath.Join(r.catalogDir, setsName)); err == nil {
					gone = max(0, before-len(entries))
				}
				if gone > 0 {
					looks++
				}
				if c.held && gone > 0 || looks == 1 {
					gone--
				}
				return int64(1+gone) * unit, 1, nil
			}
			if err := r.run(t.Context()); err != nil {
				t.Fatal(err)
			}
			left := setNames(t, r)
			for i, id := range spare {
				if slices.Contains(left, id) != (i >= c.gone) {
					t.Errorf("number %d of %d: there %v", i, len(spare), slices.Contains(left, id))
				}
			}
		})
	}
}

func spareOf(t *testing.T, r *runner) (ids []string) {
	t.Helper()
	c, err := openCatalog(r.catalogDir, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer c.close()
	plan, err := c.retention(r.keep(), nil, nil, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	for _, one := range plan.Spare {
		ids = append(ids, one.ID)
	}
	return ids
}

func resizeSet(t *testing.T, r *runner, id string, bytes int64) {
	t.Helper()
	manifest := parseSet(t, r, id)
	manifest.Artifacts[0].SizeBytes = bytes
	root, err := os.OpenRoot(filepath.Join(r.catalogDir, setsName, id))
	if err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(writeJSON(root, manifestName, manifest, 0o600, nil, nil), root.Close()); err != nil {
		t.Fatal(err)
	}
}
