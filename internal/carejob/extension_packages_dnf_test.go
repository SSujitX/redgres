package carejob

import (
	"errors"
	"fmt"
	"os/exec"
	"regexp"
	"strings"
	"testing"

	"github.com/SSujitX/redgres/internal/hostsystem"
	"github.com/SSujitX/redgres/internal/pgextensions"
	"github.com/SSujitX/redgres/internal/servercare"
)

const dnfOffer = `[{"name": "libvec", "from": "", "to": "2.0-1.el9", "security": false, "download": 1000, "bytes": 3000, "was": 0},
 {"name": "pgvector_18", "from": "", "to": "0.8.1-1PGDG.rhel9", "security": false, "download": 271000, "bytes": 900000, "was": 0}]`

func TestDnfOffer(t *testing.T) {
	d, sys, seen := newDnf(t, answer{part: "offer", text: "a warning of a plugin\n" + oneLine(dnfOffer)})
	all, bytes, err := d.Offer(t.Context(), []string{"pgvector_18"})
	if err != nil {
		t.Fatal(err)
	}
	want := []servercare.Package{{Name: "libvec", To: "2.0-1.el9"}, {Name: "pgvector_18", To: "0.8.1-1PGDG.rhel9"}}
	if fmt.Sprint(all) != fmt.Sprint(want) || bytes != 272000 || disturbs(all) {
		t.Errorf("%+v, %d bytes", all, bytes)
	}
	// By the name alone: the newest version that the lists have.
	if len(sys.ran) != 1 || sys.ran[0] != "offer pgvector_18" || seen.Len() > 0 {
		t.Errorf("%q, shown %q", sys.ran, seen)
	}
}

// What changes a package that is here, or takes a service down, comes back marked:
// the job offers no such installation.
func TestDnfOfferSaysWhatElseWouldHappen(t *testing.T) {
	const text = `[{"name": "h3-pg_18", "from": "", "to": "4.2.3-1PGDG.rhel9", "security": false, "download": 1, "bytes": 2, "was": 0},
 {"name": "postgresql18-server", "from": "18.6-1PGDG.rhel9", "to": "18.7-1PGDG.rhel9", "security": false, "download": 1, "bytes": 2, "was": 3},
 {"name": "containerd.io", "from": "", "to": "1.7-1.el9", "security": false, "download": 1, "bytes": 2, "was": 0}]`
	d, _, _ := newDnf(t, answer{part: "offer", text: oneLine(text)})
	all, _, err := d.Offer(t.Context(), []string{"h3-pg_18"})
	if err != nil || len(all) != 3 || !disturbs(all) {
		t.Fatalf("%+v %v", all, err)
	}
	if server := find(t, all, "postgresql18-server"); server.From != "18.6-1PGDG.rhel9" || fmt.Sprint(server.Restarts) != "[postgresql]" {
		t.Errorf("%+v", server)
	}
	// New, and Redis would go down with it all the same.
	if engine := find(t, all, "containerd.io"); fmt.Sprint(engine.Restarts) != "[redis]" || !disturbs([]servercare.Package{engine}) {
		t.Errorf("%+v", engine)
	}
	if h3 := find(t, all, "h3-pg_18"); len(h3.Restarts) != 0 || disturbs([]servercare.Package{h3}) {
		t.Errorf("%+v", h3)
	}
	for name, want := range map[string]string{
		"postgresql18-server": "[postgresql]", "postgresql18-server.i686": "[postgresql]", "pgbouncer": "[pgbouncer]", "docker-ce": "[redis]",
		"postgresql18": "[]", "postgresql18-contrib": "[]", "pgvector_18": "[]", "postgis37_18": "[]",
	} {
		if got := fmt.Sprint(restartsOf(name)); got != want {
			t.Errorf("%s restarts %s", name, got)
		}
	}
}

func TestDnfOfferTellsWhyThereIsNone(t *testing.T) {
	for code, want := range map[error]string{
		ended(dnfMissing): "", // the sources do not offer it
		ended(dnfBusy):    servercare.FailedBusy,
		ended(dnfOffline): servercare.FailedOffline,
		ended(dnfFull):    servercare.FailedNoSpace,
		ended(1):          servercare.FailedPackages,
	} {
		d, _, seen := newDnf(t, answer{part: "offer", text: "the reason\n", err: code})
		all, bytes, err := d.Offer(t.Context(), []string{"pgvector_18"})
		if len(all) > 0 || bytes != 0 || errors.Is(err, errNotOffered) != (want == "") || want != "" && reasonOf(err) != want {
			t.Errorf("%v: %v", code, err)
		}
		// That the lists do not have it is an answer, and nothing for the owner to read.
		if shown := strings.Contains(seen.String(), "the reason"); shown != (want != "") {
			t.Errorf("%v: the owner reads %q", code, seen)
		}
	}
	// Should it ever be the end of an action, the console has a sentence for it.
	if reasonOf(errNotOffered) != servercare.FailedPackages {
		t.Error(reasonOf(errNotOffered))
	}
	for _, text := range []string{"", "{}", `[{"name": "-y", "from": "", "to": "1-1"}]`, `[{"name": "a", "from": "", "to": "1-1", "download": -1}]`, `[{"name": "a", "from": "", "to": "1-1", "download": 2199023255552}]`} {
		d, _, _ := newDnf(t, answer{part: "offer", text: text})
		if all, _, err := d.Offer(t.Context(), []string{"a"}); reasonOf(err) != servercare.FailedPackages {
			t.Errorf("%q went through: %+v %v", text, all, err)
		}
	}
}

// Named, a package counts as chosen by hand for dnf. Only what the owner asked for
// is named; what comes along stands in the second list alone, as for an update.
func TestDnfNamesOnlyWhatTheOwnerChose(t *testing.T) {
	want := []servercare.Package{{Name: "libvec", To: "2.0-1.el9"}, {Name: "pgvector_18", To: "0.8.1-1PGDG.rhel9"}}
	d, sys, _ := newDnf(t, answer{part: "resolve", text: oneLine(dnfOffer)}, answer{part: "download", text: "Downloaded pgvector_18-0.8.1-1PGDG.rhel9.x86_64.rpm\n"},
		answer{part: "install", text: "Installing pgvector_18-0.8.1-1PGDG.rhel9.x86_64 (2/2)\n"})
	now, err := d.Resolve(t.Context(), want, "pgvector_18")
	if err = errors.Join(err, d.Fits(t.Context(), want, "pgvector_18"), d.Download(t.Context(), want, "pgvector_18"), d.Install(t.Context(), want, "pgvector_18")); err != nil {
		t.Fatal(err)
	}
	if fmt.Sprint(now) != fmt.Sprint(want) {
		t.Errorf("%+v", now)
	}
	for i, want := range []string{
		"resolve pgvector_18=0.8.1-1PGDG.rhel9",
		"resolve pgvector_18=0.8.1-1PGDG.rhel9",
		"download pgvector_18=0.8.1-1PGDG.rhel9",
		"install pgvector_18=0.8.1-1PGDG.rhel9 -- libvec==2.0-1.el9 pgvector_18==0.8.1-1PGDG.rhel9",
	} {
		if sys.ran[i] != want {
			t.Errorf("%q", sys.ran[i])
		}
	}
	// An update names no new package, as before.
	if got := strings.Join(wanted(append(want, glibc)), " "); got != "glibc=2.34-2.el9" {
		t.Error(got)
	}
}

// A clean-up never offers the package of an extension that the console offers,
// whoever installed it, and neither what that package needs.
func TestDnfKeepsThePackagesOfExtensions(t *testing.T) {
	const kernel = "unused 5.14.0-570.el9.x86_64 "
	idle := func(names ...string) string {
		var rows []string
		for _, name := range names {
			rows = append(rows, `{"name":"`+name+`","version":"1-1.el9","bytes":100}`)
		}
		return "[" + strings.Join(rows, ",") + "]"
	}
	d, sys, _ := newDnf(t,
		answer{part: kernel + dnfKept + "|h3-pg_18|pgvector_18", text: idle("cowsay")},
		answer{part: "unused", text: idle("cowsay", "h3-pg_18", "libvec", "pgvector_18")})
	list, err := d.Unused(t.Context())
	if err != nil || fmt.Sprint(list) != "[{cowsay 1-1.el9 100}]" {
		t.Fatalf("%v %v", list, err)
	}
	if len(sys.ran) != 2 || sys.ran[0] != kernel+dnfKept || sys.ran[1] != kernel+dnfKept+"|h3-pg_18|pgvector_18" {
		t.Errorf("%q", sys.ran)
	}
	// dnf.py takes the names as a pattern.
	if _, err := regexp.Compile(`^(?:` + strings.TrimPrefix(sys.ran[1], kernel) + `)$`); err != nil {
		t.Error(err)
	}
	// Without one of them a clean-up asks once, as before.
	d, sys, _ = newDnf(t, answer{part: "unused", text: idle("cowsay", "libvec")})
	if list, err := d.Unused(t.Context()); err != nil || len(list) != 2 || len(sys.ran) != 1 {
		t.Errorf("%v %v %q", list, err, sys.ran)
	}
	// An answer that still names one is refused.
	d, _, _ = newDnf(t, answer{part: "unused", text: idle("pgvector_18")})
	if list, err := d.Unused(t.Context()); reasonOf(err) != servercare.FailedPackages {
		t.Errorf("%v %v", list, err)
	}
	for _, entry := range pgextensions.All() {
		for _, major := range []int{17, 18, 19} {
			for _, name := range entry.Packages(hostsystem.RHEL, major) {
				d, _, _ := newDnf(t, answer{part: kernel + dnfKept + "|" + regexp.QuoteMeta(name), text: "[]"}, answer{part: "unused", text: idle(name)})
				if list, err := d.Unused(t.Context()); err != nil || len(list) != 0 {
					t.Errorf("%s: %v %v", name, list, err)
				}
			}
		}
	}
}

// fakeOffer stands in for the library of dnf, so that offer of dnf.py can be tried on
// any system. What it prints is what dnf was asked to install, or why not.
const fakeOffer = `
import sys, types
for name in ("fcntl", "hawkey", "libdnf", "libdnf.transaction", "rpm", "dnf", "dnf.callback", "dnf.exceptions", "dnf.lock", "dnf.repo", "dnf.rpm", "dnf.rpm.transaction", "dnf.selector", "dnf.transaction"):
    module = types.ModuleType(name)
    sys.modules[name] = module
    parent, _, child = name.rpartition(".")
    if parent:
        setattr(sys.modules[parent], child, module)
sys.modules["dnf.callback"].DownloadProgress = sys.modules["dnf.callback"].TransactionProgress = object
errors = sys.modules["dnf.exceptions"]
for name in ("Error", "DepsolveError", "LockError", "RepoError", "DownloadError"):
    setattr(errors, name, type(name, (Exception,), {}))
script = sys.stdin.read()
exec(script[:script.rindex("main(")])

class Package:
    def __init__(self, name, evr, arch="x86_64"):
        self.name, self.evr, self.arch = name, evr, arch
    def __lt__(self, other):
        return (self.name, self.evr, self.arch) < (other.name, other.evr, other.arch)
    def __str__(self):
        return "%s-%s.%s" % (self.name, self.evr, self.arch)

class Query(list):
    def available(self):
        return self
    def filter(self, name=None, arch=None, evr=None):
        return Query(p for p in self if name in (None, p.name) and arch in (None, p.arch) and evr in (None, p.evr))

class Selector:
    def __init__(self, sack):
        pass
    def set(self, pkg):
        self.pkg = pkg
sys.modules["dnf.selector"].Selector = Selector

class Base:
    lists = [Package("pgvector_18", "0.8.0-1"), Package("pgvector_18", "0.8.1-1"), Package("pgvector_18", "0.8.1-1", "i686"), Package("pgvector_18", "0.9.0-1", "aarch64"),
             Package("postgis37_18", "3.7.0-1"), Package("removes", "1-1")]
    def __init__(self, broken=False):
        self.broken, self.asked = broken, []
        self.sack = types.SimpleNamespace(query=lambda: Query(self.lists))
        self.conf = types.SimpleNamespace(substitutions={"arch": "x86_64", "basearch": "x86_64"})
        self.goal = types.SimpleNamespace(install=lambda select, optional: self.asked.append([str(p) for p in select.pkg] + [optional]))
    def reset(self, goal):
        self.asked = []
    def resolve(self):
        if self.broken:
            raise errors.DepsolveError("nothing provides libvec")
    def close(self):
        print("closed")

def plan(base):
    if any("removes-1-1.x86_64" in row for row in base.asked):
        raise Stop("dnf would remove glibc for an update")
    return base.asked

for base, names in ((Base(), ["pgvector_18"]), (Base(), ["pgvector_18", "postgis37_18"]), (Base(), ["pgvector_18", "missing"]), (Base(True), ["pgvector_18"]), (Base(), ["removes"])):
    try:
        print(offer(base, *names))
    except Missing as e:
        print("missing:", e)

def start(repos, fresh):
    return Base()
for names in (["pgvector_18"], ["missing"]):
    try:
        main("offer", *names)
        print("exit 0")
    except SystemExit as e:
        print("exit", e.code)
`

// The lists have several versions of a package, and for other machines too. The owner
// sees the newest one for this server, and "the sources do not have it" is told apart
// from every other failure.
func TestDnfScriptOffersTheNewestVersion(t *testing.T) {
	python := ""
	for _, name := range []string{"python3", "python"} {
		// Windows has a python3 that only opens its store.
		if exec.CommandContext(t.Context(), name, "-I", "-c", "").Run() == nil {
			python = name
			break
		}
	}
	if python == "" {
		t.Skip("no Python here")
	}
	cmd := exec.CommandContext(t.Context(), python, "-I", "-c", fakeOffer)
	cmd.Stdin = strings.NewReader(dnfScript)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	got := strings.Split(strings.TrimSpace(strings.ReplaceAll(string(out), "\r", "")), "\n")
	want := []string{
		"[['pgvector_18-0.8.1-1.x86_64', False]]",
		"[['pgvector_18-0.8.1-1.x86_64', False], ['postgis37_18-3.7.0-1.x86_64', False]]",
		"missing: missing is not offered",
		"missing: nothing provides libvec",
		"missing: dnf would remove glibc for an update",
		`[["pgvector_18-0.8.1-1.x86_64", false]]`, "closed", "exit 0",
		"missing is not offered", "closed", fmt.Sprint("exit ", dnfMissing),
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("%q", got)
	}
}
