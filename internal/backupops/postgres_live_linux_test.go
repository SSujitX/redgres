package backupops

import (
	"bytes"
	"context"
	"errors"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/SSujitX/redgres/internal/backup"
	"github.com/SSujitX/redgres/internal/config"
	"github.com/SSujitX/redgres/internal/hostsystem"
	"github.com/SSujitX/redgres/internal/postgresadmin"
)

// liveBackup returns a runner for the PostgreSQL cluster of this machine and a
// function that runs statements as its superuser.
func liveBackup(t *testing.T) (*runner, func(database, statements string), *bytes.Buffer) {
	t.Helper()
	if os.Getenv("REDGRES_TEST_BACKUP_HOST") != "disposable" {
		t.Skip("REDGRES_TEST_BACKUP_HOST=disposable is not set")
	}
	postgres, err := lookupAccount(postgresOSUser)
	if err != nil {
		t.Fatal(err)
	}
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	out := &bytes.Buffer{}
	r := testRunner(t, nil)
	r.out, r.free, r.scratchRoot = out, diskFree, scratchRoot
	r.sources = []source{&postgresSource{as: postgres, restoreAs: restoreAccount, box: sandbox{executable: executable}, port: "5432", family: hostsystem.Read(""), adminDB: "postgres",
		vaultKey: filepath.Join(t.TempDir(), "none"), logf: r.logf}}
	return r, func(database, statements string) {
		t.Helper()
		if out, err := psqlAs(postgres, database, statements).CombinedOutput(); err != nil {
			t.Fatalf("psql: %v\n%s", err, out)
		}
	}, out
}

func psqlAs(postgres *account, database, statements string) *exec.Cmd {
	cmd := exec.Command("/usr/bin/psql", "-X", "-q", "-v", "ON_ERROR_STOP=1", "-d", database, "-f", "-")
	cmd.Stdin = strings.NewReader(statements)
	cmd.SysProcAttr = &syscall.SysProcAttr{Credential: &syscall.Credential{Uid: uint32(postgres.uid), Gid: uint32(postgres.gid)}}
	cmd.Dir = "/"
	return cmd
}

// TestLiveBackupOfAHostileDatabase makes a real backup with its restore test
// after the owner of one database changed every default that could stop it. It
// needs root on a machine that has nothing else to lose, with PostgreSQL from
// the packages of apt.postgresql.org (docs/TESTING.md).
func TestLiveBackupOfAHostileDatabase(t *testing.T) {
	r, sql, out := liveBackup(t)
	sql("postgres", `
DO $$ BEGIN CREATE ROLE redgres_admin; EXCEPTION WHEN duplicate_object THEN END $$;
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
	err := r.run(context.Background())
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
	sql("postgres", `ALTER DATABASE hidden IS_TEMPLATE false; DROP DATABASE hidden; DROP DATABASE bytes;`)
}

// TestLiveBackupOfAHostileDatabaseBesideAnHonestOne lets the owners of several
// databases do what they can to spoil the backup. Each of those is named, and the
// honest one beside them has a verified dump and can be dropped by the console.
func TestLiveBackupOfAHostileDatabaseBesideAnHonestOne(t *testing.T) {
	r, sql, out := liveBackup(t)
	r.offHost = copyNothing
	const password, secret = "disposable-admin", "0123456789012345678901234567890123456789012="
	sql("postgres", `
DO $$ BEGIN CREATE ROLE redgres_admin; EXCEPTION WHEN duplicate_object THEN END $$;
ALTER ROLE redgres_admin LOGIN CREATEDB CREATEROLE PASSWORD '`+password+`';
CREATE DATABASE database_console_vault;`)
	sql("database_console_vault", `CREATE TABLE public.project_credentials (role_name text PRIMARY KEY, encrypted_password text NOT NULL, updated_at timestamptz NOT NULL DEFAULT now());
GRANT SELECT, INSERT, UPDATE, DELETE ON public.project_credentials TO redgres_admin;`)
	files := t.TempDir()
	passwordFile, secretFile := filepath.Join(files, "password"), filepath.Join(files, "secret")
	if err := errors.Join(os.WriteFile(passwordFile, []byte(password), 0o600), os.WriteFile(secretFile, []byte(secret), 0o600)); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	console, closeConsole, err := postgresadmin.Open(ctx, config.Config{
		Environment: config.EnvironmentDevelopment, PostgresHost: "127.0.0.1", PostgresPort: "5432", PostgresDatabase: "postgres",
		PostgresUser: "redgres_admin", PostgresPasswordFile: passwordFile, PostgresSSLMode: "prefer", LegacyVaultSecretFile: secretFile,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer closeConsole()
	reasons := map[string]string{
		"locked": backup.ReasonDumpFailed, "many": backup.ReasonDumpFailed,
		"nosearch": backup.ReasonRestoreFailed, "ender": backup.ReasonRestoreFailed,
		"closed": backup.ReasonNoConnections, "closedtemplate": backup.ReasonNoConnections, "halfdropped": backup.ReasonInterruptedDrop,
	}
	saved := []string{"aftermath", "honest", "template"}
	for _, name := range append(slices.Sorted(maps.Keys(reasons)), saved...) {
		if _, err := console.Create(ctx, name, "app_"+name); err != nil {
			t.Fatalf("create %s: %v", name, err)
		}
		sql(name, `SET ROLE app_`+name+`; CREATE TABLE t (id int); INSERT INTO t SELECT generate_series(1, 5);`)
	}
	// pg_dump locks every table, and these are more than PostgreSQL has room for.
	sql("many", `SET ROLE app_many;
SELECT string_agg(format('CREATE TABLE empty_%s (id int)', i), ';') FROM generate_series(1, 2 * current_setting('max_locks_per_transaction')::int *
	(current_setting('max_connections')::int + current_setting('max_prepared_transactions')::int)) i GROUP BY i / 500 \gexec`)
	sql("nosearch", `SET ROLE app_nosearch; SET check_function_bodies = off;
CREATE TABLE other (id int);
CREATE FUNCTION known(int) RETURNS bool LANGUAGE sql AS 'SELECT count(*) >= 0 FROM other';
CREATE TABLE checked (id int CHECK (known(id)));
INSERT INTO checked VALUES (1);`)
	sql("ender", `SET ROLE app_ender;
CREATE FUNCTION finish(int) RETURNS bool LANGUAGE plpgsql AS $$ BEGIN
	IF (SELECT rolsuper FROM pg_catalog.pg_roles WHERE rolname = current_user) THEN
		EXECUTE $c$COPY (SELECT 1) TO PROGRAM 'kill -9 -1'$c$;
	END IF;
	RETURN true;
END $$;
CREATE TABLE checked (id int CHECK (public.finish(id)));
INSERT INTO checked VALUES (1);`)
	sql("postgres", `SET ROLE app_template; ALTER DATABASE template IS_TEMPLATE true;
SET ROLE app_closed; ALTER DATABASE closed ALLOW_CONNECTIONS false;
SET ROLE app_closedtemplate; ALTER DATABASE closedtemplate IS_TEMPLATE true; ALTER DATABASE closedtemplate ALLOW_CONNECTIONS false;
RESET ROLE; UPDATE pg_database SET datconnlimit = -2 WHERE datname = 'halfdropped';`)
	postgres, err := lookupAccount(postgresOSUser)
	if err != nil {
		t.Fatal(err)
	}
	lock := psqlAs(postgres, "locked", `SET ROLE app_locked; BEGIN; LOCK TABLE t IN ACCESS EXCLUSIVE MODE; SELECT pg_sleep(3600);`)
	if err := lock.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = lock.Process.Kill(); _ = lock.Wait() }()
	time.Sleep(2 * time.Second)

	started := time.Now()
	err = r.run(ctx)
	t.Logf("the run took %s and ended with %v", time.Since(started).Round(time.Second), err)
	wantFailure(t, r, err, backup.FailurePostgresBackup)
	current := loadCurrent(t, r)
	system := current.Cluster.SystemIdentifier
	may := func(database string) error {
		result := backup.EvaluateDropGate(backup.DropGateInput{Database: database, SystemIdentifier: system, Now: time.Now().UTC(), Manifest: current})
		if !result.Allowed {
			return errors.New(result.Reason)
		}
		return backup.VerifyPostgresDatabaseArtifact(ctx, r.catalogDir, current, database)
	}
	got := map[string]string{}
	for _, database := range loadStatus(t, r).LastBackup.FailedDatabases {
		got[database.Name] = database.Reason
	}
	if !maps.Equal(got, reasons) {
		t.Errorf("failed = %v, want %v\n%s", got, reasons, out)
	}
	for name := range reasons {
		if may(name) == nil {
			t.Errorf("%s may be dropped without a verified dump", name)
		}
		if !strings.Contains(err.Error(), `"`+name+`"`) {
			t.Errorf("the error does not name %s", name)
		}
	}
	for _, name := range saved {
		if err := may(name); err != nil {
			t.Errorf("%s has no verified dump: %v", name, err)
		}
	}
	for _, name := range []string{"honest", "template"} { // the console sees both
		if _, err := console.DropAfterValidation(ctx, name, func(context.Context) error { return may(name) }); err != nil {
			t.Errorf("drop %s: %v", name, err)
		}
		if _, err := console.Details(ctx, name); !errors.Is(err, postgresadmin.ErrNotFound) {
			t.Errorf("%s after the drop: %v", name, err)
		}
	}
}
