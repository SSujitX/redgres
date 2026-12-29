package httpapi

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/SSujitX/redgres/internal/backup"
	"github.com/SSujitX/redgres/internal/backupwork"
	"github.com/SSujitX/redgres/internal/postgresadmin"
)

// The page Backup and restore (ADR-025).

const (
	problemAppOnly    = "app_only"
	problemOff        = "off"
	problemJobMissing = "job_missing"

	notOnThisServer = "not_allowed"
	oldBackup       = "old_backup"

	// projectsWait is how long the page waits for PostgreSQL.
	projectsWait = 3 * time.Second
)

type backupsBody struct {
	Available    bool            `json:"available"`
	Problem      string          `json:"problem"`
	KeepDays     int             `json:"keep_days"`
	Schedule     *scheduleBody   `json:"schedule"`
	Overdue      bool            `json:"overdue"`
	Backup       *backupJobBody  `json:"backup"`
	UsualSeconds int             `json:"usual_seconds"`
	WaitSeconds  int             `json:"wait_seconds"`
	Restore      *restoreJobBody `json:"restore"`
	Moved        *movedBody      `json:"moved"`
	File         *incomingBody   `json:"file"`
	Backups      []backupItem    `json:"backups"`
	Deleted      []deletedItem   `json:"deleted"`
	Kept         []keptItem      `json:"kept"`
	Room         *backupRoom     `json:"room"`
	Postgres     *backupPostgres `json:"postgres"`
	Downloaded   *downloadedItem `json:"downloaded"`
	// DropBackupID is the backup that the deletion of a database asks for: the newest that
	// was tested, or the newest of all when none can open the way.
	DropBackupID string      `json:"drop_backup_id"`
	Copies       *copiesBody `json:"copies"`
	RequestID    string      `json:"request_id"`
}

type backupJobBody struct {
	ID        string          `json:"id"`
	By        backupwork.By   `json:"by"`
	Running   bool            `json:"running"`
	Waiting   bool            `json:"waiting"`
	Step      backupwork.Step `json:"step"`
	Done      int             `json:"done"`
	Total     int             `json:"total"`
	StartedAt time.Time       `json:"started_at"`
	EndedAt   *time.Time      `json:"ended_at"`
	Failed    string          `json:"failed"`
	BackupID  string          `json:"backup_id"`
	NeedBytes int64           `json:"need_bytes"`
	FreeBytes int64           `json:"free_bytes"`
}

type restoreJobBody struct {
	ID          string             `json:"id"`
	Action      string             `json:"action"`
	What        backupwork.What    `json:"what"`
	Way         backupwork.Way     `json:"way"`
	Database    string             `json:"database"`
	KeptID      string             `json:"kept_id"`
	BackupID    string             `json:"backup_id"`
	BackupAt    *time.Time         `json:"backup_at"`
	Running     bool               `json:"running"`
	Waiting     bool               `json:"waiting"`
	CanStop     bool               `json:"can_stop"`
	Step        backupwork.Step    `json:"step"`
	Done        int                `json:"done"`
	Total       int                `json:"total"`
	StartedAt   time.Time          `json:"started_at"`
	EndedAt     *time.Time         `json:"ended_at"`
	Failed      string             `json:"failed"`
	Detail      string             `json:"detail"`
	Missing     []string           `json:"missing_extensions"`
	NeedBytes   int64              `json:"need_bytes"`
	FreeBytes   int64              `json:"free_bytes"`
	Name        string             `json:"name"`
	KeptName    string             `json:"kept_name"`
	KeptState   string             `json:"kept_state"`
	Keys        int64              `json:"keys"`
	NewPassword bool               `json:"new_password"`
	LeftOut     []backupwork.Left  `json:"left_out"`
	LeftCount   int                `json:"left_count"`
	Databases   []restoredDatabase `json:"databases"`
	Parts       []partBody         `json:"parts"`
}

type restoredDatabase struct {
	Name        string   `json:"name"`
	Failed      string   `json:"failed"`
	Detail      string   `json:"detail"`
	Missing     []string `json:"missing_extensions"`
	NewPassword bool     `json:"new_password"`
}

func restoredDatabases(outcomes []backupwork.Outcome) []restoredDatabase {
	databases := make([]restoredDatabase, 0, len(outcomes))
	for _, one := range outcomes {
		databases = append(databases, restoredDatabase{Name: one.Name, Failed: one.Failed, Detail: shortText(one.Detail), NewPassword: one.NewPassword,
			Missing: missingExtensions(one.Failed, one.Detail, one.MissingExtensions)})
	}
	return databases
}

func missingExtensions(failed, detail string, all []string) []string {
	names := []string{}
	for _, name := range backupwork.ExtensionsOf(failed, detail, all) {
		names = append(names, shortText(name))
	}
	return names
}

// partBody is what else than a database did not come along, see RestoreRun.Parts.
type partBody struct {
	Name   string `json:"name"`
	Failed string `json:"failed"`
	Detail string `json:"detail"`
}

func partsOf(outcomes []backupwork.Outcome) []partBody {
	parts := make([]partBody, 0, len(outcomes))
	for _, one := range outcomes {
		parts = append(parts, partBody{one.Name, one.Failed, shortText(one.Detail)})
	}
	return parts
}

type movedBody struct {
	BackupID   string             `json:"backup_id"`
	BackupAt   *time.Time         `json:"backup_at"`
	EndedAt    time.Time          `json:"ended_at"`
	FilesUntil time.Time          `json:"files_until"`
	Databases  []restoredDatabase `json:"databases"`
	Parts      []partBody         `json:"parts"`
	LeftOut    []backupwork.Left  `json:"left_out"`
	LeftCount  int                `json:"left_count"`
}

type backupItem struct {
	ID         string                 `json:"id"`
	MadeAt     time.Time              `json:"made_at"`
	By         backupwork.By          `json:"by"`
	Server     string                 `json:"server"`
	Postgres   string                 `json:"postgres"`
	Until      *time.Time             `json:"until"`
	SizeBytes  int64                  `json:"size_bytes"`
	FileBytes  *int64                 `json:"file_bytes"`
	Test       string                 `json:"test"`
	NewestGood bool                   `json:"newest_good"`
	LastOf     []string               `json:"last_of"`
	Databases  []backupDatabase       `json:"databases"`
	Missing    []backupwork.Forgotten `json:"missing"`
	Outside    []backupwork.Outside   `json:"outside"`
	Redis      *backupRedis           `json:"redis"`
	// Without are the parts beside the databases that it lacks, Untested what its restore
	// test left out, each with the reason.
	Without  []backup.Gap `json:"without"`
	Untested []backup.Gap `json:"untested"`
}

type backupDatabase struct {
	Name      string `json:"name"`
	SizeBytes *int64 `json:"size_bytes"`
	Test      string `json:"test"`
	Restore   string `json:"restore"`
}

type backupRedis struct {
	Keys  int64 `json:"keys"`
	Users int   `json:"users"`
}

type deletedItem struct {
	Name     string    `json:"name"`
	BackupID string    `json:"backup_id"`
	At       time.Time `json:"at"`
	Until    time.Time `json:"until"`
}

type keptItem struct {
	ID        string           `json:"id"`
	What      backupwork.What  `json:"what"`
	State     backupwork.State `json:"state"`
	Name      string           `json:"name"`
	Of        string           `json:"of"`
	StateAt   time.Time        `json:"state_at"`
	PresentAt *time.Time       `json:"present_at"`
	MadeAt    time.Time        `json:"made_at"`
	SizeBytes int64            `json:"size_bytes"`
	Keys      int64            `json:"keys"`
}

type backupRoom struct {
	FreeBytes    int64 `json:"free_bytes"`
	BackupsBytes int64 `json:"backups_bytes"`
	// LeastBytes is what the last backup needed to be free before it began, and WantBytes
	// the same with the room for its restore test. Both are 0 until one was made.
	LeastBytes int64 `json:"least_bytes"`
	WantBytes  int64 `json:"want_bytes"`
	// Goes names the backups of the last two days that have to go for the next one.
	Goes []string `json:"goes"`
}

type backupPostgres struct {
	Version string `json:"version"`
	Ready   bool   `json:"ready"`
	Needed  string `json:"needed"`
}

type downloadedItem struct {
	BackupID string    `json:"backup_id"`
	At       time.Time `json:"at"`
}

// projectCatalog is the part of PostgreSQL that the page needs.
type projectCatalog interface {
	Projects(ctx context.Context) (postgresadmin.Projects, error)
}

// liveProjects returns nil when PostgreSQL does not answer.
func (s *Server) liveProjects(ctx context.Context) *postgresadmin.Projects {
	catalog, ok := s.postgres.(projectCatalog)
	if !ok {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, projectsWait)
	defer cancel()
	live, err := catalog.Projects(ctx)
	if err != nil {
		if ctx.Err() == nil {
			s.noteBackupFailure("postgres", err)
		}
		return nil
	}
	return &live
}

// backupProblem says why there are no backups here, in the order of what helps.
func (s *Server) backupProblem() string {
	host := s.cfg.PostgresHost
	switch {
	// The rule of the job: it saves only what runs on this server.
	case !s.cfg.PostgresConfigured() || !s.cfg.RedisConfigured() || !loopbackHost(host) && !filepath.IsAbs(host):
		return problemAppOnly
	case s.cfg.BackupCatalogDir == "":
		return problemOff
	case !s.backups.host.installed():
		return problemJobMissing
	}
	return ""
}

func (s *Server) handleBackups(w http.ResponseWriter, r *http.Request) {
	now := time.Now()
	body := backupsBody{Problem: s.backupProblem(), KeepDays: s.cfg.BackupKeep, RequestID: requestID(r),
		Backups: []backupItem{}, Deleted: []deletedItem{}, Kept: []keptItem{}}
	body.Available = body.Problem == ""
	if body.Problem == problemAppOnly || body.Problem == problemOff {
		s.writeJSON(w, r, http.StatusOK, body)
		return
	}
	schedule := s.backupSchedule()
	body.Schedule, body.KeepDays = s.scheduleOf(schedule, now), s.keepDays(schedule)
	asked, err := loadJobAsked(s.db, backupJob)
	var restoreAsked *jobAsked
	if err == nil {
		restoreAsked, err = loadJobAsked(s.db, restoreJob)
	}
	if err == nil {
		body.Downloaded, err = lastDownload(s.db)
	}
	if err != nil {
		s.noteBackupFailure("request", err)
		s.writeError(w, r, http.StatusServiceUnavailable, CodeDependencyUnavailable, storageUnavailable)
		return
	}
	run, restore := s.viewJob(backupJob, asked, now), s.viewJob(restoreJob, restoreAsked, now)
	body.Backup, body.Restore = backupJobOf(run), restoreJobOf(restore)
	if last := run.backup; last != nil {
		body.UsualSeconds, body.WaitSeconds = max(0, last.Seconds), pauseSeconds(last, now)
	}
	body.File, body.Copies = s.incomingView(), s.copiesView()

	list := s.storedBackups(run.backup, run.last.busy(), now)
	body.Overdue = s.backupOverdue(r.Context(), newestOwn(list, now), now)
	kept := s.keptList()
	live, policy, copies := s.liveProjects(r.Context()), postgresadmin.NewPolicy(s.cfg), copiesOf(list)
	body.Moved = s.movedHere(live)
	if live != nil {
		needed := backupwork.SafePostgres[live.Version/10000]
		body.Postgres = &backupPostgres{Version: versionText(live.Version), Ready: needed != 0 && live.Version >= needed, Needed: versionText(needed)}
		missed := s.deletedSince()
		for name, from := range copies.back {
			if _, there := live.Databases[name]; !there && !policy.DatabaseDenied(name) {
				since, ok := missed[name]
				if !ok || since.After(now) {
					since = now // the next backup is the first that misses it
				}
				body.Deleted = append(body.Deleted, deletedItem{Name: name, BackupID: from.id, At: from.madeAt, Until: since.Add(backupwork.DeletedLife).UTC()})
			}
		}
		slices.SortFunc(body.Deleted, func(a, b deletedItem) int { return strings.Compare(a.Name, b.Name) })
	}
	var total int64
	key := s.vaultKeySize()
	for _, one := range list {
		total += one.bytes
		item := backupItem{ID: one.id, MadeAt: one.madeAt, By: one.by, Postgres: versionText(one.postgres), SizeBytes: one.bytes, FileBytes: s.downloadSize(one, key), Test: one.test,
			NewestGood: one == copies.newestGood, LastOf: []string{}, Databases: []backupDatabase{}, Missing: orEmpty(one.missing), Outside: orEmpty(one.outside),
			Without: orEmpty(one.without), Untested: orEmpty(one.untested)}
		if one.fromFile() {
			item.Server, item.Until = one.server, &one.until
		}
		if one.redis != nil {
			item.Redis = &backupRedis{Keys: one.redis.Keys, Users: one.redis.Users}
		}
		if live != nil && !one.fromFile() {
			item.LastOf = copies.lastOf(one, *live, policy)
		}
		for _, db := range one.databases {
			if policy.DatabaseDenied(db.name) {
				continue
			}
			state := backupDatabase{Name: db.name, SizeBytes: db.bytes, Test: db.test}
			if live != nil {
				state.Restore = whyNotRestored(one, db.name, *live, kept)
			}
			item.Databases = append(item.Databases, state)
		}
		body.Backups = append(body.Backups, item)
	}
	for _, one := range kept {
		item := keptItem{ID: one.ID, What: one.What, State: one.State, Name: one.Name, Of: one.Of, StateAt: one.StateAt.UTC(), MadeAt: one.MadeAt.UTC(), SizeBytes: one.Bytes, Keys: one.Keys}
		if !one.PresentAt.IsZero() {
			at := one.PresentAt.UTC()
			item.PresentAt = &at
		}
		body.Kept = append(body.Kept, item)
	}
	if current, err := backup.LoadCurrent(s.cfg.BackupCatalogDir); err == nil {
		body.DropBackupID = current.BackupSetID
	}
	if free := s.backups.host.free(s.cfg.BackupCatalogDir); free != nil {
		body.Room = &backupRoom{FreeBytes: *free, BackupsBytes: total, Goes: s.goesForRoom(list, run.backup, *free, body.DropBackupID, now)}
		if last := run.backup; last != nil {
			body.Room.LeastBytes, body.Room.WantBytes = max(0, last.LeastBytes), max(0, last.WantBytes)
		}
	}
	s.writeJSON(w, r, http.StatusOK, body)
}

// goesForRoom names the backups of the last two days that have to go before the next one
// begins, by the rule of the job. What it needs is what the last one needed. Nobody knows
// that before the first one of this version, and then the job says what is missing.
func (s *Server) goesForRoom(list []*storedBackup, last *backupwork.BackupRun, free int64, current string, now time.Time) []string {
	goes := []string{}
	if last == nil || last.LeastBytes <= 0 {
		return goes
	}
	var sets []backupwork.StoredSet
	for _, one := range list {
		if !one.fromFile() && one.test != testRunning {
			sets = append(sets, one.rule)
		}
	}
	rule := backupwork.Retain(sets, s.keepDays(s.backupSchedule()), now, nil, current)
	for _, one := range backupwork.ForRoom(rule.Spare, free, last.LeastBytes, max(last.LeastBytes, last.WantBytes)) {
		if len(goes) < backupwork.MaxRemove {
			goes = append(goes, one.ID)
		}
	}
	return goes
}

// newestOwn is when the newest backup of this server was made, or the zero time. One from
// the future was made while the clock was wrong and says nothing. One that is still tested
// does not count yet, so that both routes say the same.
func newestOwn(list []*storedBackup, now time.Time) (at time.Time) {
	for _, one := range list {
		if !one.fromFile() && one.test != testRunning && one.madeAt.After(at) && !one.madeAt.After(now) {
			at = one.madeAt
		}
	}
	return at
}

// outsideOf names the databases that nobody made with Redgres, as the newest backup of this
// server found them. It is without them as a file for a new server.
func outsideOf(list []*storedBackup) (names []string) {
	i := slices.IndexFunc(list, func(one *storedBackup) bool { return !one.fromFile() && one.test != testRunning })
	if i < 0 {
		return nil
	}
	for _, one := range list[i].outside {
		if one.Kind == "database" {
			names = append(names, one.Name)
		}
	}
	return names
}

func versionText(number int) string {
	if number == 0 {
		return ""
	}
	return fmt.Sprintf("%d.%d", number/10000, number%10000)
}

// pauseSeconds is how long the next backup by hand has to wait, rounded up. The job
// does not believe in a longer wait than this either: the clock was put back.
func pauseSeconds(run *backupwork.BackupRun, now time.Time) int {
	if run.PauseUntil == nil {
		return 0
	}
	left := run.PauseUntil.Sub(now)
	if left <= 0 || left >= 24*time.Hour {
		return 0
	}
	return int(math.Ceil(left.Seconds()))
}

func backupJobOf(view jobView) *backupJobBody {
	run := view.last
	if run == nil {
		return nil
	}
	body := &backupJobBody{ID: run.id, By: backupwork.ByOwner, Running: run.running, Waiting: run.waiting, StartedAt: run.startedAt, EndedAt: run.endedAt, Failed: run.failed}
	if view.recorded(run) {
		of := view.backup
		body.By, body.BackupID, body.NeedBytes, body.FreeBytes = of.By, of.Backup, of.NeedBytes, of.FreeBytes
		if run.running {
			body.Step, body.Done, body.Total = of.Step, of.Done, of.Total
		}
	}
	return body
}

func restoreJobOf(view jobView) *restoreJobBody {
	run := view.last
	if run == nil {
		return nil
	}
	body := &restoreJobBody{ID: run.id, Running: run.running, Waiting: run.waiting, StartedAt: run.startedAt, EndedAt: run.endedAt, Failed: run.failed,
		Missing: []string{}, LeftOut: []backupwork.Left{}, Databases: []restoredDatabase{}, Parts: []partBody{}}
	request := view.ask.restoreRequest()
	if view.recorded(run) {
		of := view.restore
		request = of.Request
		body.Detail, body.NeedBytes, body.FreeBytes = shortText(of.Detail), of.NeedBytes, of.FreeBytes
		body.Missing = missingExtensions(of.Failed, of.Detail, of.MissingExtensions)
		body.Name, body.KeptName, body.Keys, body.NewPassword = of.Name, of.Kept, of.Keys, of.NewPassword
		body.LeftOut, body.LeftCount = orEmpty(of.LeftOut), of.LeftCount
		if !of.BackupAt.IsZero() {
			at := of.BackupAt.UTC()
			body.BackupAt = &at
		}
		body.Databases, body.Parts = restoredDatabases(of.Databases), partsOf(of.Parts)
		if run.running {
			body.Step, body.Done, body.Total, body.CanStop = of.Step, of.Done, of.Total, of.CanStop
		}
	}
	body.Action, body.What, body.Way, body.Database = string(request.Action), request.What, request.Way, request.Database
	body.KeptID, body.BackupID = request.Kept, request.Backup
	if request.Action == backupwork.Forget {
		body.Action = "delete"
	}
	if request.Kept != "" {
		body.aboutKept(view.ask)
	}
	return body
}

// aboutKept says what an exchange or a deletion is about. Its request has only the number
// of the kept one, which is not in the list any more when the run is over.
func (b *restoreJobBody) aboutKept(ask *jobAsked) {
	name := b.KeptName
	if ask != nil && ask.id == b.ID {
		name = ask.target
		b.Database, _ = ask.meta["of"].(string)
		b.KeptState, _ = ask.meta["state"].(string)
		if b.Action == "delete" {
			b.KeptName = name
		}
	}
	switch name {
	case "": // the job has not come so far, and the console did not ask it
	case keptRedisName:
		b.What = backupwork.WhatRedis
	default:
		b.What = backupwork.WhatDatabase
	}
}

// movedHere says how everything of another server came here, or returns nil when
// nothing did. A database that was missing then can be here by now, whoever made it.
func (s *Server) movedHere(live *postgresadmin.Projects) *movedBody {
	moved, _, err := readCareFile[backupwork.Moved](s.backups.host.moved, maxRunFile)
	if err != nil {
		s.noteBackupFailure("moved", err)
	}
	if moved == nil || !backupwork.ValidID(moved.Backup) {
		return nil
	}
	body := &movedBody{BackupID: moved.Backup, EndedAt: moved.EndedAt.UTC(), FilesUntil: moved.FilesUntil.UTC(),
		Databases: restoredDatabases(moved.Databases), Parts: partsOf(moved.Parts), LeftOut: orEmpty(moved.LeftOut), LeftCount: moved.LeftCount}
	if !moved.BackupAt.IsZero() {
		at := moved.BackupAt.UTC()
		body.BackupAt = &at
	}
	if live != nil {
		for i, one := range body.Databases {
			// Every server has a database postgres, so that one says nothing about the old one.
			if _, there := live.Databases[one.Name]; there && one.Name != "postgres" {
				body.Databases[i].Failed, body.Databases[i].Detail, body.Databases[i].Missing = "", "", []string{}
			}
		}
	}
	return body
}

// shortText cuts a foreign text of the job, as RestoreRun.Detail allows.
func shortText(text string) string {
	const most = 200
	if utf8.RuneCountInString(text) <= most {
		return text
	}
	return string([]rune(text)[:most])
}

// keptList is what restores left behind. Only root writes it.
func (s *Server) keptList() []backupwork.Kept {
	list, _, err := readCareFile[backupwork.KeptList](s.backups.host.kept, maxKeptFile)
	if err != nil {
		s.noteBackupFailure("kept", err)
	}
	if list == nil {
		return nil
	}
	return slices.DeleteFunc(list.Kept, func(one backupwork.Kept) bool { return !backupwork.ValidID(one.ID) })
}

// deletedSince is when the backup job first missed a database. It counts from there
// how long the last good backup stays.
func (s *Server) deletedSince() map[string]time.Time {
	list, _, err := readCareFile[backupwork.DeletedList](s.backups.host.deleted, maxKeptFile)
	if err != nil {
		s.noteBackupFailure("deleted", err)
	}
	if list == nil {
		return nil
	}
	return list.Since
}

// whyNotRestored says why a database of a backup cannot be restored, or nothing.
func whyNotRestored(b *storedBackup, name string, live postgresadmin.Projects, kept []backupwork.Kept) string {
	managed, there := live.Databases[name]
	switch {
	case there && !managed:
		return notOnThisServer
	case !there && !b.described():
		return oldBackup
	case b.postgres/10000 > live.Version/10000:
		return backupwork.FailedMajor
	case b.database(name) != nil && b.isShut(b.database(name).file):
		return backupwork.FailedDamaged
	case there && keptOf(kept, backupwork.WhatDatabase, name) >= backupwork.MaxKept:
		return backupwork.FailedTooMany
	}
	return ""
}

func keptOf(kept []backupwork.Kept, what backupwork.What, of string) (n int) {
	for _, one := range kept {
		if one.What == what && one.Of == of {
			n++
		}
	}
	return n
}

// downloadOf is when a backup was sent to the owner completely, or zero. It is also
// zero when its file does not hold the database: one that somebody made without
// Redgres is in the backup, but not in the file. can is false when this backup has no
// file to download, as one from before 1.4.0.
func (s *Server) downloadOf(id, database string) (_ time.Time, can bool, _ error) {
	one := findBackup(s.storedBackups(nil, false, time.Now()), id)
	can = one != nil && len(one.contents) > 0 && len(one.shut) == 0
	if one == nil || !slices.ContainsFunc(one.contents, func(f backupwork.File) bool { return f.Database == database }) {
		return time.Time{}, can, nil
	}
	var at int64
	err := s.db.QueryRow(`SELECT finished_at FROM backup_downloads WHERE backup = ?`, id).Scan(&at)
	if errors.Is(err, sql.ErrNoRows) {
		return time.Time{}, can, nil
	}
	return time.Unix(at, 0), can, err
}

// whyUntested says why nobody tried to restore a database of this backup. It is empty when
// somebody did, or when the backup says nothing about it.
func (s *Server) whyUntested(id, database string) string {
	one := findBackup(s.storedBackups(nil, false, time.Now()), id)
	if one == nil {
		return ""
	}
	for _, gap := range one.untested {
		if gap.Part == backup.PartDatabases || gap.Part == backup.PartDatabase && gap.Name == database {
			return gap.Reason
		}
	}
	return ""
}

func lastDownload(db *sql.DB) (*downloadedItem, error) {
	var item downloadedItem
	var at int64
	err := db.QueryRow(`SELECT backup, finished_at FROM backup_downloads ORDER BY finished_at DESC LIMIT 1`).Scan(&item.BackupID, &at)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	item.At = time.Unix(at, 0).UTC()
	return &item, err
}
