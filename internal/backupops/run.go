package backupops

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"slices"
	"syscall"
	"time"

	"github.com/SSujitX/redgres/internal/backup"
	"github.com/SSujitX/redgres/internal/backupwork"
	"github.com/SSujitX/redgres/internal/release"
)

const (
	// spareBytes stays free on every disk a run writes to.
	spareBytes         = 256 << 20
	spaceCheckInterval = 250 * time.Millisecond
	// roomWait is how long the room of deleted backups may take to show.
	roomWait = 2 * time.Second

	// prepareTimeout is for looking at the services before anything is written.
	prepareTimeout = time.Hour
	// removeTimeout is for the removal of old backups after a run that was ended.
	// systemd kills it after two minutes.
	removeTimeout = time.Minute
	// databaseBytesPerS is what the slowest server that a backup has to work on gets
	// through. Limits grow with it: a fixed one would never let the largest database
	// pass, and that is the one that matters most.
	databaseBytesPerS = 2 << 20
)

func growing(base time.Duration, bytes int64) time.Duration {
	return base + time.Duration(bytes/databaseBytesPerS)*time.Second
}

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
	var busy *busyError
	switch {
	case errors.As(err, &busy), errors.Is(err, ErrAlreadyRunning): // for longer than this run waits
		return backup.FailureTimedOut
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

// roomError says how much is missing on the disk.
type roomError struct {
	where      string
	need, free int64
}

func (e *roomError) Error() string {
	return fmt.Sprintf("not enough free disk space for the %s: %d MiB needed, %d MiB free", e.where, e.need>>20, e.free>>20)
}
func (e *roomError) Unwrap() error { return syscall.ENOSPC }

// source is one service in the set. prepare runs before anything is written;
// scratch is a private directory removed at the end of the run.
//
// An error of capture or restoreTest is about the whole set. A single database
// that fails is recorded in the set instead. So is a source that part names: the databases
// are saved without it (ADR-034). For PostgreSQL part is empty.
type source interface {
	part() string
	prepare(ctx context.Context) (space, error)
	capture(ctx context.Context, set *backupSet, scratch string) error
	restoreTest(ctx context.Context, set *backupSet, scratch string, guarded guard) error
}

// guard runs one step of a restore test when there is room for need, and stops it before
// the disk is full. Its error is syscall.ENOSPC then, and the step says nothing about the
// backup.
type guard func(ctx context.Context, need int64, step func(context.Context) error) error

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
	keep        func() int // read when old backups go, for the owner can change it meanwhile
	restoreTest bool
	testLater   bool                                           // the test of this day belongs to another run
	remove      func(string) bool                              // which backup may go when there is no room; nil for any that the rule can spare
	offHost     func(ctx context.Context, setDir string) error // nil when not configured
	version     string
	by          backupwork.By
	owner       *account
	sources     []source
	scratchRoot string
	free        func(path string) (int64, uint64, error)
	deletedFile string  // backupwork.DeletedFile
	need        int64   // on the disk of the catalog, as estimated before the start
	needs       []int64 // the same of each source
	want        int64   // the same with the room for the restore test
	tested      bool    // the restore test came to a result
	unready     []error // of each source, what prepare said
	progress    *progress
	noted       func() error // whether this run could be noted, asked when there is room; nil for yes
	unsaved     bool         // the disk was too full to say in the status that this run began
	cutOff      func() bool  // the run ended because the server goes down; nil for never
	out         io.Writer
}

func (r *runner) logf(format string, args ...any) { fmt.Fprintf(r.out, format+"\n", args...) }

// run performs one backup and records its result in the status file. A second
// concurrent run returns ErrAlreadyRunning and leaves the first one's status.
//
// The status answers whether the server is backed up every day. A run by hand is in it
// with what it adds, never with a failure of its own: the last daily backup is as good
// as before.
func (r *runner) run(ctx context.Context) error {
	catalog, err := openCatalog(r.catalogDir, r.owner)
	if err != nil {
		return err
	}
	defer catalog.close()

	started := time.Now().UTC()
	status := r.lastStatus(started)
	before := status.LastRun
	status.LastRun = &backup.RunStatus{StartedAt: started, Outcome: backup.OutcomeRunning}
	byHand := r.by == backupwork.ByOwner
	if !byHand {
		// A disk without a free byte is no reason to end here: produce makes room.
		if err := catalog.saveStatus(status); errors.Is(err, syscall.ENOSPC) {
			r.unsaved = true
		} else if err != nil {
			return fmt.Errorf("write backup status: %w", err)
		}
	}
	good, err := r.produce(ctx, catalog, &status)
	if byHand && !good {
		return r.withCode(err)
	}
	if r.endRun(status.LastRun, err); byHand && err != nil {
		status.LastRun = before
	}
	err = r.withCode(err)
	if saveErr := catalog.saveStatus(status); saveErr != nil {
		err = errors.Join(err, fmt.Errorf("write backup status: %w", saveErr))
	}
	return err
}

func (r *runner) lastStatus(now time.Time) backup.Status {
	status, err := backup.LoadStatus(r.catalogDir, now)
	if err != nil {
		return backup.Status{}
	}
	return status
}

// code is what the console reads about a failure. A run that the server cut off is not one
// that somebody stopped.
func (r *runner) code(err error) string {
	code := failureCode(err)
	if code == backup.FailureCancelled && r.cutOff != nil && r.cutOff() {
		return backup.FailureInterrupted
	}
	return code
}

func (r *runner) endRun(run *backup.RunStatus, err error) {
	finished := time.Now().UTC()
	run.FinishedAt, run.Outcome, run.LimitSeconds = &finished, backup.OutcomeSucceeded, 0
	if err != nil {
		code := r.code(err)
		run.Outcome, run.FailureCode = backup.OutcomeFailed, &code
	}
}

func (r *runner) withCode(err error) error {
	if err == nil {
		return nil
	}
	return fmt.Errorf("%s: %w", r.code(err), err)
}

// missed records a daily run that could not begin because of cause.
func (r *runner) missed(started time.Time, cause error) error {
	cause = r.withCode(cause)
	catalog, err := openCatalog(r.catalogDir, r.owner)
	if err != nil {
		return errors.Join(cause, err)
	}
	defer catalog.close()
	status := r.lastStatus(started)
	status.LastRun = &backup.RunStatus{StartedAt: started}
	r.endRun(status.LastRun, cause)
	return errors.Join(cause, catalog.saveStatus(status))
}

// room says how much was needed and how much is free after a run that ended because
// the disk was full. When the estimate would have fitted, it needs more than what is
// free, or it would not have ended.
func (r *runner) room(err error) (need, free int64) {
	var room *roomError
	if errors.As(err, &room) {
		return room.need, room.free
	}
	free, _, err = r.free(r.catalogDir)
	if err != nil {
		return 0, 0
	}
	return max(r.need, free+spareBytes), free
}

// produce makes the backup. good says whether it is there and its restore test did not
// speak against all of it.
func (r *runner) produce(ctx context.Context, catalog *catalog, status *backup.Status) (good bool, err error) {
	if err := catalog.removeLeftovers(); err != nil {
		return false, failure(backup.FailureStorage, err)
	}
	if err := catalog.finishSets(); err != nil {
		r.logf("a backup that was cut off cannot be handed to the console: %v", err)
	}
	// A run that was cut off could not remove what is too old, and that room may be what
	// this one lacks.
	if _, _, err := catalog.prune(ctx, r.keep(), nil, nil); err != nil {
		r.logf("old backups cannot be removed: %v", err)
	}
	need, err := r.prepare(ctx)
	if err != nil {
		return false, err
	}
	limit := max(backup.MaxRunDuration, growing(2*time.Hour, 3*need.set)) // dump, test, copy
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	// Before anything is written, for on a full disk nothing can be.
	if err := r.makeRoom(ctx, catalog, need); err != nil {
		return false, err
	}
	if r.noted != nil {
		if err := r.noted(); err != nil {
			return false, err
		}
	}
	if longer := limit > backup.MaxRunDuration; r.by != backupwork.ByOwner && (longer || r.unsaved) {
		if longer {
			status.LastRun.LimitSeconds = int(limit.Seconds())
		}
		if err := catalog.saveStatus(*status); err != nil {
			return false, failure(backup.FailureStorage, err)
		}
	}
	// Other accounts must traverse the scratch directory to reach their own.
	scratch, err := r.makeScratch()
	if err != nil {
		return false, err
	}
	defer func() {
		if rmErr := os.RemoveAll(scratch); rmErr != nil && err == nil {
			err = failuref(backup.FailureStorage, "remove scratch directory: %w", rmErr)
		}
	}()
	if err := os.Chmod(scratch, 0o711); err != nil {
		return false, failure(backup.FailureStorage, err)
	}

	set, err := r.capture(ctx, catalog, scratch)
	if err != nil {
		return false, err
	}
	defer set.close()
	recordSet(status, set, nil)
	status.OffHost = backup.OffHostStatus{LastGoodAt: status.OffHost.LastGoodAt}
	r.logf("backup set %s: %d databases, %d bytes", set.id, status.LastBackup.DatabaseCount, set.sizeBytes())

	// The set is complete from here on. It is kept even when the restore test
	// fails, but only a set without a failed test becomes current. That a single
	// database or a part failed does not count: the set does not claim to hold it.
	testErr := r.testRestore(ctx, set, scratch, status)
	if err := set.describeTest(); err != nil {
		r.logf("what was not tested is not in the inventory: %v", err)
	}
	recordSet(status, set, nil)
	if err := set.writeManifest(); err != nil {
		return false, failure(backup.FailureStorage, err)
	}
	var offHostErr error
	if ctx.Err() == nil {
		// A set that failed the test is copied as well: if this server is lost,
		// it may be all there is. The set still belongs to root here, so nobody
		// can plant a link for the owner's command to follow.
		if offHostErr = r.copyOffHost(ctx, set, status); offHostErr != nil {
			status.OffHost.Failed = backup.OffHostCommandFailed
		}
	}
	if err := set.handOver(); err != nil {
		return false, failure(backup.FailureStorage, err)
	}
	if good = testErr == nil; good {
		// One that nothing has proved must not take the place of one from today that was
		// tested: the gate would close although nothing got worse.
		proved := set.manifest.Restore.Outcome == backup.RestoreOutcomeSucceeded
		if proved || !catalog.opensGate(set.manifest.Cluster.SystemIdentifier, time.Now()) {
			if err := catalog.publish(set); err != nil {
				return false, failure(backup.FailureStorage, err)
			}
		}
	}
	// Also after a run that was ended: each one leaves a complete backup.
	ended := ctx.Err()
	if ended != nil {
		ctx, cancel = context.WithTimeout(context.WithoutCancel(ctx), removeTimeout)
		defer cancel()
	}
	r.progress.at(backupwork.StepRemoving, 0, 0)
	removed, lastGood, pruneErr := catalog.prune(ctx, r.keep(), set, r.deletedSince)
	recordSet(status, set, lastGood)
	if len(removed) > 0 {
		r.logf("retention removed %d old sets", len(removed))
	}
	if pruneErr != nil {
		pruneErr = failure(backup.FailureRetention, pruneErr)
	}
	return good, errors.Join(testErr, set.failedErr(), offHostErr, pruneErr, ended)
}

// deletedSince notes when a run first misses a database that has a backup. The age of
// that backup would not do: it can be the last good one from long before the database was
// deleted. A date that is not known, or lies in the future, is today.
func (r *runner) deletedSince(names []string) map[string]time.Time {
	var known backupwork.DeletedList
	if err := readRecord(r.deletedFile, &known); err != nil && !errors.Is(err, fs.ErrNotExist) {
		r.logf("when databases were deleted is not known: %v", err)
	}
	now := time.Now().UTC()
	list := backupwork.DeletedList{Since: map[string]time.Time{}}
	for _, name := range names {
		at, ok := known.Since[name]
		if !ok || at.After(now) {
			at = now
		}
		list.Since[name] = at
	}
	if err := writeRecord(r.deletedFile, list); err != nil {
		r.logf("when databases were deleted cannot be written down, so their backups stay longer: %v", err)
	}
	return list.Since
}

func (r *runner) prepare(ctx context.Context) (need space, err error) {
	ctx, cancel := context.WithTimeout(ctx, prepareTimeout)
	defer cancel()
	r.unready, r.needs = make([]error, len(r.sources)), make([]int64, len(r.sources))
	for i, src := range r.sources {
		n, err := src.prepare(ctx)
		if err != nil {
			if src.part() == "" || ctx.Err() != nil {
				return space{}, err
			}
			r.unready[i] = err
			continue
		}
		r.needs[i] = n.set
		need.set += n.set
		need.scratch += n.scratch
	}
	if !r.restoreTest {
		need.scratch = 0
	}
	return need, nil
}

// recordSet describes the new set in the status. lastGood may still be unknown.
func recordSet(status *backup.Status, set *backupSet, lastGood map[string]time.Time) {
	last := backup.BackupStatus{
		CompletedAt: set.manifest.CompletedAt, SizeBytes: set.sizeBytes(),
		DatabaseCount:   len(set.artifacts(backup.ArtifactKindPostgresDatabase)),
		FailedDatabases: []backup.FailedDatabase{}, Without: set.without, Untested: set.untested,
	}
	for _, gap := range set.untested {
		if gap.Part == backup.PartDatabase { // its dump is there, and nothing is wrong with it
			last.DatabaseCount++
		}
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

// makeRoom compares worst-case estimates with free space before any write. Only the room
// for the backup itself is demanded: a backup that nobody could test is worth more than
// none. When it lacks, or the one for a restore test, the backups that stay only because
// they are of the last two days go first, the oldest at the head. When all of them would
// not be enough, none goes. So they never take the room of the next test, nor of the real
// databases that share the disk.
func (r *runner) makeRoom(ctx context.Context, catalog *catalog, need space) error {
	free, device, err := r.free(r.catalogDir)
	if err != nil {
		return failure(backup.FailureStorage, err)
	}
	_, scratchDevice, err := r.free(r.scratchRoot)
	if err != nil {
		return failure(backup.FailureStorage, err)
	}
	r.need = need.set + spareBytes
	if r.want = r.need; device == scratchDevice {
		r.want += need.scratch
	}
	if free < r.want {
		if device != scratchDevice {
			// Backups that go make no room there. When this fails, they would go for nothing.
			probe, err := r.makeScratch()
			if err != nil {
				return err
			}
			if err := os.Remove(probe); err != nil {
				return failure(backup.FailureStorage, err)
			}
		}
		rule, err := catalog.retention(r.keep(), nil, nil, time.Now())
		if err != nil {
			r.logf("old backups cannot be looked at: %v", err)
		}
		if r.remove != nil {
			rule.Spare = slices.DeleteFunc(rule.Spare, func(set backupwork.StoredSet) bool { return !r.remove(set.ID) })
		}
		// One that is being sent or downloaded frees nothing before that has ended. Then
		// the next ones follow.
		for spare := rule.Spare; ; {
			goes := backupwork.ForRoom(spare, free, r.need, r.want)
			if len(goes) == 0 {
				break
			}
			enough := free
			for _, set := range goes {
				if _, err := removeDirs(ctx, catalog.sets, nil, []string{set.ID}); err != nil {
					return failure(backup.FailureRetention, err)
				}
				r.logf("the backup %s of the last two days makes room for the new one", set.ID)
				enough += set.Bytes
			}
			spare = spare[len(goes):]
			if free, err = r.freeSoon(ctx, min(enough, r.want)); err != nil {
				return failure(backup.FailureStorage, err)
			}
		}
	}
	if free < r.need {
		return failure(backup.FailureDiskFull, &roomError{"backup catalog", r.need, free})
	}
	return nil
}

// makeScratch makes the private folder of this run. On a disk without a free byte systemd
// cannot make the private /var/tmp of the unit, and puts an empty one there that nobody can
// write to.
func (r *runner) makeScratch() (string, error) {
	dir, err := os.MkdirTemp(r.scratchRoot, "redgres-backup-")
	if errors.Is(err, syscall.EROFS) {
		if free, _, freeErr := r.free(r.catalogDir); freeErr == nil && free < r.need {
			return "", failure(backup.FailureDiskFull, &roomError{"backup catalog", r.need, free})
		}
	}
	if err != nil {
		return "", failure(backup.FailureStorage, err)
	}
	return dir, nil
}

// makesRoomIn reports whether backups that go leave their room to dir.
func (r *runner) makesRoomIn(dir string) bool {
	_, catalog, err := r.free(r.catalogDir)
	_, device, dirErr := r.free(dir)
	return err == nil && dirErr == nil && catalog == device
}

// freeSoon is what is free on the disk of the catalog, as soon as that is enough. XFS shows
// the room of a deleted file a moment later, and nobody must delete one more for that.
func (r *runner) freeSoon(ctx context.Context, enough int64) (int64, error) {
	for end := time.Now().Add(roomWait); ; time.Sleep(spaceCheckInterval) {
		free, _, err := r.free(r.catalogDir)
		if err != nil || free >= enough || ctx.Err() != nil || time.Now().After(end) {
			return free, err
		}
	}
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
	set.progress = r.progress
	set.watched = func(ctx context.Context, step func(context.Context) error) error {
		return r.watched(ctx, r.catalogDir, step)
	}
	set.manifest.Redgres = backup.RedgresIdentity{
		Version: r.version, CompatibilityPolicyRevision: release.CompatibilityPolicyRevision,
	}
	for i, src := range r.sources {
		others, err := len(set.manifest.Artifacts), r.unready[i]
		if err == nil && src.part() != "" {
			err = r.stillFits(r.needs[i])
		}
		if err == nil {
			err = src.capture(ctx, set, scratch)
		}
		if err != nil && (src.part() == "" || ctx.Err() != nil) {
			// The set is given up. The databases that failed are still named.
			return nil, errors.Join(err, set.failedErr())
		}
		if err != nil {
			set.leaveOut(src.part(), partReason(src.part(), err), others, err)
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	set.manifest.CompletedAt = time.Now().UTC()
	if inventory, err := r.inventory(set); err != nil {
		r.logf("this backup has no inventory, so only its databases that still exist can be restored: %v", err)
	} else if err := set.describe(inventory); err != nil {
		return nil, failure(backup.FailureStorage, err)
	}
	if err := set.writeManifest(); err != nil {
		return nil, failure(backup.FailureStorage, err)
	}
	if err := set.place(); err != nil {
		return nil, failure(backup.FailureStorage, err)
	}
	r.progress.complete(set.id)
	return set, nil
}

// stillFits looks at the room for a part once more, for something else can have taken it
// meanwhile. Redis writes its own dump, and nothing could stop it in the middle.
func (r *runner) stillFits(need int64) error {
	free, _, err := r.free(r.catalogDir)
	if err == nil && free < need+spareBytes {
		err = &roomError{"backup catalog", need + spareBytes, free}
	}
	return err
}

// partReason is the failure code for a part that is not in the set.
func partReason(part string, err error) string {
	var known *failureError
	switch {
	case errors.Is(err, syscall.ENOSPC):
		return backup.FailureDiskFull
	case part == backup.PartRecords:
		return backup.FailureSQLiteBackup
	case errors.As(err, &known) && known.code == backup.FailureRedisUnavailable:
		return known.code
	}
	return backup.FailureRedisBackup
}

func (r *runner) testRestore(ctx context.Context, set *backupSet, scratch string, status *backup.Status) error {
	switch {
	case !r.restoreTest:
		r.logf("restore test is turned off; this set does not open the DROP gate")
		set.leaveAllUntested(backup.UntestedTurnedOff)
		return nil
	case r.testLater:
		r.logf("saved without a restore test, which runs once a day")
		set.leaveAllUntested(backup.UntestedOnceADay)
		return nil
	}
	guarded := func(ctx context.Context, need int64, step func(context.Context) error) error {
		if free, _, err := r.free(scratch); err != nil {
			return err
		} else if free < need+spareBytes {
			return &roomError{"restore test in " + r.scratchRoot, need + spareBytes, free}
		}
		return r.watched(ctx, scratch, step)
	}
	var testErr error
	for _, src := range r.sources {
		if src.part() != "" && set.isWithout(src.part()) {
			continue
		}
		err := src.restoreTest(ctx, set, scratch, guarded)
		if ctx.Err() != nil {
			testErr = errors.Join(testErr, err)
			break
		}
		if src.part() == "" {
			testErr = err
		} else if err != nil {
			r.partUntested(set, src.part(), err)
		}
	}
	if errors.Is(ctx.Err(), context.Canceled) {
		return ctx.Err() // no evidence either way
	}
	if testErr == nil && set.noneTested() != "" {
		r.logf("isolated restore test left out: %s", set.noneTested())
		return nil
	}
	r.tested = true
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
	last := &backup.RestoreStatus{CompletedAt: now, Outcome: outcome}
	for _, src := range r.sources {
		if part := src.part(); part != "" && stillFails(set, part, status.LastRestoreTest) {
			last.Parts = append(last.Parts, part)
		}
	}
	status.LastRestoreTest = last
	r.logf("isolated restore test %s", outcome)
	return testErr
}

// stillFails reports whether a part did not restore when it was tested last: now, or before
// when this set is without it or had no room or memory for its test.
func stillFails(set *backupSet, part string, before *backup.RestoreStatus) bool {
	leftOut := set.isWithout(part)
	for _, gap := range set.untested {
		if gap.Part == part && gap.Reason == backup.ReasonRestoreFailed {
			return true
		}
		leftOut = leftOut || gap.Part == part
	}
	return leftOut && before != nil && slices.Contains(before.Parts, part)
}

// partUntested records why nothing proves that a part restores. The databases keep the
// result of their own test.
func (r *runner) partUntested(set *backupSet, part string, err error) {
	gap := backup.Gap{Part: part, Reason: backup.ReasonRestoreFailed}
	switch {
	case errors.Is(err, syscall.ENOSPC):
		gap.Reason = backup.UntestedNoRoom
	case errors.Is(err, errNoMemory):
		gap.Reason = backup.UntestedNoMemory
	default:
		set.partErrs = append(set.partErrs, failuref(backup.FailureRestoreTest, "isolated restore test of %s: %v", partNames[part], err))
	}
	r.logf("%s is saved but not proved by a restore: %v", partNames[part], err)
	set.untested = append(set.untested, gap)
}

// watched stops a step that writes to dir before the disk is full. Its error is
// syscall.ENOSPC then.
func (r *runner) watched(ctx context.Context, dir string, step func(context.Context) error) error {
	ctx, stop := context.WithCancelCause(ctx)
	ended := make(chan struct{})
	go func() {
		defer close(ended)
		r.watchSpace(ctx, dir, stop)
	}()
	err := step(ctx)
	stop(nil)
	<-ended // it must not look at the next step
	if cause := context.Cause(ctx); err != nil && errors.Is(cause, syscall.ENOSPC) {
		return cause
	}
	return err
}

// watchSpace stops a step when less than spareBytes is left. The space check before it is
// an estimate, something else can write meanwhile, code in a dump can write as much as it
// likes, and the real databases usually share this disk: PostgreSQL stops when it is full.
func (r *runner) watchSpace(ctx context.Context, dir string, stop context.CancelCauseFunc) {
	ticker := time.NewTicker(spaceCheckInterval)
	defer ticker.Stop()
	for {
		if free, _, err := r.free(dir); err == nil && free < spareBytes {
			stop(fmt.Errorf("stopped because only %d MiB of disk space was left: %w", free>>20, syscall.ENOSPC))
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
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
	r.progress.at(backupwork.StepCopying, 0, 0)
	limited, cancel := context.WithTimeout(ctx, growing(offHostTimeout, set.sizeBytes()))
	defer cancel()
	if err := r.offHost(limited, set.path()); err != nil {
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
	status.OffHost = backup.OffHostStatus{Completed: true, CopiedAt: &now, LastGoodAt: &now}
	r.logf("off-host copy completed")
	return nil
}
