package backupops

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/SSujitX/redgres/internal/audit"
	"github.com/SSujitX/redgres/internal/auth"
	"github.com/SSujitX/redgres/internal/backupwork"
	"github.com/SSujitX/redgres/internal/database"
	"github.com/SSujitX/redgres/internal/securefile"
	"github.com/SSujitX/redgres/migrations"
)

const statePassword = "the password of before"

// controlState makes a database of the console with an account, or without one.
func controlState(t *testing.T, owner string) (path string, db *sql.DB) {
	t.Helper()
	path = filepath.Join(t.TempDir(), "state", "redgres.db")
	db, err := database.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := database.Migrate(db, migrations.FS); err != nil {
		t.Fatal(err)
	}
	if owner != "" {
		if _, err := auth.StoreOwner(db, owner, cheapHash(t), false); err != nil {
			t.Fatal(err)
		}
	}
	return path, db
}

func cheapHash(t *testing.T) string {
	t.Helper()
	hash, err := auth.HashWithParams(statePassword, auth.Params{Memory: 64, Time: 1, Parallelism: 1, SaltLen: 16, KeyLen: 32})
	if err != nil {
		t.Fatal(err)
	}
	return hash
}

func must(t *testing.T, db *sql.DB, statements ...string) {
	t.Helper()
	for _, statement := range statements {
		if _, err := db.Exec(statement); err != nil {
			t.Fatalf("%s: %v", statement, err)
		}
	}
}

// savedState is the file as a backup has it.
func savedState(t *testing.T, db *sql.DB) []byte {
	t.Helper()
	path := filepath.Join(t.TempDir(), "saved.db")
	must(t, db, `VACUUM INTO '`+filepath.ToSlash(path)+`'`)
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func readState(t *testing.T, raw []byte) (said stateSaid, events []audit.Event) {
	t.Helper()
	temp := t.TempDir()
	t.Setenv("TMPDIR", temp)
	t.Setenv("TMP", temp)
	if err := readOldState(t.Context(), bytes.NewReader(raw), true, &said, &events); err != nil {
		t.Fatal(err)
	}
	if left, _ := filepath.Glob(filepath.Join(temp, "*")); len(left) > 0 {
		t.Errorf("left behind: %v", left)
	}
	return said, events
}

func TestTheOldControlStateGivesItsAccountAndItsLog(t *testing.T) {
	_, db := controlState(t, "alice")
	store := audit.Store{DB: db}
	if err := store.Record("alice", "owner.login", "alice", "success", "r1", "203.0.113.7", map[string]any{"username": "alice"}); err != nil {
		t.Fatal(err)
	}
	must(t, db,
		`INSERT INTO audit_events (actor, action, target, outcome, request_id, metadata, created_at) VALUES ('x', 'DROP TABLE', '', 'success', 'r2', '{}', '2026-01-01T00:00:00Z')`,
		`INSERT INTO audit_events (actor, action, target, outcome, request_id, metadata, created_at) VALUES ('x', 'owner.login', '', 'success', 'r3', '{}', 'soon')`,
		`INSERT INTO audit_events (actor, action, target, outcome, request_id, metadata, created_at) VALUES ('x', 'owner.login', '`+strings.Repeat("a", 5000)+`', 'success', 'r4', '{"password":"p"}', '2026-01-01T00:00:00Z')`,
		`INSERT INTO audit_events (actor, action, target, outcome, request_id, metadata, created_at) VALUES ('x', 'owner.login', '`+strings.Repeat("a", 50000)+`', 'success', 'r5', '{}', '2026-01-01T00:00:00Z')`)
	said, events := readState(t, savedState(t, db))
	if said.Newer || said.NoLog || said.OldOwner == nil || said.OldOwner.Name != "alice" || auth.Verify(said.OldOwner.Hash, statePassword) != nil {
		t.Fatalf("it says %+v", said)
	}
	var got []string
	for _, e := range events {
		got = append(got, fmt.Sprintf("%s %d", e.RequestID[:min(2, len(e.RequestID))], len(e.Target)))
	}
	// The newest first, and the event of the account itself last.
	if len(got) != 3 || got[0] != "r4 1024" || got[1] != "r1 5" {
		t.Errorf("events: %q", got)
	}
}

func TestAnOldControlStateMayBeOlderButNotNewer(t *testing.T) {
	_, db := controlState(t, "alice")
	must(t, db, `DROP TABLE domain_oauth_pending`, `DELETE FROM schema_migrations WHERE version = 4`)
	if said, _ := readState(t, savedState(t, db)); said.Newer || said.OldOwner == nil {
		t.Errorf("an older one: %+v", said)
	}
	must(t, db, `INSERT INTO schema_migrations (version, name, checksum, applied_at) VALUES (900, 'later', 'x', 'x')`)
	if said, events := readState(t, savedState(t, db)); !said.Newer || said.OldOwner != nil || events != nil {
		t.Errorf("a newer one: %+v", said)
	}
}

func TestAHostileControlStateGivesNothing(t *testing.T) {
	hash := cheapHash(t)
	for name, change := range map[string][]string{
		"two accounts":       {`INSERT INTO owners (username, password_hash, created_at) VALUES ('other', 'x', 'x')`},
		"no account":         {`DELETE FROM owners`},
		"another writing":    {`UPDATE owners SET username = 'Sujit'`},
		"a name with a line": {"UPDATE owners SET username = 'a\nb'"},
		"no hash":            {`UPDATE owners SET password_hash = 'secret'`},
		"a hash that takes all memory": {`UPDATE owners SET password_hash = '` +
			strings.Replace(hash, "m=64,", "m=4194304,", 1) + `'`},
		"a view": {`ALTER TABLE owners RENAME TO real_owners`, `CREATE VIEW owners AS WITH RECURSIVE r(n) AS (SELECT 1 UNION ALL SELECT n + 1 FROM r) SELECT max(n) AS id, 'alice' AS username, '` + hash + `' AS password_hash, '' AS created_at FROM r`},
		"a calculated column": {`ALTER TABLE owners RENAME TO real_owners`,
			`CREATE TABLE owners (id INTEGER PRIMARY KEY, password_hash TEXT, created_at TEXT, username TEXT GENERATED ALWAYS AS (hex(zeroblob(100000000))))`,
			`INSERT INTO owners (password_hash) VALUES ('` + hash + `')`},
	} {
		t.Run(name, func(t *testing.T) {
			_, db := controlState(t, "alice")
			must(t, db, append([]string{`PRAGMA foreign_keys = OFF`}, change...)...)
			began := time.Now()
			if said, _ := readState(t, savedState(t, db)); said.OldOwner != nil {
				t.Errorf("it gives %+v", said.OldOwner)
			}
			if took := time.Since(began); took > 20*time.Second {
				t.Errorf("it took %v", took)
			}
		})
	}
	for name, change := range map[string]string{
		"a view":         `CREATE VIEW audit_events AS SELECT * FROM real_events`,
		"no log":         ``,
		"another table":  `CREATE TABLE audit_events (id INTEGER PRIMARY KEY)`,
		"without a word": `CREATE TABLE audit_events AS SELECT * FROM real_events WHERE false`,
	} {
		_, db := controlState(t, "alice")
		must(t, db, `ALTER TABLE audit_events RENAME TO real_events`)
		if change != "" {
			must(t, db, change)
		}
		if said, events := readState(t, savedState(t, db)); said.NoLog != (name != "without a word") || events != nil || said.OldOwner == nil {
			t.Errorf("the log is %s: %+v, %d events", name, said, len(events))
		}
	}
	_, db := controlState(t, "alice")
	good := savedState(t, db)
	for at := 0; at < len(good); at += 4096 {
		broken := bytes.Clone(good)
		for i := at; i < min(at+4096, len(broken)); i++ {
			broken[i] = 0xa5
		}
		readState(t, broken)
		readState(t, good[:at])
	}
}

func TestTheLogOfBeforeStandsBeforeThatOfThisServer(t *testing.T) {
	path, db := controlState(t, "new")
	store := audit.Store{DB: db}
	old := []audit.Event{
		{Action: "owner.login", Outcome: "success", RequestID: "second", CreatedAt: longAgo.Add(time.Hour), Metadata: map[string]any{"username": "alice"}},
		{Action: "owner.create", Outcome: "success", RequestID: "first", CreatedAt: longAgo, Metadata: map[string]any{"password": "p"}},
	}
	work := stateWork{Path: path, ID: strings.Repeat("a", 32), Event: &stateEvent{Host: "old.example", Meta: map[string]any{"databases": 2, "failed": 0}}}
	const log = "backup.restore.everything old.example, owner.create new, owner.login , owner.create "
	for _, tc := range []struct{ id, want string }{
		{"a", log},
		{"a", log}, // the same order once more does nothing
		// The server was emptied, and another order brought the same backup.
		{"b", "backup.restore.everything old.example, " + log},
	} {
		work.ID = strings.Repeat(tc.id, 32)
		if err := work.here(old, &stateSaid{}); err != nil {
			t.Fatal(err)
		}
		page, err := store.List(context.Background(), 0, 50)
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, e := range page.Events {
			got = append(got, e.Action+" "+e.Target)
		}
		if strings.Join(got, ", ") != tc.want {
			t.Fatalf("the log is %q", strings.Join(got, ", "))
		}
	}
	var metadata string
	if err := db.QueryRow(`SELECT group_concat(metadata, ' ') FROM audit_events WHERE request_id IN ('first', 'second')`).Scan(&metadata); err != nil || metadata != `{} {"username":"alice"}` {
		t.Errorf("metadata: %s, %v", metadata, err)
	}
}

// The first restore ended without the log, so an order for the same backup says nothing.
func TestALogThatDidNotComeTheFirstTimeComesTheSecond(t *testing.T) {
	path, db := controlState(t, "")
	old := []audit.Event{{Action: "owner.login", Outcome: "success", RequestID: "old", CreatedAt: longAgo}}
	for i, events := range [][]audit.Event{nil, old} {
		work := stateWork{Path: path, ID: strings.Repeat(string(rune('a'+i)), 32), Event: &stateEvent{Meta: map[string]any{"backup": strings.Repeat("c", 32)}}}
		if err := work.here(events, &stateSaid{}); err != nil {
			t.Fatal(err)
		}
	}
	var came int
	if err := db.QueryRow(`SELECT count(*) FROM audit_events WHERE request_id = 'old'`).Scan(&came); err != nil || came != 1 {
		t.Errorf("the log came %d times, %v", came, err)
	}
}

var longAgo = time.Date(2026, 12, 20, 2, 41, 0, 0, time.UTC)

func TestTheAccountOfBeforeTakesOnlyThePlaceThatRootNamed(t *testing.T) {
	path, db := controlState(t, "")
	hash := cheapHash(t)
	id := strings.Repeat("a", 32)
	bring := func(id, name, replaces string) stateSaid {
		t.Helper()
		var said stateSaid
		work := stateWork{Path: path, ID: id, Owner: &backupwork.Owner{Name: name, Hash: hash}, Replaces: replaces}
		if err := work.here(nil, &said); err != nil {
			t.Fatal(err)
		}
		return said
	}
	link := func() (left int) {
		t.Helper()
		if err := db.QueryRow(`SELECT (SELECT count(*) FROM setup_link) + (SELECT count(*) FROM sessions)`).Scan(&left); err != nil {
			t.Fatal(err)
		}
		return left
	}
	if err := auth.EnsureSetupLink(db); err != nil {
		t.Fatal(err)
	}
	if err := auth.StoreSetupLink(db, auth.HashToken("x"), time.Now()); err != nil {
		t.Fatal(err)
	}
	if said := bring(id, "alice", ""); said.Owner != "alice" || said.Other || link() != 0 {
		t.Fatalf("an empty server: %+v, %d ways in", said, link())
	}
	owner, err := auth.GetOwner(db)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := auth.CreateSession(db, owner.ID, time.Hour, time.Hour, time.Now()); err != nil {
		t.Fatal(err)
	}
	// The job was cut off before it wrote down that this is done.
	if said := bring(id, "alice", ""); said.Other || link() != 1 {
		t.Fatalf("again: %+v, the owner is signed out", said)
	}
	other := strings.Repeat("b", 32)
	if said := bring(other, "older", ""); !said.Other || said.Owner != "alice" || link() != 1 {
		t.Fatalf("nobody agreed: %+v", said)
	}
	if said := bring(other, "older", "alice"); said.Other || said.Owner != "older" || link() != 0 {
		t.Fatalf("root agreed: %+v, %d ways in", said, link())
	}
}

// The name alone does not say that the password of the old server fits.
func TestTheAccountIsTheOldOneWithItsNameAndItsPassword(t *testing.T) {
	path, db := controlState(t, "alice")
	owner, err := auth.GetOwner(db)
	if err != nil {
		t.Fatal(err)
	}
	hash := string(owner.PasswordHash)
	for _, tc := range []struct {
		old  *backupwork.Owner
		same bool
	}{
		{&backupwork.Owner{Name: "alice", Hash: hash}, true},
		{&backupwork.Owner{Name: "alice", Hash: cheapHash(t)}, false},
		{&backupwork.Owner{Name: "older", Hash: hash}, false},
		{nil, false},
	} {
		said := stateSaid{OldOwner: tc.old}
		if err := (&stateWork{Path: path}).here(nil, &said); err != nil || said.Owner != "alice" || said.Same != tc.same {
			t.Errorf("%+v: %+v, %v", tc.old, said, err)
		}
	}
}

// The child reads a foreign file, so what it says can be the words of whoever made that.
// Root would compute the hash that it names.
func TestTheWordsOfTheReaderAreNotBelieved(t *testing.T) {
	requireLinux(t)
	for name, tc := range map[string]struct {
		answer string
		good   bool
	}{
		"an account":                   {`{"old_owner":{"name":"alice","hash":"` + cheapHash(t) + `"}}`, true},
		"none":                         {`{"owner":"bob"}`, true},
		"a hash that takes all memory": {`{"old_owner":{"name":"alice","hash":"$argon2id$v=19$m=4194304,t=9,p=1$c2FsdHNhbHRzYWx0c2FsdA$aGFzaGhhc2hoYXNoaGFzaGhhc2hoYXNoaGFzaGhhc2g"}}`, false},
		"a name that is none":          {`{"old_owner":{"name":"Al ice","hash":"` + cheapHash(t) + `"}}`, false},
		"something else":               {`{"old_owner":`, false},
	} {
		j := &restoreJob{executable: script(t, "cat >/dev/null; echo '"+tc.answer+"'")}
		said, err := j.state(t.Context(), stateWork{}, nil)
		if (err == nil) != tc.good || !tc.good && said != (stateSaid{}) {
			t.Errorf("%s: %+v, %v", name, said, err)
		}
	}
}

func TestWhatTheConsoleDidNotTakeIsNamed(t *testing.T) {
	requireLinux(t)
	dir, err := securefile.OpenDir(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	if err := dir.WriteFile(stateName, []byte("no database"), 0o600); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte("no database"))
	broken := &chosen{dir: dir, inventory: &backupwork.Inventory{}, files: []chosenFile{{File: backupwork.File{Name: stateName, Bytes: 11, SHA256: hex.EncodeToString(sum[:])}}}}
	none := &chosen{inventory: &backupwork.Inventory{}}
	order := backupwork.Order{ID: "a", Owner: &backupwork.Owner{Name: "alice", Hash: "h"}}
	for name, tc := range map[string]struct {
		do     func(*restoreJob, context.Context, *everything, *chosen) error
		order  backupwork.Order
		files  *chosen
		answer string
		want   []backupwork.Outcome
	}{
		"the account":               {(*restoreJob).bringAccount, order, none, `{"owner":"alice"}`, nil},
		"another account":           {(*restoreJob).bringAccount, order, none, `{"owner":"bob","other":true}`, []backupwork.Outcome{{Name: "account", Failed: backupwork.FailedNotAllowed, Detail: "bob"}}},
		"the log":                   {(*restoreJob).bringRecords, order, broken, `{}`, nil},
		"a log that cannot be read": {(*restoreJob).bringRecords, order, broken, `{"no_log":true}`, []backupwork.Outcome{{Name: "records", Failed: backupwork.FailedDamaged}}},
		"a log that is not there":   {(*restoreJob).bringRecords, order, none, `{}`, []backupwork.Outcome{{Name: "records", Failed: backupwork.FailedDamaged}}},
		"single databases, no log":  {(*restoreJob).bringRecords, backupwork.Order{ID: "a", Only: []string{"crm"}}, none, `{}`, nil},
	} {
		j := &restoreJob{log: slog.New(slog.DiscardHandler), executable: script(t, "cat >/dev/null; echo '"+tc.answer+"'")}
		if err := tc.do(j, t.Context(), &everything{Order: tc.order}, tc.files); err != nil || !reflect.DeepEqual(j.run.Parts, tc.want) {
			t.Errorf("%s: %+v, %v", name, j.run.Parts, err)
		}
	}
}
