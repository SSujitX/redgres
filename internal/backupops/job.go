package backupops

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/SSujitX/redgres/internal/backup"
	"github.com/SSujitX/redgres/internal/backupwork"
	"github.com/SSujitX/redgres/internal/hoststats"
)

const (
	// The daily run waits for a restore, which can take hours, but is over before
	// people work again. Whoever asked for one by hand sits in front of it.
	dailyWait = 6 * time.Hour
	ownerWait = time.Minute
	// stuckWait keeps systemd from starting the job without a break for a request
	// that cannot be removed.
	stuckWait = time.Minute
	// maxPause bounds a pause that was written while the clock was wrong.
	maxPause = 24 * time.Hour
	// timerStamp is touched by systemd whenever the timer is due, because the timer
	// is Persistent.
	timerStamp = "/var/lib/systemd/timers/stamp-redgres-backup.timer"

	backupCommand = "backup run"
)

// backupJob is one start of redgres-backup.service. The timer and the console start
// the same unit, so that two backups never run beside each other.
type backupJob struct {
	console     *account // may write the request and the stop file
	requestFile string
	stopFile    string
	runFile     string
	privateDir  string
	timerStamp  string
	dailyWait   time.Duration
	ownerWait   time.Duration
	stuckWait   time.Duration
	logf        func(format string, args ...any)
	// load reads the settings. It comes after the request was removed: while one is
	// there, systemd starts the job again, and settings can be broken for days.
	load func() (*runner, error)
}

func (j *backupJob) run(ctx context.Context) error {
	started := time.Now()
	var asked backupwork.BackupRequest
	err := takeRequest(j.requestFile, j.console, &asked)
	if errors.Is(err, fs.ErrNotExist) {
		return j.backUp(ctx, backupwork.ByTimer, randomID())
	}
	if err == nil {
		err = j.mayBegin(asked, started)
	}
	refused := err != nil
	if !refused {
		if err = j.backUp(ctx, backupwork.ByOwner, asked.ID); err == nil {
			return nil
		}
	}
	// When the server goes down, this one ends at once too, and the status says so.
	if j.dailyDue(started) {
		j.logf("not made: %v. The daily backup is due as well and begins", err)
		return j.backUp(ctx, backupwork.ByTimer, randomID())
	}
	if !refused {
		return err
	}
	j.logf("no backup is made: %v", err)
	if errors.Is(err, errStuck) {
		select {
		case <-ctx.Done():
		case <-time.After(j.stuckWait):
		}
	}
	return nil
}

// mayBegin checks a request once more. The console refuses the same before it writes
// one, but somebody else may have written it.
func (j *backupJob) mayBegin(asked backupwork.BackupRequest, now time.Time) error {
	if err := asked.Validate(); err != nil {
		return err
	}
	if err := inTime(asked.At, now); err != nil {
		return err
	}
	if until := j.last().PauseUntil; until != nil && until.After(now) && until.Before(now.Add(maxPause)) {
		return fmt.Errorf("the next one by hand can begin at %s", until.Format(time.RFC3339))
	}
	return nil
}

// last is what this file said about the run before. Without it nothing is known.
func (j *backupJob) last() (run backupwork.BackupRun) {
	if err := readRecord(j.runFile, &run); err != nil && !errors.Is(err, fs.ErrNotExist) {
		j.logf("the last run is not known: %v", err)
		return backupwork.BackupRun{}
	}
	return run
}

// dailyDue reports whether the timer was due since the last daily backup. While the job
// runs, systemd does not start it a second time, so the backup of that day would
// otherwise be missing without a word.
//
// status.json cannot answer this. It belongs to the application user, who could get a
// daily backup for every request that is refused.
func (j *backupJob) dailyDue(started time.Time) bool {
	info, err := os.Lstat(j.timerStamp)
	if err != nil {
		return false
	}
	served := j.last().DailyAt
	if served.IsZero() { // the first ones after an update from 1.4
		served = started.Add(-time.Minute)
	}
	due := info.ModTime()
	return due.After(served) && !due.After(time.Now())
}

// backUp makes one backup under the lock and tells the console about it. id is what
// the console stops it with.
func (j *backupJob) backUp(ctx context.Context, by backupwork.By, id string) error {
	r, err := j.load()
	if err != nil {
		return err
	}
	last := j.last()
	boot, _ := hoststats.Boot()
	p := &progress{path: j.runFile, logf: j.logf, run: backupwork.BackupRun{
		ID: id, By: by, StartedAt: time.Now().UTC(), Seconds: last.Seconds, PauseUntil: last.PauseUntil, DailyAt: last.DailyAt, BootID: boot,
	}}
	r.by, r.progress = by, p
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	go watchStop(ctx, j.stopFile, j.console, id, stop)

	release, err := j.lock(ctx, p)
	if errors.Is(err, ErrAlreadyRunning) {
		return err // the file is about that one
	}
	begun := err == nil
	if begun {
		p.run.StartedAt = time.Now().UTC()
		if by == backupwork.ByOwner { // counts also when the power goes
			p.run.PauseUntil = pause(p.run.StartedAt, 0)
		} else {
			p.run.DailyAt = p.run.StartedAt
		}
		if p.at(backupwork.StepPreparing, 0, 0); by == backupwork.ByOwner && p.lost {
			// The pause stands there alone. Without it the console gets one after another.
			err = failuref(backup.FailureStorage, "%s cannot be written", filepath.Base(j.runFile))
		} else {
			err = r.run(ctx)
		}
		release()
	} else if by == backupwork.ByTimer {
		p.run.DailyAt = p.run.StartedAt
		err = r.missed(p.run.StartedAt, err)
	}

	end := time.Now().UTC()
	took := end.Sub(p.run.StartedAt)
	p.run.EndedAt = &end
	if err != nil {
		p.run.Failed = failureCode(err)
	}
	if p.run.Failed == backup.FailureDiskFull {
		p.run.NeedBytes, p.run.FreeBytes = r.room(err)
	}
	if p.run.Backup != "" && ctx.Err() == nil {
		p.run.Seconds = max(1, int(took.Seconds()))
	}
	if begun && by == backupwork.ByOwner {
		p.run.PauseUntil = pause(end, took)
		if err == nil { // as good as a daily one
			p.run.DailyAt = end
		}
	}
	p.at("", 0, 0)
	if err == nil {
		j.logf("backup succeeded")
	}
	return err
}

func pause(from time.Time, took time.Duration) *time.Time {
	until := from.Add(max(backupwork.BackupPause, took))
	return &until
}

func (j *backupJob) lock(ctx context.Context, p *progress) (release func(), err error) {
	release, err = lockAs(ctx, j.privateDir, backupCommand, 0)
	var busy *busyError
	if !errors.As(err, &busy) {
		return release, err
	}
	if busy.by(backupCommand) {
		return nil, ErrAlreadyRunning
	}
	wait := j.ownerWait
	if p.run.By == backupwork.ByTimer {
		wait = j.dailyWait
	}
	j.logf("waiting for at most %s: %v", wait, err)
	p.at(backupwork.StepWaiting, 0, 0)
	return lockAs(ctx, j.privateDir, backupCommand, wait)
}
