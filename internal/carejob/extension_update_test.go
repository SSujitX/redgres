package carejob

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/SSujitX/redgres/internal/pgextensions"
	"github.com/SSujitX/redgres/internal/servercare"
)

const blog = "blog_7f"

func update(extension string, databases ...string) servercare.Request {
	return servercare.Request{Action: servercare.ExtensionUpdate, Extension: extension, Version: "1.0.0", Targets: databases}
}

// The scripts that lead from one version to the next run with all rights, so the
// answers come first, each in a statement of its own.
func TestExtensionUpdateScripts(t *testing.T) {
	for name, c := range map[string]struct {
		script string
		parts  []string
	}{
		"in place": {updateInPlace, []string{"BEGIN ISOLATION LEVEL READ COMMITTED;", "LOCK TABLE", "pg_type", "pg_trigger IN SHARE ROW EXCLUSIVE MODE;", "AS place FROM", "pg_stat_activity",
			"pg_prepared_xacts", "\\if :quiet\nSELECT", "pg_proc p", "pg_operator o", "pg_type t", "\\if :free\nSELECT", "relowner", "pg_trigger t", "\\if :untouched\nALTER EXTENSION :\"extension\" UPDATE", "COMMIT;\n\\echo made",
			"ROLLBACK;\n\\echo own_tables", "ROLLBACK;\n\\echo own_functions", "ROLLBACK;\n\\echo open_writers"}},
		"by moving": {updateMoved, []string{"BEGIN ISOLATION LEVEL READ COMMITTED;", "AS home, :'scratch' AS place FROM", "CREATE SCHEMA", "SET SCHEMA :\"scratch\";", "pg_proc p", "pg_operator o",
			"pg_type t", "\\if :free\nSELECT", "relowner", "pg_trigger t", "\\if :untouched\nALTER EXTENSION :\"extension\" UPDATE", "SET SCHEMA :\"home\";\nDROP SCHEMA :\"scratch\";\nCOMMIT;\n\\echo made",
			"ROLLBACK;\n\\echo own_tables", "ROLLBACK;\n\\echo own_functions"}},
		"trusted": {updateTrusted, []string{"UPDATE TO :'version';"}},
	} {
		at := 0
		for _, part := range c.parts {
			next := strings.Index(c.script[at:], part)
			if next < 0 {
				t.Errorf("%s: %q does not come next:\n%s", name, part, c.script)
				break
			}
			at += next
		}
		if strings.Count(c.script, "UPDATE TO") != 1 || strings.Count(c.script, "\\if") != strings.Count(c.script, "\\endif") || strings.Count(c.script, "\\if") != strings.Count(c.script, "\\else") {
			t.Errorf("%s: an update without its answer, or a block without its end:\n%s", name, c.script)
		}
	}
}

func TestExtensionUpdate(t *testing.T) {
	// Which way it goes is what PostgreSQL says, of the new version and of the one here.
	for name, c := range map[string]struct {
		extension string
		set       func(pg *fakePostgres)
		failed    string
		change    string // the script after the question
		version   string // afterwards
		says      string
	}{
		"trusted":                         {"citext", func(pg *fakePostgres) {}, "", updateTrusted, "1.0.0", "Updating citext from 0.8.1 to 1.0.0 in the database " + shop},
		"trusted, and it cannot be moved": {"citext", func(pg *fakePostgres) { pg.offered = offer(true, false) }, "", updateTrusted, "1.0.0", ""},
		"not trusted":                     {"vector", func(pg *fakePostgres) { pg.offered = offer(false, true) }, "", updateMoved, "1.0.0", "Then it goes back to where it was"},
		"the new version cannot be moved": {"postgis", func(pg *fakePostgres) { pg.offered = offer(false, false) }, "", updateInPlace, "1.0.0", "It cannot be moved"},
		"the old version cannot be moved": {"vector", func(pg *fakePostgres) { pg.offered, pg.fixed = offer(false, true), true }, "", updateInPlace, "1.0.0", ""},
		"the project has functions": {"postgis", func(pg *fakePostgres) { pg.offered, pg.own = offer(false, false), true },
			servercare.FailedOwnFunctions, updateInPlace, "0.8.1", "has functions, operators or types of the project"},
		"the project added a function to it": {"vector", func(pg *fakePostgres) { pg.offered, pg.own = offer(false, true), true },
			servercare.FailedOwnFunctions, updateMoved, "0.8.1", ""},
		"a table of it has a trigger": {"postgis", func(pg *fakePostgres) { pg.offered, pg.taken = offer(false, false), true },
			servercare.FailedOwnFunctions, updateInPlace, "0.8.1", "belongs to the project or has a trigger"},
		"psql does not say whether it was done": {"vector", func(pg *fakePostgres) { pg.offered, pg.print[updateMoved] = offer(false, true), "" },
			servercare.FailedInternal, updateMoved, "0.8.1", ""},

		"it has that version already":       {"vector", func(pg *fakePostgres) { pg.versions[shop], pg.server, pg.pathless = "1.0.0", "18.6", true }, "", "", "1.0.0", "already"},
		"its files are not here":            {"vector", func(pg *fakePostgres) { pg.offered = "null" }, servercare.FailedNotInstalled, "", "0.8.1", ""},
		"it was turned off meanwhile":       {"vector", func(pg *fakePostgres) { delete(pg.versions, shop) }, servercare.FailedChanged, "", "", ""},
		"the package was updated meanwhile": {"vector", func(pg *fakePostgres) { pg.newest = "1.0.1" }, servercare.FailedChanged, "", "0.8.1", ""},
		"no script leads to it":             {"hypopg", func(pg *fakePostgres) { pg.pathless = true }, servercare.FailedNoPath, "", "0.8.1", ""},
		"PostgreSQL waits for its restart":  {"citext", func(pg *fakePostgres) { pg.server = "18.6" }, servercare.FailedRestartFirst, "", "0.8.1", ""},
		"PostgreSQL has the words of a package": {"citext", func(pg *fakePostgres) {
			pg.server, pg.binary = "18.7 (Debian 18.7-1.pgdg13+1)", "postgres (PostgreSQL) 18.7 (Debian 18.7-1.pgdg13+1)\n"
		}, "", updateTrusted, "1.0.0", ""},
		"it needs another extension": {"citext", func(pg *fakePostgres) {
			pg.offered = `{"trusted":true,"relocatable":true,"schema":false,"requires":["cube"]}`
		}, servercare.FailedUnsupported, "", "0.8.1", ""},

		"there is no such database": {"citext", func(pg *fakePostgres) { pg.database = "null" }, servercare.FailedInvalid, "", "0.8.1", ""},
		"a template": {"citext", func(pg *fakePostgres) { pg.database = `{"template":true,"open":true,"superuser":false}` },
			servercare.FailedInvalid, "", "0.8.1", ""},
		"it belongs to an administrator": {"citext", func(pg *fakePostgres) { pg.database = `{"template":false,"open":true,"superuser":true}` },
			servercare.FailedInvalid, "", "0.8.1", ""},
		"it was deleted meanwhile":          {"citext", func(pg *fakePostgres) { pg.closed = true }, servercare.FailedInvalid, "", "0.8.1", ""},
		"PostgreSQL is down":                {"citext", func(pg *fakePostgres) { pg.down = true }, servercare.FailedPostgres, "", "0.8.1", ""},
		"PostgreSQL answers something else": {"citext", func(pg *fakePostgres) { pg.print[updateQuestion] = `{"database":null,"owner":"x"}` }, servercare.FailedInternal, "", "0.8.1", ""},

		"a lock is in the way":  {"citext", func(pg *fakePostgres) { pg.trouble[shop] = "55P03" }, servercare.FailedDatabaseBusy, updateTrusted, "0.8.1", ""},
		"a view uses it":        {"citext", func(pg *fakePostgres) { pg.trouble[shop] = "2BP01" }, servercare.FailedStillUsed, updateTrusted, "0.8.1", inTheWay},
		"PostgreSQL refuses":    {"citext", func(pg *fakePostgres) { pg.trouble[shop] = "42710" }, servercare.FailedDatabase, updateTrusted, "0.8.1", ""},
		"the connection breaks": {"citext", func(pg *fakePostgres) { pg.trouble[shop] = "down" }, servercare.FailedPostgres, updateTrusted, "0.8.1", ""},
	} {
		s, pg := withPostgres(t)
		pg.versions, pg.trouble = map[string]string{shop: "0.8.1"}, map[string]string{}
		c.set(pg)
		run := s.do(update(c.extension, shop))
		want := []string{updateQuestion}
		if c.change != "" {
			want = append(want, c.change)
		}
		if run.Failed != c.failed || run.EndedAt == nil || !slices.Equal(pg.asked(), want) || pg.versions[shop] != c.version {
			t.Errorf("%s: failed %q, %d scripts, version %q", name, run.Failed, len(pg.asked()), pg.versions[shop])
		}
		// One that did not work is named with its reason, and counts as done with.
		refused := []servercare.Refused{{Database: shop, Failed: c.failed}}
		if c.failed == "" {
			refused = nil
		}
		if !slices.Equal(run.Refused, refused) || run.Done != 1 || run.Total != 1 {
			t.Errorf("%s: refused %v, %d of %d", name, run.Refused, run.Done, run.Total)
		}
		if len(pg.changes) > 0 || len(pg.restarts) > 0 {
			t.Errorf("%s: a file was written or PostgreSQL restarted: %v %v", name, pg.changes, pg.restarts)
		}
		for _, call := range pg.calls {
			if !strings.HasSuffix(call.program, "/psql") {
				continue
			}
			vars := call.variables()
			want := map[string]string{"extension": c.extension}
			switch call.script {
			case updateQuestion:
				want["database"] = shop
			case updateMoved:
				if !scratchName.MatchString(vars["scratch"]) {
					t.Errorf("%s: the schema is called %q", name, vars["scratch"])
				}
				want["scratch"], want["version"] = vars["scratch"], "1.0.0"
			default:
				want["version"] = "1.0.0"
			}
			if call.database() != shop || !maps.Equal(vars, want) {
				t.Errorf("%s: psql in %q with %v", name, call.database(), vars)
			}
		}
		if out := s.sys.files[servercare.OutputFile]; !strings.Contains(out, c.says) {
			t.Errorf("%s: the output is\n%s", name, out)
		}
		// What stands in the way is a name of the project, and it stays in the output.
		if record := s.sys.files[servercare.RunFile]; strings.Contains(record, "secret") {
			t.Errorf("%s: the record has what PostgreSQL said:\n%s", name, record)
		}
	}
}

func TestExtensionUpdateNeedsToKnowTheInstalledPostgres(t *testing.T) {
	for _, binary := range []string{"", "\n", "postgres (PostgreSQL) \n", "PgBouncer 1.25.0\n"} {
		s, pg := withPostgres(t)
		pg.versions, pg.binary = map[string]string{shop: "0.8.1"}, binary
		if run := s.do(update("vector", shop)); run.Failed != servercare.FailedInternal || len(pg.asked()) > 0 {
			t.Errorf("%q: failed %q after %d scripts", binary, run.Failed, len(pg.asked()))
		}
	}
}

// Every database counts for itself.
func TestExtensionUpdateInSeveralDatabases(t *testing.T) {
	const old, new = "0.8.1", "1.0.0"
	for name, c := range map[string]struct {
		set     func(pg *fakePostgres)
		failed  string
		refused []servercare.Refused
		done    int
		after   []string
	}{
		"it works in all of them": {func(pg *fakePostgres) {}, "", nil, 3, []string{new, new, new}},
		"it does not in one": {func(pg *fakePostgres) { pg.trouble[blog] = "2BP01" }, servercare.FailedSome,
			[]servercare.Refused{{Database: blog, Failed: servercare.FailedStillUsed}}, 3, []string{new, old, new}},
		"it does not in any, for one reason": {func(pg *fakePostgres) { pg.pathless = true }, servercare.FailedNoPath,
			[]servercare.Refused{{Database: shop, Failed: servercare.FailedNoPath}, {Database: blog, Failed: servercare.FailedNoPath}, {Database: "wiki", Failed: servercare.FailedNoPath}},
			3, []string{old, old, old}},
		"it does not in any, for several reasons": {func(pg *fakePostgres) {
			pg.trouble[shop], pg.trouble[blog] = "2BP01", "55P03"
			delete(pg.versions, "wiki")
		}, servercare.FailedSome, []servercare.Refused{{Database: shop, Failed: servercare.FailedStillUsed}, {Database: blog, Failed: servercare.FailedDatabaseBusy},
			{Database: "wiki", Failed: servercare.FailedChanged}}, 3, []string{old, old, ""}},
		// The others would only wait for it, one after the other.
		"PostgreSQL goes down": {func(pg *fakePostgres) { pg.trouble[blog] = "down" }, servercare.FailedSome,
			[]servercare.Refused{{Database: blog, Failed: servercare.FailedPostgres}, {Database: "wiki", Failed: servercare.FailedPostgres}}, 1, []string{new, old, old}},
		"PostgreSQL is down": {func(pg *fakePostgres) { pg.down = true }, servercare.FailedPostgres,
			[]servercare.Refused{{Database: shop, Failed: servercare.FailedPostgres}, {Database: blog, Failed: servercare.FailedPostgres}, {Database: "wiki", Failed: servercare.FailedPostgres}},
			0, []string{old, old, old}},
	} {
		s, pg := withPostgres(t)
		pg.versions, pg.trouble = map[string]string{shop: old, blog: old, "wiki": old, "notes": old}, map[string]string{}
		c.set(pg)
		run := s.do(update("vector", shop, blog, "wiki"))
		after := []string{pg.versions[shop], pg.versions[blog], pg.versions["wiki"]}
		if run.Failed != c.failed || !slices.Equal(run.Refused, c.refused) || run.Done != c.done || run.Total != 3 || !slices.Equal(after, c.after) {
			t.Errorf("%s: failed %q, refused %v, %d of %d, versions %v", name, run.Failed, run.Refused, run.Done, run.Total, after)
		}
		if pg.versions["notes"] != old {
			t.Errorf("%s: a database that nobody named was changed", name)
		}
		if out := s.sys.files[servercare.OutputFile]; len(c.refused) > 0 && !strings.Contains(out, "Nothing was changed in the database "+c.refused[0].Database) {
			t.Errorf("%s: the output is\n%s", name, out)
		}
	}
}

// The page shows how far it is, so the record is written after every database.
func TestExtensionUpdateCounts(t *testing.T) {
	s, pg := withPostgres(t)
	pg.versions = map[string]string{shop: "0.8.1", blog: "0.8.1", "wiki": "0.8.1"}
	var seen []string
	pg.onUpdate = func(string) {
		var run servercare.Run
		s.read(servercare.RunFile, &run)
		seen = append(seen, fmt.Sprint(run.Step, " ", run.Done, " of ", run.Total))
	}
	if run := s.do(update("vector", shop, blog, "wiki")); run.Failed != "" || !slices.Equal(seen, []string{"database 0 of 3", "database 1 of 3", "database 2 of 3"}) {
		t.Errorf("failed %q; the record said %q", run.Failed, seen)
	}
}

// A stop of the job leaves the databases that are done, and does not call the rest
// refused.
func TestExtensionUpdateStopped(t *testing.T) {
	s, pg := withPostgres(t)
	pg.versions = map[string]string{shop: "0.8.1", blog: "0.8.1", "wiki": "0.8.1"}
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	pg.onUpdate = func(database string) {
		if database == blog {
			stop()
			pg.trouble = map[string]string{blog: "57014"}
		}
	}
	s.run = servercare.Run{Request: update("vector", shop, blog, "wiki")}
	entry, _ := pgextensions.Find("vector")
	err := s.extensionUpdate(ctx, cluster{major: 18, version: "18", name: "main"}, entry)
	if reasonOf(err) != servercare.FailedInterrupted || s.run.Done != 1 || len(s.run.Refused) > 0 || pg.versions[shop] != "1.0.0" || pg.versions["wiki"] != "0.8.1" {
		t.Errorf("%v; %d done, refused %v, versions %v", err, s.run.Done, s.run.Refused, pg.versions)
	}
}

func TestExtensionUpdateWaitsForOtherTransactions(t *testing.T) {
	for writers, failed := range map[int]string{1: "", inPlaceTries: servercare.FailedDatabaseBusy} {
		s, pg := withPostgres(t)
		s.poll = time.Millisecond
		pg.offered, pg.writers, pg.versions = offer(false, false), writers, map[string]string{shop: "0.8.1"}
		run := s.do(update("postgis", shop))
		if asked := len(pg.asked()) - 1; run.Failed != failed || asked != min(writers+1, inPlaceTries) {
			t.Errorf("%d times: failed %q after %d tries", writers, run.Failed, asked)
		}
	}
}

// A database that was made by hand can have nearly any name. It goes to psql as a value
// that cannot say where psql connects, and into a script as a variable.
func TestExtensionsInDatabasesWithAnyName(t *testing.T) {
	names := []string{"my-shop", "shop.example.com", "4images", `Café "x"`, `x' host='evil`, `back\slash`, "a=b options=c", "postgres "}
	s, pg := withPostgres(t)
	pg.versions = map[string]string{}
	for _, name := range names {
		pg.versions[name] = "0.8.1"
	}
	run := s.do(update("vector", names...))
	if run.Failed != "" || len(run.Refused) > 0 || run.Done != len(names) {
		t.Errorf("failed %q, refused %v, %d done", run.Failed, run.Refused, run.Done)
	}
	for _, name := range names {
		if pg.versions[name] != "1.0.0" {
			t.Errorf("%q has the version %s", name, pg.versions[name])
		}
	}
	for _, action := range []servercare.Action{servercare.ExtensionOn, servercare.ExtensionOff} {
		s, _ := withPostgres(t)
		if run := s.do(servercare.Request{Action: action, Extension: "vector", Database: "my-shop"}); run.Failed != "" {
			t.Errorf("%s: failed %q", action, run.Failed)
		}
	}
	if got := conninfo(`x' host='evil\`); !strings.Contains(got, ` dbname='x\' host=\'evil\\' client_encoding`) {
		t.Errorf("conninfo = %s", got)
	}
}

func TestExtensionUpdateKeepsOutOfOtherDatabases(t *testing.T) {
	for _, database := range notProjects {
		s, pg := withPostgres(t)
		pg.versions = map[string]string{database: "0.8.1", shop: "0.8.1"}
		run := s.do(update("vector", database, shop))
		if run.Failed != servercare.FailedSome || !slices.Equal(run.Refused, []servercare.Refused{{Database: database, Failed: servercare.FailedInvalid}}) ||
			pg.versions[database] != "0.8.1" || pg.versions[shop] != "1.0.0" {
			t.Errorf("%s: failed %q, refused %v, versions %v", database, run.Failed, run.Refused, pg.versions)
		}
		for _, call := range pg.calls {
			if strings.HasSuffix(call.program, "/psql") && call.database() != shop {
				t.Errorf("something connected to %s", call.database())
			}
		}
	}
}
