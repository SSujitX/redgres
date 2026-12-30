package httpapi

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/SSujitX/redgres/internal/backup"
	"github.com/SSujitX/redgres/internal/backupfile"
	"github.com/SSujitX/redgres/internal/backupwork"
	"github.com/SSujitX/redgres/internal/securefile"
)

// A file that comes back (ADR-025, points 19 and 20). The browser sends it locked
// and in pieces, so that it gets through a proxy and goes on after a break. There
// is one at a time, for the page Backup and restore and for the first page together.

const (
	fileSending  = "sending"
	fileComplete = "complete"
	fileOpening  = "opening"
	fileFailed   = "failed"

	failedPassword = "wrong_password"
	failedNoBackup = "not_a_backup"
	failedDamaged  = "damaged"
	failedNewer    = "newer"
	failedDiffers  = "differs"

	pieceWait = 120 * time.Second
	// maxPieceReaders bounds the pieces that are in memory at the same time. A break
	// can leave one behind that nobody waits for any more.
	maxPieceReaders = 4
	// diskReserve is left for PostgreSQL and Redis: they stop when the disk is full.
	diskReserve = 1 << 30
	// roomEvery is after how much of a file the disk is looked at again.
	roomEvery = 4 << 20

	maxFileName  = 255
	maxFileBytes = 1 << 50
	// maxFirstBytes is what the browser may say about how a file begins.
	maxFirstBytes = 1 << 10

	fileGone    = "This file is not here any more. Choose it again."
	fileBusy    = "The file is being opened. Wait until that is over."
	fileNoRoom  = "There is not enough room for this file on the server"
	fileOffset  = "This piece does not belong here. Go on where the server is."
	fileNotOpen = "This file cannot be opened. Choose it again."
	filePieces  = "Too many pieces of the file are on their way. Send one after the other."
)

// incomingFile is what <id>.json says about the file. How much has arrived is only
// told by the size of the file itself.
type incomingFile struct {
	ID    string    `json:"id"`
	Name  string    `json:"name"`
	Bytes int64     `json:"bytes"`
	At    time.Time `json:"at"`

	Opening   bool   `json:"opening,omitempty"`
	Failed    string `json:"failed,omitempty"`
	NeedBytes int64  `json:"need_bytes,omitempty"`
	FreeBytes int64  `json:"free_bytes,omitempty"`

	// Whoever wants it open, for the event that says how it ended.
	Actor     string `json:"actor,omitempty"`
	RequestID string `json:"request_id,omitempty"`
	ClientIP  string `json:"client_ip,omitempty"`
}

type incoming struct {
	mu      sync.Mutex
	loaded  bool
	file    *incomingFile // nil without one
	readers chan struct{}

	stop context.CancelFunc // ends the opening
	over chan struct{}      // closed when it has ended
	done atomic.Int64       // bytes that were opened
}

type incomingBody struct {
	ID            string `json:"id"`
	Name          string `json:"name"`
	SizeBytes     int64  `json:"size_bytes"`
	ReceivedBytes int64  `json:"received_bytes"`
	State         string `json:"state"`
	DoneBytes     int64  `json:"done_bytes"`
	Failed        string `json:"failed"`
	NeedBytes     int64  `json:"need_bytes"`
	FreeBytes     int64  `json:"free_bytes"`
}

func (s *Server) incomingPath(id, ending string) string {
	return filepath.Join(s.backups.host.incoming, id+ending)
}

const (
	endingPart = ".part"
	endingFile = ".age"
	endingNote = ".json"
)

// currentIncoming returns the file, or nil. After a restart it takes over what is
// on the disk; the opening of a file does not go on. The caller holds incoming.mu.
func (s *Server) currentIncoming() (*incomingFile, error) {
	file, err := s.loadIncoming()
	if err == nil && file != nil && !file.Opening && s.usedUp(file) {
		return nil, s.forgetIncoming(file)
	}
	return file, err
}

// usedUp says that all of the file is on this server already: it was sent to the first
// page, and everything in it came back. While a database of it is missing, the owner may
// open it.
func (s *Server) usedUp(file *incomingFile) bool {
	moved, _, err := readCareFile[backupwork.Moved](s.backups.host.moved, maxRunFile)
	if err != nil || moved == nil || !file.At.Before(moved.EndedAt) {
		return false // movedHere reports the error
	}
	return !slices.ContainsFunc(moved.Databases, backupwork.Outcome.Waits)
}

func (s *Server) loadIncoming() (*incomingFile, error) {
	in := &s.backups.incoming
	if in.loaded {
		return in.file, nil
	}
	entries, err := os.ReadDir(s.backups.host.incoming)
	if errors.Is(err, fs.ErrNotExist) {
		in.loaded = true
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var file *incomingFile
	for _, entry := range entries {
		id, isNote := strings.CutSuffix(entry.Name(), endingNote)
		if !isNote || !backupwork.ValidID(id) {
			continue
		}
		note, _, err := readCareFile[incomingFile](s.incomingPath(id, endingNote), maxRunFile)
		if err != nil || note == nil || note.ID != id || !validFileName(note.Name) || note.Bytes < 1 {
			continue // the cleaning removes it
		}
		if file == nil || note.At.After(file.At) {
			file = note
		}
	}
	if file != nil {
		// The last piece was written, and the service ended before the new name.
		part := s.incomingPath(file.ID, endingPart)
		if info, err := os.Lstat(part); err == nil && info.Mode().IsRegular() && info.Size() == file.Bytes {
			if err := os.Rename(part, s.incomingPath(file.ID, endingFile)); err != nil {
				return nil, err
			}
		}
	}
	in.file, in.loaded = file, true
	if file != nil && file.Opening {
		if err := s.endOpening(file, "", backupwork.FailedInterrupted); err != nil {
			return file, err
		}
	}
	return file, nil
}

// saveIncoming writes the note about the file. The caller holds incoming.mu.
func (s *Server) saveIncoming(file *incomingFile) error {
	body, err := json.Marshal(file)
	if err != nil {
		return err
	}
	return writeForJob(s.incomingPath(file.ID, endingNote), body)
}

// receivedBytes is how much of the file is here.
func (s *Server) receivedBytes(file *incomingFile) int64 {
	if info, err := os.Lstat(s.incomingPath(file.ID, endingFile)); err == nil {
		return info.Size()
	}
	if info, err := os.Lstat(s.incomingPath(file.ID, endingPart)); err == nil {
		return min(info.Size(), file.Bytes)
	}
	return 0
}

func (s *Server) incomingComplete(file *incomingFile) bool {
	info, err := os.Lstat(s.incomingPath(file.ID, endingFile))
	return err == nil && info.Mode().IsRegular() && info.Size() == file.Bytes
}

func (s *Server) forgetIncoming(file *incomingFile) error {
	var errs error
	for _, ending := range []string{endingPart, endingFile, endingNote} {
		if err := os.Remove(s.incomingPath(file.ID, ending)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			errs = errors.Join(errs, err)
		}
	}
	s.backups.incoming.file = nil
	return errs
}

func (s *Server) incomingView() *incomingBody {
	in := &s.backups.incoming
	in.mu.Lock()
	defer in.mu.Unlock()
	file, err := s.currentIncoming()
	if err != nil {
		s.noteBackupFailure("incoming", err)
	}
	if file == nil {
		return nil
	}
	body := &incomingBody{ID: file.ID, Name: file.Name, SizeBytes: file.Bytes, ReceivedBytes: s.receivedBytes(file), State: fileSending,
		Failed: file.Failed, NeedBytes: file.NeedBytes, FreeBytes: file.FreeBytes}
	switch {
	case file.Opening:
		body.State, body.DoneBytes = fileOpening, in.done.Load()
	case file.Failed != "":
		body.State = fileFailed
	case s.incomingComplete(file):
		body.State = fileComplete
	}
	return body
}

// validFileName accepts the name that the owner sees. It never becomes a path.
func validFileName(name string) bool { return name != "" && plainText(name, maxFileName) == name }

func (s *Server) writeNoRoom(w http.ResponseWriter, r *http.Request, needed, free int64) {
	s.writeErrorFields(w, r, http.StatusConflict, CodeConflict, fileNoRoom, map[string]string{
		"reason": backupwork.FailedNoSpace, "need_bytes": strconv.FormatInt(needed, 10), "free_bytes": strconv.FormatInt(free, 10),
	})
}

// beginFile is the first step of both pages. It returns the file that the browser
// sends from now on, or answers the request.
// first is how the file begins, empty when the page does not know: a backup that is
// downloaded twice has the same name and size, but is locked differently each time.
func (s *Server) beginFile(w http.ResponseWriter, r *http.Request, name string, size int64, first []byte) (*incomingFile, int64, bool) {
	fields := map[string]string{}
	if !validFileName(name) {
		fields["name"] = "invalid"
	}
	if size < 1 || size > maxFileBytes {
		fields["size_bytes"] = "invalid"
	}
	if len(first) > maxFirstBytes {
		fields["begins"] = "invalid"
	}
	if len(fields) > 0 {
		s.writeErrorFields(w, r, http.StatusBadRequest, CodeValidationError, "This file cannot be sent", fields)
		return nil, 0, false
	}
	b := s.backups
	b.incoming.mu.Lock()
	defer b.incoming.mu.Unlock()
	fail := func(err error) (*incomingFile, int64, bool) {
		s.writeIncomingError(w, r, err)
		return nil, 0, false
	}
	file, err := s.currentIncoming()
	if err != nil {
		return fail(err)
	}
	if file != nil && file.Opening {
		s.writeError(w, r, http.StatusConflict, CodeOperationInProgress, fileBusy)
		return nil, 0, false
	}
	received, freed := int64(0), int64(0)
	if file != nil {
		received = s.receivedBytes(file)
	}
	// Without a byte of it there is nothing to go on with, and the first piece of another
	// window may be on its way.
	goesOn := received > 0 && file.Name == name && file.Bytes == size && !file.useless()
	if goesOn {
		here, err := s.firstOfIncoming(file, len(first))
		if err != nil {
			return fail(err)
		}
		goesOn = bytes.HasPrefix(first, here)
	}
	if !goesOn {
		received, freed = 0, received
	}
	// It is there twice until it is open: locked, and with what is in it.
	if free := b.host.free(existingFolder(b.host.incoming)); free != nil && received < size {
		if needed := 2*size - received + diskReserve; *free+freed < needed {
			s.writeNoRoom(w, r, needed, *free+freed)
			return nil, 0, false
		}
	}
	if goesOn {
		return file, received, true
	}
	if file != nil {
		if err := s.forgetIncoming(file); err != nil {
			return fail(err)
		}
	}
	if err := securefile.EnsureRealDir(b.host.incoming, 0o700); err != nil {
		return fail(err)
	}
	file = &incomingFile{ID: newBackupID(), Name: name, Bytes: size, At: time.Now().UTC()}
	if err := s.saveIncoming(file); err != nil {
		return fail(err)
	}
	b.incoming.file = file
	return file, 0, true
}

// firstOfIncoming returns the first bytes of the file, at most n, or fewer when no more
// have arrived. The part comes first, because the last piece gives it its other name.
func (s *Server) firstOfIncoming(file *incomingFile, n int) ([]byte, error) {
	for _, ending := range []string{endingPart, endingFile} {
		in, err := securefile.OpenRegular(s.incomingPath(file.ID, ending), os.O_RDONLY, 0)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		defer in.Close()
		return io.ReadAll(io.LimitReader(in, int64(n)))
	}
	return []byte{}, nil
}

// useless reports a failure after which the same file cannot help any more: it has
// to be sent again. A wrong password or a full disk says nothing about the file.
func (f *incomingFile) useless() bool {
	return f.Failed == failedDamaged || f.Failed == failedNoBackup || f.Failed == failedNewer || f.Failed == failedDiffers
}

// existingFolder is dir, or the first folder above it that is there.
func existingFolder(dir string) string {
	for {
		if _, err := os.Stat(dir); err == nil || filepath.Dir(dir) == dir {
			return dir
		}
		dir = filepath.Dir(dir)
	}
}

func (s *Server) writeIncomingError(w http.ResponseWriter, r *http.Request, err error) {
	s.log.Error("incoming backup file", slog.String("error", err.Error()), slog.String("request_id", requestID(r)))
	s.writeError(w, r, http.StatusServiceUnavailable, CodeDependencyUnavailable, storageUnavailable)
}

// takePiece adds one piece to the file. mine tells whether the file is still the
// one that the request is about.
func (s *Server) takePiece(w http.ResponseWriter, r *http.Request, mine func(*incomingFile) bool) {
	offset, err := strconv.ParseInt(r.URL.Query().Get("offset"), 10, 64)
	if err != nil || offset < 0 {
		s.writeErrorFields(w, r, http.StatusBadRequest, CodeValidationError, fileOffset, map[string]string{"offset": "invalid"})
		return
	}
	in := &s.backups.incoming
	select {
	case in.readers <- struct{}{}:
		defer func() { <-in.readers }()
	default:
		s.writeError(w, r, http.StatusConflict, CodeOperationInProgress, filePieces)
		return
	}
	// The whole piece first: a line that breaks must not leave half of one.
	piece, err := readPiece(w, r)
	if err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			s.writeErrorFields(w, r, http.StatusRequestEntityTooLarge, CodeValidationError, "This piece is too big", map[string]string{"piece_bytes": strconv.Itoa(backupwork.PieceBytes)})
			return
		}
		s.writeError(w, r, http.StatusBadRequest, CodeValidationError, "The piece did not arrive completely")
		return
	}
	in.mu.Lock()
	defer in.mu.Unlock()
	file, err := s.currentIncoming()
	if err != nil {
		s.writeIncomingError(w, r, err)
		return
	}
	if file == nil || !mine(file) {
		s.writeError(w, r, http.StatusNotFound, CodeNotFound, fileGone)
		return
	}
	received := s.receivedBytes(file)
	if offset != received || int64(len(piece)) > file.Bytes-received || len(piece) == 0 {
		s.writeErrorFields(w, r, http.StatusConflict, CodeConflict, fileOffset, map[string]string{"received_bytes": strconv.FormatInt(received, 10)})
		return
	}
	needed := file.Bytes - received + diskReserve
	if free := s.backups.host.free(s.backups.host.incoming); free != nil && *free < int64(len(piece))+diskReserve {
		s.writeNoRoom(w, r, needed, *free)
		return
	}
	if err := s.appendPiece(file, received, piece); err != nil {
		if errors.Is(err, syscall.ENOSPC) {
			s.writeNoRoom(w, r, needed, 0)
			return
		}
		s.writeIncomingError(w, r, err)
		return
	}
	s.writeJSON(w, r, http.StatusOK, map[string]any{"received_bytes": received + int64(len(piece)), "request_id": requestID(r)})
}

// readPiece reads a body that is bigger and slower than others may be. Only the
// routes for pieces call it, after they know who asks.
func readPiece(w http.ResponseWriter, r *http.Request) ([]byte, error) {
	control := http.NewResponseController(w)
	_ = control.SetReadDeadline(time.Now().Add(pieceWait))
	_ = control.SetWriteDeadline(time.Now().Add(pieceWait + 30*time.Second))
	body := r.Body
	if bounded, ok := body.(boundedBody); ok {
		body = http.MaxBytesReader(w, bounded.whole, backupwork.PieceBytes)
	}
	if r.ContentLength > backupwork.PieceBytes {
		return nil, &http.MaxBytesError{Limit: backupwork.PieceBytes}
	}
	piece := make([]byte, 0, max(r.ContentLength, 0)+1)
	for {
		n, err := body.Read(piece[len(piece):cap(piece)])
		piece = piece[:len(piece)+n]
		if err == io.EOF {
			return piece, nil
		}
		if err != nil {
			return nil, err
		}
		if len(piece) == cap(piece) {
			piece = append(piece, 0)[:len(piece)]
		}
	}
}

// appendPiece writes at the end of what is there, or changes nothing. The last piece
// makes the file complete.
func (s *Server) appendPiece(file *incomingFile, at int64, piece []byte) error {
	path := s.incomingPath(file.ID, endingPart)
	out, err := securefile.OpenRegular(path, os.O_WRONLY|os.O_CREATE, 0o600)
	if err != nil {
		return err
	}
	if err := errors.Join(writePiece(out, at, piece), out.Close()); err != nil {
		return err
	}
	if at+int64(len(piece)) < file.Bytes {
		return nil
	}
	return os.Rename(path, s.incomingPath(file.ID, endingFile))
}

type pieceFile interface {
	io.WriterAt
	Sync() error
	Truncate(size int64) error
}

// writePiece takes a piece back that did not fit: how much has arrived is told by the
// size of the file.
func writePiece(out pieceFile, at int64, piece []byte) error {
	_, err := out.WriteAt(piece, at)
	if err == nil {
		err = out.Sync()
	}
	if err != nil {
		return errors.Join(err, out.Truncate(at))
	}
	return nil
}

func (s *Server) handleBackupFile(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Name      string `json:"name"`
		SizeBytes int64  `json:"size_bytes"`
		Begins    []byte `json:"begins"`
	}
	if err := decodeJSON(r, &body); err != nil {
		s.writeDecodeError(w, r, err)
		return
	}
	if !s.backupsReady(w, r, false) {
		return
	}
	file, received, ok := s.beginFile(w, r, body.Name, body.SizeBytes, body.Begins)
	if !ok {
		return
	}
	if received == 0 { // going on after a break is no new file
		if err := s.recordCall(r, auditBackupFile, body.Name, "started", nil); err != nil {
			s.writeStorageError(w, r)
			return
		}
	}
	s.writeJSON(w, r, http.StatusOK, beganFile(r, file, received))
}

func beganFile(r *http.Request, file *incomingFile, received int64) map[string]any {
	return map[string]any{"id": file.ID, "received_bytes": received, "piece_bytes": backupwork.PieceBytes, "request_id": requestID(r)}
}

func (s *Server) handleBackupFilePiece(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	s.takePiece(w, r, func(file *incomingFile) bool { return file.ID == id })
}

func (s *Server) handleBackupFileForget(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	in := &s.backups.incoming
	for {
		in.mu.Lock()
		file, err := s.currentIncoming()
		if err == nil && file != nil && file.ID == id && file.Opening && in.stop != nil {
			// The opening removes what it made and says how it ended.
			in.stop()
			over := in.over
			in.mu.Unlock()
			select {
			case <-over:
				continue
			case <-r.Context().Done():
				return
			}
		}
		switch {
		case err != nil:
		case file == nil || file.ID != id:
			in.mu.Unlock()
			s.writeError(w, r, http.StatusNotFound, CodeNotFound, fileGone)
			return
		default:
			err = s.forgetIncoming(file)
		}
		in.mu.Unlock()
		if err == nil {
			err = s.recordCall(r, auditBackupUnsend, file.Name, "success", nil)
		}
		if err != nil {
			s.writeIncomingError(w, r, err)
			return
		}
		s.writeJSON(w, r, http.StatusOK, map[string]string{"request_id": requestID(r)})
		return
	}
}

// openable answers the request and returns false unless the file with this ID can
// be opened now. The caller holds incoming.mu.
func (s *Server) openable(w http.ResponseWriter, r *http.Request, id string) (*incomingFile, bool) {
	file, err := s.currentIncoming()
	switch {
	case err != nil:
		s.writeIncomingError(w, r, err)
	case file == nil || file.ID != id:
		s.writeError(w, r, http.StatusNotFound, CodeNotFound, fileGone)
	case file.Opening:
		s.writeError(w, r, http.StatusConflict, CodeOperationInProgress, fileBusy)
	case file.useless():
		s.writeErrorFields(w, r, http.StatusConflict, CodeConflict, fileNotOpen, map[string]string{"reason": file.Failed})
	case !s.incomingComplete(file):
		s.writeErrorFields(w, r, http.StatusConflict, CodeConflict, "The file has not arrived completely yet", map[string]string{"received_bytes": strconv.FormatInt(s.receivedBytes(file), 10)})
	default:
		return file, true
	}
	return nil, false
}

func (s *Server) handleBackupFileOpen(w http.ResponseWriter, r *http.Request) {
	var body struct {
		FilePassword  string `json:"file_password"`
		OwnerPassword string `json:"owner_password"`
	}
	if err := decodeJSON(r, &body); err != nil {
		s.writeDecodeError(w, r, err)
		return
	}
	if s.readableByOthers(w, r) {
		return
	}
	if !backupfile.ValidPassword(body.FilePassword) {
		s.writeFilePasswordInvalid(w, r)
		return
	}
	if !s.backupsReady(w, r, false) {
		return
	}
	id, in := chi.URLParam(r, "id"), &s.backups.incoming
	in.mu.Lock()
	file, ok := s.openable(w, r, id)
	in.mu.Unlock()
	if !ok || !s.reauthenticate(w, r, body.OwnerPassword, auditBackupOpen, file.Name, map[string]any{}) {
		return
	}
	in.mu.Lock()
	defer in.mu.Unlock()
	if file, ok = s.openable(w, r, id); !ok { // the password took a moment
		return
	}
	before := *file
	file.Opening, file.Failed, file.NeedBytes, file.FreeBytes = true, "", 0, 0
	file.Actor, file.RequestID, file.ClientIP = sessionFrom(r).Username, requestID(r), requestClientIP(r)
	err := s.saveIncoming(file)
	if err == nil {
		err = s.audit.Record(file.Actor, auditBackupOpen, file.Name, "started", file.RequestID, file.ClientIP, map[string]any{})
	}
	if err != nil {
		*file = before
		_ = s.saveIncoming(file)
		s.writeIncomingError(w, r, err)
		return
	}
	// It goes on when the page is closed, and ends with the service.
	ctx, cancel := context.WithCancel(context.WithoutCancel(r.Context()))
	in.stop, in.over = cancel, make(chan struct{})
	in.done.Store(0)
	go s.openIncoming(ctx, file, body.FilePassword, in.over)
	s.writeJSON(w, r, http.StatusAccepted, map[string]string{"id": id, "request_id": requestID(r)})
}

// openIncoming unlocks the file into a folder beside the other backups. Only here
// can it change the note while Opening is set.
func (s *Server) openIncoming(ctx context.Context, file *incomingFile, password string, over chan struct{}) {
	in := &s.backups.incoming
	backupID, needed, free, err := s.unlockIncoming(ctx, file, password)
	cut := ctx.Err() != nil
	in.mu.Lock()
	defer in.mu.Unlock()
	defer close(over)
	in.stop()
	in.stop = nil
	failed := ""
	switch {
	case err == nil:
	case cut:
		failed = backupwork.FailedInterrupted
	case errors.Is(err, backupfile.ErrPassword):
		failed = failedPassword
	case errors.Is(err, backupfile.ErrNotBackup):
		failed = failedNoBackup
	case errors.Is(err, backupfile.ErrNewer):
		failed = failedNewer
	case errors.Is(err, errDiffers):
		failed = failedDiffers
	case errors.Is(err, errNoRoom), errors.Is(err, syscall.ENOSPC):
		failed, file.NeedBytes, file.FreeBytes = backupwork.FailedNoSpace, needed, free
	case errors.Is(err, backupfile.ErrDamaged):
		failed = failedDamaged
	default:
		failed = backupwork.FailedInterrupted
	}
	if err != nil {
		s.log.Warn("backup file not opened", slog.String("failed", failed), slog.String("error", err.Error()), slog.String("request_id", file.RequestID))
	}
	if err := s.endOpening(file, backupID, failed); err != nil {
		s.noteBackupFailure("incoming", err)
	}
}

// endOpening keeps how the opening ended. A file that is open is not needed any
// more. The caller holds incoming.mu.
func (s *Server) endOpening(file *incomingFile, backupID, failed string) error {
	outcome, meta := "success", map[string]any{}
	if backupID != "" {
		meta["backup"] = backupID
	}
	if failed != "" {
		outcome, meta["failed"] = "failure", failed
	}
	err := s.audit.Record(file.Actor, auditBackupOpen, file.Name, outcome, file.RequestID, file.ClientIP, meta)
	if failed == "" {
		return errors.Join(err, s.forgetIncoming(file))
	}
	file.Opening, file.Failed, file.At = false, failed, time.Now().UTC()
	return errors.Join(err, s.saveIncoming(file))
}

var (
	errNoRoom  = errors.New("not enough room for what is in the file")
	errDiffers = errors.New("the backup with this ID holds something else here")
)

func (s *Server) unlockIncoming(ctx context.Context, file *incomingFile, password string) (backupID string, needed, free int64, err error) {
	locked, err := securefile.OpenRegular(s.incomingPath(file.ID, endingFile), os.O_RDONLY, 0)
	if err != nil {
		return "", 0, 0, err
	}
	defer locked.Close()
	reader, err := backupfile.Open(locked, file.Bytes, password)
	if err != nil {
		return "", 0, 0, err
	}
	b, contents := s.backups, reader.Contents()
	var total int64
	for _, f := range contents.Files {
		total += f.Bytes // backupfile has checked that they fit into the file
	}
	if err := securefile.EnsureRealDir(b.host.opened, 0o700); err != nil {
		return "", 0, 0, err
	}
	needed = total + diskReserve
	if room := b.host.free(b.host.opened); room != nil && *room < needed {
		return "", needed, *room, errNoRoom
	}
	opened, err := securefile.OpenDir(b.host.opened)
	if err != nil {
		return "", 0, 0, err
	}
	defer opened.Close()
	half := halfOpened + file.ID
	defer func() {
		if err != nil {
			err = errors.Join(err, opened.RemoveAll(half))
		}
	}()
	if err := errors.Join(opened.RemoveAll(half), opened.Mkdir(half, 0o700)); err != nil {
		return "", 0, 0, err
	}
	folder, err := securefile.OpenDirIn(opened, half)
	if err != nil {
		return "", 0, 0, err
	}
	// It can take long, and the databases grow meanwhile.
	extracting, stop := context.WithCancelCause(ctx)
	defer stop(nil)
	looked := int64(0)
	err = reader.Extract(extracting, folder, func(done int64) {
		b.incoming.done.Store(done)
		if done-looked < roomEvery {
			return
		}
		looked = done
		if room := b.host.free(b.host.opened); room != nil && *room < diskReserve {
			free = *room + done
			stop(errNoRoom)
		}
	})
	if err != nil && errors.Is(context.Cause(extracting), errNoRoom) {
		err = errNoRoom
	}
	if errors.Is(err, syscall.ENOSPC) {
		free = b.incoming.done.Load()
	}
	if err = errors.Join(err, folder.Close()); err != nil {
		return "", needed, free, err
	}
	// What the list could not show is of no use to a restore either.
	if _, err := readOpenedBackup(filepath.Join(b.host.opened, half), contents.Backup); err != nil {
		return "", 0, 0, fmt.Errorf("%w: %w", backupfile.ErrDamaged, err)
	}
	if s.differsFromOpened(contents) {
		return "", 0, 0, errDiffers
	}
	wrong := s.compareHere(ctx, contents)
	if err := ctx.Err(); err != nil {
		return "", 0, 0, err
	}
	switch {
	case wrong == nil:
		// It never left this server. The one that is there does not end after a week.
		return contents.Backup, 0, 0, opened.RemoveAll(half)
	case errors.Is(wrong, errDiffers):
		return "", 0, 0, wrong
	case !errors.Is(wrong, fs.ErrNotExist):
		s.log.Warn("the one from the file takes the place of a backup in the list", slog.String("backup", contents.Backup), slog.String("error", wrong.Error()))
	}
	return contents.Backup, 0, 0, s.placeOpened(ctx, opened, half, contents.Backup)
}

// ofBackup returns the files that every download of the same backup holds. The others
// are made for each.
func ofBackup(contents backupwork.Contents) []backupwork.File {
	return slices.DeleteFunc(slices.Clone(contents.Files), func(f backupwork.File) bool {
		return f.Name == backupwork.VaultKeyName || f.Name == backupwork.ReadmeName
	})
}

// compareHere compares the file with the backup of this server that has the same ID. The
// ID stands in every download and proves nothing, but what is recorded here does: a
// file that says something else is errDiffers and takes no place, whatever state that
// backup is in. nil means that it is here with every byte. Any other error says what is
// missing or damaged here, so that the file helps.
func (s *Server) compareHere(ctx context.Context, contents backupwork.Contents) error {
	dir := filepath.Join(s.cfg.BackupCatalogDir, setsFolder, contents.Backup)
	folder, err := securefile.OpenDir(dir) // ParseManifest would make it
	var manifest backup.Manifest
	if err == nil {
		_ = folder.Close()
		manifest, err = backup.ParseManifest(dir, setManifest)
	}
	if err != nil {
		if run, _, _ := readCareFile[backupwork.BackupRun](s.backups.host.backupRun, maxRunFile); run != nil && run.Backup == contents.Backup && run.EndedAt == nil {
			return errDiffers // it still belongs to root, and nobody can have a file of it
		}
		return err
	}
	recorded := map[string]string{}
	for _, artifact := range manifest.Artifacts {
		recorded[artifact.Path] = artifact.SHA256
	}
	// The manifest does not name the inventory.
	_, _, lost := readInventoryIn(dir)
	files := ofBackup(contents)
	for _, f := range files {
		if f.Name == backupwork.InventoryName {
			if lost != nil {
				continue
			}
			if recorded[f.Name], err = sumOf(ctx, filepath.Join(dir, f.Name)); err != nil {
				return fmt.Errorf("%s: %w", f.Name, err)
			}
		}
		if recorded[f.Name] != f.SHA256 {
			return fmt.Errorf("%s: %w", f.Name, errDiffers)
		}
	}
	if lost != nil {
		return fmt.Errorf("%s: %v", backupwork.InventoryName, lost) // also when it is not there
	}
	for _, f := range files {
		sum, err := sumOf(ctx, filepath.Join(dir, f.Name))
		if err != nil {
			return fmt.Errorf("%s: %w", f.Name, err)
		}
		if sum != f.SHA256 {
			return fmt.Errorf("%s is damaged", f.Name)
		}
	}
	return nil
}

// differsFromOpened is the same rule for one that came from a file before. When both are
// the same, the new one takes its place, and the week begins again.
func (s *Server) differsFromOpened(contents backupwork.Contents) bool {
	file, err := securefile.OpenRegular(filepath.Join(s.backups.host.opened, contents.Backup, backupwork.ContentsName), os.O_RDONLY, 0)
	if err != nil {
		return false
	}
	defer file.Close()
	before, err := backupwork.ReadContents(file)
	if err != nil {
		return false
	}
	byName := func(a, b backupwork.File) int { return strings.Compare(a.Name, b.Name) }
	return !slices.Equal(slices.SortedFunc(slices.Values(ofBackup(*before)), byName), slices.SortedFunc(slices.Values(ofBackup(contents)), byName))
}

func sumOf(ctx context.Context, path string) (string, error) {
	file, err := securefile.OpenRegular(path, os.O_RDONLY, 0)
	if err != nil {
		return "", errors.New("it cannot be opened")
	}
	defer file.Close()
	sum, buffer := sha256.New(), make([]byte, 1<<20)
	for ctx.Err() == nil {
		n, err := file.Read(buffer)
		sum.Write(buffer[:n])
		if err == io.EOF {
			return hex.EncodeToString(sum.Sum(nil)), nil
		}
		if err != nil {
			return "", err
		}
	}
	return "", ctx.Err()
}

// placeOpened puts what was unlocked in the place of an older one with the same ID.
// It waits while a restore reads that one.
func (s *Server) placeOpened(ctx context.Context, opened *os.Root, half, id string) error {
	b := s.backups
	for {
		if placed, err := s.tryToPlace(opened, half, id); placed || err != nil {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(b.times.poll):
		}
	}
}

func (s *Server) tryToPlace(opened *os.Root, half, id string) (placed bool, err error) {
	s.backups.mu.Lock() // no restore begins meanwhile
	defer s.backups.mu.Unlock()
	_, restore, err := s.settleJobs(time.Now())
	if err != nil || restore.reads(id) {
		return false, err
	}
	if err := opened.RemoveAll(id); err != nil {
		return false, err
	}
	return true, opened.Rename(half, id)
}

// stopIncoming ends the opening of a file, because the service ends, and waits until
// what it made is removed.
func (s *Server) stopIncoming() {
	in := &s.backups.incoming
	in.mu.Lock()
	stop, over := in.stop, in.over
	in.mu.Unlock()
	if stop != nil {
		stop()
		<-over
	}
}

// cleanBackupFiles removes what is too old or was left behind. WatchBackups calls
// it, and never while a restore may use an opened backup.
func (s *Server) cleanBackupFiles(now time.Time) {
	in := &s.backups.incoming
	in.mu.Lock()
	defer in.mu.Unlock()
	file, err := s.currentIncoming()
	if err != nil {
		s.noteBackupFailure("clean", err)
		return
	}
	if file != nil && !file.Opening && now.Sub(s.lastTouched(file)) > backupwork.IncomingLife {
		if err := s.forgetIncoming(file); err != nil {
			s.noteBackupFailure("clean", err)
		}
		file = nil
	}
	if entries, err := os.ReadDir(s.backups.host.incoming); err == nil {
		for _, entry := range entries {
			if file != nil && strings.HasPrefix(entry.Name(), file.ID+".") {
				continue
			}
			if err := os.RemoveAll(filepath.Join(s.backups.host.incoming, entry.Name())); err != nil {
				s.noteBackupFailure("clean", err)
			}
		}
	}
	opened, err := securefile.OpenDir(s.backups.host.opened)
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			s.noteBackupFailure("clean", err)
		}
		return
	}
	defer opened.Close()
	entries, err := fs.ReadDir(opened.FS(), ".")
	if err != nil {
		s.noteBackupFailure("clean", err)
		return
	}
	for _, entry := range entries {
		name := entry.Name()
		half := strings.HasPrefix(name, halfOpened)
		if half && file != nil && file.Opening && name == halfOpened+file.ID {
			continue
		}
		since, err := opened.Lstat(filepath.Join(name, backupwork.ContentsName))
		if err != nil {
			since, err = opened.Lstat(name)
		}
		if err != nil || !half && now.Sub(since.ModTime()) <= backupwork.OpenedLife {
			continue
		}
		if err := opened.RemoveAll(name); err != nil {
			s.noteBackupFailure("clean", err)
		}
	}
}

// lastTouched is when something was done with the file last.
func (s *Server) lastTouched(file *incomingFile) time.Time {
	last := file.At
	for _, ending := range []string{endingPart, endingFile} {
		if info, err := os.Lstat(s.incomingPath(file.ID, ending)); err == nil && info.ModTime().After(last) {
			last = info.ModTime()
		}
	}
	return last
}
