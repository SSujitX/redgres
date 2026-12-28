package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"time"

	"github.com/SSujitX/redgres/internal/audit"
	"github.com/SSujitX/redgres/internal/backupwork"
	"github.com/SSujitX/redgres/internal/hoststats"
	"github.com/SSujitX/redgres/internal/securefile"
)

const (
	auditBackupSchedule = "backup.schedule"
	scheduleUnwritten   = "The schedule could not be written on the server. Nothing was changed."
)

// scheduleBody is when this server backs itself up (ADR-027). The time is one of the
// server, so the page has to know how far its clock is from that of the browser.
type scheduleBody struct {
	Enabled bool     `json:"enabled"`
	Days    []string `json:"days"`
	Time    string   `json:"time"`
	// Every is how many hours lie between two backups on a chosen day, or 0 for one a day.
	// Times are all of that day.
	Every         int        `json:"every"`
	Times         []string   `json:"times"`
	Zone          string     `json:"zone"`
	OffsetMinutes int        `json:"offset_minutes"`
	NextAt        *time.Time `json:"next_at"`
	// Stopped says that root turned the timer off. Only root turns it on again.
	Stopped bool `json:"stopped"`
}

// backupSchedule reads the choice of the owner as the job of root does.
func (s *Server) backupSchedule() backupwork.Schedule {
	schedule, err := backupwork.ReadSchedule(securefile.ReadRegular(s.backups.host.schedule, nil))
	if err != nil {
		s.noteBackupFailure("schedule", err)
	}
	return schedule
}

func (s *Server) backupsStopped() bool {
	_, setUp := os.Lstat(s.backups.host.timer)
	_, on := os.Lstat(s.backups.host.timerOn)
	return setUp == nil && errors.Is(on, fs.ErrNotExist)
}

// scheduleOf is nil when the timer is missing: the installer takes it away when it cannot
// be started, and then nothing on this server begins a backup by itself.
func (s *Server) scheduleOf(schedule backupwork.Schedule, now time.Time) *scheduleBody {
	if _, err := os.Lstat(s.backups.host.timer); errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	now = now.In(hoststats.Location())
	_, seconds := now.Zone()
	body := &scheduleBody{Enabled: schedule.Enabled, Days: schedule.Days, Time: schedule.Time, Every: schedule.Every, Times: schedule.Clocks(), Zone: hoststats.Zone(), OffsetMinutes: seconds / 60, Stopped: s.backupsStopped()}
	if next := schedule.Next(now); !next.IsZero() && !body.Stopped {
		next = next.UTC()
		body.NextAt = &next
	}
	return body
}

// keepDays is for how many days with a backup the newest one stays.
func (s *Server) keepDays(schedule backupwork.Schedule) int {
	if schedule.KeepDays > 0 {
		return schedule.KeepDays
	}
	return s.cfg.BackupKeep
}

// backupOverdue reports whether there should be a newer backup than the one of newest,
// which is zero when there is none. A server that was set up a moment ago is not late.
func (s *Server) backupOverdue(ctx context.Context, newest, now time.Time) bool {
	schedule := s.backupSchedule()
	if !schedule.Enabled || s.backupsStopped() {
		return false
	}
	if newest.IsZero() {
		var err error
		if newest, err = s.installedAt(ctx); err != nil {
			return false // nobody can tell
		}
	}
	return schedule.Overdue(now.In(hoststats.Location()), newest)
}

// backupDue reports whether the job makes an automatic backup at its next look. served is
// until when it knows what became of them.
func (s *Server) backupDue(served, now time.Time) bool {
	return !s.backupsStopped() && s.backupSchedule().Due(now.In(hoststats.Location()), served)
}

// installedAt is when Redgres came onto this server.
func (s *Server) installedAt(ctx context.Context) (time.Time, error) {
	var installed string
	if err := s.db.QueryRowContext(ctx, `SELECT min(applied_at) FROM schema_migrations`).Scan(&installed); err != nil {
		return time.Time{}, err
	}
	return time.Parse(time.RFC3339Nano, installed)
}

// handleBackupSchedule asks for the owner password for every change: off, fewer days and
// a shorter time to keep all take something away from the owner.
func (s *Server) handleBackupSchedule(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Enabled       bool     `json:"enabled"`
		Days          []string `json:"days"`
		Time          string   `json:"time"`
		Every         int      `json:"every"`
		KeepDays      int      `json:"keep_days"`
		OwnerPassword string   `json:"owner_password"`
	}
	if err := decodeJSON(r, &body); err != nil {
		s.writeDecodeError(w, r, err)
		return
	}
	now := time.Now()
	chosen := backupwork.Schedule{Enabled: body.Enabled, Days: backupwork.InOrder(body.Days), Time: body.Time, Every: body.Every, KeepDays: body.KeepDays, Since: now.UTC()}
	field := chosen.Invalid()
	if field == "" && chosen.KeepDays == 0 {
		field = "keep_days"
	}
	if field != "" {
		s.writeErrorFields(w, r, http.StatusBadRequest, CodeValidationError, "Choose one of the listed values", map[string]string{field: "invalid"})
		return
	}
	if !s.backupsReady(w, r, true) {
		return
	}
	target := fmt.Sprintf("%s, kept for %d days", chosen, chosen.KeepDays)
	if chosen.KeepDays == 1 {
		target = fmt.Sprintf("%s, kept for 1 day", chosen)
	}
	if !s.reauthenticate(w, r, body.OwnerPassword, auditBackupSchedule, target, nil) {
		return
	}
	s.backups.mu.Lock()
	defer s.backups.mu.Unlock()
	before := s.backupSchedule()
	if chosen.SameMoments(before) {
		chosen.Since = before.Since // nothing that is due already is given up
	}
	if err := s.saveSchedule(r, before, chosen, target); err != nil {
		s.log.Error("backup schedule not written", slog.String("error", err.Error()), slog.String("request_id", requestID(r)))
		s.writeError(w, r, http.StatusServiceUnavailable, CodeDependencyUnavailable, scheduleUnwritten)
		return
	}
	s.writeJSON(w, r, http.StatusOK, map[string]any{"schedule": s.scheduleOf(chosen, now), "keep_days": chosen.KeepDays, "request_id": requestID(r)})
}

// saveSchedule writes the file between the audit entry and its commit, so that no choice
// holds that the audit log does not know. The caller holds backups.mu.
func (s *Server) saveSchedule(r *http.Request, before, chosen backupwork.Schedule, target string) error {
	text, err := json.Marshal(chosen)
	if err != nil {
		return err
	}
	// Without the context of the request, for the reason in setRetention.
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	sess, meta := sessionFrom(r), map[string]any{"from": before.String(), "keep_days_from": s.keepDays(before)}
	if err := audit.RecordTx(tx, sess.Username, auditBackupSchedule, target, "success", requestID(r), requestClientIP(r), meta); err != nil {
		return err
	}
	path := s.backups.host.schedule
	old, readErr := os.ReadFile(path)
	if err := writeForJob(path, text); err != nil {
		_ = tx.Rollback() // frees the one connection for the audit log
		_ = s.audit.Record(sess.Username, auditBackupSchedule, target, "failure", requestID(r), requestClientIP(r), meta)
		return err
	}
	if err := tx.Commit(); err != nil {
		if errors.Is(readErr, fs.ErrNotExist) {
			return errors.Join(err, os.Remove(path))
		}
		return errors.Join(err, readErr, writeForJob(path, old))
	}
	return nil
}
