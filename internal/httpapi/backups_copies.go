package httpapi

import (
	"context"
	"errors"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/SSujitX/redgres/internal/backup"
	"github.com/SSujitX/redgres/internal/backupfile"
	"github.com/SSujitX/redgres/internal/backupwork"
	"github.com/SSujitX/redgres/internal/copies"
	"github.com/SSujitX/redgres/internal/copystore"
	"github.com/SSujitX/redgres/internal/hostterm"
	"github.com/SSujitX/redgres/internal/roothelper"
)

// Copies of the backups away from this server (ADR-030). A helper of root has the place
// with its secrets and sends the copies. This process carries over what the owner types,
// once, and shows the record that the helper writes.

const (
	auditCopies     = "backup.copies"
	auditCopiesKey  = "backup.copies.key"
	auditCopiesTest = "backup.copies.test"
	auditCopiesSend = "backup.copies.send"
	auditCopiesPass = "backup.copies.password"

	copiesTarget = "copies away from this server"

	copiesMissing     = "The helper for the copies on the server does not answer"
	copiesOff         = "No copies leave this server. Turn them on first."
	copiesThere       = "The newest backup is there already"
	copiesRunning     = "The newest backup is on its way"
	copiesNothing     = "There is no backup yet"
	copiesPlace       = "The test of the other place failed"
	copiesInvalid     = "This cannot be right"
	copiesPassword    = "The password is not correct"
	copiesOlder       = "This is your Redgres password, but the helper for the copies still has an older one. Give it this one on the server: sudo /opt/redgres/current/redgres backup copies password"
	copiesLocked      = "Too many wrong passwords for the copies. Try again later."
	copiesChangeLimit = 10 * time.Second
)

type copiesBody struct {
	// Available is false when this version is not installed as a service of root.
	Available bool `json:"available"`
	On        bool `json:"on"`

	Place      *copyPlace `json:"place"`
	KeepDays   int        `json:"keep_days"`
	AfterOwn   bool       `json:"after_own"`
	Last       *copyBody  `json:"last"`
	Good       *copyBody  `json:"good"`
	NotDeleted string     `json:"not_deleted"`
}

// copyPlace is a place without what opens it.
type copyPlace struct {
	Kind        string `json:"kind"`
	Address     string `json:"address"`
	Folder      string `json:"folder"`
	Region      string `json:"region"`
	Bucket      string `json:"bucket"`
	User        string `json:"user"`
	SignIn      string `json:"sign_in"`
	HostKey     string `json:"host_key"`
	Fingerprint string `json:"fingerprint"`
}

type copyBody struct {
	BackupID  string     `json:"backup_id"`
	BackupAt  *time.Time `json:"backup_at"`
	Name      string     `json:"name"`
	Running   bool       `json:"running"`
	StartedAt time.Time  `json:"started_at"`
	EndedAt   *time.Time `json:"ended_at"`
	Bytes     int64      `json:"bytes"`
	Sent      int64      `json:"sent"`
	Failed    string     `json:"failed"`
	Detail    string     `json:"detail"`
	Again     *time.Time `json:"again"`
}

// copiesRecord is what the helper wrote, or nil without copies.
func (s *Server) copiesRecord() *backupwork.Copies {
	record, _, err := readCareFile[backupwork.Copies](s.backups.host.copies, maxRunFile)
	if err != nil {
		s.noteBackupFailure("copies", err)
		return nil
	}
	return record
}

func (s *Server) copiesClient() copies.Client {
	return copies.Client{Path: s.backups.host.copiesSocket}
}

func (s *Server) copiesInstalled() bool {
	_, err := os.Lstat(s.backups.host.copiesSocket)
	return !errors.Is(err, fs.ErrNotExist)
}

func (s *Server) copiesView() *copiesBody {
	record := s.copiesRecord()
	body := &copiesBody{Available: s.copiesInstalled(), On: record != nil}
	if record == nil {
		return body
	}
	boot, _ := s.backups.host.boot()
	body.Place = &copyPlace{Kind: record.Kind, Address: record.Address, Folder: record.Folder, Region: record.Region, Bucket: record.Bucket,
		User: record.User, SignIn: record.SignIn, HostKey: record.HostKey, Fingerprint: copystore.Fingerprint(record.HostKey)}
	body.KeepDays, body.AfterOwn, body.NotDeleted = record.KeepDays, record.AfterOwn, record.NotDeleted
	body.Last, body.Good = copyOf(record.Last), copyOf(record.Good)
	if last := body.Last; last != nil && last.EndedAt == nil {
		if last.Running = record.Running(boot); !last.Running {
			// The server went down under it. The helper goes on within half an hour.
			last.Failed = backupwork.CopyInterrupted
		}
	}
	return body
}

func copyOf(one *backupwork.SentCopy) *copyBody {
	if one == nil {
		return nil
	}
	out := &copyBody{BackupID: one.Backup, Name: one.Name, StartedAt: one.StartedAt.UTC(), EndedAt: one.EndedAt, Bytes: one.Bytes, Sent: one.Sent,
		Failed: one.Failed, Detail: shortText(one.Detail), Again: one.Again}
	if !one.MadeAt.IsZero() {
		at := one.MadeAt.UTC()
		out.BackupAt = &at
	}
	return out
}

// sentAt is when the copy of a backup was complete, or the zero time. With several backups a
// day the tested one, which has to be there before a database is deleted, is often not the
// last one that was sent.
func sentAt(record *backupwork.Copies, backup string) time.Time {
	if record != nil {
		for _, one := range []*backupwork.SentCopy{record.Good, record.Tested} {
			if one != nil && one.Backup == backup && one.EndedAt != nil {
				return *one.EndedAt
			}
		}
	}
	return time.Time{}
}

// offHost puts together what is known of copies at another place: from the command of the
// owner, and from the copies that Redgres sends itself. Whoever wants to know whether they
// work asks this.
func (s *Server) offHost(status backup.Status, record *backupwork.Copies) backupOffHostBody {
	out := backupOffHostBody{Configured: s.cfg.BackupOffHostCommand != "" || record != nil, CommandAt: status.OffHost.LastGoodAt, OffHostStatus: status.OffHost}
	if record == nil {
		return out
	}
	if out.Failed == "" {
		out.Failed = record.Failing()
	}
	good := record.Good
	if good == nil || good.EndedAt == nil {
		return out
	}
	if last := status.LastBackup; last != nil && good.MadeAt.Equal(last.CompletedAt) {
		out.Completed, out.CopiedAt = true, good.EndedAt
	}
	if out.LastGoodAt == nil || good.EndedAt.After(*out.LastGoodAt) {
		out.LastGoodAt = good.EndedAt
	}
	return out
}

// copyLate reports whether the newest backup outside of this server is too old. A copy that
// the owner downloaded counts as well. Without any it counts from the installation, and a
// server without a backup has a greater trouble, which is said elsewhere.
func (s *Server) copyLate(ctx context.Context, status backup.Status, off backupOffHostBody, now time.Time) bool {
	if status.LastBackup == nil {
		return false
	}
	var newest time.Time
	if off.LastGoodAt != nil {
		newest = *off.LastGoodAt
	}
	downloaded, err := lastDownload(s.db)
	if err != nil {
		return false // nobody can tell
	}
	if downloaded != nil && downloaded.At.After(newest) {
		newest = downloaded.At
	}
	if newest.IsZero() || newest.After(now) {
		if newest, err = s.installedAt(ctx); err != nil {
			return false
		}
	}
	limit := backupwork.CopiesLate
	if schedule := s.backupSchedule(); schedule.Enabled {
		limit = max(limit, backupwork.LongestGap(schedule.Days)+24*time.Hour)
	}
	return now.Sub(newest) > limit
}

// copyChoice is what the page sends. A secret that is empty stays what it was.
type copyChoice struct {
	Place struct {
		Kind    string `json:"kind"`
		Address string `json:"address"`
		Folder  string `json:"folder"`
		Region  string `json:"region"`
		Bucket  string `json:"bucket"`
		KeyID   string `json:"key_id"`
		Secret  string `json:"secret"`
		User    string `json:"user"`
		SignIn  string `json:"sign_in"`
		HostKey string `json:"host_key"`
	} `json:"place"`
	FilePassword  string `json:"file_password"`
	KeepDays      int    `json:"keep_days"`
	AfterOwn      bool   `json:"after_own"`
	OwnerPassword string `json:"owner_password"`
}

func (c copyChoice) forHelper() copies.Choice {
	p := c.Place
	return copies.Choice{
		Place: copystore.Place{Kind: p.Kind, Address: p.Address, Folder: p.Folder, Region: p.Region, Bucket: p.Bucket, KeyID: p.KeyID, Secret: p.Secret,
			User: p.User, SignIn: p.SignIn, HostKey: p.HostKey}.Tidy(),
		FilePassword: c.FilePassword, KeepDays: c.KeepDays, AfterOwn: c.AfterOwn,
	}
}

// placeText names a place for the audit log. Nothing in it opens anything, because readChoice
// lets no address through that is more than a host and a port.
func placeText(p copystore.Place) string {
	at := p.Address
	if p.Kind == copystore.KindS3 {
		at = p.Bucket + " at " + at
	}
	if p.Folder != "" {
		at += ", folder " + p.Folder
	}
	return shortText(at)
}

func (s *Server) copiesCaller(r *http.Request) copies.Caller {
	return copies.Caller{Actor: sessionFrom(r).Username, Client: requestClientIP(r)}
}

// readChoice answers the request itself when it cannot go on.
func (s *Server) readChoice(w http.ResponseWriter, r *http.Request) (choice copyChoice, ok bool) {
	if err := decodeJSON(r, &choice); err != nil {
		s.writeDecodeError(w, r, err)
		return choice, false
	}
	if s.readableByOthers(w, r) || !s.backupsReady(w, r, true) {
		return choice, false
	}
	// The helper checks the same once more. What cannot be right never gets there.
	if choice.KeepDays < 0 || choice.KeepDays > backupwork.MaxCopyDays {
		s.writeErrorFields(w, r, http.StatusBadRequest, CodeValidationError, copiesInvalid, map[string]string{"keep_days": "invalid"})
		return choice, false
	}
	if choice.FilePassword != "" && !backupfile.ValidPassword(choice.FilePassword) {
		s.writeFilePasswordInvalid(w, r)
		return choice, false
	}
	// Before anything is audited: an address can come with a user and a password in it. An
	// empty secret is for the helper, which may still have the one of before.
	if field := choice.forHelper().Place.Invalid(); field != "" && field != "key_id" && field != "secret" {
		s.refuseCopies(w, r, copies.ChoiceError{Field: field}, "")
		return choice, false
	}
	return choice, true
}

func (s *Server) handleCopiesKey(w http.ResponseWriter, r *http.Request) {
	if !s.backupsReady(w, r, true) {
		return
	}
	key, err := s.copiesClient().Key(r.Context())
	if err != nil {
		s.refuseCopies(w, r, err, "")
		return
	}
	if err := s.recordCall(r, auditCopiesKey, copiesTarget, "success", nil); err != nil {
		s.writeStorageError(w, r)
		return
	}
	s.writeJSON(w, r, http.StatusOK, map[string]any{"key": key, "request_id": requestID(r)})
}

// copiesAudit notes that something begins, and gives back what notes how it ended.
func (s *Server) copiesAudit(w http.ResponseWriter, r *http.Request, action, target string, meta map[string]any) (end func(error), ok bool) {
	caller, id := s.copiesCaller(r), requestID(r)
	if err := s.audit.Record(caller.Actor, action, target, "started", id, caller.Client, meta); err != nil {
		s.writeError(w, r, http.StatusServiceUnavailable, CodeDependencyUnavailable, storageUnavailable)
		return nil, false
	}
	return func(err error) {
		outcome := "success"
		var locked hostterm.LockedError
		switch {
		case errors.As(err, &locked):
			outcome = "rate_limited"
		case err != nil:
			outcome = "failure"
			if code := copystore.CodeOf(err); code != "" {
				meta["reason"] = code
			}
		}
		if err := s.audit.Record(caller.Actor, action, target, outcome, id, caller.Client, meta); err != nil {
			s.log.Error("audit", slog.String("action", action), slog.String("error", err.Error()), slog.String("request_id", id))
		}
	}, true
}

func (s *Server) handleCopiesTest(w http.ResponseWriter, r *http.Request) {
	choice, ok := s.readChoice(w, r)
	if !ok {
		return
	}
	wanted := choice.forHelper()
	end, ok := s.copiesAudit(w, r, auditCopiesTest, placeText(wanted.Place), map[string]any{"kind": wanted.Place.Kind})
	if !ok {
		return
	}
	err := s.copiesClient().Test(r.Context(), wanted)
	if end(err); err != nil {
		s.refuseCopies(w, r, err, "")
		return
	}
	s.writeJSON(w, r, http.StatusOK, map[string]any{"ok": true, "request_id": requestID(r)})
}

func (s *Server) handleCopiesSave(w http.ResponseWriter, r *http.Request) {
	choice, ok := s.readChoice(w, r)
	if !ok {
		return
	}
	wanted := choice.forHelper()
	target := placeText(wanted.Place)
	meta := map[string]any{"kind": wanted.Place.Kind, "keep_days": wanted.KeepDays, "after_own": wanted.AfterOwn, "new_lock": wanted.FilePassword != ""}
	if !s.reauthenticate(w, r, choice.OwnerPassword, auditCopies, target, meta) {
		return
	}
	end, ok := s.copiesAudit(w, r, auditCopies, target, meta)
	if !ok {
		return
	}
	// Whether the owner closes the page meanwhile does not matter: it is asked for.
	ctx, stop := context.WithTimeout(context.WithoutCancel(r.Context()), longRequestWriteLimit)
	defer stop()
	err := s.copiesClient().Save(ctx, s.copiesCaller(r), choice.OwnerPassword, wanted)
	if end(err); err != nil {
		s.refuseCopies(w, r, err, choice.OwnerPassword)
		return
	}
	s.writeJSON(w, r, http.StatusOK, map[string]any{"copies": s.copiesView(), "request_id": requestID(r)})
}

func (s *Server) handleCopiesOff(w http.ResponseWriter, r *http.Request) {
	var body struct {
		OwnerPassword string `json:"owner_password"`
	}
	if err := decodeJSON(r, &body); err != nil {
		s.writeDecodeError(w, r, err)
		return
	}
	target := copiesTarget
	if record := s.copiesRecord(); record != nil {
		target = placeText(copystore.Place{Kind: record.Kind, Address: record.Address, Bucket: record.Bucket, Folder: record.Folder})
	}
	meta := map[string]any{"off": true}
	if !s.reauthenticate(w, r, body.OwnerPassword, auditCopies, target, meta) {
		return
	}
	end, ok := s.copiesAudit(w, r, auditCopies, target, meta)
	if !ok {
		return
	}
	err := s.copiesClient().Off(context.WithoutCancel(r.Context()), s.copiesCaller(r), body.OwnerPassword)
	if errors.Is(err, copies.ErrOff) {
		err = nil // somebody else was as quick
	}
	if end(err); err != nil {
		s.refuseCopies(w, r, err, body.OwnerPassword)
		return
	}
	s.writeJSON(w, r, http.StatusOK, map[string]any{"copies": s.copiesView(), "request_id": requestID(r)})
}

// handleCopiesSend needs no password: the copy goes where the owner has said, and locked.
func (s *Server) handleCopiesSend(w http.ResponseWriter, r *http.Request) {
	if !s.backupsReady(w, r, true) {
		return
	}
	end, ok := s.copiesAudit(w, r, auditCopiesSend, copiesTarget, map[string]any{})
	if !ok {
		return
	}
	err := s.copiesClient().Send(r.Context(), s.copiesCaller(r), "")
	if end(err); err != nil {
		s.refuseCopies(w, r, err, "")
		return
	}
	s.writeJSON(w, r, http.StatusAccepted, map[string]any{"ok": true, "request_id": requestID(r)})
}

// refuseCopies says what the helper refused. password is the one that the owner typed.
func (s *Server) refuseCopies(w http.ResponseWriter, r *http.Request, err error, password string) {
	var locked hostterm.LockedError
	var wrong hostterm.PasswordError
	var field copies.ChoiceError
	var place *copystore.Error
	conflict := func(message, reason string) {
		s.writeErrorFields(w, r, http.StatusConflict, CodeConflict, message, map[string]string{"reason": reason})
	}
	switch {
	case errors.As(err, &locked):
		retryAfter(w, locked.Wait)
		s.writeError(w, r, http.StatusTooManyRequests, CodeRateLimited, copiesLocked)
	case errors.As(err, &wrong):
		if wrong.Wait == 0 && s.isOwnerPassword(r, password) {
			s.writeErrorFields(w, r, http.StatusForbidden, CodeReauthRequired, copiesOlder, map[string]string{"password": "older"})
			return
		}
		if wrong.Wait > 0 {
			retryAfter(w, wrong.Wait)
		}
		s.writeError(w, r, http.StatusForbidden, CodeReauthRequired, copiesPassword)
	case errors.As(err, &field):
		if field.Field == "file_password" {
			s.writeFilePasswordInvalid(w, r)
			return
		}
		s.writeErrorFields(w, r, http.StatusBadRequest, CodeValidationError, copiesInvalid, map[string]string{field.Field: "invalid"})
	case errors.As(err, &place):
		fields := map[string]string{"place": place.Code}
		if strings.HasPrefix(place.Code, "host_key_") {
			fields["host_key"], fields["fingerprint"] = place.Detail, copystore.Fingerprint(place.Detail)
		} else if place.Detail != "" {
			fields["detail"] = shortText(place.Detail)
		}
		s.writeErrorFields(w, r, http.StatusConflict, CodeConflict, copiesPlace, fields)
	case errors.Is(err, copies.ErrOff):
		conflict(copiesOff, "off")
	case errors.Is(err, copies.ErrThere):
		conflict(copiesThere, "there")
	case errors.Is(err, copies.ErrRunning):
		conflict(copiesRunning, "running")
	case errors.Is(err, copies.ErrNothing):
		conflict(copiesNothing, "no_backup")
	default:
		s.log.Error("copies", slog.String("error", err.Error()), slog.String("request_id", requestID(r)))
		s.writeError(w, r, http.StatusServiceUnavailable, CodeDependencyUnavailable, copiesMissing)
	}
}

// changeCopiesPassword gives the helper the password the owner has just chosen, as
// changeTerminalPassword does for the terminal. The words are the same.
func (s *Server) changeCopiesPassword(r *http.Request, current, next string) string {
	if !s.copiesInstalled() {
		return terminalNotOn
	}
	ctx, stop := context.WithTimeout(context.WithoutCancel(r.Context()), copiesChangeLimit)
	defer stop()
	caller := s.copiesCaller(r)
	err := s.copiesClient().ChangePassword(ctx, caller, current, next)
	state, outcome := terminalUnchanged, "failure"
	var locked hostterm.LockedError
	switch {
	case err == nil:
		state, outcome = terminalFollowed, "success"
	case errors.Is(err, copies.ErrOff):
		return terminalNotOn
	case errors.As(err, &locked):
		outcome = "rate_limited"
	case errors.Is(err, roothelper.ErrUnavailable):
		state = terminalUnknown
	}
	if err != nil {
		s.log.Error("copies", slog.String("op", "password"), slog.String("error", err.Error()), slog.String("request_id", requestID(r)))
	}
	if err := s.audit.Record(caller.Actor, auditCopiesPass, copiesTarget, outcome, requestID(r), caller.Client, nil); err != nil {
		s.log.Error("audit", slog.String("action", auditCopiesPass), slog.String("error", err.Error()), slog.String("request_id", requestID(r)))
	}
	return state
}
