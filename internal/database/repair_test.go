package database

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SSujitX/redgres/migrations"
)

// alter opens the state, changes it below the eyes of SQLite and closes it, so that the
// next one reads the schema again.
func alter(t *testing.T, path string, statements ...string) {
	t.Helper()
	db, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, statement := range append([]string{`PRAGMA writable_schema = ON`}, statements...) {
		if _, err := db.Exec(statement); err != nil {
			t.Fatalf("%s: %v", statement, err)
		}
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
}

func capture(t *testing.T, db *sql.DB) error {
	t.Helper()
	root := filepath.Join(t.TempDir(), "staging")
	if err := os.Mkdir(root, 0o700); err != nil {
		t.Fatal(err)
	}
	_, err := CaptureSQLiteSnapshot(context.Background(), db, root)
	return err
}

func TestRepairIndexes(t *testing.T) {
	path := filepath.Join(t.TempDir(), "redgres.db")
	db, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := Migrate(db, migrations.FS); err != nil {
		t.Fatal(err)
	}
	if repaired, err := RepairIndexes(t.Context(), db); repaired || err != nil {
		t.Fatalf("a sound state: %v, %v", repaired, err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	// Rows that the index of the audit log never heard of, as a server with 1.3.0 can have.
	alter(t, path,
		`CREATE TABLE kept AS SELECT * FROM sqlite_schema WHERE name = 'audit_events_request_id_idx'`,
		`DELETE FROM sqlite_schema WHERE name = 'audit_events_request_id_idx'`)
	alter(t, path,
		`INSERT INTO audit_events (actor, action, target, outcome, request_id, client_ip, metadata, created_at)
		 VALUES ('admin', 'auth.login', 'admin', 'success', 'r1', '', '{}', '2026-12-26T00:00:00Z'),
		        ('admin', 'auth.login', 'admin', 'success', 'r2', '', '{}', '2026-12-26T00:00:01Z')`,
		`INSERT INTO sqlite_schema SELECT * FROM kept`)
	alter(t, path, `DROP TABLE kept`)

	if db, err = Open(path); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := capture(t, db); err == nil {
		t.Fatal("the state of this test is not damaged")
	}
	if repaired, err := RepairIndexes(t.Context(), db); !repaired || err != nil {
		t.Fatalf("repaired = %v, %v", repaired, err)
	}
	if err := capture(t, db); err != nil {
		t.Errorf("a backup after the repair: %v", err)
	}
	var rows int
	if err := db.QueryRow(`SELECT count(*) FROM audit_events WHERE request_id IN ('r1', 'r2')`).Scan(&rows); err != nil || rows != 2 {
		t.Errorf("%d rows by the index, %v", rows, err)
	}
	if repaired, err := RepairIndexes(t.Context(), db); repaired || err != nil {
		t.Errorf("the second start: %v, %v", repaired, err)
	}
}

func TestRepairIndexesLeavesOtherDamageAlone(t *testing.T) {
	path := filepath.Join(t.TempDir(), "redgres.db")
	alter(t, path,
		`CREATE TABLE t (a TEXT)`,
		`INSERT INTO t VALUES (NULL)`,
		`UPDATE sqlite_schema SET sql = 'CREATE TABLE t (a TEXT NOT NULL)' WHERE name = 't'`)
	db, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if repaired, err := RepairIndexes(t.Context(), db); repaired || err == nil || !strings.Contains(err.Error(), "NULL value in t.a") {
		t.Errorf("repaired = %v, %v", repaired, err)
	}
}
