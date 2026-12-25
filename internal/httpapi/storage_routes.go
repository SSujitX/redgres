package httpapi

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"path/filepath"
	"time"

	"github.com/SSujitX/redgres/internal/audit"
	"github.com/SSujitX/redgres/internal/hostlogs"
	"github.com/SSujitX/redgres/internal/retention"
)

const (
	logLimitUnwritten = "The limit could not be written on the server. Nothing was changed."

	// storageUsageWait is how long the answer waits for the logs helper.
	storageUsageWait = 5 * time.Second
	// auditPruneEvery is short because one API key can cause thousands of events in
	// an hour. A run with nothing to delete only counts the events.
	auditPruneEvery = time.Hour
)

type storageDisk struct {
	TotalBytes int64 `json:"total_bytes"`
	FreeBytes  int64 `json:"free_bytes"`
}

type storageLogs struct {
	LimitMB   int             `json:"limit_mb"`
	ChoicesMB []int           `json:"choices_mb"`
	Used      *hostlogs.Usage `json:"used"`
}

type storageAudit struct {
	KeepDays    int     `json:"keep_days"`
	ChoicesDays []int   `json:"choices_days"`
	MaxEvents   int     `json:"max_events"`
	Events      int64   `json:"events"`
	OldestAt    *string `json:"oldest_at"`
}

type storageBody struct {
	Disk  *storageDisk `json:"disk"`
	Logs  storageLogs  `json:"logs"`
	Audit storageAudit `json:"audit"`
	// InstalledAt is when the state of Redgres was made here. The audit log can begin
	// long before, on the server from which it was restored.
	InstalledAt string `json:"installed_at"`
	RequestID   string `json:"request_id"`
}

func (s *Server) stateDir() string { return filepath.Dir(s.cfg.SQLitePath) }

func (s *Server) handleStorage(w http.ResponseWriter, r *http.Request) {
	settings, err := retention.Store{DB: s.db}.Load()
	events, oldest, extentErr := s.audit.Extent(r.Context())
	var installed string
	installedErr := s.db.QueryRowContext(r.Context(), `SELECT min(applied_at) FROM schema_migrations`).Scan(&installed)
	if errors.Join(err, extentErr, installedErr) != nil {
		s.writeError(w, r, http.StatusServiceUnavailable, CodeDependencyUnavailable, storageUnavailable)
		return
	}
	s.writeJSON(w, r, http.StatusOK, storageBody{
		Disk: diskOf(s.stateDir()),
		Logs: storageLogs{LimitMB: settings[retention.LogLimitMB], ChoicesMB: retention.LogChoicesMB, Used: s.logsUsage(r)},
		Audit: storageAudit{
			KeepDays: settings[retention.AuditKeepDays], ChoicesDays: retention.AuditChoicesDays,
			MaxEvents: audit.RetentionRows, Events: events, OldestAt: oldest,
		},
		InstalledAt: installed,
		RequestID:   requestID(r),
	})
}

// logsUsage returns nil when the logs helper does not answer in time.
func (s *Server) logsUsage(r *http.Request) *hostlogs.Usage {
	ctx, cancel := context.WithTimeout(r.Context(), storageUsageWait)
	defer cancel()
	release, ok := s.takeLogsSlot(ctx)
	if !ok {
		return nil
	}
	defer release()
	usage, err := s.logs.Usage(ctx)
	if err != nil {
		s.noteLogsFailure(r, err)
		return nil
	}
	return &usage
}

func (s *Server) handleStorageLogsSet(w http.ResponseWriter, r *http.Request) {
	var body struct {
		LimitMB       int    `json:"limit_mb"`
		OwnerPassword string `json:"owner_password"`
	}
	if err := decodeJSON(r, &body); err != nil {
		s.writeDecodeError(w, r, err)
		return
	}
	s.setRetention(w, r, retention.LogLimitMB, "logs, %d to %d MB", "limit_mb", body.LimitMB, body.OwnerPassword)
}

func (s *Server) handleStorageAuditSet(w http.ResponseWriter, r *http.Request) {
	var body struct {
		KeepDays      int    `json:"keep_days"`
		OwnerPassword string `json:"owner_password"`
	}
	if err := decodeJSON(r, &body); err != nil {
		s.writeDecodeError(w, r, err)
		return
	}
	s.setRetention(w, r, retention.AuditKeepDays, "audit log, %d to %d days", "keep_days", body.KeepDays, body.OwnerPassword)
}

// setRetention asks for the owner password to keep less, because that deletes
// records. Keeping more needs none. targetFormat takes the old and the new value:
// the Audit page shows the target and not the metadata.
func (s *Server) setRetention(w http.ResponseWriter, r *http.Request, setting retention.Setting, targetFormat, field string, to int, password string) {
	if !setting.Allows(to) {
		s.writeErrorFields(w, r, http.StatusBadRequest, CodeValidationError, "Choose one of the listed values", map[string]string{field: "invalid"})
		return
	}
	// Held until the end: whether this is a lower value must still be true when it
	// is stored.
	s.retentionMu.Lock()
	defer s.retentionMu.Unlock()
	settings, err := retention.Store{DB: s.db}.Load()
	if err != nil {
		s.writeError(w, r, http.StatusServiceUnavailable, CodeDependencyUnavailable, storageUnavailable)
		return
	}
	from := settings[setting]
	target, meta := fmt.Sprintf(targetFormat, from, to), map[string]any{"from": from, "to": to}
	if to < from && !s.reauthenticate(w, r, password, "settings.storage", target, meta) {
		return
	}
	sess := sessionFrom(r)
	clientIP := requestClientIP(r)
	// Without the context of the request: a browser that leaves must not come
	// between the file and the commit.
	tx, err := s.db.Begin()
	if err == nil {
		defer func() { _ = tx.Rollback() }()
		err = errors.Join(
			retention.SetTx(tx, setting, to, time.Now()),
			audit.RecordTx(tx, sess.Username, "settings.storage", target, "success", requestID(r), clientIP, meta),
		)
		if err == nil && setting == retention.LogLimitMB {
			// Before the commit, so that the console never shows a limit that the
			// job does not have.
			if err := retention.WriteLogLimit(s.stateDir(), to); err != nil {
				_ = tx.Rollback() // frees the one connection for the audit log
				s.log.Error("log limit not written", slog.String("error", err.Error()), slog.String("request_id", requestID(r)))
				_ = s.audit.Record(sess.Username, "settings.storage", target, "failure", requestID(r), clientIP, meta)
				s.writeError(w, r, http.StatusServiceUnavailable, CodeDependencyUnavailable, logLimitUnwritten)
				return
			}
		}
		if err == nil {
			err = tx.Commit()
			if err != nil && setting == retention.LogLimitMB {
				s.writeLogLimit(from)
			}
		}
	}
	if err != nil {
		s.writeError(w, r, http.StatusServiceUnavailable, CodeDependencyUnavailable, storageUnavailable)
		return
	}
	if setting == retention.AuditKeepDays && to < from {
		select {
		case s.pruneNow <- struct{}{}:
		default: // a run that has not begun yet reads the new value
		}
	}
	s.writeJSON(w, r, http.StatusOK, map[string]any{field: to, "request_id": requestID(r)})
}

// WriteLogLimit gives the job that shortens the logs the stored limit. It runs
// at every start and repairs a file that was lost or never written.
func (s *Server) WriteLogLimit() {
	s.retentionMu.Lock()
	defer s.retentionMu.Unlock()
	settings, err := retention.Store{DB: s.db}.Load()
	if err != nil {
		s.log.Error("retention.load", slog.String("error", err.Error()))
		return
	}
	s.writeLogLimit(settings[retention.LogLimitMB])
}

func (s *Server) writeLogLimit(mb int) {
	if err := retention.WriteLogLimit(s.stateDir(), mb); err != nil {
		s.log.Error("log limit not written", slog.String("error", err.Error()))
	}
}

// KeepAuditLogShort deletes old audit events until ctx ends: now, every hour, and
// when the owner chose to keep fewer days. One loop does all of it, so two runs
// never overlap.
func (s *Server) KeepAuditLogShort(ctx context.Context) {
	ticker := time.NewTicker(auditPruneEvery)
	defer ticker.Stop()
	for {
		// Without a readable setting the default holds, which keeps the longest.
		settings, err := retention.Store{DB: s.db}.Load()
		if err != nil {
			s.log.Error("retention.load", slog.String("error", err.Error()))
		}
		removed, err := s.audit.Prune(ctx, time.Now(), settings[retention.AuditKeepDays])
		if err != nil && ctx.Err() == nil {
			s.log.Error("audit retention did not finish", slog.String("error", err.Error()))
		}
		if removed > 0 {
			s.log.Info("audit retention", slog.Int64("removed", removed))
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		case <-s.pruneNow:
		}
	}
}
