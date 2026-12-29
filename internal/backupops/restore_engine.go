package backupops

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/SSujitX/redgres/internal/backupwork"
	"github.com/SSujitX/redgres/internal/pgextensions"
	"github.com/SSujitX/redgres/internal/postgresadmin"
	"github.com/SSujitX/redgres/internal/selinux"
	"github.com/jackc/pgx/v5"
)

// piece is one database that comes back from a dump.
type piece struct {
	// Database says what the new one has to be like, and who owns it.
	backupwork.Database
	// live is the number of the present database, when it is the one described. Without
	// it the description is from a backup and as foreign as the dump: from its texts
	// the superuser makes an empty database and nothing else.
	live uint32
	// approved are the extensions that the superuser may make: those of the present
	// database, those that root said yes to, and those of the backup that the console
	// offers, see withOffered.
	approved []backupwork.Extension
	// rows are counted at the end. Nil when the backup does not know them.
	rows map[string]int64
	dump *os.File
}

// temporary is what a restore makes for itself: a login and a database of the same
// name. It is written down before it is made, and only what was written down is ever
// removed.
type temporary struct {
	Name string `json:"name"`
	OID  uint32 `json:"oid"` // of the database
}

// engine brings a dump back as a new database that nobody uses yet.
type engine struct {
	*server
	// box.work is a folder of root that the sandbox can look into. The door and the
	// list for pg_restore lie there.
	box   sandbox
	note  func(temporary) error
	limit time.Duration // for one database
}

// attempt is one run of pg_restore with a login and a database of its own. A dump can
// change the password of its login, so nothing is used twice.
type attempt struct {
	temporary
	password string
	schemas  map[string]bool // made for extensions
	door     *door
}

// bring makes the database. It is complete, belongs to the project and still has its
// temporary name. After an error the caller removes what was noted last, see away.
// left is what needs more rights than a project has.
func (e *engine) bring(ctx context.Context, p *piece, step func(backupwork.Step)) (t temporary, left []backupwork.Left, err error) {
	list, err := e.list(ctx, p.dump)
	if err != nil {
		return t, nil, err
	}
	here, err := e.extensionsHere(ctx)
	if err != nil {
		return t, nil, err
	}
	if err := lacking(list, here, p.approved); err != nil {
		return t, nil, err
	}
	use, left, err := e.rehearse(ctx, p, list)
	if err != nil {
		return t, nil, err
	}
	if err := e.write("list", use); err != nil {
		return t, nil, err
	}
	a, err := e.begin(ctx, p, extensionsIn(list))
	defer a.shut()
	if err != nil {
		return t, nil, err
	}
	if err := e.fill(ctx, a, p, list); err != nil {
		return t, nil, err
	}
	step(backupwork.StepCounting)
	if err := e.retire(ctx, a); err != nil {
		return t, nil, err
	}
	err = e.in(ctx, a.Name, func(conn *pgx.Conn) error {
		if err := count(ctx, conn, p.rows); err != nil {
			return err
		}
		if err := handOver(ctx, conn, a.Name, p.Owner); err != nil {
			return err
		}
		more, err := defaultRights(ctx, conn, p)
		left = append(left, more...)
		return err
	})
	if err != nil {
		return t, nil, err
	}
	if err := e.dropLogin(ctx, a.Name); err != nil {
		return t, nil, err
	}
	if err := e.again(ctx, p); err != nil {
		return t, nil, err
	}
	more, err := e.dress(ctx, a.temporary, p)
	return a.temporary, append(left, more...), err
}

// list asks pg_restore what is in the dump, and refuses one of a newer PostgreSQL.
func (e *engine) list(ctx context.Context, dump *os.File) (list []entry, err error) {
	out, in := io.Pipe()
	read := make(chan error, 1)
	var from string
	go func() {
		var err error
		list, from, err = readList(out)
		_ = out.CloseWithError(errors.Join(err, io.ErrClosedPipe))
		read <- err
	}()
	err = e.inside(ctx, &attempt{}, "pg_restore", dump, in, &refusals{}, "--list")
	_ = in.Close()
	readErr := <-read
	if err != nil {
		return nil, failed(backupwork.FailedDamaged, err)
	}
	return list, cmp.Or(readErr, e.reads(from))
}

// write puts a list for pg_restore where the sandbox can read it.
func (e *engine) write(name string, use []int) error {
	path := filepath.Join(e.box.work, name)
	if err := os.WriteFile(path, listFile(use), 0o600); err != nil {
		return err
	}
	return os.Chmod(path, 0o644)
}

// rehearse restores everything but the rows into a database of its own and sees what
// a login without rights cannot do.
func (e *engine) rehearse(ctx context.Context, p *piece, list []entry) (use []int, left []backupwork.Left, err error) {
	a, err := e.begin(ctx, p, extensionsIn(list))
	defer a.shut()
	if err != nil {
		return nil, nil, err
	}
	var said refusals
	err = e.restore(ctx, a, p.dump, &said, "--schema-only")
	if err != nil {
		if lost := e.lost(ctx, err); lost != nil {
			return nil, nil, lost
		}
		if said.old || len(said.ids) == 0 {
			return nil, nil, err
		}
	}
	if use, left, err = choose(list, said.ids, a.schemas, p.Owner); err != nil {
		return nil, nil, err
	}
	if err := e.retire(ctx, a); err != nil {
		return nil, nil, err
	}
	closed, more, err := e.closed(ctx, a, p.dump, list)
	if err != nil {
		return nil, nil, err
	}
	use = slices.DeleteFunc(use, func(id int) bool { return closed[id] })
	return use, append(left, more...), e.away(ctx, a)
}

// closed finds the rows for tables of extensions that the login could not write, which
// a rehearsal without rows does not show. The superuser made these tables, and an
// extension can act on what stands in them with his rights: timescaledb and pg_cron
// have their jobs there. So only a project that could write there itself gets such
// rows back. They are named when there are any: pg_dump has an entry for each of these
// tables, and that of PostGIS is empty as long as nobody added a system of coordinates.
func (e *engine) closed(ctx context.Context, a *attempt, dump *os.File, list []entry) (closed map[int]bool, left []backupwork.Left, err error) {
	tables := map[string]bool{}
	if err := e.in(ctx, a.Name, func(conn *pgx.Conn) error {
		var name string
		var shut bool
		rows, _ := conn.Query(ctx, closedTablesSQL, a.Name)
		_, err := pgx.ForEachRow(rows, []any{&name, &shut}, func() error { tables[name] = shut; return nil })
		return withoutText(err)
	}); err != nil {
		return nil, nil, err
	}
	closed = map[int]bool{}
	for _, entry := range rowsOf(list, tables) {
		closed[entry.id] = true
		if some, err := e.hasRows(ctx, dump, entry.id); err != nil {
			return nil, nil, err
		} else if some {
			left = append(left, backupwork.Left{Kind: entry.kind, Name: entry.name()})
		}
	}
	return closed, left, nil
}

// closedTablesSQL names the tables and sequences of extensions whose content is in a dump
// and which a login cannot write, and all others with a longer name that begins the same.
const closedTablesSQL = `WITH every AS (SELECT c.oid, n.nspname || ' ' || c.relname || ' ' AS name,
	  has_schema_privilege($1, n.oid, 'USAGE') AND has_table_privilege($1, c.oid, CASE c.relkind WHEN 'S' THEN 'UPDATE' ELSE 'INSERT' END) AS open
	  FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace WHERE c.relkind IN ('r', 'p', 'S')),
	 shut AS (SELECT name FROM every JOIN pg_extension x ON every.oid = ANY (x.extconfig) WHERE NOT open)
	SELECT name, true FROM shut UNION ALL SELECT name, false FROM every WHERE EXISTS (SELECT FROM shut WHERE starts_with(every.name, shut.name) AND every.name <> shut.name)`

// hasRows looks into the dump whether an entry brings anything.
func (e *engine) hasRows(ctx context.Context, dump *os.File, id int) (bool, error) {
	if err := e.write("one", []int{id}); err != nil {
		return false, err
	}
	var said beginning
	if err := e.inside(ctx, &attempt{}, "pg_restore", dump, &said, &refusals{}, "--data-only", "--use-list="+sandboxWork+"/one", "--file=-"); err != nil {
		return false, failed(backupwork.FailedDamaged, err)
	}
	return said.hasRows(), nil
}

func (a *attempt) shut() {
	if a.door != nil {
		a.door.close()
		a.door = nil
	}
}

// fill restores the entries that are left in the list, and has PostgreSQL look at the
// new tables, so that the first queries of the application are not slow.
func (e *engine) fill(ctx context.Context, a *attempt, p *piece, list []entry) error {
	var said refusals
	err := e.restore(ctx, a, p.dump, &said, "--exit-on-error", "--use-list="+sandboxWork+"/list")
	if err != nil {
		if lost := e.lost(ctx, err); lost != nil {
			return lost
		}
		if said.old {
			return err
		}
		detail := ""
		for _, entry := range list {
			if said.ids[entry.id] {
				detail = plain(entry.kind + " " + entry.name())
			}
		}
		return &restoreError{code: backupwork.FailedDamaged, detail: detail, err: err}
	}
	// It complains about tables that belong to the system.
	_ = e.inside(ctx, a, "psql", nil, io.Discard, &refusals{}, "-X", "-q", "-w", "--command=ANALYZE", "--dbname="+a.conninfo())
	return ctx.Err()
}

func (e *engine) restore(ctx context.Context, a *attempt, dump *os.File, said *refusals, args ...string) error {
	err := e.inside(ctx, a, "pg_restore", dump, io.Discard, said,
		append(args, "--no-password", "--no-owner", "--no-tablespaces", "--verbose", "--dbname="+a.conninfo())...)
	if err != nil && said.cut {
		return failedf(backupwork.FailedPostgres, "PostgreSQL ended the session: %w", err)
	}
	if err != nil && said.old {
		return failedf(backupwork.FailedOldStrings, "PostgreSQL does not know standard_conforming_strings = off any more: %w", err)
	}
	return err
}

// conninfo leads through the door. No name needs quotes.
func (a *attempt) conninfo() string {
	return fmt.Sprintf("host='%s' port='5432' user='%s' dbname='%s' options='%s'", sandboxWork, a.Name, a.Name, sessionOptions)
}

// inside runs a program of PostgreSQL in the sandbox. The dump is its standard input,
// already open, so its account needs no right to the file.
func (e *engine) inside(ctx context.Context, a *attempt, program string, dump *os.File, stdout io.Writer, said *refusals, args ...string) error {
	t := tool{box: &e.box, path: filepath.Join(e.source.bin, program), args: args, stdout: stdout,
		env: []string{"PGCONNECT_TIMEOUT=10", "PGPASSWORD=" + a.password}}
	if dump != nil {
		if _, err := dump.Seek(0, io.SeekStart); err != nil {
			return err
		}
		t.stdin = dump
	}
	cmd := t.command(ctx)
	cmd.Stderr = said
	err := selinux.Start(cmd)
	if err == nil {
		err = cmd.Wait()
	}
	done()
	return t.result(ctx, cmd, err, &said.tailBuffer)
}

// begin makes a login that is a member of nothing, an empty database that belongs to
// it, and the way there. After an error the attempt says what there may be already.
func (e *engine) begin(ctx context.Context, p *piece, inDump map[string]bool) (*attempt, error) {
	a := &attempt{password: randomID(), schemas: map[string]bool{}}
	for free := false; !free; {
		a.temporary = temporary{Name: backupwork.RestoreRolePrefix + randomID()[:8], OID: newNumber()}
		if err := e.admin.QueryRow(ctx, `SELECT NOT EXISTS (SELECT FROM pg_roles WHERE rolname = $1) AND NOT EXISTS (SELECT FROM pg_database WHERE datname = $1 OR oid = $2)`,
			a.Name, a.OID).Scan(&free); err != nil {
			return a, err
		}
	}
	if err := e.note(a.temporary); err != nil {
		return a, err
	}
	verifier, err := postgresadmin.PasswordVerifier(a.password)
	if err != nil {
		return a, err
	}
	// The time until which it is valid only counts for a new connection. It is there in
	// case nobody ends the login.
	if err := do(ctx, e.admin, "CREATE ROLE "+ident(a.Name)+" LOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE NOREPLICATION NOBYPASSRLS CONNECTION LIMIT 3 PASSWORD "+
		literal(verifier)+" VALID UNTIL "+literal(time.Now().Add(e.limit+time.Hour).UTC().Format(time.RFC3339))); err != nil {
		return a, err
	}
	// The index of a large table is sorted in files, and those can be more than one query
	// may have (ADR-033). The login cannot change this limit itself.
	if err := do(ctx, e.admin, "ALTER ROLE "+ident(a.Name)+" SET temp_file_limit = -1"); err != nil {
		return a, err
	}
	if err := do(ctx, e.admin, createDatabase(a.temporary, p.Database)); err != nil {
		if hasCode(err, "22023", "42704", "42809", "0A000") {
			err = &restoreError{code: backupwork.FailedUnsupported, detail: plain(cmp.Or(p.Locale, p.Collate) + " " + p.Encoding), err: err}
		}
		return a, err
	}
	if err := do(ctx, e.admin, "REVOKE ALL ON DATABASE "+ident(a.Name)+" FROM PUBLIC"); err != nil {
		return a, err
	}
	if err := e.in(ctx, a.Name, func(conn *pgx.Conn) error { return extensions(ctx, conn, a, p, inDump) }); err != nil {
		return a, err
	}
	// A constraint can look at a setting of the database, so they have to be there. What
	// is refused is named when the project gets them.
	if _, err := e.settings(ctx, a.temporary, p, a.Name, false); err != nil {
		return a, err
	}
	if err := e.asksForPassword(ctx, a.Name, a.Name); err != nil {
		return a, err
	}
	if err := do(ctx, e.admin, "ALTER DATABASE "+ident(a.Name)+" CONNECTION LIMIT 3"); err != nil {
		return a, err
	}
	a.door, err = openDoor(filepath.Join(e.box.work, ".s.PGSQL.5432"), loopback+":"+e.source.port, a.Name, a.Name)
	return a, err
}

// createDatabase is for an empty database that nobody but the superuser gets into.
func createDatabase(t temporary, like backupwork.Database) string {
	sql := fmt.Sprintf("CREATE DATABASE %s OID = %d OWNER = %s TEMPLATE = template0 CONNECTION LIMIT = 0 ENCODING = %s LOCALE_PROVIDER = %s LC_COLLATE = %s LC_CTYPE = %s",
		ident(t.Name), t.OID, ident(t.Name), literal(like.Encoding), ident(like.Provider), literal(like.Collate), literal(like.Ctype))
	switch like.Provider {
	case "icu":
		sql += " ICU_LOCALE = " + literal(like.Locale)
	case "builtin":
		sql += " BUILTIN_LOCALE = " + literal(like.Locale)
	}
	if like.ICURules != "" {
		sql += " ICU_RULES = " + literal(like.ICURules)
	}
	return sql
}

// offered reports whether the console offers an extension (ADR-028). The owner can turn
// each of these on there, so a restore makes them with full rights and asks nobody.
func offered(name string) bool {
	_, listed := pgextensions.Find(name)
	return listed
}

// withOffered adds the extensions of the backup that the console offers to those that
// the superuser may make, also for a database that was deleted and for a file from
// another server. Whether one is added depends on its name alone, which has to stand
// on the fixed list. The rights on its objects are left out: they are text of the file,
// and beside the description of a present database rightsOnExtension would give them
// all. So is the version: packages keep the scripts of old ones, and the file could
// choose one with a known hole, so the server makes the one it would make now. Without
// an inventory nobody knows the schema, and nothing is added.
func withOffered(approved []backupwork.Extension, known *backupwork.Database) []backupwork.Extension {
	if known == nil {
		return approved
	}
	approved = slices.Clip(approved) // the caller uses its list again
	for _, x := range known.Extensions {
		if offered(x.Name) && !slices.ContainsFunc(approved, func(a backupwork.Extension) bool { return a.Name == x.Name }) {
			approved = append(approved, backupwork.Extension{Name: x.Name, Schema: x.Schema})
		}
	}
	return approved
}

// extensionsHere are those that this server has the files of. It is true for one that only
// a superuser can make.
func (s *server) extensionsHere(ctx context.Context) (map[string]bool, error) {
	here := map[string]bool{}
	var name string
	var super bool
	rows, _ := s.admin.Query(ctx, `SELECT name, bool_and(superuser AND NOT trusted) FROM pg_available_extension_versions GROUP BY name`)
	if _, err := pgx.ForEachRow(rows, []any{&name, &super}, func() error { here[name] = super; return nil }); err != nil {
		return nil, withoutText(err)
	}
	return here, nil
}

// extensions makes those that only the superuser can make. The dump makes the others
// itself, and then they belong to the project. It runs in a database that was
// made from template0 a moment ago and that nobody but the superuser gets into, so the
// script of an extension finds nothing there that a project wrote.
func extensions(ctx context.Context, conn *pgx.Conn, a *attempt, p *piece, inDump map[string]bool) error {
	for _, x := range p.approved {
		if !inDump[x.Name] {
			continue
		}
		var super bool
		if err := conn.QueryRow(ctx, `SELECT COALESCE(bool_and(superuser AND NOT trusted), true) FROM pg_available_extension_versions WHERE name = $1`, x.Name).Scan(&super); err != nil {
			return err
		}
		if !super {
			continue
		}
		if err := extension(ctx, conn, a, p, x.Name); err != nil {
			return err
		}
		if err := rightsOnExtension(ctx, conn, a, p, x); err != nil {
			return err
		}
	}
	return nil
}

func extension(ctx context.Context, conn *pgx.Conn, a *attempt, p *piece, name string) error {
	i := slices.IndexFunc(p.approved, func(x backupwork.Extension) bool { return x.Name == name })
	var known backupwork.Extension
	if i >= 0 {
		known = p.approved[i]
	}
	var there, super bool
	var version, fixed string
	var needs []string
	// The version from before, when it is still installed. A newer one is what the owner
	// would get from the dump as well.
	err := conn.QueryRow(ctx, `SELECT EXISTS (SELECT FROM pg_extension e WHERE e.extname = v.name), v.version, v.superuser AND NOT v.trusted, COALESCE(v.schema, '')::text, COALESCE(v.requires, '{}')::text[]
		FROM pg_available_extension_versions v JOIN pg_available_extensions x ON x.name = v.name
		WHERE v.name = $1 ORDER BY v.version = $2 DESC, v.version = x.default_version DESC LIMIT 1`, name, known.Version).Scan(&there, &version, &super, &fixed, &needs)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return noExtension(name, errNotInstalled)
	case err != nil:
		return err
	case there:
		return nil
	case super && i < 0:
		return noExtension(name, errNotAllowed)
	}
	for _, need := range needs {
		if err := extension(ctx, conn, a, p, need); err != nil {
			return err
		}
	}
	as := ""
	if !super {
		as = a.Name // so that it belongs to the project later, as if the dump had made it
	}
	statement := "CREATE EXTENSION " + ident(name)
	if schema := cmp.Or(fixed, known.Schema); schema != "" {
		statement += " SCHEMA " + ident(schema)
		if err := conn.QueryRow(ctx, `SELECT EXISTS (SELECT FROM pg_namespace WHERE nspname = $1)`, schema).Scan(&there); err != nil {
			return err
		}
		if !there {
			if err := do(ctx, conn, "CREATE SCHEMA "+ident(schema)+" AUTHORIZATION "+ident(a.Name)); err != nil {
				return noExtension(name, err)
			}
			a.schemas[plain(schema)] = true
		}
	}
	if err := together(ctx, conn, as, statement+" VERSION "+literal(version)); err != nil {
		return noExtension(name, err)
	}
	return nil
}

// count compares the tables with what the backup says about them.
func count(ctx context.Context, conn *pgx.Conn, want map[string]int64) error {
	if want == nil {
		return nil
	}
	rows, _ := conn.Query(ctx, strings.TrimSuffix(rowCountSQL, `\gexec`))
	statements, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return withoutText(err)
	}
	got := map[string]int64{}
	for _, statement := range statements {
		var name string
		var n int64
		if err := conn.QueryRow(ctx, statement).Scan(&name, &n); err != nil {
			return withoutText(err)
		}
		got[name] = n
	}
	for _, name := range slices.Sorted(maps.Keys(want)) {
		if n, ok := got[name]; !ok || n != want[name] {
			return &restoreError{code: backupwork.FailedRows, detail: plain(name), err: fmt.Errorf("%q has %d rows instead of %d", name, n, want[name])}
		}
	}
	return nil
}

// handOver gives everything in the database, and the database, to the project. One
// table after the other: all at once would need more locks than PostgreSQL has room
// for.
func handOver(ctx context.Context, conn *pgx.Conn, login, owner string) error {
	rows, _ := conn.Query(ctx, `SELECT format('ALTER %s %I.%I OWNER TO ', CASE c.relkind WHEN 'v' THEN 'VIEW' WHEN 'm' THEN 'MATERIALIZED VIEW' WHEN 'f' THEN 'FOREIGN TABLE' WHEN 'S' THEN 'SEQUENCE' ELSE 'TABLE' END, n.nspname, c.relname)
		FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
		WHERE pg_get_userbyid(c.relowner) = $1 AND c.relkind IN ('r', 'p', 'v', 'm', 'f', 'S')
		  AND NOT (c.relkind = 'S' AND EXISTS (SELECT FROM pg_depend d WHERE d.classid = 'pg_class'::regclass AND d.objid = c.oid AND d.refclassid = 'pg_class'::regclass AND d.deptype IN ('a', 'i')))`, login)
	statements, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return withoutText(err)
	}
	for _, statement := range statements {
		if _, err := conn.Exec(ctx, statement+ident(owner)); err != nil {
			return withoutText(err)
		}
	}
	done()
	return together(ctx, conn, "", "REASSIGN OWNED BY "+ident(login)+" TO "+ident(owner), "DROP OWNED BY "+ident(login))
}
