package backupops

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"slices"
	"sync"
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
	schedule    schedule
	dailyWait   time.Duration
	ownerWait   time.Duration
	stuckWait   time.Duration
	logf        func(format string, args ...any)
	// goesDown says whether the server goes down when systemd ends this job. Otherwise
	// somebody stopped the job itself.
	goesDown func() bool
	// load reads the settings. It comes after the request was removed: while one is
	// there, systemd starts the job again, and settings can be broken for days.
	load func() (*runner, error)
	// sendAway asks for a copy of a complete backup at the place that the owner chose
	// (ADR-030). It does not wait for it.
	sendAway func(ctx context.Context, id string)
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
		if err = j.backUp(ctx, backupwork.ByOwner, asked.ID, asked.Remove...); err == nil {
			return nil
		}
	}
	// When the server goes down, this one ends at once too, and the status says so.
	if j.schedule.due(time.Now(), j.last().DailyAt) {
		j.logf("not made: %v. An automatic backup is due as well and begins", err)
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

func (j *backupJob) last() backupwork.BackupRun { return lastRun(j.runFile, j.logf) }

// backUp makes one backup under the lock and tells the console about it. id is what
// the console stops it with. One by hand removes no backup of the last two days to make
// room, except those in remove, which the owner has seen.
func (j *backupJob) backUp(ctx context.Context, by backupwork.By, id string, remove ...string) error {
	last := j.last()
	r, err := j.load()
	if err != nil {
		if by == backupwork.ByTimer {
			// Otherwise it would be due again every half hour, until somebody has put
			// the settings right.
			last.DailyAt = time.Now().UTC()
			if unwritten := writeRecord(j.runFile, last); unwritten != nil {
				err = errors.Join(err, unwritten, j.schedule.seen(last.DailyAt))
			}
		}
		return err
	}
	boot, _ := hoststats.Boot()
	p := &progress{path: j.runFile, logf: j.logf, run: backupwork.BackupRun{
		ID: id, By: by, StartedAt: time.Now().UTC(), Seconds: last.Seconds, PauseUntil: last.PauseUntil, DailyAt: last.DailyAt,
		TestedAt: last.TestedAt, LeastBytes: last.LeastBytes, WantBytes: last.WantBytes, BootID: boot,
	}}
	r.by, r.progress = by, p
	if by == backupwork.ByOwner {
		r.remove = func(id string) bool { return slices.Contains(remove, id) }
	}
	service := ctx // ends when systemd wants it to, and ctx also when the owner does
	r.cutOff = sync.OnceValue(func() bool { return service.Err() != nil && j.goesDown() })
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
			// In the time zone of the server: the owner chose the time in it.
			r.testLater = !j.schedule.chosen().TestDue(p.run.StartedAt.Local(), last.TestedAt)
		}
		r.noted = func() error {
			if p.lost {
				p.save()
			}
			if p.lost {
				return j.unwritten(by, p.run.StartedAt)
			}
			return nil
		}
		p.at(backupwork.StepPreparing, 0, 0)
		if err = r.noted(); p.full && r.makesRoomIn(filepath.Dir(p.path)) {
			err = nil // the run makes room first, and asks again then
		}
		if err == nil {
			err = r.run(ctx)
		} else if by == backupwork.ByTimer {
			err = r.missed(p.run.StartedAt, err)
		}
		release()
	} else if by == backupwork.ByTimer {
		// It did not begin, so it is still due, unless the owner has ended the wait.
		if ctx.Err() != nil && service.Err() == nil {
			p.run.DailyAt = p.run.StartedAt
		}
		err = r.missed(p.run.StartedAt, err)
	}

	end := time.Now().UTC()
	took := end.Sub(p.run.StartedAt)
	p.run.EndedAt = &end
	if err != nil {
		p.run.Failed = r.code(err)
	}
	if by == backupwork.ByTimer && p.run.Failed == backup.FailureInterrupted {
		p.run.DailyAt = last.DailyAt // nobody wanted it to end, so it is made after the start
	}
	if p.run.Failed == backup.FailureDiskFull {
		p.run.NeedBytes, p.run.FreeBytes = r.room(err)
	}
	if r.want > 0 {
		p.run.LeastBytes, p.run.WantBytes = r.need, r.want
	}
	if r.tested {
		p.run.TestedAt = p.run.StartedAt
	}
	if p.run.Backup != "" && ctx.Err() == nil && !r.testLater { // as long as the next one by hand
		p.run.Seconds = max(1, int(took.Seconds()))
	}
	if begun && by == backupwork.ByOwner {
		p.run.PauseUntil = pause(end, took)
		var room *roomError
		if errors.As(err, &room) && p.run.Backup == "" {
			// Nothing was written, and the owner may now say what can go.
			p.run.PauseUntil = &end
		}
		if err == nil { // as good as a daily one
			p.run.DailyAt = end
		}
	}
	p.at("", 0, 0)
	if err == nil {
		j.logf("backup succeeded")
	}
	// The lock is free by now: a copy can take a day, and no backup waits for one. What
	// becomes of it is no part of this run.
	if p.run.Backup != "" && j.sendAway != nil {
		j.sendAway(context.WithoutCancel(ctx), p.run.Backup)
	}
	return err
}

// unwritten decides about a backup whose record cannot be written. The pause after one by
// hand stands there alone, and without it the console gets one after another. When an
// automatic one began can be noted elsewhere. Where that fails too, there is one every
// half hour, so none is made.
func (j *backupJob) unwritten(by backupwork.By, began time.Time) error {
	if by == backupwork.ByTimer {
		err := j.schedule.seen(began)
		if err == nil {
			return nil
		}
		return failuref(backup.FailureStorage, "nothing can be noted on this server: %w", err)
	}
	return failuref(backup.FailureStorage, "%s cannot be written", filepath.Base(j.runFile))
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
