package carejob

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SSujitX/redgres/internal/backupwork"
	"github.com/SSujitX/redgres/internal/pgextensions"
	"github.com/SSujitX/redgres/internal/servercare"
)

// The server of newFakeSystem has PostgreSQL 18 from apt.
const (
	vectorPackage = "postgresql-18-pgvector"
	vectorControl = "/usr/share/postgresql/18/extension/vector.control"
)

// sources is what the lists of the package servers have: pgvector, and a library
// that comes along with it. Every other extension is missing in them.
type sources struct {
	version string               // of pgvector
	more    []servercare.Package // what its installation does besides
	err     error                // why there is no answer
}

func (l *sources) offer(names []string) ([]servercare.Package, int64, error) {
	if l.err != nil {
		return nil, 0, l.err
	}
	if names[0] != vectorPackage {
		return nil, 0, errNotOffered
	}
	return append([]servercare.Package{{Name: "libvec1", To: "2.0-1"}, {Name: vectorPackage, To: l.version}}, l.more...), 3 << 20, nil
}

// installable is a server that was looked at, and the plan for pgvector of that
// look. An installation brings the file that PostgreSQL reads.
func installable(t *testing.T) (*server, *sources, string) {
	t.Helper()
	s, lists := newServer(t), &sources{version: "0.8.1-1"}
	s.pkgs.offer = lists.offer
	s.pkgs.onInstall = func() { s.sys.files[vectorControl] = "" }
	if run := s.do(servercare.Request{Action: servercare.Check}); run.Failed != "" || run.EndedAt == nil {
		t.Fatalf("the first look: %+v", run)
	}
	return s, lists, extensionOf(t, s.lastState(), "vector").Plan
}

func extensionOf(t *testing.T, state servercare.State, name string) servercare.Extension {
	t.Helper()
	i := slices.IndexFunc(state.Extensions, func(e servercare.Extension) bool { return e.Name == name })
	if i < 0 {
		t.Fatalf("the state has no %s", name)
	}
	return state.Extensions[i]
}

func TestLookSaysWhatEveryExtensionNeeds(t *testing.T) {
	s := newServer(t)
	s.sys.files["/usr/share/postgresql/18/extension/pg_trgm.control"] = ""
	s.sys.files["/usr/share/postgresql/18/extension/hypopg.control"] = ""
	s.pkgs.offer = func(names []string) ([]servercare.Package, int64, error) {
		switch names[0] {
		case vectorPackage:
			return []servercare.Package{{Name: "libvec1", To: "2.0-1"}, {Name: vectorPackage, To: "0.8.1-1"}}, 3 << 20, nil
		case "postgresql-18-postgis-3":
			return []servercare.Package{{Name: "libgeos", To: "3.12"}, {Name: names[1], To: "3.6.1"}, {Name: names[0], To: "3.6.1"}}, 0, nil
		case "postgresql-18-h3":
			return []servercare.Package{postgres, {Name: names[0], To: "4.2"}}, 1, nil
		}
		return nil, 0, errNotOffered
	}
	if run := s.do(servercare.Request{Action: servercare.Check}); run.Failed != "" {
		t.Fatalf("%+v", run)
	}
	state, plans := s.lastState(), s.details().Extensions
	if state.PostgresMajor != 18 || len(state.Extensions) != len(pgextensions.All()) {
		t.Fatalf("PostgreSQL %d, %d extensions", state.PostgresMajor, len(state.Extensions))
	}
	for i, entry := range pgextensions.All() {
		if state.Extensions[i].Name != entry.Name {
			t.Errorf("%s stands where %s belongs", state.Extensions[i].Name, entry.Name)
		}
	}
	vector := extensionOf(t, state, "vector")
	want := servercare.Extension{Name: "vector", Package: vectorPackage, Version: "0.8.1-1", Count: 2, Bytes: 3 << 20, Plan: vector.Plan}
	if vector != want || len(vector.Plan) != 32 {
		t.Errorf("vector: %+v", vector)
	}
	// The package with the library speaks for an extension that has two.
	if e := extensionOf(t, state, "postgis"); e.Package != "postgresql-18-postgis-3" || e.Version != "3.6.1" || e.Count != 3 || e.Bytes != 0 || e.Plan == "" || e.Plan == vector.Plan {
		t.Errorf("postgis: %+v", e)
	}
	for name, want := range map[string]servercare.Extension{
		"h3":      {Name: "h3", Why: servercare.WhyUpdate},      // its package wants a newer PostgreSQL
		"ip4r":    {Name: "ip4r", Why: servercare.WhySources},   // the lists do not have it
		"citext":  {Name: "citext", Why: servercare.WhySources}, // a part of PostgreSQL that is not here
		"pg_trgm": {Name: "pg_trgm", Installed: true},           // a part of PostgreSQL
		"hypopg":  {Name: "hypopg", Installed: true},            // from a package, and here already
	} {
		if got := extensionOf(t, state, name); got != want {
			t.Errorf("%s: %+v", name, got)
		}
	}
	// Whatever is not here has a reason, or something to agree to.
	for _, e := range state.Extensions {
		if !e.Installed && e.Why == "" && e.Plan == "" {
			t.Errorf("%s: %+v", e.Name, e)
		}
	}
	// Only what can be agreed to has a plan, and nothing was asked twice or for what
	// is here.
	if len(plans) != 2 || plans["vector"] != vector.Plan || plans["postgis"] == "" {
		t.Errorf("plans: %v", plans)
	}
	var asked []string
	for _, names := range s.pkgs.asked {
		asked = append(asked, strings.Join(names, "+"))
	}
	if got := strings.Join(asked, " "); got != vectorPackage+" postgresql-18-postgis-3+postgresql-18-postgis-3-scripts postgresql-18-h3 postgresql-18-ip4r" {
		t.Errorf("asked for %s", got)
	}
	if len(s.pkgs.installed) > 0 || s.sys.did("install") {
		t.Error("a look installed something")
	}
}

func TestLookTakesAServiceThatGoesDownForAnUpdate(t *testing.T) {
	s, lists, _ := installable(t)
	lists.more = []servercare.Package{{Name: "postgresql-18", To: "18.7", Restarts: []servercare.Service{servercare.ServicePostgreSQL}}}
	s.do(servercare.Request{Action: servercare.Check})
	if e := extensionOf(t, s.lastState(), "vector"); e != (servercare.Extension{Name: "vector", Why: servercare.WhyUpdate}) || len(s.details().Extensions) != 0 {
		t.Errorf("%+v, plans %v", e, s.details().Extensions)
	}
}

// A package can be here without the file that PostgreSQL reads. Nothing that the job
// may do changes that.
func TestLookWithPackagesThatBringNothing(t *testing.T) {
	s := newServer(t)
	s.pkgs.offer = func([]string) ([]servercare.Package, int64, error) { return nil, 0, nil }
	s.do(servercare.Request{Action: servercare.Check})
	if e := extensionOf(t, s.lastState(), "vector"); e != (servercare.Extension{Name: "vector", Why: servercare.WhySources}) {
		t.Errorf("%+v", e)
	}
}

func TestLookWithoutAPackageManagerOnlySaysWhatIsHere(t *testing.T) {
	s := newServer(t)
	s.packages = nil
	s.sys.files[vectorControl] = ""
	s.do(servercare.Request{Action: servercare.Check})
	state := s.lastState()
	if len(state.Extensions) != len(pgextensions.All()) || len(s.details().Extensions) != 0 {
		t.Fatalf("%+v", state.Extensions)
	}
	for _, e := range state.Extensions {
		if e != (servercare.Extension{Name: e.Name, Installed: e.Name == "vector"}) {
			t.Errorf("%+v", e)
		}
	}
	if run := s.do(servercare.Request{Action: servercare.ExtensionInstall, Extension: "hypopg", Plan: strings.Repeat("a", 32)}); run.Failed != servercare.FailedUnsupported {
		t.Errorf("%+v", run)
	}
}

// What the package manager cannot say right now is not made up, and not forgotten
// either: the owner can still agree to what the look before found.
func TestLookKeepsWhatItKnewWhenThePackageManagerCannotSay(t *testing.T) {
	for name, c := range map[string]struct {
		err   error
		asked int // how often the look asks before it gives up
	}{
		"another program installs": {fail(servercare.FailedBusy, errors.New("locked")), 1},
		"no lists":                 {fail(servercare.FailedOffline, errors.New("no lists")), 1},
		"something else":           {fail(servercare.FailedPackages, errors.New("exit 100")), 5},
	} {
		s, lists, plan := installable(t)
		before := s.lastState().Extensions
		lists.err, s.pkgs.asked = c.err, nil
		if run := s.do(servercare.Request{Action: servercare.Check}); run.Failed != "" {
			t.Fatalf("%s: %+v", name, run)
		}
		if state := s.lastState(); !slices.Equal(state.Extensions, before) || state.Failed != "" || s.details().Extensions["vector"] != plan || len(s.pkgs.asked) != c.asked {
			t.Errorf("%s: asked %d times, plan %q, %+v", name, len(s.pkgs.asked), s.details().Extensions["vector"], state.Extensions)
		}
		lists.err = nil
		if run := s.do(servercare.Request{Action: servercare.ExtensionInstall, Extension: "vector", Plan: plan}); run.Failed != "" || len(s.pkgs.installed) != 1 {
			t.Errorf("%s: the plan from before: %+v", name, run)
		}

		// Nothing is known on a server that was never looked at, or that had another
		// PostgreSQL then, and nothing is made up.
		for _, major := range []int{0, 17} {
			s := newServer(t)
			lists := &sources{version: "0.8.1-1"}
			s.pkgs.offer = lists.offer
			if major != 0 {
				s.do(servercare.Request{Action: servercare.Check})
				state := s.lastState()
				state.PostgresMajor = major
				if err := s.write(servercare.StateFile, state); err != nil {
					t.Fatal(err)
				}
			}
			lists.err = c.err
			s.do(servercare.Request{Action: servercare.Check})
			if e := extensionOf(t, s.lastState(), "vector"); e != (servercare.Extension{Name: "vector"}) || len(s.details().Extensions) != 0 {
				t.Errorf("%s, PostgreSQL %d before: %+v", name, major, e)
			}
		}
	}
}

// A plan that the look before does not stand for is not carried on.
func TestLookKeepsNoOfferWithoutItsPlan(t *testing.T) {
	s, lists, _ := installable(t)
	s.forget()
	lists.err = fail(servercare.FailedBusy, errors.New("locked"))
	s.do(servercare.Request{Action: servercare.Check})
	if e := extensionOf(t, s.lastState(), "vector"); e != (servercare.Extension{Name: "vector"}) {
		t.Errorf("%+v", e)
	}
	// Why it cannot be installed is kept.
	if e := extensionOf(t, s.lastState(), "h3"); e.Why != servercare.WhySources {
		t.Errorf("%+v", e)
	}
}

func TestLookWritesNothingIntoTheJournalAboutExtensions(t *testing.T) {
	s := newServer(t)
	journal := &strings.Builder{}
	s.log = slog.New(slog.NewTextHandler(journal, nil))
	lists := &sources{version: "0.8.1-1"}
	s.pkgs.offer = lists.offer
	s.do(servercare.Request{Action: servercare.Check})
	if text := journal.String(); strings.Contains(text, "what an extension would install") {
		t.Error(text)
	}
	// What is wrong with the package manager is said once, and not for every extension.
	lists.err = fail(servercare.FailedPackages, errors.New("exit 100"))
	journal.Reset()
	s.do(servercare.Request{Action: servercare.Check})
	if text := journal.String(); strings.Count(text, "what an extension would install is not known") != 1 {
		t.Error(text)
	}
}

func TestExtensionInstall(t *testing.T) {
	s, _, plan := installable(t)
	s.sys.files[recordBefore], s.sys.files[recordBrought] = "package nano\nend\n", "docker.io\nasked docker.io\n"
	s.pkgs.cached = 1
	ahead, sets := "", s.pkgs.onInstall
	s.pkgs.onInstall = func() { ahead = s.sys.files[recordBrought]; sets() }
	run := s.do(servercare.Request{Action: servercare.ExtensionInstall, Extension: "vector", Plan: plan})
	if run.Failed != "" || run.EndedAt == nil || run.Updated != 2 || run.Done != 4 || run.Total != 4 {
		t.Fatalf("%+v", run)
	}
	// Both packages are named with their versions, and only the one that the owner
	// asked for counts as chosen by hand.
	if len(s.pkgs.installed) != 1 || names(s.pkgs.installed[0]) != "libvec1 "+vectorPackage || !slices.Equal(s.pkgs.chosen[0], []string{vectorPackage}) {
		t.Errorf("installed %v, chosen %v", s.pkgs.installed, s.pkgs.chosen)
	}
	if got := strings.Join(slices.Compact(slices.Clone(s.sys.steps)), " "); got != "- looking downloading installing looking -" {
		t.Errorf("steps: %s", got)
	}
	// One of the two was on the disk already. It counts when the download is over.
	if got := strings.Join(s.sys.counts, " "); got != "0/4 1/4 2/4 3/4 4/4" {
		t.Errorf("counts: %s", got)
	}
	if output := s.sys.files[servercare.OutputFile]; !strings.Contains(output, "fetched "+vectorPackage) || !strings.Contains(output, "set up libvec1") {
		t.Errorf("the owner cannot read along: %s", output)
	}
	// The uninstaller reads its list only as a file of root that nobody else reads. It
	// is written ahead, because nobody writes it after a run that was cut off.
	if got := s.sys.files[recordBrought]; got != ahead {
		t.Errorf("before the installation the record is %q, and afterwards %q", ahead, got)
	}
	if got := s.sys.files[recordBrought]; got != "docker.io\nasked docker.io\nlibvec1\n"+vectorPackage+"\nasked "+vectorPackage+"\n" || s.sys.modes[recordBrought] != 0o600 {
		t.Errorf("the record, mode %o: %q", s.sys.modes[recordBrought], got)
	}
	// PostgreSQL was left alone.
	if s.sys.did("restart") || s.sys.did("reload") {
		t.Errorf("%q", s.sys.ran)
	}
	state := s.lastState()
	if e := extensionOf(t, state, "vector"); e != (servercare.Extension{Name: "vector", Installed: true}) || len(s.details().Extensions) != 0 {
		t.Errorf("after it: %+v, plans %v", e, s.details().Extensions)
	}
	// The same request again finds it installed.
	run = s.do(servercare.Request{Action: servercare.ExtensionInstall, Extension: "vector", Plan: plan})
	if run.Failed != servercare.FailedChanged || len(s.pkgs.installed) != 1 || run.Total != 0 {
		t.Errorf("a second time: %+v", run)
	}
}

func TestExtensionInstallThatIsRefused(t *testing.T) {
	offline := fail(servercare.FailedOffline, errors.New("404"))
	busy := fail(servercare.FailedBusy, errors.New("apt"))
	restarts := servercare.Package{Name: "postgresql-18", To: "18.7", Restarts: []servercare.Service{servercare.ServicePostgreSQL}}
	for name, c := range map[string]struct {
		change  func(*server, *sources, *servercare.Request)
		failed  string
		install bool
		why     string // what the console says about the extension afterwards
	}{
		"another version meanwhile": {func(_ *server, l *sources, _ *servercare.Request) { l.version = "0.8.2-1" }, servercare.FailedChanged, false, ""},
		"one more package meanwhile": {func(_ *server, l *sources, _ *servercare.Request) {
			l.more = []servercare.Package{{Name: "zlib", To: "1"}}
		}, servercare.FailedChanged, false, ""},
		"the plan was used":          {func(s *server, _ *sources, _ *servercare.Request) { s.forget() }, servercare.FailedChanged, false, ""},
		"another plan":               {func(_ *server, _ *sources, r *servercare.Request) { r.Plan = strings.Repeat("0", 32) }, servercare.FailedChanged, false, ""},
		"its files are here already": {func(s *server, _ *sources, _ *servercare.Request) { s.sys.files[vectorControl] = "" }, servercare.FailedChanged, false, ""},
		"it needs a newer PostgreSQL by now": {func(_ *server, l *sources, _ *servercare.Request) { l.more = []servercare.Package{postgres} },
			servercare.FailedChanged, false, servercare.WhyUpdate},
		"it would take PostgreSQL down by now": {func(_ *server, l *sources, _ *servercare.Request) { l.more = []servercare.Package{restarts} },
			servercare.FailedChanged, false, servercare.WhyUpdate},
		"the sources lost it":      {func(_ *server, l *sources, _ *servercare.Request) { l.err = errNotOffered }, servercare.FailedChanged, false, servercare.WhySources},
		"another program installs": {func(_ *server, l *sources, _ *servercare.Request) { l.err = busy }, servercare.FailedBusy, false, ""},
		"the lists are gone":       {func(_ *server, l *sources, _ *servercare.Request) { l.err = offline }, servercare.FailedOffline, false, ""},
		"no room": {func(s *server, _ *sources, _ *servercare.Request) {
			s.pkgs.fits = fail(servercare.FailedNoSpace, errors.New("full"))
		}, servercare.FailedNoSpace, false, ""},
		"locked":  {func(s *server, _ *sources, _ *servercare.Request) { s.pkgs.download = busy }, servercare.FailedBusy, false, ""},
		"offline": {func(s *server, _ *sources, _ *servercare.Request) { s.pkgs.download = offline }, servercare.FailedOffline, false, ""},
		"the version is gone": {func(s *server, l *sources, _ *servercare.Request) {
			s.pkgs.download = offline
			s.pkgs.onDownload = func() { l.version = "0.8.2-1" }
		}, servercare.FailedChanged, false, ""},
		"new lists meanwhile": {func(s *server, _ *sources, _ *servercare.Request) {
			s.pkgs.onDownload = func() { s.pkgs.extra = []servercare.Package{{Name: "evil", To: "1"}} }
		}, servercare.FailedChanged, false, ""},
		"dpkg failed": {func(s *server, _ *sources, _ *servercare.Request) {
			s.pkgs.install, s.pkgs.missing, s.pkgs.onInstall = fail(servercare.FailedPackages, errors.New("exit 100")), []string{"libvec1", vectorPackage}, nil
		}, servercare.FailedPackages, true, ""},
		"not all of it":                    {func(s *server, _ *sources, _ *servercare.Request) { s.pkgs.missing = []string{"libvec1"} }, servercare.FailedPackages, true, ""},
		"its files are not in the package": {func(s *server, _ *sources, _ *servercare.Request) { s.pkgs.onInstall = nil }, servercare.FailedPackages, true, ""},
	} {
		s, lists, plan := installable(t)
		request := servercare.Request{Action: servercare.ExtensionInstall, Extension: "vector", Plan: plan}
		c.change(s, lists, &request)
		run := s.do(request)
		if run.Failed != c.failed || run.EndedAt == nil || len(s.pkgs.installed) > 0 != c.install {
			t.Errorf("%s: %+v, installed %v", name, run, s.pkgs.installed)
		}
		if !strings.Contains(s.sys.files[servercare.OutputFile], "Stopped: ") {
			t.Errorf("%s: the output does not say why", name)
		}
		if e := extensionOf(t, s.lastState(), "vector"); e.Why != c.why || e.Why != "" && e.Plan != "" {
			t.Errorf("%s: the console shows %+v", name, e)
		}
		// Whatever happened, the console shows a plan that works once the reason is gone.
		lists.version, lists.more, lists.err = "0.8.1-1", nil, nil
		s.pkgs.extra, s.pkgs.fits, s.pkgs.download, s.pkgs.install, s.pkgs.missing, s.pkgs.onDownload, s.pkgs.installed = nil, nil, nil, nil, nil, nil, nil
		s.pkgs.onInstall = func() { s.sys.files[vectorControl] = "" }
		delete(s.sys.files, vectorControl)
		s.do(servercare.Request{Action: servercare.Check})
		request.Plan = extensionOf(t, s.lastState(), "vector").Plan
		if run := s.do(request); run.Failed != "" || len(s.pkgs.installed) != 1 || run.Done != run.Total {
			t.Errorf("%s: the next one: %+v", name, run)
		}
	}
}

// The count stops where the package manager stopped.
func TestExtensionInstallCountsWhatWasDone(t *testing.T) {
	s, _, plan := installable(t)
	s.pkgs.install, s.pkgs.done = fail(servercare.FailedPackages, errors.New("exit 100")), 0
	run := s.do(servercare.Request{Action: servercare.ExtensionInstall, Extension: "vector", Plan: plan})
	if run.Failed != servercare.FailedPackages || run.Done != 2 || run.Total != 4 || run.Updated != 0 {
		t.Errorf("%+v", run)
	}
	s, _, plan = installable(t)
	s.pkgs.download = fail(servercare.FailedOffline, errors.New("404"))
	run = s.do(servercare.Request{Action: servercare.ExtensionInstall, Extension: "vector", Plan: plan})
	if run.Failed != servercare.FailedOffline || run.Done != 0 || run.Total != 4 {
		t.Errorf("%+v", run)
	}
}

// The console cannot ask for a part of PostgreSQL, and the job would not install
// one either.
func TestExtensionInstallNeverTakesAPartOfPostgreSQL(t *testing.T) {
	s, _, plan := installable(t)
	if run := s.do(servercare.Request{Action: servercare.ExtensionInstall, Extension: "pg_trgm", Plan: plan}); run.Failed != servercare.FailedInvalid {
		t.Errorf("%+v", run)
	}
	entry, _ := pgextensions.Find("pg_trgm")
	asked := len(s.pkgs.asked)
	s.run = servercare.Run{Request: servercare.Request{ID: strings.Repeat("1", 32), Action: servercare.ExtensionInstall, Extension: "pg_trgm", Plan: plan}}
	if err := s.extensionInstall(t.Context(), s.sys.boot, cluster{major: 18, version: "18", name: "main"}, entry); reasonOf(err) != servercare.FailedInvalid {
		t.Error(err)
	}
	if len(s.pkgs.installed) > 0 || len(s.pkgs.asked) != asked {
		t.Errorf("installed %v, asked %v", s.pkgs.installed, s.pkgs.asked[asked:])
	}
}

func TestNoExtensionIsInstalledWhileARestoreRuns(t *testing.T) {
	s, _, plan := installable(t)
	s.sys.files[backupwork.RestoreRunFile] = `{"id":"a","started_at":"2027-01-20T08:00:00Z","step":"restoring"}`
	answer := s.sys.program
	s.sys.program = func(ctx context.Context, out io.Writer, line string) error {
		if strings.HasPrefix(line, "systemctl show") && strings.HasSuffix(line, " redgres-restore.service") {
			_, err := io.WriteString(out, "LoadState=loaded\nActiveState=active\n")
			return err
		}
		return answer(ctx, out, line)
	}
	asked := len(s.pkgs.asked)
	run := s.do(servercare.Request{Action: servercare.ExtensionInstall, Extension: "vector", Plan: plan})
	if run.Failed != servercare.FailedRestore || len(s.pkgs.installed) > 0 || len(s.pkgs.asked) != asked {
		t.Errorf("%+v, installed %v", run, s.pkgs.installed)
	}
}

func TestExtensionInstallWithoutOurPostgreSQL(t *testing.T) {
	s, _, plan := installable(t)
	delete(s.sys.files, clusterRecord)
	if run := s.do(servercare.Request{Action: servercare.ExtensionInstall, Extension: "vector", Plan: plan}); run.Failed != servercare.FailedUnsupported || len(s.pkgs.installed) > 0 {
		t.Errorf("%+v", run)
	}
}

func TestRecordForTheUninstaller(t *testing.T) {
	const sound = "package nano\nend\n"
	added := "libvec1\n" + vectorPackage + "\nasked " + vectorPackage + "\n"
	denied := errors.New("it belongs to another account")
	for name, c := range map[string]struct {
		before, brought string
		change          func(*server)
		want            string // the record afterwards
		told            bool   // the output says that nothing was noted
	}{
		"the first packages since the installer":  {sound, "", nil, added, false},
		"more of them":                            {sound, "docker.io\nasked docker.io\n", nil, "docker.io\nasked docker.io\n" + added, false},
		"a record without its last line feed":     {sound, "docker.io", nil, "docker.io\n" + added, false},
		"a package that was noted before":         {sound, "libvec1\n", nil, "libvec1\n" + vectorPackage + "\nasked " + vectorPackage + "\n", false},
		"all of them were noted before":           {sound, "docker.io\n" + added, nil, "docker.io\n" + added, false},
		"no list of what was here first":          {"", "", nil, "", false},
		"a list that was cut off":                 {"package nano\n", "docker.io\n", nil, "docker.io\n", false},
		"a list that ends with something else":    {"end\npackage nano\n", "docker.io\n", nil, "docker.io\n", false},
		"only a part was set up":                  {sound, "", func(s *server) { s.pkgs.missing = []string{"libvec1"} }, vectorPackage + "\nasked " + vectorPackage + "\n", false},
		"only what came along was set up":         {sound, "", func(s *server) { s.pkgs.missing = []string{vectorPackage} }, "libvec1\n", false},
		"nothing was set up":                      {sound, "docker.io\n", func(s *server) { s.pkgs.missing = []string{"libvec1", vectorPackage} }, "docker.io\n", false},
		"the list of what was here is not root's": {sound, "docker.io\n", func(s *server) { s.sys.denied = map[string]error{recordBefore: denied} }, "docker.io\n", true},
		"the record is not root's":                {sound, "docker.io\n", func(s *server) { s.sys.denied = map[string]error{recordBrought: denied} }, "docker.io\n", true},
	} {
		s, _, plan := installable(t)
		if c.before != "" {
			s.sys.files[recordBefore] = c.before
		}
		if c.brought != "" {
			s.sys.files[recordBrought] = c.brought
		}
		if c.change != nil {
			c.change(s)
		}
		run := s.do(servercare.Request{Action: servercare.ExtensionInstall, Extension: "vector", Plan: plan})
		// What the record says never decides whether the installation worked.
		if failed := len(s.pkgs.missing) > 0; run.Failed != "" != failed || run.Updated != 2-len(s.pkgs.missing) {
			t.Errorf("%s: %+v", name, run)
		}
		got, written := s.sys.files[recordBrought]
		if got != c.want || written != (c.want != "") {
			t.Errorf("%s: the record is %q", name, got)
		}
		if mode, set := s.sys.modes[recordBrought]; set && mode != 0o600 {
			t.Errorf("%s: mode %o", name, mode)
		}
		if told := strings.Contains(s.sys.files[servercare.OutputFile], "An uninstall of Redgres will leave them here."); told != c.told {
			t.Errorf("%s: %s", name, s.sys.files[servercare.OutputFile])
		}
	}
}

// apt names a package of another architecture with it, and dpkg, whose names the
// uninstaller compares, does not.
func TestRecordHasTheNamesOfDpkg(t *testing.T) {
	s := newServer(t)
	s.sys.files[recordBefore] = "end\n"
	s.run.Updated = 2
	all := []servercare.Package{{Name: "libvec1:i386", To: "2.0-1"}, {Name: vectorPackage, To: "0.8.1-1"}}
	if added, err := s.record(all, []string{vectorPackage}); err != nil || len(added) != 3 {
		t.Fatal(added, err)
	}
	if got := s.sys.files[recordBrought]; got != "libvec1\n"+vectorPackage+"\nasked "+vectorPackage+"\n" {
		t.Errorf("%q", got)
	}
}

// An update still treats a new package as one that came along: no name is chosen.
func TestUpdateChoosesNoPackageByHand(t *testing.T) {
	s := newServer(t)
	fresh := servercare.Package{Name: "libnew", To: "1"}
	s.pkgs.offered = append(s.pkgs.offered, fresh)
	s.pkgs.extra = []servercare.Package{fresh}
	s.do(servercare.Request{Action: servercare.Check})
	run := s.do(servercare.Request{Action: servercare.Update, Plan: s.lastState().Plan, Scope: servercare.AllUpdates, Databases: true})
	if run.Failed != "" || len(s.pkgs.chosen) == 0 || run.Total != 0 || run.Done != 0 {
		t.Fatalf("%+v", run)
	}
	for _, chosen := range s.pkgs.chosen {
		if len(chosen) > 0 {
			t.Errorf("chosen by hand: %v", chosen)
		}
	}
	if _, noted := s.sys.files[recordBrought]; noted {
		t.Error("an update wrote the record of the installer")
	}
}

func TestProgressCountsLinesBeforeTheyAreShortened(t *testing.T) {
	var p progress
	var seen []int
	p.run.ID = "1"
	p.write = func(run servercare.Run) error { seen = append(seen, run.Done); return nil }
	write := func(text string) {
		t.Helper()
		if n, err := p.Write([]byte(text)); n != len(text) || err != nil {
			t.Fatalf("%d of %d, %v", n, len(text), err)
		}
	}
	write("Get:1 http://a b\n") // nothing is counted yet
	p.begin(aptFetched, 0, 3)
	write("Get:1 http://deb.example/pool a 1 [271 kB]\nHit:2 http://deb.example\nGe")
	write("t:2 http://user:pass")
	write("word@deb.example/pool b 1 [1 kB]\n")
	write("Get:3 " + strings.Repeat("x", 5*maxLine) + "\r\n")
	write("Get:4 one more than the plan has\n")
	write("  Get:5 not at the start\nFetched 3 kB in 0s\n")
	if got := p.end(); got != 3 || !slices.Equal(seen, []int{1, 2, 3}) {
		t.Errorf("%d, written %v", got, seen)
	}
	// The second half goes on where the first one ended.
	p.begin(aptSetUp, 3, 3)
	write("Preparing to unpack .../a_1_amd64.deb ...\nSetting up a (1) ...\nSetting up b:amd64 (2:1.0-1+b1) ...\nProcessing triggers for libc-bin (2.39) ...\n")
	// What arrives together is one count for the console.
	if got := p.end(); got != 5 || !slices.Equal(seen, []int{1, 2, 3, 5}) {
		t.Errorf("%d, written %v", got, seen)
	}
	write("Setting up c (1) ...\n")
	if len(seen) != 4 {
		t.Errorf("counted after the end: %v", seen)
	}
	for line, counts := range map[string]*regexp.Regexp{
		"Downloaded pgvector_18-0.8.1-1PGDG.rhel9.x86_64.rpm":   dnfFetched,
		"Installing pgvector_18-0.8.1-1PGDG.rhel9.x86_64 (1/2)": dnfSetUp,
		"Upgrading glibc-2.34-2.el9.x86_64 (2/2)":               dnfSetUp,
	} {
		if !counts.MatchString(line) {
			t.Errorf("%q does not count", line)
		}
	}
	for _, line := range []string{"Running scriptlet pgvector_18-0.8.1-1PGDG.rhel9.x86_64 (1/2)", "Cleanup glibc-2.34-1.el9.x86_64 (2/2)", "Verifying a (1/2)", "Preparing (0/2)"} {
		if dnfSetUp.MatchString(line) || dnfFetched.MatchString(line) {
			t.Errorf("%q counts", line)
		}
	}
}

// Many packages in a moment are a few writes, and the last count is always among
// them. The package manager writes from another goroutine than the one of the job.
func TestProgressIsNotWrittenForEveryPackage(t *testing.T) {
	var p progress
	var mu sync.Mutex
	var seen []int
	p.run.ID, p.every = "1", 40*time.Millisecond
	p.write = func(run servercare.Run) error {
		mu.Lock()
		defer mu.Unlock()
		seen = append(seen, run.Done)
		return nil
	}
	p.begin(fakeFetched, 0, 500)
	done := make(chan struct{})
	go func() {
		defer close(done)
		for range 500 {
			_, _ = p.Write([]byte("fetched one\n"))
		}
	}()
	<-done
	deadline := time.Now().Add(5 * time.Second)
	for {
		mu.Lock()
		writes, last := len(seen), 0
		if writes > 0 {
			last = seen[writes-1]
		}
		mu.Unlock()
		if last == 500 {
			if writes > 50 || !slices.IsSorted(seen) {
				t.Errorf("%d writes: %v", writes, seen)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the last count never came: %v", seen)
		}
		time.Sleep(5 * time.Millisecond)
	}
	// After the end of a half nothing comes late.
	p.begin(fakeFetched, 0, 2)
	_, _ = p.Write([]byte("fetched one\n"))
	if got := p.end(); got != 1 {
		t.Errorf("%d", got)
	}
	mu.Lock()
	writes := len(seen)
	mu.Unlock()
	time.Sleep(3 * p.every)
	mu.Lock()
	defer mu.Unlock()
	if len(seen) != writes {
		t.Errorf("written after the end: %v", seen[writes:])
	}
}
