package backupops

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/SSujitX/redgres/internal/backup"
	"github.com/SSujitX/redgres/internal/backupwork"
)

type fakeSource struct {
	need       space
	prepareErr error
	captureErr error
	testErr    error
	others     []string // databases beside "app"
	closed     []string // of these there is no dump
	broken     []string // these do not restore
	// onWrite runs while the dump of one of the others is written.
	onWrite    func(ctx context.Context, name string) error
	onCapture  func()
	onTest     func()
	onHang     func()
	onDescribe func(*backupwork.Inventory)
	hang       bool // the restore test runs until it is stopped
}

func (f *fakeSource) part() string { return "" }

func (f *fakeSource) prepare(context.Context) (space, error) { return f.need, f.prepareErr }

func (f *fakeSource) capture(ctx context.Context, set *backupSet, _ string) error {
	set.manifest.Cluster.SystemIdentifier = "7300000000000000001"
	write := func(_ context.Context, file *os.File) error {
		_, err := file.WriteString("dump")
		return err
	}
	_, err1 := set.add(ctx, backup.ArtifactKindPostgresGlobals, "globals", "postgres-globals.sql", write)
	dump, err2 := set.add(ctx, backup.ArtifactKindPostgresDatabase, "app", "postgres-0001.dump", write)
	if err := errors.Join(err1, err2); err != nil {
		return err
	}
	set.shared = append(set.shared, dump.Path)
	for i, name := range f.others {
		dump, err := set.add(ctx, backup.ArtifactKindPostgresDatabase, name, fmt.Sprintf("postgres-%04d.dump", i+2), func(ctx context.Context, file *os.File) error {
			if err := write(ctx, file); err != nil || f.onWrite == nil {
				return err
			}
			return f.onWrite(ctx, name)
		})
		if errors.Is(err, syscall.ENOSPC) {
			set.fail(name, backup.ReasonDumpFailed, err)
			continue
		}
		if err != nil {
			return err
		}
		set.shared = append(set.shared, dump.Path)
	}
	for _, name := range f.closed {
		set.fail(name, backup.ReasonNoConnections, errors.New("it accepts no connections"))
	}
	if f.onCapture != nil {
		f.onCapture()
	}
	return f.captureErr
}

func (f *fakeSource) restoreTest(ctx context.Context, set *backupSet, _ string, guarded guard) error {
	if f.onTest != nil {
		f.onTest()
	}
	if f.hang {
		err := guarded(ctx, 0, func(ctx context.Context) error {
			if f.onHang != nil {
				f.onHang()
			}
			<-ctx.Done()
			return ctx.Err()
		})
		if ctx.Err() == nil && errors.Is(err, syscall.ENOSPC) {
			set.leaveAllUntested(backup.UntestedNoRoom)
			return nil
		}
		return err
	}
	for _, name := range f.broken {
		set.reject(name, errors.New("pg_restore failed"))
	}
	return f.testErr
}

func days(n int) func() int { return func() int { return n } }

func testRunner(t *testing.T, src *fakeSource) *runner {
	t.Helper()
	return &runner{
		catalogDir: filepath.Join(secureStagingRoot(t), "backups"), keep: days(7), restoreTest: true, version: "test",
		sources: []source{src}, scratchRoot: t.TempDir(), deletedFile: filepath.Join(t.TempDir(), "deleted.json"), out: &bytes.Buffer{},
		free: func(string) (int64, uint64, error) { return 1 << 40, 1, nil },
	}
}

func mustRun(t *testing.T, r *runner) backup.Manifest {
	t.Helper()
	if err := r.run(context.Background()); err != nil {
		t.Fatalf("run: %v", err)
	}
	return loadCurrent(t, r)
}

func loadCurrent(t *testing.T, r *runner) backup.Manifest {
	t.Helper()
	manifest, err := backup.LoadCurrent(r.catalogDir)
	if err != nil {
		t.Fatalf("current.json: %v", err)
	}
	return manifest
}

func loadStatus(t *testing.T, r *runner) backup.Status {
	t.Helper()
	status, err := backup.LoadStatus(r.catalogDir, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	return status
}

func setNames(t *testing.T, r *runner) []string {
	t.Helper()
	entries, err := os.ReadDir(filepath.Join(r.catalogDir, setsName))
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	return names
}

func wantFailure(t *testing.T, r *runner, err error, code string) {
	t.Helper()
	if err == nil {
		t.Fatal("run succeeded")
	}
	run := loadStatus(t, r).LastRun
	if run == nil || run.Outcome != backup.OutcomeFailed || run.FailureCode == nil || *run.FailureCode != code || run.FinishedAt == nil {
		t.Fatalf("status = %+v, want failure %s (run error: %v)", run, code, err)
	}
	left, _ := os.ReadDir(r.scratchRoot)
	if r.scratchRoot == scratchRoot { // of a whole server, where others have folders too
		left = slices.DeleteFunc(left, func(entry os.DirEntry) bool { return !strings.HasPrefix(entry.Name(), "redgres-") })
	}
	if len(left) != 0 {
		t.Fatalf("scratch left behind: %v", left)
	}
	for _, dir := range []string{r.catalogDir, filepath.Join(r.catalogDir, setsName)} {
		entries, _ := os.ReadDir(dir)
		for _, entry := range entries {
			if strings.HasPrefix(entry.Name(), ".") {
				t.Fatalf("partial file left behind: %s", entry.Name())
			}
		}
	}
}

func gate(manifest backup.Manifest) backup.DropGateResult { return gateFor(manifest, "app") }

func gateFor(manifest backup.Manifest, database string) backup.DropGateResult {
	return backup.EvaluateDropGate(backup.DropGateInput{
		Database: database, SystemIdentifier: "7300000000000000001", Now: time.Now().UTC(), Manifest: manifest,
	})
}

func TestRunPublishesVerifiedSet(t *testing.T) {
	r := testRunner(t, &fakeSource{})
	manifest := mustRun(t, r)
	if got := gate(manifest); got.Allowed || got.Reason != "Off-host copy is incomplete." {
		t.Fatalf("gate without off-host = %+v", got)
	}
	if err := backup.VerifyPostgresDatabaseArtifact(context.Background(), r.catalogDir, manifest, "app"); err != nil {
		t.Fatalf("artifact: %v", err)
	}
	status := loadStatus(t, r)
	if status.LastRun.Outcome != backup.OutcomeSucceeded || status.LastBackup.DatabaseCount != 1 ||
		status.LastBackup.SizeBytes != 8 || status.LastRestoreTest.Outcome != backup.OutcomeSucceeded || status.OffHost.Completed {
		t.Fatalf("status = %+v", status)
	}
	r.offHost = func(_ context.Context, dir string) error {
		if dir != filepath.Join(r.catalogDir, setsName, filepath.Base(dir)) {
			t.Errorf("off-host argument = %q", dir)
		}
		_, err := backup.ParseManifest(dir, manifestName)
		return err
	}
	if got := gate(mustRun(t, r)); !got.Allowed {
		t.Fatalf("gate with off-host = %+v", got)
	}
	if !loadStatus(t, r).OffHost.Completed {
		t.Fatal("off-host copy was not recorded")
	}
}

func TestFailedRunLeavesPreviousSetUntouched(t *testing.T) {
	enospc := failure(backup.FailurePostgresBackup, syscall.ENOSPC)
	cases := map[string]struct {
		src  fakeSource
		free int64
		code string
	}{
		"prepare":      {src: fakeSource{prepareErr: failuref(backup.FailureNotSupported, "remote")}, code: backup.FailureNotSupported},
		"tool":         {src: fakeSource{captureErr: failuref(backup.FailurePostgresBackup, "pg_dump failed")}, code: backup.FailurePostgresBackup},
		"disk fills":   {src: fakeSource{captureErr: enospc}, code: backup.FailureDiskFull},
		"disk check":   {src: fakeSource{need: space{set: 1 << 40}}, free: 1 << 30, code: backup.FailureDiskFull},
		"restore test": {src: fakeSource{testErr: errors.New("pg_restore failed")}, code: backup.FailureRestoreTest},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			r := testRunner(t, &fakeSource{})
			previous := mustRun(t, r)
			before, err := os.ReadFile(filepath.Join(r.catalogDir, currentName))
			if err != nil {
				t.Fatal(err)
			}
			r.sources = []source{&tc.src}
			if tc.free != 0 {
				r.free = func(string) (int64, uint64, error) { return tc.free, 1, nil }
			}
			wantFailure(t, r, r.run(context.Background()), tc.code)
			after, err := os.ReadFile(filepath.Join(r.catalogDir, currentName))
			if err != nil || !bytes.Equal(before, after) {
				t.Fatalf("current.json changed (%v)", err)
			}
			if err := backup.VerifyPostgresDatabaseArtifact(context.Background(), r.catalogDir, previous, "app"); err != nil {
				t.Fatalf("previous set: %v", err)
			}
			want := 1
			if name == "restore test" {
				want = 2 // the untested set is kept, with the truth in its manifest
			}
			names := setNames(t, r)
			if len(names) != want {
				t.Fatalf("sets = %v, want %d", names, want)
			}
			for _, id := range names {
				if id == previous.BackupSetID {
					continue
				}
				manifest, err := backup.ParseManifest(filepath.Join(r.catalogDir, setsName, id), manifestName)
				if err != nil || manifest.Restore.Isolated || manifest.Restore.Outcome != backup.RestoreOutcomeFailed {
					t.Fatalf("failed set manifest = %+v, %v", manifest.Restore, err)
				}
			}
		})
	}
}

func TestCancelledRun(t *testing.T) {
	r := testRunner(t, &fakeSource{})
	mustRun(t, r)
	for _, during := range []string{"capture", "restore test"} {
		ctx, cancel := context.WithCancel(context.Background())
		src := &fakeSource{onCapture: cancel}
		if during == "restore test" {
			src = &fakeSource{onTest: cancel}
		}
		r.sources = []source{src}
		wantFailure(t, r, r.run(ctx), backup.FailureCancelled)
	}
	if status := loadStatus(t, r); status.LastRestoreTest.Outcome != backup.OutcomeSucceeded {
		t.Fatalf("a cancelled test recorded an outcome: %+v", status.LastRestoreTest)
	}
}

func TestOffHostFailureIsNotClaimed(t *testing.T) {
	r := testRunner(t, &fakeSource{})
	r.offHost = func(context.Context, string) error { return errors.New("exit status 1") }
	wantFailure(t, r, r.run(context.Background()), backup.FailureOffHost)
	manifest := loadCurrent(t, r)
	if manifest.OffHost.Completed || loadStatus(t, r).OffHost.Completed {
		t.Fatal("off-host copy claimed")
	}
	if got := gate(manifest); got.Allowed {
		t.Fatal("gate opened without an off-host copy")
	}

	// What failed today does not hide that the copy of yesterday is good.
	r.offHost = copyNothing
	mustRun(t, r)
	good := loadStatus(t, r).OffHost
	if good.LastGoodAt == nil || !good.LastGoodAt.Equal(*good.CopiedAt) || good.Failed != "" {
		t.Fatalf("after a good one: %+v", good)
	}
	r.offHost = func(context.Context, string) error { return errors.New("exit status 1") }
	wantFailure(t, r, r.run(context.Background()), backup.FailureOffHost)
	if after := loadStatus(t, r).OffHost; after.Completed || after.CopiedAt != nil || after.LastGoodAt == nil || !after.LastGoodAt.Equal(*good.LastGoodAt) || after.Failed != backup.OffHostCommandFailed {
		t.Fatalf("after a failed one: %+v", after)
	}
	r.offHost = nil // the owner has turned the command off
	mustRun(t, r)
	if after := loadStatus(t, r).OffHost; after.Completed || after.LastGoodAt == nil || after.Failed != "" {
		t.Fatalf("without the command: %+v", after)
	}
}

func TestFailedRestoreTestIsStillCopiedOffHost(t *testing.T) {
	src := &fakeSource{}
	r := testRunner(t, src)
	var copied []string
	r.offHost = func(_ context.Context, dir string) error {
		copied = append(copied, filepath.Base(dir))
		return nil
	}
	verified := mustRun(t, r).BackupSetID
	src.testErr = errors.New("pg_restore failed")
	wantFailure(t, r, r.run(context.Background()), backup.FailureRestoreTest)
	if len(copied) != 2 || copied[1] == verified {
		t.Fatalf("copied = %v, want both sets", copied)
	}
	if current := loadCurrent(t, r); current.BackupSetID != verified {
		t.Fatal("a set that failed its restore test became current")
	}
	manifest, err := backup.ParseManifest(filepath.Join(r.catalogDir, setsName, copied[1]), manifestName)
	if err != nil || !manifest.OffHost.Completed || manifest.Restore.Outcome != backup.RestoreOutcomeFailed {
		t.Fatalf("manifest = %+v, %v", manifest, err)
	}
	if status := loadStatus(t, r); !status.OffHost.Completed || status.LastRestoreTest.Outcome != backup.OutcomeFailed {
		t.Fatalf("status = %+v", status)
	}
	r.offHost = func(context.Context, string) error { return syscall.ENOSPC }
	wantFailure(t, r, r.run(context.Background()), backup.FailureRestoreTest)
	src.testErr = nil
	wantFailure(t, r, r.run(context.Background()), backup.FailureOffHost)
}

// The databases on the same disk need the last of its room, and the backup is there.
func TestRestoreTestStopsBeforeTheDiskIsFull(t *testing.T) {
	src := &fakeSource{}
	r := testRunner(t, src)
	before := mustRun(t, r)
	var full atomic.Bool
	src.hang, src.onHang = true, func() { full.Store(true) }
	r.free = func(string) (int64, uint64, error) {
		if full.Load() {
			return spareBytes - 1, 1, nil
		}
		return 1 << 40, 1, nil
	}
	if current := mustRun(t, r); current.BackupSetID != before.BackupSetID {
		t.Error("a backup that nobody tested took the place of the one that was tested today")
	}
	status := loadStatus(t, r)
	if status.LastRun.Outcome != backup.OutcomeSucceeded || !status.LastRestoreTest.CompletedAt.Equal(before.Restore.CompletedAt) {
		t.Errorf("status = %+v, %+v", status.LastRun, status.LastRestoreTest)
	}
	if got := status.LastBackup.Untested; len(got) != 1 || got[0] != (backup.Gap{Part: backup.PartDatabases, Reason: backup.UntestedNoRoom}) {
		t.Errorf("not tested = %+v", got)
	}
}

// Something else fills the disk while a large database is written. PostgreSQL would stop with
// the last byte, so the file ends before that, and its room is there again for the rest.
func TestABackupStopsBeforeTheDiskIsFull(t *testing.T) {
	var full atomic.Bool
	src := &fakeSource{others: []string{"large", "small"}, onWrite: func(ctx context.Context, name string) error {
		if name != "large" {
			return nil
		}
		full.Store(true)
		defer full.Store(false)
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(20 * spaceCheckInterval):
			return errors.New("the disk is full, and nobody stopped the dump")
		}
	}}
	r := testRunner(t, src)
	r.sources = append(r.sources, fakeRedis())
	r.free = func(string) (int64, uint64, error) {
		if full.Load() {
			return spareBytes - 1, 1, nil
		}
		return 1 << 40, 1, nil
	}
	wantFailure(t, r, r.run(t.Context()), backup.FailureDiskFull)
	last := loadStatus(t, r).LastBackup
	if failed := last.FailedDatabases; len(failed) != 1 || failed[0].Name != "large" || failed[0].Reason != backup.ReasonDumpFailed || last.DatabaseCount != 2 || len(last.Without) != 0 {
		t.Errorf("status = %+v", last)
	}
	set := filepath.Join(r.catalogDir, setsName, loadCurrent(t, r).BackupSetID)
	if _, err := os.Lstat(filepath.Join(set, "postgres-0002.dump")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("half a dump is in the backup: %v", err)
	}
}

func TestDisabledRestoreTestGivesNoEvidence(t *testing.T) {
	r := testRunner(t, &fakeSource{testErr: errors.New("must not run")})
	r.restoreTest = false
	r.offHost = func(context.Context, string) error { return nil }
	manifest := mustRun(t, r)
	if got := gate(manifest); got.Allowed || got.Reason != "Restore evidence is missing or stale." {
		t.Fatalf("gate = %+v", got)
	}
}

func TestRetentionKeepsNewestVerifiedSet(t *testing.T) {
	src := &fakeSource{}
	r := testRunner(t, src)
	r.keep = days(2)
	verified := mustRun(t, r).BackupSetID
	src.testErr = errors.New("restore failed")
	for range 4 {
		if err := r.run(context.Background()); err == nil {
			t.Fatal("run succeeded")
		}
	}
	if names := setNames(t, r); len(names) != 5 {
		t.Fatalf("sets = %v, want all of the last two days", names)
	}
	ageSets(t, r, 3)
	if err := r.run(context.Background()); err == nil {
		t.Fatal("run succeeded")
	}
	names := setNames(t, r)
	if len(names) != 3 || !strings.Contains(strings.Join(names, " "), verified) {
		t.Fatalf("sets = %v, want the two newest and verified %s", names, verified)
	}
	foreign := filepath.Join(r.catalogDir, setsName, strings.Repeat("a", 32))
	if err := os.Mkdir(foreign, 0o700); err != nil {
		t.Fatal(err)
	}
	src.testErr = nil
	mustRun(t, r)
	ageSets(t, r, 3)
	mustRun(t, r)
	names = setNames(t, r)
	if len(names) != 3 || strings.Contains(strings.Join(names, " "), verified) {
		t.Fatalf("sets = %v, want two newest plus the foreign directory", names)
	}
	if _, err := os.Stat(foreign); err != nil {
		t.Fatalf("directory without a manifest was pruned: %v", err)
	}
}

// ageSets lets the time pass for all backups that are there.
func ageSets(t *testing.T, r *runner, days int) {
	t.Helper()
	for _, id := range setNames(t, r) {
		dir := filepath.Join(r.catalogDir, setsName, id)
		manifest, err := backup.ParseManifest(dir, manifestName)
		if err != nil {
			continue // a foreign one
		}
		manifest.CompletedAt = manifest.CompletedAt.AddDate(0, 0, -days)
		root, err := os.OpenRoot(dir)
		if err != nil {
			t.Fatal(err)
		}
		if err := errors.Join(writeJSON(root, manifestName, manifest, 0o600, nil, nil), root.Close()); err != nil {
			t.Fatal(err)
		}
	}
}

func TestLeftoversOfCrashedRunAreRemoved(t *testing.T) {
	r := testRunner(t, &fakeSource{})
	mustRun(t, r)
	partial := filepath.Join(r.catalogDir, setsName, partialPrefix+strings.Repeat("b", 32))
	if err := os.Mkdir(partial, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(partial, "postgres-0001.dump"), []byte("half"), 0o600); err != nil {
		t.Fatal(err)
	}
	mustRun(t, r)
	if _, err := os.Stat(partial); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("leftover remains: %v", err)
	}
}

func TestSecondRunIsRefused(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("the run lock is Linux only")
	}
	src := &fakeSource{}
	r := testRunner(t, src)
	src.onCapture = func() {
		if err := r.run(context.Background()); !errors.Is(err, ErrAlreadyRunning) {
			t.Errorf("second run = %v", err)
		}
		if status := loadStatus(t, r); status.LastRun.Outcome != backup.OutcomeRunning {
			t.Errorf("second run changed the status: %+v", status.LastRun)
		}
	}
	mustRun(t, r)
}

func TestSymlinksAreNotFollowed(t *testing.T) {
	outside := secureStagingRoot(t)
	victim := filepath.Join(outside, "victim")
	if err := os.WriteFile(victim, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	link := func(t *testing.T, target, name string) {
		t.Helper()
		if err := os.Symlink(target, name); err != nil {
			t.Skipf("symlinks are not available: %v", err)
		}
	}
	unharmed := func(t *testing.T) {
		t.Helper()
		if got, err := os.ReadFile(victim); err != nil || string(got) != "keep" {
			t.Fatalf("file outside the catalog changed: %q, %v", got, err)
		}
		if entries, _ := os.ReadDir(outside); len(entries) != 1 {
			t.Fatalf("directory outside the catalog changed: %v", entries)
		}
	}
	t.Run("catalog", func(t *testing.T) {
		r := testRunner(t, &fakeSource{})
		link(t, outside, r.catalogDir)
		if err := r.run(context.Background()); err == nil {
			t.Fatal("run used a symlinked catalog")
		}
		unharmed(t)
	})
	t.Run("sets", func(t *testing.T) {
		r := testRunner(t, &fakeSource{})
		if err := os.Mkdir(r.catalogDir, 0o700); err != nil {
			t.Fatal(err)
		}
		link(t, outside, filepath.Join(r.catalogDir, setsName))
		if err := r.run(context.Background()); err == nil {
			t.Fatal("run used a symlinked sets directory")
		}
		unharmed(t)
	})
	t.Run("files and old sets", func(t *testing.T) {
		r := testRunner(t, &fakeSource{})
		r.keep = days(1)
		mustRun(t, r)
		for _, name := range []string{currentName, backup.StatusName} {
			path := filepath.Join(r.catalogDir, name)
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
			link(t, victim, path)
		}
		for _, name := range []string{strings.Repeat("c", 32), partialPrefix + strings.Repeat("d", 32)} {
			link(t, outside, filepath.Join(r.catalogDir, setsName, name))
		}
		mustRun(t, r)
		unharmed(t)
	})
}
