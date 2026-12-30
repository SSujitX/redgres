package httpapi

import (
	"crypto/subtle"
	"database/sql"
	"errors"
	"net/http"
	"time"

	"github.com/SSujitX/redgres/internal/auth"
	"github.com/SSujitX/redgres/internal/backupwork"
)

// The first page of a new server can take a backup file as well (ADR-025, point
// 20). It sends the locked file and nothing else: the password is typed on the
// server, where root starts the restore. What the browser gets for its setup link
// is a key that lets it send this one file and look how far it is.

const (
	uploadKeyHeader = "X-Redgres-Upload"
	uploadKeyLife   = 24 * time.Hour

	// toldBytes of a file end with the salt of its password, which is another one in every
	// download. What follows is the key locked with the password, and whoever has that can
	// try passwords.
	toldBytes = 54

	setupRestoring = "A backup is being restored on this server. Look into its terminal."
	setupKeyGone   = "This page cannot go on with the file. Open the setup link again."

	fileRestoring = "restoring"
	fileDone      = "done"
)

// setupFile is what the control state keeps of the key. The files in the folder
// can be gone by the time the page asks how the restore went.
type setupFile struct {
	id     string
	bytes  int64
	madeAt time.Time
}

func storeSetupFile(db *sql.DB, key string, file *incomingFile, now time.Time) error {
	_, err := db.Exec(`INSERT OR REPLACE INTO backup_setup_file (one, file, key_hash, size_bytes, made_at) VALUES (1, ?, ?, ?, ?)`,
		file.ID, auth.HashToken(key), file.Bytes, now.Unix())
	return err
}

// findSetupFile returns nil unless the key is the one that was given out last.
func findSetupFile(db *sql.DB, key string, now time.Time) (*setupFile, error) {
	var file setupFile
	var hash []byte
	var madeAt int64
	err := db.QueryRow(`SELECT file, key_hash, size_bytes, made_at FROM backup_setup_file`).Scan(&file.id, &hash, &file.bytes, &madeAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	file.madeAt = time.Unix(madeAt, 0)
	if subtle.ConstantTimeCompare(hash, auth.HashToken(key)) != 1 || careAge(now, file.madeAt) > uploadKeyLife {
		return nil, nil
	}
	return &file, nil
}

// restoreOfEverything returns the restore that root started on this new server, or
// nil when there was none.
func (s *Server) restoreOfEverything() (*backupwork.RestoreRun, error) {
	run, _, err := readCareFile[backupwork.RestoreRun](s.backups.host.restoreRun, maxRunFile)
	if err != nil || run == nil || run.What != backupwork.WhatEverything {
		return nil, err
	}
	return run, nil
}

// setupIsFree answers the request and returns false while a restore of everything
// is under way or was cut off: it brings an account of its own, and one that was
// made meanwhile would stand in its way. One that failed has made the server empty
// again, so then an account can be made, or a file be sent once more.
func (s *Server) setupIsFree(w http.ResponseWriter, r *http.Request) bool {
	run, err := s.restoreOfEverything()
	if err != nil {
		s.noteBackupFailure(string(restoreJob), err)
		s.writeError(w, r, http.StatusServiceUnavailable, CodeDependencyUnavailable, storageUnavailable)
		return false
	}
	if run != nil && run.EndedAt == nil {
		s.writeError(w, r, http.StatusConflict, CodeOperationInProgress, setupRestoring)
		return false
	}
	return true
}

func (s *Server) handleSetupFile(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Token     string `json:"token"`
		Name      string `json:"name"`
		SizeBytes int64  `json:"size_bytes"`
		Begins    []byte `json:"begins"`
	}
	now := time.Now().UTC()
	if !s.readSetup(w, r, maxSetupBytes, &body) || !s.checkSetupLink(w, r, body.Token, now) || !s.setupIsFree(w, r) || !s.backupsReady(w, r, false) {
		return
	}
	if body.Name == "" && body.SizeBytes == 0 {
		// The page asks what is here: it was loaded again, and forgot the file and its key.
		here := s.incomingView()
		if here == nil || here.State == fileFailed {
			s.writeError(w, r, http.StatusNotFound, CodeNotFound, fileGone)
			return
		}
		body.Name, body.SizeBytes, body.Begins = here.Name, here.SizeBytes, nil
	}
	file, received, ok := s.beginFile(w, r, body.Name, body.SizeBytes, body.Begins)
	if !ok {
		return
	}
	key, _, err := auth.NewSetupToken()
	if err == nil {
		err = storeSetupFile(s.db, key, file, now)
	}
	if err != nil {
		s.writeIncomingError(w, r, err)
		return
	}
	// The page may go on with the key alone, and has to know which file is here.
	begins, err := s.firstOfIncoming(file, toldBytes)
	if err != nil {
		s.writeIncomingError(w, r, err)
		return
	}
	answer := beganFile(r, file, received)
	answer["key"], answer["name"], answer["size_bytes"], answer["begins"] = key, file.Name, file.Bytes, begins
	s.writeJSON(w, r, http.StatusOK, answer)
}

// checkUploadKey answers the request and returns nil unless it has the key. Only a
// wrong one counts, and only from a page of the console: another page can make the
// browser ask without a key, or with one when its own name points to this server.
func (s *Server) checkUploadKey(w http.ResponseWriter, r *http.Request) *setupFile {
	if _, byKey := bearerToken(r); byKey {
		s.writeError(w, r, http.StatusForbidden, CodeConsoleOnly, consoleSetup)
		return nil
	}
	if r.Method == http.MethodGet && !s.hostAllowed(r) || r.Method != http.MethodGet && !s.originAllowed(r) {
		s.writeError(w, r, http.StatusForbidden, CodeCSRFInvalid, originFailedMessage)
		return nil
	}
	now, key := time.Now().UTC(), r.Header.Get(uploadKeyHeader)
	file, err := findSetupFile(s.db, key, now)
	if err != nil {
		s.writeIncomingError(w, r, err)
		return nil
	}
	if file == nil && (key == "" || s.reserveSetupAttempt(w, r, now)) {
		s.writeError(w, r, http.StatusForbidden, CodeSetupLinkInvalid, setupKeyGone)
	}
	return file
}

func (s *Server) hasOwner() (owned bool, err error) {
	err = s.db.QueryRow(`SELECT EXISTS (SELECT 1 FROM owners)`).Scan(&owned)
	return owned, err
}

func (s *Server) handleSetupFilePiece(w http.ResponseWriter, r *http.Request) {
	mine := s.checkUploadKey(w, r)
	if mine == nil {
		return
	}
	owned, err := s.hasOwner()
	if err != nil {
		s.writeIncomingError(w, r, err)
		return
	}
	if owned {
		s.writeError(w, r, http.StatusForbidden, CodeSetupLinkInvalid, setupKeyGone)
		return
	}
	if !s.setupIsFree(w, r) {
		return
	}
	s.takePiece(w, r, func(file *incomingFile) bool { return file.ID == mine.id })
}

// handleSetupFileState also answers when there is an owner: the restore brings
// one, and the page still has to say how it went.
func (s *Server) handleSetupFileState(w http.ResponseWriter, r *http.Request) {
	mine := s.checkUploadKey(w, r)
	if mine == nil {
		return
	}
	run, err := s.restoreOfEverything()
	account := false
	if err == nil {
		account, err = s.hasOwner()
	}
	if err != nil {
		s.noteBackupFailure(string(restoreJob), err)
		s.writeError(w, r, http.StatusServiceUnavailable, CodeDependencyUnavailable, storageUnavailable)
		return
	}
	body := struct {
		State         string             `json:"state"`
		ReceivedBytes int64              `json:"received_bytes"`
		SizeBytes     int64              `json:"size_bytes"`
		Step          backupwork.Step    `json:"step"`
		Done          int                `json:"done"`
		Total         int                `json:"total"`
		Failed        string             `json:"failed"`
		Databases     []restoredDatabase `json:"databases"`
		Parts         []partBody         `json:"parts"`
		LeftCount     int                `json:"left_count"`
		Account       bool               `json:"account"` // there is one on this server
		RequestID     string             `json:"request_id"`
	}{State: fileFailed, SizeBytes: mine.bytes, Account: account, Databases: []restoredDatabase{}, Parts: []partBody{}, RequestID: requestID(r)}
	if run != nil && !run.StartedAt.Before(mine.madeAt) {
		body.ReceivedBytes, body.Failed = mine.bytes, run.Failed
		switch {
		case run.EndedAt == nil:
			// Also after a cut: it goes on by itself.
			body.State, body.Step, body.Done, body.Total = fileRestoring, run.Step, run.Done, run.Total
		case run.Failed == "":
			body.State = fileDone
		}
		body.Databases, body.Parts, body.LeftCount = restoredDatabases(run.Databases), partsOf(run.Parts), run.LeftCount
		if body.State == fileDone {
			// The last run can have been for a single database, and says nothing about the rest.
			if moved := s.movedHere(nil); moved != nil && moved.BackupID == run.Backup {
				body.Databases, body.Parts, body.LeftCount = moved.Databases, moved.Parts, moved.LeftCount
			}
		}
		for i := range body.Parts {
			body.Parts[i].Detail = "" // the name of an account is for whoever is signed in
		}
		s.writeJSON(w, r, http.StatusOK, body)
		return
	}
	if file := s.incomingView(); file != nil && file.ID == mine.id {
		body.State, body.ReceivedBytes, body.Failed = file.State, file.ReceivedBytes, file.Failed
	} else {
		body.Failed = backupwork.FailedInterrupted
	}
	s.writeJSON(w, r, http.StatusOK, body)
}
