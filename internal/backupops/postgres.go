package backupops

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/SSujitX/redgres/internal/backup"
	"github.com/SSujitX/redgres/internal/backupwork"
	"github.com/SSujitX/redgres/internal/hostsystem"
	"github.com/SSujitX/redgres/internal/release"
	"github.com/SSujitX/redgres/internal/selinux"
)

const (
	postgresOSUser    = "postgres"
	restoreOSUser     = "redgres-restore"
	postgresSocketDir = "/var/run/postgresql"
	listClusters      = "/usr/bin/pg_lsclusters" // not on AlmaLinux
	// Written by the installer, for root only. Installs older than 1.1.6 get it
	// with their next update.
	clusterRecord = "/etc/redgres/tls-targets"

	queryTimeout = 5 * time.Minute
	startTimeout = 2 * time.Minute
	// One database may hold a run for this long, once for its dump and once for
	// its restore test: more for a large one, but never hours for a small one.
	databaseTimeout = 30 * time.Minute
	// lockWait is how long a dump waits for a table that somebody has locked.
	lockWait = "1min"

	maxQueryOutput = 64 << 20
	// The manifest parser accepts 1024 artifacts; four are not databases.
	maxDatabases = 1020
	// A new cluster, its WAL and temporary files, on top of the data itself.
	throwawayOverhead = 512 << 20
)

type postgresSource struct {
	as        *account
	restoreAs func() (*account, error)
	box       sandbox
	port      string // as configured; prepare checks it
	family    hostsystem.Family
	adminDB   string
	bin       string
	vaultKey  string                   // file of the key of the saved passwords
	kept      func() []backupwork.Kept // what restores left behind
	logf      func(format string, args ...any)
	cluster   clusterInfo
	dumped    map[string]dumpedDatabase // by name

	// For the inventory, collected with the dumps.
	databases []backupwork.Database
	roles     []backupwork.Role
	vault     []backupwork.Saved
	outside   []backupwork.Outside
	rolesErr  error
}

// dumpedDatabase is what the restore test needs to know about a dump.
type dumpedDatabase struct {
	rowCounts string
	bytes     int64 // on the disk, not of the dump
	timeout   time.Duration
}

type clusterInfo struct {
	Version          int     `json:"version"`
	SystemIdentifier string  `json:"system_identifier"`
	Bootstrap        string  `json:"bootstrap"`
	BootstrapIdent   string  `json:"bootstrap_ident"`
	Preload          string  `json:"preload"`
	CronDatabase     *string `json:"cron_database"`
	// Skipped databases accept no connection, not even from the superuser.
	Skipped   []clusterDatabase `json:"skipped"`
	Databases []clusterDatabase `json:"databases"`
}

type clusterDatabase struct {
	Name        string `json:"name"`
	OID         uint32 `json:"oid"`
	Bytes       int64  `json:"bytes"`
	Interrupted bool   `json:"interrupted"`
	// Shared databases belong to Redgres. The application user may read their
	// dumps: it puts them into a file for the owner, and it can only drop a database
	// after checking its dump. JSON null means no.
	Shared bool `json:"shared"`
}

func (d clusterDatabase) timeout() time.Duration {
	return growing(databaseTimeout, d.Bytes)
}

// An interrupted DROP leaves a database with datconnlimit -2. PostgreSQL refuses
// every connection to it; only dropping it again is possible.
//
// Only the two templates of PostgreSQL itself are left out by name. The owner of
// a database can make it a template or close it, and either would otherwise take
// it out of every backup without a word.
//
// The role name in 'shared' is the one the installer creates. It is not taken
// from the settings, which the application user can edit.
//
// A restore under way makes the databases that are left out by their name. The name
// has to fit exactly, so that nobody takes his database out of the backups with one
// that is only like it.
const clusterSQL = `WITH named AS (
 SELECT d.*, d.datname <> 'database_console_vault' AND NOT o.rolsuper
   AND (SELECT pg_has_role(r.oid, d.datdba, 'USAGE') FROM pg_roles r WHERE r.rolname = 'redgres_admin') AS shared
 FROM pg_database d LEFT JOIN pg_roles o ON o.oid = d.datdba
 WHERE d.datname NOT IN ('template0', 'template1') AND d.datname !~ '^redgres_restore_[0-9a-f]{8}$')
SELECT json_build_object(
 'version', current_setting('server_version_num')::int,
 'system_identifier', (SELECT system_identifier::text FROM pg_control_system()),
 'bootstrap', (SELECT rolname FROM pg_roles WHERE oid = 10),
 'bootstrap_ident', (SELECT quote_ident(rolname) FROM pg_roles WHERE oid = 10),
 'preload', current_setting('shared_preload_libraries'),
 'cron_database', current_setting('cron.database_name', true),
 'skipped', (SELECT json_agg(json_build_object('name', datname, 'oid', oid::bigint, 'interrupted', datconnlimit = -2, 'shared', shared) ORDER BY oid)
             FROM named WHERE NOT datallowconn OR datconnlimit = -2),
 'databases', (SELECT json_agg(json_build_object('name', datname, 'oid', oid::bigint, 'bytes', pg_database_size(oid), 'shared', shared) ORDER BY oid)
               FROM named WHERE datallowconn AND datconnlimit <> -2));`

// rowCountSQL prints one line per user table: its name and its row count, capped
// so that a huge table costs little. Rows of extension-owned tables are not in a
// dump, so those tables are left out.
const rowCountSQL = `SELECT format('SELECT %L, count(*) FROM (SELECT 1 FROM ONLY %I.%I LIMIT 100000) r',
  quote_ident(n.nspname) || '.' || quote_ident(c.relname), n.nspname, c.relname)
FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
WHERE c.relkind IN ('r', 'p') AND n.nspname <> 'information_schema' AND n.nspname !~ '^pg_'
  AND NOT EXISTS (SELECT 1 FROM pg_depend d WHERE d.classid = 'pg_class'::regclass AND d.objid = c.oid AND d.deptype = 'e')
ORDER BY n.nspname COLLATE "C", c.relname COLLATE "C" \gexec`

// sessionOptions win over the settings of a database. Its owner can choose those,
// and could otherwise make the session of the superuser end, wait, name tables
// differently, give up its rights or read the values of a dump differently. Only
// standard_conforming_strings stays as the database has it: functions in it can depend
// on it, and would silently compute something else while the dump is restored.
const sessionOptions = "-c role=none -c local_preload_libraries= -c quote_all_identifiers=off" +
	" -c default_transaction_read_only=off -c statement_timeout=0 -c lock_timeout=0 -c transaction_timeout=0" +
	" -c idle_session_timeout=0 -c idle_in_transaction_session_timeout=0" +
	" -c array_nulls=on -c restrict_nonsystem_relation_kind="

// sessionSQL also refuses views and foreign tables: a role could swap one in for
// a table being counted and so run its function as the superuser.
const sessionSQL = `SET restrict_nonsystem_relation_kind = 'view, foreign-table'; SET client_encoding = 'UTF8'; SET search_path = pg_catalog;
SET lock_timeout = '` + lockWait + `';`

// part is empty: without PostgreSQL there is no backup.
func (p *postgresSource) part() string { return "" }

func (p *postgresSource) prepare(ctx context.Context) (space, error) {
	for _, major := range release.PostgreSQLMajors {
		bin := p.family.PostgresBin(strconv.Itoa(major))
		if info, err := os.Stat(filepath.Join(bin, "psql")); err == nil && !info.IsDir() {
			p.bin = bin
			break
		}
	}
	if p.bin == "" {
		return space{}, failuref(backup.FailureNotSupported, "no server tools of a supported PostgreSQL are installed on this host; %s", scopeNote)
	}
	if err := p.checkPort(ctx); err != nil {
		return space{}, err
	}
	raw, err := p.query(ctx, postgresSocketDir, p.adminDB, clusterSQL)
	if err != nil {
		return space{}, failuref(backup.FailurePostgresUnavailable, "read cluster details as the postgres OS user over the local socket: %w", err)
	}
	if err := p.readCluster(raw); err != nil {
		return space{}, failuref(backup.FailurePostgresUnavailable, "read cluster details: %w", err)
	}
	major := p.cluster.Version / 10000
	if !release.SupportedPostgreSQLMajor(major) {
		return space{}, failuref(backup.FailureNotSupported, "PostgreSQL major %d is not supported", major)
	}
	p.bin = p.family.PostgresBin(strconv.Itoa(major))
	for _, name := range []string{"pg_dump", "pg_dumpall", "pg_restore", "initdb", "postgres"} {
		if _, err := os.Stat(filepath.Join(p.bin, name)); err != nil {
			return space{}, failuref(backup.FailureNotSupported, "%s for PostgreSQL %d is not installed", name, major)
		}
	}
	if n := len(p.cluster.Databases); n == 0 || n > maxDatabases {
		return space{}, failuref(backup.FailurePostgresBackup, "%d databases cannot be recorded in one backup set", n)
	}
	var total, largest int64
	for _, database := range p.cluster.Databases {
		total += database.Bytes
		largest = max(largest, database.Bytes)
	}
	// The restore test holds one database at a time.
	return space{set: total, scratch: testSpace(largest)}, nil
}

// readCluster takes over the answer of clusterSQL without what restores left behind.
func (p *postgresSource) readCluster(answer string) error {
	if err := json.Unmarshal([]byte(answer), &p.cluster); err != nil {
		return errors.New("unexpected answer")
	}
	if p.kept != nil {
		kept := p.kept()
		leftOut := func(database clusterDatabase) bool { return database.isKept(kept) }
		p.cluster.Skipped = slices.DeleteFunc(p.cluster.Skipped, leftOut)
		p.cluster.Databases = slices.DeleteFunc(p.cluster.Databases, leftOut)
	}
	return nil
}

// isKept is about what a restore left beside a project. Its name alone proves nothing.
func (d clusterDatabase) isKept(list []backupwork.Kept) bool {
	return slices.ContainsFunc(list, func(kept backupwork.Kept) bool {
		return kept.What == backupwork.WhatDatabase && kept.OID == d.OID && kept.Name == d.Name
	})
}

// checkPort accepts only the port of the cluster this installer created. The
// application user can edit the configured port, and with another one the tools,
// which run as the PostgreSQL superuser, would open somebody else's cluster.
func (p *postgresSource) checkPort(ctx context.Context) error {
	name, err := recordedCluster(clusterRecord)
	if err != nil {
		return failuref(backup.FailureNotSupported, "%w; %s", err, scopeNote)
	}
	port, err := p.runningPort(ctx, name)
	if err != nil {
		return failuref(backup.FailurePostgresUnavailable, "find the port of PostgreSQL: %w", err)
	}
	switch port {
	case "":
		return failuref(backup.FailurePostgresUnavailable, "the PostgreSQL cluster %s is not running", name)
	case p.port:
		return nil
	}
	return failuref(backup.FailureNotSupported, "REDGRES_POSTGRES_PORT is %s, but the PostgreSQL cluster %s of this install uses port %s", p.port, name, port)
}

// runningPort returns the port of a cluster named like 18/main, or "" when it does
// not run.
func (p *postgresSource) runningPort(ctx context.Context, name string) (string, error) {
	if p.family == hostsystem.RHEL {
		version, cluster, _ := strings.Cut(name, "/")
		return serverPort(filepath.Join(p.family.PostgresData(version, cluster), "postmaster.pid"))
	}
	var clusters bytes.Buffer
	if err := (tool{as: p.as, path: listClusters, args: []string{"--no-header"}, stdout: &clusters}).run(ctx); err != nil {
		return "", err
	}
	return clusterPort(clusters.String(), name), nil
}

// serverPort reads the port from the file that a running server keeps in its data
// directory. It stands in the fourth line.
func serverPort(path string) (string, error) {
	file, err := os.OpenFile(path, os.O_RDONLY|openNoFollow, 0)
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	defer file.Close()
	raw, err := io.ReadAll(io.LimitReader(file, 4096))
	if err != nil {
		return "", err
	}
	lines := strings.Split(string(raw), "\n")
	if len(lines) < 4 {
		return "", nil // it is just starting
	}
	return strings.TrimSpace(lines[3]), nil
}

// RecordedCluster names the PostgreSQL cluster of this install, like 18/main.
func RecordedCluster() (string, error) { return recordedCluster(clusterRecord) }

func recordedCluster(path string) (string, error) {
	file, err := os.OpenFile(path, os.O_RDONLY|openNoFollow, 0)
	if err != nil {
		return "", fmt.Errorf("%s is missing, so the PostgreSQL cluster of this install is unknown; an update with the installer writes it", path)
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0o022 != 0 || ownerOf(info) != os.Geteuid() {
		return "", fmt.Errorf("%s must be a regular file that only root can write", path)
	}
	raw, err := io.ReadAll(io.LimitReader(file, 4096))
	if err != nil {
		return "", err
	}
	for _, line := range strings.Split(string(raw), "\n") {
		if name, ok := strings.CutPrefix(line, "postgres_cluster="); ok && name != "" {
			return name, nil
		}
	}
	return "", fmt.Errorf("%s does not name a PostgreSQL cluster", path)
}

// clusterPort finds a running cluster, named like 18/main, in pg_lsclusters output.
func clusterPort(clusters, name string) string {
	for _, line := range strings.Split(clusters, "\n") {
		fields := strings.Fields(line)
		if len(fields) > 3 && fields[0]+"/"+fields[1] == name && strings.HasPrefix(fields[3], "online") {
			return fields[2]
		}
	}
	return ""
}

func (p *postgresSource) capture(ctx context.Context, set *backupSet, _ string) error {
	set.manifest.Cluster.SystemIdentifier = p.cluster.SystemIdentifier
	_, err := set.add(ctx, backup.ArtifactKindPostgresGlobals, "globals", "postgres-globals.sql", func(ctx context.Context, file *os.File) error {
		ctx, cancel := context.WithTimeout(ctx, queryTimeout)
		defer cancel()
		return p.tool("pg_dumpall", nil, file, "--globals-only", "--no-password",
			"--dbname="+p.conninfo(postgresSocketDir, p.adminDB)).run(ctx)
	})
	if err != nil {
		return failuref(backup.FailurePostgresBackup, "dump roles and other globals: %w", err)
	}
	for _, database := range p.cluster.Skipped {
		if database.Interrupted {
			set.fail(database.Name, backup.ReasonInterruptedDrop, errors.New("a DROP DATABASE was interrupted, so it can only be dropped again"))
		} else {
			set.fail(database.Name, backup.ReasonNoConnections, errors.New("it accepts no connections"))
		}
	}
	p.dumped = map[string]dumpedDatabase{}
	var last error
	for i, database := range p.cluster.Databases {
		set.progress.at(backupwork.StepDatabases, i, len(p.cluster.Databases))
		err := within(ctx, database.timeout(), func(ctx context.Context) error {
			return p.dump(ctx, set, database, fmt.Sprintf("postgres-%04d.dump", i+1))
		})
		if ctx.Err() != nil {
			return failure(backup.FailurePostgresBackup, ctx.Err())
		}
		if err != nil {
			last = fmt.Errorf("dump: %w", err)
			set.fail(database.Name, backup.ReasonDumpFailed, last)
		}
	}
	if len(p.dumped) == 0 {
		return failuref(backup.FailurePostgresBackup, "no database could be dumped, at last %w", last)
	}
	p.rolesErr = p.describeRoles(ctx)
	return nil
}

// dump counts rows and dumps inside one exported snapshot, so the restore test
// has exact numbers to compare with on a busy database.
func (p *postgresSource) dump(ctx context.Context, set *backupSet, target clusterDatabase, fileName string) error {
	database := target.Name
	session, err := p.connect(ctx, postgresSocketDir, database)
	if err != nil {
		return err
	}
	defer session.close()
	snapshot, err := session.query("BEGIN ISOLATION LEVEL REPEATABLE READ; SELECT pg_export_snapshot();")
	if err != nil {
		return err
	}
	counts, err := session.query(rowCountSQL)
	if err != nil {
		return fmt.Errorf("count rows: %w", err)
	}
	// The owner of a database can also choose the encoding of a dump, and with it
	// one that cannot hold the data.
	encoding, err := session.query("SELECT current_setting('server_encoding');")
	if err != nil {
		return err
	}
	artifact, err := set.add(ctx, backup.ArtifactKindPostgresDatabase, database, fileName, func(ctx context.Context, file *os.File) error {
		err := p.tool("pg_dump", nil, file, "--format=custom", "--no-password", "--lock-wait-timeout="+lockWait,
			"--encoding="+strings.TrimSpace(encoding), "--snapshot="+strings.TrimSpace(snapshot), "--dbname="+p.conninfo(postgresSocketDir, database)).run(ctx)
		if err != nil {
			return err
		}
		if _, err := file.Seek(0, io.SeekStart); err != nil {
			return err
		}
		return p.tool("pg_restore", file, io.Discard, "--list").run(ctx)
	})
	if err != nil {
		return err
	}
	p.dumped[database] = dumpedDatabase{rowCounts: counts, bytes: target.Bytes, timeout: target.timeout()}
	// The dump is good. What goes wrong here only misses in the inventory.
	switch {
	case database == vaultDatabase:
		err = p.readVault(session)
	case target.Shared:
		set.shared = append(set.shared, artifact.Path)
		if err = p.describeDatabase(session, target, artifact.Path, counts); err != nil {
			p.outside = append(p.outside, backupwork.Outside{Kind: "database", Name: database})
		}
	}
	if err != nil {
		p.logf("the inventory lacks %q: %v", database, err)
	}
	return nil
}

// restoreTest gives every database a new cluster of its own. Code in a dump runs
// as its superuser and could end or change the cluster for all that come after.
func (p *postgresSource) restoreTest(ctx context.Context, set *backupSet, scratch string, guarded guard) (err error) {
	if p.box.as, err = p.restoreAs(); err != nil {
		return err
	}
	if err := killAccount(p.box.as.uid); err != nil { // left by a run cut off by a crash
		return err
	}
	p.box.work = filepath.Join(scratch, "pg")
	globals := set.artifacts(backup.ArtifactKindPostgresGlobals)
	if len(globals) != 1 {
		return errors.New("PostgreSQL globals are missing from the set")
	}
	return p.testEach(ctx, set, guarded, func(ctx context.Context, artifact backup.Artifact) (failed, err error) {
		return p.testDatabase(ctx, set, globals[0], artifact)
	})
}

// testEach goes through the dumps, the smallest first: when the time runs out, or the owner
// ends it, most are tested. One that has no room keeps the others from nothing.
func (p *postgresSource) testEach(ctx context.Context, set *backupSet, guarded guard, test func(context.Context, backup.Artifact) (failed, err error)) error {
	var last error
	var noRoom []string
	databases := set.artifacts(backup.ArtifactKindPostgresDatabase)
	slices.SortStableFunc(databases, func(a, b backup.Artifact) int { return cmp.Compare(p.dumped[a.Name].bytes, p.dumped[b.Name].bytes) })
	for i, artifact := range databases {
		set.progress.at(backupwork.StepTesting, i, len(databases))
		var failed error
		err := guarded(ctx, testSpace(p.dumped[artifact.Name].bytes), func(ctx context.Context) (err error) {
			failed, err = test(ctx, artifact)
			return err
		})
		switch {
		case ctx.Err() != nil:
			return ctx.Err()
		case errors.Is(err, syscall.ENOSPC):
			p.logf("%q is saved but not tested: %v", artifact.Name, err)
			noRoom = append(noRoom, artifact.Name)
		case err != nil:
			return err
		case failed != nil:
			last = fmt.Errorf("restore: %w", failed)
			set.reject(artifact.Name, last)
		}
	}
	set.progress.at(backupwork.StepTesting, len(databases), len(databases)) // Redis follows
	if len(noRoom) == len(databases) {
		set.leaveAllUntested(backup.UntestedNoRoom)
		return nil
	}
	for _, name := range noRoom {
		set.leaveUntested(name)
	}
	if len(set.artifacts(backup.ArtifactKindPostgresDatabase)) == 0 {
		return fmt.Errorf("no database could be restored, at last %w", last)
	}
	return nil
}

// testSpace is what the restore test of a database of this size may need: its data, its
// indexes and what it takes to build them, and a new cluster.
func testSpace(bytes int64) int64 { return 2*bytes + throwawayOverhead }

// testDatabase restores one database. failed is about its dump alone, err about
// anything the others need as well.
func (p *postgresSource) testDatabase(ctx context.Context, set *backupSet, globals, artifact backup.Artifact) (failed, err error) {
	if err := os.Mkdir(p.box.work, 0o700); err != nil {
		return nil, err
	}
	if err := os.Lchown(p.box.work, p.box.as.uid, p.box.as.gid); err != nil {
		return nil, err
	}
	// Remove the directory only when nothing can write to it any more.
	defer func() {
		killErr := killAccount(p.box.as.uid)
		if killErr == nil {
			killErr = os.RemoveAll(p.box.work)
		}
		err = errors.Join(err, killErr)
	}()
	stop, err := p.startThrowaway(ctx)
	if err != nil {
		return nil, err
	}
	defer stop()
	if err := p.restoreGlobals(ctx, set, globals); err != nil {
		return nil, fmt.Errorf("restore roles and other globals: %w", err)
	}
	failed = within(ctx, p.dumped[artifact.Name].timeout, func(ctx context.Context) error {
		return p.restoreDatabase(ctx, set, artifact, p.dumped[artifact.Name].rowCounts)
	})
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	return failed, nil
}

// startThrowaway runs a new cluster reachable only through a socket in the
// sandbox work directory.
func (p *postgresSource) startThrowaway(ctx context.Context) (stop func(), err error) {
	const data = sandboxWork + "/data"
	initCtx, cancel := context.WithTimeout(ctx, startTimeout)
	defer cancel()
	// The same bootstrap role name keeps GRANTED BY clauses in the globals valid.
	initdb := p.sandboxed("initdb", nil, io.Discard, "--pgdata="+data, "--username="+p.cluster.Bootstrap, "--auth=trust",
		"--encoding=UTF8", "--locale=C", "--no-sync", "--no-instructions")
	initdb.clean = true
	if err := initdb.run(initCtx); err != nil {
		return nil, err
	}
	settings := map[string]string{
		"listen_addresses": "", "unix_socket_directories": sandboxWork, "port": "5432", "ssl": "off",
		"fsync": "off", "full_page_writes": "off", "synchronous_commit": "off", "autovacuum": "off",
		"wal_level": "minimal", "max_wal_senders": "0", "max_wal_size": "64MB", "shared_buffers": "32MB",
		"dynamic_shared_memory_type": "mmap", "allow_in_place_tablespaces": "on",
		// Some extensions restore only when preloaded, but their background
		// workers (such as pg_cron jobs) must not run against the copy.
		"shared_preload_libraries": p.cluster.Preload, "max_worker_processes": "0",
	}
	if p.cluster.CronDatabase != nil {
		settings["cron.database_name"] = *p.cluster.CronDatabase
	}
	args := []string{"-D", data}
	for name, value := range settings {
		args = append(args, "-c", name+"="+value)
	}
	serverCtx, stopServer := context.WithCancel(ctx)
	cmd := p.sandboxed("postgres", nil, io.Discard, args...).command(serverCtx)
	cmd.Stderr = nil // server errors quote statements
	if err := selinux.Start(cmd); err != nil {
		stopServer()
		return nil, fmt.Errorf("postgres could not run: %w", err)
	}
	exited := make(chan struct{})
	go func() { _ = cmd.Wait(); close(exited) }()
	stop = func() {
		stopServer() // kills it: the cluster is disposable
		<-exited
	}
	for {
		if _, err := p.query(initCtx, sandboxWork, "template1", "SELECT 1;"); err == nil {
			return stop, nil
		}
		select {
		case <-exited:
			stop()
			return nil, errors.New("throwaway cluster did not start")
		case <-initCtx.Done():
			stop()
			return nil, fmt.Errorf("throwaway cluster did not become ready: %w", initCtx.Err())
		case <-time.After(250 * time.Millisecond):
		}
	}
}

func (p *postgresSource) restoreGlobals(ctx context.Context, set *backupSet, artifact backup.Artifact) error {
	ctx, cancel := context.WithTimeout(ctx, queryTimeout)
	defer cancel()
	file, err := set.open(ctx, artifact)
	if err != nil {
		return err
	}
	defer file.Close()
	reader, writer, err := os.Pipe()
	if err != nil {
		return err
	}
	adapted := make(chan error, 1)
	go func() {
		err := adaptGlobals(file, writer, p.cluster.BootstrapIdent)
		adapted <- errors.Join(err, writer.Close())
	}()
	err = p.sandboxed("psql", reader, io.Discard, "-X", "-q", "-v", "ON_ERROR_STOP=1", "--file=-",
		"--dbname="+p.conninfo(sandboxWork, "template1")).run(ctx)
	_ = reader.Close()
	if adaptErr := <-adapted; err == nil {
		err = adaptErr
	}
	return err
}

var tablespaceLocation = regexp.MustCompile(`^(CREATE TABLESPACE .+ LOCATION )'[^']+';\n$`)

// adaptGlobals drops the statement creating the bootstrap role, which every new
// cluster already has, and keeps tablespaces inside the throwaway cluster.
func adaptGlobals(in io.Reader, out io.Writer, bootstrapIdent string) error {
	reader := bufio.NewReader(in)
	create := "CREATE ROLE " + bootstrapIdent + ";\n"
	for {
		line, err := reader.ReadString('\n')
		if line == create {
			create, line = "", ""
		}
		if _, writeErr := io.WriteString(out, tablespaceLocation.ReplaceAllString(line, "$1'';\n")); writeErr != nil {
			return writeErr
		}
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
	}
}

func (p *postgresSource) restoreDatabase(ctx context.Context, set *backupSet, artifact backup.Artifact, wantCounts string) error {
	file, err := set.open(ctx, artifact)
	if err != nil {
		return err
	}
	defer file.Close()
	// --clean replaces the postgres database that a new cluster already has.
	if err := p.sandboxed("pg_restore", file, io.Discard, "--create", "--clean", "--if-exists", "--exit-on-error", "--no-password",
		"--dbname="+p.conninfo(sandboxWork, "template1")).run(ctx); err != nil {
		return err
	}
	got, err := p.query(ctx, sandboxWork, artifact.Name, rowCountSQL)
	if err != nil {
		return fmt.Errorf("count rows: %w", err)
	}
	if want, have := strings.Count(wantCounts, "\n"), strings.Count(got, "\n"); want != have {
		return fmt.Errorf("%d tables were dumped but %d were restored", want, have)
	}
	if got != wantCounts {
		return errors.New("restored row counts differ from the source")
	}
	return nil
}

func (p *postgresSource) tool(name string, stdin io.Reader, stdout io.Writer, args ...string) tool {
	return tool{as: p.as, path: filepath.Join(p.bin, name), args: args, stdin: stdin, stdout: stdout,
		env: []string{"PGCONNECT_TIMEOUT=10", "PGAPPNAME=redgres-backup"}}
}

func (p *postgresSource) sandboxed(name string, stdin io.Reader, stdout io.Writer, args ...string) tool {
	t := p.tool(name, stdin, stdout, args...)
	t.as, t.box = nil, &p.box
	return t
}

// conninfo quotes every value, so a database name cannot inject parameters.
func (p *postgresSource) conninfo(host, database string) string {
	port, user := p.port, postgresOSUser
	if host != postgresSocketDir {
		port, user = "5432", p.cluster.Bootstrap
	}
	quote := strings.NewReplacer(`\`, `\\`, `'`, `\'`)
	return fmt.Sprintf("host='%s' port='%s' user='%s' dbname='%s' options='%s'",
		quote.Replace(host), quote.Replace(port), quote.Replace(user), quote.Replace(database), sessionOptions)
}

func (p *postgresSource) query(ctx context.Context, host, database, sql string) (string, error) {
	session, err := p.connect(ctx, host, database)
	if err != nil {
		return "", err
	}
	defer session.close()
	return session.query(sql)
}

// psqlSession keeps one psql open. The local socket authenticates by OS user,
// so the connection has to be made by a process running as postgres.
type psqlSession struct {
	ctx    context.Context
	tool   tool
	cmd    *exec.Cmd
	stdin  io.WriteCloser
	stdout *bufio.Reader
	stderr tailBuffer
	marker string
}

func (p *postgresSource) connect(ctx context.Context, host, database string) (*psqlSession, error) {
	newTool := p.tool
	if host == sandboxWork {
		newTool = p.sandboxed
	}
	t := newTool("psql", nil, nil, "-X", "-q", "-A", "-t", "-w", "-v", "ON_ERROR_STOP=1", "--file=-",
		"--dbname="+p.conninfo(host, database))
	s := &psqlSession{ctx: ctx, tool: t, cmd: t.command(ctx), marker: "redgres-" + randomID()}
	s.cmd.Stderr = &s.stderr
	stdin, err := s.cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := s.cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	s.stdin, s.stdout = stdin, bufio.NewReader(stdout)
	if err := selinux.Start(s.cmd); err != nil {
		return nil, fmt.Errorf("psql could not run: %w", err)
	}
	if _, err := s.query(sessionSQL); err != nil {
		s.close()
		return nil, err
	}
	return s, nil
}

func (s *psqlSession) query(sql string) (string, error) {
	if _, err := io.WriteString(s.stdin, sql+"\n\\echo "+s.marker+"\n"); err != nil {
		return "", s.fail()
	}
	var out bytes.Buffer
	for {
		line, err := s.stdout.ReadString('\n')
		if line == s.marker+"\n" {
			return out.String(), nil
		}
		if err != nil {
			return "", s.fail()
		}
		out.WriteString(line)
		if out.Len() > maxQueryOutput {
			return "", errors.New("psql answer is too large")
		}
	}
}

func (s *psqlSession) fail() error {
	_ = s.stdin.Close()
	if err := s.tool.result(s.ctx, s.cmd, s.cmd.Wait(), &s.stderr); err != nil {
		return err
	}
	return errors.New("psql ended early")
}

func (s *psqlSession) close() {
	_ = s.stdin.Close()
	_, _ = io.Copy(io.Discard, s.stdout)
	_ = s.cmd.Wait()
}
