package carejob

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/SSujitX/redgres/internal/hostsystem"
	"github.com/SSujitX/redgres/internal/pgextensions"
	"github.com/SSujitX/redgres/internal/servercare"
)

const (
	shop      = "shop_7f" // the project database of these tests; no script may hold its name
	ourFile   = "/etc/postgresql/18/main/conf.d/" + pgextensions.PreloadFile
	neighbour = "/etc/postgresql/18/main/conf.d/redgres-listen.conf"
	ourLimits = "/etc/postgresql/18/main/conf.d/" + limitsFile
	library   = "/usr/lib/postgresql/18/lib/pg_stat_statements.so"

	// What psql says can name things of the project. It may reach the output of the run
	// and nothing else.
	inTheWay = "column secret_column of table secret_table depends on type vector"
)

// The scripts are constants, so this list is complete: a text with a name in it
// would be another text.
var scripts = []string{databaseQuestion, turnOnTrusted, turnOnMoved, turnOnInPlace, turnOff, readCounters, preloadQuestion, waitingQuestion,
	updateQuestion, updateTrusted, updateMoved, updateInPlace}

// postgresCall is one start of a program as the account postgres.
type postgresCall struct {
	program string
	args    []string
	script  string
}

// variables are what psql got with -v, besides its own two.
func (c postgresCall) variables() map[string]string {
	found := map[string]string{}
	for i, arg := range c.args {
		if name, value, ok := strings.Cut(arg, "="); ok && i > 0 && c.args[i-1] == "-v" && name != "ON_ERROR_STOP" && name != "VERBOSITY" {
			found[name] = value
		}
	}
	return found
}

var dbname = regexp.MustCompile(` dbname='((?:[^'\\]|\\.)*)' `)

func (c postgresCall) database() string {
	if m := dbname.FindStringSubmatch(c.args[len(c.args)-1]); m != nil {
		return strings.NewReplacer(`\\`, `\`, `\'`, `'`).Replace(m[1])
	}
	return ""
}

// fakePostgres is a PostgreSQL in memory with the folder of its settings. What psql
// answers is up to its fields.
type fakePostgres struct {
	t *testing.T

	down   bool // nothing listens on the socket
	closed bool // PostgreSQL answers, but the database of the request lets nobody in
	// What the question about one database finds.
	database string // JSON, or null when there is none of that name
	offered  string // JSON, or null when the files of the extension are not here
	on       bool
	own      bool              // the project has functions of its own in the schema public
	holds    bool              // a table of the project is a part of the extension
	writers  int               // how often another transaction of the database still writes
	refuse   map[string]string // the SQLSTATE that a script ends with; "lost" breaks the connection
	print    map[string]string // what a script prints, when not what it should
	hang     bool              // every script runs until it is stopped

	// An update. Where versions has nothing for a database, the extension is off there.
	versions map[string]string
	newest   string            // the version that PostgreSQL offers
	fixed    bool              // the version in the databases cannot be moved, whatever the new one can
	pathless bool              // no script leads from one to the other
	server   string            // the version of the running PostgreSQL
	binary   string            // and what its program on the disk says
	taken    bool              // a table of the extension is one of the project
	trouble  map[string]string // by database: the SQLSTATE of its update, or "down"
	onUpdate func(database string)

	// The settings and the start.
	files   map[string]string
	running string   // shared_preload_libraries of the running server
	source  string   // where that came from
	others  []string // other files that set it now
	broken  int      // other lines that PostgreSQL cannot use
	waits   bool     // a file has a setting that counts from the next restart
	unread  bool     // conf.d is not read
	deaf    bool     // a start does not look at the file
	without string   // PostgreSQL does not start when it is to load this
	dies    bool     // after a start that failed it never starts again
	dead    bool
	unsafe  error // why the file of the job cannot be read
	full    error // why nothing can be written
	onWrite func()

	calls    []postgresCall
	changes  []string // every write and removal
	restarts []string
}

func newFakePostgres(t *testing.T) *fakePostgres {
	return &fakePostgres{
		t: t, database: `{"template":false,"open":true,"superuser":false}`, offered: offer(true, true), source: "default",
		newest: "1.0.0", server: "18.7", binary: "postgres (PostgreSQL) 18.7\n",
		refuse: map[string]string{}, print: map[string]string{}, files: map[string]string{neighbour: "listen_addresses = '127.0.0.1'\n"},
	}
}

// offer is what PostgreSQL says about an extension whose files are here.
func offer(trusted, relocatable bool) string {
	return fmt.Sprintf(`{"trusted":%t,"relocatable":%t,"schema":false,"requires":[]}`, trusted, relocatable)
}

func (f *fakePostgres) AsPostgres(ctx context.Context, input, program string, args ...string) (string, string, int, error) {
	call := postgresCall{program: program, args: slices.Clone(args), script: input}
	f.calls = append(f.calls, call)
	bin, name, _ := strings.Cut(program, "/bin/")
	if bin != "/usr/lib/postgresql/18" && bin != "/usr/pgsql-18" {
		f.t.Errorf("a program of another PostgreSQL: %s", program)
	}
	if name == "pg_isready" {
		if got := strings.Join(args, " "); got != "-q -h /run/postgresql -p 5432 -t 5" || input != "" {
			f.t.Errorf("pg_isready %s, with %q", got, input)
		}
		if f.down {
			return "", "", 2, nil
		}
		return "", "", 0, nil
	}
	if name == "postgres" {
		if got := strings.Join(args, " "); got != "--version" || input != "" {
			f.t.Errorf("postgres %s, with %q", got, input)
		}
		if f.binary == "" {
			return "", "error while loading shared libraries\n", 127, nil
		}
		return f.binary, "", 0, nil
	}
	if name != "psql" || !slices.Contains(scripts, input) {
		f.t.Errorf("%s with a text that is none of the scripts:\n%s", program, input)
	}
	// Nothing reads a file of the account, an error ends the script, and psql prints
	// the SQLSTATE. Everything else on the command line is a variable or the way there.
	if got := strings.Join(args[:min(len(args), 8)], " "); got != "-X -q -A -t -v ON_ERROR_STOP=1 -v VERBOSITY=verbose" {
		f.t.Errorf("psql %s", got)
	}
	database := call.database()
	want := "host=/run/postgresql port=5432 user=postgres dbname='" + strings.NewReplacer(`\`, `\\`, `'`, `\'`).Replace(database) + "'" +
		" client_encoding=UTF8 connect_timeout=10 application_name=redgres-care options='" + sessionOptions + "'"
	if rest := args[8+2*len(call.variables()):]; len(rest) != 2 || rest[0] != "-d" || rest[1] != want || database == "" {
		f.t.Errorf("psql connects with %q", rest)
	}
	if f.hang {
		<-ctx.Done()
		return "", "Cancel request sent\nFEHLER:  57014: Anfrage wurde storniert\n", 3, nil
	}
	if f.down || f.closed && database != adminDatabase {
		return "", `psql: error: connection to server on socket "/run/postgresql/.s.PGSQL.5432" failed` + "\n", psqlNoConnection, nil
	}
	// The server of these tests speaks German: only the SQLSTATE may count.
	switch state := f.refuse[input]; state {
	case "":
	case "lost":
		return "", "psql: error: connection to server was lost\n", psqlNoConnection, nil
	default:
		return "", "FEHLER:  " + state + ": das geht nicht\nDETAIL:  " + inTheWay + "\nLOCATION:  somewhere, file.c:1\n", 3, nil
	}
	if text, ok := f.print[input]; ok {
		return text, "", 0, nil
	}
	switch input {
	case databaseQuestion:
		if database == adminDatabase || database != call.variables()["database"] {
			f.t.Errorf("asked the database %q about %q", database, call.variables()["database"])
		}
		return fmt.Sprintf(`{"database" : %s, "offered" : %s, "on" : %t, "holds" : %t, "loaded" : %q}`+"\n", f.database, f.offered, f.on, f.holds, f.running), "", 0, nil
	case preloadQuestion:
		if database != adminDatabase {
			f.t.Errorf("asked the database %q about the start of PostgreSQL", database)
		}
		if got := call.variables()["limits"]; got != "/etc/postgresql/18/main/conf.d/redgres-limits.conf" {
			f.t.Errorf("the file of the limits is %q", got)
		}
		return f.settings(call.variables()["file"]), "", 0, nil
	case waitingQuestion:
		if database != adminDatabase {
			f.t.Errorf("asked the database %q about the settings", database)
		}
		if f.waits {
			return "t\n", "", 0, nil
		}
		return "f\n", "", 0, nil
	case turnOnInPlace:
		if f.writers > 0 {
			f.writers--
			return openWriters + "\n", "", 0, nil
		}
		if f.own {
			return ownFunctions + "\n", "", 0, nil
		}
		f.on = true
		return madeInPlace + "\n", "", 0, nil
	case updateQuestion:
		if database == adminDatabase || database != call.variables()["database"] {
			f.t.Errorf("asked the database %q about %q", database, call.variables()["database"])
		}
		on := "null"
		if version, is := f.versions[database]; is {
			on = fmt.Sprintf(`{"version":%q,"relocatable":%t}`, version, !f.fixed)
		}
		offered := strings.Replace(f.offered, "{", fmt.Sprintf(`{"version":%q,`, f.newest), 1)
		return fmt.Sprintf(`{"database" : %s, "offered" : %s, "on" : %s, "path" : %t, "server" : %q}`+"\n", f.database, offered, on, !f.pathless, f.server), "", 0, nil
	case updateTrusted, updateMoved, updateInPlace:
		return f.update(database, call)
	case turnOnTrusted, turnOnMoved:
		f.on = true
	case readCounters:
		if database != adminDatabase || !strings.Contains(f.running, "pg_stat_statements") {
			f.t.Errorf("made the counters readable in %q, with %q loaded", database, f.running)
		}
	case turnOff:
		f.on = false
	}
	return "", "", 0, nil
}

// update gives one database the version that psql was told.
func (f *fakePostgres) update(database string, call postgresCall) (string, string, int, error) {
	if f.onUpdate != nil {
		f.onUpdate(database)
	}
	switch state := f.trouble[database]; state {
	case "":
	case "down":
		f.down = true
		return "", "psql: error: connection to server was lost\n", psqlNoConnection, nil
	default:
		return "", "FEHLER:  " + state + ": das geht nicht\nDETAIL:  " + inTheWay + "\n", 3, nil
	}
	switch {
	case call.script == updateInPlace && f.writers > 0:
		f.writers--
		return openWriters + "\n", "", 0, nil
	case call.script == updateTrusted:
	case f.own:
		return ownFunctions + "\n", "", 0, nil
	case f.taken:
		return ownTables + "\n", "", 0, nil
	}
	f.versions[database] = call.variables()["version"]
	if call.script == updateTrusted {
		return "", "", 0, nil
	}
	return madeInPlace + "\n", "", 0, nil
}

var preloadLine = regexp.MustCompile(`(?m)^shared_preload_libraries = '(.*)'$`)

// setting is what a file sets, and false when it does not.
func (f *fakePostgres) setting(file string) (string, bool) {
	m := preloadLine.FindStringSubmatch(f.files[file])
	if m == nil || f.unread {
		return "", false
	}
	return m[1], true
}

// settings answers the question about shared_preload_libraries as PostgreSQL does.
func (f *fakePostgres) settings(file string) string {
	type row struct {
		File    string `json:"file"`
		Setting string `json:"setting"`
	}
	rows := []row{}
	if setting, set := f.setting(file); set {
		rows = append(rows, row{file, setting})
	}
	for _, other := range f.others {
		rows = append(rows, row{other, "theirs"})
	}
	body, err := json.Marshal(map[string]any{"running": f.running, "source": f.source, "rows": rows, "refused": f.broken})
	if err != nil {
		f.t.Fatal(err)
	}
	return string(body) + "\n"
}

func (f *fakePostgres) ReadSetting(path string) ([]byte, error) {
	if f.unsafe != nil {
		return nil, f.unsafe
	}
	body, ok := f.files[path]
	if !ok {
		return nil, fs.ErrNotExist
	}
	return []byte(body), nil
}

func (f *fakePostgres) WriteSetting(path string, body []byte, like string) error {
	if f.full != nil {
		return f.full
	}
	f.changes = append(f.changes, "write "+path+" like "+like)
	f.files[path] = string(body)
	if f.onWrite != nil {
		f.onWrite()
	}
	return nil
}

func (f *fakePostgres) RemoveSetting(path string) error {
	f.changes = append(f.changes, "remove "+path)
	delete(f.files, path)
	return nil
}

// Restart reads the file of the job as a start of PostgreSQL does.
func (f *fakePostgres) Restart(_ context.Context, unit string) (string, error) {
	f.restarts = append(f.restarts, unit)
	setting, set := f.setting(ourFile)
	if f.dead || f.without != "" && slices.Contains(splitLibraries(setting), f.without) {
		f.down, f.dead = true, f.dies
		return "Job for " + unit + " failed because the control process exited with error code.\n", errors.New("exit status 1")
	}
	f.down = false
	if !f.deaf {
		f.running, f.source = setting, "default"
		if set {
			f.source = "configuration file"
		}
	}
	return "", nil
}

// asked are the scripts that psql ran, in their order.
func (f *fakePostgres) asked() []string {
	var list []string
	for _, call := range f.calls {
		if strings.HasSuffix(call.program, "/psql") {
			list = append(list, call.script)
		}
	}
	return list
}

// withPostgres is a server that was looked at, so that nothing but the action asks
// PostgreSQL afterwards.
func withPostgres(t *testing.T) (*server, *fakePostgres) {
	t.Helper()
	s, _ := looked(t)
	pg := newFakePostgres(t)
	s.pg = pg
	return s, pg
}

func TestExtensionScriptsHoldNoNames(t *testing.T) {
	variable := regexp.MustCompile(`:["']?[A-Za-z_]+["']?`)
	allowed := []string{`:"extension"`, `:'extension'`, `:"scratch"`, `:'database'`, `:'file'`, `:'limits'`, `:free`, `:quiet`, `:missing`, `:'place'`, `:'version'`, `:'scratch'`, `:"home"`, `:untouched`}
	for _, script := range scripts {
		if strings.Contains(strings.ToUpper(script), "CASCADE") {
			t.Errorf("a script removes more than it names:\n%s", script)
		}
		for _, name := range append([]string{shop}, notProjects[1:]...) {
			if strings.Contains(script, name) {
				t.Errorf("a script holds the name %s:\n%s", name, script)
			}
		}
		for _, entry := range pgextensions.All() {
			// This one is only for the library that counts queries.
			if script == readCounters && entry.Name == "pg_stat_statements" {
				continue
			}
			if regexp.MustCompile(`\b` + regexp.QuoteMeta(entry.Name) + `\b`).MatchString(script) {
				t.Errorf("a script holds the name %s:\n%s", entry.Name, script)
			}
		}
		// A cast has two colons, and psql leaves it alone.
		for _, found := range variable.FindAllString(strings.ReplaceAll(script, "::", ""), -1) {
			if !slices.Contains(allowed, found) {
				t.Errorf("a script uses %s:\n%s", found, script)
			}
		}
	}
	// The only way out of the script that makes an extension where the project can
	// write: psql takes anything but a yes for a no.
	if !strings.Contains(turnOnInPlace, "\\if :free\nCREATE EXTENSION") || strings.Count(turnOnInPlace, "CREATE EXTENSION") != 1 {
		t.Errorf("the extension is made without the answer:\n%s", turnOnInPlace)
	}
	// Each question is a statement of its own, in this order: what the one before let
	// through has to be seen by the next.
	at := 0
	for _, part := range []string{"\\set place public\n", "BEGIN ISOLATION LEVEL READ COMMITTED;", "LOCK TABLE", "pg_type", "pg_stat_activity", "pg_prepared_xacts", "\\if :quiet\nSELECT", "pg_proc p", "pg_operator o", "pg_type t", "\\if :free"} {
		next := strings.Index(turnOnInPlace[at:], part)
		if next < 0 {
			t.Fatalf("%q does not come next:\n%s", part, turnOnInPlace)
		}
		at += next
	}
}

// A function in a transaction that has not ended is seen by nobody, and it is there
// as soon as that transaction ends.
func TestExtensionOnWaitsForOtherTransactions(t *testing.T) {
	for writers, failed := range map[int]string{1: "", inPlaceTries - 1: "", inPlaceTries: servercare.FailedDatabaseBusy, 1000: servercare.FailedDatabaseBusy} {
		s, pg := withPostgres(t)
		s.poll = time.Millisecond
		pg.offered, pg.writers = offer(false, false), writers
		run := s.do(servercare.Request{Action: servercare.ExtensionOn, Extension: "postgis", Database: shop})
		if asked := len(pg.asked()) - 1; run.Failed != failed || pg.on != (failed == "") || asked != min(writers+1, inPlaceTries) {
			t.Errorf("%d times: failed %q after %d tries, on %t", writers, run.Failed, asked, pg.on)
		}
	}
	s, pg := withPostgres(t)
	s.poll = time.Millisecond
	pg.offered, pg.writers, pg.own = offer(false, false), 2, true
	if run := s.do(servercare.Request{Action: servercare.ExtensionOn, Extension: "postgis", Database: shop}); run.Failed != servercare.FailedOwnFunctions || pg.on {
		t.Errorf("the transaction left a function: failed %q, on %t", run.Failed, pg.on)
	}
}

func TestExtensionOn(t *testing.T) {
	needs := func(requires string, schema bool) string {
		return fmt.Sprintf(`{"trusted":true,"relocatable":true,"schema":%t,"requires":[%s]}`, schema, requires)
	}
	for name, c := range map[string]struct {
		extension string
		set       func(pg *fakePostgres)
		failed    string
		change    string // the script after the question
		on        bool
	}{
		"trusted":                         {"citext", func(pg *fakePostgres) {}, "", turnOnTrusted, true},
		"trusted, and it cannot be moved": {"citext", func(pg *fakePostgres) { pg.offered = offer(true, false) }, "", turnOnTrusted, true},
		"not trusted":                     {"vector", func(pg *fakePostgres) { pg.offered = offer(false, true) }, "", turnOnMoved, true},
		"it cannot be moved":              {"postgis", func(pg *fakePostgres) { pg.offered = offer(false, false) }, "", turnOnInPlace, true},
		"it cannot be moved, and the project has functions": {"postgis", func(pg *fakePostgres) { pg.offered, pg.own = offer(false, false), true },
			servercare.FailedOwnFunctions, turnOnInPlace, false},
		"psql does not say whether it was made": {"postgis", func(pg *fakePostgres) { pg.offered, pg.print[turnOnInPlace] = offer(false, false), "" },
			servercare.FailedInternal, turnOnInPlace, false},
		"its files are not here": {"vector", func(pg *fakePostgres) { pg.offered = "null" }, servercare.FailedNotInstalled, "", false},
		"it is on already":       {"vector", func(pg *fakePostgres) { pg.offered, pg.on = offer(false, true), true }, "", "", true},
		"its library is not loaded": {"pg_stat_statements", func(pg *fakePostgres) { pg.offered, pg.running = offer(false, true), "auto_explain" },
			servercare.FailedNotLoaded, "", false},
		"its library is loaded": {"pg_stat_statements", func(pg *fakePostgres) {
			pg.offered, pg.running = offer(false, true), `auto_explain, "pg_stat_statements"`
		},
			"", turnOnMoved, true},
		"it needs another extension": {"citext", func(pg *fakePostgres) { pg.offered = needs(`"plpgsql","cube"`, false) }, servercare.FailedUnsupported, "", false},
		"it needs only plpgsql":      {"citext", func(pg *fakePostgres) { pg.offered = needs(`"plpgsql"`, false) }, "", turnOnTrusted, true},
		"it has a schema of its own": {"citext", func(pg *fakePostgres) { pg.offered = needs("", true) }, servercare.FailedUnsupported, "", false},

		"there is no such database": {"citext", func(pg *fakePostgres) { pg.database = "null" }, servercare.FailedInvalid, "", false},
		"a template": {"citext", func(pg *fakePostgres) { pg.database = `{"template":true,"open":true,"superuser":false}` },
			servercare.FailedInvalid, "", false},
		"it takes no connections": {"citext", func(pg *fakePostgres) { pg.database = `{"template":false,"open":false,"superuser":false}` },
			servercare.FailedInvalid, "", false},
		"it belongs to an administrator": {"citext", func(pg *fakePostgres) { pg.database = `{"template":false,"open":true,"superuser":true}` },
			servercare.FailedInvalid, "", false},
		"it was deleted meanwhile": {"citext", func(pg *fakePostgres) { pg.closed = true }, servercare.FailedInvalid, "", false},
		"PostgreSQL is down":       {"citext", func(pg *fakePostgres) { pg.down = true }, servercare.FailedPostgres, "", false},
		"PostgreSQL answers something else": {"citext", func(pg *fakePostgres) { pg.print[databaseQuestion] = `{"database":null,"owner":"x"}` },
			servercare.FailedInternal, "", false},

		"a lock is in the way": {"citext", func(pg *fakePostgres) { pg.refuse[turnOnTrusted] = "55P03" }, servercare.FailedDatabaseBusy, turnOnTrusted, false},
		"PostgreSQL refuses": {"vector", func(pg *fakePostgres) { pg.offered, pg.refuse[turnOnMoved] = offer(false, true), "42710" },
			servercare.FailedDatabase, turnOnMoved, false},
		"there is no schema public": {"postgis", func(pg *fakePostgres) { pg.offered, pg.refuse[turnOnInPlace] = offer(false, false), "3F000" },
			servercare.FailedDatabase, turnOnInPlace, false},
		"the connection breaks": {"citext", func(pg *fakePostgres) { pg.refuse[turnOnTrusted] = "lost" }, servercare.FailedPostgres, turnOnTrusted, false},
	} {
		s, pg := withPostgres(t)
		c.set(pg)
		run := s.do(servercare.Request{Action: servercare.ExtensionOn, Extension: c.extension, Database: shop})
		want := []string{databaseQuestion}
		if c.change != "" {
			want = append(want, c.change)
		}
		if c.extension == "pg_stat_statements" && c.failed == "" {
			want = append(want, readCounters)
		}
		if run.Failed != c.failed || run.EndedAt == nil || !slices.Equal(pg.asked(), want) || pg.on != c.on {
			t.Errorf("%s: failed %q, %d scripts, on %t", name, run.Failed, len(pg.asked()), pg.on)
		}
		if len(pg.changes) > 0 || len(pg.restarts) > 0 {
			t.Errorf("%s: a file was written or PostgreSQL restarted: %v %v", name, pg.changes, pg.restarts)
		}
		if steps := strings.Join(s.sys.steps, " "); steps != "- database -" {
			t.Errorf("%s: steps %s", name, steps)
		}
		for _, call := range pg.calls {
			if !strings.HasSuffix(call.program, "/psql") {
				continue
			}
			vars := call.variables()
			want, where := map[string]string{"extension": c.extension}, shop
			switch call.script {
			case readCounters:
				want, where = nil, adminDatabase
			case databaseQuestion:
				want["database"] = shop
			case turnOnMoved:
				if !scratchName.MatchString(vars["scratch"]) {
					t.Errorf("%s: the schema is called %q", name, vars["scratch"])
				}
				want["scratch"] = vars["scratch"]
			}
			if call.database() != where || fmt.Sprint(vars) != fmt.Sprint(want) {
				t.Errorf("%s: psql in %q with %v", name, call.database(), vars)
			}
		}
		// The output says what is done and where, before it is done.
		if out := s.sys.files[servercare.OutputFile]; c.change != "" && !strings.Contains(out, "Turning "+c.extension+" on in the database "+shop) {
			t.Errorf("%s: the output is\n%s", name, out)
		}
	}
}

func TestExtensionOnKeepsOutOfOtherDatabases(t *testing.T) {
	// The console checks its own list first, and these names have the shape of a name.
	for _, database := range notProjects {
		for _, action := range []servercare.Action{servercare.ExtensionOn, servercare.ExtensionOff} {
			s, pg := withPostgres(t)
			pg.on = action == servercare.ExtensionOff
			run := s.do(servercare.Request{Action: action, Extension: "citext", Database: database})
			if run.Failed != servercare.FailedInvalid || len(pg.calls) > 0 || len(pg.changes) > 0 {
				t.Errorf("%s in %s: failed %q after %d programs", action, database, run.Failed, len(pg.calls))
			}
		}
	}
	// A request cannot hold these, but the job checks by itself.
	for _, database := range []string{"", "shop\n", "shop\x00", "shop\t7f", "\xff", "shop\u202e", "postgresql://shop", strings.Repeat("x", 64)} {
		s, pg := withPostgres(t)
		s.run.Database = database
		entry, _ := pgextensions.Find("citext")
		pg18 := cluster{major: 18, version: "18", name: "main"}
		for _, err := range []error{s.extensionOn(t.Context(), pg18, entry), s.extensionOff(t.Context(), pg18, entry)} {
			if reasonOf(err) != servercare.FailedInvalid || len(pg.calls) > 0 {
				t.Errorf("%q: %v after %d programs", database, err, len(pg.calls))
			}
		}
		if _, err := s.psql(t.Context(), pg18, database, askTime, databaseQuestion); reasonOf(err) != servercare.FailedInvalid || len(pg.calls) > 0 {
			t.Errorf("psql in %q: %v", database, err)
		}
	}
}

func TestExtensionScratchSchemaIsRandom(t *testing.T) {
	seen := map[string]bool{}
	s, pg := withPostgres(t)
	pg.offered = offer(false, true)
	for range 50 {
		pg.on = false
		if run := s.do(servercare.Request{Action: servercare.ExtensionOn, Extension: "vector", Database: shop}); run.Failed != "" {
			t.Fatal(run.Failed)
		}
		name := pg.calls[len(pg.calls)-1].variables()["scratch"]
		if !scratchName.MatchString(name) || seen[name] {
			t.Fatalf("the schema is called %q, for the second time: %t", name, seen[name])
		}
		seen[name] = true
	}
}

func TestExtensionOff(t *testing.T) {
	for name, c := range map[string]struct {
		set    func(pg *fakePostgres)
		failed string
		change bool
		on     bool
	}{
		"on":                                     {func(pg *fakePostgres) {}, "", true, false},
		"off already":                            {func(pg *fakePostgres) { pg.on = false }, "", false, false},
		"its files are gone":                     {func(pg *fakePostgres) { pg.offered = "null" }, "", true, false},
		"a table of the project is a part of it": {func(pg *fakePostgres) { pg.holds = true }, servercare.FailedInUse, false, true},
		"something needs it":                     {func(pg *fakePostgres) { pg.refuse[turnOff] = "2BP01" }, servercare.FailedInUse, true, true},
		"a lock is in the way":                   {func(pg *fakePostgres) { pg.refuse[turnOff] = "55P03" }, servercare.FailedDatabaseBusy, true, true},
		"PostgreSQL refuses":                     {func(pg *fakePostgres) { pg.refuse[turnOff] = "42501" }, servercare.FailedDatabase, true, true},
		"the connection breaks":                  {func(pg *fakePostgres) { pg.refuse[turnOff] = "lost" }, servercare.FailedPostgres, true, true},
		"there is no such database":              {func(pg *fakePostgres) { pg.database = "null" }, servercare.FailedInvalid, false, true},
		"it belongs to an administrator": {func(pg *fakePostgres) { pg.database = `{"template":false,"open":true,"superuser":true}` },
			servercare.FailedInvalid, false, true},
		"it was deleted meanwhile": {func(pg *fakePostgres) { pg.closed = true }, servercare.FailedInvalid, false, true},
		"PostgreSQL is down":       {func(pg *fakePostgres) { pg.down = true }, servercare.FailedPostgres, false, true},
	} {
		s, pg := withPostgres(t)
		pg.on = true
		c.set(pg)
		run := s.do(servercare.Request{Action: servercare.ExtensionOff, Extension: "uuid-ossp", Database: shop})
		want := []string{databaseQuestion}
		if c.change {
			want = append(want, turnOff)
		}
		if run.Failed != c.failed || run.EndedAt == nil || !slices.Equal(pg.asked(), want) || pg.on != c.on || len(pg.changes) > 0 || len(pg.restarts) > 0 {
			t.Errorf("%s: failed %q, %d scripts, on %t", name, run.Failed, len(pg.asked()), pg.on)
		}
		if last := pg.calls[len(pg.calls)-1]; c.change && (last.database() != shop || fmt.Sprint(last.variables()) != "map[extension:uuid-ossp]") {
			t.Errorf("%s: psql in %q with %v", name, last.database(), last.variables())
		}
	}
}

// What is in the way of turning an extension off is a name of the project. The
// owner reads it in the output of the run. The record, which the console keeps and
// the audit quotes, and the journal of the system never get it.
func TestExtensionRefusalStaysInTheOutput(t *testing.T) {
	s, pg := withPostgres(t)
	journal := &bytes.Buffer{}
	s.log = slog.New(slog.NewTextHandler(journal, nil))
	pg.on, pg.refuse[turnOff] = true, "2BP01"
	run := s.do(servercare.Request{Action: servercare.ExtensionOff, Extension: "vector", Database: shop})
	out := s.sys.files[servercare.OutputFile]
	if run.Failed != servercare.FailedInUse || !strings.Contains(out, inTheWay) || !strings.Contains(out, "2BP01") {
		t.Errorf("failed %q, and the output is\n%s", run.Failed, out)
	}
	if !strings.Contains(journal.String(), "the action failed") {
		t.Fatalf("the journal is\n%s", journal)
	}
	for where, text := range map[string]string{"the record": s.sys.files[servercare.RunFile], "the journal": journal.String()} {
		if strings.Contains(text, "secret") || strings.Contains(text, "das geht nicht") {
			t.Errorf("%s has what PostgreSQL said:\n%s", where, text)
		}
	}
	// The name of the database is in the record, because the request is. The journal
	// has no use for it.
	if strings.Contains(journal.String(), shop) {
		t.Errorf("the journal names the database:\n%s", journal)
	}
}

func TestExtensionNeedsTheInstallersPostgres(t *testing.T) {
	requests := []servercare.Request{
		{Action: servercare.ExtensionOn, Extension: "citext", Database: shop},
		{Action: servercare.ExtensionOff, Extension: "citext", Database: shop},
		{Action: servercare.ExtensionLoad, Extension: "pg_stat_statements"},
		{Action: servercare.ExtensionUpdate, Extension: "vector", Version: "1.0.0", Targets: []string{shop}},
	}
	for _, request := range requests {
		// No way to PostgreSQL: any system but Linux.
		s, _ := looked(t)
		if run := s.do(request); run.Failed != servercare.FailedUnsupported {
			t.Errorf("%s without a way to PostgreSQL: %q", request.Action, run.Failed)
		}
		// The application alone: PostgreSQL is not the job's.
		s, pg := withPostgres(t)
		delete(s.sys.files, clusterRecord)
		if run := s.do(request); run.Failed != servercare.FailedUnsupported || len(pg.calls) > 0 {
			t.Errorf("%s on a PostgreSQL of somebody else: %q after %d programs", request.Action, run.Failed, len(pg.calls))
		}
	}
	// A look says that it does not know, and asks nobody.
	s := newServer(t)
	if who, loaded := s.preloaded(t.Context(), cluster{major: 18, version: "18", name: "main"}); who != servercare.PreloadUnknown || loaded != nil {
		t.Errorf("without a way to PostgreSQL: %s %v", who, loaded)
	}
}

func TestExtensionPsql(t *testing.T) {
	pg18 := cluster{major: 18, version: "18", name: "main"}
	s, pg := withPostgres(t)

	// AlmaLinux keeps the programs elsewhere. The fake checks the rest of the command.
	s.sys.family = hostsystem.RHEL
	if _, err := s.psql(t.Context(), pg18, shop, askTime, databaseQuestion, "database="+shop, "extension=citext"); err != nil {
		t.Fatal(err)
	}
	if !s.ready(t.Context(), pg18) || pg.calls[0].program != "/usr/pgsql-18/bin/psql" || pg.calls[1].program != "/usr/pgsql-18/bin/pg_isready" {
		t.Errorf("programs: %s, %s", pg.calls[0].program, pg.calls[1].program)
	}
	s.sys.family = hostsystem.Debian
	if _, err := s.psql(t.Context(), pg18, shop, askTime, turnOff, "extension=citext"); err != nil || pg.calls[2].program != "/usr/lib/postgresql/18/bin/psql" {
		t.Errorf("%s: %v", pg.calls[2].program, err)
	}

	// The settings of the session are the ones that a project could turn against the
	// administrator, and they come before the session begins.
	for _, option := range []string{"role=none", "search_path=pg_catalog", "local_preload_libraries=", "default_transaction_read_only=off",
		`default_transaction_isolation=read\\ committed`, "default_transaction_deferrable=off",
		"event_triggers=off", "statement_timeout=0", "idle_session_timeout=0", "idle_in_transaction_session_timeout=0", "transaction_timeout=0", "lc_messages=C", "client_min_messages=error"} {
		if !strings.Contains(sessionOptions+" ", "-c "+option+" ") {
			t.Errorf("the session does not set %s", option)
		}
	}
	for _, script := range []string{turnOnTrusted, turnOnMoved, turnOnInPlace, turnOff, updateTrusted, updateMoved, updateInPlace} {
		if !strings.HasPrefix(script, "SET lock_timeout = '10s';\n") {
			t.Errorf("a script waits for a lock without an end:\n%s", script)
		}
	}

	// A script that takes too long is stopped, and that is no reason to say that
	// PostgreSQL is down.
	pg.hang = true
	start := time.Now()
	_, err := s.psql(t.Context(), pg18, shop, 20*time.Millisecond, turnOff, "extension=citext")
	if !errors.Is(err, errSlow) || reasonOf(whyNot(err)) != servercare.FailedDatabase || time.Since(start) > 5*time.Second {
		t.Errorf("too long: %v", err)
	}
	// A stop of the job is no answer of PostgreSQL at all.
	stopped, stop := context.WithCancel(t.Context())
	stop()
	if _, err := s.psql(stopped, pg18, shop, askTime, turnOff, "extension=citext"); !errors.Is(err, context.Canceled) || reasonOf(whyNot(err)) != servercare.FailedInterrupted {
		t.Errorf("stopped: %v", err)
	}
	pg.hang = false

	for text, want := range map[string]string{
		"ERROR:  2BP01: cannot drop extension vector because other objects depend on it\nDETAIL:  x\n":       "2BP01",
		"psql:<stdin>:3: ERROR:  55P03: canceling statement due to lock timeout\nLOCATION:  ProcSleep\n":     "55P03",
		"ОШИБКА:  42501: нет доступа\n":                                                                      "42501",
		"NOTICE:  00000: extension exists, skipping\nWARNING:  01000: x\nFEHLER:  3F000: kein Schema\n":      "3F000",
		"ERROR:  42704: no extension\nDETAIL:  the column is called ERROR:  2BP01: x\nERROR:  2BP01: late\n": "42704",
		"DETAIL:  ERROR:  2bp01: neither the word in front nor lower case is a SQLSTATE\n":                   "",
		"psql: error: connection to server on socket failed: FATAL:  database does not exist\n":              "",
		"": "",
	} {
		if got := sqlstateOf(text); got != want {
			t.Errorf("%q: SQLSTATE %q, not %q", text, got, want)
		}
	}
	// The advice to delete everything that still needs an extension is not passed on.
	const refused = "ERROR:  2BP01: cannot drop extension vector because other objects depend on it\nDETAIL:  column a of table b\n"
	if got := plainRefusal(refused + "HINT:  Use DROP ... CASCADE to drop the dependent objects too.\nLOCATION:  reportDependentObjects, dependency.c:1\n"); got != refused {
		t.Errorf("the output says %q", got)
	}
	if got, other := plainRefusal("HINT:  Install the newest version.\nNOTICE:  the end"), "HINT:  Install the newest version.\nNOTICE:  the end"; got != other {
		t.Errorf("the output says %q", got)
	}
	for state, want := range map[string]string{"55P03": servercare.FailedDatabaseBusy, "2BP01": servercare.FailedInUse, "42710": servercare.FailedDatabase,
		"57014": servercare.FailedDatabase, "": servercare.FailedDatabase} {
		if got := reasonOf(whyNot(refusal{state})); got != want {
			t.Errorf("SQLSTATE %q is %q, not %q", state, got, want)
		}
	}
	if got := reasonOf(whyNot(fmt.Errorf("%w: no such program", errNoAnswer))); got != servercare.FailedPostgres || whyNot(nil) != nil {
		t.Errorf("no answer is %q", got)
	}
}
