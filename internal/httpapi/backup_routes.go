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
	LastBackup      *lastBackupBody       `json:"last_backup"`
	LastRestoreTest *backup.RestoreStatus `json:"last_restore_test"`
	OffHost         backupOffHostBody     `json:"off_host"`
	Overdue         bool                  `json:"overdue"`
	// Outside are the databases that nobody made with Redgres. The last backup has them for
	// root only, so its file for a new server is without them.
	Outside []string `json:"outside"`
	// CopyLate says that no copy of the backups outside of this server is young enough.
	CopyLate  bool   `json:"copy_late"`
	RequestID string `json:"request_id"`
}

// lastBackupBody always has both lists, which the file has only when they are not empty.
type lastBackupBody struct {
	*backup.BackupStatus
	Without  []backup.Gap `json:"without"`
	Untested []backup.Gap `json:"untested"`
}

type backupRunBody struct {
	FinishedAt  *time.Time `json:"finished_at"`
	Outcome     string     `json:"outcome"`
	FailureCode *string    `json:"failure_code"`
}

type backupOffHostBody struct {
	Configured bool `json:"configured"`
	// CommandAt is the part of LastGoodAt that the command of the owner has done.
	CommandAt *time.Time `json:"command_at"`
	backup.OffHostStatus
}

func (s *Server) handleBackup(w http.ResponseWriter, r *http.Request) {
	body := backupBody{Outside: []string{}, RequestID: requestID(r)}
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
		if last := status.LastBackup; last != nil {
			body.LastBackup = &lastBackupBody{last, orEmpty(last.Without), orEmpty(last.Untested)}
		}
		body.LastRestoreTest = status.LastRestoreTest
		run, _, err := readCareFile[backupwork.BackupRun](s.backups.host.backupRun, maxRunFile)
		testing := err == nil && run != nil && run.EndedAt == nil
		list := s.storedBackups(run, testing, now)
		body.Overdue = s.backupOverdue(r.Context(), newestOwn(list, now), now)
		body.Outside = append(body.Outside, outsideOf(list)...)
		body.OffHost = s.offHost(status, s.copiesRecord())
		body.CopyLate = s.copyLate(r.Context(), status, body.OffHost, now)
	}
	s.writeJSON(w, r, http.StatusOK, body)
}
