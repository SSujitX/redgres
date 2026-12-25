package backupops

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"syscall"
	"time"

	"github.com/SSujitX/redgres/internal/backupwork"
	"github.com/SSujitX/redgres/internal/config"
	"github.com/SSujitX/redgres/internal/hoststats"
	"github.com/SSujitX/redgres/internal/hostsystem"
	"github.com/SSujitX/redgres/internal/postgresadmin"
	"github.com/jackc/pgx/v5/pgconn"
)

const (
	restoreCommand = "restore" // what the other jobs read as the holder of the lock

	jobWait    = 2 * time.Hour    // for the backup under way
	serverWait = 30 * time.Minute // for updates of the server and of Redgres
	bootWait   = 5 * time.Minute  // for PostgreSQL after a start of the server
	killedWait = 5 * time.Second  // a program that a killed job was just starting keeps its locks for a moment
	idlePoll   = 2 * time.Second
	stuckPause = time.Minute
	jobTries   = 10

	// Held by redgres-care.service, and by the installer, an upgrade and a rollback for
	// as long as they work.
	careLock    = "/run/redgres-care/lock"
	releaseLock = "/run/redgres-release/lock"
)

// settleTime is how long applications have to connect again before PgBouncer gets its
// usual settings back.
var settleTime = 3 * time.Second

// restoreJob does what the console asks for in backupwork.RestoreRequestFile. Nothing
// in a request is trusted: the console says what the owner wants, and the job looks
// for itself whether that can be done.
type restoreJob struct {
	cfg        config.Config
	log        *slog.Logger
	policy     postgresadmin.Policy
	console    *account
	postgres   *account
	sandbox    *account
	family     hostsystem.Family
	executable string
	boot       string

	server  *server
	redis   *redisRestorer
	run     backupwork.RestoreRun
	journal journal
	kept    []backupwork.Kept
	held    heldList
	all     *everything // while a restore of everything runs
	// lastStop ends the time in which the owner can stop the run.
	lastStop func() error
}

// RunRestoreJob brings to an end what the last run left open, and then answers requests
// until there is none.
func RunRestoreJob(ctx context.Context, settings func() (config.Config, error), log *slog.Logger) error {
	if runtime.GOOS != "linux" || os.Geteuid() != 0 {
		return errors.New("the restore job must run as root on the Linux host; systemd starts it through redgres-restore.path")
	}
	cfg, err := settings()
	var j *restoreJob
	if err == nil {
		j, err = newRestoreJob(cfg, log)
	}
	if err != nil {
		rest(ctx) // the path unit starts the job again for as long as the request is there
		return err
	}
	for try := 1; ; try++ {
		if err = j.serve(ctx); err == nil || ctx.Err() != nil || try == jobTries {
			return err
		}
		// Something may be left to finish or to clean up, and nobody else would start the
		// job for that.
		log.Error("the job cannot go on and tries again", "error", err)
		rest(ctx)
	}
}

func rest(ctx context.Context) {
	select {
	case <-ctx.Done():
	case <-time.After(stuckPause):
	}
}

func newRestoreJob(cfg config.Config, log *slog.Logger) (*restoreJob, error) {
	j := &restoreJob{cfg: cfg, log: log, policy: postgresadmin.NewPolicy(cfg), family: hostsystem.Read(""), redis: newRedisRestorer(cfg)}
	j.boot, _ = hoststats.Boot()
	var err error
	if j.console, err = lookupAccount(appOSUser); err != nil {
		return nil, err
	}
	if j.postgres, err = lookupAccount(postgresOSUser); err != nil {
		return nil, err
	}
	if j.sandbox, err = restoreAccount(); err != nil {
		return nil, err
	}
	if j.executable, err = os.Executable(); err != nil {
		return nil, errors.New("cannot locate the redgres executable")
	}
	return j, ensurePrivateDir(backupwork.PrivateDir)
}

func (j *restoreJob) serve(ctx context.Context) error {
	// A second job, started by hand, would take what the first is doing for something left
	// open. So it does nothing for as long as that one holds the folder.
	private, err := os.Open(backupwork.PrivateDir)
	if err != nil {
		return err
	}
	defer private.Close()
	for deadline := time.Now().Add(killedWait); ; time.Sleep(50 * time.Millisecond) {
		if err := lockFile(private); err == nil {
			break
		} else if !errors.Is(err, errLocked) || time.Now().After(deadline) {
			return fmt.Errorf("be the only restore job: %w", err)
		}
	}
	for ctx.Err() == nil {
		if err := j.recover(ctx); err != nil {
			return fmt.Errorf("end what the last run left open: %w", err)
		}
		if err := j.everything(ctx); err != nil {
			return fmt.Errorf("restore everything: %w", err)
		}
		var req backupwork.Request
		switch err := takeRequest(backupwork.RestoreRequestFile, j.console, &req); {
		case errors.Is(err, fs.ErrNotExist):
			return nil
		case errors.Is(err, errStuck):
			return err
		case err != nil:
			j.log.Warn("a request was refused", "error", err)
			continue
		}
		if err := inTime(req.At, time.Now()); err != nil || req.ID == j.run.ID {
			j.log.Warn("a request was left alone", "error", err)
			continue
		}
		if err := req.Validate(); err != nil {
			if backupwork.ValidID(req.ID) {
				j.start(backupwork.Request{ID: req.ID, At: req.At})
				j.end(failed(backupwork.FailedInvalid, err))
			}
			continue
		}
		j.answer(ctx, req)
	}
	return nil
}

func (j *restoreJob) start(req backupwork.Request) {
	j.run = backupwork.RestoreRun{Request: req, StartedAt: time.Now().UTC(), BootID: j.boot}
}

// answer does one request. What it made for itself is gone afterwards, or the journal
// is still there and says what is left to do.
func (j *restoreJob) answer(ctx context.Context, req backupwork.Request) {
	j.start(req)
	j.run.CanStop = true
	j.step(backupwork.StepWaiting)
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	watching, unwatch := context.WithCancel(ctx)
	watched := make(chan struct{})
	go func() {
		defer close(watched)
		watchStop(watching, backupwork.StopFile, j.console, req.ID, func() { cancel(failedf(backupwork.FailedStopped, "the owner ended it")) })
	}()
	j.lastStop = func() error {
		unwatch()
		<-watched
		if ctx.Err() != nil {
			return context.Cause(ctx)
		}
		j.run.CanStop = false
		j.publish()
		return nil
	}
	defer unwatch()

	release, err := j.lock(ctx)
	if err == nil {
		defer release()
		err = j.act(ctx, req)
	}
	if err != nil && ctx.Err() != nil {
		err = context.Cause(ctx)
	}
	unwatch()
	<-watched
	switch {
	case j.journal.Run.ID == "":
		j.end(err)
	case err == nil:
		j.end(nil)
		j.closeJournal()
	default:
		j.run.CanStop = false
		j.step(backupwork.StepCleaning)
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*cleanTime)
		defer cancel()
		if openErr := j.conclude(ctx, err); openErr != nil {
			j.log.Error("the run left something open; the next start of the job goes on with it", "error", openErr)
			j.end(err)
		}
	}
}

func (j *restoreJob) act(ctx context.Context, req backupwork.Request) error {
	if req.What == backupwork.WhatRedis {
		return j.restoreRedis(ctx, req)
	}
	i := -1
	if req.Action != backupwork.Restore {
		for n, k := range j.kept {
			if k.ID == req.Kept {
				i = n
			}
		}
		if i < 0 {
			return failedf(backupwork.FailedKept, "there is no kept one with this number")
		}
		if j.kept[i].What == backupwork.WhatRedis {
			if req.Action == backupwork.Forget {
				return j.forgetRedis(ctx, j.kept[i])
			}
			return j.exchangeRedis(ctx, j.kept[i])
		}
	}
	if err := j.openPostgres(ctx, 0); err != nil {
		return err
	}
	defer j.closePostgres()
	kept := backupwork.Kept{}
	if i >= 0 {
		kept = j.kept[i]
	}
	if err := j.checkKept(ctx); err != nil {
		return err
	}
	switch req.Action {
	case backupwork.Forget:
		return j.forget(ctx, kept)
	case backupwork.Exchange:
		return j.exchange(ctx, kept)
	}
	return j.restore(ctx, req)
}

// lock waits until no other job works and nothing is installed. The lists of what is
// kept can only be read then.
func (j *restoreJob) lock(ctx context.Context) (release func(), err error) {
	unlock, err := lockAs(ctx, backupwork.PrivateDir, restoreCommand, jobWait)
	if err != nil {
		var busy *busyError
		if errors.As(err, &busy) {
			return nil, failed(backupwork.FailedBusy, err)
		}
		return nil, err
	}
	if err = j.untilQuiet(ctx); err == nil {
		err = j.readKept()
	}
	if err != nil {
		unlock()
		return nil, err
	}
	return unlock, nil
}

// untilQuiet waits for updates of the server and of Redgres that are under way.
func (j *restoreJob) untilQuiet(ctx context.Context) error {
	deadline := time.Now().Add(serverWait)
	for _, path := range []string{careLock, releaseLock} {
		for {
			held, err := isLocked(path)
			if err != nil {
				return err
			}
			if !held {
				break
			}
			if time.Now().After(deadline) {
				return failedf(backupwork.FailedBusy, "%s is still locked", path)
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(idlePoll):
			}
		}
	}
	return nil
}

func (j *restoreJob) readKept() error {
	var list backupwork.KeptList
	j.kept, j.held = nil, heldList{}
	if err := readIfThere(backupwork.KeptFile, &list); err != nil {
		return err
	}
	j.kept = list.Kept
	return readIfThere(heldFile, &j.held)
}

// isLocked says whether somebody holds the lock in a file. Without the file nobody
// ever did.
func isLocked(path string) (bool, error) {
	file, err := os.OpenFile(path, os.O_RDONLY|openNoFollow, 0)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer file.Close() // and with it the lock
	err = lockFile(file)
	if errors.Is(err, errLocked) {
		return true, nil
	}
	return false, err
}

// openPostgres signs in, and after a start of the server waits until that is possible.
func (j *restoreJob) openPostgres(ctx context.Context, wait time.Duration) error {
	for deadline := time.Now().Add(wait); ; {
		source := &postgresSource{as: j.postgres, port: j.cfg.PostgresPort, family: j.family, adminDB: "postgres"}
		s, err := openServer(ctx, source, j.cfg.PostgresPasswordFile)
		if err == nil {
			j.server = s
			return nil
		}
		if time.Now().After(deadline) {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(idlePoll):
		}
	}
}

func (j *restoreJob) closePostgres() {
	if j.server != nil {
		j.server.close()
		j.server = nil
	}
}

// recover brings to an end what a power cut or a kill left open. Applications may be
// waiting in PgBouncer, so that comes before everything else, also before the lock.
func (j *restoreJob) recover(ctx context.Context) error {
	j.journal, j.run = journal{}, backupwork.RestoreRun{}
	if err := os.RemoveAll(filepath.Join(backupwork.PrivateDir, "restore")); err != nil { // see workDir
		return err
	}
	if err := readIfThere(journalFile, &j.journal); err != nil {
		return err
	}
	if err := readIfThere(backupwork.RestoreRunFile, &j.run); err != nil {
		j.log.Warn("the record of the last run cannot be read", "error", err)
		j.run = backupwork.RestoreRun{}
	}
	if j.journal.Run.ID == "" {
		if j.run.ID != "" && j.run.EndedAt == nil && j.run.What != backupwork.WhatEverything {
			j.end(failedf(backupwork.FailedInterrupted, "the run did not get to its end"))
		}
		return nil
	}
	j.log.Info("the last run was cut off", "action", j.journal.Run.Action, "id", j.journal.Run.ID)
	if j.journal.Paused != "" {
		j.openPool(ctx, j.journal.Paused)
	}
	release, err := lockAs(ctx, backupwork.PrivateDir, restoreCommand, jobWait)
	if err != nil {
		return err
	}
	defer release()
	if err := j.readKept(); err != nil {
		return err
	}
	j.run = j.journal.Run
	if j.run.What == backupwork.WhatEverything { // this was one database of it, and it goes on
		if _, err := j.settle(ctx); err != nil {
			return err
		}
		j.closeJournal()
		return nil
	}
	return j.conclude(ctx, failedf(backupwork.FailedInterrupted, "the run was cut off"))
}

// conclude ends a run that did not come to its end. After an error of its own the
// journal is still there.
func (j *restoreJob) conclude(ctx context.Context, why error) error {
	happened, err := j.settle(ctx)
	if err != nil {
		return err
	}
	if happened {
		why = nil
	}
	j.end(why)
	j.closeJournal()
	return nil
}

// settle goes by what the journal says: what was done all the same is finished, and
// everything else is undone.
func (j *restoreJob) settle(ctx context.Context) (happened bool, err error) {
	defer j.closePostgres()
	if happened, err = j.happened(ctx); err != nil {
		return false, err
	}
	if happened {
		return true, j.finish(ctx)
	}
	return false, j.undo(ctx)
}

// happened finds out whether what the journal announces was done.
func (j *restoreJob) happened(ctx context.Context) (bool, error) {
	if change := j.journal.Redis; change != nil {
		if err := j.redis.recover(ctx); err != nil {
			return false, err
		}
		inode, err := j.redisInode(ctx, change.Folder)
		return inode != "" && inode != change.Inode, err
	}
	gone := j.journal.Forget
	if gone != nil && gone.What == backupwork.WhatRedis {
		return j.redis.forget(ctx, gone.Folder) == nil, nil
	}
	// A new session: an old one may have been cut off in the middle of something.
	j.closePostgres()
	if err := j.openPostgres(ctx, bootWait); err != nil {
		return false, err
	}
	if err := j.server.endOwn(ctx); err != nil {
		return false, err
	}
	if gone != nil {
		// Half of a database is of no use to anybody. When it cannot be dropped now, it
		// stays in the list and the owner can try again.
		return j.server.drop(ctx, gone.OID, gone.Name) == nil, nil
	}
	return j.server.moved(ctx, j.journal.Moves)
}

// undo removes what the run made for itself, by what the journal says.
func (j *restoreJob) undo(ctx context.Context) error {
	if made := j.journal.Made; made != nil {
		if err := killAccount(j.sandbox.uid); err != nil {
			return err
		}
		if err := j.server.away(ctx, &attempt{temporary: *made}); err != nil {
			return err
		}
	}
	if role := j.journal.Role; role != nil {
		return j.server.removeRole(ctx, *role)
	}
	return nil
}

// note writes the journal. Without it nothing is changed.
func (j *restoreJob) note() error {
	j.journal.Run = j.run
	if err := writeRecord(journalFile, j.journal); err != nil {
		return fmt.Errorf("write down what is about to be done: %w", err)
	}
	done()
	return nil
}

func (j *restoreJob) closeJournal() {
	if err := removeRecord(journalFile); err != nil {
		j.log.Error("the journal was not removed", "error", err)
	}
	done()
	j.journal = journal{}
}

func (j *restoreJob) step(step backupwork.Step) {
	if j.all != nil {
		return // it names the databases, and not what is done with one
	}
	j.run.Step = step
	j.publish()
}

// publish tells the console. When the disk is full, the work goes on without it.
func (j *restoreJob) publish() {
	if err := writeRecord(backupwork.RestoreRunFile, j.run); err != nil {
		j.log.Error("the state of the run was not written", "error", err)
	}
	done()
}

// end closes the record of the run. A run that failed by itself says why; one can also
// fail and still have changed something, and then finish has said so.
func (j *restoreJob) end(err error) {
	now := time.Now().UTC()
	j.run.EndedAt, j.run.Step, j.run.CanStop = &now, "", false
	if err != nil {
		why := reasonOf(err)
		j.run.Failed, j.run.Detail, j.run.NeedBytes, j.run.FreeBytes = why.code, why.detail, why.need, why.free
	}
	if j.run.Failed != "" {
		j.log.Error("the run failed", "action", j.run.Action, "id", j.run.ID, "failed", j.run.Failed, "error", err)
	} else {
		j.log.Info("the run is over", "action", j.run.Action, "id", j.run.ID)
	}
	j.publish()
}

// reasonOf finds the code for an error that has none.
func reasonOf(err error) *restoreError {
	var why *restoreError
	var refused *pgconn.ConnectError
	var network net.Error
	switch {
	case errors.As(err, &why):
		return why
	case hasCode(err, "53100") || errors.Is(err, syscall.ENOSPC):
		return &restoreError{code: backupwork.FailedNoSpace, err: err}
	case errors.Is(err, context.Canceled):
		return &restoreError{code: backupwork.FailedInterrupted, err: err}
	case errors.Is(err, context.DeadlineExceeded): // it would also pass for a network error
	case hasCode(err, "57P01", "57P02", "57P03", "08006") || errors.As(err, &refused) || errors.As(err, &network):
		return &restoreError{code: backupwork.FailedPostgres, err: err}
	}
	return &restoreError{code: backupwork.FailedInternal, err: err}
}

// openPool lets the applications of a database go on.
func (j *restoreJob) openPool(ctx context.Context, database string) {
	pool, err := findBouncer(clusterRecord, j.family)
	if pool != nil {
		// Right after a start it may not run yet, and then nobody waits in it either.
		err = errors.Join(pool.resume(ctx, database), pool.settle(ctx))
	}
	if err != nil {
		j.log.Warn("PgBouncer", "error", err)
	}
}

// workDir makes the folder that the sandbox looks into. Everybody may go through it,
// and only root into the one above. What an earlier run left in it goes.
func workDir() (string, error) {
	parent := filepath.Join(backupwork.PrivateDir, "restore")
	if err := os.RemoveAll(parent); err != nil {
		return "", err
	}
	work := filepath.Join(parent, "work")
	if err := os.MkdirAll(work, 0o700); err != nil {
		return "", err
	}
	return work, os.Chmod(work, 0o711)
}
