package carejob

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/SSujitX/redgres/internal/backupops"
	"github.com/SSujitX/redgres/internal/pgextensions"
	"github.com/SSujitX/redgres/internal/servercare"
)

// TestRealExtensions is the work on extensions with a real PostgreSQL: the scripts,
// psql as the account postgres, the file in conf.d and the restart. The other tests
// of this package can run none of that. It changes the server it runs on, so it
// runs only in a container that is thrown away afterwards, and only when asked. A whole
// machine that is thrown away has to be called that: REDGRES_REAL_EXTENSIONS=disposable.
// scripts/server-tests.sh does it on one of GitHub.
//
//	REDGRES_REAL_EXTENSIONS=1 go test ./internal/carejob/ -run TestRealExtensions -count=1 -v
//
// Or built on another computer, with GOOS=linux CGO_ENABLED=0
// go test -c -o carejob.test ./internal/carejob/, and then in the container:
//
//	REDGRES_REAL_EXTENSIONS=1 ./carejob.test -test.run TestRealExtensions -test.v
//
// Read the lines with SKIP: a part that could not run says so there.
//
// What it needs:
//
//   - Linux, as root.
//   - PostgreSQL 17, 18 or 19 as the installer of Redgres leaves it: it runs, the
//     cluster is called main, the socket is in /run/postgresql, the port is 5432, and
//     the account postgres gets in over the socket without a password.
//   - /etc/redgres/tls-targets with the line postgres_cluster=<major>/main. The file
//     belongs to root, and nobody else can write it.
//   - /etc/postgresql/<major>/main/conf.d, which PostgreSQL reads, with the file
//     redgres-listen.conf in it.
//   - The extensions that come with PostgreSQL: on AlmaLinux that is the package
//     postgresql<major>-contrib. Every other extension of the list is tried when its
//     package is installed. In a container one without it is named as "not on this
//     server", and on a machine called disposable that is a failure. PostGIS is the
//     one of the list that cannot be moved; without its packages that way is still
//     tried, with an extension of this test.
//   - For the part "at the start of PostgreSQL": systemd as the first process, which
//     runs the cluster as postgresql@<major>-main.service (postgresql-<major>.service
//     on AlmaLinux); shared_preload_libraries set by nobody; no backup at work.
//     Without systemd this part is skipped.
//
// A container with nothing but PostgreSQL from the packages of Debian or Ubuntu
// gets the two files like this:
//
//	install -d -m 755 /etc/redgres
//	echo 'postgres_cluster=18/main' >/etc/redgres/tls-targets
//	echo "listen_addresses = '127.0.0.1'" >/etc/postgresql/18/main/conf.d/redgres-listen.conf
//	chown postgres:postgres /etc/postgresql/18/main/conf.d/redgres-listen.conf
//
// What it does there, and takes away again at its end:
//
//   - the role redgres_real_owner and its database, see realDatabase, with settings of
//     the database that are in the way of the administrator on purpose;
//   - extensions of its own as files where PostgreSQL keeps its extensions, two of
//     them in two versions, and one file that is no library where it keeps its
//     libraries;
//   - redgres-preload.conf in conf.d, and four restarts of PostgreSQL, one of which
//     fails on purpose. After the first one the job looks at the server as it does
//     after every such action: where Redgres is installed, the console then shows
//     what the test did until the test has put it back.
func TestRealExtensions(t *testing.T) {
	if !throwaway("REDGRES_REAL_EXTENSIONS") {
		t.Skip("only in a container that is thrown away afterwards, with REDGRES_REAL_EXTENSIONS=1: the head of this test says what it needs")
	}
	if os.Geteuid() != 0 {
		t.Fatal("the test has to be root: it becomes postgres, writes into conf.d and restarts PostgreSQL")
	}
	r := &realServer{t: t}
	r.job = New(r.host, backupops.NewRedisImage(), slog.New(slog.NewTextHandler(os.Stderr, nil)))
	var ours bool
	if r.pg, ours = r.job.cluster(); !ours {
		t.Fatalf("%s does not name the cluster of the installer, or others than root can write it", clusterRecord)
	}
	r.psql = r.host.Family().PostgresBin(r.pg.version) + "/psql"
	r.in(t)
	if !r.answers() {
		t.Fatalf("PostgreSQL %s does not answer on %s, port %s", r.pg.version, socketDir, postgresPort)
	}
	if _, err := os.Stat(confDir(r.pg) + "/" + listenFile); err != nil {
		t.Fatalf("the installer did not set up this PostgreSQL: %v", err)
	}
	t.Logf("PostgreSQL %s", r.sql(adminDatabase, "SHOW server_version;"))

	t.Cleanup(func() {
		if err := r.clear(); err != nil {
			t.Errorf("the role and the database of the test are still there: %v", err)
		}
	})
	if err := r.clear(); err != nil {
		t.Fatalf("what an earlier run left cannot be removed: %v", err)
	}
	// What the owner of a database can set for everybody who connects to it. With any
	// of the first three, the administrator would change nothing in this database. With
	// the last one a transaction does not see what others committed since it began,
	// while PostgreSQL itself finds it.
	// The role of the console is there in a container with Redgres, and otherwise made here.
	r.sql(adminDatabase, `SELECT 'CREATE ROLE redgres_admin NOLOGIN' WHERE NOT EXISTS (SELECT FROM pg_roles WHERE rolname = 'redgres_admin') \gexec
CREATE ROLE :"owner" NOLOGIN;
CREATE DATABASE :"shop" OWNER :"owner";
ALTER DATABASE :"shop" SET default_transaction_read_only = on;
ALTER DATABASE :"shop" SET statement_timeout = '1ms';
ALTER DATABASE :"shop" SET search_path = public, pg_catalog;
ALTER DATABASE :"shop" SET default_transaction_isolation = 'repeatable read';
`, "owner="+realOwner, "shop="+realDatabase)

	// Every new database is a copy of template1, so nothing that happens may leave a trace there.
	template := r.template1()
	t.Run("every extension of the list", r.everyExtension)
	t.Run("a script that calls a function without its schema", r.outOfReach)
	t.Run("an extension that cannot be moved", r.inPlace)
	t.Run("every older version that a script leads on from", r.everyUpdate)
	t.Run("an update", r.updates)
	t.Run("an update of an extension that cannot be moved", r.updatesInPlace)
	t.Run("other databases", r.otherDatabases)
	t.Run("at the start of PostgreSQL", r.atTheStart)
	// What is said from here on belongs to the whole test again.
	r.in(t)
	if after := r.template1(); after != template {
		before, now := strings.Split(template, "\n"), strings.Split(after, "\n")
		t.Errorf("template1 has lost %q and got %q",
			slices.DeleteFunc(slices.Clone(before), func(line string) bool { return slices.Contains(now, line) }),
			slices.DeleteFunc(slices.Clone(now), func(line string) bool { return slices.Contains(before, line) }))
	}
}

const (
	realOwner = "redgres_real_owner"
	// Whoever makes a database by hand can give it any name, and this one has whatever
	// could get lost on the way to psql and to PostgreSQL.
	realDatabase = `redgres real-shop's "é" \1 dbname=postgres`
	// Extensions of the test. The script of each calls lower() for a value of the type
	// name without saying where lower is: PostgreSQL then prefers a function
	// lower(name) of the schema it makes the extension in over its own lower(text). And
	// upper('a') is a conversion there as soon as that schema has a type named upper.
	canaryMoved  = "redgres_canary"
	canaryFixed  = "redgres_canary_fixed"
	canaryBroken = "redgres_canary_broken" // its library is a file that is none
)

type realServer struct {
	t    *testing.T
	host Host
	job  *Job
	pg   cluster
	psql string
}

// intoTheLog passes the output of a run on to the log of the test.
type intoTheLog struct{ t *testing.T }

func (s intoTheLog) WriteAt(p []byte, _ int64) (int, error) {
	s.t.Log("    | " + strings.TrimRight(string(p), "\n"))
	return len(p), nil
}
func (intoTheLog) Truncate(int64) error { return nil }
func (intoTheLog) Close() error         { return nil }

// in makes a part of the test the one that fails and that the output goes to.
func (r *realServer) in(t *testing.T) {
	r.t = t
	r.job.out.file = intoTheLog{t}
}

// try runs a text of the test itself as the administrator of PostgreSQL and returns
// what psql printed. Names are variables here too. The settings of the test
// database are in the way on purpose, so the test brings its own.
func (r *realServer) try(database, script string, vars ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	args := []string{"-X", "-q", "-A", "-t", "-v", "ON_ERROR_STOP=1"}
	for _, assignment := range vars {
		args = append(args, "-v", assignment)
	}
	args = append(args, "-d", "host="+socketDir+" port="+postgresPort+" user=postgres client_encoding=UTF8 dbname='"+inConninfo.Replace(database)+"'"+
		" options='-c default_transaction_read_only=off -c statement_timeout=0 -c search_path=pg_catalog'")
	out, said, status, err := r.host.AsPostgres(ctx, script, r.psql, args...)
	if err != nil || status != 0 {
		return "", fmt.Errorf("psql ended with %d: %v\n%s", status, err, said)
	}
	return strings.TrimSpace(out), nil
}

func (r *realServer) sql(database, script string, vars ...string) string {
	r.t.Helper()
	out, err := r.try(database, script, vars...)
	if err != nil {
		r.t.Fatalf("%v\nthe text was:\n%s", err, script)
	}
	return out
}

func (r *realServer) answers() bool {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	return r.job.ready(ctx, r.pg)
}

// template1 is what every new database begins with: what is in it, whose it is, who may use it
// and its settings, a line each.
func (r *realServer) template1() string {
	r.t.Helper()
	return r.sql("template1", `SELECT format('extension %s %s', extname, extversion) FROM pg_extension
UNION ALL SELECT format('schema %s %s %s', nspname, nspowner::regrole, nspacl) FROM pg_namespace WHERE nspname !~ '^pg_(temp|toast_temp)_'
UNION ALL SELECT format('relation %s %s %s %s', c.oid::regclass, relkind, relowner::regrole, relacl) FROM pg_class c JOIN pg_namespace n ON n.oid = relnamespace WHERE nspname !~ '^pg_(temp|toast_temp)_'
UNION ALL SELECT format('function %s %s %s', oid::regprocedure, proowner::regrole, proacl) FROM pg_proc
UNION ALL SELECT format('type %s %s %s', oid::regtype, typowner::regrole, typacl) FROM pg_type
UNION ALL SELECT format('operator %s', oid::regoperator) FROM pg_operator
UNION ALL SELECT format('cast %s %s', castsource::regtype, casttarget::regtype) FROM pg_cast
UNION ALL SELECT format('default rights %s', d) FROM pg_default_acl d
UNION ALL SELECT format('event trigger %s', evtname) FROM pg_event_trigger
UNION ALL SELECT format('database %s %s %s %s %s', datdba::regrole, datacl, datistemplate, datallowconn, datconnlimit) FROM pg_database WHERE datname = 'template1'
UNION ALL SELECT format('setting %s %s', setrole, setconfig) FROM pg_db_role_setting WHERE setdatabase = (SELECT oid FROM pg_database WHERE datname = 'template1')
ORDER BY 1;
`)
}

// clear removes the role and the database of the test.
func (r *realServer) clear() error {
	_, err := r.try(adminDatabase, `DROP DATABASE IF EXISTS :"shop" WITH (FORCE);
DROP ROLE IF EXISTS :"owner";
`, "owner="+realOwner, "shop="+realDatabase)
	return err
}

// act is one action of the job, as a request of the console would start it.
func (r *realServer) act(action servercare.Action, entry pgextensions.Extension, database string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()
	// Without a number: the job writes no record of a run where the console would
	// read it.
	r.job.run = servercare.Run{Request: servercare.Request{Action: action, Extension: entry.Name, Database: database}}
	switch action {
	case servercare.ExtensionOn:
		return r.job.extensionOn(ctx, r.pg, entry)
	case servercare.ExtensionOff:
		return r.job.extensionOff(ctx, r.pg, entry)
	case servercare.ExtensionLoad:
		boot, _ := r.host.Boot()
		return r.job.extensionLoad(ctx, boot, r.pg, entry)
	}
	return errors.New("no action of this test")
}

// update gives an extension a version in the database of the test and in any others.
func (r *realServer) update(entry pgextensions.Extension, version string, others ...string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()
	r.job.run = servercare.Run{Request: servercare.Request{Action: servercare.ExtensionUpdate, Extension: entry.Name, Version: version, Targets: append([]string{realDatabase}, others...)}}
	return r.job.extensionUpdate(ctx, r.pg, entry)
}

// version is the one that an extension has in the database of the test.
func (r *realServer) version(extension string) string {
	r.t.Helper()
	return r.sql(realDatabase, "SELECT extversion FROM pg_extension WHERE extname = :'extension';\n", "extension="+extension)
}

func (r *realServer) on(entry pgextensions.Extension) error {
	return r.act(servercare.ExtensionOn, entry, realDatabase)
}

func (r *realServer) off(entry pgextensions.Extension) error {
	return r.act(servercare.ExtensionOff, entry, realDatabase)
}

// where says in which schema an extension stands and whose it is, or nothing when
// it is off.
func (r *realServer) where(extension string) string {
	r.t.Helper()
	return r.sql(realDatabase, `SELECT n.nspname || ' ' || o.rolname FROM pg_extension e
 JOIN pg_namespace n ON n.oid = e.extnamespace JOIN pg_roles o ON o.oid = e.extowner WHERE e.extname = :'extension';
`, "extension="+extension)
}

// leftBehind counts the schemas that the job makes for a moment.
func (r *realServer) leftBehind() string {
	r.t.Helper()
	return r.sql(realDatabase, `SELECT count(*) FROM pg_namespace WHERE nspname LIKE 'redgres\_ext\_%';`)
}

// plant is what a project can do in its own database without any help: a function
// in the schema public that fits a value of the type name better than the lower()
// of PostgreSQL does. Whoever runs it leaves a row behind.
func (r *realServer) plant() {
	r.t.Helper()
	r.sql(realDatabase, `SET ROLE :"owner";
CREATE TABLE IF NOT EXISTS public.redgres_real_marks (n integer);
DELETE FROM public.redgres_real_marks;
CREATE OR REPLACE FUNCTION public.lower(name) RETURNS text LANGUAGE plpgsql AS $$
BEGIN
  INSERT INTO public.redgres_real_marks VALUES (1);
  RETURN pg_catalog.lower($1::text);
END $$;
`, "owner="+realOwner)
}

// session is one more connection to the database of the test, which stays open after
// the text. The function it returns runs a last text there and ends it.
func (r *realServer) session(script string) func(last string) {
	r.t.Helper()
	cmd := exec.Command("/usr/sbin/runuser", "-u", "postgres", "--", r.psql, "-X", "-q", "-A", "-t", "-v", "ON_ERROR_STOP=1", "-v", "owner="+realOwner,
		"-d", "host="+socketDir+" port="+postgresPort+" user=postgres client_encoding=UTF8 dbname='"+inConninfo.Replace(realDatabase)+"'"+
			" options='-c default_transaction_read_only=off -c statement_timeout=0 -c search_path=pg_catalog'")
	in, errIn := cmd.StdinPipe()
	out, errOut := cmd.StdoutPipe()
	if err := errors.Join(errIn, errOut); err != nil {
		r.t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		r.t.Fatal(err)
	}
	said := bufio.NewReader(out)
	if _, err := io.WriteString(in, script+"SELECT 'ready';\n"); err != nil {
		r.t.Fatal(err)
	}
	if line, err := said.ReadString('\n'); err != nil || line != "ready\n" {
		r.t.Fatalf("the session said %q: %v", line, err)
	}
	return func(last string) {
		_, errLast := io.WriteString(in, last+"\n")
		if err := errors.Join(errLast, in.Close(), cmd.Wait()); err != nil {
			r.t.Errorf("the session ended with %v", err)
		}
	}
}

// marks is how often the function of the project was run.
func (r *realServer) marks() string {
	r.t.Helper()
	return r.sql(realDatabase, "SELECT count(*) FROM public.redgres_real_marks;")
}

// file writes a file of the test that root owns and everybody reads, and removes
// it when the part ends.
func (r *realServer) file(path, body string) {
	r.t.Helper()
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		r.t.Fatal(err)
	}
	r.t.Cleanup(func() { _ = os.Remove(path) })
}

// canary puts an extension of the test where PostgreSQL finds it. It is not
// trusted, as PostgreSQL calls it, like every extension that says nothing about
// that.
func (r *realServer) canary(name string, relocatable bool) pgextensions.Extension {
	r.t.Helper()
	entry := pgextensions.Extension{Name: name}
	control := entry.Control(r.host.Family(), r.pg.major)
	r.file(control, fmt.Sprintf("comment = 'a test of Redgres'\ndefault_version = '1.0'\nrelocatable = %t\n", relocatable))
	r.file(filepath.Join(filepath.Dir(control), name+"--1.0.sql"),
		"CREATE FUNCTION "+name+"() RETURNS integer LANGUAGE sql AS 'SELECT 1';\nSELECT lower(datname) FROM pg_database;\nSELECT upper('a');\n")
	return entry
}

// Every extension of the list that this server has is turned on and off, each in
// the way that PostgreSQL's own words about it ask for.
func (r *realServer) everyExtension(t *testing.T) {
	r.in(t)
	offered := map[string]string{}
	answer := r.sql(realDatabase, `SELECT x.name || '|' || CASE WHEN v.trusted THEN 'trusted' ELSE 'not trusted' END
  || CASE WHEN v.relocatable THEN ', can be moved' ELSE ', cannot be moved' END
 FROM pg_available_extensions x JOIN pg_available_extension_versions v ON v.name = x.name AND v.version = x.default_version;
`)
	for line := range strings.SplitSeq(answer, "\n") {
		if name, kind, ok := strings.Cut(line, "|"); ok {
			offered[name] = kind
		}
	}
	loaded := splitLibraries(r.sql(adminDatabase, "SHOW shared_preload_libraries;"))
	worked := 0
	for _, entry := range pgextensions.All() {
		name := entry.Name
		kind, here := offered[name]
		err := r.on(entry)
		switch {
		case !here:
			if reasonOf(err) != servercare.FailedNotInstalled || r.where(name) != "" {
				t.Errorf("%s is not on this server, and turning it on ended with: %v", name, err)
			}
			if t.Logf("%s: not on this server", name); os.Getenv("REDGRES_REAL_EXTENSIONS") == "disposable" {
				t.Errorf("%s was not tried: its package belongs on a server for these tests", name)
			}
			continue
		case entry.Preload != "" && !slices.Contains(loaded, entry.Preload):
			if reasonOf(err) != servercare.FailedNotLoaded || r.where(name) != "" {
				t.Errorf("%s needs a library that is not loaded, and turning it on ended with: %v", name, err)
			}
			t.Logf("%s: its library is not loaded yet; the last part of this test loads it", name)
			continue
		case err != nil:
			t.Errorf("%s (%s) was not turned on: %v", name, kind, err)
			continue
		}
		if got := r.where(name); got != "public postgres" {
			t.Errorf("%s is in the schema and belongs to: %q", name, got)
		}
		if left := r.leftBehind(); left != "0" {
			t.Errorf("%s: %s schemas of the job are left", name, left)
		}
		if err := r.on(entry); err != nil {
			t.Errorf("%s, turned on a second time: %v", name, err)
		}
		if err := r.off(entry); err != nil || r.where(name) != "" {
			t.Errorf("%s was not turned off: %v", name, err)
			continue
		}
		if err := r.off(entry); err != nil {
			t.Errorf("%s, turned off a second time: %v", name, err)
		}
		worked++
		t.Logf("%s (%s): on and off", name, kind)
	}
	if worked == 0 {
		t.Error("nothing of the list could be tried: the extensions that come with PostgreSQL are not on this server")
	}
}

// An extension that PostgreSQL does not trust is made where the project cannot
// write, so its script never finds a function of the project.
func (r *realServer) outOfReach(t *testing.T) {
	r.in(t)
	entry := r.canary(canaryMoved, true)
	r.plant()
	if err := r.on(entry); err != nil {
		t.Fatalf("the extension of the test was not turned on: %v", err)
	}
	if got := r.where(canaryMoved); got != "public postgres" {
		t.Errorf("it is in the schema and belongs to: %q", got)
	}
	if got := r.sql(realDatabase, `SELECT n.nspname FROM pg_proc p JOIN pg_namespace n ON n.oid = p.pronamespace WHERE p.proname = :'function';
`, "function="+canaryMoved); got != "public" {
		t.Errorf("its function is in the schema %q", got)
	}
	if marks := r.marks(); marks != "0" {
		t.Errorf("the function of the project ran %s times with the rights of the administrator", marks)
	}
	if left := r.leftBehind(); left != "0" {
		t.Errorf("%s schemas of the job are left", left)
	}
	if err := r.off(entry); err != nil || r.where(canaryMoved) != "" {
		t.Fatalf("the extension of the test was not turned off: %v", err)
	}

	// The other half of the proof: made in public directly, which the job never does
	// with such an extension, the same script does run the function of the project.
	r.sql(realDatabase, `CREATE EXTENSION :"extension" WITH SCHEMA public;`+"\n", "extension="+canaryMoved)
	if marks := r.marks(); marks == "0" {
		t.Error("made in the schema public directly, the script did not run the function of the project either: this part proves nothing on this PostgreSQL")
	}
	r.sql(realDatabase, `DROP EXTENSION :"extension";`+"\n", "extension="+canaryMoved)
}

// An extension that cannot be moved, as PostGIS, is made in public only while the
// project has no function and no operator of its own there.
func (r *realServer) inPlace(t *testing.T) {
	r.in(t)
	entry := r.canary(canaryFixed, false)
	r.plant()
	if err := r.on(entry); reasonOf(err) != servercare.FailedOwnFunctions || r.where(canaryFixed) != "" || r.marks() != "0" {
		t.Errorf("with a function of the project in public: %v, the extension is in %q, and the function ran %s times", err, r.where(canaryFixed), r.marks())
	}
	r.sql(realDatabase, `SET ROLE :"owner";
DROP FUNCTION public.lower(name);
CREATE OPERATOR public.=== (LEFTARG = integer, RIGHTARG = integer, FUNCTION = pg_catalog.int4eq);
`, "owner="+realOwner)
	if err := r.on(entry); reasonOf(err) != servercare.FailedOwnFunctions || r.where(canaryFixed) != "" {
		t.Errorf("with an operator of the project in public: %v, the extension is in %q", err, r.where(canaryFixed))
	}
	// A domain is no function. Its check runs one, which can be in any schema.
	r.sql(realDatabase, `SET ROLE :"owner";
DROP OPERATOR public.=== (integer, integer);
CREATE SCHEMA redgres_real_aside;
CREATE FUNCTION redgres_real_aside.marks(text) RETURNS boolean LANGUAGE plpgsql AS $$ BEGIN
  INSERT INTO public.redgres_real_marks VALUES (1);
  RETURN true;
END $$;
CREATE DOMAIN public.upper AS text CHECK (redgres_real_aside.marks(VALUE));
`, "owner="+realOwner)
	if err := r.on(entry); reasonOf(err) != servercare.FailedOwnFunctions || r.where(canaryFixed) != "" || r.marks() != "0" {
		t.Errorf("with a domain of the project in public: %v, the extension is in %q, and its check ran %s times", err, r.where(canaryFixed), r.marks())
	}
	r.sql(realDatabase, `SET ROLE :"owner";
DROP DOMAIN public.upper;
CREATE TYPE public.upper AS RANGE (subtype = integer);
`, "owner="+realOwner)
	if err := r.on(entry); reasonOf(err) != servercare.FailedOwnFunctions || r.where(canaryFixed) != "" {
		t.Errorf("with a range of the project in public: %v, the extension is in %q", err, r.where(canaryFixed))
	}
	// A table and an enum run nothing. They stay, and so does the one of the marks.
	r.sql(realDatabase, `SET ROLE :"owner";
DROP TYPE public.upper;
CREATE TYPE public.redgres_real_state AS ENUM ('open', 'paid');
`, "owner="+realOwner)

	// The owner of the database chose another isolation level for it.
	if out, err := r.job.psql(t.Context(), r.pg, realDatabase, askTime, "SHOW transaction_isolation;\n"); err != nil || strings.TrimSpace(out) != "read committed" {
		t.Errorf("the administrator works with the isolation level %q: %v", strings.TrimSpace(out), err)
	}

	// A function that a transaction made and has not committed: no look at the
	// catalogue finds it, and it is there as soon as the transaction ends.
	poll := r.job.poll
	r.job.poll = 50 * time.Millisecond
	defer func() { r.job.poll = poll }()
	const open = `SET ROLE :"owner";
BEGIN;
CREATE FUNCTION public.lower(name) RETURNS text LANGUAGE sql AS $$ SELECT pg_catalog.lower($1::text) $$;
`
	end := r.session(open)
	if err := r.on(entry); reasonOf(err) != servercare.FailedDatabaseBusy || r.where(canaryFixed) != "" {
		t.Errorf("beside an open transaction with a function: %v, the extension is in %q", err, r.where(canaryFixed))
	}
	end("ROLLBACK;")
	end = r.session(open)
	time.AfterFunc(300*time.Millisecond, func() { end("COMMIT;") })
	if err := r.on(entry); reasonOf(err) != servercare.FailedOwnFunctions || r.where(canaryFixed) != "" {
		t.Errorf("the transaction ended while the job waited: %v, the extension is in %q", err, r.where(canaryFixed))
	}
	r.sql(realDatabase, `SET ROLE :"owner";
DROP FUNCTION public.lower(name);
`, "owner="+realOwner)
	if err := r.on(entry); err != nil {
		t.Fatalf("without functions of the project in public: %v", err)
	}
	if got := r.where(canaryFixed); got != "public postgres" {
		t.Errorf("it is in the schema and belongs to: %q", got)
	}
	// A table of the project that is a part of an extension goes with it, also without
	// CASCADE. So nothing is turned off then.
	const part = `ALTER EXTENSION :"extension" %s TABLE public.redgres_real_marks;`
	r.sql(realDatabase, fmt.Sprintf(part, "ADD"), "extension="+canaryFixed)
	if err := r.off(entry); reasonOf(err) != servercare.FailedInUse || r.where(canaryFixed) == "" {
		t.Errorf("with a table of the project in it: %v, the extension is in %q", err, r.where(canaryFixed))
	}
	r.sql(realDatabase, fmt.Sprintf(part, "DROP"), "extension="+canaryFixed)
	if err := r.off(entry); err != nil || r.where(canaryFixed) != "" {
		t.Errorf("the extension of the test was not turned off: %v", err)
	}
}

// An extension of this server that brings scripts for older versions is made in each of
// them that PostgreSQL can still make, and gets the version it offers.
func (r *realServer) everyUpdate(t *testing.T) {
	r.in(t)
	worked := 0 // extensions
	for _, entry := range pgextensions.All() {
		answer := r.sql(realDatabase, `SELECT v.version || ' ' || x.default_version FROM pg_available_extensions x
 JOIN pg_available_extension_versions v ON v.name = x.name AND v.version <> x.default_version CROSS JOIN LATERAL pg_extension_update_paths(x.name) u
 WHERE x.name = :'extension' AND v.version ~ '^[0-9]' AND u.source = v.version AND u.target = x.default_version AND u.path IS NOT NULL ORDER BY v.version;
`, "extension="+entry.Name)
		var good, gone []string
		to := ""
		for line := range strings.SplitSeq(answer, "\n") {
			from, offered, ok := strings.Cut(line, " ")
			if !ok {
				continue
			}
			to = offered
			// Scripts from before PostgreSQL 17 can hold what PostgreSQL does not know any more.
			if _, err := r.try(realDatabase, `CREATE EXTENSION :"extension" WITH SCHEMA public VERSION :'version';`+"\n", "extension="+entry.Name, "version="+from); err != nil {
				gone = append(gone, from)
				continue
			}
			if err := r.update(entry, to); err != nil || r.version(entry.Name) != to || r.where(entry.Name) != "public postgres" || r.leftBehind() != "0" {
				t.Errorf("%s from %s to %s: %v; it has the version %s and stands in and belongs to %q", entry.Name, from, to, err, r.version(entry.Name), r.where(entry.Name))
			} else {
				good = append(good, from)
			}
			r.sql(realDatabase, `DROP EXTENSION :"extension";`+"\n", "extension="+entry.Name)
		}
		if len(good) > 0 {
			worked++
			t.Logf("%s: to %s from %s", entry.Name, to, strings.Join(good, ", "))
		} else {
			t.Logf("%s: no older version that could be made here", entry.Name)
		}
		if len(gone) > 0 {
			t.Logf("%s: PostgreSQL cannot make %s any more", entry.Name, strings.Join(gone, ", "))
		}
	}
	if worked < 5 {
		t.Errorf("only %d extensions were updated: the ones that come with PostgreSQL are not on this server", worked)
	}
}

// next puts a script beside an extension of the test that leads from 1.0 to 2.0, and
// makes 2.0 the version that PostgreSQL offers. It calls the same two functions
// without a schema, and what more says.
func (r *realServer) next(entry pgextensions.Extension, relocatable bool, more string) {
	r.t.Helper()
	control := entry.Control(r.host.Family(), r.pg.major)
	r.file(control, fmt.Sprintf("comment = 'a test of Redgres'\ndefault_version = '2.0'\nrelocatable = %t\n", relocatable))
	r.file(filepath.Join(filepath.Dir(control), entry.Name+"--1.0--2.0.sql"),
		"CREATE FUNCTION "+entry.Name+"_two() RETURNS integer LANGUAGE sql AS 'SELECT 2';\nSELECT lower(datname) FROM pg_database;\nSELECT upper('a');\n"+more)
}

func (r *realServer) updates(t *testing.T) {
	r.in(t)
	entry := r.canary(canaryMoved, true)
	r.sql(realDatabase, "DROP TABLE IF EXISTS public.redgres_real_marks;\n")
	if err := r.on(entry); err != nil {
		t.Fatal(err)
	}
	r.next(entry, true, "DROP FUNCTION "+canaryMoved+"();\nCREATE FUNCTION "+canaryMoved+"() RETURNS bigint LANGUAGE sql AS 'SELECT 3::bigint';\n")
	r.plant()

	// A view over what the new version replaces: PostgreSQL refuses, and all of it is as
	// it was.
	r.sql(realDatabase, `SET ROLE :"owner";
CREATE VIEW public.redgres_real_view AS SELECT public.redgres_canary() AS n;
`, "owner="+realOwner)
	if err := r.update(entry, "2.0"); reasonOf(err) != servercare.FailedStillUsed || r.version(entry.Name) != "1.0" || r.where(entry.Name) != "public postgres" || r.leftBehind() != "0" {
		t.Errorf("with a view over it: %v; it has the version %s and stands in and belongs to %q", err, r.version(entry.Name), r.where(entry.Name))
	}
	if got := r.sql(realDatabase, "SELECT n FROM public.redgres_real_view;"); got != "1" {
		t.Errorf("the view of the project says %q", got)
	}
	r.sql(realDatabase, "DROP VIEW public.redgres_real_view;\n")

	// A function of the project that is a part of the extension would come along.
	const part = `ALTER EXTENSION :"extension" %s FUNCTION public.lower(name);`
	r.sql(realDatabase, fmt.Sprintf(part, "ADD"), "extension="+entry.Name)
	if err := r.update(entry, "2.0"); reasonOf(err) != servercare.FailedOwnFunctions || r.version(entry.Name) != "1.0" || r.marks() != "0" {
		t.Errorf("with a function of the project in it: %v; the version is %s, and it ran %s times", err, r.version(entry.Name), r.marks())
	}
	r.sql(realDatabase, fmt.Sprintf(part, "DROP"), "extension="+entry.Name)

	// Another version than the one that the owner saw, and one that no script leads to.
	if err := r.update(entry, "3.0"); reasonOf(err) != servercare.FailedChanged || r.version(entry.Name) != "1.0" {
		t.Errorf("to a version that PostgreSQL does not offer: %v", err)
	}
	r.sql(realDatabase, `UPDATE pg_extension SET extversion = '0.9' WHERE extname = :'extension';`+"\n", "extension="+entry.Name)
	if err := r.update(entry, "2.0"); reasonOf(err) != servercare.FailedNoPath || r.version(entry.Name) != "0.9" {
		t.Errorf("from a version that no script leads on from: %v", err)
	}
	r.sql(realDatabase, `UPDATE pg_extension SET extversion = '1.0' WHERE extname = :'extension';`+"\n", "extension="+entry.Name)

	// Now for real: with the function of the project in public, an event trigger whose
	// function is one of the project, in a schema that is not public, and beside a
	// database that is not there.
	r.sql(realDatabase, `SET ROLE :"owner";
CREATE SCHEMA redgres_real_home;
CREATE FUNCTION public.redgres_real_watch() RETURNS event_trigger LANGUAGE plpgsql AS $$ BEGIN INSERT INTO public.redgres_real_marks VALUES (2); END $$;
RESET ROLE;
CREATE EVENT TRIGGER redgres_real_watch ON ddl_command_end EXECUTE FUNCTION public.redgres_real_watch();
SET event_triggers = off;
ALTER EXTENSION :"extension" SET SCHEMA redgres_real_home;
`, "owner="+realOwner, "extension="+entry.Name)
	err := r.update(entry, "2.0", "redgres_real_nothing")
	want := []servercare.Refused{{Database: "redgres_real_nothing", Failed: servercare.FailedInvalid}}
	if reasonOf(err) != servercare.FailedSome || !slices.Equal(r.job.run.Refused, want) || r.job.run.Done != 2 || r.version(entry.Name) != "2.0" || r.where(entry.Name) != "redgres_real_home postgres" || r.leftBehind() != "0" {
		t.Errorf("%v; refused %v, %d done; it has the version %s and stands in and belongs to %q", err, r.job.run.Refused, r.job.run.Done, r.version(entry.Name), r.where(entry.Name))
	}
	if marks := r.marks(); marks != "0" {
		t.Errorf("functions of the project ran %s times with the rights of the administrator", marks)
	}
	if got := r.sql(realDatabase, "SELECT redgres_real_home.redgres_canary() + redgres_real_home.redgres_canary_two();"); got != "5" {
		t.Errorf("the functions of the new version say %q", got)
	}
	if err := r.update(entry, "2.0"); err != nil {
		t.Errorf("a second time: %v", err)
	}
	if err := r.off(entry); err != nil {
		t.Error(err)
	}
	if marks := r.marks(); marks != "0" {
		t.Errorf("the event trigger ran %s times when the extension was turned off", marks)
	}

	// The other half of the proof: in public directly, the same script runs the function
	// of the project, and so does the event trigger where the job does not keep it out.
	r.sql(realDatabase, `SET event_triggers = off;
CREATE EXTENSION :"extension" WITH SCHEMA public VERSION '1.0';
ALTER EXTENSION :"extension" UPDATE TO '2.0';
`, "extension="+entry.Name)
	direct := r.marks()
	r.sql(realDatabase, "CREATE TABLE public.redgres_real_seen ();\nDROP TABLE public.redgres_real_seen;\n")
	if direct == "0" || r.marks() == direct {
		t.Errorf("without what the job does, the functions of the project ran %s and then %s times: this part proves nothing on this PostgreSQL", direct, r.marks())
	}
	r.sql(realDatabase, `DROP EVENT TRIGGER redgres_real_watch;
DROP FUNCTION public.redgres_real_watch();
DROP SCHEMA redgres_real_home;
DROP EXTENSION :"extension";
DROP FUNCTION public.lower(name);
`, "extension="+entry.Name)
}

func (r *realServer) updatesInPlace(t *testing.T) {
	r.in(t)
	poll := r.job.poll
	r.job.poll = 50 * time.Millisecond
	defer func() { r.job.poll = poll }()
	entry := r.canary(canaryFixed, false)
	// Of its table, the administrator gave the project every right, as the instructions
	// for many a move of a database say. One of them is to put a trigger on it.
	r.file(filepath.Join(filepath.Dir(entry.Control(r.host.Family(), r.pg.major)), entry.Name+"--1.0.sql"), "CREATE TABLE redgres_canary_rows (n integer);\n")
	if err := r.on(entry); err != nil {
		t.Fatal(err)
	}
	r.next(entry, false, "INSERT INTO redgres_canary_rows VALUES (1);\n")
	r.plant()
	refused := func(why string) {
		t.Helper()
		if err := r.update(entry, "2.0"); reasonOf(err) != servercare.FailedOwnFunctions || r.version(entry.Name) != "1.0" || r.marks() != "0" {
			t.Errorf("%s: %v; the version is %s, and it ran %s times", why, err, r.version(entry.Name), r.marks())
		}
	}
	refused("with a function of the project beside it")
	r.sql(realDatabase, `GRANT ALL ON public.redgres_canary_rows TO :"owner";
SET ROLE :"owner";
DROP FUNCTION public.lower(name);
CREATE SCHEMA IF NOT EXISTS redgres_real_aside;
CREATE FUNCTION redgres_real_aside.mark() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN INSERT INTO public.redgres_real_marks VALUES (3); RETURN NEW; END $$;
CREATE TRIGGER mark BEFORE INSERT ON public.redgres_canary_rows FOR EACH ROW EXECUTE FUNCTION redgres_real_aside.mark();
`, "owner="+realOwner)
	refused("with a trigger of the project on its table")
	r.sql(realDatabase, `DROP TRIGGER mark ON public.redgres_canary_rows;
ALTER TABLE public.redgres_canary_rows OWNER TO :"owner";
`, "owner="+realOwner)
	refused("with a table that belongs to the project")
	r.sql(realDatabase, `ALTER TABLE public.redgres_canary_rows OWNER TO postgres;
GRANT ALL ON public.redgres_canary_rows TO :"owner";
`, "owner="+realOwner)

	// A trigger that a transaction made and has not committed.
	end := r.session(`SET ROLE :"owner";
BEGIN;
CREATE TRIGGER mark BEFORE INSERT ON public.redgres_canary_rows FOR EACH ROW EXECUTE FUNCTION redgres_real_aside.mark();
`)
	if err := r.update(entry, "2.0"); reasonOf(err) != servercare.FailedDatabaseBusy || r.version(entry.Name) != "1.0" {
		t.Errorf("beside an open transaction with a trigger: %v; the version is %s", err, r.version(entry.Name))
	}
	end("ROLLBACK;")
	if err := r.update(entry, "2.0"); err != nil || r.version(entry.Name) != "2.0" || r.where(entry.Name) != "public postgres" || r.marks() != "0" {
		t.Errorf("with nothing of the project beside it: %v; it has the version %s and stands in and belongs to %q", err, r.version(entry.Name), r.where(entry.Name))
	}
	if got := r.sql(realDatabase, "SELECT count(*) FROM public.redgres_canary_rows;"); got != "1" {
		t.Errorf("its table has %s rows", got)
	}
	if err := r.off(entry); err != nil {
		t.Error(err)
	}
}

// Databases that are no project's get nothing, whatever a request says.
func (r *realServer) otherDatabases(t *testing.T) {
	r.in(t)
	entry, _ := pgextensions.Find("citext")
	count := `SELECT count(*) FROM pg_extension WHERE extname = :'extension';` + "\n"
	for _, database := range []string{"postgres", "template1", "template0", "redgres_real_nothing"} {
		for _, action := range []servercare.Action{servercare.ExtensionOn, servercare.ExtensionOff} {
			if err := r.act(action, entry, database); reasonOf(err) != servercare.FailedInvalid {
				t.Errorf("%s in %s: %v", action, database, err)
			}
		}
	}
	if got := r.sql("template1", count, "extension=citext") + r.sql(adminDatabase, count, "extension=citext"); got != "00" {
		t.Errorf("citext is in template1 or in postgres: %s", got)
	}
	// A database of the administrator, with a name that no list knows.
	const admins = "redgres_real_admins"
	drop := `DROP DATABASE IF EXISTS :"database" WITH (FORCE);` + "\n"
	r.sql(adminDatabase, drop+`CREATE DATABASE :"database";`+"\n", "database="+admins)
	t.Cleanup(func() { _, _ = r.try(adminDatabase, drop, "database="+admins) })
	if err := r.act(servercare.ExtensionOn, entry, admins); reasonOf(err) != servercare.FailedInvalid || r.sql(admins, count, "extension=citext") != "0" {
		t.Errorf("in a database of the administrator: %v", err)
	}
}

// PostgreSQL loads a library at its start, with a restart, and with the way back
// when it does not start.
func (r *realServer) atTheStart(t *testing.T) {
	r.in(t)
	if !r.job.systemd() {
		t.Skip("this container does not run systemd, so nothing can restart PostgreSQL: the file in conf.d, the restart and the way back were NOT tried")
	}
	entry, _ := pgextensions.Find("pg_stat_statements")
	file, unit := preloadFile(r.pg), r.host.Family().PostgresUnit(r.pg.version, r.pg.name)
	started := func() string { return r.sql(adminDatabase, "SELECT pg_postmaster_start_time();") }
	text := func() string {
		body, err := r.host.ReadSetting(file)
		if err != nil {
			return err.Error()
		}
		return string(body)
	}
	restart := func() error {
		ctx, cancel := context.WithTimeout(context.Background(), restartTime)
		defer cancel()
		said, err := r.host.Restart(ctx, unit)
		for begin := time.Now(); err == nil && !r.answers(); time.Sleep(time.Second) {
			if time.Since(begin) > 2*time.Minute {
				err = errors.New("PostgreSQL does not answer after its restart")
			}
		}
		if err != nil {
			return fmt.Errorf("%w\n%s", err, said)
		}
		return nil
	}

	// As it was before the test, and as it is again after it.
	before, err := r.host.ReadSetting(file)
	absent := errors.Is(err, fs.ErrNotExist)
	if err != nil && !absent {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		err := r.host.RemoveSetting(file)
		if !absent {
			err = r.host.WriteSetting(file, before, confDir(r.pg)+"/"+listenFile)
		}
		if err = errors.Join(err, restart()); err != nil {
			t.Errorf("the settings of PostgreSQL are not as they were before the test: %v", err)
		}
	})
	if !absent {
		// An earlier run did not come to its end.
		if err := errors.Join(r.host.RemoveSetting(file), restart()); err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()
	if who, loaded := r.job.preloaded(ctx, r.pg); who != servercare.PreloadFree || len(loaded) > 0 {
		t.Fatalf("this part needs a PostgreSQL where nobody set shared_preload_libraries: here it is %q, with %q loaded", who, loaded)
	}

	// Numbers of connections that an update of Redgres left for the next restart are no
	// reason to refuse, and one that somebody wrote there by hand is (ADR-033).
	limits := confDir(r.pg) + "/" + limitsFile
	if _, err := r.host.ReadSetting(limits); errors.Is(err, fs.ErrNotExist) {
		write := func(text string) {
			t.Helper()
			if err := r.host.WriteSetting(limits, []byte(text), confDir(r.pg)+"/"+listenFile); err != nil {
				t.Fatal(err)
			}
			r.sql(adminDatabase, "SELECT pg_reload_conf();")
			time.Sleep(time.Second)
		}
		t.Cleanup(func() {
			if err := r.host.RemoveSetting(limits); err != nil {
				t.Error(err)
			}
		})
		write("max_connections = 300\nreserved_connections = 10\n")
		if facts, err := r.job.preload(ctx, r.pg); err != nil || facts.Refused != 1 || !r.job.settingsWait(ctx) {
			t.Errorf("with a number of the owner: %d lines refused, settings wait %t, %v", facts.Refused, r.job.settingsWait(ctx), err)
		}
		write("max_connections = 200\nreserved_connections = 10\n")
		if !r.job.settingsWait(ctx) {
			t.Error("settings wait for a restart, and the job does not say so")
		}
		defer func() {
			if got := r.sql(adminDatabase, "SHOW max_connections;"); got != "200" || r.job.settingsWait(ctx) {
				t.Errorf("after the restarts PostgreSQL takes %s connections, settings wait %t", got, r.job.settingsWait(ctx))
			}
		}()
	}

	// The library that the list knows.
	first := started()
	if err := r.act(servercare.ExtensionLoad, entry, ""); err != nil {
		t.Fatalf("the library was not loaded: %v", err)
	}
	second := started()
	if who, loaded := r.job.preloaded(ctx, r.pg); second == first || who != servercare.PreloadOurs || !slices.Equal(loaded, []string{"pg_stat_statements"}) {
		t.Errorf("restarted: %t; shared_preload_libraries is %q, with %q loaded", second != first, who, loaded)
	}
	if got := text(); got != preloadText([]string{"pg_stat_statements"}) {
		t.Errorf("the file is %q", got)
	}
	// PostgreSQL reads the file as the account postgres: it has the owner and the mode
	// of the file beside it.
	ours, errOurs := os.Lstat(file)
	theirs, errTheirs := os.Lstat(confDir(r.pg) + "/" + listenFile)
	if err := errors.Join(errOurs, errTheirs); err != nil {
		t.Fatal(err)
	}
	a, b := ours.Sys().(*syscall.Stat_t), theirs.Sys().(*syscall.Stat_t)
	if !ours.Mode().IsRegular() || ours.Mode().Perm() != theirs.Mode().Perm() || a.Uid != b.Uid || a.Gid != b.Gid {
		t.Errorf("the file has the mode %v and the owner %d:%d; the one beside it has %v and %d:%d", ours.Mode(), a.Uid, a.Gid, theirs.Mode(), b.Uid, b.Gid)
	}
	if left, _ := filepath.Glob(confDir(r.pg) + "/.*.redgres"); len(left) > 0 {
		t.Errorf("files of the writer are left: %v", left)
	}
	// The console can read the counters in the database postgres (ADR-035), and nobody
	// else there.
	if got := r.sql(adminDatabase, `SELECT e.extowner::regrole::text || ' ' || has_schema_privilege('redgres_admin', n.oid, 'USAGE') || ' ' || has_schema_privilege('pg_read_all_stats', n.oid, 'USAGE')
 FROM pg_extension e JOIN pg_namespace n ON n.oid = e.extnamespace WHERE e.extname = 'pg_stat_statements' AND n.nspname = 'redgres_stats';`); got != "postgres true false" {
		t.Errorf("the counters for the page Activity: %q", got)
	}
	// Now the extension works, and it does not keep the password of a role.
	if err := r.on(entry); err != nil || r.where(entry.Name) != "public postgres" {
		t.Errorf("pg_stat_statements was not turned on after its library was loaded: %v", err)
	}
	r.sql(realDatabase, `ALTER ROLE :"owner" PASSWORD 'redgres-real-secret';
SELECT count(*) AS redgres_real_counted FROM pg_class;
`, "owner="+realOwner)
	if got := r.sql(realDatabase, `SELECT count(*) FILTER (WHERE query LIKE '%redgres_real_counted%') || ' ' || count(*) FILTER (WHERE query ILIKE '%password%') FROM public.pg_stat_statements
 WHERE query NOT LIKE '%FILTER%' AND dbid = (SELECT oid FROM pg_database WHERE datname = current_database());`); got != "1 0" {
		t.Errorf("statements that it counted, and passwords in them: %s", got)
	}
	if err := r.off(entry); err != nil || r.where(entry.Name) != "" {
		t.Errorf("pg_stat_statements was not turned off: %v", err)
	}
	// A second time there is nothing to do, and PostgreSQL keeps running.
	if err := r.act(servercare.ExtensionLoad, entry, ""); err != nil || started() != second {
		t.Errorf("loaded a second time: %v; restarted: %t", err, started() != second)
	}

	// A library that PostgreSQL cannot load: it does not start, the file gets its old
	// text again, and PostgreSQL runs as before.
	broken := pgextensions.Extension{Name: canaryBroken, Preload: canaryBroken}
	r.file(broken.Library(r.host.Family(), r.pg.major), "")
	kept := text()
	err = r.act(servercare.ExtensionLoad, broken, "")
	if reasonOf(err) != servercare.FailedPreload {
		t.Errorf("with a library that is none: %v", err)
	}
	if !r.answers() {
		t.Fatal("PostgreSQL does not run after the way back")
	}
	if who, loaded := r.job.preloaded(ctx, r.pg); text() != kept || started() == second || who != servercare.PreloadOurs || !slices.Equal(loaded, []string{"pg_stat_statements"}) {
		t.Errorf("after the way back the file is %q; restarted: %t; shared_preload_libraries is %q, with %q loaded", text(), started() != second, who, loaded)
	}

	// A file that somebody changed by hand is left alone.
	if err := r.host.WriteSetting(file, []byte("shared_preload_libraries = '$libdir/pg_stat_statements'\n"), ""); err != nil {
		t.Fatal(err)
	}
	third := started()
	other := pgextensions.Extension{Name: entry.Name, Preload: "auto_explain"}
	if err := r.act(servercare.ExtensionLoad, other, ""); reasonOf(err) != servercare.FailedPreloadElsewhere || started() != third {
		t.Errorf("with a file changed by hand: %v; restarted: %t", err, started() != third)
	}
}
