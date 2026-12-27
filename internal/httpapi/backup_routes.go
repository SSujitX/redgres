package httpapi

import (
	"net/http"
	"time"

	"github.com/SSujitX/redgres/internal/backup"
	"github.com/SSujitX/redgres/internal/backupwork"
)

const backupStatusUnavailable = "Backup status is unavailable"

type backupBody struct {
	Configured      bool                  `json:"configured"`
	LastRun         *backupRunBody        `json:"last_run"`
	LastBackup      *backup.BackupStatus  `json:"last_backup"`
	LastRestoreTest *backup.RestoreStatus `json:"last_restore_test"`
	OffHost         backupOffHostBody     `json:"off_host"`
	Overdue         bool                  `json:"overdue"`
	// CopyLate says that no copy of the backups outside of this server is young enough.
	CopyLate  bool   `json:"copy_late"`
	RequestID string `json:"request_id"`
}

type backupRunBody struct {
	FinishedAt  *time.Time `json:"finished_at"`
	Outcome     string     `json:"outcome"`
	FailureCode *string    `json:"failure_code"`
}

type backupOffHostBody struct {
	Configured bool `json:"configured"`
	backup.OffHostStatus
}

func (s *Server) handleBackup(w http.ResponseWriter, r *http.Request) {
	body := backupBody{RequestID: requestID(r)}
	if s.cfg.BackupCatalogDir != "" {
		now := time.Now()
		status, err := backup.LoadStatus(s.cfg.BackupCatalogDir, now)
		if err != nil {
			s.writeError(w, r, http.StatusServiceUnavailable, CodeDependencyUnavailable, backupStatusUnavailable)
			return
		}
		body.Configured = true
		if run := status.LastRun; run != nil {
			body.LastRun = &backupRunBody{FinishedAt: run.FinishedAt, Outcome: run.Outcome, FailureCode: run.FailureCode}
		}
		body.LastBackup, body.LastRestoreTest = status.LastBackup, status.LastRestoreTest
		run, _, err := readCareFile[backupwork.BackupRun](s.backups.host.backupRun, maxRunFile)
		testing := err == nil && run != nil && run.EndedAt == nil
		body.Overdue = s.backupOverdue(r.Context(), newestOwn(s.storedBackups(run, testing, now), now), now)
		body.OffHost = s.offHost(status, s.copiesRecord())
		body.CopyLate = s.copyLate(r.Context(), status, body.OffHost, now)
	}
	s.writeJSON(w, r, http.StatusOK, body)
}
