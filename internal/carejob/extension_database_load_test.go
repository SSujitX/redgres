package carejob

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"testing"

	"github.com/SSujitX/redgres/internal/backupwork"
	"github.com/SSujitX/redgres/internal/hostsystem"
	"github.com/SSujitX/redgres/internal/pgextensions"
	"github.com/SSujitX/redgres/internal/servercare"
)

const (
	postgresUnit = "postgresql@18-main.service"
	autoConf     = "/var/lib/postgresql/18/main/postgresql.auto.conf"
	// The whole file of the job, for one library and for two.
	ourComment  = "# Redgres wrote this file. It names the libraries that PostgreSQL loads at its start. Do not change it by hand: Redgres stops when it finds something here that it did not write.\n"
	noPasswords = "# Statements such as CREATE ROLE can hold a password, so their text is not kept.\npg_stat_statements.track_utility = off\n"
	oneLibrary  = ourComment +
		"shared_preload_libraries = 'pg_stat_statements'\n" + noPasswords
	twoLibraries = ourComment +
		"shared_preload_libraries = 'auto_explain,pg_stat_statements'\n" + noPasswords
	written = "write " + ourFile + " like " + neighbour
	removed = "remove " + ourFile
)

var load = servercare.Request{Action: servercare.ExtensionLoad, Extension: "pg_stat_statements"}

// loadable is a server whose PostgreSQL has the library and did not load it.
func loadable(t *testing.T) (*server, *fakePostgres) {
	t.Helper()
	s, pg := withPostgres(t)
	s.sys.files[library] = ""
	return s, pg
}

// earlier is a file of the job from an earlier run, which PostgreSQL has loaded.
func earlier(pg *fakePostgres) string {
	const text = "# an earlier text of Redgres\nshared_preload_libraries = 'auto_explain'\n"
	pg.files[ourFile], pg.running, pg.source = text, "auto_explain", "configuration file"
	return text
}

// loaded says what the state of the server tells the console about one extension.
func loaded(t *testing.T, s *server, name string) bool {
	t.Helper()
	state := s.lastState()
	i := slices.IndexFunc(state.Extensions, func(e servercare.Extension) bool { return e.Name == name })
	if i < 0 {
		t.Fatalf("the state has no %s", name)
	}
	return state.Extensions[i].Loaded
}

// An update of Redgres leaves numbers of connections for the next restart (ADR-033).
func TestLookSaysThatSettingsWait(t *testing.T) {
	s, pg := loadable(t)
	look := servercare.Request{Action: servercare.Check}
	if s.do(look); s.lastState().SettingsWait {
		t.Error("nothing waits, and the state says that something does")
	}
	pg.waits = true
	s.do(look)
	waiting := s.lastState()
	if !waiting.SettingsWait || len(waiting.RestartNeeded) > 0 {
		t.Errorf("settings wait: %t, restart needed: %v", waiting.SettingsWait, waiting.RestartNeeded)
	}
	// Another service does not settle it, PostgreSQL does. The plan stays what the owner sees.
	s.do(servercare.Request{Action: servercare.Restart, Service: servercare.ServicePgBouncer})
	if !s.lastState().SettingsWait {
		t.Error("a restart of PgBouncer settled it")
	}
	pg.waits = false
	s.do(servercare.Request{Action: servercare.Restart, Service: servercare.ServicePostgreSQL})
	if after := s.lastState(); after.SettingsWait || after.Plan != waiting.Plan {
		t.Errorf("after the restart: %t, plan %q and %q", after.SettingsWait, after.Plan, waiting.Plan)
	}
	pg.waits, pg.down = true, true
	if s.do(look); s.lastState().SettingsWait {
		t.Error("nobody answered, and the state says that something waits")
	}
}

func TestPreloaded(t *testing.T) {
	pg18 := cluster{major: 18, version: "18", name: "main"}
	for name, c := range map[string]struct {
		set       func(pg *fakePostgres)
		who       string
		libraries []string
	}{
		"nobody set it": {func(pg *fakePostgres) {}, servercare.PreloadFree, nil},
		"the file of the job": {func(pg *fakePostgres) {
			pg.files[ourFile], pg.running, pg.source = twoLibraries, "auto_explain,pg_stat_statements", "configuration file"
		}, servercare.PreloadOurs, []string{"auto_explain", "pg_stat_statements"}},
		"the file of the job, before a restart": {func(pg *fakePostgres) { pg.files[ourFile] = oneLibrary }, servercare.PreloadOurs, nil},
		"ALTER SYSTEM": {func(pg *fakePostgres) {
			pg.others, pg.running, pg.source = []string{autoConf}, "pg_cron", "configuration file"
		},
			servercare.PreloadElsewhere, []string{"pg_cron"}},
		"another file besides the one of the job": {func(pg *fakePostgres) {
			pg.files[ourFile], pg.others = oneLibrary, []string{"/etc/postgresql/18/main/conf.d/zz-tuning.conf"}
		}, servercare.PreloadElsewhere, nil},
		"where PostgreSQL is started": {func(pg *fakePostgres) { pg.running, pg.source = "auto_explain", "command line" },
			servercare.PreloadElsewhere, []string{"auto_explain"}},
		"written with spaces and quotes": {func(pg *fakePostgres) {
			pg.files[ourFile], pg.running, pg.source = twoLibraries, ` "auto_explain" ,pg_stat_statements, `, "configuration file"
		}, servercare.PreloadOurs, []string{"auto_explain", "pg_stat_statements"}},
		"PostgreSQL is down":                   {func(pg *fakePostgres) { pg.down = true }, servercare.PreloadUnknown, nil},
		"PostgreSQL refuses":                   {func(pg *fakePostgres) { pg.refuse[preloadQuestion] = "42501" }, servercare.PreloadUnknown, nil},
		"an answer that the job does not know": {func(pg *fakePostgres) { pg.print[preloadQuestion] = `{"running":"x","owner":"y"}` }, servercare.PreloadUnknown, nil},
		"more than one answer": {func(pg *fakePostgres) {
			pg.print[preloadQuestion] = `{"running":"x","source":"default","rows":[],"refused":0} {}`
		},
			servercare.PreloadUnknown, nil},
	} {
		s, pg := withPostgres(t)
		c.set(pg)
		who, libraries := s.preloaded(t.Context(), pg18)
		if who != c.who || !slices.Equal(libraries, c.libraries) {
			t.Errorf("%s: %s, and loaded %q", name, who, libraries)
		}
		// One question, to the database that is no project's, and the file as a variable.
		if len(pg.calls) != 1 || pg.calls[0].script != preloadQuestion || pg.calls[0].database() != adminDatabase ||
			fmt.Sprint(pg.calls[0].variables()) != ourVariables || len(pg.changes) > 0 {
			t.Errorf("%s: %+v", name, pg.calls)
		}
	}

	// A look writes it into the state of the server.
	s, pg := withPostgres(t)
	if state := s.lastState(); state.Preload != servercare.PreloadUnknown || loaded(t, s, "pg_stat_statements") {
		t.Errorf("without a way to PostgreSQL: %q", state.Preload)
	}
	pg.files[ourFile], pg.running, pg.source = oneLibrary, "pg_stat_statements", "configuration file"
	s.do(servercare.Request{Action: servercare.Check})
	if state := s.lastState(); state.Preload != servercare.PreloadOurs || !loaded(t, s, "pg_stat_statements") || loaded(t, s, "vector") {
		t.Errorf("after a look: %q", state.Preload)
	}
	if !slices.Equal(pg.asked(), []string{preloadQuestion, waitingQuestion}) || len(pg.changes) > 0 || len(pg.restarts) > 0 {
		t.Errorf("a look asked %d times, wrote %v and restarted %v", len(pg.asked()), pg.changes, pg.restarts)
	}
}

// ourVariables are what the job hands to psql when it asks who loads a library.
const ourVariables = "map[file:" + ourFile + " limits:" + ourLimits + "]"

func TestExtensionLoad(t *testing.T) {
	s, pg := loadable(t)
	pg.onWrite = func() {
		if len(pg.restarts) > 0 || pg.running != "" {
			t.Error("PostgreSQL was restarted before the file was written")
		}
	}
	run := s.do(load)
	if run.Failed != "" || run.EndedAt == nil || pg.files[ourFile] != oneLibrary || pg.running != "pg_stat_statements" {
		t.Fatalf("%+v, the file is %q, loaded %q", run, pg.files[ourFile], pg.running)
	}
	// One file, written once, beside the one whose owner and mode it gets. One restart,
	// of the cluster that the installer made.
	if !slices.Equal(pg.changes, []string{written}) || !slices.Equal(pg.restarts, []string{postgresUnit}) {
		t.Errorf("wrote %v, restarted %v", pg.changes, pg.restarts)
	}
	// Before, after the write, after the restart, and for the look that the console
	// reads next. The page Activity can read what it counts.
	if want := []string{preloadQuestion, preloadQuestion, preloadQuestion, readCounters, preloadQuestion, waitingQuestion}; !slices.Equal(pg.asked(), want) {
		t.Errorf("%d scripts", len(pg.asked()))
	}
	for _, call := range pg.calls {
		variables := ourVariables
		if call.script == waitingQuestion || call.script == readCounters {
			variables = "map[]"
		}
		if strings.HasSuffix(call.program, "/psql") && (call.database() != adminDatabase || fmt.Sprint(call.variables()) != variables) {
			t.Errorf("psql in %q with %v", call.database(), call.variables())
		}
	}
	if steps := strings.Join(s.sys.steps, " "); !strings.Contains(steps, "restarting checking") || strings.Contains(steps, "backup") {
		t.Errorf("steps %s", steps)
	}
	if state := s.lastState(); state.Preload != servercare.PreloadOurs || !loaded(t, s, "pg_stat_statements") {
		t.Errorf("the state says %q", state.Preload)
	}
	out := s.sys.files[servercare.OutputFile]
	if !strings.Contains(out, "Writing "+ourFile) || !strings.Contains(out, "$ systemctl restart "+postgresUnit) || !strings.Contains(out, "has loaded pg_stat_statements") {
		t.Errorf("the output is\n%s", out)
	}

	// Once more: it is loaded, so nothing is written and nothing restarts.
	pg.calls, pg.changes, pg.restarts = nil, nil, nil
	if run := s.do(load); run.Failed != "" || len(pg.changes) > 0 || len(pg.restarts) > 0 {
		t.Errorf("the second time: %+v, wrote %v, restarted %v", run, pg.changes, pg.restarts)
	}
}

// What the console knew can be old: the state is written again, also when there was
// nothing to do.
func TestExtensionLoadFindsItLoaded(t *testing.T) {
	s, pg := loadable(t)
	pg.files[ourFile], pg.running, pg.source = oneLibrary, "pg_stat_statements", "configuration file"
	if loaded(t, s, "pg_stat_statements") {
		t.Fatal("the first look knew it")
	}
	run := s.do(load)
	if run.Failed != "" || len(pg.changes) > 0 || len(pg.restarts) > 0 || !loaded(t, s, "pg_stat_statements") {
		t.Errorf("%+v, wrote %v, restarted %v", run, pg.changes, pg.restarts)
	}
	if steps := strings.Join(s.sys.steps, " "); strings.Contains(steps, "restarting") {
		t.Errorf("steps %s", steps)
	}
	if !slices.Contains(pg.asked(), readCounters) {
		t.Error("the page Activity cannot read what was counted before this release")
	}
}

// The page Activity is not what the owner asked for here, so what is in its way does not
// fail the action. It is in the output.
func TestExtensionLoadWithoutTheCounters(t *testing.T) {
	s, pg := loadable(t)
	pg.refuse[readCounters] = "42501"
	if run := s.do(load); run.Failed != "" || pg.running != "pg_stat_statements" || !strings.Contains(s.sys.files[servercare.OutputFile], "The page Activity cannot show") {
		t.Errorf("%+v\n%s", run, s.sys.files[servercare.OutputFile])
	}

	// Another library counts nothing.
	s, pg = withPostgres(t)
	pg.running = "auto_explain"
	s.countersFor(t.Context(), cluster{major: 18, version: "18", name: "main"}, pgextensions.Extension{Name: "auto_explain", Preload: "auto_explain"})
	if len(pg.asked()) != 0 {
		t.Errorf("asked %q", pg.asked())
	}
}

// The file of the job names a library already: the new one comes after it.
func TestExtensionLoadKeepsWhatTheFileNames(t *testing.T) {
	s, pg := loadable(t)
	earlier(pg)
	run := s.do(load)
	if run.Failed != "" || pg.files[ourFile] != twoLibraries || pg.running != "auto_explain,pg_stat_statements" {
		t.Errorf("%+v, the file is %q, loaded %q", run, pg.files[ourFile], pg.running)
	}
	if !slices.Equal(pg.changes, []string{written}) || len(pg.restarts) != 1 {
		t.Errorf("wrote %v, restarted %v", pg.changes, pg.restarts)
	}
}

// The file names the library already, and PostgreSQL never started with it: a run
// before this one was cut off, for example by the power. The name is not written a
// second time.
func TestExtensionLoadGoesOnAfterARunThatWasCutOff(t *testing.T) {
	s, pg := loadable(t)
	pg.files[ourFile] = oneLibrary
	run := s.do(load)
	if run.Failed != "" || pg.files[ourFile] != oneLibrary || pg.running != "pg_stat_statements" || len(pg.restarts) != 1 {
		t.Errorf("%+v, the file is %q, loaded %q, restarted %v", run, pg.files[ourFile], pg.running, pg.restarts)
	}
	// When PostgreSQL does not start with it, the file as that run left it is no way
	// back: PostgreSQL never ran with it. What it did run with was no file at all.
	s, pg = loadable(t)
	pg.files[ourFile], pg.without = oneLibrary, "pg_stat_statements"
	run = s.do(load)
	_, there := pg.files[ourFile]
	if run.Failed != servercare.FailedPreload || there || pg.down || !slices.Equal(pg.changes, []string{written, removed}) || len(pg.restarts) != 2 {
		t.Errorf("it does not start: %+v, the file is %q, down: %t, wrote %v, restarted %v", run, pg.files[ourFile], pg.down, pg.changes, pg.restarts)
	}
}

// Somebody wrote a library into the file of the job by hand and did not restart
// PostgreSQL. The name is kept. When PostgreSQL does not start, that name can be
// why, so the way back is what PostgreSQL ran with: here one library less.
func TestExtensionLoadWithANameThatWasNeverTried(t *testing.T) {
	const byHand = "shared_preload_libraries = 'auto_explain, pg_buffercache'\n"
	s, pg := loadable(t)
	earlier(pg)
	pg.files[ourFile] = byHand
	run := s.do(load)
	want := ourComment + "shared_preload_libraries = 'auto_explain,pg_buffercache,pg_stat_statements'\n" + noPasswords
	if run.Failed != "" || pg.files[ourFile] != want || pg.running != "auto_explain,pg_buffercache,pg_stat_statements" || len(pg.restarts) != 1 {
		t.Errorf("%+v, the file is %q, loaded %q, restarted %v", run, pg.files[ourFile], pg.running, pg.restarts)
	}

	s, pg = loadable(t)
	earlier(pg)
	pg.files[ourFile], pg.without = byHand, "pg_buffercache"
	run = s.do(load)
	want = ourComment + "shared_preload_libraries = 'auto_explain'\n"
	if run.Failed != servercare.FailedPreload || pg.files[ourFile] != want || pg.down || pg.running != "auto_explain" || len(pg.restarts) != 2 {
		t.Errorf("it does not start: %+v, the file is %q, down: %t, loaded %q, restarted %v", run, pg.files[ourFile], pg.down, pg.running, pg.restarts)
	}
	// Before the restart nothing was tried, and the file is as it was, byte for byte.
	s, pg = loadable(t)
	earlier(pg)
	pg.files[ourFile] = byHand
	pg.onWrite = func() { pg.broken = 1 }
	if run := s.do(load); run.Failed != servercare.FailedPreloadRefused || pg.files[ourFile] != byHand || len(pg.restarts) > 0 {
		t.Errorf("before the restart: %+v, the file is %q, restarted %v", run, pg.files[ourFile], pg.restarts)
	}

	// PostgreSQL runs with something that the job would never write: it was started
	// with a file changed by hand, whatever the file says now.
	s, pg = loadable(t)
	pg.files[ourFile], pg.running, pg.source = oneLibrary, "$libdir/mine", "configuration file"
	if run := s.do(load); run.Failed != servercare.FailedPreloadElsewhere || len(pg.changes) > 0 || len(pg.restarts) > 0 {
		t.Errorf("started with a path: %+v, wrote %v, restarted %v", run, pg.changes, pg.restarts)
	}
}

func TestExtensionLoadOnAlmaLinux(t *testing.T) {
	s, pg := withPostgres(t)
	s.sys.family = hostsystem.RHEL
	// The library of Debian is not the one that this PostgreSQL would load.
	s.sys.files[library] = ""
	if run := s.do(load); run.Failed != servercare.FailedNotInstalled || len(pg.changes) > 0 {
		t.Errorf("%+v, wrote %v", run, pg.changes)
	}
	s.sys.files["/usr/pgsql-18/lib/pg_stat_statements.so"] = ""
	run := s.do(load)
	// The installer puts the settings into the same folder on every system.
	if run.Failed != "" || !slices.Equal(pg.changes, []string{written}) || !slices.Equal(pg.restarts, []string{"postgresql-18.service"}) {
		t.Errorf("%+v, wrote %v, restarted %v", run, pg.changes, pg.restarts)
	}
}

// Every reason to leave the settings of PostgreSQL alone. Nothing is written, and
// PostgreSQL keeps running.
func TestExtensionLoadRefuses(t *testing.T) {
	for name, c := range map[string]struct {
		set    func(s *server, pg *fakePostgres)
		failed string
		says   string // in the output of the run
	}{
		"ALTER SYSTEM set it": {func(s *server, pg *fakePostgres) { pg.others, pg.running = []string{autoConf}, "pg_cron" },
			servercare.FailedPreloadElsewhere, "outside of the file of Redgres"},
		"another file sets it as well": {func(s *server, pg *fakePostgres) {
			earlier(pg)
			pg.others = []string{"/etc/postgresql/18/main/conf.d/zz-tuning.conf"}
		}, servercare.FailedPreloadElsewhere, "outside of the file of Redgres"},
		"it is set where PostgreSQL is started": {func(s *server, pg *fakePostgres) { pg.running, pg.source = "auto_explain", "command line" },
			servercare.FailedPreloadElsewhere, "outside of the file of Redgres"},
		"the file of the job names a path": {func(s *server, pg *fakePostgres) {
			pg.files[ourFile] = "shared_preload_libraries = '/tmp/mine'\n"
		}, servercare.FailedPreloadElsewhere, "Redgres did not write"},
		"the file of the job names a library with quotes": {func(s *server, pg *fakePostgres) {
			pg.files[ourFile] = `shared_preload_libraries = '"auto_explain"'` + "\n"
		}, servercare.FailedPreloadElsewhere, "Redgres did not write"},
		"the library is not on this server": {func(s *server, pg *fakePostgres) { delete(s.sys.files, library) }, servercare.FailedNotInstalled, ""},
		"PostgreSQL is down":                {func(s *server, pg *fakePostgres) { pg.down = true }, servercare.FailedPostgres, ""},
		"PostgreSQL refuses the question":   {func(s *server, pg *fakePostgres) { pg.refuse[preloadQuestion] = "42501" }, servercare.FailedPostgres, ""},
		"other lines of the settings are wrong or wait for a restart": {func(s *server, pg *fakePostgres) { pg.broken = 2 },
			servercare.FailedPreloadRefused, "cannot use as they are: 2."},
		"a backup takes too long": {func(s *server, pg *fakePostgres) { s.backup, s.patience = 1<<30, 0 }, servercare.FailedBackupRunning, ""},
		"a restore begins while a backup runs": {func(s *server, pg *fakePostgres) {
			s.backup = 1 << 30
			s.sys.program = func(ctx context.Context, out io.Writer, line string) error {
				if strings.HasPrefix(line, "systemctl show") && strings.HasSuffix(line, " "+backupUnit) {
					s.sys.files[backupwork.RestoreRunFile] = `{"id":"a","started_at":"2027-01-20T08:00:00Z","step":"restoring"}`
				}
				return s.answerProgram(ctx, out, line)
			}
		}, servercare.FailedRestore, ""},
		"the file of the job cannot be read safely": {func(s *server, pg *fakePostgres) { pg.unsafe = errors.New("a link stands in its place") },
			servercare.FailedPreloadRefused, ""},
		"the server does not run systemd": {func(s *server, pg *fakePostgres) { delete(s.sys.files, "/run/systemd/system") }, servercare.FailedUnsupported, ""},
	} {
		s, pg := loadable(t)
		c.set(s, pg)
		before := fmt.Sprint(pg.files)
		run := s.do(load)
		if run.Failed != c.failed || run.EndedAt == nil {
			t.Errorf("%s: %+v", name, run)
		}
		if len(pg.changes) > 0 || len(pg.restarts) > 0 || fmt.Sprint(pg.files) != before {
			t.Errorf("%s: wrote %v, restarted %v", name, pg.changes, pg.restarts)
		}
		if out := s.sys.files[servercare.OutputFile]; !strings.Contains(out, c.says) {
			t.Errorf("%s: the output is\n%s", name, out)
		}
		if steps := strings.Join(s.sys.steps, " "); strings.Contains(steps, "restarting") {
			t.Errorf("%s: steps %s", name, steps)
		}
	}
}

func TestExtensionLoadWaitsForABackup(t *testing.T) {
	s, pg := loadable(t)
	s.backup = 3
	pg.onWrite = func() {
		if s.backup != 0 {
			t.Errorf("the file is written while the backup is there %d times more", s.backup)
		}
	}
	run := s.do(load)
	if steps := strings.Join(s.sys.steps, " "); run.Failed != "" || len(pg.restarts) != 1 || !strings.Contains(steps, "backup restarting checking") {
		t.Errorf("%+v, steps %s", run, steps)
	}
}

// PostgreSQL does not take the setting from the file. The file is as it was
// before, and PostgreSQL was never restarted.
func TestExtensionLoadPutsTheFileBackBeforeARestart(t *testing.T) {
	for name, c := range map[string]struct {
		after  func(pg *fakePostgres) // what the write brings about
		failed string
	}{
		"PostgreSQL does not read the folder":        {func(pg *fakePostgres) { pg.unread = true }, servercare.FailedPreloadRefused},
		"another file counts once ours is there":     {func(pg *fakePostgres) { pg.others = []string{autoConf} }, servercare.FailedPreloadRefused},
		"PostgreSQL finds a line that it cannot use": {func(pg *fakePostgres) { pg.broken = 1 }, servercare.FailedPreloadRefused},
		"PostgreSQL goes down meanwhile":             {func(pg *fakePostgres) { pg.down = true }, servercare.FailedPostgres},
	} {
		// The file was not there: it is gone again.
		s, pg := loadable(t)
		pg.onWrite = func() { c.after(pg) }
		run := s.do(load)
		_, there := pg.files[ourFile]
		if run.Failed != c.failed || there || !slices.Equal(pg.changes, []string{written, removed}) || len(pg.restarts) > 0 {
			t.Errorf("%s: %+v, wrote %v, restarted %v", name, run, pg.changes, pg.restarts)
		}
		if out := s.sys.files[servercare.OutputFile]; !strings.Contains(out, "The file is as it was before, and PostgreSQL was not restarted.") {
			t.Errorf("%s: the output is\n%s", name, out)
		}
		// The file was there: it has its old text again, byte for byte.
		s, pg = loadable(t)
		text := earlier(pg)
		pg.onWrite = func() { c.after(pg) }
		run = s.do(load)
		if run.Failed != c.failed || pg.files[ourFile] != text || !slices.Equal(pg.changes, []string{written, written}) || len(pg.restarts) > 0 {
			t.Errorf("%s, with a file from before: %+v, wrote %v, restarted %v, the file is %q", name, run, pg.changes, pg.restarts, pg.files[ourFile])
		}
	}

	// Nothing could be written at all.
	s, pg := loadable(t)
	pg.full = errors.New("no space left on device")
	if run := s.do(load); run.Failed != servercare.FailedPreloadRefused || len(pg.restarts) > 0 || len(pg.files) != 1 {
		t.Errorf("%+v, restarted %v, files %v", run, pg.restarts, pg.files)
	}
}

// The way back of the restart, in both outcomes.
func TestExtensionLoadTakesItBackWhenPostgresDoesNotStart(t *testing.T) {
	// PostgreSQL does not start with the library. Without it, it does.
	s, pg := loadable(t)
	pg.without = "pg_stat_statements"
	run := s.do(load)
	_, there := pg.files[ourFile]
	if run.Failed != servercare.FailedPreload || there || pg.down || pg.running != "" {
		t.Errorf("%+v, the file is there: %t, down: %t, loaded %q", run, there, pg.down, pg.running)
	}
	if !slices.Equal(pg.changes, []string{written, removed}) || !slices.Equal(pg.restarts, []string{postgresUnit, postgresUnit}) {
		t.Errorf("wrote %v, restarted %v", pg.changes, pg.restarts)
	}
	if steps := strings.Join(s.sys.steps, " "); !strings.Contains(steps, "restarting checking restarting checking") {
		t.Errorf("steps %s", steps)
	}
	if state := s.lastState(); state.Preload != servercare.PreloadFree || loaded(t, s, "pg_stat_statements") {
		t.Errorf("the state says %q", state.Preload)
	}
	out := s.sys.files[servercare.OutputFile]
	if !strings.Contains(out, "did not start with pg_stat_statements") || !strings.Contains(out, "runs again as before") || !strings.Contains(out, "control process exited") {
		t.Errorf("the output is\n%s", out)
	}

	// The same with a file from before: PostgreSQL runs with what it had.
	s, pg = loadable(t)
	text := earlier(pg)
	pg.without = "pg_stat_statements"
	run = s.do(load)
	if run.Failed != servercare.FailedPreload || pg.files[ourFile] != text || pg.down || pg.running != "auto_explain" {
		t.Errorf("with a file from before: %+v, the file is %q, down: %t, loaded %q", run, pg.files[ourFile], pg.down, pg.running)
	}
	if !slices.Equal(pg.changes, []string{written, written}) || len(pg.restarts) != 2 {
		t.Errorf("with a file from before: wrote %v, restarted %v", pg.changes, pg.restarts)
	}
	if state := s.lastState(); state.Preload != servercare.PreloadOurs {
		t.Errorf("with a file from before: the state says %q", state.Preload)
	}

	// It does not start again either. The file is back all the same, and the owner is
	// told that PostgreSQL is down.
	s, pg = loadable(t)
	pg.without, pg.dies = "pg_stat_statements", true
	run = s.do(load)
	_, there = pg.files[ourFile]
	if run.Failed != servercare.FailedService || there || !pg.down || len(pg.restarts) != 2 || !slices.Equal(pg.changes, []string{written, removed}) {
		t.Errorf("it never starts again: %+v, the file is there: %t, wrote %v, restarted %v", run, there, pg.changes, pg.restarts)
	}
	if state := s.lastState(); state.Preload != servercare.PreloadUnknown {
		t.Errorf("it never starts again: the state says %q", state.Preload)
	}
	if out := s.sys.files[servercare.OutputFile]; !strings.Contains(out, "PostgreSQL does not run.") {
		t.Errorf("the output is\n%s", out)
	}

	// It starts, but without the library: it runs as before, and one more restart would
	// change nothing.
	s, pg = loadable(t)
	pg.deaf = true
	run = s.do(load)
	_, there = pg.files[ourFile]
	if run.Failed != servercare.FailedPreload || there || pg.down || len(pg.restarts) != 1 || !slices.Equal(pg.changes, []string{written, removed}) {
		t.Errorf("without the library: %+v, the file is there: %t, wrote %v, restarted %v", run, there, pg.changes, pg.restarts)
	}
}

// A stop of the job between the write and the restart would leave a setting that
// nobody tried. Once the file is written, the job goes on to its end.
func TestExtensionLoadIsNotCutInTheMiddle(t *testing.T) {
	s, pg := loadable(t)
	ctx, stop := context.WithCancel(t.Context())
	pg.onWrite = stop
	s.ask(load)
	if err := s.Run(ctx); err != nil {
		t.Fatal(err)
	}
	if run := s.lastRun(); run.Failed != "" || len(pg.restarts) != 1 || pg.running != "pg_stat_statements" || !loaded(t, s, "pg_stat_statements") {
		t.Errorf("%+v, restarted %v, loaded %q", run, pg.restarts, pg.running)
	}
	// And with a start that fails, the way back is gone to its end as well.
	s, pg = loadable(t)
	ctx, stop = context.WithCancel(t.Context())
	pg.onWrite, pg.without = stop, "pg_stat_statements"
	s.ask(load)
	if err := s.Run(ctx); err != nil {
		t.Fatal(err)
	}
	_, there := pg.files[ourFile]
	if run := s.lastRun(); run.Failed != servercare.FailedPreload || there || pg.down || len(pg.restarts) != 2 {
		t.Errorf("%+v, the file is there: %t, down: %t, restarted %v", run, there, pg.down, pg.restarts)
	}
	// Stopped before anything was written, nothing is: while a backup runs, and at the
	// last look at it.
	for _, backup := range []int{1 << 30, 0} {
		s, pg = loadable(t)
		ctx, stop = context.WithCancel(t.Context())
		s.backup = backup
		s.sys.program = func(c context.Context, out io.Writer, line string) error {
			if strings.HasSuffix(line, " "+backupUnit) {
				stop()
			}
			return s.answerProgram(c, out, line)
		}
		s.ask(load)
		if err := s.Run(ctx); err != nil {
			t.Fatal(err)
		}
		if run := s.lastRun(); run.Failed != servercare.FailedInterrupted || len(pg.changes) > 0 || len(pg.restarts) > 0 {
			t.Errorf("stopped with the backup there %d times more: %+v, wrote %v, restarted %v", backup, run, pg.changes, pg.restarts)
		}
	}
}

// The list is fixed, and the job still does not write what it would not read.
func TestExtensionLoadWritesOnlyPlainNames(t *testing.T) {
	pg18 := cluster{major: 18, version: "18", name: "main"}
	for _, name := range []string{"", "Pg_Stat", "pg-stat", "../evil", "a'\nb = 'c", "a,b", "$libdir/x", strings.Repeat("x", 64)} {
		s, pg := loadable(t)
		err := s.extensionLoad(t.Context(), s.sys.boot, pg18, pgextensions.Extension{Name: "pg_stat_statements", Preload: name})
		if reasonOf(err) != servercare.FailedInvalid || len(pg.calls) > 0 || len(pg.changes) > 0 || len(pg.restarts) > 0 {
			t.Errorf("%q: %v after %d programs, wrote %v", name, err, len(pg.calls), pg.changes)
		}
	}
	// Every library of the list is a name that the job writes.
	for _, entry := range pgextensions.All() {
		if entry.Preload != "" && !libraryName.MatchString(entry.Preload) {
			t.Errorf("%s: the library %q", entry.Name, entry.Preload)
		}
	}
	if got := preloadText([]string{"auto_explain", "pg_stat_statements"}); got != twoLibraries {
		t.Errorf("the file would be %q", got)
	}
}
