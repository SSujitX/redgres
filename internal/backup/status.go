package backup

import (
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/SSujitX/redgres/internal/securefile"
)

const (
	StatusName = "status.json"

	OutcomeRunning   = "running"
	OutcomeSucceeded = "succeeded"
	OutcomeFailed    = "failed"

	// MaxRunDuration bounds one backup run, unless there is so much data that it says
	// so itself. A run still marked running after this long was cut off by a crash or
	// power loss.
	MaxRunDuration = 12 * time.Hour
	// maxLimit is more than any run gets.
	maxLimit = 90 * 24 * time.Hour

	// Room for the name of every database that fits into one set.
	maxStatusBytes = 1 << 20
)

// Reasons say why a database has no verified dump in a set.
const (
	ReasonNoConnections   = "no_connections"
	ReasonInterruptedDrop = "interrupted_drop"
	ReasonDumpFailed      = "dump_failed"
	ReasonRestoreFailed   = "restore_failed"
)

var databaseReasons = map[string]bool{
	ReasonNoConnections: true, ReasonInterruptedDrop: true, ReasonDumpFailed: true, ReasonRestoreFailed: true,
}

// Failure codes are the only failure detail the status file and API carry.
const (
	FailureNotSupported        = "not_supported"
	FailureDiskFull            = "disk_full"
	FailurePostgresUnavailable = "postgres_unavailable"
	FailurePostgresBackup      = "postgres_backup_failed"
	FailureRedisUnavailable    = "redis_unavailable"
	FailureRedisBackup         = "redis_backup_failed"
	FailureSQLiteBackup        = "sqlite_backup_failed"
	FailureStorage             = "storage_failed"
	FailureRestoreTest         = "restore_test_failed"
	FailureOffHost             = "off_host_failed"
	FailureRetention           = "retention_failed"
	FailureCancelled           = "cancelled"
	FailureTimedOut            = "timed_out"
	FailureInterrupted         = "interrupted"
)

var failureCodes = map[string]bool{
	FailureNotSupported: true, FailureDiskFull: true,
	FailurePostgresUnavailable: true, FailurePostgresBackup: true,
	FailureRedisUnavailable: true, FailureRedisBackup: true,
	FailureSQLiteBackup: true, FailureStorage: true,
	FailureRestoreTest: true, FailureOffHost: true, FailureRetention: true,
	FailureCancelled: true, FailureTimedOut: true, FailureInterrupted: true,
}

var errInvalidStatus = errors.New("backup status is invalid")

// Status is the secret-free result file the backup command writes and the API
// reads. OffHost describes LastBackup.
type Status struct {
	LastRun         *RunStatus     `json:"last_run"`
	LastBackup      *BackupStatus  `json:"last_backup"`
	LastRestoreTest *RestoreStatus `json:"last_restore_test"`
	OffHost         OffHostStatus  `json:"off_host"`
}

type RunStatus struct {
	StartedAt   time.Time  `json:"started_at"`
	FinishedAt  *time.Time `json:"finished_at"`
	Outcome     string     `json:"outcome"`
	FailureCode *string    `json:"failure_code"`
	// LimitSeconds is there while a run is under way that may take longer than
	// MaxRunDuration.
	LimitSeconds int `json:"limit_seconds,omitempty"`
}

type BackupStatus struct {
	CompletedAt     time.Time        `json:"completed_at"`
	DatabaseCount   int              `json:"database_count"`
	SizeBytes       int64            `json:"size_bytes"`
	FailedDatabases []FailedDatabase `json:"failed_databases"`
	// Without and Untested came with 1.6. Older versions do not look at them, so what they
	// mean for a run also has a failure code that those know.
	Without  []Gap `json:"without,omitempty"`
	Untested []Gap `json:"untested,omitempty"`
}

// FailedDatabase has no verified dump in the set. LastGoodAt is the time of the
// newest set on this host that has one.
type FailedDatabase struct {
	Name       string     `json:"name"`
	Reason     string     `json:"reason"`
	LastGoodAt *time.Time `json:"last_good_at"`
}

// RestoreStatus is the last restore test that came to a result. Outcome is about the
// databases, and Parts names what else did not restore.
type RestoreStatus struct {
	CompletedAt time.Time `json:"completed_at"`
	Outcome     string    `json:"outcome"`
	Parts       []string  `json:"parts,omitempty"`
}

// OffHostStatus describes the copy of the last backup at another place.
type OffHostStatus struct {
	Completed bool       `json:"completed"`
	CopiedAt  *time.Time `json:"copied_at"`
	// LastGoodAt is when the last copy of any backup was complete. A copy that failed
	// leaves it alone.
	LastGoodAt *time.Time `json:"last_good_at"`
	// Failed is why the last copy did not work, or empty: OffHostCommandFailed, or one of
	// the codes of a copy that Redgres sends itself (ADR-030). It is never text of another
	// server.
	Failed string `json:"failed"`
}

// OffHostCommandFailed says that the command of the owner did not end well.
const OffHostCommandFailed = "command_failed"

// LoadStatus returns an empty Status when no run has been recorded yet.
func LoadStatus(catalogDir string, now time.Time) (Status, error) {
	file, err := securefile.OpenRegular(filepath.Join(catalogDir, StatusName), os.O_RDONLY, 0)
	if errors.Is(err, fs.ErrNotExist) {
		return Status{}, nil
	}
	if err != nil {
		return Status{}, errInvalidStatus
	}
	defer file.Close()
	raw, err := io.ReadAll(io.LimitReader(file, maxStatusBytes+1))
	if err != nil || len(raw) > maxStatusBytes {
		return Status{}, errInvalidStatus
	}
	var status Status
	if err := json.Unmarshal(raw, &status); err != nil || !status.valid() {
		return Status{}, errInvalidStatus
	}
	if run := status.LastRun; run != nil && run.Outcome == OutcomeRunning && now.Sub(run.StartedAt) > run.limit() {
		code := FailureInterrupted
		run.Outcome, run.FailureCode = OutcomeFailed, &code
	}
	if b := status.LastBackup; b != nil {
		if b.FailedDatabases == nil { // written by an older release
			b.FailedDatabases = []FailedDatabase{}
		}
		// A newer release can know more words.
		b.Without = slices.DeleteFunc(b.Without, func(g Gap) bool { return !g.IsWithout() })
		b.Untested = slices.DeleteFunc(b.Untested, func(g Gap) bool { return !g.IsUntested() })
	}
	if off := &status.OffHost; off.LastGoodAt == nil { // the same
		off.LastGoodAt = off.CopiedAt
	}
	if off := &status.OffHost; off.LastGoodAt == nil { // the same
		off.LastGoodAt = off.CopiedAt
	}
	return status, nil
}

func (r *RunStatus) limit() time.Duration {
	return min(max(MaxRunDuration, time.Duration(r.LimitSeconds)*time.Second), maxLimit)
}

func (s Status) valid() bool {
	if run := s.LastRun; run != nil {
		switch run.Outcome {
		case OutcomeRunning, OutcomeSucceeded:
			if run.FailureCode != nil {
				return false
			}
		case OutcomeFailed:
			if run.FailureCode == nil || !failureCodes[*run.FailureCode] {
				return false
			}
		default:
			return false
		}
		if run.StartedAt.IsZero() || (run.Outcome != OutcomeRunning && run.FinishedAt == nil) {
			return false
		}
	}
	if b := s.LastBackup; b != nil {
		if b.CompletedAt.IsZero() || b.DatabaseCount < 0 || b.SizeBytes < 0 {
			return false
		}
		for _, database := range b.FailedDatabases {
			if database.Name == "" || !databaseReasons[database.Reason] {
				return false
			}
		}
	}
	if r := s.LastRestoreTest; r != nil && (r.CompletedAt.IsZero() || (r.Outcome != OutcomeSucceeded && r.Outcome != OutcomeFailed)) {
		return false
	}
	return s.OffHost.Completed == (s.OffHost.CopiedAt != nil)
}
