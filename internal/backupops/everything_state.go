package backupops

import (
	"bufio"
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/SSujitX/redgres/internal/audit"
	"github.com/SSujitX/redgres/internal/auth"
	"github.com/SSujitX/redgres/internal/backupwork"
	"github.com/SSujitX/redgres/internal/database"
	"github.com/SSujitX/redgres/migrations"
	_ "modernc.org/sqlite"
)

const (
	stateName = "redgres.sqlite" // in a backup

	stateTimeout  = 15 * time.Minute
	maxState      = 512 << 20
	maxStateWork  = 64 << 10
	maxStateSaid  = 64 << 10
	maxOldEvents  = 64 << 20 // of text, in memory
	maxEventField = 1024

	restoreEvent = "backup.restore.everything"
)

// stateWork is what a restore of everything has to do in the databases of the console,
// that of the old server and that of this one. Root opens neither. The old one is
// foreign input for a large parser, and beside the present one the console could put
// files for SQLite to follow. So a child with the rights of the console does it. The
// old database, when there is one to look at, comes behind this on its standard input.
type stateWork struct {
	Path string `json:"path"` // of the database of this server
	Old  bool   `json:"old"`

	// Event brings the log of the old server and then writes this event, once.
	Event *stateEvent `json:"event,omitempty"`
	// Owner is the account to make.
	Owner    *backupwork.Owner `json:"owner,omitempty"`
	Replaces string            `json:"replaces,omitempty"`
	ID       string            `json:"id,omitempty"` // of the order, for both
}

type stateEvent struct {
	Host string         `json:"host"`
	Meta map[string]any `json:"meta"`
}

// stateSaid is the answer.
type stateSaid struct {
	Newer bool `json:"newer,omitempty"` // the old one is from a newer Redgres
	// OldOwner is nil when there is none that this server could use.
	OldOwner *backupwork.Owner `json:"old_owner,omitempty"`
	Owner    string            `json:"owner,omitempty"` // the name of the present one
	Same     bool              `json:"same,omitempty"`  // it is the old one, name and password
	// Other says that an account is here that must not be replaced.
	Other bool `json:"other,omitempty"`
	// NoLog says that the log of the old one was asked for and cannot be read.
	NoLog bool `json:"no_log,omitempty"`
}

// RunState is `redgres backup state`. Only a restore of everything starts it.
func RunState(in io.Reader, out io.Writer) error {
	if os.Geteuid() == 0 {
		return errors.New("backup state does not run as root; a restore starts it as the account of the console")
	}
	ctx, cancel := context.WithTimeout(context.Background(), stateTimeout)
	defer cancel()
	from := bufio.NewReader(io.LimitReader(in, maxStateWork+maxState))
	line, err := from.ReadBytes('\n')
	var work stateWork
	if err != nil || len(line) > maxStateWork || json.Unmarshal(line, &work) != nil {
		return errors.New("backup state is only started by a restore")
	}
	var said stateSaid
	var events []audit.Event
	if work.Old {
		if err := readOldState(ctx, from, work.Event != nil, &said, &events); err != nil {
			return err
		}
	}
	if err := work.here(events, &said); err != nil {
		return err
	}
	return json.NewEncoder(out).Encode(said)
}

// readOldState reads what may come along. A database that is broken has no account and
// no log, and that is no reason to leave out everything else.
func readOldState(ctx context.Context, from io.Reader, log bool, said *stateSaid, events *[]audit.Event) error {
	file, err := os.CreateTemp("", "redgres-state-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	_, err = io.Copy(file, from)
	if err = errors.Join(err, file.Close()); err != nil {
		return err
	}
	db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(file.Name())+"?mode=ro&immutable=1&_pragma=trusted_schema(0)&_pragma=query_only(1)&_pragma=cell_size_check(1)")
	if err != nil {
		return err
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	newest, err := database.Newest(migrations.FS)
	if err != nil {
		return err
	}
	var version int
	said.NoLog = log // until it was read
	if !plainTable(ctx, db, "schema_migrations") || db.QueryRowContext(ctx, `SELECT max(version) FROM schema_migrations`).Scan(&version) != nil {
		return nil
	}
	// SQLite has it open. Whatever ends this program, the copy is gone.
	_ = os.Remove(file.Name())
	if said.Newer = version > newest; said.Newer {
		return nil
	}
	if owner := oldOwner(ctx, db); owner != nil {
		said.OldOwner = owner
	}
	if log {
		var read bool
		*events, read = oldEvents(ctx, db)
		said.NoLog = !read
	}
	return ctx.Err()
}

// plainTable reports whether name is a table that holds rows. A foreign file can have a
// view or a virtual table there, or columns that are calculated, and then a question
// would run what it says.
func plainTable(ctx context.Context, db *sql.DB, name string) bool {
	var plain bool
	err := db.QueryRowContext(ctx, `SELECT (SELECT count(*) = 1 AND min(type = 'table' AND rootpage > 0) FROM sqlite_schema WHERE name = ?1 COLLATE NOCASE)
		AND NOT EXISTS (SELECT 1 FROM pragma_table_xinfo(?1) WHERE hidden <> 0)`, name).Scan(&plain)
	return err == nil && plain
}

func oldOwner(ctx context.Context, db *sql.DB) *backupwork.Owner {
	var owner backupwork.Owner
	var accounts int
	if !plainTable(ctx, db, "owners") || db.QueryRowContext(ctx, `SELECT count(*), max(substr(username, 1, 300)), max(CAST(substr(password_hash, 1, 1000) AS TEXT)) FROM (SELECT * FROM owners LIMIT 2)`).
		Scan(&accounts, &owner.Name, &owner.Hash) != nil || accounts != 1 {
		return nil
	}
	if !usable(owner) {
		return nil
	}
	return &owner
}

func usable(owner backupwork.Owner) bool {
	return owner.Name == auth.NormalizeUsername(owner.Name) && auth.ValidateUsername(owner.Name) == nil && auth.UsableHash(owner.Hash)
}

var (
	eventAction  = regexp.MustCompile(`^[a-z][a-z_.]{0,63}$`)
	eventOutcome = regexp.MustCompile(`^[a-z][a-z_]{0,31}$`)
)

// oldEvents reads the log, the newest first, for as long as it can be read. read is false
// when nothing of it can.
func oldEvents(ctx context.Context, db *sql.DB) (events []audit.Event, read bool) {
	if !plainTable(ctx, db, "audit_events") {
		return nil, false
	}
	rows, err := db.QueryContext(ctx, `SELECT COALESCE(actor, ''), action, COALESCE(target, ''), outcome, request_id, COALESCE(client_ip, ''), COALESCE(metadata, ''), created_at
		FROM audit_events WHERE octet_length(concat(actor, action, target, outcome, request_id, client_ip, metadata, created_at)) <= ? ORDER BY id DESC LIMIT ?`, 32<<10, audit.RetentionRows)
	if err != nil {
		return nil, false
	}
	defer rows.Close()
	for size := 0; rows.Next() && size < maxOldEvents; {
		var e audit.Event
		var metadata, at string
		if rows.Scan(&e.Actor, &e.Action, &e.Target, &e.Outcome, &e.RequestID, &e.ClientIP, &metadata, &at) != nil {
			continue
		}
		size += len(e.Actor) + len(e.Target) + len(e.RequestID) + len(e.ClientIP) + len(metadata)
		if e.CreatedAt, err = time.Parse(time.RFC3339Nano, at); err != nil || !backupwork.ValidTime(e.CreatedAt) || !eventAction.MatchString(e.Action) || !eventOutcome.MatchString(e.Outcome) {
			continue
		}
		for _, field := range []*string{&e.Actor, &e.Target, &e.RequestID, &e.ClientIP} {
			*field = strings.ToValidUTF8((*field)[:min(len(*field), maxEventField)], "")
		}
		_ = json.Unmarshal([]byte(metadata), &e.Metadata)
		events = append(events, e)
	}
	return events, len(events) > 0 || rows.Err() == nil
}

// here does the part in the database of this server.
func (w *stateWork) here(events []audit.Event, said *stateSaid) error {
	if _, err := os.Stat(w.Path); errors.Is(err, os.ErrNotExist) && w.Event == nil && w.Owner == nil {
		return nil // the console was never started
	}
	db, err := database.Open(w.Path)
	if err != nil {
		return err
	}
	defer db.Close()
	if w.Event != nil {
		if err := w.record(db, events); err != nil {
			return fmt.Errorf("bring the log: %w", err)
		}
	}
	if w.Owner != nil {
		err := auth.BringOwner(db, auth.RestoredOwner{Username: w.Owner.Name, PasswordHash: w.Owner.Hash, Replaces: w.Replaces, RequestID: w.ID})
		if said.Other = errors.Is(err, auth.ErrOtherOwner); err != nil && !said.Other {
			return fmt.Errorf("bring the account: %w", err)
		}
	}
	var hash string
	err = db.QueryRow(`SELECT username, password_hash FROM owners LIMIT 1`).Scan(&said.Owner, &hash)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	said.Same = said.OldOwner != nil && *said.OldOwner == backupwork.Owner{Name: said.Owner, Hash: hash}
	return err
}

func (w *stateWork) record(db *sql.DB, events []audit.Event) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	// The new event comes first: it takes the lock, and says whether this was done before.
	var known bool
	if err := audit.RecordTx(tx, "", restoreEvent, w.Event.Host, "success", w.ID, "", w.Event.Meta); err != nil {
		return err
	}
	if err := tx.QueryRow(`SELECT count(*) > 1 FROM audit_events WHERE request_id = ? AND action = ?`, w.ID, restoreEvent).Scan(&known); err != nil || known {
		return err
	}
	// The same backup can come as a whole once more, after the server was emptied. Its log
	// is here then when the newest event of that is: an order alone does not say that it
	// brought the log.
	if len(events) > 0 {
		newest := events[0]
		if err := tx.QueryRow(`SELECT EXISTS (SELECT 1 FROM audit_events WHERE request_id = ? AND action = ? AND outcome = ? AND created_at = ?)`,
			newest.RequestID, newest.Action, newest.Outcome, newest.CreatedAt.UTC().Format(time.RFC3339Nano)).Scan(&known); err != nil {
			return err
		}
	}
	if !known {
		if err := audit.ImportTx(tx, events); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// state has the child do its work.
func (j *restoreJob) state(ctx context.Context, work stateWork, old *os.File) (said stateSaid, err error) {
	ctx, cancel := context.WithTimeout(ctx, stateTimeout)
	defer cancel()
	work.Path, work.Old = j.cfg.SQLitePath, old != nil
	line, err := json.Marshal(work)
	if err != nil {
		return said, err
	}
	stdin := io.Reader(bytes.NewReader(append(line, '\n')))
	if old != nil {
		if _, err := old.Seek(0, io.SeekStart); err != nil {
			return said, err
		}
		stdin = io.MultiReader(stdin, old)
	}
	out := boundedBuffer{most: maxStateSaid}
	if err := (tool{as: j.console, path: j.executable, args: []string{"backup", "state"}, env: []string{"TMPDIR=" + scratchRoot},
		stdin: stdin, stdout: &out, clean: true}).run(ctx); err != nil {
		return said, fmt.Errorf("the control state: %w", err)
	}
	// Whoever made the old one can have taken over the child, so its words are foreign too.
	if err := json.Unmarshal(out.Bytes(), &said); err != nil || said.OldOwner != nil && !usable(*said.OldOwner) {
		return stateSaid{}, errors.Join(errors.New("the control state: the answer is not one"), err)
	}
	return said, nil
}

// boundedBuffer refuses more than an honest program writes.
type boundedBuffer struct {
	bytes.Buffer
	most int
}

func (b *boundedBuffer) Write(p []byte) (int, error) {
	if b.Len()+len(p) > b.most {
		return 0, errors.New("too much output")
	}
	return b.Buffer.Write(p)
}
