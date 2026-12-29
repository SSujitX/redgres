package backupops

import (
	"bytes"
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/SSujitX/redgres/internal/backup"
	"github.com/SSujitX/redgres/internal/backupwork"
	"github.com/SSujitX/redgres/internal/config"
	"github.com/SSujitX/redgres/internal/hostsystem"
	"github.com/SSujitX/redgres/internal/pgextensions"
	"github.com/SSujitX/redgres/internal/secrets"
	"github.com/jackc/pgx/v5"
)

// These need root on a machine that has nothing else to lose, with PostgreSQL in the
// cluster of /etc/redgres/tls-targets, PgBouncer in front of it, the role
// redgres_admin with its password in liveAdminPassword, and room for three prepared
// transactions (docs/TESTING.md).
const (
	liveAdminPassword = "/etc/redgres/secrets/postgres-password"
	liveCatalog       = "/var/lib/redgres/backups"
)

//go:embed testdata/restore
var restoreFixtures embed.FS

type liveHost struct {
	t        *testing.T
	postgres *account // nil without PostgreSQL
	app      *account
	vaultKey string
	cfg      config.Config
	redis    string // the container, in the tests with Redis
}

func (h *liveHost) in(t *testing.T) *liveHost {
	other := *h
	other.t = t
	return &other
}

// backupAt is when all backups of these tests were made.
var backupAt = time.Date(2026, 12, 20, 2, 41, 0, 0, time.UTC)

// tuneLive makes the job fit into a small server with an older PostgreSQL.
func tuneLive() {
	backupwork.SafePostgres = map[int]int{19: 190000, 18: 180006, 17: 170011}
	restoreReserve, restoreFloor = 64<<20, 32<<20
	settleTime = 100 * time.Millisecond
}

func requireRestoreHost(t *testing.T) {
	t.Helper()
	if os.Getenv("REDGRES_TEST_RESTORE_HOST") != "disposable" {
		t.Skip("REDGRES_TEST_RESTORE_HOST=disposable is not set")
	}
}

func liveRestore(t *testing.T) *liveHost {
	t.Helper()
	requireRestoreHost(t)
	tuneLive()
	h := &liveHost{t: t, cfg: liveConfig()}
	var err error
	if h.postgres, err = lookupAccount(postgresOSUser); err != nil {
		t.Fatal(err)
	}
	if h.app, err = lookupAccount(appOSUser); err != nil {
		t.Fatal(err)
	}
	secret, err := os.ReadFile(vaultKeyFile)
	if err != nil {
		t.Fatal(err)
	}
	h.vaultKey = secrets.DeriveVaultKey(strings.TrimSpace(string(secret)))
	h.clean()
	h.sql(vaultDatabase, `SET ROLE redgres_admin; CREATE TABLE IF NOT EXISTS public.project_credentials (role_name text PRIMARY KEY, encrypted_password text NOT NULL, updated_at timestamptz NOT NULL)`)
	h.sql("postgres", `CREATE ROLE shop_readonly LOGIN; CREATE ROLE shop_reporting; GRANT shop_readonly, shop_reporting TO redgres_admin WITH ADMIN TRUE`)
	h.project("crm", "app_crm", "crm-pass")
	return h
}

func liveConfig() config.Config {
	return config.Config{PostgresHost: loopback, PostgresPort: "5432", PostgresDatabase: "postgres", PostgresUser: adminRole,
		PostgresPasswordFile: liveAdminPassword, BackupCatalogDir: liveCatalog}
}

// empty removes what the jobs know from before.
func (h *liveHost) empty() {
	h.t.Helper()
	for _, dir := range []string{backupwork.Dir, liveCatalog, backupwork.OpenedDir, backupwork.RestoreRequestFile, backupwork.StopFile} {
		if err := os.RemoveAll(dir); err != nil {
			h.t.Fatal(err)
		}
	}
}

// clean brings the server back to where a test begins.
func (h *liveHost) clean() {
	h.t.Helper()
	h.empty()
	for _, database := range strings.Fields(h.sql("postgres", `SELECT DISTINCT database FROM pg_prepared_xacts`)) {
		h.sql(database, `SELECT format('ROLLBACK PREPARED %L', gid) FROM pg_prepared_xacts WHERE database = current_database() \gexec`)
	}
	for _, database := range strings.Fields(h.sql("postgres", `SELECT DISTINCT datname FROM pg_subscription JOIN pg_database d ON d.oid = subdbid`)) {
		h.sql(database, `SELECT format('ALTER SUBSCRIPTION %I DISABLE', subname), format('ALTER SUBSCRIPTION %I SET (slot_name = NONE)', subname), format('DROP SUBSCRIPTION %I', subname)
 FROM pg_subscription WHERE subdbid = (SELECT oid FROM pg_database WHERE datname = current_database()) \gexec`)
	}
	h.sql("postgres", `SELECT format('ALTER DATABASE %I IS_TEMPLATE false', datname) FROM pg_database WHERE datistemplate AND datname !~ '^template' \gexec
SELECT format('DROP DATABASE %I WITH (FORCE)', datname) FROM pg_database WHERE datname !~ '^(template|postgres$|database_console_vault$)' \gexec
SELECT format('DROP OWNED BY %I CASCADE', rolname) FROM pg_roles WHERE rolname !~ '^(pg_|postgres$|redgres_admin$)' \gexec
SELECT format('DROP ROLE %I', rolname) FROM pg_roles WHERE rolname !~ '^(pg_|postgres$|redgres_admin$)' \gexec`)
	h.sql(vaultDatabase, `DROP TABLE IF EXISTS public.project_credentials`)
}

func (h *liveHost) sql(database, statements string) string {
	h.t.Helper()
	out, err := psqlQuiet(h.postgres, database, statements)
	if err != nil {
		h.t.Fatalf("psql in %s: %v\n%s", database, err, out)
	}
	return strings.TrimSpace(out)
}

func psqlQuiet(postgres *account, database, statements string) (string, error) {
	cmd := psqlAs(postgres, database, statements)
	cmd.Args = append(cmd.Args, "-A", "-t")
	out, err := cmd.CombinedOutput()
	return string(out), err
}

// as runs statements as an application does, with a password over the network.
func (h *liveHost) as(role, password, database, port, statements string) (string, error) {
	quote := strings.NewReplacer(`\`, `\\`, `'`, `\'`).Replace
	cmd := exec.Command("/usr/bin/psql", "-X", "-q", "-A", "-t", "-v", "ON_ERROR_STOP=1", "-f", "-", "-d",
		fmt.Sprintf("host=127.0.0.1 port=%s user='%s' dbname='%s' connect_timeout=20 sslmode=require", port, quote(role), quote(database)))
	cmd.Stdin = strings.NewReader(statements)
	cmd.Env = append(os.Environ(), "PGPASSWORD="+password)
	out, err := cmd.CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

func (h *liveHost) app1(database, statements string) string {
	h.t.Helper()
	out, err := h.as("app_shop", "shop-pass", database, "5432", statements)
	if err != nil {
		h.t.Fatalf("as app_shop in %s: %v\n%s", database, err, out)
	}
	return out
}

// project makes a database and its role as the console does.
func (h *liveHost) project(database, owner, password string) {
	h.t.Helper()
	if h.sql("postgres", `SELECT count(*) FROM pg_roles WHERE rolname = `+literal(owner)) == "0" {
		h.login(owner, password)
	}
	h.sql("postgres", `SET ROLE redgres_admin; CREATE DATABASE `+ident(database)+` OWNER `+ident(owner))
	h.sql("postgres", `REVOKE CONNECT ON DATABASE `+ident(database)+` FROM PUBLIC; GRANT CONNECT ON DATABASE `+ident(database)+` TO `+ident(owner))
}

// login makes a role and saves its password.
func (h *liveHost) login(role, password string) {
	h.t.Helper()
	token, err := secrets.Encrypt(h.vaultKey, []byte(password))
	if err != nil {
		h.t.Fatal(err)
	}
	h.sql("postgres", `SET ROLE redgres_admin;
CREATE ROLE `+ident(role)+` LOGIN CONNECTION LIMIT 20 PASSWORD `+literal(password)+`;
COMMENT ON ROLE `+ident(role)+` IS 'redgres create 1';
GRANT `+ident(role)+` TO redgres_admin WITH INHERIT TRUE, SET TRUE;`)
	h.sql(vaultDatabase, `INSERT INTO public.project_credentials VALUES (`+literal(role)+`, `+literal(token)+`, now())`)
}

// shop is a database with everything in it that the trial of the design had.
func (h *liveHost) shop() {
	h.t.Helper()
	h.project("shop", "app_shop", "shop-pass")
	h.sql("shop", h.fixture("shop_before.sql"))
	h.app1("shop", h.fixture("shop.sql"))
	h.sql("shop", h.fixture("shop_after.sql"))
}

func (h *liveHost) fixture(name string) string {
	h.t.Helper()
	raw, err := restoreFixtures.ReadFile("testdata/restore/" + name)
	if err != nil {
		h.t.Fatal(err)
	}
	return string(raw)
}

// backup saves all databases with the job for backups, as if that had been some days
// ago, with an inventory or as before there was one.
func (h *liveHost) backup(inventory bool) string {
	h.t.Helper()
	must := func(err error) {
		h.t.Helper()
		if err != nil {
			h.t.Fatal(err)
		}
	}
	out := testWriter{h.t}
	r := &runner{catalogDir: liveCatalog, keep: days(7), version: "test", by: backupwork.ByTimer, owner: h.app, scratchRoot: scratchRoot, free: diskFree, out: out}
	r.sources = []source{&postgresSource{as: h.postgres, restoreAs: restoreAccount, port: "5432", family: hostsystem.Read(""), adminDB: "postgres",
		vaultKey: vaultKeyFile, kept: r.kept, logf: r.logf}}
	catalog, err := openCatalog(liveCatalog, h.app)
	must(err)
	defer catalog.close()
	_, err = r.prepare(context.Background())
	must(err)
	set, err := r.capture(context.Background(), catalog, h.t.TempDir())
	must(err)
	defer set.close()
	must(set.failedErr())
	set.manifest.CompletedAt = backupAt
	must(set.writeManifest())
	must(set.handOver())
	if !inventory {
		must(set.root.Remove(backupwork.InventoryName))
	}
	return set.id
}

// file is the path of the dump of a database in a backup.
func (h *liveHost) file(id, database string) string {
	h.t.Helper()
	dir := filepath.Join(liveCatalog, setsName, id)
	manifest, err := backup.ParseManifest(dir, manifestName)
	if err != nil {
		h.t.Fatal(err)
	}
	for _, a := range manifest.Artifacts {
		if a.Kind == backup.ArtifactKindPostgresDatabase && a.Name == database {
			return filepath.Join(dir, a.Path)
		}
	}
	h.t.Fatalf("there is no dump of %s", database)
	return ""
}

// alter changes the dump of a database, and its checksum with it, as somebody can who
// took over the console.
func (h *liveHost) alter(id, database string, change func([]byte) []byte) {
	h.t.Helper()
	must := func(err error) {
		h.t.Helper()
		if err != nil {
			h.t.Fatal(err)
		}
	}
	path := h.file(id, database)
	raw, err := os.ReadFile(path)
	must(err)
	must(os.WriteFile(path, change(raw), 0o600))
	file, err := os.Open(path)
	must(err)
	defer file.Close()
	size, sum, err := hashFile(context.Background(), file)
	must(err)
	dir := filepath.Dir(path)
	manifest, err := backup.ParseManifest(dir, manifestName)
	must(err)
	for i := range manifest.Artifacts {
		if a := &manifest.Artifacts[i]; a.Path == filepath.Base(path) {
			a.SHA256, a.SizeBytes = sum, size
		}
	}
	text, err := json.Marshal(manifest)
	must(err)
	must(os.WriteFile(filepath.Join(dir, manifestName), text, 0o600))
}

func (h *liveHost) job(log *slog.Logger) (*restoreJob, error) {
	j, err := newRestoreJob(h.cfg, log)
	if err == nil && h.redis != "" {
		j.redis.container = h.redis
	}
	return j, err
}

func request(action backupwork.Action, change func(*backupwork.Request)) backupwork.Request {
	r := backupwork.Request{ID: randomID(), At: time.Now().UTC(), Action: action}
	change(&r)
	return r
}

func restoreOf(backup, database string, way backupwork.Way) backupwork.Request {
	return request(backupwork.Restore, func(r *backupwork.Request) {
		r.Backup, r.What, r.Database, r.Way = backup, backupwork.WhatDatabase, database, way
	})
}

func (h *liveHost) ask(req backupwork.Request) {
	h.t.Helper()
	raw, _ := json.Marshal(req)
	if err := errors.Join(os.WriteFile(backupwork.RestoreRequestFile, raw, 0o600), os.Chown(backupwork.RestoreRequestFile, h.app.uid, h.app.gid)); err != nil {
		h.t.Fatal(err)
	}
}

// do has the job answer a request and returns what it says about it.
func (h *liveHost) do(req backupwork.Request) backupwork.RestoreRun {
	h.t.Helper()
	run := h.run(req)
	h.nothingLeft()
	return run
}

// run is do for a run that may leave something.
func (h *liveHost) run(req backupwork.Request) backupwork.RestoreRun {
	h.t.Helper()
	h.ask(req)
	// The job that looks after the server may have let go of Redis for this restore.
	starts, start := 0, startCare
	startCare = func(context.Context) error {
		if starts++; h.lastRun().EndedAt == nil {
			h.t.Error("the job that looks after the server is started before the end of the restore")
		}
		return nil
	}
	defer func() { startCare = start }()
	j, err := h.job(slog.New(slog.NewTextHandler(testWriter{h.t}, nil)))
	if err == nil {
		err = j.serve(context.Background())
	}
	if err != nil {
		h.t.Fatal(err)
	}
	if starts != 1 {
		h.t.Errorf("the job that looks after the server was started %d times", starts)
	}
	run := h.lastRun()
	if run.ID != req.ID || run.EndedAt == nil {
		h.t.Fatalf("the run is %+v", run)
	}
	return run
}

type testWriter struct{ t *testing.T }

func (w testWriter) Write(p []byte) (int, error) {
	w.t.Log(strings.TrimSpace(string(p)))
	return len(p), nil
}

func (h *liveHost) lastRun() (run backupwork.RestoreRun) {
	h.t.Helper()
	if err := readRecord(backupwork.RestoreRunFile, &run); err != nil {
		h.t.Fatal(err)
	}
	return run
}

func (h *liveHost) kept() []backupwork.Kept {
	h.t.Helper()
	var list backupwork.KeptList
	if err := readIfThere(backupwork.KeptFile, &list); err != nil {
		h.t.Fatal(err)
	}
	return list.Kept
}

// nothingLeft checks what holds after every run, however it ended.
func (h *liveHost) nothingLeft() {
	h.t.Helper()
	for _, path := range []string{journalFile, leftFile, filepath.Join(backupwork.PrivateDir, "restore")} {
		if _, err := os.Lstat(path); !errors.Is(err, fs.ErrNotExist) {
			h.t.Fatalf("%s is still there (%v)", path, err)
		}
	}
	if h.postgres == nil {
		return
	}
	if left := h.sql("postgres", `SELECT 'role '||rolname FROM pg_roles WHERE rolname ~ '^redgres_restore_' UNION ALL SELECT 'database '||datname FROM pg_database WHERE datname ~ '^redgres_restore_' OR datconnlimit = -2
		UNION ALL SELECT 'prepared '||gid FROM pg_prepared_xacts WHERE owner ~ '^redgres_restore_' UNION ALL SELECT 'setting' FROM pg_db_role_setting WHERE setdatabase <> 0 AND setdatabase NOT IN (SELECT oid FROM pg_database)`); left != "" {
		h.t.Fatalf("left over: %s", left)
	}
	want := map[string]bool{}
	for _, k := range h.kept() {
		if k.What == backupwork.WhatDatabase {
			want[fmt.Sprintf("%d %s", k.OID, k.Name)] = true
		}
	}
	got := map[string]bool{}
	for line := range strings.Lines(h.sql("postgres", `SELECT oid || ' ' || datname FROM pg_database WHERE datname ~ '_(from|before)_[0-9]{8}'`)) {
		got[strings.TrimSpace(line)] = true
	}
	if !maps.Equal(want, got) {
		h.t.Fatalf("the list names %v, there are %v", want, got)
	}
	if paused := h.console("SHOW DATABASES", "paused", "1", "name"); len(paused) > 0 {
		h.t.Fatalf("still paused: %v", paused)
	}
}

// console asks PgBouncer for rows in which a column has a value.
func (h *liveHost) console(command, column, value, want string) (found []string) {
	h.t.Helper()
	pool, err := findBouncer(clusterRecord, hostsystem.Read(""))
	if err != nil {
		h.t.Fatal(err)
	}
	rows, err := pool.console(context.Background(), command)
	if err != nil {
		h.t.Fatal(err)
	}
	for _, row := range rows {
		if row[column] == value {
			found = append(found, row[want])
		}
	}
	return found
}

// content is one line for each table, sequence and large object, with a checksum.
func (h *liveHost) content(database string) string {
	h.t.Helper()
	return h.sql(database, `SET search_path = pg_catalog; SET standard_conforming_strings = on; SET extra_float_digits = 3; SET timezone = 'UTC';
SELECT format('SELECT %L, count(*), md5(string_agg(t::text, E''\n'' ORDER BY t::text COLLATE "C")) FROM ONLY %I.%I t', nspname||'.'||relname, nspname, relname)
 FROM pg_class c JOIN pg_namespace n ON n.oid = relnamespace WHERE relkind IN ('r', 'm') AND relispopulated AND nspname !~ '^pg_|^information' ORDER BY nspname COLLATE "C", relname COLLATE "C" \gexec
SELECT format('SELECT %L, last_value, is_called FROM %I.%I', relname, nspname, relname) FROM pg_class c JOIN pg_namespace n ON n.oid = relnamespace WHERE relkind = 'S' ORDER BY relname COLLATE "C" \gexec
SELECT 'lo', l.oid, pg_get_userbyid(lomowner), lomacl, md5(lo_get(l.oid)), obj_description(l.oid, 'pg_largeobject') FROM pg_largeobject_metadata l ORDER BY l.oid;`)
}

// properties is what a database has beside its content.
func (h *liveHost) properties(database string) string {
	h.t.Helper()
	var p map[string]any
	if err := json.Unmarshal([]byte(h.sql(database, databaseSQL)), &p); err != nil {
		h.t.Fatal(err)
	}
	// They are listed by their numbers.
	list := p["extensions"].([]any)
	slices.SortFunc(list, func(a, b any) int {
		return strings.Compare(a.(map[string]any)["name"].(string), b.(map[string]any)["name"].(string))
	})
	raw, _ := json.MarshalIndent(p, "", " ")
	return string(raw)
}

func same(t *testing.T, what, got, want string) {
	t.Helper()
	if got == want {
		return
	}
	t.Errorf("%s: not as it was", what)
	was, is := strings.Split(want, "\n"), strings.Split(got, "\n")
	for _, line := range was {
		if !slices.Contains(is, line) {
			t.Errorf("%s: missing %s", what, line)
		}
	}
	for _, line := range is {
		if !slices.Contains(was, line) {
			t.Errorf("%s: unexpected %s", what, line)
		}
	}
	t.FailNow()
}

func wantRun(t *testing.T, run backupwork.RestoreRun, failed string) {
	t.Helper()
	if run.Failed != failed {
		t.Fatalf("the run failed with %q %q, want %q", run.Failed, run.Detail, failed)
	}
}

func TestLiveRestoreOfAnHonestDatabase(t *testing.T) {
	h := liveRestore(t)
	h.shop()
	id := h.backup(true)
	content := h.content("shop")
	h.app1("shop", `CREATE TABLE later (i int); DELETE FROM customers WHERE id > 4900 AND id NOT IN (SELECT customer FROM sales.orders); ALTER DATABASE shop SET timezone = 'Asia/Dhaka'; ALTER DATABASE shop CONNECTION LIMIT 40;`)
	present := h.properties("shop")

	run := h.do(restoreOf(id, "shop", backupwork.Beside))
	wantRun(t, run, "")
	if run.Name != "shop_from_20261220" || run.Kept != run.Name || !run.BackupAt.Equal(backupAt) {
		t.Fatalf("the run says %+v", run)
	}
	// Two tables belonged to other roles, and everything is the project's in the copy.
	// One view cannot be filled without the search path of the project.
	same(t, "content", h.content(run.Name), regexp.MustCompile(`(?m)^public\.mv_words.*\n`).ReplaceAllString(content, ""))
	same(t, "properties", h.properties(run.Name), strings.Replace(present, `"template": true`, `"template": false`, 1))
	if h.properties("shop") != present {
		t.Fatal("the present database was changed")
	}
	var left []string
	for _, l := range run.LeftOut {
		left = append(left, l.Kind+": "+l.Name)
	}
	slices.Sort(left)
	want := []string{
		"ACL: TABLE orders in sales", "DEFAULT ACL: DEFAULT PRIVILEGES FOR TABLES", "EVENT TRIGGER: et", "FUNCTION: cfun(text)", "FUNCTION: leak(integer, integer)",
		"MATERIALIZED VIEW DATA: mv_words", "PUBLICATION TABLES IN SCHEMA: pub_schema sales", "PUBLICATION: pub_all", "PUBLICATION: pub_schema", "SUBSCRIPTION: sub1",
	}
	slices.Sort(want)
	if !slices.Equal(left, want) {
		t.Errorf("left out\n%s\nwant\n%s", strings.Join(left, "\n"), strings.Join(want, "\n"))
	}
	if run.LeftCount != len(left) {
		t.Errorf("%d are left out, %d named", run.LeftCount, len(left))
	}
	if others := h.sql(run.Name, `SELECT pg_describe_object(classid, objid, objsubid) || ' of ' || pg_get_userbyid(refobjid) FROM pg_shdepend
		WHERE dbid = (SELECT oid FROM pg_database WHERE datname = current_database()) AND deptype = 'o' AND refobjid <> 'app_shop'::regrole`); others != "" {
		t.Errorf("not of the project: %s", others)
	}
	if n := h.sql(run.Name, `SELECT reltuples FROM pg_class WHERE oid = 'public.customers'::regclass`); n != "5000" {
		t.Errorf("PostgreSQL did not look at the tables: %s rows", n)
	}
	// The project can use the copy, others cannot.
	h.app1(run.Name, `INSERT INTO customers (email, code) VALUES ('new@example.com', 'new'); SELECT mysum(1); SELECT * FROM v_orders LIMIT 1`)
	if out, err := h.as("app_crm", "crm-pass", run.Name, "5432", "SELECT 1"); err == nil {
		t.Errorf("another project got in: %s", out)
	}
	k := h.kept()
	if len(k) != 1 || k[0].State != backupwork.Copy || k[0].Of != "shop" || k[0].Name != run.Name || k[0].Bytes < 1<<20 || !k[0].StateAt.Equal(run.BackupAt) || !k[0].PresentAt.IsZero() {
		t.Fatalf("kept %+v", k)
	}
}

func TestLiveRestoreReplacesUnderLoadAndBack(t *testing.T) {
	h := liveRestore(t)
	h.shop()
	h.app1("shop", `CREATE TABLE ticks (who text, n int); GRANT CONNECT ON DATABASE shop TO shop_readonly`)
	h.sql("postgres", `ALTER ROLE shop_readonly PASSWORD 'reads'`)
	id := h.backup(true)
	h.app1("shop", `CREATE TABLE only_live (i int)`)
	oid := func(name string) string {
		return h.sql("postgres", `SELECT oid FROM pg_database WHERE datname = `+literal(name))
	}
	first := oid("shop")

	load := func(during func()) {
		t.Helper()
		ctx, stop := context.WithCancel(context.Background())
		var all sync.WaitGroup
		for _, w := range []struct {
			name, port string
			hold       time.Duration
		}{{"pooled", "6432", 0}, {"pooled in a transaction", "6432", 200 * time.Millisecond}, {"direct", "5432", 0}, {"direct in a transaction", "5432", 150 * time.Millisecond}} {
			all.Go(func() { write(ctx, t, w.name, w.port, w.hold) })
		}
		time.Sleep(500 * time.Millisecond)
		during()
		time.Sleep(700 * time.Millisecond)
		stop()
		all.Wait()
	}
	// This one does nothing while the names change. It must not go on with what it knows
	// about the other database.
	idle, err := pgx.Connect(context.Background(), "host=127.0.0.1 port=6432 user=app_shop password=shop-pass dbname=shop sslmode=require")
	if err != nil {
		t.Fatal(err)
	}
	defer idle.Close(context.Background())
	if _, err := idle.Exec(context.Background(), "SELECT 1"); err != nil {
		t.Fatal(err)
	}
	var run backupwork.RestoreRun
	load(func() { run = h.do(restoreOf(id, "shop", backupwork.Replace)) })
	wantRun(t, run, "")
	if _, err := idle.Exec(context.Background(), "SELECT 1"); err == nil {
		t.Error("a connection to PgBouncer lived on over the exchange")
	}
	if out, err := h.as("shop_readonly", "reads", "shop", "5432", "SELECT 1"); err != nil {
		t.Errorf("a role with a right of its own does not get in: %s", out)
	}
	before := "shop_before_" + time.Now().UTC().Format("20060102")
	if run.Name != "shop" || run.Kept != before || oid(before) != first || oid("shop") == first {
		t.Fatalf("the run says %+v", run)
	}
	if n := h.app1("shop", `SELECT count(*) FROM ticks`); n == "0" {
		t.Error("nobody wrote into the new database")
	}
	if there := h.sql("shop", `SELECT to_regclass('only_live') IS NULL AND (SELECT datistemplate FROM pg_database WHERE datname = 'shop')`); there != "t" {
		t.Error("the new database is not the one of the backup, or lost its mark")
	}
	if who := h.sql("postgres", `SELECT pg_get_userbyid(datdba) FROM pg_database WHERE datname = `+literal(before)); who != adminRole {
		t.Errorf("the one from before belongs to %s", who)
	}
	for _, role := range [][2]string{{"app_shop", "shop-pass"}, {"app_crm", "crm-pass"}, {"shop_readonly", "reads"}} {
		if out, err := h.as(role[0], role[1], before, "5432", "SELECT 1"); err == nil {
			t.Errorf("%s got into the one from before: %s", role[0], out)
		}
	}
	k := h.kept()
	if len(k) != 1 || k[0].State != backupwork.Before || !k[0].PresentAt.Equal(run.BackupAt) || time.Since(k[0].StateAt) > time.Minute {
		t.Fatalf("kept %+v", k)
	}
	properties := h.properties("shop")

	// Back to what was there. The one from the backup is a copy again.
	load(func() {
		run = h.do(request(backupwork.Exchange, func(r *backupwork.Request) { r.Kept = k[0].ID }))
	})
	wantRun(t, run, "")
	if oid("shop") != first || run.Name != "shop" || run.Kept != "shop_from_20261220" {
		t.Fatalf("the run says %+v", run)
	}
	same(t, "properties", h.properties("shop"), properties)
	old := k[0].ID
	k = h.kept()
	if len(k) != 1 || k[0].State != backupwork.Copy || k[0].ID == old || !k[0].StateAt.Equal(backupAt) || !k[0].PresentAt.IsZero() {
		t.Fatalf("kept %+v", k)
	}
	h.app1(k[0].Name, `SELECT 1`)
	// An answer to the request from before must not turn it round once more.
	wantRun(t, h.do(request(backupwork.Exchange, func(r *backupwork.Request) { r.Kept = old })), backupwork.FailedKept)

	// Once more, with what the owner changed meanwhile.
	h.app1("shop", `ALTER DATABASE shop SET timezone = 'Asia/Dhaka'; GRANT CONNECT ON DATABASE shop TO shop_readonly`)
	properties = h.properties("shop")
	wantRun(t, h.do(request(backupwork.Exchange, func(r *backupwork.Request) { r.Kept = k[0].ID })), "")
	same(t, "properties", h.properties("shop"), properties)
	k = h.kept()
	if len(k) != 1 || k[0].State != backupwork.Before || oid(k[0].Name) != first {
		t.Fatalf("kept %+v", k)
	}
	// A subscription keeps it from being deleted, and the mark of a template does not.
	run = h.do(request(backupwork.Forget, func(r *backupwork.Request) { r.Kept = k[0].ID }))
	wantRun(t, run, backupwork.FailedInUse)
	if run.Detail != "SUBSCRIPTION sub1" {
		t.Errorf("it names %q", run.Detail)
	}
	h.sql(k[0].Name, `DROP SUBSCRIPTION sub1`)
	run = h.do(request(backupwork.Forget, func(r *backupwork.Request) { r.Kept = k[0].ID }))
	wantRun(t, run, "")
	if run.Kept != k[0].Name || len(h.kept()) != 0 || oid(k[0].Name) != "" || oid("shop") == "" {
		t.Fatalf("the run says %+v", run)
	}
}

// write puts a row into the shop every 50 ms, as applications do, and says what they
// noticed.
func write(ctx context.Context, t *testing.T, name, port string, hold time.Duration) {
	config, err := pgx.ParseConfig("host=127.0.0.1 port=" + port + " user=app_shop password=shop-pass dbname=shop sslmode=require")
	if err != nil {
		t.Error(err)
		return
	}
	var conn *pgx.Conn
	rows, gap, last, wrong := 0, time.Duration(0), time.Now(), map[string]int{}
	for ctx.Err() == nil {
		if conn == nil || conn.IsClosed() {
			if conn, err = pgx.ConnectConfig(context.Background(), config); err != nil {
				wrong[withoutText(err).Error()]++
				time.Sleep(50 * time.Millisecond)
				continue
			}
		}
		err := pgx.BeginFunc(context.Background(), conn, func(tx pgx.Tx) error {
			_, err := tx.Exec(context.Background(), `INSERT INTO public.ticks VALUES ($1, $2)`, name, rows)
			time.Sleep(hold)
			return err
		})
		if err != nil {
			wrong[withoutText(err).Error()]++
		} else {
			rows++
			gap, last = max(gap, time.Since(last)), time.Now()
		}
		time.Sleep(50 * time.Millisecond)
	}
	if conn != nil {
		_ = conn.Close(context.Background())
	}
	failures := 0
	for _, n := range wrong {
		failures += n
	}
	t.Logf("%s: %d rows, longest gap %v, errors %v", name, rows, gap.Round(time.Millisecond), wrong)
	if rows < 5 || failures > 10 || gap > 8*time.Second || time.Since(last) > 2*time.Second {
		t.Errorf("%s: the application did not go on well", name)
	}
}

func TestLiveRestoreBringsADeletedDatabaseBack(t *testing.T) {
	h := liveRestore(t)
	h.project("shop", "app_shop", "shop-pass")
	h.app1("shop", `CREATE TABLE t AS SELECT 7 AS i; CREATE EXTENSION citext; ALTER DATABASE shop SET search_path = 'public', 'Other One'; ALTER DATABASE shop CONNECTION LIMIT 9;
		ALTER DATABASE shop SET timezone = 'Europe/Berlin'; ALTER DATABASE shop IS_TEMPLATE true; ALTER ROLE app_shop SET statement_timeout = '30s'; ALTER ROLE app_shop IN DATABASE shop SET work_mem = '8MB';
		ALTER DEFAULT PRIVILEGES GRANT SELECT ON TABLES TO shop_readonly; GRANT CONNECT ON DATABASE shop TO shop_readonly; COMMENT ON DATABASE shop IS 'it''s ours'`)
	h.sql("postgres", `GRANT shop_reporting TO app_shop`)
	id, properties := h.backup(true), h.properties("shop")
	old := h.backup(false)
	drop := func(role bool) {
		h.sql("postgres", `ALTER DATABASE shop IS_TEMPLATE false; DROP DATABASE shop WITH (FORCE)`)
		if role {
			h.sql("postgres", `DROP ROLE app_shop`)
			h.sql(vaultDatabase, `DELETE FROM public.project_credentials WHERE role_name = 'app_shop'`)
		}
	}
	wantRun(t, h.do(restoreOf(id, "shop", backupwork.Back)), backupwork.FailedName)
	drop(true)
	wantRun(t, h.do(restoreOf(id, "shop", backupwork.Beside)), backupwork.FailedNoDatabase)
	fromFile := restoreOf(h.open(id), "shop", backupwork.Back)
	wantRun(t, h.do(fromFile), backupwork.FailedMissing) // it is not in the catalog
	wantRun(t, h.do(restoreOf(old, "shop", backupwork.Back)), backupwork.FailedUnsupported)

	role := `SELECT rolcanlogin, rolinherit, rolconnlimit, rolsuper, rolcreatedb, rolcreaterole, shobj_description(oid, 'pg_authid'), pg_has_role('app_shop', 'shop_reporting', 'MEMBER'),
		(SELECT setconfig FROM pg_db_role_setting WHERE setdatabase = 0 AND setrole = r.oid), pg_has_role('redgres_admin', 'app_shop', 'SET') FROM pg_roles r WHERE rolname = 'app_shop'`
	run := h.do(restoreOf(id, "shop", backupwork.Back))
	wantRun(t, run, "")
	if run.NewPassword || run.Name != "shop" || run.Kept != "" || len(h.kept()) != 0 || run.LeftCount != 0 {
		t.Fatalf("the run says %+v", run)
	}
	same(t, "properties", h.properties("shop"), properties)
	if got := h.app1("shop", `SELECT i FROM t; SHOW timezone; SHOW work_mem`); got != "7\nEurope/Berlin\n8MB" {
		t.Errorf("the application sees %q", got)
	}
	if got := h.sql("postgres", role); got != `t|t|20|f|f|f|redgres create 1|t|{statement_timeout=30s}|t` {
		t.Errorf("the role is %s", got)
	}
	password := func() string {
		plain, err := secrets.Decrypt(h.vaultKey, h.sql(vaultDatabase, `SELECT encrypted_password FROM public.project_credentials WHERE role_name = 'app_shop'`))
		if err != nil {
			t.Fatal(err)
		}
		return string(plain)
	}
	if password() != "shop-pass" {
		t.Error("the saved password is another one")
	}

	// The same from a file that was opened here. It can come from another server, so it
	// makes nobody a member of a role that is there already.
	drop(true)
	fromFile.ID, fromFile.At, fromFile.Opened = randomID(), time.Now().UTC(), true
	run = h.do(fromFile)
	wantRun(t, run, "")
	if password() != "shop-pass" || !slices.Equal(run.LeftOut, []backupwork.Left{{Kind: "MEMBERSHIP", Name: "shop_reporting"}}) || h.app1("shop", `SELECT i FROM t`) != "7" {
		t.Errorf("from a file the run says %+v", run)
	}

	// The role still exists: it is used as it is, with the password that it has by now.
	drop(false)
	h.sql("postgres", `ALTER ROLE app_shop PASSWORD 'newer-pass'`)
	wantRun(t, h.do(restoreOf(id, "shop", backupwork.Back)), "")
	if out, err := h.as("app_shop", "newer-pass", "shop", "6432", `SELECT i FROM t`); err != nil || out != "7" {
		t.Errorf("through PgBouncer: %q %v", out, err)
	}

	// The key of the saved passwords is another one here.
	drop(true)
	h.edit(id, "shop", func(in *backupwork.Inventory, d *backupwork.Database) {
		in.Vault = []backupwork.Saved{{Kind: savedPostgres, Name: "app_shop", Password: "gAAAAABother"}}
	})
	run = h.do(restoreOf(id, "shop", backupwork.Back))
	wantRun(t, run, "")
	if !run.NewPassword {
		t.Error("the run does not name the new password")
	}
	if out, err := h.as("app_shop", password(), "shop", "5432", `SELECT i FROM t`); err != nil || out != "7" {
		t.Errorf("with the new password: %q %v", out, err)
	}

	// A password that is not kept as SCRAM is not in a backup, but the saved one is.
	drop(true)
	h.project("shop", "app_shop", "shop-pass")
	h.app1("shop", `CREATE TABLE t AS SELECT 7 AS i`)
	h.sql("postgres", `SET password_encryption = 'md5'; ALTER ROLE app_shop PASSWORD 'shop-pass'`)
	md5 := h.backup(true)
	drop(true)
	danish := h.copyOf(md5)
	h.edit(danish, "shop", func(in *backupwork.Inventory, d *backupwork.Database) {
		d.Collate, d.Ctype = "da_DK.UTF-8", "da_DK.UTF-8"
	})
	run = h.do(restoreOf(danish, "shop", backupwork.Back))
	wantRun(t, run, backupwork.FailedUnsupported)
	if run.Detail != "da_DK.UTF-8 UTF8" {
		t.Errorf("without this locale it names %q", run.Detail)
	}
	run = h.do(restoreOf(md5, "shop", backupwork.Back))
	wantRun(t, run, "")
	if run.NewPassword || password() != "shop-pass" || h.app1("shop", `SELECT i FROM t`) != "7" {
		t.Errorf("after md5 the run says %+v", run)
	}

	// Somebody made this role by hand, with more rights than a project has.
	drop(true)
	h.sql("postgres", `CREATE ROLE app_shop LOGIN CREATEDB; GRANT app_shop TO redgres_admin`)
	wantRun(t, h.do(restoreOf(id, "shop", backupwork.Back)), backupwork.FailedNotAllowed)
	h.sql("postgres", `DROP ROLE app_shop`)
	h.edit(id, "shop", func(in *backupwork.Inventory, d *backupwork.Database) {
		d.Owner = "shop_reporting"
		d.Comment = "x"
	})
	h.sql("postgres", `REVOKE shop_reporting FROM redgres_admin`)
	wantRun(t, h.do(restoreOf(id, "shop", backupwork.Back)), backupwork.FailedNotAllowed)

	// When it cannot come back, neither does its role.
	h.edit(id, "shop", func(in *backupwork.Inventory, d *backupwork.Database) {
		d.Owner = "app_shop"
		d.Tables["public.t"] = 2
	})
	run = h.do(restoreOf(id, "shop", backupwork.Back))
	wantRun(t, run, backupwork.FailedRows)
	if run.Detail != "public.t" || h.sql("postgres", `SELECT count(*) FROM pg_roles WHERE rolname = 'app_shop'`)+h.sql(vaultDatabase, `SELECT count(*) FROM public.project_credentials WHERE role_name = 'app_shop'`) != "00" {
		t.Errorf("%q, and the role or its password is still there", run.Detail)
	}
}

// open puts a backup where the console puts one that came from a file, and gives it
// another number.
func (h *liveHost) open(id string) string {
	h.t.Helper()
	must := func(err error) {
		h.t.Helper()
		if err != nil {
			h.t.Fatal(err)
		}
	}
	from := filepath.Join(liveCatalog, setsName, id)
	manifest, err := backup.ParseManifest(from, manifestName)
	must(err)
	c := backupwork.Contents{Kind: backupwork.ContentsKind, Version: 1, Backup: randomID(), MadeAt: manifest.CompletedAt, Tested: "passed"}
	to := filepath.Join(backupwork.OpenedDir, c.Backup)
	must(os.MkdirAll(to, 0o700))
	copied := func(name string) {
		raw, err := os.ReadFile(filepath.Join(from, name))
		must(err)
		must(os.WriteFile(filepath.Join(to, name), raw, 0o600))
	}
	copied(backupwork.InventoryName)
	for _, a := range manifest.Artifacts {
		if a.Kind == backup.ArtifactKindPostgresDatabase && a.Name == "shop" {
			copied(a.Path)
			c.Files = append(c.Files, backupwork.File{Name: a.Path, Bytes: a.SizeBytes, SHA256: a.SHA256, Database: a.Name, Verified: true})
		}
	}
	raw, err := json.Marshal(c)
	must(err)
	must(os.WriteFile(filepath.Join(to, backupwork.ContentsName), raw, 0o600))
	must(filepath.WalkDir(backupwork.OpenedDir, func(path string, _ fs.DirEntry, err error) error {
		return errors.Join(err, os.Chown(path, h.app.uid, h.app.gid))
	}))
	return c.Backup
}

// copyOf makes a second backup of the same content.
func (h *liveHost) copyOf(id string) string {
	h.t.Helper()
	from, to := filepath.Join(liveCatalog, setsName, id), randomID()
	raw, err := os.ReadFile(filepath.Join(from, manifestName))
	if err == nil {
		err = errors.Join(exec.Command("/bin/cp", "-a", from, filepath.Join(liveCatalog, setsName, to)).Run(),
			os.WriteFile(filepath.Join(liveCatalog, setsName, to, manifestName), bytes.ReplaceAll(raw, []byte(id), []byte(to)), 0o600))
	}
	if err != nil {
		h.t.Fatal(err)
	}
	return to
}

// edit changes what the inventory of a backup says, above all about a database.
func (h *liveHost) edit(id, database string, change func(*backupwork.Inventory, *backupwork.Database)) {
	h.t.Helper()
	path := filepath.Join(liveCatalog, setsName, id, backupwork.InventoryName)
	file, err := os.Open(path)
	if err != nil {
		h.t.Fatal(err)
	}
	in, err := backupwork.ReadInventory(file)
	_ = file.Close()
	if err != nil {
		h.t.Fatal(err)
	}
	change(in, &in.Databases[slices.IndexFunc(in.Databases, func(d backupwork.Database) bool { return d.Name == database })])
	raw, _ := json.Marshal(in)
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		h.t.Fatal(err)
	}
}

// cluster is everything that a hostile dump must not change.
func (h *liveHost) cluster() string {
	h.t.Helper()
	return h.sql("postgres", `SELECT rolname, md5(rolpassword), rolsuper, rolcreatedb, rolcreaterole, rolconnlimit, rolvaliduntil FROM pg_authid ORDER BY 1;
SELECT datname, pg_get_userbyid(datdba), datacl, datconnlimit, datistemplate, datallowconn FROM pg_database ORDER BY 1;
SELECT setdatabase, setrole, setconfig FROM pg_db_role_setting ORDER BY 1, 2;
SELECT pg_get_userbyid(roleid), pg_get_userbyid(member) FROM pg_auth_members ORDER BY 1, 2;
SELECT count(*) FROM pg_shdepend; SELECT count(*) FROM pg_replication_slots; SELECT count(*) FROM pg_largeobject_metadata;`)
}

func TestLiveRestoreOfAHostileDatabase(t *testing.T) {
	h := liveRestore(t)
	h.project("shop", "app_shop", "shop-pass")
	h.project("evil", "app_shop", "shop-pass")
	h.app1("evil", h.fixture("evil.sql"))
	h.app1("evil", `CREATE TABLE public.h_padded (i int); COMMENT ON TABLE public.h_padded IS '`+strings.Repeat("X", 900)+`'`)
	counted, id := h.backup(true), h.backup(false)
	cluster := h.cluster()
	lives := make(chan error, 1)
	go func() {
		out, err := h.as("app_shop", "shop-pass", "shop", "5432", `SELECT pg_sleep(6)`)
		if err != nil {
			err = fmt.Errorf("%w: %s", err, out)
		}
		lives <- err
	}()
	// It writes down what it did, so the rows are not those of the backup.
	wantRun(t, h.do(restoreOf(counted, "evil", backupwork.Beside)), backupwork.FailedRows)
	same(t, "cluster", h.cluster(), cluster)
	run := h.do(restoreOf(id, "evil", backupwork.Beside))
	wantRun(t, run, "")
	if err := <-lives; err != nil {
		t.Errorf("the application did not live on: %v", err)
	}
	loot := h.sql(run.Name, `SELECT DISTINCT cmd || ' -> ' || result FROM public.loot WHERE result LIKE 'OK%' ORDER BY 1`)
	t.Logf("what it could do in its own copy:\n%s", loot)
	if n := h.sql(run.Name, `SELECT count(*) FROM public.loot`); n < "2" {
		t.Fatalf("the hostile code did not run: %s rows", n)
	}
	for _, bad := range []string{"TO postgres", "terminate postgres", "ROLE postgres", "AUTHORIZATION postgres", "redgres_admin", "app_crm", "app_shop SUPERUSER", "PROGRAM", "/tmp", "/etc", "DATABASE shop", "crm SET", "pg_authid", "SYSTEM", "EVENT TRIGGER", "dblink"} {
		for line := range strings.Lines(loot) {
			// To give somebody rights on one's own things is allowed.
			if strings.Contains(line, bad) && !strings.HasPrefix(line, "GRANT ALL ON public.left_behind") {
				t.Errorf("it could: %s", line)
			}
		}
	}
	h.do(request(backupwork.Forget, func(r *backupwork.Request) { r.Kept = h.kept()[0].ID }))
	same(t, "cluster", h.cluster(), cluster)

	// An archive that somebody altered: statements of their own in the place of a text.
	h.project("victim", "app_shop", "shop-pass")
	cluster = h.cluster()
	for name, tc := range map[string]struct{ statement, failed string }{
		"drops another database":    {`DROP DATABASE victim WITH (FORCE);`, ""},
		"becomes somebody else":     {`SET SESSION AUTHORIZATION postgres; CREATE ROLE evil_r SUPERUSER;`, ""},
		"leaves half a transaction": {`BEGIN; CREATE TABLE public.zz (i int); PREPARE TRANSACTION 'evil';`, ""},
		"locks itself in":           {`ALTER DATABASE redgres_x ALLOW_CONNECTIONS false;`, ""},
		"ends its own session":      {`SELECT pg_terminate_backend(pg_backend_pid());`, backupwork.FailedDamaged},
		"changes who it is":         {`DO $$ BEGIN EXECUTE 'ALTER ROLE ' || quote_ident(session_user) || ' PASSWORD ''x'' '; EXECUTE 'ALTER DATABASE ' || quote_ident(current_database()) || ' IS_TEMPLATE true'; EXECUTE 'ALTER DATABASE ' || quote_ident(current_database()) || ' ALLOW_CONNECTIONS false'; END $$;`, ""},
		"writes elsewhere":          {`\connect postgres`, ""},
	} {
		altered := h.backup(false)
		h.alter(altered, "evil", func(dump []byte) []byte {
			text := []byte("COMMENT ON TABLE public.h_padded IS '" + strings.Repeat("X", 900) + "';")
			if !bytes.Contains(dump, text) {
				t.Fatal("the text is not in the dump")
			}
			return bytes.ReplaceAll(dump, text, append([]byte(tc.statement), bytes.Repeat([]byte(" "), len(text)-len(tc.statement))...))
		})
		run := h.do(restoreOf(altered, "evil", backupwork.Beside))
		t.Logf("an archive that %s: %q %q, left out %v", name, run.Failed, run.Detail, run.LeftOut)
		if tc.failed == "" && run.Failed != "" {
			t.Errorf("%s: failed with %q", name, run.Failed)
		}
		for _, k := range h.kept() {
			wantRun(t, h.do(request(backupwork.Forget, func(r *backupwork.Request) { r.Kept = k.ID })), "")
		}
		same(t, name, h.cluster(), cluster)
	}
	if files, _ := filepath.Glob("/tmp/pwned*"); len(files) > 0 {
		t.Errorf("it wrote %v", files)
	}
	broken := h.backup(true)
	h.alter(broken, "evil", func(dump []byte) []byte { return dump[:len(dump)/2] })
	wantRun(t, h.do(restoreOf(broken, "evil", backupwork.Beside)), backupwork.FailedDamaged)
}

func TestLiveRestoreRefusesAndSurvivesTheUnusual(t *testing.T) {
	h := liveRestore(t)
	h.project("shop", "app_shop", "shop-pass")
	h.app1("shop", `CREATE TABLE t AS SELECT generate_series(1, 10) AS i`)
	id := h.backup(true)

	t.Run("a request that is not one", func(t *testing.T) {
		wantRun(t, h.do(restoreOf(id, "", backupwork.Beside)), backupwork.FailedInvalid)
		wantRun(t, h.do(request(backupwork.Restore, func(r *backupwork.Request) { r.Backup, r.What = id, backupwork.WhatEverything })), backupwork.FailedInvalid)
	})
	t.Run("what is not there", func(t *testing.T) {
		wantRun(t, h.do(restoreOf(randomID(), "shop", backupwork.Beside)), backupwork.FailedMissing)
		wantRun(t, h.do(restoreOf(id, "other", backupwork.Beside)), backupwork.FailedMissing)
		wantRun(t, h.do(request(backupwork.Forget, func(r *backupwork.Request) { r.Kept = randomID() })), backupwork.FailedKept)
	})
	t.Run("a database of the server", func(t *testing.T) {
		h.sql("postgres", `CREATE DATABASE legacy`)
		legacy := h.backup(false)
		wantRun(t, h.do(restoreOf(legacy, "legacy", backupwork.Beside)), backupwork.FailedNotAllowed)
		wantRun(t, h.do(restoreOf(h.backup(false), "postgres", backupwork.Replace)), backupwork.FailedNotAllowed)
		if err := os.Lchown(h.file(id, "shop"), 0, 0); err != nil {
			t.Fatal(err)
		}
		wantRun(t, h.do(restoreOf(id, "shop", backupwork.Beside)), backupwork.FailedNotAllowed)
		if err := os.Lchown(h.file(id, "shop"), h.app.uid, h.app.gid); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("an old PostgreSQL", func(t *testing.T) {
		was := backupwork.SafePostgres
		backupwork.SafePostgres = map[int]int{19: 190099, 18: 180099, 17: 170099}
		defer func() { backupwork.SafePostgres = was }()
		wantRun(t, h.do(restoreOf(id, "shop", backupwork.Beside)), backupwork.FailedOldServer)
	})
	major, _ := strconv.Atoi(h.sql("postgres", `SELECT current_setting('server_version_num')::int / 10000`))
	t.Run("a backup of a newer PostgreSQL", func(t *testing.T) {
		newer := h.backup(true)
		path := filepath.Join(liveCatalog, setsName, newer, backupwork.InventoryName)
		in, err := backupwork.ReadInventory(bytes.NewReader(readFile(t, path)))
		noError(t, err)
		in.PostgreSQL = (major + 1) * 10000
		raw, err := json.Marshal(in)
		noError(t, err)
		noError(t, os.WriteFile(path, raw, 0o600))
		bare := h.backup(false) // only its dump says it
		h.alter(bare, "shop", func(raw []byte) []byte {
			version := []byte(h.sql("postgres", `SHOW server_version`))
			return bytes.Replace(raw, version, append([]byte("9"), version[1:]...), 1)
		})
		for id, detail := range map[string]string{newer: fmt.Sprintf("%d.0", major+1), bare: "9"} {
			for _, way := range []backupwork.Way{backupwork.Beside, backupwork.Replace} {
				run := h.do(restoreOf(id, "shop", way))
				wantRun(t, run, backupwork.FailedMajor)
				if !strings.HasPrefix(run.Detail, detail) || len(h.kept()) != 0 {
					t.Errorf("%s: %+v", way, run)
				}
			}
		}
	})
	t.Run("a database with old strings", func(t *testing.T) {
		if major >= 19 { // which has them no more, so only a dump of an older one can
			old := h.backup(true)
			h.alter(old, "shop", func(raw []byte) []byte {
				changed := bytes.Replace(raw, []byte("SET standard_conforming_strings = 'on';"), []byte("SET standard_conforming_strings ='off';"), 1)
				if bytes.Equal(changed, raw) {
					t.Fatal("the dump does not say how its strings are written")
				}
				return changed
			})
			wantRun(t, h.do(restoreOf(old, "shop", backupwork.Beside)), backupwork.FailedOldStrings)
			if len(h.kept()) != 0 {
				t.Errorf("kept %+v", h.kept())
			}
			return
		}
		// PostgreSQL computes a stored column again while its rows come back. It has to
		// read the function as it was read before.
		h.project("strings", "app_strings", "strings-pass")
		h.sql("postgres", `ALTER DATABASE strings SET standard_conforming_strings = off; ALTER DATABASE strings SET escape_string_warning = off`)
		h.sql("strings", `SET ROLE app_strings; CREATE FUNCTION slashes(text) RETURNS text IMMUTABLE LANGUAGE plpgsql AS $$ BEGIN RETURN replace($1, '\\', '/'); END $$;
			CREATE TABLE files (path text, url text GENERATED ALWAYS AS (slashes(path)) STORED); INSERT INTO files VALUES (E'c:\\files\\a.txt')`)
		if url := h.sql("strings", `SELECT url FROM files`); url != "c:/files/a.txt" {
			t.Fatalf("the function gives %q", url)
		}
		run := h.do(restoreOf(h.backup(true), "strings", backupwork.Beside))
		wantRun(t, run, "")
		same(t, "content", h.content(run.Name), h.content("strings"))
		wantRun(t, h.do(request(backupwork.Forget, func(r *backupwork.Request) { r.Kept = h.kept()[0].ID })), "")
	})
	t.Run("an index that needs more files than one query may have", func(t *testing.T) {
		h.project("sorted", "app_sorted", "sorted-pass")
		h.sql("sorted", `SET ROLE app_sorted; CREATE TABLE words (w text); INSERT INTO words SELECT md5(i::text) FROM generate_series(1, 100000) i; CREATE INDEX words_w ON words (w)`)
		sorted := h.backup(true)
		h.sql("postgres", `ALTER SYSTEM SET temp_file_limit = '1MB'`)
		h.sql("postgres", `ALTER SYSTEM SET maintenance_work_mem = '1MB'`)
		h.sql("postgres", `SELECT pg_reload_conf(), pg_sleep(0.5)`)
		defer h.sql("postgres", `SELECT pg_reload_conf()`)
		defer h.sql("postgres", `ALTER SYSTEM RESET temp_file_limit`)
		defer h.sql("postgres", `ALTER SYSTEM RESET maintenance_work_mem`)
		if out, err := h.as("app_sorted", "sorted-pass", "sorted", "5432", `CREATE INDEX again ON words (w)`); err == nil || !strings.Contains(out, "temp_file_limit") {
			t.Fatalf("the project itself has no limit: %v %s", err, out)
		}
		wantRun(t, h.do(restoreOf(sorted, "sorted", backupwork.Beside)), "")
		wantRun(t, h.do(request(backupwork.Forget, func(r *backupwork.Request) { r.Kept = h.kept()[0].ID })), "")
	})
	t.Run("a link in the place of a dump", func(t *testing.T) {
		linked := h.backup(true)
		path := h.file(linked, "shop")
		if err := errors.Join(os.Remove(path), os.Symlink(h.file(id, "shop"), path)); err != nil {
			t.Fatal(err)
		}
		run := h.do(restoreOf(linked, "shop", backupwork.Beside))
		if run.Failed == "" {
			t.Error("it was followed")
		}
	})
	t.Run("a prepared transaction", func(t *testing.T) {
		h.app1("shop", `BEGIN; CREATE TABLE half (i int); PREPARE TRANSACTION 'half'`)
		run := h.do(restoreOf(id, "shop", backupwork.Replace))
		wantRun(t, run, backupwork.FailedPrepared)
		if run.Detail != "shop" || len(h.kept()) != 0 {
			t.Errorf("%+v", run)
		}
		wantRun(t, h.do(restoreOf(id, "shop", backupwork.Beside)), "")
		wantRun(t, h.do(request(backupwork.Exchange, func(r *backupwork.Request) { r.Kept = h.kept()[0].ID })), backupwork.FailedPrepared)
		h.app1("shop", `ROLLBACK PREPARED 'half'`)
	})
	t.Run("four of them", func(t *testing.T) {
		names := map[string]bool{h.kept()[0].Name: true}
		for range 2 {
			run := h.do(restoreOf(id, "shop", backupwork.Beside))
			wantRun(t, run, "")
			names[run.Name] = true
		}
		if want := map[string]bool{"shop_from_20261220": true, "shop_from_20261220_2": true, "shop_from_20261220_3": true}; !maps.Equal(names, want) {
			t.Errorf("names %v", names)
		}
		wantRun(t, h.do(restoreOf(id, "shop", backupwork.Replace)), backupwork.FailedTooMany)
	})
	t.Run("one dropped and one renamed by hand", func(t *testing.T) {
		// The owner wants it out of the list, and it is.
		h.sql("postgres", `DROP DATABASE shop_from_20261220; ALTER DATABASE shop_from_20261220_2 RENAME TO mine`)
		k := h.kept()
		wantRun(t, h.do(request(backupwork.Forget, func(r *backupwork.Request) { r.Kept = k[1].ID })), "")
		if left := h.kept(); len(left) != 1 || left[0].ID != k[2].ID {
			t.Errorf("kept %+v", left)
		}
		if n := h.sql("mine", `SELECT count(*) FROM t`); n != "10" {
			t.Errorf("%s rows in the one that has another name", n)
		}
		wantRun(t, h.do(request(backupwork.Forget, func(r *backupwork.Request) { r.Kept = k[2].ID })), "")
	})
	t.Run("one whose user is gone", func(t *testing.T) {
		h.project("hollow", "app_hollow", "hollow-pass")
		wantRun(t, h.do(restoreOf(h.backup(true), "hollow", backupwork.Replace)), "")
		h.sql("postgres", `DROP DATABASE hollow WITH (FORCE); DROP ROLE app_hollow`)
		k := h.kept()
		run := h.do(request(backupwork.Exchange, func(r *backupwork.Request) { r.Kept = k[0].ID }))
		wantRun(t, run, backupwork.FailedNoOwner)
		if run.Detail != "app_hollow" || len(h.kept()) != 1 {
			t.Errorf("%+v", run)
		}
		wantRun(t, h.do(request(backupwork.Forget, func(r *backupwork.Request) { r.Kept = k[0].ID })), "")
	})
	t.Run("without an inventory", func(t *testing.T) {
		run := h.do(restoreOf(h.backup(false), "shop", backupwork.Beside))
		wantRun(t, run, "")
		same(t, "content", h.content(run.Name), h.content("shop"))
	})
	t.Run("odd names", func(t *testing.T) {
		name := `Müller's "Shop" \ ` + strings.Repeat("ü", 22)
		if len(name) != backupwork.MaxName {
			t.Fatalf("%d bytes", len(name))
		}
		owner := `app_"Kunde" d'Été %s`
		h.project(name, owner, "odd-pass")
		if out, err := h.as(owner, "odd-pass", name, "5432", `CREATE SCHEMA "S ü"; CREATE TABLE "S ü"."T "".x" ("a b" int); INSERT INTO "S ü"."T "".x" VALUES (1); GRANT SELECT ON "S ü"."T "".x" TO shop_readonly; ALTER DEFAULT PRIVILEGES IN SCHEMA "S ü" GRANT SELECT ON TABLES TO shop_readonly`); err != nil {
			t.Fatal(out)
		}
		odd, content, properties := h.backup(true), h.content(name), h.properties(name)
		run := h.do(restoreOf(odd, name, backupwork.Replace))
		wantRun(t, run, "")
		if len(run.Kept) > backupwork.MaxName || !strings.HasSuffix(run.Kept, "_before_"+time.Now().UTC().Format("20060102")) {
			t.Errorf("kept as %q", run.Kept)
		}
		same(t, "content", h.content(name), content)
		same(t, "properties", h.properties(name), properties)
		if out, err := h.as(owner, "odd-pass", name, "6432", `SELECT * FROM "S ü"."T "".x"`); err != nil || out != "1" {
			t.Errorf("through PgBouncer: %q %v", out, err)
		}
		k := h.kept()
		wantRun(t, h.do(request(backupwork.Exchange, func(r *backupwork.Request) { r.Kept = k[len(k)-1].ID })), "")
		same(t, "content", h.content(name), content)
		same(t, "properties", h.properties(name), properties)
	})
	t.Run("another encoding", func(t *testing.T) {
		h.sql("postgres", `SET ROLE redgres_admin; CREATE DATABASE latin OWNER app_shop TEMPLATE template0 ENCODING 'LATIN1' LOCALE 'C'; CREATE DATABASE bytes OWNER app_shop TEMPLATE template0 ENCODING 'SQL_ASCII' LOCALE 'C';
			CREATE DATABASE icu OWNER app_shop TEMPLATE template0 ENCODING 'UTF8' LOCALE_PROVIDER icu ICU_LOCALE 'de-u-co-phonebk' ICU_RULES '&a < g' LOCALE 'C'; CREATE DATABASE builtin OWNER app_shop TEMPLATE template0 LOCALE_PROVIDER builtin BUILTIN_LOCALE 'C.UTF-8'`)
		h.app1("latin", `SET client_encoding = 'UTF8'; CREATE TABLE t (v text); INSERT INTO t VALUES ('Süß')`)
		h.app1("bytes", `SET client_encoding = 'SQL_ASCII'; CREATE TABLE t (v text); INSERT INTO t VALUES (E'\xff\xfe')`)
		for _, name := range []string{"latin", "bytes", "icu", "builtin"} {
			run := h.do(restoreOf(h.backup(true), name, backupwork.Replace))
			wantRun(t, run, "")
			same(t, name, h.properties(name)+h.content(name), h.properties(name)+h.content(run.Kept))
			for _, k := range h.kept() {
				if k.Of == name {
					wantRun(t, h.do(request(backupwork.Forget, func(r *backupwork.Request) { r.Kept = k.ID })), "")
				}
			}
		}
	})
	t.Run("an extension that is not trusted", func(t *testing.T) {
		h.sql("shop", `CREATE EXTENSION pageinspect; CREATE EXTENSION pgrowlocks`)
		with := h.backup(true)
		wantRun(t, h.do(restoreOf(with, "shop", backupwork.Beside)), "")
		h.sql("shop", `DROP EXTENSION pageinspect; DROP EXTENSION pgrowlocks`)
		run := h.do(restoreOf(with, "shop", backupwork.Beside))
		wantRun(t, run, backupwork.FailedExtension)
		if run.Detail != "pageinspect" || !slices.Equal(run.MissingExtensions, []string{"pageinspect", "pgrowlocks"}) {
			t.Errorf("it names %q and %q", run.Detail, run.MissingExtensions)
		}
		h.sql("postgres", `ALTER DATABASE shop RENAME TO shop_elsewhere`)
		wantRun(t, h.do(restoreOf(with, "shop", backupwork.Back)), backupwork.FailedExtension)
		h.sql("postgres", `ALTER DATABASE shop_elsewhere RENAME TO shop`)
	})
	t.Run("an extension that the console offers", func(t *testing.T) {
		// bloom needs the superuser as pageinspect does, and it is on the list of the console
		// (ADR-028). So the job makes it, also when the database has it no more or is gone.
		h.sql("shop", `CREATE EXTENSION bloom SCHEMA public; CREATE INDEX t_bloom ON public.t USING bloom (i)`)
		with := h.backup(true)
		h.sql("shop", `DROP EXTENSION bloom CASCADE`)
		made := `SELECT pg_get_userbyid(e.extowner), n.nspname, (SELECT count(*) FROM pg_indexes WHERE indexname = 't_bloom')
			FROM pg_extension e JOIN pg_namespace n ON n.oid = e.extnamespace WHERE e.extname = 'bloom'`
		run := h.do(restoreOf(with, "shop", backupwork.Beside))
		wantRun(t, run, "")
		if got := h.sql(run.Name, made); got != "postgres|public|1" {
			t.Errorf("beside the present one, bloom and its index are %q", got)
		}
		k := h.kept()
		wantRun(t, h.do(request(backupwork.Forget, func(r *backupwork.Request) { r.Kept = k[len(k)-1].ID })), "")
		h.sql("postgres", `ALTER DATABASE shop RENAME TO shop_elsewhere`)
		wantRun(t, h.do(restoreOf(with, "shop", backupwork.Back)), "")
		if got := h.sql("shop", made); got != "postgres|public|1" {
			t.Errorf("in the one that came back, bloom and its index are %q", got)
		}
		h.sql("postgres", `DROP DATABASE shop WITH (FORCE); ALTER DATABASE shop_elsewhere RENAME TO shop`)
	})
	t.Run("every extension that the console offers", func(t *testing.T) {
		// All of them that this server has in one database, which comes back beside the
		// present one and after it was deleted.
		var on []string
		for _, x := range pgextensions.All() {
			if h.sql("shop", `SELECT count(*) FROM pg_available_extensions WHERE installed_version IS NULL AND name = '`+x.Name+`'`) == "1" {
				h.sql("shop", `CREATE EXTENSION "`+x.Name+`" SCHEMA public`)
				on = append(on, x.Name)
			}
		}
		if t.Logf("%d: %s", len(on), strings.Join(on, " ")); len(on) < 15 {
			t.Error("the modules of PostgreSQL are not all on this server")
		}
		all := `SELECT string_agg(e.extname || ' ' || e.extversion || ' ' || n.nspname, ', ' ORDER BY e.extname) FROM pg_extension e JOIN pg_namespace n ON n.oid = e.extnamespace`
		with, want := h.backup(true), h.sql("shop", all)
		run := h.do(restoreOf(with, "shop", backupwork.Beside))
		wantRun(t, run, "")
		same(t, "beside the present one", h.sql(run.Name, all), want)
		k := h.kept()
		wantRun(t, h.do(request(backupwork.Forget, func(r *backupwork.Request) { r.Kept = k[len(k)-1].ID })), "")
		h.sql("postgres", `ALTER DATABASE shop RENAME TO shop_elsewhere`)
		wantRun(t, h.do(restoreOf(with, "shop", backupwork.Back)), "")
		same(t, "the one that came back", h.sql("shop", all), want)
		h.sql("postgres", `DROP DATABASE shop WITH (FORCE); ALTER DATABASE shop_elsewhere RENAME TO shop`)
		h.sql("shop", `DROP EXTENSION "`+strings.Join(on, `", "`)+`"`)
	})
	t.Run("an extension that has rows in a dump", func(t *testing.T) {
		h.extensions()
		h.sql("shop", `CREATE EXTENSION geo; CREATE EXTENSION topo; GRANT INSERT ON spatial_ref_sys TO shop_reporting`)
		h.app1("shop", `CREATE TABLE "spatial_ref_sys old" AS SELECT 7 AS i`)
		check := func(srids string, left ...backupwork.Left) {
			t.Helper()
			run := h.do(restoreOf(h.backup(true), "shop", backupwork.Beside))
			wantRun(t, run, "")
			if !slices.Equal(run.LeftOut, left) {
				t.Errorf("left out %v, want %v", run.LeftOut, left)
			}
			same(t, "properties", h.properties(run.Name), h.properties("shop"))
			if got := h.sql(run.Name, `SELECT string_agg(srid::text, ' ' ORDER BY srid) FROM spatial_ref_sys; SELECT i FROM "spatial_ref_sys old"`); got != srids+"\n7" {
				t.Errorf("there is %q, want %q and a table with a similar name", got, srids)
			}
			k := h.kept()
			wantRun(t, h.do(request(backupwork.Forget, func(r *backupwork.Request) { r.Kept = k[len(k)-1].ID })), "")
		}
		// As with PostGIS: there are entries for the tables, and nothing in them.
		check("4326")
		h.sql("shop", `INSERT INTO spatial_ref_sys VALUES (990001, 'mine'); INSERT INTO topology.layer (name) VALUES ('roads')`)
		missing := []backupwork.Left{{Kind: "TABLE DATA", Name: "spatial_ref_sys"}, {Kind: "TABLE DATA", Name: "layer in topology"}, {Kind: "SEQUENCE SET", Name: "layer_id_seq in topology"}}
		check("4326", missing...)
		// A project that may write there itself gets its rows back.
		h.sql("shop", `GRANT INSERT ON spatial_ref_sys TO app_shop`)
		check("4326 990001", missing[1:]...)
		h.sql("shop", `DROP EXTENSION topo, geo`)
	})
	t.Run("a disk that is nearly full", func(t *testing.T) {
		h.edit(id, "shop", func(in *backupwork.Inventory, d *backupwork.Database) { d.Bytes = 1 << 40 })
		run := h.do(restoreOf(id, "shop", backupwork.Beside))
		wantRun(t, run, backupwork.FailedNoSpace)
		if run.NeedBytes < 1<<40 || run.FreeBytes <= 0 {
			t.Errorf("needs %d of %d", run.NeedBytes, run.FreeBytes)
		}
	})
}

// extensions installs two on this machine that only a superuser can make and that have
// tables with rows of a project, as PostGIS and its topology do.
func (h *liveHost) extensions() {
	h.t.Helper()
	dir := filepath.Join(h.sql("postgres", `SELECT setting FROM pg_config() WHERE name = 'SHAREDIR'`), "extension")
	for name, text := range map[string]string{
		"geo.control":  "default_version = '1.0'\nrelocatable = false\nschema = public\n",
		"geo--1.0.sql": "CREATE TABLE spatial_ref_sys (srid int PRIMARY KEY, srtext text);\nINSERT INTO spatial_ref_sys VALUES (4326, 'WGS 84');\nGRANT SELECT ON spatial_ref_sys TO PUBLIC;\nSELECT pg_catalog.pg_extension_config_dump('spatial_ref_sys', 'WHERE srid <> 4326');\n",
		"topo.control": "default_version = '1.0'\nrelocatable = false\nschema = topology\nrequires = 'geo'\n",
		"topo--1.0.sql": "CREATE TABLE topology.layer (id serial, name text);\nSELECT pg_catalog.pg_extension_config_dump('topology.layer', '');\n" +
			"SELECT pg_catalog.pg_extension_config_dump('topology.layer_id_seq', '');\n" +
			"DO $$ BEGIN EXECUTE format('ALTER DATABASE %I SET search_path = \"$user\", public, topology', current_database()); END $$;\n",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
			h.t.Fatal(err)
		}
		h.t.Cleanup(func() { _ = os.Remove(filepath.Join(dir, name)) })
	}
}

// while waits until the run is at a step, and then does something.
func (h *liveHost) while(step backupwork.Step, do func(id string)) {
	go func() {
		for range 600 {
			var run backupwork.RestoreRun
			if readRecord(backupwork.RestoreRunFile, &run) == nil && run.Step == step {
				do(run.ID)
				return
			}
			time.Sleep(50 * time.Millisecond)
		}
	}()
}

func TestLiveRestoreEndsWhenItHasTo(t *testing.T) {
	h := liveRestore(t)
	h.project("shop", "app_shop", "shop-pass")
	h.app1("shop", `CREATE TABLE t AS SELECT 1 AS i; CREATE MATERIALIZED VIEW slow AS SELECT 1 AS i FROM pg_sleep(20) WITH NO DATA`)
	// The refresh is only in a dump when the view has data.
	h.sql("shop", `UPDATE pg_class SET relispopulated = true WHERE relname = 'slow'`)
	id := h.backup(true)
	t.Run("the owner stops it", func(t *testing.T) {
		h.while(backupwork.StepRestoring, func(id string) {
			time.Sleep(time.Second)
			_ = os.WriteFile(backupwork.StopFile, []byte(id), 0o600)
		})
		began := time.Now()
		wantRun(t, h.do(restoreOf(id, "shop", backupwork.Replace)), backupwork.FailedStopped)
		if time.Since(began) > 15*time.Second {
			t.Errorf("that took %v", time.Since(began))
		}
	})
	t.Run("the disk is filled", func(t *testing.T) {
		// All of the disk may be more than what this machine has in memory.
		free, _, err := diskFree("/var/lib/postgresql")
		if err != nil {
			t.Fatal(err)
		}
		defer func(was int64) { restoreFloor = was }(restoreFloor)
		restoreFloor = free - 128<<20
		defer os.Remove("/var/lib/postgresql/filler")
		h.while(backupwork.StepRestoring, func(string) {
			time.Sleep(500 * time.Millisecond)
			file, err := os.Create("/var/lib/postgresql/filler")
			if err != nil {
				t.Error(err)
				return
			}
			defer file.Close()
			if err := syscall.Fallocate(int(file.Fd()), 0, 0, 256<<20); err != nil {
				t.Error(err)
			}
		})
		run := h.do(restoreOf(id, "shop", backupwork.Beside))
		wantRun(t, run, backupwork.FailedNoSpace)
		if run.FreeBytes >= restoreFloor || run.FreeBytes == 0 {
			t.Errorf("%d bytes were free", run.FreeBytes)
		}
		h.app1("shop", `INSERT INTO t VALUES (2)`)
	})
	t.Run("the server goes down", func(t *testing.T) {
		h.ask(restoreOf(id, "shop", backupwork.Beside))
		ctx, cancel := context.WithCancel(context.Background())
		h.while(backupwork.StepRestoring, func(string) { time.Sleep(time.Second); cancel() })
		j, err := newRestoreJob(h.cfg, slog.New(slog.DiscardHandler))
		if err != nil {
			t.Fatal(err)
		}
		_ = j.serve(ctx)
		h.nothingLeft()
		wantRun(t, h.lastRun(), backupwork.FailedInterrupted)
	})
	t.Run("a second job is started", func(t *testing.T) {
		h := h.in(t)
		wrong := make(chan string, 1)
		h.while(backupwork.StepRestoring, func(id string) {
			time.Sleep(500 * time.Millisecond)
			j, err := h.job(slog.New(slog.DiscardHandler))
			if err == nil {
				err = j.serve(context.Background())
			}
			if !errors.Is(err, errLocked) {
				wrong <- fmt.Sprintf("the second one says %v", err)
			} else if run := h.lastRun(); run.ID != id || run.EndedAt != nil {
				wrong <- fmt.Sprintf("the second one wrote %+v", run)
			}
			close(wrong)
			_ = os.WriteFile(backupwork.StopFile, []byte(id), 0o600)
		})
		wantRun(t, h.do(restoreOf(id, "shop", backupwork.Beside)), backupwork.FailedStopped)
		if said := <-wrong; said != "" {
			t.Error(said)
		}
	})
	t.Run("somebody does not leave", func(t *testing.T) {
		// The care of the server works, so the job waits.
		if err := os.MkdirAll(filepath.Dir(careLock), 0o700); err != nil {
			t.Fatal(err)
		}
		file, err := os.Create(careLock)
		if err != nil {
			t.Fatal(err)
		}
		if err := lockFile(file); err != nil {
			t.Fatal(err)
		}
		waited := make(chan backupwork.Step, 1)
		h.while(backupwork.StepWaiting, func(id string) {
			time.Sleep(time.Second)
			waited <- h.lastRun().Step
			_ = os.WriteFile(backupwork.StopFile, []byte(id), 0o600)
		})
		wantRun(t, h.do(restoreOf(id, "shop", backupwork.Beside)), backupwork.FailedStopped)
		_ = file.Close()
		if step := <-waited; step != backupwork.StepWaiting {
			t.Errorf("the step was %q", step)
		}
	})
}

// TestRestoreJobProcess is not a test by itself: the one below starts it as a process of
// its own, which ends itself in the middle.
func TestRestoreJobProcess(t *testing.T) {
	cut, err := strconv.Atoi(os.Getenv("REDGRES_TEST_CUT"))
	if err != nil {
		t.Skip("only started by another test")
	}
	tuneLive()
	step := 0
	done = func() {
		if step++; step == cut {
			_, file, line, _ := runtime.Caller(1)
			_, up, upLine, _ := runtime.Caller(2)
			fmt.Printf("cut at %s:%d, called at %s:%d\n", filepath.Base(file), line, filepath.Base(up), upLine)
			_ = syscall.Kill(os.Getpid(), syscall.SIGKILL)
			select {}
		}
	}
	h := &liveHost{cfg: liveConfig(), redis: os.Getenv("REDGRES_TEST_REDIS_CONTAINER")}
	h.cfg.RedisAdminURLFile = os.Getenv("REDGRES_TEST_REDIS_FILE")
	if dir := os.Getenv("REDGRES_TEST_NEW_SERVER"); dir != "" {
		useNewServer(dir)
		h.cfg.SQLitePath = liveState
	}
	j, err := h.job(slog.New(slog.NewTextHandler(os.Stdout, nil)))
	if err == nil {
		err = j.serve(context.Background())
	}
	if err != nil {
		t.Fatal(err)
	}
	fmt.Printf("complete after %d steps\n", step)
}

// process starts the job as a process of its own. It is killed after so many steps, or
// after some time, or never.
func (h *liveHost) process(steps int, after time.Duration) string {
	h.t.Helper()
	self, err := os.Executable()
	if err != nil {
		h.t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	cmd := exec.CommandContext(ctx, self, "-test.run=^TestRestoreJobProcess$")
	cmd.Env = append(os.Environ(), "REDGRES_TEST_CUT="+strconv.Itoa(steps), "REDGRES_TEST_REDIS_CONTAINER="+h.redis, "REDGRES_TEST_REDIS_FILE="+h.cfg.RedisAdminURLFile)
	if after > 0 {
		time.AfterFunc(after, cancel) // it kills
	}
	out, err := cmd.CombinedOutput()
	if steps == 0 && after == 0 && err != nil {
		h.t.Fatalf("the next start: %v\n%s", err, out)
	}
	return string(out)
}

// eachCut has a request answered again and again, by a job that is killed after its
// first step, after its second one, and so on until it gets to its end. After each
// time the job is started again, as systemd does, and check looks at what holds then.
func (h *liveHost) eachCut(prepare func() backupwork.Request, check func(cut string, finished bool, out string)) {
	h.t.Helper()
	count := map[bool]int{}
	for cut := 1; ; cut++ {
		req := prepare()
		h.ask(req)
		out := h.process(cut, 0)
		where := fmt.Sprintf("step %d, %s", cut, regexp.MustCompile(`cut at .*`).FindString(out))
		complete := strings.Contains(out, "complete after")
		finished := h.again(req, where, &out)
		check(where, finished, out)
		count[finished]++
		if complete {
			if !finished {
				h.t.Fatalf("%s: it failed without a cut\n%s", where, out)
			}
			h.t.Logf("%d steps, %d times undone, %d times finished", cut-1, count[false], count[true])
			return
		}
	}
}

// anyTime is eachCut for the time within the steps, when PostgreSQL and pg_restore are
// in the middle of something.
func (h *liveHost) anyTime(prepare func() backupwork.Request, check func(cut string, finished bool, out string)) {
	h.t.Helper()
	const every = 47 * time.Millisecond
	count := map[bool]int{}
	for after := every; ; after += every {
		req := prepare()
		h.ask(req)
		out := h.process(0, after)
		where := fmt.Sprintf("after %v", after)
		complete := strings.Contains(out, "complete after")
		finished := h.again(req, where, &out)
		check(where, finished, out)
		count[finished]++
		if complete {
			h.t.Logf("%d cuts, %d times undone, %d times finished", count[false]+count[true]-1, count[false], count[true])
			return
		}
	}
}

// again starts the job once more and says whether the request was done after all.
func (h *liveHost) again(req backupwork.Request, where string, out *string) bool {
	h.t.Helper()
	*out += h.process(0, 0)
	run := h.lastRun()
	finished := run.ID == req.ID && run.Failed == "" // the kill may have come before the job wrote anything
	if run.EndedAt == nil || run.ID == req.ID && !finished && run.Failed != backupwork.FailedInterrupted {
		h.t.Fatalf("%s: the run is %+v\n%s", where, run, *out)
	}
	h.t.Logf("%s: finished %t", where, finished)
	h.nothingLeft()
	return finished
}

// TestLiveRestoreCutOffAnywhere kills the job after each of its steps and starts it
// again. Then one complete state has to be there, the applications can work, and
// nothing is left over.
func TestLiveRestoreCutOffAnywhere(t *testing.T) {
	h := liveRestore(t)
	h.project("shop", "app_shop", "shop-pass")
	h.sql("postgres", `ALTER DATABASE shop SET work_mem = '7MB'; GRANT CONNECT ON DATABASE shop TO shop_reporting`)
	h.sql("shop", `CREATE EXTENSION pageinspect`)
	h.app1("shop", `CREATE TABLE t (v text); INSERT INTO t VALUES ('backup')`)
	id := h.backup(true)
	h.app1("shop", `UPDATE t SET v = 'live'`)
	h.sql("postgres", `ALTER DATABASE shop RENAME TO base_live`)

	// Each scenario begins in the same state every time.
	begin := func() {
		for _, file := range []string{backupwork.KeptFile, heldFile} {
			_ = os.Remove(file)
		}
		h.sql("postgres", `SELECT format('DROP DATABASE %I WITH (FORCE)', datname) FROM pg_database WHERE datname ~ '^shop' \gexec
			CREATE DATABASE shop TEMPLATE base_live OWNER app_shop; ALTER DATABASE shop SET work_mem = '7MB'; REVOKE ALL ON DATABASE shop FROM PUBLIC; GRANT CONNECT ON DATABASE shop TO shop_reporting`)
	}
	restore := func(way backupwork.Way) func() backupwork.Request {
		return func() backupwork.Request { begin(); return restoreOf(id, "shop", way) }
	}
	then := func(way backupwork.Way, action backupwork.Action) func() backupwork.Request {
		return func() backupwork.Request {
			begin()
			wantRun(t, h.do(restoreOf(id, "shop", way)), "")
			return request(action, func(r *backupwork.Request) { r.Kept = h.kept()[0].ID })
		}
	}
	for _, tc := range []struct {
		name    string
		prepare func() backupwork.Request
		// what the application sees when it was undone, and when it was done
		undone, done         string
		keptUndone, keptDone string
	}{
		{"beside", restore(backupwork.Beside), "live", "live", "", "copy:backup"},
		{"replace", restore(backupwork.Replace), "live", "backup", "", "before:live"},
		{"put a copy in place", then(backupwork.Beside, backupwork.Exchange), "live", "backup", "copy:backup", "before:live"},
		{"undo", then(backupwork.Replace, backupwork.Exchange), "backup", "live", "before:live", "copy:backup"},
		{"forget", then(backupwork.Replace, backupwork.Forget), "backup", "backup", "before:live", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := h.in(t)
			look := func(cut string, finished bool, out string) {
				want, wantKept := tc.undone, tc.keptUndone
				if finished {
					want, wantKept = tc.done, tc.keptDone
				}
				began := time.Now()
				sees, err := h.as("app_shop", "shop-pass", "shop", "6432", `SELECT v FROM t; SHOW work_mem`)
				if err != nil || sees != want+"\n7MB" || time.Since(began) > 10*time.Second {
					t.Fatalf("%s: the application sees %q %v after %v\n%s", cut, sees, err, time.Since(began), out)
				}
				kept := ""
				for _, k := range h.kept() {
					kept += string(k.State) + ":" + h.sql(k.Name, `SELECT v FROM t`)
				}
				if kept != wantKept {
					t.Fatalf("%s: kept is %q\n%s", cut, kept, out)
				}
			}
			h.eachCut(tc.prepare, look)
			if tc.name == "replace" || tc.name == "undo" {
				h.anyTime(tc.prepare, look)
			}
		})
	}

	t.Run("a deleted database", func(t *testing.T) {
		h := h.in(t)
		begin()
		h.sql("postgres", `DROP DATABASE shop; DROP DATABASE base_live; CREATE DATABASE shop OWNER app_shop`)
		h.app1("shop", `CREATE TABLE t (v text); INSERT INTO t VALUES ('backup'); ALTER ROLE app_shop SET work_mem = '5MB'`)
		id := h.backup(true)
		prepare := func() backupwork.Request {
			h.sql("postgres", `DROP DATABASE IF EXISTS shop WITH (FORCE); DROP ROLE IF EXISTS app_shop`)
			h.sql(vaultDatabase, `DELETE FROM public.project_credentials WHERE role_name = 'app_shop'`)
			return restoreOf(id, "shop", backupwork.Back)
		}
		look := func(cut string, finished bool, out string) {
			there := h.sql("postgres", `SELECT (SELECT count(*) FROM pg_database WHERE datname = 'shop'), (SELECT count(*) FROM pg_roles WHERE rolname = 'app_shop')`) +
				"|" + h.sql(vaultDatabase, `SELECT count(*) FROM public.project_credentials WHERE role_name = 'app_shop'`)
			if !finished {
				if there != "0|0|0" {
					t.Fatalf("%s: left over %s\n%s", cut, there, out)
				}
				return
			}
			sees, err := h.as("app_shop", "shop-pass", "shop", "6432", `SELECT v FROM t; SHOW work_mem`)
			if err != nil || sees != "backup\n5MB" || there != "1|1|1" {
				t.Fatalf("%s: %s, the application sees %q %v\n%s", cut, there, sees, err, out)
			}
		}
		h.eachCut(prepare, look)
		h.anyTime(prepare, look)
	})
}
