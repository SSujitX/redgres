package backupops

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/SSujitX/redgres/internal/backup"
)

func copyNothing(context.Context, string) error { return nil }

func parseSet(t *testing.T, r *runner, id string) backup.Manifest {
	t.Helper()
	manifest, err := backup.ParseManifest(filepath.Join(r.catalogDir, setsName, id), manifestName)
	if err != nil {
		t.Fatal(err)
	}
	return manifest
}

// One database without a dump, or with one that does not restore, must neither
// be silent nor take the backup away from the others.
func TestADatabaseThatFailsLeavesTheOthersTheirBackup(t *testing.T) {
	src := &fakeSource{}
	r := testRunner(t, src)
	var copied []string
	r.offHost = func(_ context.Context, dir string) error {
		copied = append(copied, filepath.Base(dir))
		return nil
	}
	before := mustRun(t, r).BackupSetID
	src.others, src.closed, src.broken = []string{"good", "broken"}, []string{"closed"}, []string{"broken"}
	err := r.run(context.Background())
	wantFailure(t, r, err, backup.FailurePostgresBackup)
	for _, name := range []string{`"closed": it accepts no connections`, `"broken": pg_restore failed`} {
		if !strings.Contains(err.Error(), name) {
			t.Errorf("error does not say %s: %v", name, err)
		}
	}

	current := loadCurrent(t, r)
	if current.BackupSetID == before || len(copied) != 2 || copied[1] != current.BackupSetID {
		t.Fatalf("the new set was not copied and published: %s, %v", current.BackupSetID, copied)
	}
	for database, open := range map[string]bool{"app": true, "good": true, "broken": false, "closed": false} {
		if got := gateFor(current, database); got.Allowed != open {
			t.Errorf("gate for %s = %+v", database, got)
		}
		if err := backup.VerifyPostgresDatabaseArtifact(context.Background(), r.catalogDir, current, database); (err == nil) != open {
			t.Errorf("artifact of %s = %v", database, err)
		}
	}
	// The broken dump is still there for a rescue by hand.
	if !slices.ContainsFunc(current.Artifacts, func(a backup.Artifact) bool {
		return a.Kind == backup.ArtifactKindPostgresUnverified && a.Name == "broken"
	}) {
		t.Errorf("artifacts = %+v", current.Artifacts)
	}

	status := loadStatus(t, r)
	var failed []string
	for _, database := range status.LastBackup.FailedDatabases {
		failed = append(failed, database.Name+" "+database.Reason)
		if database.LastGoodAt != nil {
			t.Errorf("%s never had a good backup, but the status says %s", database.Name, database.LastGoodAt)
		}
	}
	if strings.Join(failed, ", ") != "closed no_connections, broken restore_failed" || status.LastBackup.DatabaseCount != 2 {
		t.Errorf("last backup = %+v", status.LastBackup)
	}
	if status.LastRestoreTest.Outcome != backup.OutcomeFailed || !status.OffHost.Completed {
		t.Errorf("status = %+v", status)
	}

	src.broken, src.closed = nil, nil
	mustRun(t, r)
	if failed := loadStatus(t, r).LastBackup.FailedDatabases; len(failed) != 0 {
		t.Errorf("failures of an earlier run are still shown: %+v", failed)
	}
}

func TestOnlyFailedRestoresHaveTheirOwnCode(t *testing.T) {
	r := testRunner(t, &fakeSource{others: []string{"broken"}, broken: []string{"broken"}})
	wantFailure(t, r, r.run(context.Background()), backup.FailureRestoreTest)
}

// The inventory was written before the test and names it. Without its dump the console
// could not make a file of this backup, and the other databases would not get away.
func TestARejectedDumpIsHandedOverAndProvesNothing(t *testing.T) {
	set := &backupSet{shared: []string{"a", "b"}}
	set.manifest.Artifacts = []backup.Artifact{
		{Kind: backup.ArtifactKindPostgresDatabase, Name: "app", Path: "a"},
		{Kind: backup.ArtifactKindPostgresDatabase, Name: "broken", Path: "b"},
	}
	set.reject("broken", errors.New("x"))
	if strings.Join(set.shared, " ") != "a b" || set.manifest.Artifacts[1].Kind != backup.ArtifactKindPostgresUnverified {
		t.Fatalf("shared = %v, %+v", set.shared, set.manifest.Artifacts)
	}
}

func TestRetentionKeepsTheLastGoodDumpOfAFailingDatabase(t *testing.T) {
	src := &fakeSource{others: []string{"mine"}}
	r := testRunner(t, src)
	r.keep, r.offHost = days(2), copyNothing
	good := mustRun(t, r)
	fails := func() {
		t.Helper()
		if err := r.run(context.Background()); err == nil {
			t.Fatal("run succeeded")
		}
	}
	src.broken = []string{"mine"}
	for range 3 {
		fails()
	}
	src.others, src.broken, src.closed = nil, nil, []string{"mine"}
	for range 4 {
		fails()
	}
	ageSets(t, r, 3)
	fails()
	if names := setNames(t, r); len(names) != 3 || !slices.Contains(names, good.BackupSetID) {
		t.Fatalf("sets = %v, want the two newest and %s", names, good.BackupSetID)
	}
	last, at := loadStatus(t, r).LastBackup.FailedDatabases, good.CompletedAt.AddDate(0, 0, -3)
	if len(last) != 1 || last[0].LastGoodAt == nil || !last[0].LastGoodAt.Equal(at) {
		t.Fatalf("failed = %+v, want the last good time %s", last, at)
	}

	src.closed = nil // it was dropped
	mustRun(t, r)
	ageSets(t, r, 3)
	mustRun(t, r)
	if names := setNames(t, r); len(names) != 3 || !slices.Contains(names, good.BackupSetID) {
		t.Fatalf("sets = %v, want the two newest and for a while %s", names, good.BackupSetID)
	}
}

// A database that never restored still has a dump that can be rescued by hand.
func TestRetentionKeepsTheOnlyDumpOfADatabase(t *testing.T) {
	src := &fakeSource{others: []string{"mine"}, broken: []string{"mine"}}
	r := testRunner(t, src)
	r.keep = days(1)
	if err := r.run(context.Background()); err == nil {
		t.Fatal("run succeeded")
	}
	only := loadCurrent(t, r).BackupSetID
	src.others, src.broken, src.closed = nil, nil, []string{"mine"}
	for range 3 {
		if err := r.run(context.Background()); err == nil {
			t.Fatal("run succeeded")
		}
		ageSets(t, r, 3)
	}
	if err := r.run(context.Background()); err == nil {
		t.Fatal("run succeeded")
	}
	if names := setNames(t, r); len(names) != 3 || !slices.Contains(names, only) {
		t.Fatalf("sets = %v, want the two newest and %s", names, only)
	}
	if parseSet(t, r, only).Artifacts == nil {
		t.Fatal("the kept set is empty")
	}
	if failed := loadStatus(t, r).LastBackup.FailedDatabases; len(failed) != 1 || failed[0].LastGoodAt != nil {
		t.Fatalf("a dump that did not restore is called good: %+v", failed)
	}
}

func TestOneDatabaseHasALimitOfItsOwn(t *testing.T) {
	wait := func(ctx context.Context) error {
		<-ctx.Done()
		return ctx.Err()
	}
	err := within(context.Background(), time.Millisecond, wait)
	if err == nil || errors.Is(err, context.DeadlineExceeded) || !strings.Contains(err.Error(), "stopped after") {
		t.Errorf("own limit = %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := within(ctx, time.Hour, wait); !errors.Is(err, context.Canceled) {
		t.Errorf("the end of the run = %v", err)
	}
	if err := within(context.Background(), time.Hour, func(context.Context) error { return nil }); err != nil {
		t.Errorf("finished in time = %v", err)
	}
}

// A fixed limit would never let the largest one pass.
func TestLimitsGrowWithWhatThereIsToCopy(t *testing.T) {
	for what, limit := range map[string]func(bytes int64) time.Duration{
		"dump":       func(n int64) time.Duration { return clusterDatabase{Bytes: n}.timeout() },
		"Redis save": func(n int64) time.Duration { return (&redisSource{memory: n}).saveLimit() },
		"Redis load": func(n int64) time.Duration { return (&redisSource{memory: n}).loadLimit() },
		"off-host copy": func(n int64) (left time.Duration) {
			r := testRunner(t, &fakeSource{})
			r.offHost = func(ctx context.Context, _ string) error {
				end, _ := ctx.Deadline()
				left = time.Until(end) + time.Second
				return nil
			}
			c, err := openCatalog(r.catalogDir, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer c.close()
			set, err := c.newSet()
			if err != nil {
				t.Fatal(err)
			}
			defer set.close()
			set.manifest.Artifacts = []backup.Artifact{{SizeBytes: n}}
			if err := errors.Join(set.place(), r.copyOffHost(t.Context(), set, &backup.Status{})); err != nil {
				t.Fatal(err)
			}
			return left
		},
	} {
		small, big, huge := limit(0), limit(100<<30), limit(4<<40)
		if small < 10*time.Minute || small > 7*time.Hour || big < small+10*time.Hour || huge < small+400*time.Hour {
			t.Errorf("%s: limits = %s, %s, %s", what, small, big, huge)
		}
	}
}
