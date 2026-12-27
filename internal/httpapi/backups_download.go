package httpapi

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/SSujitX/redgres/internal/audit"
	"github.com/SSujitX/redgres/internal/auth"
	"github.com/SSujitX/redgres/internal/backupfile"
	"github.com/SSujitX/redgres/internal/backupwork"
	"github.com/SSujitX/redgres/internal/postgresadmin"
	"github.com/SSujitX/redgres/internal/securefile"
)

// A backup leaves the server as one file, locked with a password that the owner
// chooses for it (ADR-025). The file is made while it is sent.

const (
	ticketLife    = time.Minute
	downloadPiece = 64 << 10
	// slotWait is how long a download waits for the one before it to let go.
	slotWait = 5 * time.Second
	// ownerLook is how often a download looks whether the owner has another password.
	ownerLook = 10 * time.Second

	filePasswordMessage = "The password for the file needs 15 to 128 letters, digits and signs of an English keyboard, without a space at either end"
	backupNotEncrypted  = "Others can read along on this address. Open the console over HTTPS, or through an SSH tunnel, for this."
	backupNoFile        = "This backup cannot be downloaded"
	backupUnreadable    = "The files of this backup cannot be read"
	downloadGone        = "This download is over. Start it again on the page Backup and restore."
)

// downloads is the one download that may be asked for or under way.
type downloads struct {
	mu     sync.Mutex
	ready  *download          // waits for its ticket
	cancel context.CancelFunc // ends the one that is being sent
	slot   chan struct{}      // held while one is sent
	// wait is what each piece may take, so that a slow line gets the whole file and
	// one that stands still ends.
	wait time.Duration
	look time.Duration // ownerLook
}

// download is a file that can be fetched once. What locks it stands in send alone,
// so nothing that could be printed holds the password.
type download struct {
	ticket  [sha256.Size]byte
	session []byte     // hash of its token
	owner   auth.Owner // as it was when the password was right
	expiry  *time.Timer

	name   string
	size   int64
	backup *storedBackup
	send   func(ctx context.Context, w io.Writer) error
	close  func()
}

// offer keeps a download for whoever has the ticket. The one before it ends, also
// while it is sent.
func (d *downloads) offer(one *download) (ticket string) {
	ticket = newBackupID() + newBackupID()
	one.ticket = sha256.Sum256([]byte(ticket))
	d.stop()
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.ready != nil { // another request was as quick
		d.ready.close()
	}
	d.ready = one
	one.expiry = time.AfterFunc(ticketLife, func() {
		d.mu.Lock()
		defer d.mu.Unlock()
		if d.ready == one {
			d.ready = nil
			one.close()
		}
	})
	return ticket
}

// take returns the download of the ticket. It works once, whoever has it: a ticket
// in the wrong session has been seen by somebody else.
func (d *downloads) take(ticket string, session []byte) *download {
	sum := sha256.Sum256([]byte(ticket))
	d.mu.Lock()
	defer d.mu.Unlock()
	one := d.ready
	if one == nil || one.ticket != sum {
		return nil
	}
	d.ready = nil
	one.expiry.Stop()
	if !bytes.Equal(one.session, session) {
		one.close()
		return nil
	}
	return one
}

// begin waits until the download before this one has let go.
func (d *downloads) begin(ctx context.Context) (_ context.Context, end func(), ok bool) {
	timer := time.NewTimer(slotWait)
	defer timer.Stop()
	select {
	case d.slot <- struct{}{}:
	case <-timer.C:
		return nil, nil, false
	case <-ctx.Done():
		return nil, nil, false
	}
	ctx, cancel := context.WithCancel(ctx)
	d.mu.Lock()
	d.cancel = cancel
	d.mu.Unlock()
	return ctx, func() {
		d.mu.Lock()
		d.cancel = nil
		d.mu.Unlock()
		cancel()
		<-d.slot
	}, true
}

// stop ends what is asked for or under way.
func (d *downloads) stop() {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.ready != nil {
		d.ready.expiry.Stop()
		d.ready.close()
		d.ready = nil
	}
	if d.cancel != nil {
		d.cancel()
	}
}

func describedFile(name string, content []byte) backupwork.File {
	sum := sha256.Sum256(content)
	return backupwork.File{Name: name, Bytes: int64(len(content)), SHA256: hex.EncodeToString(sum[:])}
}

// fileContents is what stands at the beginning of the file, with the files that are
// made for it, and the text of README.txt.
func (b *storedBackup) fileContents(inventory backupwork.File, vaultKey *backupwork.File) (backupwork.Contents, []byte) {
	contents := backupwork.Contents{Kind: backupwork.ContentsKind, Version: 1, Backup: b.id, MadeAt: b.madeAt, Tested: b.test,
		Files: append([]backupwork.File{inventory}, b.contents...)}
	if vaultKey != nil {
		contents.Files = append(contents.Files, *vaultKey)
	}
	readme := []byte(backupfile.Readme(contents, b.server, b.without, b.untested))
	contents.Files = append(contents.Files, describedFile(backupwork.ReadmeName, readme))
	return contents, readme
}

// vaultKeySize is -1 when the key cannot be read, and 0 without a vault.
func (s *Server) vaultKeySize() int64 {
	path := strings.TrimSpace(s.cfg.LegacyVaultSecretFile)
	if path == "" {
		return 0
	}
	info, err := os.Stat(path)
	if err != nil {
		return -1
	}
	return info.Size()
}

// downloadSize is the exact size of the file, or nil when there can be none.
func (s *Server) downloadSize(b *storedBackup, vaultKey int64) *int64 {
	if len(b.contents) == 0 || len(b.shut) > 0 || vaultKey < 0 {
		return nil
	}
	// Several pages can ask at once.
	s.backups.sets.mu.Lock()
	defer s.backups.sets.mu.Unlock()
	if b.fileBytes == 0 || b.keyBytes != vaultKey {
		// Another checksum is as long as the right one.
		blank := strings.Repeat("0", 2*sha256.Size)
		var key *backupwork.File
		if vaultKey > 0 {
			key = &backupwork.File{Name: backupwork.VaultKeyName, Bytes: vaultKey, SHA256: blank}
		}
		contents, _ := b.fileContents(backupwork.File{Name: backupwork.InventoryName, Bytes: b.inventoryBytes, SHA256: blank}, key)
		size, err := backupfile.Size(contents)
		if err != nil {
			return nil
		}
		b.fileBytes, b.keyBytes = size, vaultKey
	}
	size := b.fileBytes
	return &size
}

// prepareDownload opens every file of the backup, so that it can be sent to its end
// also when the backup is deleted meanwhile.
func (s *Server) prepareDownload(b *storedBackup, password string) (_ *download, err error) {
	open := map[string]io.ReadSeeker{}
	var files []*os.File
	closeAll := func() {
		for _, file := range files {
			_ = file.Close()
		}
	}
	defer func() {
		if err != nil {
			closeAll()
		}
	}()
	dir := filepath.Join(s.cfg.BackupCatalogDir, setsFolder, b.id)
	inventory, err := openInventory(dir)
	if err != nil {
		return nil, err
	}
	files = append(files, inventory)
	open[backupwork.InventoryName] = inventory
	sum := sha256.New()
	n, err := io.Copy(sum, inventory)
	if err != nil {
		return nil, errors.New("the inventory cannot be read")
	}
	for _, f := range b.contents {
		file, err := securefile.OpenRegular(filepath.Join(dir, f.Name), os.O_RDONLY, 0)
		if err != nil {
			return nil, fmt.Errorf("%s cannot be opened", f.Name)
		}
		files = append(files, file)
		if info, err := file.Stat(); err != nil || info.Size() != f.Bytes {
			return nil, fmt.Errorf("%s has another size than in the manifest", f.Name)
		}
		open[f.Name] = file
	}
	raw, err := postgresadmin.VaultKeyFile(s.cfg)
	if err != nil {
		return nil, err
	}
	var key *backupwork.File
	if len(raw) > 0 {
		one := describedFile(backupwork.VaultKeyName, raw)
		key, open[one.Name] = &one, bytes.NewReader(raw)
	}
	contents, readme := b.fileContents(backupwork.File{Name: backupwork.InventoryName, Bytes: n, SHA256: hex.EncodeToString(sum.Sum(nil))}, key)
	open[backupwork.ReadmeName] = bytes.NewReader(readme)
	size, err := backupfile.Size(contents)
	if err != nil {
		return nil, err
	}
	source := backupfile.Source{Contents: contents, Open: func(name string) (io.ReadCloser, error) {
		file, ok := open[name]
		if !ok {
			return nil, errors.New("it is not in the backup")
		}
		_, err := file.Seek(0, io.SeekStart)
		return io.NopCloser(file), err
	}}
	return &download{name: downloadName(b), size: size, backup: b, close: closeAll,
		send: func(ctx context.Context, w io.Writer) error { return backupfile.Write(ctx, w, password, source) }}, nil
}

var notInName = regexp.MustCompile(`[^a-z0-9-]+`)

// downloadName is redgres-db1-2026-12-25.age. The name of the server is foreign.
func downloadName(b *storedBackup) string {
	server, _, _ := strings.Cut(strings.ToLower(b.server), ".")
	server = strings.Trim(notInName.ReplaceAllString(server, "-"), "-")
	if len(server) > 40 {
		server = strings.Trim(server[:40], "-")
	}
	if server == "" {
		server = "server"
	}
	return "redgres-" + server + "-" + b.madeAt.Format(time.DateOnly) + ".age"
}

// readableByOthers answers the request on an address where the password of the file
// or the file itself could be read on the way. The page does not offer it there,
// but the page is not what decides.
func (s *Server) readableByOthers(w http.ResponseWriter, r *http.Request) bool {
	if s.waySecure(r) {
		return false
	}
	s.writeErrorFields(w, r, http.StatusForbidden, CodeForbidden, backupNotEncrypted, map[string]string{"reason": "not_encrypted"})
	return true
}

func (s *Server) writeFilePasswordInvalid(w http.ResponseWriter, r *http.Request) {
	s.writeErrorFields(w, r, http.StatusBadRequest, CodeValidationError, filePasswordMessage, map[string]string{"file_password": "invalid"})
}

func (s *Server) handleBackupDownload(w http.ResponseWriter, r *http.Request) {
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
	one := findBackup(s.storedBackups(nil, false, time.Now()), chi.URLParam(r, "id"))
	switch {
	case one == nil:
		s.writeError(w, r, http.StatusNotFound, CodeNotFound, backupGone)
		return
	case len(one.contents) == 0:
		reason := oldBackup
		if one.fromFile() {
			reason = "from_file"
		}
		s.writeErrorFields(w, r, http.StatusConflict, CodeConflict, backupNoFile, map[string]string{"reason": reason})
		return
	case len(one.shut) > 0:
		s.writeError(w, r, http.StatusServiceUnavailable, CodeDependencyUnavailable, backupUnreadable)
		return
	}
	if !s.reauthenticate(w, r, body.OwnerPassword, auditBackupDownload, one.madeAt.Format(time.RFC3339), map[string]any{"backup": one.id}) {
		return
	}
	owner, err := auth.LookupOwnerByUsername(s.db, sessionFrom(r).Username)
	if err != nil {
		s.writeError(w, r, http.StatusServiceUnavailable, CodeDependencyUnavailable, storageUnavailable)
		return
	}
	file, err := s.prepareDownload(one, body.FilePassword)
	if err != nil {
		s.log.Error("backup not ready for the download", slog.String("backup", one.id), slog.String("error", err.Error()), slog.String("request_id", requestID(r)))
		s.writeError(w, r, http.StatusServiceUnavailable, CodeDependencyUnavailable, backupUnreadable)
		return
	}
	file.session, file.owner = sessionFrom(r).TokenHash, owner
	name, size := file.name, file.size
	ticket := s.backups.download.offer(file)
	s.writeJSON(w, r, http.StatusOK, map[string]any{"ticket": ticket, "name": name, "size_bytes": size, "request_id": requestID(r)})
}

// handleBackupDownloadFile sends the file. Once the first byte is out, an error can
// only be told by breaking the connection: over HTTP/2 a browser takes an answer
// that ends too early but cleanly for the whole file.
func (s *Server) handleBackupDownloadFile(w http.ResponseWriter, r *http.Request) {
	if s.readableByOthers(w, r) {
		return
	}
	file := s.backups.download.take(chi.URLParam(r, "ticket"), sessionFrom(r).TokenHash)
	if file == nil {
		s.writeError(w, r, http.StatusNotFound, CodeNotFound, downloadGone)
		return
	}
	defer file.close()
	ctx, end, ok := s.backups.download.begin(r.Context())
	if !ok {
		s.writeError(w, r, http.StatusConflict, CodeOperationInProgress, "Another download has not ended yet. Try again.")
		return
	}
	defer end()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	go s.endWithPassword(ctx, file.owner, cancel)
	record := func(outcome string, meta map[string]any) error {
		meta["backup"] = file.backup.id
		return s.recordDownload(r, file, outcome, meta)
	}
	if err := record("started", map[string]any{}); err != nil {
		s.writeError(w, r, http.StatusServiceUnavailable, CodeDependencyUnavailable, storageUnavailable)
		return
	}
	out := &downloadWriter{ctx: ctx, w: w, control: http.NewResponseController(w), wait: s.backups.download.wait, file: file}
	// Making the key from the password takes a moment, before the first piece.
	_ = out.control.SetWriteDeadline(time.Now().Add(out.wait))
	// A write that waits for a line that stands still does not see that it is over.
	defer context.AfterFunc(ctx, func() { _ = out.control.SetWriteDeadline(time.Now()) })()
	buffered := bufio.NewWriterSize(out, downloadPiece)
	err := file.send(ctx, buffered)
	if err == nil {
		err = buffered.Flush()
	}
	if err == nil {
		err = ctx.Err()
	}
	if err == nil && out.sent != file.size {
		err = fmt.Errorf("%d bytes instead of %d", out.sent, file.size)
	}
	outcome := "success"
	if err != nil {
		outcome = "failure"
		s.log.Warn("backup download broke off", slog.String("backup", file.backup.id), slog.Int64("sent", out.sent), slog.String("error", err.Error()), slog.String("request_id", requestID(r)))
	}
	if auditErr := record(outcome, map[string]any{"sent": out.sent, "size": file.size}); auditErr != nil {
		s.log.Error("audit", slog.String("action", auditBackupDownload), slog.String("error", auditErr.Error()), slog.String("request_id", requestID(r)))
	}
	if err == nil {
		return
	}
	if out.begun || ctx.Err() != nil {
		panic(http.ErrAbortHandler)
	}
	s.writeError(w, r, http.StatusServiceUnavailable, CodeDependencyUnavailable, backupUnreadable)
}

// endWithPassword ends a download when the owner has got another password, also from
// root in another process: somebody else may have asked for the file. That the session
// has ended by itself says nothing: a big file can take longer than one lasts.
func (s *Server) endWithPassword(ctx context.Context, asked auth.Owner, end func()) {
	look := time.NewTicker(s.backups.download.look)
	defer look.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-look.C:
		}
		owner, err := auth.LookupOwnerByUsername(s.db, asked.Username)
		if errors.Is(err, sql.ErrNoRows) || err == nil && owner.PasswordHash != asked.PasswordHash {
			end()
			return
		}
	}
}

// recordDownload writes the event, and with it that a file was sent completely:
// that is what lets the owner delete a database (ADR-011).
func (s *Server) recordDownload(r *http.Request, file *download, outcome string, meta map[string]any) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if outcome == "success" {
		now := time.Now()
		// These open nothing any more, and the page shows the newest.
		if _, err := tx.Exec(`DELETE FROM backup_downloads WHERE finished_at < ?`, now.Add(-backupwork.DeletedLife).Unix()); err != nil {
			return err
		}
		if _, err := tx.Exec(`INSERT OR REPLACE INTO backup_downloads (backup, finished_at) VALUES (?, ?)`, file.backup.id, now.Unix()); err != nil {
			return err
		}
	}
	if err := audit.RecordTx(tx, sessionFrom(r).Username, auditBackupDownload, file.backup.madeAt.Format(time.RFC3339), outcome, requestID(r), requestClientIP(r), meta); err != nil {
		return err
	}
	return tx.Commit()
}

// downloadWriter sends in pieces, each with its own deadline, so that neither the
// size of the file nor a slow line is cut off by the limit for ordinary answers.
type downloadWriter struct {
	ctx     context.Context
	w       http.ResponseWriter
	control *http.ResponseController
	wait    time.Duration
	file    *download
	begun   bool
	sent    int64
}

func (d *downloadWriter) Write(p []byte) (done int, err error) {
	for len(p) > 0 {
		// Recorders in tests have no deadline.
		_ = d.control.SetWriteDeadline(time.Now().Add(d.wait))
		// Looked at after the deadline was set: whoever ends the download sets a
		// shorter one.
		if err := d.ctx.Err(); err != nil {
			return done, err
		}
		if !d.begun {
			d.begun = true
			head := d.w.Header()
			head.Set("Content-Type", "application/octet-stream")
			head.Set("Content-Disposition", `attachment; filename="`+d.file.name+`"`)
			head.Set("Content-Length", strconv.FormatInt(d.file.size, 10))
			// A proxy that packs the file would take its size away.
			head.Set("Cache-Control", "no-store, max-age=0, no-transform")
		}
		n, err := d.w.Write(p[:min(len(p), downloadPiece)])
		done, d.sent = done+n, d.sent+int64(n)
		if err == nil {
			err = d.control.Flush()
		}
		if err != nil {
			return done, err
		}
		p = p[n:]
	}
	return done, nil
}
