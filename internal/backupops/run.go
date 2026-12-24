package backupops

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"syscall"
	"time"

	"github.com/SSujitX/redgres/internal/backup"
	"github.com/SSujitX/redgres/internal/release"
)

const (
	// spareBytes stays free on every disk a run writes to.
	spareBytes         = 256 << 20
	spaceCheckInterval = 250 * time.Millisecond
)

// failureError carries the allow-listed code recorded for a failed run.
type failureError struct {
	code string
	err  error
}

func (e *failureError) Error() string { return e.err.Error() }
func (e *failureError) Unwrap() error { return e.err }

func failure(code string, err error) error { return &failureError{code, err} }

func failuref(code, format string, args ...any) error {
	return failure(code, fmt.Errorf(format, args...))
}

func failureCode(err error) string {
	if errors.Is(err, context.Canceled) {
		return backup.FailureCancelled
	}
	var known *failureError
	if errors.As(err, &known) {
		err = known // of several failures, the first one counts
	}
	switch {
	case known != nil && known.code == backup.FailureOffHost: // its disk or time limit is not ours
		return known.code
	case errors.Is(err, syscall.ENOSPC):
		return backup.FailureDiskFull
	case known != nil && known.code == backup.FailureRestoreTest:
		return known.code
	case errors.Is(err, context.DeadlineExceeded):
		return backup.FailureTimedOut
	case known != nil:
		return known.code
	default:
		return backup.FailureStorage
	}
}

// space is what a source expects to write into the set and into scratch space.
type space struct{ set, scratch int64 }

// source is one service in the set. prepare runs before anything is written;
// scratch is a private directory removed at the end of the run.
//
// An error of capture or restoreTest is about the whole set. A single database
// that fails is recorded in the set instead.
type source interface {
	prepare(ctx context.Context) (space, error)
	capture(ctx context.Context, set *backupSet, scratch string) error
	restoreTest(ctx context.Context, set *backupSet, scratch string, guarded guard) error
}

// guard runs one step of a restore test and stops it before the disk is full.
type guard func(ctx context.Context, step func(context.Context) error) error

// within gives a step a time limit of its own. A step that reaches it failed
// like any other; only the limit of the whole run ends the run.
func within(ctx context.Context, limit time.Duration, step func(context.Context) error) error {
	limited, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	err := step(limited)
	if err != nil && ctx.Err() == nil && limited.Err() != nil {
		return fmt.Errorf("stopped after %s", limit)
	}
	return err
}

type runner struct {
	catalogDir  string
	keep        int
	restoreTest bool
	offHost     func(ctx context.Context, setDir string) error // nil when not configured
	version     string
	owner       *account
	sources     []source
	scratchRoot string
	free        func(path string) (int64, uint64, error)
	out         io.Writer
}

func (r *runner) logf(format string, args ...any) { fmt.Fprintf(r.out, format+"\n", args...) }

// run performs one backup and records its result in the status file. A second
// concurrent run returns ErrAlreadyRunning and leaves the first one's status.
func (r *runner) run(ctx context.Context) (err error) {
	ctx, cancel := context.WithTimeout(ctx, backup.MaxRunDuration)
	defer cancel()
	catalog, err := openCatalog(r.catalogDir, r.owner)
	if err != nil {
		return err
	}
	defer catalog.close()

	started := time.Now().UTC()
	status, statusErr := backup.LoadStatus(r.catalogDir, started)
	if statusErr != nil {
		status = backup.Status{}
	}
	status.LastRun = &backup.RunStatus{StartedAt: started, Outcome: backup.OutcomeRunning}
	if err := catalog.saveStatus(status); err != nil {
		return fmt.Errorf("write backup status: %w", err)
	}

	err = r.produce(ctx, catalog, &status)
	finished := time.Now().UTC()
	status.LastRun.FinishedAt = &finished
	status.LastRun.Outcome = backup.OutcomeSucceeded
	if err != nil {
		code := failureCode(err)
		status.LastRun.Outcome, status.LastRun.FailureCode = backup.OutcomeFailed, &code
		err = fmt.Errorf("%s: %w", code, err)
	}
	if saveErr := catalog.saveStatus(status); saveErr != nil {
		err = errors.Join(err, fmt.Errorf("write backup status: %w", saveErr))
	}
	return err
}

func (r *runner) produce(ctx context.Context, catalog *catalog, status *backup.Status) (err error) {
	if err := catalog.removeLeftovers(); err != nil {
		return failure(backup.FailureStorage, err)
	}
	var need space
	for _, src := range r.sources {
		n, err := src.prepare(ctx)
		if err != nil {
			return err
		}
		need.set += n.set
		need.scratch += n.scratch
	}
	// Other accounts must traverse the scratch directory to reach their own.
	scratch, err := os.MkdirTemp(r.scratchRoot, "redgres-backup-")
	if err != nil {
		return failure(backup.FailureStorage, err)
	}
	defer func() {
		if rmErr := os.RemoveAll(scratch); rmErr != nil && err == nil {
			err = failuref(backup.FailureStorage, "remove scratch directory: %w", rmErr)
		}
	}()
	if err := os.Chmod(scratch, 0o711); err != nil {
		return failure(backup.FailureStorage, err)
	}
	if err := r.checkSpace(need, scratch); err != nil {
		return err
	}

	set, err := r.capture(ctx, catalog, scratch)
	if err != nil {
		return err
	}
	defer set.close()
	recordSet(status, set, nil)
	status.OffHost = backup.OffHostStatus{}
	r.logf("backup set %s: %d databases, %d bytes", set.id, status.LastBackup.DatabaseCount, set.sizeBytes())

	// The set is complete from here on. It is kept even when the restore test
	// fails, but only a set without a failed test becomes current. That a single
	// database failed does not count: the set does not claim to hold it.
	testErr := r.testRestore(ctx, set, scratch, status)
	recordSet(status, set, nil)
	if err := set.writeManifest(); err != nil {
		return failure(backup.FailureStorage, err)
	}
	var offHostErr error
	if ctx.Err() == nil {
		// A set that failed the test is copied as well: if this server is lost,
		// it may be all there is. The set still belongs to root here, so nobody
		// can plant a link for the owner's command to follow.
		offHostErr = r.copyOffHost(ctx, set, status)
	}
	if err := set.handOver(); err != nil {
		return failure(backup.FailureStorage, err)
	}
	if testErr == nil {
		if err := catalog.publish(set); err != nil {
			return failure(backup.FailureStorage, err)
		}
	}
	if err := errors.Join(testErr, offHostErr); err != nil && ctx.Err() != nil {
		return err
	}
	removed, lastGood, pruneErr := catalog.prune(ctx, r.keep, set)
	recordSet(status, set, lastGood)
	if len(removed) > 0 {
		r.logf("retention removed %d old sets", len(removed))
	}
	if pruneErr != nil {
		pruneErr = failure(backup.FailureRetention, pruneErr)
	}
	return errors.Join(testErr, set.failedErr(), offHostErr, pruneErr)
}

// recordSet describes the new set in the status. lastGood may still be unknown.
func recordSet(status *backup.Status, set *backupSet, lastGood map[string]time.Time) {
	last := backup.BackupStatus{
		CompletedAt: set.manifest.CompletedAt, SizeBytes: set.sizeBytes(),
		DatabaseCount:   len(set.artifacts(backup.ArtifactKindPostgresDatabase)),
		FailedDatabases: []backup.FailedDatabase{},
	}
	for _, database := range set.failed {
		entry := backup.FailedDatabase{Name: database.name, Reason: database.reason}
		if at, ok := lastGood[database.name]; ok {
			entry.LastGoodAt = &at
		}
		last.FailedDatabases = append(last.FailedDatabases, entry)
	}
	status.LastBackup = &last
}

// checkSpace compares worst-case estimates with free space before any write.
func (r *runner) checkSpace(need space, scratch string) error {
	if !r.restoreTest {
		need.scratch = 0
	}
	setFree, setDevice, err := r.free(r.catalogDir)
	if err != nil {
		return failure(backup.FailureStorage, err)
	}
	scratchFree, scratchDevice, err := r.free(scratch)
	if err != nil {
		return failure(backup.FailureStorage, err)
	}
	if setDevice == scratchDevice {
		need.set += need.scratch
		need.scratch = 0
	}
	for _, check := range []struct {
		where      string
		need, free int64
	}{{"backup catalog", need.set + spareBytes, setFree}, {"restore test in /var/tmp", need.scratch + spareBytes, scratchFree}} {
		if check.free < check.need {
			return failuref(backup.FailureDiskFull, "not enough free disk space for the %s: %d MiB needed, %d MiB free",
				check.where, check.need>>20, check.free>>20)
		}
	}
	return nil
}

func (r *runner) capture(ctx context.Context, catalog *catalog, scratch string) (_ *backupSet, err error) {
	set, err := catalog.newSet()
	if err != nil {
		return nil, failure(backup.FailureStorage, err)
	}
	defer func() {
		if err != nil {
			err = errors.Join(err, set.close())
		}
	}()
	set.manifest.Redgres = backup.RedgresIdentity{
		Version: r.version, CompatibilityPolicyRevision: release.CompatibilityPolicyRevision,
	}
	for _, src := range r.sources {
		if err := src.capture(ctx, set, scratch); err != nil {
			// The set is given up. The databases that failed are still named.
			return nil, errors.Join(err, set.failedErr())
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	set.manifest.CompletedAt = time.Now().UTC()
	if err := set.writeManifest(); err != nil {
		return nil, failure(backup.FailureStorage, err)
	}
	if err := set.place(); err != nil {
		return nil, failure(backup.FailureStorage, err)
	}
	return set, nil
}

func (r *runner) testRestore(ctx context.Context, set *backupSet, scratch string, status *backup.Status) error {
	if !r.restoreTest {
		r.logf("restore test is turned off; this set does not open the DROP gate")
		return nil
	}
	guarded := func(ctx context.Context, step func(context.Context) error) error {
		ctx, stop := context.WithCancelCause(ctx)
		defer stop(nil)
		go r.watchSpace(ctx, scratch, stop)
		err := step(ctx)
		if cause := context.Cause(ctx); err != nil && errors.Is(cause, syscall.ENOSPC) {
			return cause
		}
		return err
	}
	var testErr error
	for _, src := range r.sources {
		if testErr = src.restoreTest(ctx, set, scratch, guarded); testErr != nil {
			break
		}
	}
	if errors.Is(ctx.Err(), context.Canceled) {
		return ctx.Err() // no evidence either way
	}
	outcome := backup.RestoreOutcomeSucceeded
	if testErr != nil {
		outcome = backup.RestoreOutcomeFailed
		testErr = failuref(backup.FailureRestoreTest, "isolated restore test: %w", testErr)
	}
	now := time.Now().UTC()
	set.manifest.Restore = backup.RestoreEvidence{Isolated: testErr == nil, Outcome: outcome, BackupSetID: set.id, CompletedAt: now}
	// The manifest speaks for the dumps it still calls good, the status for all.
	for _, database := range set.failed {
		if database.reason == backup.ReasonRestoreFailed {
			outcome = backup.RestoreOutcomeFailed
		}
	}
	status.LastRestoreTest = &backup.RestoreStatus{CompletedAt: now, Outcome: outcome}
	r.logf("isolated restore test %s", outcome)
	return testErr
}

// watchSpace stops the restore test when less than spareBytes is left. The space
// check before the run is an estimate, code in a dump can write as much as it
// likes, and the real databases usually share this disk.
func (r *runner) watchSpace(ctx context.Context, scratch string, stop context.CancelCauseFunc) {
	ticker := time.NewTicker(spaceCheckInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if free, _, err := r.free(scratch); err == nil && free < spareBytes {
				stop(fmt.Errorf("stopped because only %d MiB of disk space was left: %w", free>>20, syscall.ENOSPC))
				return
			}
		}
	}
}

func (r *runner) copyOffHost(ctx context.Context, set *backupSet, status *backup.Status) error {
	if r.offHost == nil {
		return nil
	}
	if !set.inPlace() {
		return failuref(backup.FailureOffHost, "backup set was moved before the off-host copy")
	}
	if err := r.offHost(ctx, set.path()); err != nil {
		return failure(backup.FailureOffHost, err)
	}
	if !set.inPlace() {
		return failuref(backup.FailureOffHost, "backup set was moved during the off-host copy")
	}
	now := time.Now().UTC()
	set.manifest.OffHost = backup.OffHost{Completed: true, CopiedAt: now}
	if err := set.writeManifest(); err != nil {
		return failure(backup.FailureStorage, err)
	}
	status.OffHost = backup.OffHostStatus{Completed: true, CopiedAt: &now}
	r.logf("off-host copy completed")
	return nil
}
