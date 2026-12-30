package httpapi

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"slices"
	"strconv"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/SSujitX/redgres/internal/backup"
	"github.com/SSujitX/redgres/internal/backupwork"
	"github.com/SSujitX/redgres/internal/postgresadmin"
	"github.com/SSujitX/redgres/internal/securefile"
)

// What the owner can do on the page Backup and restore. The jobs check all of it again; the
// console only keeps mistakes away from them.

const (
	auditBackupRun      = "backup.run"
	auditBackupStop     = "backup.stop"
	auditBackupRestore  = "backup.restore"
	auditBackupExchange = "backup.exchange"
	auditBackupForget   = "backup.kept.delete"
	auditBackupDelete   = "backup.delete"
	auditBackupDownload = "backup.download"
	auditBackupFile     = "backup.file.send"
	auditBackupOpen     = "backup.file.open"
	auditBackupUnsend   = "backup.file.forget"

	keptRedisName = "redis"

	backupsMissing   = "The jobs for backups are not installed here"
	backupsAppOnly   = "PostgreSQL and Redis are not on this server, so Redgres does not back them up"
	backupsOff       = "Backups are not set up on this server"
	backupsBusy      = "A backup or a restore is under way. Try again when it is finished."
	backupsPause     = "The last backup is only a few minutes old. Wait a moment before the next one."
	backupsUnwritten = "The request could not be given to the server. Nothing was changed."
	backupGone       = "This backup is not there any more"
	backupNewest     = "This is the newest backup that passed its test. It cannot be deleted."
	backupChanged    = "The list is not up to date any more. Look at it again first."
	backupNotDeleted = "The backup could not be deleted"
	backupsUnknown   = "PostgreSQL does not answer, so nobody can tell what this backup is the last copy of. Try again later."
	runOver          = "This is over already, or cannot be stopped any more"
)

// whyRefused says what the owner can read about each reason that the console finds
// before the job does.
var whyRefused = map[string]string{
	backupwork.FailedMissing:    "This backup, or this part of it, is not there any more",
	backupwork.FailedDamaged:    "This backup cannot be read. Choose another one.",
	backupwork.FailedNotAllowed: "This backup is from before Redgres managed this database, so Redgres cannot restore it",
	backupwork.FailedNoDatabase: "This database is not here any more. Look at the list again first.",
	backupwork.FailedName:       "There is a database with this name",
	backupwork.FailedTooMany:    "Three earlier states are still kept. Delete one of them first.",
	backupwork.FailedOldServer:  "PostgreSQL has to be updated before anything is restored",
	backupwork.FailedMajor:      "This backup comes from a newer PostgreSQL than the one on this server",
	backupwork.FailedPostgres:   "PostgreSQL does not answer. Try again later.",
	backupwork.FailedKept:       "This is not there any more",
	oldBackup:                   "This backup is from before 1.4.0 and cannot bring back a deleted database",
}

func newBackupID() string {
	id := make([]byte, 16)
	_, _ = rand.Read(id) // never fails
	return hex.EncodeToString(id)
}

func (s *Server) writeRefused(w http.ResponseWriter, r *http.Request, reason string) {
	s.writeErrorFields(w, r, http.StatusConflict, CodeConflict, whyRefused[reason], map[string]string{"reason": reason})
}

// backupsReady answers the request and returns false when there is nothing here
// that could do it. Without the jobs the backups that are there can still be used.
func (s *Server) backupsReady(w http.ResponseWriter, r *http.Request, needJobs bool) bool {
	message, problem := "", s.backupProblem()
	switch problem {
	case problemAppOnly:
		message = backupsAppOnly
	case problemOff:
		message = backupsOff
	case problemJobMissing:
		if needJobs {
			message = backupsMissing
		}
	}
	if message != "" {
		s.writeErrorFields(w, r, http.StatusServiceUnavailable, CodeDependencyUnavailable, message, map[string]string{"reason": problem})
	}
	return message == ""
}

// backupsSettled is how both jobs stand, once their last requests are settled. It
// answers the request and returns false when nobody can tell. The caller holds
// backups.mu.
func (s *Server) backupsSettled(w http.ResponseWriter, r *http.Request) (run, restore jobView, ok bool) {
	run, restore, err := s.settleJobs(time.Now())
	if err != nil {
		s.noteBackupFailure("request", err)
		s.writeError(w, r, http.StatusServiceUnavailable, CodeDependencyUnavailable, storageUnavailable)
		return run, restore, false
	}
	return run, restore, true
}

// askJob gives a request to its job and answers. The caller holds backups.mu and
// has checked the request.
func (s *Server) askJob(w http.ResponseWriter, r *http.Request, job jobName, id string, at time.Time, request any, action, target string, meta map[string]any) {
	body, err := json.Marshal(request)
	if err != nil {
		s.writeError(w, r, http.StatusInternalServerError, CodeInternal, "Internal server error")
		return
	}
	ask := &jobAsked{job: job, id: id, at: at, request: string(body), action: action, target: target, meta: meta,
		actor: sessionFrom(r).Username, requestID: requestID(r), clientIP: requestClientIP(r)}
	if err := ask.begin(s.db); err != nil {
		s.noteBackupFailure("request", err)
		s.writeError(w, r, http.StatusServiceUnavailable, CodeDependencyUnavailable, storageUnavailable)
		return
	}
	if err := writeForJob(s.backups.host.requestFile(job), body); err != nil {
		s.log.Error("backup request not written", slog.String("error", err.Error()), slog.String("request_id", requestID(r)))
		run := &jobRun{id: id, startedAt: at}
		run.end(at, backupwork.FailedNotStarted)
		if err := ask.end(s.db, run, nil); err != nil {
			s.noteBackupFailure("request", err)
		}
		s.writeError(w, r, http.StatusServiceUnavailable, CodeDependencyUnavailable, backupsUnwritten)
		return
	}
	s.backups.wakeUp()
	s.writeJSON(w, r, http.StatusAccepted, map[string]string{"id": id, "request_id": requestID(r)})
}

func (a *jobAsked) restoreRequest() backupwork.Request {
	var request backupwork.Request
	if a != nil {
		_ = json.Unmarshal([]byte(a.request), &request) // it was written here
	}
	return request
}

// handleBackupRun needs no password as long as the backup only adds something. When others
// have to make room, the owner names those that he was shown.
func (s *Server) handleBackupRun(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Remove        []string `json:"remove"`
		OwnerPassword string   `json:"owner_password"`
	}
	if err := decodeJSON(r, &body); err != nil {
		s.writeDecodeError(w, r, err)
		return
	}
	request := backupwork.BackupRequest{ID: newBackupID(), At: time.Now().UTC(), Remove: body.Remove}
	if request.Validate() != nil {
		s.writeErrorFields(w, r, http.StatusBadRequest, CodeValidationError, "Say which backups may go", map[string]string{"remove": "invalid"})
		return
	}
	if !s.backupsReady(w, r, true) {
		return
	}
	s.backups.mu.Lock()
	defer s.backups.mu.Unlock()
	run, restore, ok := s.backupsSettled(w, r)
	if !ok {
		return
	}
	now := time.Now().UTC()
	if run.busy() || restore.busy() {
		s.writeError(w, r, http.StatusConflict, CodeOperationInProgress, backupsBusy)
		return
	}
	if run.backup != nil {
		if wait := pauseSeconds(run.backup, now); wait > 0 {
			s.writeErrorFields(w, r, http.StatusConflict, CodeConflict, backupsPause, map[string]string{"wait_seconds": strconv.Itoa(wait)})
			return
		}
	}
	meta := map[string]any{}
	if len(request.Remove) > 0 {
		if !s.mayGo(request.Remove, run, now) {
			s.writeErrorFields(w, r, http.StatusConflict, CodeConflict, backupChanged, map[string]string{"reason": "changed"})
			return
		}
		meta["remove"] = len(request.Remove)
		if !s.reauthenticate(w, r, body.OwnerPassword, auditBackupRun, "server", meta) {
			return
		}
	}
	request.At = time.Now().UTC() // the password took a moment
	s.askJob(w, r, backupJob, request.ID, request.At, request, auditBackupRun, "server", meta)
}

// mayGo reports whether the page would name all of these now.
func (s *Server) mayGo(ids []string, run jobView, now time.Time) bool {
	free, current := s.backups.host.free(s.cfg.BackupCatalogDir), ""
	if free == nil {
		return false
	}
	if manifest, err := backup.LoadCurrent(s.cfg.BackupCatalogDir); err == nil {
		current = manifest.BackupSetID
	}
	goes := s.goesForRoom(s.storedBackups(run.backup, false, now), run.backup, *free, current, now)
	return !slices.ContainsFunc(ids, func(id string) bool { return !slices.Contains(goes, id) })
}

// handleBackupStop tells the job which run the owner wants to end. The job looks at
// it once a second.
func (s *Server) handleBackupStop(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ID string `json:"id"`
	}
	if err := decodeJSON(r, &body); err != nil {
		s.writeDecodeError(w, r, err)
		return
	}
	if !backupwork.ValidID(body.ID) {
		s.writeErrorFields(w, r, http.StatusBadRequest, CodeValidationError, "Say what should be stopped", map[string]string{"id": "invalid"})
		return
	}
	if !s.backupsReady(w, r, true) {
		return
	}
	s.backups.mu.Lock()
	defer s.backups.mu.Unlock()
	run, restore, ok := s.backupsSettled(w, r)
	if !ok {
		return
	}
	target := ""
	for _, one := range []*jobRun{run.asked, run.last} {
		if one.busy() && one.id == body.ID {
			target = "backup"
		}
	}
	for _, one := range []*jobRun{restore.asked, restore.last} {
		if one.busy() && one.id == body.ID && (!restore.recorded(one) || restore.restore.CanStop) {
			target = "restore"
		}
	}
	if target == "" {
		s.writeError(w, r, http.StatusConflict, CodeConflict, runOver)
		return
	}
	outcome := "success"
	err := writeForJob(s.backups.host.stop, []byte(body.ID))
	if err != nil {
		s.log.Error("backup stop not written", slog.String("error", err.Error()), slog.String("request_id", requestID(r)))
		outcome = "failure"
	}
	auditErr := s.audit.Record(sessionFrom(r).Username, auditBackupStop, target, outcome, requestID(r), requestClientIP(r), map[string]any{})
	switch {
	case err != nil:
		s.writeError(w, r, http.StatusServiceUnavailable, CodeDependencyUnavailable, backupsUnwritten)
	case auditErr != nil:
		s.writeError(w, r, http.StatusServiceUnavailable, CodeDependencyUnavailable, storageUnavailable)
	default:
		s.writeJSON(w, r, http.StatusAccepted, map[string]string{"id": body.ID, "request_id": requestID(r)})
	}
}

func (s *Server) handleBackupRestore(w http.ResponseWriter, r *http.Request) {
	var body struct {
		BackupID      string          `json:"backup_id"`
		What          backupwork.What `json:"what"`
		Database      string          `json:"database"`
		Way           backupwork.Way  `json:"way"`
		OwnerPassword string          `json:"owner_password"`
	}
	if err := decodeJSON(r, &body); err != nil {
		s.writeDecodeError(w, r, err)
		return
	}
	request := backupwork.Request{ID: newBackupID(), At: time.Now().UTC(), Action: backupwork.Restore,
		Backup: body.BackupID, What: body.What, Database: body.Database, Way: body.Way}
	if request.Validate() != nil {
		field := "way"
		switch {
		case !backupwork.ValidID(body.BackupID):
			field = "backup_id"
		case body.What != backupwork.WhatDatabase && body.What != backupwork.WhatRedis:
			field = "what"
		case (body.What == backupwork.WhatDatabase) != backupwork.ValidName(body.Database):
			field = "database"
		}
		s.writeErrorFields(w, r, http.StatusBadRequest, CodeValidationError, "Say what should be restored, and how", map[string]string{field: "invalid"})
		return
	}
	if postgresadmin.NewPolicy(s.liveConfig()).DatabaseDenied(request.Database) {
		s.writeError(w, r, http.StatusForbidden, CodeProtectedResource, "This PostgreSQL name is protected")
		return
	}
	if !s.backupsReady(w, r, true) {
		return
	}
	// Held until the request is written, so that nobody deletes the backup meanwhile.
	s.backups.mu.Lock()
	defer s.backups.mu.Unlock()
	run, restore, ok := s.backupsSettled(w, r)
	if !ok {
		return
	}
	if restore.busy() { // it waits for a backup by itself
		s.writeError(w, r, http.StatusConflict, CodeOperationInProgress, backupsBusy)
		return
	}
	from := findBackup(s.storedBackups(run.backup, run.last.busy(), time.Now()), body.BackupID)
	if reason := s.whyNoRestore(r.Context(), from, request); reason != "" {
		s.writeRefused(w, r, reason)
		return
	}
	request.Opened = from.fromFile()
	target, meta := string(backupwork.WhatRedis), map[string]any{"backup": from.id, "made_at": from.madeAt.Format(time.RFC3339), "way": string(request.Way)}
	if request.What == backupwork.WhatDatabase {
		target = request.Database
	}
	if !s.reauthenticate(w, r, body.OwnerPassword, auditBackupRestore, target, meta) {
		return
	}
	request.At = time.Now().UTC() // the password took a moment
	s.askJob(w, r, restoreJob, request.ID, request.At, request, auditBackupRestore, target, meta)
}

func findBackup(list []*storedBackup, id string) *storedBackup {
	for _, one := range list {
		if one.id == id && one.test != testRunning {
			return one
		}
	}
	return nil
}

// whyNoRestore looks for what the job would find out only after the password. It
// leaves room, versions of Redis and extensions to the job.
func (s *Server) whyNoRestore(ctx context.Context, from *storedBackup, request backupwork.Request) string {
	if from == nil {
		return backupwork.FailedMissing
	}
	if request.What == backupwork.WhatRedis {
		switch {
		case from.redisFile == "":
			return backupwork.FailedMissing
		case from.isShut(from.redisFile):
			return backupwork.FailedDamaged
		case keptOf(s.keptList(), backupwork.WhatRedis, "") >= backupwork.MaxKept:
			return backupwork.FailedTooMany
		}
		return ""
	}
	if from.database(request.Database) == nil {
		return backupwork.FailedMissing
	}
	live := s.liveProjects(ctx)
	if live == nil {
		return backupwork.FailedPostgres
	}
	if needed := backupwork.SafePostgres[live.Version/10000]; needed == 0 || live.Version < needed {
		return backupwork.FailedOldServer
	}
	_, there := live.Databases[request.Database]
	switch {
	case request.Way == backupwork.Back && there:
		return backupwork.FailedName
	case request.Way != backupwork.Back && !there:
		return backupwork.FailedNoDatabase
	}
	return whyNotRestored(from, request.Database, *live, s.keptList())
}

// handleKeptExchange lets a kept one and the present one change places.
func (s *Server) handleKeptExchange(w http.ResponseWriter, r *http.Request) {
	var body struct {
		OwnerPassword string `json:"owner_password"`
	}
	if err := decodeJSON(r, &body); err != nil {
		s.writeDecodeError(w, r, err)
		return
	}
	s.askAboutKept(w, r, backupwork.Exchange, auditBackupExchange, body.OwnerPassword, func(string) bool { return true })
}

// handleKeptDelete deletes a kept one. The gate of ADR-011 is not asked: root's
// list says that it is only there because of a restore.
func (s *Server) handleKeptDelete(w http.ResponseWriter, r *http.Request) {
	var body struct {
		NameConfirmation string `json:"name_confirmation"`
		OwnerPassword    string `json:"owner_password"`
	}
	if err := decodeJSON(r, &body); err != nil {
		s.writeDecodeError(w, r, err)
		return
	}
	s.askAboutKept(w, r, backupwork.Forget, auditBackupForget, body.OwnerPassword, func(name string) bool { return body.NameConfirmation == name })
}

func (s *Server) askAboutKept(w http.ResponseWriter, r *http.Request, action backupwork.Action, auditAction, ownerPassword string, confirmed func(name string) bool) {
	id := chi.URLParam(r, "id")
	if !backupwork.ValidID(id) {
		s.writeError(w, r, http.StatusNotFound, CodeNotFound, "Not found")
		return
	}
	if !s.backupsReady(w, r, true) {
		return
	}
	s.backups.mu.Lock()
	defer s.backups.mu.Unlock()
	_, restore, ok := s.backupsSettled(w, r)
	if !ok {
		return
	}
	if restore.busy() {
		s.writeError(w, r, http.StatusConflict, CodeOperationInProgress, backupsBusy)
		return
	}
	kept := s.keptList()
	at := slices.IndexFunc(kept, func(one backupwork.Kept) bool { return one.ID == id })
	if at < 0 {
		s.writeRefused(w, r, backupwork.FailedKept)
		return
	}
	target, meta := keptRedisName, map[string]any{"state": string(kept[at].State)}
	if kept[at].What != backupwork.WhatRedis {
		target = kept[at].Name
		say(meta, "of", kept[at].Of)
	}
	if !confirmed(target) {
		s.writeErrorFields(w, r, http.StatusBadRequest, CodeValidationError, "Type the name again to confirm", map[string]string{"name_confirmation": "invalid"})
		return
	}
	meta["made_at"] = kept[at].StateAt.UTC().Format(time.RFC3339)
	if !s.reauthenticate(w, r, ownerPassword, auditAction, target, meta) {
		return
	}
	request := backupwork.Request{ID: newBackupID(), At: time.Now().UTC(), Action: action, Kept: id}
	s.askJob(w, r, restoreJob, request.ID, request.At, request, auditAction, target, meta)
}

// handleBackupDelete removes one backup. This account owns the folders, so no job
// is needed, but none may be at work in them.
func (s *Server) handleBackupDelete(w http.ResponseWriter, r *http.Request) {
	var body struct {
		OwnerPassword string   `json:"owner_password"`
		LastOf        []string `json:"last_of"`
	}
	if err := decodeJSON(r, &body); err != nil {
		s.writeDecodeError(w, r, err)
		return
	}
	id := chi.URLParam(r, "id")
	if !s.backupsReady(w, r, false) {
		return
	}
	s.backups.mu.Lock()
	defer s.backups.mu.Unlock()
	run, restore, ok := s.backupsSettled(w, r)
	if !ok {
		return
	}
	if run.busy() || restore.busy() {
		s.writeError(w, r, http.StatusConflict, CodeOperationInProgress, backupsBusy)
		return
	}
	now := time.Now()
	list := s.storedBackups(run.backup, false, now)
	one := findBackup(list, id)
	if one == nil {
		s.writeError(w, r, http.StatusNotFound, CodeNotFound, backupGone)
		return
	}
	lastOf := []string{}
	if !one.fromFile() {
		copies := copiesOf(list)
		if one == copies.newestGood {
			s.writeErrorFields(w, r, http.StatusConflict, CodeConflict, backupNewest, map[string]string{"reason": "newest_good"})
			return
		}
		live := s.liveProjects(r.Context())
		if live == nil {
			s.writeError(w, r, http.StatusServiceUnavailable, CodeDependencyUnavailable, backupsUnknown)
			return
		}
		lastOf = copies.lastOf(one, *live, postgresadmin.NewPolicy(s.cfg))
	}
	slices.Sort(body.LastOf)
	if !slices.Equal(body.LastOf, lastOf) {
		s.writeErrorFields(w, r, http.StatusConflict, CodeConflict, backupChanged, map[string]string{"reason": "changed"})
		return
	}
	target, meta := one.madeAt.Format(time.RFC3339), map[string]any{"backup": one.id, "last_of": len(lastOf)}
	if !s.reauthenticate(w, r, body.OwnerPassword, auditBackupDelete, target, meta) {
		return
	}
	// The timer does not ask the console, and the password took a moment.
	if s.viewJob(backupJob, run.ask, time.Now()).busy() || s.viewJob(restoreJob, restore.ask, time.Now()).busy() {
		s.writeError(w, r, http.StatusConflict, CodeOperationInProgress, backupsBusy)
		return
	}
	outcome := "success"
	err := s.removeBackup(one)
	if err != nil {
		s.log.Error("backup not deleted", slog.String("backup", one.id), slog.String("error", err.Error()), slog.String("request_id", requestID(r)))
		outcome = "failure"
	}
	auditErr := s.audit.Record(sessionFrom(r).Username, auditBackupDelete, target, outcome, requestID(r), requestClientIP(r), meta)
	switch {
	case err != nil:
		s.writeError(w, r, http.StatusServiceUnavailable, CodeDependencyUnavailable, backupNotDeleted)
	case auditErr != nil:
		s.writeError(w, r, http.StatusServiceUnavailable, CodeDependencyUnavailable, storageUnavailable)
	default:
		s.writeJSON(w, r, http.StatusOK, map[string]string{"request_id": requestID(r)})
	}
}

// removeBackup takes the backup out of the list in one step and then its files. A
// name of the job, or of the console for what came from a file, makes sure that a
// cut in between leaves nothing for ever.
func (s *Server) removeBackup(one *storedBackup) error {
	if one.fromFile() {
		opened, err := securefile.OpenDir(s.backups.host.opened)
		if err != nil {
			return err
		}
		defer opened.Close()
		return s.removeFolder(opened, one.id, halfOpened+one.id)
	}
	sets, err := openSets(s.cfg.BackupCatalogDir)
	if err != nil {
		return err
	}
	defer sets.Close()
	return s.removeFolder(sets, one.id, leftByRun+one.id)
}

func (s *Server) removeFolder(parent *os.Root, name, aside string) error {
	if err := parent.Rename(name, aside); err != nil {
		return fmt.Errorf("rename: %w", err)
	}
	if err := parent.RemoveAll(aside); err != nil {
		// It is not in the list any more, and the next cleaning goes on.
		s.noteBackupFailure("clean", errors.New("a deleted backup is not removed completely yet"))
	}
	return nil
}
