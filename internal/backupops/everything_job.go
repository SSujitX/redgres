package backupops

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/SSujitX/redgres/internal/backup"
	"github.com/SSujitX/redgres/internal/backupwork"
)

const (
	noteName = "record.json" // in backupwork.EverythingDir

	// databaseTries is how often one database begins again after it was cut off. One that
	// ends the job each time must not hold up the others for ever.
	databaseTries = 5
	// stuckTries is how often a restore tries the same without having got any further.
	stuckTries = 5

	consoleTime = 2 * time.Minute
)

// againWait is the time before it tries the same again.
var againWait = 30 * time.Second

// restartConsole has the console read the key of the vault and the settings of Redis
// again. It reads both only when it starts.
var restartConsole = func(ctx context.Context) error {
	return tool{path: systemctl, args: []string{"restart", "redgres.service"}, clean: true}.run(ctx)
}

// everything is the record of a restore of everything. It is on the disk before each
// change that it speaks of, so the next start of the job goes on from there. It stays
// after the end, and then says that this is the server on which those files were
// restored.
type everything struct {
	Order   backupwork.Order `json:"order"`
	Cluster string           `json:"cluster"` // system identifier of PostgreSQL
	// Whole says that everything in these files came back here once. Then only single
	// databases can be added.
	Whole bool                  `json:"whole,omitempty"`
	Run   backupwork.RestoreRun `json:"run"`
	// Stage is the first one in stagesOf that is not done.
	Stage int `json:"stage"`
	// Stuck counts the errors since the last thing that was done.
	Stuck int `json:"stuck,omitempty"`
	// Tries counts how often the database Run.Name was begun.
	Tries int `json:"tries,omitempty"`

	Series  bool         `json:"series,omitempty"`  // Redis has to be a newer one
	Restart bool         `json:"restart,omitempty"` // of the console
	Before  *vaultBefore `json:"before,omitempty"`
	Redis   *redisChange `json:"redis,omitempty"` // where the data from before lie
	// NewPasswords are the logins that have another password than in the backup.
	NewPasswords map[string]bool `json:"new_passwords,omitempty"`

	// GivenUp says why everything has to go again. Once it is set, nothing else is done.
	GivenUp *givenUp `json:"given_up,omitempty"`
	// All is how each database came back, over all orders for these files, and Keys how
	// many keys of Redis did.
	All  []backupwork.Outcome `json:"all,omitempty"`
	Keys int64                `json:"keys,omitempty"`
	// Moved is the rest of what the console is told about all orders together.
	Moved backupwork.Moved `json:"moved,omitzero"`
}

type givenUp struct {
	Failed string `json:"failed"`
	Detail string `json:"detail,omitempty"`
	// MissingExtensions is as in RestoreRun.
	MissingExtensions []string `json:"missing_extensions,omitempty"`
	Need              int64    `json:"need,omitempty"`
	Free              int64    `json:"free,omitempty"`
}

func readEverything() (*everything, error) {
	var e everything
	return &e, readIfThere(filepath.Join(backupwork.EverythingDir, noteName), &e)
}

func (e *everything) open() bool { return e.Order.ID != "" && e.Run.EndedAt == nil }

// brought reports whether something came back that could be seen on the server then.
func (e *everything) brought() bool {
	return e.Keys > 0 || slices.ContainsFunc(e.All, func(o backupwork.Outcome) bool { return o.Failed == "" })
}

// save writes the record. Without it nothing is changed.
func (e *everything) save() error {
	dir, err := os.OpenRoot(backupwork.EverythingDir)
	if err != nil {
		return err
	}
	defer dir.Close()
	if err := writeJSON(dir, noteName, e, 0o600, nil, small(dir)); err != nil {
		return err
	}
	done()
	return nil
}

// ordered reports whether a restore of everything is not at its end. Until then the
// console lets nobody make an account, and no request would start the job again.
func ordered() bool {
	if _, err := os.Lstat(backupwork.OrderFile); err == nil {
		return true
	}
	e, err := readEverything()
	return err == nil && e.open()
}

// readOrder returns nil without an order. One that cannot be read is removed: only root
// can have written it, and can do it again.
func (j *restoreJob) readOrder() (*backupwork.Order, error) {
	if err := ownFolder(backupwork.EverythingDir); errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	} else if err != nil {
		return nil, err
	}
	file, err := os.OpenFile(backupwork.OrderFile, os.O_RDONLY|openNoFollow, 0)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer file.Close()
	order, err := backupwork.ReadOrder(file)
	if err != nil {
		j.log.Error("an order was refused", "error", err)
		return nil, removeRecord(backupwork.OrderFile)
	}
	return order, nil
}

// everything does what root ordered, or goes on with what was cut off. Nobody looks at
// this job, so it tries what fails again by itself. After an error something is left to
// do even so, and the next start goes on.
func (j *restoreJob) everything(ctx context.Context) error {
	order, err := j.readOrder()
	if err != nil {
		return err
	}
	e, err := readEverything()
	if err != nil {
		return err
	}
	switch {
	case e.open():
	case order != nil && order.ID == e.Order.ID:
		return j.closeOrder(e) // all but this was done
	case order != nil:
		if e.Order.Backup != order.Backup {
			e = &everything{}
		}
		e = &everything{Order: *order, Cluster: e.Cluster, Whole: e.Whole, All: e.All, Keys: e.Keys, Moved: e.Moved, NewPasswords: e.NewPasswords, Run: backupwork.RestoreRun{StartedAt: time.Now().UTC(), BootID: j.boot,
			Request: backupwork.Request{ID: order.ID, At: order.At, Action: backupwork.Restore, Backup: order.Backup, What: backupwork.WhatEverything}}}
		if err := e.save(); err != nil {
			return err
		}
	default:
		if j.run.What == backupwork.WhatEverything && j.run.EndedAt == nil { // the folder was deleted by hand
			j.end(failedf(backupwork.FailedInterrupted, "nothing is known about this restore any more"))
		}
		// Root may have ended an order that was over.
		if err := removeRecord(backupwork.StopOrderFile); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		return sweepFiles(time.Now())
	}
	j.all = e
	defer func() { j.all = nil }()
	for back := 0; ; {
		err := j.goOn(ctx, e)
		if err == nil || errors.Is(err, errNoRecord) {
			return err
		}
		if e.GivenUp != nil {
			j.log.Error("not everything is taken back yet", "error", err)
			if back++; back == stuckTries {
				return err
			}
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(againWait):
		}
	}
}

// goOn brings one restore of everything to its end, or as far as it gets. What is only
// a matter of time is an error, and so is what could not be taken back.
func (j *restoreJob) goOn(service context.Context, e *everything) error {
	if !e.open() { // the end is in the record, and only the console does not know it
		return j.closeOrder(e)
	}
	j.run = e.Run
	j.run.BootID = j.boot
	j.at(backupwork.StepWaiting, 0, 0)
	ctx, cancel := context.WithCancelCause(service)
	defer cancel(nil)
	defer j.closePostgres()
	go func() {
		tick := time.NewTicker(stopPoll)
		defer tick.Stop()
		for ctx.Err() == nil {
			if raw, err := readFromConsole(backupwork.StopOrderFile, nil); err == nil && strings.TrimSpace(string(raw)) == e.Order.ID {
				cancel(failedf(backupwork.FailedStopped, "root ended it"))
			}
			select {
			case <-ctx.Done():
			case <-tick.C:
			}
		}
	}()
	var release func()
	if e.GivenUp == nil && e.Stage < len(stagesOf(e)) { // otherwise only the end is not written down
		var err error
		if release, err = j.lock(ctx); err == nil {
			defer release()
			if err = j.cleanUp(ctx); err == nil {
				err = j.bringEverything(ctx, e)
			}
		}
		if err != nil {
			if service.Err() != nil {
				return nil // the server or root stops this unit, and the next start goes on
			}
			if ctx.Err() != nil {
				err = context.Cause(ctx)
			}
			if err = j.stuck(e, err); err != nil {
				return err
			}
		}
	}
	if e.GivenUp != nil && e.Stage > 0 {
		if release == nil { // root ended it while it was waiting
			var err error
			if release, err = j.lock(service); err != nil {
				return err
			}
			defer release()
		}
		if err := j.takeBack(context.WithoutCancel(service), e); err != nil {
			return err
		}
	}
	return j.closeEverything(e)
}

// cleanUp ends what an earlier try left open, because PostgreSQL went away in the middle
// of a database. The journal has room for one, and nobody else knows its name.
func (j *restoreJob) cleanUp(ctx context.Context) error {
	if j.journal.Run.ID == "" {
		return nil
	}
	run := j.run
	_, err := j.settle(ctx)
	j.run = run
	if err != nil {
		return failedf(backupwork.FailedPostgres, "clean up after a database: %w", err)
	}
	j.closeJournal()
	return nil
}

// stuck decides what an error means. It returns one when the same is tried again later.
// Otherwise the restore is given up. When it is too late for that, it goes on without
// the stage that fails.
func (j *restoreJob) stuck(e *everything, why error) error {
	reason := reasonOf(why)
	j.log.Error("the restore of everything cannot go on", "failed", reason.code, "detail", reason.detail, "error", why)
	if errors.Is(why, errNoRecord) {
		return why
	}
	late := stagesOf(e)[e.Stage].late
	wait := slices.Contains([]string{backupwork.FailedPostgres, backupwork.FailedBusy, backupwork.FailedInterrupted}, reason.code)
	if e.Stuck++; (late || wait) && e.Stuck < stuckTries {
		return errors.Join(why, e.keep(j))
	}
	e.Stuck = 0
	if late {
		if step := stagesOf(e)[e.Stage].step; len(e.Order.Only) == 0 && step != backupwork.StepCleaning {
			j.stayBehind(step, reason.code, reason.detail)
		}
		e.Stage++
		return errors.Join(why, e.keep(j))
	}
	e.GivenUp = &givenUp{Failed: reason.code, Detail: reason.detail, MissingExtensions: reason.extensions, Need: reason.need, Free: reason.free}
	return e.keep(j)
}

// stayBehind names a part of the old server that does not come along, with the reason. The
// owner has to know it before the old server is gone.
func (j *restoreJob) stayBehind(part backupwork.Step, failed, detail string) {
	j.run.Parts = append(slices.Clone(j.run.Parts), backupwork.Outcome{Name: string(part), Failed: failed, Detail: detail})
}

// errNoRecord is for a record that cannot be written. Then nothing may be changed, and
// nothing can be given up.
var errNoRecord = errors.New("the record of the restore cannot be written")

// keep saves how far the run is.
func (e *everything) keep(j *restoreJob) error {
	e.Run = j.run
	if err := e.save(); err != nil {
		return errors.Join(errNoRecord, err)
	}
	return nil
}

// stage is a part of the work. It can begin again from its start.
type stage struct {
	step backupwork.Step
	do   func(*restoreJob, context.Context, *everything, *chosen) error
	// late is a stage after which nothing is taken back any more.
	late bool
}

// The order of the work. What fails fast and takes little comes first, because it ends
// everything: a dump that Redis cannot read, or too little memory. The databases take
// hours, and one that fails there fails alone.
//
// The key of the vault comes before all passwords, and the console starts again right
// after it, so there are seconds in which it cannot show one. Otherwise it runs all the
// time, and its first page shows how far this is. The logins come before the databases,
// which belong to them, and all of them are there before one becomes a member of
// another. The account is last: with it the owner comes in, and until then nobody can
// make another one.
var wholeRestore = []stage{
	{backupwork.StepChecking, (*restoreJob).checkOrder, false},
	{backupwork.StepRedis, (*restoreJob).bringSeries, false},
	{backupwork.StepPasswords, (*restoreJob).bringKey, false},
	{backupwork.StepRedis, (*restoreJob).bringRedis, false},
	{backupwork.StepUsers, (*restoreJob).bringRoles, false},
	{backupwork.StepDatabases, (*restoreJob).bringDatabases, false},
	{backupwork.StepRecords, (*restoreJob).bringRecords, true},
	{backupwork.StepAccount, (*restoreJob).bringAccount, true},
	{backupwork.StepCleaning, (*restoreJob).tidy, true},
}

// laterDatabases adds databases that could not come before. Nothing else is touched.
var laterDatabases = []stage{
	{backupwork.StepChecking, (*restoreJob).checkOrder, false},
	{backupwork.StepDatabases, (*restoreJob).bringDatabases, false},
	{backupwork.StepRecords, (*restoreJob).bringRecords, true},
}

func stagesOf(e *everything) []stage {
	if len(e.Order.Only) > 0 {
		return laterDatabases
	}
	return wholeRestore
}

func (j *restoreJob) bringEverything(ctx context.Context, e *everything) error {
	files, contents, err := openFiles()
	if errors.Is(err, fs.ErrNotExist) {
		return failed(backupwork.FailedMissing, err)
	}
	if err != nil {
		return err
	}
	defer files.close()
	if contents.Backup != e.Order.Backup {
		return failedf(backupwork.FailedMissing, "the order is about other files")
	}
	j.run.BackupAt = files.madeAt
	stages := stagesOf(e)
	for e.Stage < len(stages) {
		s := stages[e.Stage]
		if s.late {
			ctx = context.WithoutCancel(ctx)
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		j.at(s.step, 0, 0)
		if err := s.do(j, ctx, e, files); err != nil {
			return err
		}
		e.Stage++
		e.Stuck = 0
		if err := e.keep(j); err != nil {
			return err
		}
	}
	return nil
}

// at tells the console how far it is. While the databases come, Name is the one in work.
func (j *restoreJob) at(step backupwork.Step, n, total int) {
	j.run.Step, j.run.Done, j.run.Total = step, n, total
	j.publish()
}

// checkOrder looks at everything once more, now that no other job works.
func (j *restoreJob) checkOrder(ctx context.Context, e *everything, _ *chosen) error {
	later := len(e.Order.Only) > 0
	p, err := j.plan(ctx, later)
	if err != nil {
		return err
	}
	defer p.close()
	switch {
	case p.Refused != "":
		no := &restoreError{code: p.Refused, detail: p.Detail, err: errors.New("this server cannot take the file")}
		if p.Refused == backupwork.FailedNoSpace || p.Refused == backupwork.FailedMemory {
			no.need, no.free = p.NeedBytes, p.FreeBytes
		}
		return no
	case later && !p.Restored:
		return failedf(backupwork.FailedNotAllowed, "these files were not restored on this server")
	case !later && p.Restored:
		return failedf(backupwork.FailedNotEmpty, "these files were restored here already")
	case e.Order.Owner != nil && p.PresentOwner != "" && p.PresentOwner != e.Order.ReplaceOwner:
		return &restoreError{code: backupwork.FailedNotAllowed, detail: plain(p.PresentOwner), err: errors.New("an account is here that must not be replaced")}
	}
	for _, name := range e.Order.Only {
		if !slices.ContainsFunc(p.Databases, func(d backupwork.PlannedDatabase) bool { return d.Name == name }) {
			return &restoreError{code: backupwork.FailedMissing, detail: plain(name), err: errors.New("the file has no such database")}
		}
	}
	e.Cluster, e.Series, e.Restart = p.cluster, p.RedisChanges, p.RedisChanges
	j.run.Parts = nil
	if why := p.withoutAccount(e.Order); why != "" {
		j.stayBehind(backupwork.StepAccount, why, "")
	}
	return nil
}

func (j *restoreJob) bringRecords(ctx context.Context, e *everything, files *chosen) error {
	back := 0
	for _, one := range j.run.Databases {
		if one.Failed == "" {
			back++
		}
	}
	work := stateWork{ID: e.Order.ID, Event: &stateEvent{Host: plain(files.inventory.Server),
		Meta: map[string]any{"backup": e.Order.Backup, "made_at": files.madeAt.UTC().Format(time.RFC3339), "databases": back, "failed": len(j.run.Databases) - back}}}
	if len(e.Order.Only) > 0 {
		_, err := j.state(ctx, work, nil)
		return err
	}
	var old *os.File
	unread := failedf(backupwork.FailedMissing, "the old server could not save its records")
	if !files.lacks(backup.PartRecords) {
		old, unread = files.state(ctx)
	}
	if unread == nil {
		defer old.Close()
	}
	said, err := j.state(ctx, work, old)
	if err != nil {
		return err
	}
	if said.NoLog {
		unread = failedf(backupwork.FailedDamaged, "it cannot be read")
	}
	if unread != nil {
		j.log.Warn("the log of the old server does not come along", "error", unread)
		why := reasonOf(unread)
		j.stayBehind(backupwork.StepRecords, why.code, why.detail)
	}
	return nil
}

func (j *restoreJob) bringAccount(ctx context.Context, e *everything, _ *chosen) error {
	if e.Order.Owner == nil {
		return nil
	}
	said, err := j.state(ctx, stateWork{ID: e.Order.ID, Owner: e.Order.Owner, Replaces: e.Order.ReplaceOwner}, nil)
	if said.Other {
		j.log.Warn("the account does not come along: another one was made meanwhile")
		j.stayBehind(backupwork.StepAccount, backupwork.FailedNotAllowed, plain(said.Owner))
	}
	return err
}

// tidy gives the logins their own words back, and removes what was only kept for the
// way back.
func (j *restoreJob) tidy(ctx context.Context, e *everything, files *chosen) error {
	if err := j.openPostgres(ctx, bootWait); err != nil {
		return err
	}
	defer j.closePostgres()
	for _, role := range files.inventory.Roles {
		mine, _, err := j.server.madeHere(ctx, madeRole{Name: role.Name, Mark: roleMark + e.Order.ID})
		if err != nil {
			return err
		}
		comment := literal(role.Comment)
		if role.Comment == "" {
			comment = "NULL"
		}
		if mine {
			if err := together(ctx, j.server.admin, adminRole, "COMMENT ON ROLE "+ident(role.Name)+" IS "+comment); err != nil {
				if err := j.server.lost(ctx, err); err != nil {
					return err
				}
				j.log.Warn("the comment of the role did not come back", "error", err)
			}
		}
	}
	if e.Redis != nil {
		if err := j.redis.forget(ctx, e.Redis.Folder); err != nil {
			return err
		}
		done()
	}
	return nil
}

// closeEverything writes down the end. After that only closeOrder is left.
func (j *restoreJob) closeEverything(e *everything) error {
	now := time.Now().UTC()
	j.run.EndedAt, j.run.Step, j.run.Name, j.run.CanStop = &now, "", "", false
	if e.GivenUp != nil {
		j.run.Failed, j.run.Detail, j.run.NeedBytes, j.run.FreeBytes = e.GivenUp.Failed, e.GivenUp.Detail, e.GivenUp.Need, e.GivenUp.Free
		j.run.MissingExtensions = e.GivenUp.MissingExtensions
		j.run.Parts = nil // nothing came along
	} else {
		e.add(j.run)
	}
	e.Before, e.Redis = nil, nil // the key of before is a secret
	e.Order.Owner = nil
	if err := e.keep(j); err != nil {
		return err
	}
	j.log.Info("the restore of everything is over", "id", e.Order.ID, "failed", j.run.Failed)
	return j.closeOrder(e)
}

// add puts a run that got to its end to those before it.
func (e *everything) add(run backupwork.RestoreRun) {
	if len(e.Order.Only) == 0 {
		e.Whole, e.All, e.Keys = true, nil, run.Keys
		e.Moved = backupwork.Moved{Backup: run.Backup, BackupAt: run.BackupAt, EndedAt: *run.EndedAt, Parts: run.Parts}
	}
	for _, one := range run.Databases {
		i := slices.IndexFunc(e.All, func(o backupwork.Outcome) bool { return o.Name == one.Name })
		if i < 0 {
			e.All = append(e.All, one)
		} else if one.Failed != backupwork.FailedName { // one that is here did not come again
			e.All[i] = one
		}
	}
	e.Moved.LeftOut, e.Moved.LeftCount = addLeft(e.Moved.LeftOut, e.Moved.LeftCount, run.LeftOut)
	e.Moved.LeftCount += run.LeftCount - len(run.LeftOut)
}

// closeOrder tells the console that it is over. The order goes last: as long as it is
// there, the next start does all of this again.
func (j *restoreJob) closeOrder(e *everything) error {
	j.run = e.Run
	if e.Whole {
		moved := e.Moved
		moved.Databases, moved.FilesUntil = e.All, e.Run.EndedAt.Add(backupwork.EverythingLife)
		if err := writeRecord(backupwork.MovedFile, moved); err != nil {
			return err
		}
		done()
	}
	if err := writeRecord(backupwork.RestoreRunFile, e.Run); err != nil {
		return err
	}
	done()
	if e.GivenUp == nil && !slices.ContainsFunc(e.All, backupwork.Outcome.Waits) {
		if err := os.RemoveAll(backupwork.FilesDir); err != nil {
			return err
		}
		done()
	}
	if err := removeRecord(backupwork.StopOrderFile); err != nil {
		return err
	}
	if err := removeRecord(backupwork.OrderFile); err != nil {
		return err
	}
	done()
	return nil
}

// sweepFiles removes the unlocked files when nobody can need them any more: some time
// after the end, or after they were unlocked when nothing was ever ordered.
func sweepFiles(now time.Time) error {
	if _, err := os.Lstat(backupwork.OrderFile); !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	e, err := readEverything()
	if err != nil || e.open() {
		return err
	}
	info, err := os.Lstat(backupwork.FilesDir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	since := info.ModTime()
	if e.Run.EndedAt != nil && e.Run.EndedAt.After(since) {
		since = *e.Run.EndedAt
	}
	if now.Sub(since) < backupwork.EverythingLife {
		return nil
	}
	return os.RemoveAll(backupwork.FilesDir)
}
