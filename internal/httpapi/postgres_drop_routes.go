package httpapi

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/SSujitX/redgres/internal/backup"
	"github.com/SSujitX/redgres/internal/changes"
	"github.com/SSujitX/redgres/internal/postgresadmin"
	"github.com/go-chi/chi/v5"
)

const postgresDropCatalogMessage = "Redgres found no usable backup. The database was not deleted."
const postgresDropVerifyTimeoutMessage = "The backup could not be verified in time. The database was not deleted."

const (
	postgresDropNoCopy = "Off-host copy is incomplete."
	// And these two for a database that is in the backup and that nobody tried to restore.
	postgresDropUntested   = "Restore evidence is missing or stale."
	postgresDropNoArtifact = "Backup has no matching PostgreSQL artifact."
	// A downloaded file is a copy outside this server too (ADR-025).
	postgresDropDownload = postgresDropNoCopy + " Download the newest backup on the page Backup and restore, and then confirm that you have the file."
	postgresDropConfirm  = postgresDropNoCopy + " The newest backup was downloaded. Confirm that you have the file."
	postgresDropNoFile   = postgresDropNoCopy + " The newest backup cannot be downloaded. Make a new one on the page Backup and restore first."
	postgresDropByKey    = postgresDropNoCopy + " Only the owner can confirm a download, so delete this database in the console."
)

type postgresDropRequest struct {
	DatabaseConfirmation string `json:"database_confirmation" jsonschema:"The name of the database again, to confirm"`
	OwnerPassword        string `json:"owner_password"`
	// HaveFile says that the owner has the downloaded file of the newest backup.
	HaveFile bool `json:"have_file,omitempty"`
}

type postgresDropResponse struct {
	Dropped     string `json:"dropped"`
	DroppedRole string `json:"dropped_role,omitempty"`
	RequestID   string `json:"request_id"`
}

type postgresClusterIdentity interface {
	SystemIdentifier(ctx context.Context) (string, error)
}

type postgresValidatedDrop interface {
	postgresClusterIdentity
	DropAfterValidation(ctx context.Context, database string, beforeDrop func(context.Context) error) (postgresadmin.DropResult, error)
}

type postgresDropGateError struct {
	status  int
	code    string
	message string
	fields  map[string]string
}

func (e postgresDropGateError) Error() string { return "PostgreSQL drop backup gate failed" }

func dropGateDenied(reason string) bool {
	switch reason {
	case "Backup manifest is invalid.",
		"Backup is older than 24 hours.",
		"Backup cluster identity does not match.",
		postgresDropNoArtifact,
		postgresDropNoCopy,
		postgresDropUntested:
		return true
	default:
		return false
	}
}

func (s *Server) handlePostgresDatabaseDrop(w http.ResponseWriter, r *http.Request) {
	if !s.changeAllowed(changes.Drop) {
		s.writeError(w, r, http.StatusForbidden, CodeForbidden, postgresDropOffMessage)
		return
	}
	database, err := decodePathIdentifier(chi.URLParam(r, "db"))
	if err != nil {
		s.writeError(w, r, http.StatusBadRequest, CodeValidationError, "Invalid database name")
		return
	}
	var body postgresDropRequest
	if err := decodeJSON(r, &body); err != nil {
		s.writeDecodeError(w, r, err)
		return
	}
	if body.DatabaseConfirmation != database {
		s.writeErrorFields(w, r, http.StatusBadRequest, CodeValidationError, postgresDropConfirmMessage, map[string]string{"database_confirmation": "invalid"})
		return
	}
	_, byKey := keyFrom(r)
	if byKey && body.HaveFile {
		s.writeErrorFields(w, r, http.StatusBadRequest, CodeValidationError, "Leave out have_file. Only the owner can say that.", map[string]string{"have_file": "not_with_key"})
		return
	}
	actor := actorFrom(r)
	meta := map[string]any{"database": database}
	clientIP := requestClientIP(r)
	if !s.reauthenticate(w, r, body.OwnerPassword, "postgres.database.drop", database, meta) {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), postgresDropTimeout)
	defer cancel()
	if s.postgres == nil {
		_ = s.audit.Record(actor, "postgres.database.drop", database, "failure", requestID(r), requestClientIP(r), meta)
		s.writeError(w, r, http.StatusServiceUnavailable, CodeDependencyUnavailable, "PostgreSQL is unavailable")
		return
	}
	dropper, ok := s.postgres.(postgresValidatedDrop)
	if !ok {
		_ = s.audit.Record(actor, "postgres.database.drop", database, "failure", requestID(r), requestClientIP(r), meta)
		s.writeError(w, r, http.StatusServiceUnavailable, CodeDependencyUnavailable, "PostgreSQL is unavailable")
		return
	}
	result, err := dropper.DropAfterValidation(ctx, database, func(ctx context.Context) error {
		if s.cfg.BackupCatalogDir == "" {
			return postgresDropGateError{status: http.StatusServiceUnavailable, code: CodeDependencyUnavailable, message: postgresDropCatalogMessage}
		}
		manifest, err := backup.LoadCurrent(s.cfg.BackupCatalogDir)
		if err != nil {
			return postgresDropGateError{status: http.StatusServiceUnavailable, code: CodeDependencyUnavailable, message: postgresDropCatalogMessage}
		}
		downloadedAt, canDownload, err := s.downloadOf(manifest.BackupSetID, database)
		if err != nil {
			return postgresDropGateError{status: http.StatusServiceUnavailable, code: CodeDependencyUnavailable, message: storageUnavailable}
		}
		if body.HaveFile && !downloadedAt.IsZero() && !manifest.OffHost.Completed {
			manifest.OffHost = backup.OffHost{Completed: true, CopiedAt: downloadedAt}
		}
		// Root says that this copy is complete, so nobody has to confirm it.
		if at := sentAt(s.copiesRecord(), manifest.BackupSetID); canDownload && !at.IsZero() && !manifest.OffHost.Completed {
			manifest.OffHost = backup.OffHost{Completed: true, CopiedAt: at}
		}
		sysID, err := dropper.SystemIdentifier(ctx)
		if err != nil {
			return err
		}
		gate := backup.EvaluateDropGate(backup.DropGateInput{
			Database:         database,
			SystemIdentifier: sysID,
			Now:              time.Now().UTC(),
			Manifest:         manifest,
		})
		if !gate.Allowed {
			// Before the question about a copy, or the owner downloads a file for nothing.
			if why := s.whyUntested(manifest.BackupSetID, database); why != "" && (gate.Reason == postgresDropNoCopy || gate.Reason == postgresDropUntested || gate.Reason == postgresDropNoArtifact) {
				return postgresDropGateError{status: http.StatusForbidden, code: CodeForbidden, message: postgresDropUntested, fields: map[string]string{"reason": "not_tested", "why": why}}
			}
			if gate.Reason == postgresDropNoCopy {
				refused := postgresDropGateError{status: http.StatusForbidden, code: CodeForbidden, message: postgresDropDownload,
					fields: map[string]string{"reason": "not_downloaded", "backup_id": manifest.BackupSetID}}
				switch {
				case !downloadedAt.IsZero():
					refused.message, refused.fields["reason"] = postgresDropConfirm, "confirm_file"
				case !canDownload:
					refused.message, refused.fields["reason"] = postgresDropNoFile, "no_download"
				}
				if byKey {
					refused.message = postgresDropByKey
				}
				return refused
			}
			if dropGateDenied(gate.Reason) {
				return postgresDropGateError{status: http.StatusForbidden, code: CodeForbidden, message: gate.Reason}
			}
			return postgresDropGateError{status: http.StatusServiceUnavailable, code: CodeDependencyUnavailable, message: postgresDropCatalogMessage}
		}
		verifyCtx, cancelVerify := context.WithTimeout(ctx, postgresBackupVerifyTimeout)
		defer cancelVerify()
		if err := backup.VerifyPostgresDatabaseArtifact(verifyCtx, s.cfg.BackupCatalogDir, manifest, database); err != nil {
			if errors.Is(err, context.DeadlineExceeded) {
				return postgresDropGateError{status: http.StatusServiceUnavailable, code: CodeDependencyUnavailable, message: postgresDropVerifyTimeoutMessage}
			}
			return postgresDropGateError{status: http.StatusServiceUnavailable, code: CodeDependencyUnavailable, message: postgresDropCatalogMessage}
		}
		return nil
	})
	var unfinished postgresadmin.DropUnfinished
	if errors.As(err, &unfinished) {
		_ = s.audit.Record(actor, "postgres.database.drop", database, "started", requestID(r), clientIP, meta)
		go s.auditFinishedDrop(unfinished.Final, actor, database, requestID(r), clientIP)
		s.writeError(w, r, http.StatusServiceUnavailable, CodeDependencyUnavailable, postgresDropUnfinishedMessage)
		return
	}
	if err != nil {
		outcome := "failure"
		if result.Dropped != "" {
			// The data is gone; only the role or vault cleanup failed.
			outcome, meta["owner"] = "success", result.Owner
		}
		_ = s.audit.Record(actor, "postgres.database.drop", database, outcome, requestID(r), requestClientIP(r), meta)
		var gateErr postgresDropGateError
		if errors.As(err, &gateErr) {
			s.writeErrorFields(w, r, gateErr.status, gateErr.code, gateErr.message, gateErr.fields)
			return
		}
		s.writePostgresError(w, r, err)
		return
	}
	successMeta := map[string]any{"database": result.Dropped, "owner": result.Owner}
	if result.DroppedRole != "" {
		successMeta["dropped_role"] = result.DroppedRole
	}
	if err := s.audit.Record(actor, "postgres.database.drop", database, "success", requestID(r), requestClientIP(r), successMeta); err != nil {
		s.writeError(w, r, http.StatusServiceUnavailable, CodeDependencyUnavailable, "PostgreSQL is unavailable")
		return
	}
	s.writeJSON(w, r, http.StatusOK, postgresDropResponse{
		Dropped:     result.Dropped,
		DroppedRole: result.DroppedRole,
		RequestID:   requestID(r),
	})
}

// auditFinishedDrop records how a drop ended that outlived its request.
func (s *Server) auditFinishedDrop(final <-chan postgresadmin.DropOutcome, actor, database, reqID, clientIP string) {
	drop := <-final
	outcome, meta := "failure", map[string]any{"database": database}
	if drop.Result.Dropped != "" {
		outcome, meta["owner"] = "success", drop.Result.Owner
	}
	if drop.Result.DroppedRole != "" {
		meta["dropped_role"] = drop.Result.DroppedRole
	}
	if err := s.audit.Record(actor, "postgres.database.drop", database, outcome, reqID, clientIP, meta); err != nil {
		slog.Error("audit of a finished database drop failed", "database", database, "outcome", outcome)
	}
}
