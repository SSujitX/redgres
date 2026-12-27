package httpapi

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io/fs"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/SSujitX/redgres/internal/audit"
	"github.com/SSujitX/redgres/internal/backup"
	"github.com/SSujitX/redgres/internal/backupwork"
	"github.com/SSujitX/redgres/internal/copies"
	"github.com/SSujitX/redgres/internal/hoststats"
)

// What the console knows of the two root jobs that make and restore backups
// (ADR-025). As with the job that looks after the server, the jobs write what they
// do, and the console keeps what it asked for.

const (
	backupUnit  = "redgres-backup.service"
	restoreUnit = "redgres-restore.service"

	// The list of what is kept, and what a run says about itself.
	maxKeptFile = 1 << 20
	maxRunFile  = backupwork.MaxRecord
)

// jobName is one of the two jobs, as the control state names it.
type jobName string

const (
	backupJob  jobName = "backup"
	restoreJob jobName = "restore"
)

var backupUnitFiles = []string{"/etc/systemd/system/redgres-backup.path", "/etc/systemd/system/redgres-restore.path"}

// backupHost is what the console reads and writes on the server. Tests replace it.
type backupHost struct {
	unitFiles                            []string
	backupRequest, restoreRequest, stop  string
	backupRun, restoreRun, kept, deleted string
	moved                                string
	opened, incoming                     string
	schedule, timer, timerOn             string
	copies, copiesSocket                 string

	boot func() (id string, startedAt time.Time)
	job  func(unit string) (runs, known bool)
	// free is what programs can still write to the disk of a folder, or nil when
	// nobody can tell.
	free func(dir string) *int64
}

func defaultBackupHost() backupHost {
	return backupHost{
		unitFiles:     backupUnitFiles,
		backupRequest: backupwork.BackupRequestFile, restoreRequest: backupwork.RestoreRequestFile, stop: backupwork.StopFile,
		backupRun: backupwork.BackupRunFile, restoreRun: backupwork.RestoreRunFile, kept: backupwork.KeptFile, deleted: backupwork.DeletedFile,
		moved:  backupwork.MovedFile,
		opened: backupwork.OpenedDir, incoming: backupwork.IncomingDir,
		schedule: backupwork.ScheduleFile, timer: backupwork.TimerFile, timerOn: backupwork.TimerOn,
		copies: backupwork.CopiesFile, copiesSocket: copies.DefaultSocket,
		boot: hoststats.Boot, job: hoststats.UnitRuns,
		free: func(dir string) *int64 {
			if disk := diskOf(dir); disk != nil {
				return &disk.FreeBytes
			}
			return nil
		},
	}
}

func (h backupHost) installed() bool {
	for _, path := range h.unitFiles {
		if info, err := os.Stat(path); err != nil || !info.Mode().IsRegular() {
			return false
		}
	}
	return true
}

func (h backupHost) requestFile(job jobName) string {
	if job == backupJob {
		return h.backupRequest
	}
	return h.restoreRequest
}

// backupTimes bounds how long the console believes in a job that it does not see.
type backupTimes struct {
	start time.Duration // from the request to the beginning
	again time.Duration // for the restore job, which is started again to clean up after itself
	any   time.Duration // for a run, where nothing tells whether the job is still there
	poll  time.Duration
	clean time.Duration
}

var defaultBackupTimes = backupTimes{start: 30 * time.Second, again: time.Minute, any: 2 * backup.MaxRunDuration, poll: time.Second, clean: time.Hour}

// backups is all that stands behind the page Backup and restore.
type backups struct {
	host  backupHost
	times backupTimes
	mu    sync.Mutex // requests to the jobs, and deleting a backup
	wake  chan struct{}

	goneMu sync.Mutex
	goneID string // the restore that runs by its record and has no job
	goneAt time.Time

	sets     knownBackups
	download downloads
	incoming incoming

	failures map[string]*logsFailure // one for every file, so that two do not take turns
}

func newBackups() *backups {
	b := &backups{host: defaultBackupHost(), times: defaultBackupTimes, wake: make(chan struct{}, 1), failures: map[string]*logsFailure{}}
	for _, what := range []string{"catalog", "backup", "restore", "kept", "deleted", "moved", "request", "postgres", "incoming", "clean", "schedule", "copies"} {
		b.failures[what] = &logsFailure{}
	}
	b.download.slot, b.download.wait, b.download.look = make(chan struct{}, 1), 30*time.Second, ownerLook
	b.incoming.readers = make(chan struct{}, maxPieceReaders)
	return b
}

func (s *Server) noteBackupFailure(what string, err error) {
	if s.backups.failures[what].isNew(err.Error(), time.Now()) {
		s.log.Error("backups", slog.String("what", what), slog.String("error", err.Error()))
	}
}

// jobRun is how a run of a job stands, or a request that did not become one yet.
type jobRun struct {
	id               string
	running, waiting bool
	startedAt        time.Time // or when it was asked for, before it began
	endedAt          *time.Time
	failed           string
}

func (r *jobRun) busy() bool { return r != nil && (r.running || r.waiting) }

func (r *jobRun) end(at time.Time, failed string) {
	at = at.UTC()
	r.running, r.waiting, r.endedAt, r.failed = false, false, &at, failed
}

// jobAsked is the last request of the console to a job.
type jobAsked struct {
	job                        jobName
	id                         string
	at                         time.Time
	request                    string // as the job got it
	action, target             string // for the audit log, like meta
	meta                       map[string]any
	actor, requestID, clientIP string
	endedAt                    *time.Time // once the audit log knows how it ended
	failed                     string
}

// jobView puts together what the console asked for and what a job says.
type jobView struct {
	ask   *jobAsked
	asked *jobRun // how that request stands
	last  *jobRun // the newest run, also one that the console did not ask for

	// What the job wrote about its last run.
	backup  *backupwork.BackupRun
	restore *backupwork.RestoreRun
}

func (v jobView) busy() bool { return v.asked.busy() || v.last.busy() }

// recorded reports whether run is the one that the job wrote about.
func (v jobView) recorded(run *jobRun) bool {
	return v.backup != nil && v.backup.ID == run.id || v.restore != nil && v.restore.ID == run.id
}

// reads reports whether a restore that is asked for or under way takes something from
// the opened backup with this ID.
func (v jobView) reads(id string) bool {
	from := func(request backupwork.Request) bool { return request.Opened && request.Backup == id }
	return v.asked.busy() && from(v.ask.restoreRequest()) || v.last.busy() && v.recorded(v.last) && from(v.restore.Request)
}

// viewJob follows careNow.
func (s *Server) viewJob(job jobName, ask *jobAsked, now time.Time) jobView {
	b, view := s.backups, jobView{ask: ask}
	// In this order: a job that has gone before its record is read cannot write an
	// end into it any more.
	unit := backupUnit
	if job == restoreJob {
		unit = restoreUnit
	}
	jobRuns, jobKnown := b.host.job(unit)
	var written time.Time
	var bootID string
	var err error
	if job == backupJob {
		view.backup, written, err = readCareFile[backupwork.BackupRun](b.host.backupRun, maxRunFile)
		if run := view.backup; run != nil && run.ID != "" {
			view.last, bootID = &jobRun{id: run.ID, startedAt: run.StartedAt.UTC(), endedAt: run.EndedAt, failed: run.Failed}, run.BootID
		}
	} else {
		view.restore, written, err = readCareFile[backupwork.RestoreRun](b.host.restoreRun, maxRunFile)
		if run := view.restore; run != nil && run.ID != "" {
			view.last, bootID = &jobRun{id: run.ID, startedAt: run.StartedAt.UTC(), endedAt: run.EndedAt, failed: run.Failed}, run.BootID
		}
	}
	if err != nil {
		s.noteBackupFailure(string(job), err)
	}
	if last := view.last; last != nil {
		thisBoot, _ := b.host.boot()
		age := careAge(now, last.startedAt)
		over := false
		switch {
		case last.endedAt != nil:
			last.end(*last.endedAt, last.failed)
		case !jobKnown:
			over = age > b.times.any
		case job == restoreJob:
			over = b.gone(last.id, jobRuns, now)
		default:
			over = bootID != "" && thisBoot != "" && bootID != thisBoot || !jobRuns && age > b.times.poll
		}
		if over {
			last.end(written, backupwork.FailedInterrupted)
		}
		last.running = last.endedAt == nil
	}
	if ask == nil {
		return view
	}
	if view.last != nil && view.last.id == ask.id {
		view.asked = view.last
		return view
	}
	asked := &jobRun{id: ask.id, startedAt: ask.at.UTC()}
	view.asked = asked
	waited := careAge(now, ask.at)
	switch {
	case ask.endedAt != nil:
		asked.end(*ask.endedAt, ask.failed)
	case waited < b.times.start, jobRuns && waited < backupwork.RequestLife:
		asked.waiting = true // also behind a run that the timer began just before
	case (jobRuns || !jobKnown) && waited < backupwork.RequestLife+b.times.start && s.jobTook(job):
		asked.waiting = true // it writes its record right after it has taken the request
	default:
		at := asked.startedAt.Add(b.times.start)
		if at.After(now) {
			at = now
		}
		asked.end(at, backupwork.FailedNotStarted)
	}
	if last := view.last; last == nil || !last.running && !(ask.endedAt != nil && last.startedAt.After(asked.startedAt)) {
		view.last = asked
	}
	return view
}

// gone reports whether a restore that has no end in its record has been without a
// job for so long that none comes any more.
func (b *backups) gone(id string, runs bool, now time.Time) bool {
	b.goneMu.Lock()
	defer b.goneMu.Unlock()
	if runs || b.goneID != id {
		b.goneID, b.goneAt = id, now
	}
	return !runs && now.Sub(b.goneAt) > b.times.again
}

// jobTook reports whether the request is gone. Whoever removes it decides: the
// job, which then does it, or the console, which then says that nothing was done.
func (s *Server) jobTook(job jobName) bool {
	_, err := os.Lstat(s.backups.host.requestFile(job))
	return errors.Is(err, fs.ErrNotExist)
}

// ensureBackupStore creates the tables outside the numbered migrations, for the
// reason in changes.Store. backup_requests has one row for each job, and
// backup_setup_file one at most.
func ensureBackupStore(db *sql.DB) error {
	_, err := db.Exec(`
CREATE TABLE IF NOT EXISTS backup_requests (
    job TEXT PRIMARY KEY,
    id TEXT NOT NULL,
    asked_at TEXT NOT NULL,
    request TEXT NOT NULL,
    action TEXT NOT NULL,
    target TEXT NOT NULL,
    meta TEXT NOT NULL,
    actor TEXT NOT NULL,
    request_id TEXT NOT NULL,
    client_ip TEXT NOT NULL,
    ended_at TEXT,
    failed TEXT NOT NULL DEFAULT ''
);
CREATE TABLE IF NOT EXISTS backup_downloads (
    backup TEXT PRIMARY KEY,
    finished_at INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS backup_setup_file (
    one INTEGER PRIMARY KEY CHECK (one = 1),
    file TEXT NOT NULL,
    key_hash BLOB NOT NULL,
    size_bytes INTEGER NOT NULL,
    made_at INTEGER NOT NULL
)`)
	return err
}

func loadJobAsked(db *sql.DB, job jobName) (*jobAsked, error) {
	ask := jobAsked{job: job}
	var at, meta string
	var ended sql.NullString
	err := db.QueryRow(`SELECT id, asked_at, request, action, target, meta, actor, request_id, client_ip, ended_at, failed FROM backup_requests WHERE job = ?`, job).
		Scan(&ask.id, &at, &ask.request, &ask.action, &ask.target, &meta, &ask.actor, &ask.requestID, &ask.clientIP, &ended, &ask.failed)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err == nil {
		ask.at, err = time.Parse(time.RFC3339Nano, at)
	}
	if err == nil {
		err = json.Unmarshal([]byte(meta), &ask.meta)
	}
	if err == nil && ended.Valid {
		var at time.Time
		at, err = time.Parse(time.RFC3339Nano, ended.String)
		ask.endedAt = &at
	}
	if err != nil {
		return nil, err
	}
	return &ask, nil
}

// begin remembers a request and records that it was made, in one step.
func (a *jobAsked) begin(db *sql.DB) error {
	meta, err := json.Marshal(a.meta)
	if err != nil {
		return err
	}
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.Exec(`INSERT OR REPLACE INTO backup_requests (job, id, asked_at, request, action, target, meta, actor, request_id, client_ip) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		a.job, a.id, a.at.UTC().Format(time.RFC3339Nano), a.request, a.action, a.target, string(meta), a.actor, a.requestID, a.clientIP); err != nil {
		return err
	}
	if err := audit.RecordTx(tx, a.actor, a.action, a.target, "started", a.requestID, a.clientIP, a.meta); err != nil {
		return err
	}
	return tx.Commit()
}

// end records how a request ended. The row changes in the same step, so a restart
// of the console between the two cannot lose the event or repeat it.
func (a *jobAsked) end(db *sql.DB, run *jobRun, more map[string]any) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.Exec(`UPDATE backup_requests SET ended_at = ?, failed = ? WHERE job = ?`, run.endedAt.UTC().Format(time.RFC3339Nano), run.failed, a.job); err != nil {
		return err
	}
	outcome, meta := "success", maps.Clone(a.meta)
	maps.Copy(meta, more)
	if run.failed != "" {
		outcome = "failure"
		say(meta, "failed", run.failed)
	}
	if err := audit.RecordTx(tx, a.actor, a.action, a.target, outcome, a.requestID, a.clientIP, meta); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	a.endedAt, a.failed = run.endedAt, run.failed
	return nil
}

// say adds a text that the console did not choose to what the audit log is told. The log
// refuses one that looks like an address with a password in it. A database can have such
// a name, and until a request has its end nothing else begins, so that text is left out.
func say(meta map[string]any, key, text string) {
	if text != "" && audit.Shows(text) {
		meta[key] = text
	}
}

// result is what the audit log says about the run of the request beside its failure.
func (v jobView) result() map[string]any {
	meta := map[string]any{}
	switch {
	case !v.recorded(v.asked):
	case v.backup != nil:
		say(meta, "backup", v.backup.Backup)
	case v.restore != nil:
		say(meta, "name", v.restore.Name)
		say(meta, "kept", v.restore.Kept)
	}
	return meta
}

// settleJob records the end of the last request once it is over. The caller holds
// backups.mu.
func (s *Server) settleJob(job jobName, now time.Time) (jobView, error) {
	ask, err := loadJobAsked(s.db, job)
	if err != nil {
		return jobView{}, err
	}
	view := s.viewJob(job, ask, now)
	if ask == nil || ask.endedAt != nil || view.asked.busy() {
		return view, nil
	}
	if view.asked.failed == backupwork.FailedNotStarted {
		// It is over for the console, so it must not begin later.
		err := os.Remove(s.backups.host.requestFile(job))
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return view, err
		}
		if err != nil {
			// The job was quicker. By now it may even be done.
			if view = s.viewJob(job, ask, now); view.asked.busy() {
				return view, nil
			}
		}
	}
	return view, ask.end(s.db, view.asked, view.result())
}

// settleJobs is settleJob for both.
func (s *Server) settleJobs(now time.Time) (backup, restore jobView, err error) {
	backup, err = s.settleJob(backupJob, now)
	if err == nil {
		restore, err = s.settleJob(restoreJob, now)
	}
	return backup, restore, err
}

// WatchBackups records how requests to the two jobs end and removes files that
// nobody needs any more, until ctx ends. It also finds what a restart of the
// console cut off, and ends what is being sent or opened when it goes.
func (s *Server) WatchBackups(ctx context.Context) {
	defer s.stopIncoming()
	defer s.backups.download.stop()
	// A download that has no end was cut off with the console.
	if err := s.audit.EndUnanswered(auditBackupDownload, ""); err != nil {
		s.noteBackupFailure("request", err)
	}
	cleaned := time.Time{}
	for {
		now := time.Now()
		s.backups.mu.Lock()
		backup, restore, err := s.settleJobs(now)
		s.backups.mu.Unlock()
		if err != nil {
			s.noteBackupFailure("request", err)
		}
		if careAge(now, cleaned) >= s.backups.times.clean {
			cleaned = now
			if !restore.busy() {
				s.cleanBackupFiles(now)
			}
		}
		wait := s.backups.times.clean
		if err != nil || backup.asked.busy() || restore.asked.busy() {
			wait = s.backups.times.poll
		}
		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		case <-s.backups.wake:
			timer.Stop()
		}
	}
}

func (b *backups) wakeUp() {
	select {
	case b.wake <- struct{}{}:
	default: // it has not looked since the last one
	}
}

// writeForJob replaces a file for a job in one step.
func writeForJob(path string, body []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*") // created with mode 0600
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.Write(body)
	if err := errors.Join(err, tmp.Sync(), tmp.Close()); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}
