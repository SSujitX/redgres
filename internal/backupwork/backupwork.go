// Package backupwork is what the console and the root jobs for backups and
// restores say to each other (ADR-025). The console writes a request, a job
// writes what it does and what it left behind. It also describes what lies in a
// backup beside the manifest, on this server and in a downloaded file.
//
// Nothing that is read with this package is trusted because of where it came
// from. Validate says that it has the right form, not that it is true.
package backupwork

import (
	"errors"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	// These belong to the console.
	BackupRequestFile  = "/var/lib/redgres/backup.request"
	RestoreRequestFile = "/var/lib/redgres/restore.request"
	// StopFile holds the ID of the run that the owner wants to end. A job looks at
	// it once a second, removes it, and ends only when it is its own ID.
	StopFile = "/var/lib/redgres/backup.stop"
	// OpenedDir holds the backups that came from a file, unlocked: one folder for
	// each, named by the ID of the backup, with ContentsName and the files.
	OpenedDir = "/var/lib/redgres/opened"
	// IncomingDir holds files that a browser sends, still locked: <id>.part while
	// they come, <id>.age when they are complete, and <id>.json about them.
	IncomingDir = "/var/lib/redgres/incoming"

	// These belong to root. Everybody may read them except what is in PrivateDir.
	Dir            = "/var/lib/redgres-backup"
	BackupRunFile  = Dir + "/backup.json"
	RestoreRunFile = Dir + "/restore.json"
	KeptFile       = Dir + "/kept.json"
	DeletedFile    = Dir + "/deleted.json"
	// PrivateDir holds the lock of the jobs, the record of what a restore made, and
	// the opened files of a restore of everything.
	PrivateDir = Dir + "/private"
	LockFile   = PrivateDir + "/lock"

	// In a backup, beside manifest.json, and in a file.
	InventoryName = "inventory.json"
	// Only in a file and in what was opened from one.
	ContentsName = "contents.json"
	VaultKeyName = "vault-key"
	ReadmeName   = "README.txt"

	// RequestLife is short, so that a request that was left behind does not begin
	// when nobody expects it any more.
	RequestLife = 2 * time.Minute
	// BackupPause lies between two backups by hand, or as long as the last one took
	// when that is more.
	BackupPause = 10 * time.Minute
	// OpenedLife is how long a backup from a file stays in the list, IncomingLife
	// how long a file waits that was not sent to its end or not opened.
	OpenedLife   = 7 * 24 * time.Hour
	IncomingLife = 24 * time.Hour
	// DeletedLife is how long the last good backup of a deleted database is kept.
	DeletedLife = 30 * 24 * time.Hour
	// RecentLife is how long every backup stays, however many there are on one day.
	RecentLife = 48 * time.Hour
	// MaxRemove is how many backups one request may name. A request is a small file.
	MaxRemove = 100

	// MaxRecord is how large a file of a root job can be. The console reads as much.
	MaxRecord = 8 << 20
	// MaxKept is how many databases a restore may leave behind for one project.
	MaxKept = 3
	// PieceBytes is the most that a browser sends at once.
	PieceBytes = 8 << 20
	// MaxName is how many bytes PostgreSQL keeps of a name.
	MaxName = 63

	// RestoreRolePrefix and RestoreDatabasePrefix begin the names of what a restore
	// makes for itself. Eight hexadecimal digits follow. The console and the backup
	// leave these out.
	RestoreRolePrefix     = "redgres_restore_"
	RestoreDatabasePrefix = "redgres_restore_"
)

// SafePostgres has the first version of each major whose programs do not run what a
// prepared archive tells them to (CVE-2026-116314). Older ones restore nothing. Tests on
// older images lower it.
var SafePostgres = map[int]int{19: 190000, 18: 180007, 17: 170012}

// What a restore brings back.
type What string

const (
	WhatDatabase   What = "database"
	WhatRedis      What = "redis"
	WhatEverything What = "everything" // only from the command of root
)

// Way is where a restored database goes.
type Way string

const (
	// Beside leaves the present database alone and makes a copy with a new name.
	Beside Way = "beside"
	// Replace makes the copy and exchanges the names. For Redis it is the only way.
	Replace Way = "replace"
	// Back is for a database that does not exist any more.
	Back Way = "back"
)

// Action is all that the restore job can do.
type Action string

const (
	Restore  Action = "restore"
	Exchange Action = "exchange" // the kept one and the present one change places
	Forget   Action = "forget"   // delete a kept one
)

// Request asks for one action of the restore job. Only the fields of that action
// may be set.
type Request struct {
	ID     string    `json:"id"`
	At     time.Time `json:"at"`
	Action Action    `json:"action"`

	// restore
	Backup   string `json:"backup,omitempty"` // ID of the backup
	Opened   bool   `json:"opened,omitempty"` // it is in OpenedDir, not in the catalog
	What     What   `json:"what,omitempty"`
	Database string `json:"database,omitempty"`
	Way      Way    `json:"way,omitempty"`

	// exchange and forget
	Kept string `json:"kept,omitempty"` // ID of the kept one
}

// BackupRequest asks for a backup now.
type BackupRequest struct {
	ID string    `json:"id"`
	At time.Time `json:"at"`
	// Remove are the backups that the owner agreed to lose when there is no room for the
	// new one. The job takes only those that its own rule can spare.
	Remove []string `json:"remove,omitempty"`
}

var (
	ErrInvalid = errors.New("the request is not one that the job knows")

	hexID = regexp.MustCompile(`^[0-9a-f]{32}$`)
)

// ValidID reports whether id can be the ID of a request, a backup or a kept one.
func ValidID(id string) bool { return hexID.MatchString(id) }

// ValidName reports whether PostgreSQL keeps name as it is. It can still hold any
// letter, so it has to be quoted.
func ValidName(name string) bool {
	return name != "" && len(name) <= MaxName && utf8.ValidString(name) && !strings.ContainsRune(name, 0)
}

// ValidTime reports whether a foreign time can be that of a backup. The clock of a
// server can be wrong by years, but in the year 10000 no date is JSON any more.
func ValidTime(at time.Time) bool {
	year := at.UTC().Year()
	return year >= 1970 && year < 3000
}

func (r BackupRequest) Validate() error {
	if !ValidID(r.ID) || r.At.IsZero() || len(r.Remove) > MaxRemove || slices.ContainsFunc(r.Remove, func(id string) bool { return !ValidID(id) }) {
		return ErrInvalid
	}
	return nil
}

// Validate refuses whatever does not belong to the action. Console and job both
// call it. The console never asks for WhatEverything, and the job does not take it
// from a request.
func (r Request) Validate() error {
	if !ValidID(r.ID) || r.At.IsZero() {
		return ErrInvalid
	}
	ok := false
	switch r.Action {
	case Restore:
		ok = ValidID(r.Backup) && r.Kept == ""
		switch r.What {
		case WhatDatabase:
			ok = ok && ValidName(r.Database) && slices.Contains([]Way{Beside, Replace, Back}, r.Way)
		case WhatRedis:
			ok = ok && r.Database == "" && r.Way == Replace
		default:
			ok = false
		}
	case Exchange, Forget:
		ok = ValidID(r.Kept) && r.Backup == "" && !r.Opened && r.What == "" && r.Database == "" && r.Way == ""
	}
	if !ok {
		return ErrInvalid
	}
	return nil
}

// By is who asked for a backup.
type By string

const (
	ByTimer   By = "timer"
	ByOwner   By = "owner"
	ByFile    By = "file" // it came from a file; only the console says this
	ByUnknown By = ""     // made before 1.4.0
)

// Step is what a job does right now. The console has words for each.
type Step string

const (
	StepWaiting Step = "waiting" // for the other job, or for updates of the server

	// backup
	StepPreparing Step = "preparing"
	StepDatabases Step = "databases" // Done of Total; also in a restore of everything
	StepRedis     Step = "redis"     // the same
	StepRecords   Step = "records"
	StepTesting   Step = "testing" // Done of Total databases
	StepCopying   Step = "copying" // the owner's command for another computer
	StepRemoving  Step = "removing"

	// restore
	StepChecking   Step = "checking"
	StepRestoring  Step = "restoring"
	StepCounting   Step = "counting"
	StepExchanging Step = "exchanging"
	StepCleaning   Step = "cleaning"

	// restore of everything
	StepUsers     Step = "users"
	StepPasswords Step = "passwords"
	StepAccount   Step = "account"
)

// Why a restore failed, or a run did not begin. The console has a sentence for
// each. A backup uses the codes of package backup.
const (
	FailedInvalid     = "invalid_request"
	FailedStopped     = "stopped" // by the owner
	FailedBusy        = "busy"    // the other job or an update did not end in time
	FailedNoSpace     = "no_space"
	FailedOldServer   = "postgres_too_old"  // PostgreSQL has to be updated first
	FailedMissing     = "backup_missing"    // the backup, or this database in it
	FailedDamaged     = "backup_damaged"    // with Detail PostgreSQL did not accept that part of it
	FailedNotAllowed  = "not_allowed"       // not a database that was made with Redgres
	FailedOutside     = "outside"           // only the old server has it: see Outside in Inventory
	FailedNoDatabase  = "database_missing"  // Beside or Replace, and the present one is not there any more
	FailedNoOwner     = "owner_missing"     // the role in Detail, to which a kept one belonged, is gone
	FailedName        = "name_taken"        // Back, and a database has this name again
	FailedTooMany     = "too_many_kept"     // MaxKept
	FailedOldStrings  = "old_strings"       // the database has a setting that PostgreSQL 19 does not know any more
	FailedExtension   = "extension_missing" // MissingExtensions names all, and Detail the first
	FailedRefused     = "dump_refused"      // it holds something that a project cannot have; Detail
	FailedRows        = "rows_differ"
	FailedInUse       = "in_use"   // the names could not be exchanged; the copy is kept
	FailedPrepared    = "prepared" // a prepared transaction holds the database
	FailedPostgres    = "postgres_unavailable"
	FailedRedis       = "redis_failed"
	FailedRedisOld    = "redis_too_old"
	FailedMemory      = "redis_memory" // more data than Redis may hold here
	FailedKept        = "kept_missing" // the kept one is not there any more
	FailedInterrupted = "interrupted"
	FailedNotStarted  = "not_started"
	FailedUnsupported = "not_supported"
	FailedInternal    = "internal"
)

// DetailDownload is the Detail of FailedRedis when Docker Hub did not deliver the newer
// Redis that a restore of everything needs. Redis itself did nothing wrong then.
const DetailDownload = "download"

// BackupRun is the last backup or the one under way. How it ended stands in
// status.json of the catalog too, which older versions read.
type BackupRun struct {
	ID        string     `json:"id"`
	By        By         `json:"by"`
	StartedAt time.Time  `json:"started_at"`
	EndedAt   *time.Time `json:"ended_at,omitempty"`
	Step      Step       `json:"step,omitempty"`
	Done      int        `json:"done,omitempty"`
	Total     int        `json:"total,omitempty"`
	Failed    string     `json:"failed,omitempty"` // a failure code of package backup
	Backup    string     `json:"backup,omitempty"` // ID, as soon as it is complete
	// NeedBytes and FreeBytes are set when there was not enough room.
	NeedBytes int64 `json:"need_bytes,omitempty"`
	FreeBytes int64 `json:"free_bytes,omitempty"`
	// Seconds is how long the last run took that worked.
	Seconds int `json:"seconds,omitempty"`
	// PauseUntil is when the next one by hand can begin.
	PauseUntil *time.Time `json:"pause_until,omitempty"`
	// DailyAt is until when the job knows what became of the automatic backups: when the
	// last one began, or when one by hand was good that took the place of one. One that
	// only waited for a restore did not begin, unless the owner ended it. One that a restart
	// of the server cut off does not count.
	DailyAt time.Time `json:"daily_at,omitzero"`
	// TestedAt is when the last run began whose restore test came to a result. With several
	// backups a day only one of them is tested.
	TestedAt time.Time `json:"tested_at,omitzero"`
	// LeastBytes is what the last run needed to be free on the disk of the backups before it
	// began, and WantBytes the same with the room for its restore test, when that uses the
	// same disk. The next one needs about as much.
	LeastBytes int64  `json:"least_bytes,omitempty"`
	WantBytes  int64  `json:"want_bytes,omitempty"`
	BootID     string `json:"boot_id"`
}

// RestoreRun is the last action of the restore job or the one under way.
type RestoreRun struct {
	Request
	StartedAt time.Time  `json:"started_at"`
	EndedAt   *time.Time `json:"ended_at,omitempty"`
	Step      Step       `json:"step,omitempty"`
	Done      int        `json:"done,omitempty"`
	Total     int        `json:"total,omitempty"`
	Failed    string     `json:"failed,omitempty"` // a Failed constant
	// Detail is a name that belongs to Failed: an extension, a kind of object. It is
	// foreign text of at most 200 characters.
	Detail string `json:"detail,omitempty"`
	// MissingExtensions are all that this server lacks, with FailedExtension.
	MissingExtensions []string `json:"missing_extensions,omitempty"`
	NeedBytes         int64    `json:"need_bytes,omitempty"`
	FreeBytes         int64    `json:"free_bytes,omitempty"`
	// CanStop is false from the moment when the names are exchanged.
	CanStop  bool      `json:"can_stop,omitempty"`
	BackupAt time.Time `json:"backup_at,omitzero"` // when the backup was made
	// Name is the database that holds the restored data now, Kept the one that was
	// left beside it: the copy, or the database from before.
	Name string `json:"name,omitempty"`
	Kept string `json:"kept_name,omitempty"`
	Keys int64  `json:"keys,omitempty"` // of Redis
	// NewPassword says that a database came back with a new password, because the old
	// one could not be read.
	NewPassword bool   `json:"new_password,omitempty"`
	LeftOut     []Left `json:"left_out,omitempty"` // cut at MaxLeft
	LeftCount   int    `json:"left_count,omitempty"`
	// Databases says how each came back, for WhatEverything.
	Databases []Outcome `json:"databases,omitempty"`
	// Parts names what else of the old server did not come along, for WhatEverything:
	// StepRecords is its audit log, StepAccount the account of the console, and StepRedis
	// the data and the users of Redis, when they are not in the backup. Detail is the name of
	// the account that is here in its place.
	Parts  []Outcome `json:"parts,omitempty"`
	BootID string    `json:"boot_id"`
}

// MaxLeft is how many things that were left out are named.
const MaxLeft = 50

// Left is something that did not come back, mostly because it needs more rights than a
// project has.
type Left struct {
	// Kind is as pg_restore names it, such as EVENT TRIGGER, or SETTING, DATABASE,
	// MEMBERSHIP, ROLE or REDIS USER.
	Kind string `json:"kind"`
	Name string `json:"name"`
	// Database is where it was, in a restore of everything.
	Database string `json:"database,omitempty"`
}

type Outcome struct {
	Name   string `json:"name"`
	Failed string `json:"failed,omitempty"` // a Failed constant; empty when it is back
	Detail string `json:"detail,omitempty"`
	// MissingExtensions is as in RestoreRun.
	MissingExtensions []string `json:"missing_extensions,omitempty"`
	// NewPassword says that its login has another password than in the backup: the saved
	// one could not be read, or the login was here before.
	NewPassword bool `json:"new_password,omitempty"`
}

// ExtensionsOf are the extensions that a database waits for. A record of 1.6.0 has only
// the first one, as its detail.
func ExtensionsOf(failed, detail string, missing []string) []string {
	switch {
	case failed != FailedExtension:
		return nil
	case len(missing) == 0 && detail != "":
		return []string{detail}
	}
	return missing
}

// Waits reports whether a database is not back although the file has it. As long as there
// is one, the opened files are of use.
func (o Outcome) Waits() bool {
	return o.Failed != "" && o.Failed != FailedMissing && o.Failed != FailedOutside
}

// State of what is kept.
type State string

const (
	// Before is what was there until a restore took its place.
	Before State = "before"
	// Copy is what came from a backup and is not in use.
	Copy State = "copy"
)

// Kept is something that is only there because of a restore. Only root writes the
// list, and it is what allows to delete such a database without a new backup.
type Kept struct {
	ID    string `json:"id"`
	What  What   `json:"what"`
	State State  `json:"state"`
	Name  string `json:"name,omitempty"` // of the database
	OID   uint32 `json:"oid,omitempty"`  // Name alone proves nothing
	Of    string `json:"of,omitempty"`   // the project that it belongs to
	// StateAt is the time of its content: of the exchange, or of the backup.
	StateAt time.Time `json:"state_at"`
	// PresentAt is the time of the backup from which the present one came, when
	// that is so. After an exchange it is the StateAt of the new Kept.
	PresentAt time.Time `json:"present_at,omitzero"`
	MadeAt    time.Time `json:"made_at"`
	Bytes     int64     `json:"bytes"`
	Keys      int64     `json:"keys,omitempty"` // of Redis
}

type KeptList struct {
	Kept []Kept `json:"kept"`
}

// DeletedList is about databases that have a backup and do not exist any more. Since is
// when a backup first missed each. The last good one goes DeletedLife later.
type DeletedList struct {
	Since map[string]time.Time `json:"since"`
}
