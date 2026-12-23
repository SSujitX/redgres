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
CREATE DATABASE bytes OWNER hostile ENCODING 'SQL_ASCII' LOCALE 'C' TEMPLATE template0;`)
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
	if want := []string{"bytes", "hostile", "postgres"}; !slices.Equal(names, want) {
		t.Fatalf("databases = %v, want %v", names, want)
	}
	if test := loadStatus(t, r).LastRestoreTest; test == nil || test.Outcome != backup.OutcomeSucceeded {
		t.Fatalf("restore test = %+v", test)
	}
}
