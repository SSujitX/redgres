package backupops

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"slices"
	"strings"
	"syscall"
	"testing"

	"github.com/SSujitX/redgres/internal/backup"
)

// TestLiveBackupOfAHostileDatabase makes a real backup with its restore test
// after the owner of one database changed every default that could stop it. It
// needs root on a machine that has nothing else to lose, with PostgreSQL from
// the packages of apt.postgresql.org (docs/TESTING.md).
func TestLiveBackupOfAHostileDatabase(t *testing.T) {
	if os.Getenv("REDGRES_TEST_BACKUP_HOST") != "disposable" {
		t.Skip("REDGRES_TEST_BACKUP_HOST=disposable is not set")
	}
	postgres, err := lookupAccount(postgresOSUser)
	if err != nil {
		t.Fatal(err)
	}
	sql := func(database, statements string) {
		t.Helper()
		cmd := exec.Command("/usr/bin/psql", "-X", "-q", "-v", "ON_ERROR_STOP=1", "-d", database, "-f", "-")
		cmd.Stdin = strings.NewReader(statements)
		cmd.SysProcAttr = &syscall.SysProcAttr{Credential: &syscall.Credential{Uid: uint32(postgres.uid), Gid: uint32(postgres.gid)}}
		cmd.Dir = "/"
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("psql: %v\n%s", err, out)
		}
	}
	sql("postgres", `
CREATE ROLE redgres_admin;
CREATE ROLE hostile LOGIN;
CREATE DATABASE hostile OWNER hostile;
CREATE DATABASE bytes OWNER hostile ENCODING 'SQL_ASCII' LOCALE 'C' TEMPLATE template0;
CREATE DATABASE hidden OWNER hostile;
SET ROLE hostile;
ALTER DATABASE hidden IS_TEMPLATE true;`)
	sql("hidden", `CREATE TABLE t (id int); INSERT INTO t VALUES (1);`)
	sql("bytes", `SET client_encoding = 'SQL_ASCII'; CREATE TABLE t (v text); INSERT INTO t VALUES (E'\xff\xfe');`)
	sql("hostile", `
CREATE TABLE private (id int);
INSERT INTO private VALUES (1);
SET ROLE hostile;
CREATE SCHEMA app;
CREATE TABLE app.t (v text);
INSERT INTO app.t VALUES ('বাংলা €');
CREATE TABLE app.guarded (id int);
INSERT INTO app.guarded VALUES (1), (2);
ALTER TABLE app.guarded ENABLE ROW LEVEL SECURITY;
ALTER TABLE app.guarded FORCE ROW LEVEL SECURITY;
CREATE TABLE app.arrays (n int[], t text[] CHECK (t[1] IS NULL));
INSERT INTO app.arrays VALUES (ARRAY[1, NULL], ARRAY[NULL, 'x']);
CREATE VIEW app.v AS SELECT 1 AS one;
CREATE MATERIALIZED VIEW app.m AS SELECT one FROM app.v;
ALTER DATABASE hostile SET array_nulls = off;
ALTER DATABASE hostile SET restrict_nonsystem_relation_kind = 'view, foreign-table';
ALTER DATABASE hostile SET role = hostile;
ALTER DATABASE hostile SET local_preload_libraries = 'nowhere';
ALTER DATABASE hostile SET client_encoding = 'LATIN1';
ALTER DATABASE hostile SET quote_all_identifiers = on;
ALTER DATABASE hostile SET default_transaction_read_only = on;
ALTER DATABASE hostile SET search_path = app;
ALTER DATABASE hostile SET statement_timeout = 1;
ALTER DATABASE hostile SET lock_timeout = 1;
ALTER DATABASE hostile SET transaction_timeout = 1;
ALTER DATABASE hostile SET idle_session_timeout = 1;
ALTER DATABASE hostile SET idle_in_transaction_session_timeout = 1;`)

	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	r := testRunner(t, nil)
	r.out, r.free, r.scratchRoot = &out, diskFree, scratchRoot
	r.sources = []source{&postgresSource{as: postgres, restoreAs: restoreAccount, box: sandbox{executable: executable}, port: "5432", adminDB: "postgres"}}
	if err := r.run(context.Background()); err != nil {
		t.Fatalf("run: %v\n%s", err, out.String())
	}
	manifest := loadCurrent(t, r)
	var names []string
	for _, artifact := range manifest.Artifacts {
		if artifact.Kind == backup.ArtifactKindPostgresDatabase {
			names = append(names, artifact.Name)
		}
	}
	slices.Sort(names)
	if want := []string{"bytes", "hidden", "hostile", "postgres"}; !slices.Equal(names, want) {
		t.Fatalf("databases = %v, want %v", names, want)
	}
	if test := loadStatus(t, r).LastRestoreTest; test == nil || test.Outcome != backup.OutcomeSucceeded {
		t.Fatalf("restore test = %+v", test)
	}

	// A database nobody can read is missed out loud, and the others are saved.
	sql("postgres", `SET ROLE hostile; ALTER DATABASE hidden ALLOW_CONNECTIONS false;`)
	err = r.run(context.Background())
	wantFailure(t, r, err, backup.FailurePostgresBackup)
	if !strings.Contains(err.Error(), `"hidden"`) {
		t.Fatalf("error does not name the database: %v", err)
	}
	if next := loadCurrent(t, r); next.BackupSetID == manifest.BackupSetID || next.Restore.Outcome != backup.RestoreOutcomeSucceeded {
		t.Fatalf("the set without it did not become current: %+v", next.Restore)
	}

	// One that does not restore does not keep the others from being tested.
	sql("postgres", `ALTER DATABASE hidden ALLOW_CONNECTIONS true;`)
	broken := `SET ROLE hostile;
CREATE TABLE a (id int);
CREATE FUNCTION known(int) RETURNS bool LANGUAGE sql AS 'SELECT count(*) >= 0 FROM z';
CREATE TABLE z (id int);
CREATE TABLE b (id int CHECK (known(id)));
INSERT INTO b VALUES (1);`
	sql("hidden", `GRANT ALL ON SCHEMA public TO hostile; SET check_function_bodies = off; `+broken)
	sql("bytes", `GRANT ALL ON SCHEMA public TO hostile; SET check_function_bodies = off; `+broken)
	err = r.run(context.Background())
	wantFailure(t, r, err, backup.FailureRestoreTest)
	if text := err.Error(); !strings.Contains(text, `"hidden"`) || !strings.Contains(text, `"bytes"`) || strings.Contains(text, `"hostile"`) {
		t.Fatalf("error does not name the databases that failed: %v", err)
	}
}
