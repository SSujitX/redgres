package carejob

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/SSujitX/redgres/internal/servercare"
)

// aptServer answers a command with the text of the first key that is part of it.
type answer struct {
	part, text string
	err        error
}

func newApt(t *testing.T, answers ...answer) (*apt, *fakeSystem, *strings.Builder) {
	t.Helper()
	sys := newFakeSystem()
	sys.program = func(_ context.Context, out io.Writer, line string) error {
		for _, a := range answers {
			if strings.Contains(line, a.part) {
				_, _ = io.WriteString(out, a.text)
				return a.err
			}
		}
		if strings.HasPrefix(line, "apt-get") {
			t.Errorf("nobody expected %s", line)
		}
		return nil
	}
	seen := &strings.Builder{}
	return &apt{sys: sys, out: seen, step: func(string) {}, patience: 20 * time.Millisecond, poll: time.Millisecond}, sys, seen
}

func fixture(t *testing.T, name string) string {
	t.Helper()
	body, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return string(bytes.ReplaceAll(body, []byte("\r\n"), []byte("\n")))
}

func find(t *testing.T, list []servercare.Package, name string) servercare.Package {
	t.Helper()
	i := slices.IndexFunc(list, func(p servercare.Package) bool { return p.Name == name })
	if i < 0 {
		t.Fatalf("no %s in %s", name, names(list))
	}
	return list[i]
}

func TestParseRealSimulations(t *testing.T) {
	list, removed, err := parse(fixture(t, "upgrade-ubuntu-26.04.txt"))
	if err != nil || len(removed) > 0 || len(list) != 26 {
		t.Fatalf("%d packages, %d removed, %v", len(list), len(removed), err)
	}
	if p := find(t, list, "libc6"); p.From != "2.43-2ubuntu2.7" || p.To != "2.43-2ubuntu2.8" || !p.Security {
		t.Errorf("%+v", p)
	}

	list, removed, err = parse(fixture(t, "upgrade-debian-13.txt"))
	if err != nil || len(removed) > 0 || len(list) != 25 {
		t.Fatalf("%d packages, %d removed, %v", len(list), len(removed), err)
	}
	for _, want := range []servercare.Package{
		{Name: "libc6", From: "2.41-12+deb13u4", To: "2.41-12+deb13u6", Security: true},
		{Name: "zlib1g", From: "1:1.3.dfsg+really1.3.1-1+b1", To: "1:1.3.dfsg+really1.3.1-1+deb13u1", Security: true},
		{Name: "base-files", From: "13.8+deb13u7", To: "13.8+deb13u8"},
		{Name: "systemd", To: "257.13-1~deb13u1"},
		{Name: "postgresql-17", From: "17.11-1.pgdg13+2", To: "17.12-1.pgdg13+1"},
	} {
		if p := find(t, list, want.Name); !same(p, want) || p.Security != want.Security {
			t.Errorf("%+v", p)
		}
	}
	if !slices.IsSortedFunc(list, func(a, b servercare.Package) int { return strings.Compare(a.Name, b.Name) }) {
		t.Error("not sorted")
	}

	// A server with PostgreSQL of PGDG and Docker of Ubuntu, all of them old.
	text := fixture(t, "upgrade-ubuntu-24.04.txt")
	list, removed, err = parse(text)
	if err != nil || len(removed) > 0 || names(list) != "containerd docker.io libjansson4 libnftables1 pgbouncer postgresql-18 postgresql-client-18 postgresql-client-common postgresql-common" {
		t.Fatalf("%s, %d removed, %v", names(list), len(removed), err)
	}
	for _, p := range list {
		if p.Security != (p.Name == "docker.io") {
			t.Errorf("%+v", p)
		}
	}
	if got := keptBack(text); !slices.Equal(got, []string{"dpkg"}) {
		t.Errorf("kept back: %q", got)
	}
}

func TestParse(t *testing.T) {
	list, removed, err := parse("NOTE: nothing\nInst a [1] (2 L:1/s [amd64])\nConf a (2 L:1/s [amd64])\nConf half (3 L:1/s [all])\nRemv old [1:0.9] [b:amd64 ]\nPurg gone [4]\n")
	if err != nil {
		t.Fatal(err)
	}
	if fmt.Sprint(list) != "[{a 1 2 false [] false} {half 3 3 false [] false}]" || fmt.Sprint(removed) != "[{gone 4 0} {old 1:0.9 0}]" {
		t.Errorf("%v %v", list, removed)
	}
	for _, line := range []string{
		"Inst a", "Inst a [1] (2", "Inst -o=x [1] (2 L:1/s [amd64])", "Inst a;id [1] (2 L:1/s [amd64])",
		"Inst a [1] (--force L:1/s [amd64])", "Remv a", "Remv ../a [1]", "Conf A (1 L:1/s [amd64])",
	} {
		if _, _, err := parse(line + "\n"); reasonOf(err) != servercare.FailedPackages {
			t.Errorf("%q went through: %v", line, err)
		}
	}
	// A package server chooses its label, but not which one is the system's.
	for origin, want := range map[string]bool{
		"Ubuntu:24.04/noble-security":                true,
		"Debian-Security:13/stable-security":         true,
		"Debian-Security:12/oldstable-security":      true,
		"UbuntuESMApps:24.04/noble-apps-security":    true,
		"Ubuntu:24.04/noble-updates":                 false,
		"Debian:13.8/stable":                         false,
		"Mine:1/noble-security":                      false,
		"Not Ubuntu:24.04/noble-security":            false,
		"PostgreSQL for Debian/Ubuntu repository:/x": false,
	} {
		list, _, err := parse("Inst a [1] (2 X:1/y, " + origin + " [amd64])\n")
		if err != nil || list[0].Security != want {
			t.Errorf("%s: %v %v", origin, list, err)
		}
	}
}

func TestKeptBack(t *testing.T) {
	text := "Calculating upgrade...\nThe following packages have been kept back:\n  zeta alpha\n  beta:i386\nThe following packages will be upgraded:\n  other\n"
	if got := strings.Join(keptBack(text), " "); got != "alpha beta:i386 zeta" {
		t.Error(got)
	}
	if got := keptBack("nothing"); got == nil || len(got) > 0 {
		t.Errorf("%#v", got)
	}
}

func TestUpdatesMarkWhatRestartsADatabase(t *testing.T) {
	const (
		calm   = "Inst nano [1] (2 Ubuntu:24.04/noble-updates [amd64])\n"
		server = "Inst postgresql-18 [18.6] (18.7 P:noble-pgdg [amd64])\nInst postgresql-18-cron [1.5] (1.6 P:noble-pgdg [amd64])\n"
		engine = "Inst docker.io [24] (29 Ubuntu:24.04/noble-updates [amd64])\nInst libnftables1 (1.0 Ubuntu:24.04/noble-updates [amd64])\n"
	)
	a, sys, _ := newApt(t, answer{part: "policy", text: "nano:\n  Version table:\n     2 500\n        500 http://security.ubuntu.com/ubuntu noble-security/main amd64 Packages\n *** 1 100\n"})
	sys.files[ownPins] = "Package: mine\nPin: version 1\nPin-Priority: 1\n"
	before, asked := sys.program, 0
	sys.program = func(ctx context.Context, out io.Writer, line string) error {
		if !strings.HasSuffix(line, "--with-new-pkgs upgrade") {
			return before(ctx, out, line)
		}
		asked++
		pins := ""
		if strings.Contains(line, "Dir::Etc::Preferences="+pinsFile) {
			pins = sys.files[pinsFile]
			if !strings.Contains(pins, "Package: mine") {
				t.Errorf("the pins of the owner are lost: %s", pins)
			}
		}
		_, _ = io.WriteString(out, calm)
		// With the server held, what needs the new one is kept back too.
		if !strings.Contains(pins, pin("postgresql-18", "18.6", 1001)) {
			_, _ = io.WriteString(out, server)
		}
		if !strings.Contains(pins, pin("docker.io", "24", 1001)) {
			_, _ = io.WriteString(out, engine)
		}
		return nil
	}
	found, err := a.Updates(t.Context())
	if err != nil || asked != 3 {
		t.Fatal(asked, err)
	}
	for name, want := range map[string][]servercare.Service{
		"nano":               nil,
		"postgresql-18":      {servercare.ServicePostgreSQL},
		"postgresql-18-cron": {servercare.ServicePostgreSQL},
		"docker.io":          {servercare.ServiceRedis},
		"libnftables1":       {servercare.ServiceRedis},
	} {
		if p := find(t, found.Packages, name); !slices.Equal(p.Restarts, want) || p.Security != (name == "nano") {
			t.Errorf("%+v", p)
		}
	}
}

func TestNewMajorOfPostgreSQLIsNoUpdate(t *testing.T) {
	a, sys, _ := newApt(t,
		answer{part: "Dir::Etc::Preferences", text: "The following packages have been kept back:\n  postgresql\n"},
		answer{part: "with-new-pkgs upgrade", text: "Inst postgresql-19 (19.0 P:noble-pgdg [amd64])\nInst postgresql [18+295] (19+297 P:noble-pgdg [all])\n"},
	)
	found, err := a.Updates(t.Context())
	if err != nil || len(found.Packages) > 0 || strings.Join(found.HeldBack, " ") != "postgresql" {
		t.Errorf("%+v %v", found, err)
	}
	if sys.files[pinsFile] != pin("postgresql-19", "*", -1) {
		t.Errorf("pins: %s", sys.files[pinsFile])
	}
}

func TestRestarts(t *testing.T) {
	for name, want := range map[string]servercare.Service{
		"postgresql-18": servercare.ServicePostgreSQL, "postgresql-9.6": servercare.ServicePostgreSQL, "postgresql-18:amd64": servercare.ServicePostgreSQL,
		"pgbouncer": servercare.ServicePgBouncer, "docker.io": servercare.ServiceRedis, "containerd": servercare.ServiceRedis, "docker-ce": servercare.ServiceRedis,
		"postgresql": "", "postgresql-client-18": "", "postgresql-common": "", "libpq5": "", "docker-compose-v2": "",
	} {
		if got := restarts(name); want == "" && got != nil || want != "" && !slices.Equal(got, []servercare.Service{want}) {
			t.Errorf("%s: %v", name, got)
		}
	}
}

func TestSecurityOfAnOlderVersion(t *testing.T) {
	a, _, _ := newApt(t, answer{part: "policy", text: fixture(t, "policy-debian-13.txt")})
	list := []servercare.Package{{Name: "openssl", From: "1", To: "2"}, {Name: "postgresql-17", From: "1", To: "2"}, {Name: "zlib1g", From: "1", To: "2"}}
	if err := a.markSecurity(t.Context(), list); err != nil {
		t.Fatal(err)
	}
	// Debian's own 17.12 stands above the installed 17.11 and is a security update.
	if !list[0].Security || !list[1].Security || !list[2].Security {
		t.Errorf("%+v", list)
	}
	a, _, _ = newApt(t, answer{part: "policy", text: "a:\n  Version table:\n     3 500\n        500 http://x noble-updates/main amd64 Packages\n *** 2 500\n        500 http://x noble-security/main amd64 Packages\n     1 500\n        500 http://x noble-security/main amd64 Packages\n"})
	list = []servercare.Package{{Name: "a", From: "2", To: "3"}}
	if err := a.markSecurity(t.Context(), list); err != nil || list[0].Security {
		t.Errorf("the installed one is the last security update: %+v %v", list, err)
	}
}

func TestRefresh(t *testing.T) {
	const own = "Ubuntu|http://archive.ubuntu.com/ubuntu|noble\napt.postgresql.org|https://apt.postgresql.org/pub/repos/apt|noble-pgdg\nOther|http://dead.example/x|stable\n"
	for name, c := range map[string]struct {
		text   string
		err    error
		failed string
	}{
		"good":              {"Hit:1 http://archive.ubuntu.com/ubuntu noble InRelease\n", nil, ""},
		"somebody else's":   {"Hit:1 http://archive.ubuntu.com/ubuntu noble InRelease\nErr:2 http://dead.example/x stable InRelease\n", errors.New("exit 100"), ""},
		"system is silent":  {"Err:1 http://archive.ubuntu.com/ubuntu noble InRelease\nHit:2 http://dead.example/x stable InRelease\n", nil, servercare.FailedOffline},
		"PostgreSQL is":     {"Hit:1 http://archive.ubuntu.com/ubuntu noble InRelease\nErr:2 https://apt.postgresql.org/pub/repos/apt noble-pgdg InRelease\n", nil, servercare.FailedOffline},
		"all are silent":    {"Err:1 http://archive.ubuntu.com/ubuntu noble InRelease\n", nil, servercare.FailedOffline},
		"locked":            {"E: Could not get lock /var/lib/apt/lists/lock. It is held by process 5 (apt-get)\n", errors.New("exit 100"), servercare.FailedBusy},
		"full":              {"E: You don't have enough free space in /var/cache/apt/archives/.\n", errors.New("exit 100"), servercare.FailedNoSpace},
		"settings are lost": {"E: Type 'x' is not known on line 1\n", errors.New("exit 100"), servercare.FailedPackages},
	} {
		a, _, _ := newApt(t, answer{"indextargets", own, nil}, answer{"update", c.text, c.err})
		if err := a.Refresh(t.Context()); reasonOf(err) != c.failed {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestWaitsForAnotherInstallation(t *testing.T) {
	a, sys, _ := newApt(t, answer{part: "install", text: "Inst nano [7.1] (7.2 X:1/y [amd64])\n"})
	var steps []string
	a.step = func(step string) { steps = append(steps, step) }
	sys.busy = 2
	// Long where the wait has to succeed: a test on a busy computer is slow.
	short := a.patience
	a.patience = time.Minute
	if err := a.Install(t.Context(), []servercare.Package{nano}); err != nil {
		t.Fatal(err)
	}
	if strings.Join(steps, ",") != "waiting,waiting," {
		t.Errorf("%q", steps)
	}
	sys.busy, sys.ran, a.patience = -1, nil, short
	if err := a.Install(t.Context(), []servercare.Package{nano}); reasonOf(err) != servercare.FailedBusy || len(sys.ran) > 0 {
		t.Errorf("%v %q", err, sys.ran)
	}
}

func TestInstallNamesExactVersions(t *testing.T) {
	a, sys, seen := newApt(t,
		answer{part: "-s --no-remove install", text: "Inst libc6 [2.39-1] (2.39-2 X:1/y [amd64])\nInst linux-image-6.8.0-52-generic (6.8.0-52.53 X:1/y [amd64])\nInst nano [7.1] (7.2 X:1/y [amd64])\nConf half (1 X:1/y [amd64])\n"},
		answer{part: "install", text: "Setting up nano\n"}, answer{part: "apt-mark showauto", text: "libc6\n"}, answer{part: "apt-mark"})
	want := []servercare.Package{{Name: "half", From: "1", To: "1"}, libc, {Name: "linux-image-6.8.0-52-generic", To: "6.8.0-52.53"}, nano}
	if err := errors.Join(a.Download(t.Context(), want), a.Install(t.Context(), want)); err != nil {
		t.Fatal(err)
	}
	const named = " --no-remove install libc6=2.39-2 linux-image-6.8.0-52-generic=6.8.0-52.53 nano=7.2"
	ends := []string{" -y --download-only" + named, " -s" + named, "apt-mark showauto libc6 nano", " -y --no-download" + named, "apt-mark auto linux-image-6.8.0-52-generic libc6"}
	if len(sys.ran) != len(ends) {
		t.Fatalf("%q", sys.ran)
	}
	for i, end := range ends {
		if !strings.HasSuffix(sys.ran[i], end) {
			t.Error(sys.ran[i])
		}
		for _, option := range []string{"--force-confdef", "--force-confold", "Allow-Downgrades=false", "Upgrade-By-Source-Package=false", "Purge=false", "AutomaticRemove=false"} {
			if !strings.HasPrefix(end, "apt-mark") && !strings.Contains(sys.ran[i], option) {
				t.Errorf("%s is missing: %s", option, sys.ran[i])
			}
		}
	}
	if !strings.Contains(seen.String(), "Setting up nano") {
		t.Error(seen.String())
	}
	if !slices.Contains(aptEnv, "DEBIAN_FRONTEND=noninteractive") || !slices.Contains(aptEnv, "NEEDRESTART_SUSPEND=1") {
		t.Error("apt could ask, or restart services")
	}
}

// Another program can get the lock first, and then apt would do something else.
func TestInstallLooksAgainBeforeEveryTry(t *testing.T) {
	const agreed = "Inst nano [7.1] (7.2 X:1/y [amd64])\n"
	for name, c := range map[string]struct {
		second string
		failed string
		tries  int
	}{
		"still the same":  {agreed, "", 2},
		"one more":        {agreed + "Inst evil (1 X:1/y [amd64])\n", servercare.FailedChanged, 1},
		"another version": {"Inst nano [7.1] (7.3 X:1/y [amd64])\n", servercare.FailedChanged, 1},
		"done by others":  {"", servercare.FailedChanged, 1},
		"a removal":       {agreed + "Remv postgresql-18 [18.6]\n", servercare.FailedChanged, 1},
	} {
		a, sys, _ := newApt(t)
		tries, marked := 0, false
		sys.program = func(_ context.Context, out io.Writer, line string) error {
			switch {
			case strings.Contains(line, " -s ") && tries == 0:
				_, _ = io.WriteString(out, agreed)
			case strings.Contains(line, " -s "):
				_, _ = io.WriteString(out, c.second)
			case strings.HasPrefix(line, "apt-mark showauto "):
				_, _ = io.WriteString(out, "nano\n")
			case strings.HasPrefix(line, "apt-mark "):
				marked = true
			default:
				if tries++; tries == 1 {
					_, _ = io.WriteString(out, "E: Could not get lock /var/lib/dpkg/lock-frontend\n")
					return errors.New("exit 100")
				}
			}
			return nil
		}
		if err := a.Install(t.Context(), []servercare.Package{nano}); reasonOf(err) != c.failed || tries != c.tries {
			t.Errorf("%s: %d tries, %v", name, tries, err)
		}
		// Whoever was faster may have chosen the package by hand.
		if marked != (c.failed == "") {
			t.Errorf("%s: marked = %v", name, marked)
		}
	}
}

// Nothing was installed, and meanwhile somebody else can have chosen the package by hand.
func TestInstallMarksNothingWhenAnotherProgramHoldsTheLock(t *testing.T) {
	for _, where := range []string{"in apt itself", "before the next try"} {
		a, sys, _ := newApt(t)
		marked := false
		sys.program = func(_ context.Context, out io.Writer, line string) error {
			switch {
			case strings.Contains(line, " -s "):
				_, _ = io.WriteString(out, "Inst nano [7.1] (7.2 X:1/y [amd64])\n")
			case strings.HasPrefix(line, "apt-mark showauto "):
				_, _ = io.WriteString(out, "nano\n")
			case strings.HasPrefix(line, "apt-mark "):
				marked = true
			default:
				if where != "in apt itself" {
					sys.busy = -1
				}
				_, _ = io.WriteString(out, "E: Could not get lock /var/lib/dpkg/lock-frontend\n")
				return errors.New("exit 100")
			}
			return nil
		}
		if err := a.Install(t.Context(), []servercare.Package{nano}); reasonOf(err) != servercare.FailedBusy || marked {
			t.Errorf("%s: marked = %v, %v", where, marked, err)
		}
	}
}

func TestResolveRefusesARemoval(t *testing.T) {
	a, _, _ := newApt(t, answer{part: "install", text: "Remv postgresql-18 [18.6]\nInst nano [7.1] (7.2 X:1/y [amd64])\n"})
	if _, err := a.Resolve(t.Context(), []servercare.Package{nano}); reasonOf(err) != servercare.FailedPackages {
		t.Error(err)
	}
}

const (
	installedText = "nano:amd64|7.1|280|installed|no|no|standard\npgbouncer|1.26|900|installed|no|no|optional\nlibevent|2|100|installed|no|no|optional\nperl-base|5|700|installed|yes|no|required\nlinux-image-6.8.0-40-generic|6.8.0-40.40|1000|installed|no|no|optional\n"
	showText      = "Package: nano\nSize: 1000000\nInstalled-Size: 2000\n\nPackage: linux-image-6.8.0-52-generic\nSize: 15000000\nInstalled-Size: 14000\n"
)

func TestFits(t *testing.T) {
	kernel := servercare.Package{Name: "linux-image-6.8.0-52-generic", To: "6.8.0-52.53"}
	for _, c := range []struct {
		free   int64
		all    []servercare.Package
		failed string
	}{
		{10 << 30, []servercare.Package{nano, kernel}, ""},
		{230 << 20, []servercare.Package{nano}, servercare.FailedNoSpace},
		{400 << 20, []servercare.Package{nano, kernel}, servercare.FailedNoSpace}, // the start files of a kernel
		{0, []servercare.Package{{Name: "half", From: "1", To: "1"}}, ""},
	} {
		a, sys, _ := newApt(t, answer{part: "show", text: showText}, answer{part: "print-architecture", text: "amd64\n"}, answer{part: "-W", text: installedText})
		sys.free = c.free
		if err := a.Fits(t.Context(), c.all); reasonOf(err) != c.failed {
			t.Errorf("%d MB for %s: %v", c.free>>20, names(c.all), err)
		}
	}
}

func TestUnusedKeepsWhatTheServerNeeds(t *testing.T) {
	base := []answer{{part: "print-architecture", text: "amd64\n"}, {part: "-W", text: installedText}}
	simple := "Remv nano [7.1]\nRemv linux-image-6.8.0-40-generic [6.8.0-40.40]\n"
	a, sys, _ := newApt(t, append(base,
		answer{part: marksFile, text: simple},
		answer{part: "autoremove", text: simple + "Remv pgbouncer [1.26]\nRemv libevent [2]\n"})...)
	sys.files[autoMarks] = "Package: pgbouncer\nArchitecture: amd64\nAuto-Installed: 1\n\nPackage: nano\nArchitecture: amd64\nAuto-Installed: 1\n\n"
	list, err := a.Unused(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if fmt.Sprint(list) != "[{linux-image-6.8.0-40-generic 6.8.0-40.40 1024000} {nano 7.1 286720}]" {
		t.Errorf("%v", list)
	}
	if marks := sys.files[marksFile]; strings.Contains(marks, "pgbouncer") || !strings.Contains(marks, "Package: nano") {
		t.Error(marks)
	}

	for _, name := range []string{
		"postgresql-18", "postgresql-common", "pgbouncer", "libpq5", "docker.io", "containerd", "runc", "cloudflared", "certbot", "python3-certbot-dns-cloudflare",
		"openssh-server", "sudo", "ufw", "linux-image-6.8.0-51-generic", "linux-modules-extra-6.8.0-51-generic", "perl-base",
	} {
		a, _, _ := newApt(t, append(base, answer{part: "autoremove", text: "Remv " + name + " [1]\n"})...)
		a.sys.(*fakeSystem).files[autoMarks] = ""
		if list, err := a.Unused(t.Context()); reasonOf(err) != servercare.FailedPackages {
			t.Errorf("%s would be removed: %v %v", name, list, err)
		}
	}
}

// What was unused when the owner looked can be needed after the wait for another
// program. dpkg gets the names and takes nothing along, and nobody comes between.
func TestRemoveDoesNoMoreThanAsked(t *testing.T) {
	for name, c := range map[string]struct {
		list   []unused
		now    string // what apt calls unused by then
		failed string
	}{
		"the same":             {[]unused{{Name: "nano", Version: "7.1"}}, "Remv nano [7.1]\n", ""},
		"one more is unused":   {[]unused{{Name: "nano", Version: "7.1"}}, "Remv nano [7.1]\nRemv ed [1]\n", ""},
		"needed by now":        {[]unused{{Name: "ed", Version: "1"}, {Name: "nano", Version: "7.1"}}, "Remv ed [1]\n", servercare.FailedChanged},
		"another version":      {[]unused{{Name: "nano", Version: "7.1"}}, "Remv nano [7.2]\n", servercare.FailedChanged},
		"nothing is unused":    {[]unused{{Name: "nano", Version: "7.1"}}, "", servercare.FailedChanged},
		"PostgreSQL":           {[]unused{{Name: "postgresql-18", Version: "18.6"}}, "Remv postgresql-18 [18.6]\n", servercare.FailedPackages},
		"apt says odd things":  {[]unused{{Name: "nano", Version: "7.1"}}, "Remv nano [7.1]\nRemv something odd\n", servercare.FailedPackages},
		"dpkg says it is used": {[]unused{{Name: "refused", Version: "1"}}, "Remv refused [1]\n", servercare.FailedPackages},
	} {
		a, sys, _ := newApt(t)
		sys.files[autoMarks] = ""
		sys.busy, a.patience = 2, time.Minute
		var removed string
		sys.program = func(_ context.Context, out io.Writer, line string) error {
			if sys.held != 1 || sys.busy != 0 {
				t.Errorf("%s: %s without the lock", name, line)
			}
			names, removes := strings.CutPrefix(line, "dpkg --remove ")
			switch {
			case removes && names == "refused":
				_, _ = io.WriteString(out, "dpkg: dependency problems prevent removal of refused:\n")
				return errors.New("exit 1")
			case removes:
				removed = names
			case strings.Contains(line, "autoremove"):
				_, _ = io.WriteString(out, c.now)
			case strings.HasPrefix(line, "apt-get"):
				t.Errorf("%s: %s", name, line)
			}
			return nil
		}
		err := a.Remove(t.Context(), c.list)
		if reasonOf(err) != c.failed || (removed == "nano") != (c.failed == "") || sys.held != 0 {
			t.Errorf("%s: removed %q, %v", name, removed, err)
		}
	}

	a, sys, _ := newApt(t)
	sys.busy = -1
	if err := a.Remove(t.Context(), []unused{{Name: "nano", Version: "7.1"}}); reasonOf(err) != servercare.FailedBusy || len(sys.ran) > 0 {
		t.Errorf("%v %q", err, sys.ran)
	}
}

func TestDownloadsAreTidiedUp(t *testing.T) {
	a, sys, _ := newApt(t)
	sys.files[archives+"/old_1_amd64.deb"], sys.files[archives+"/lock"] = "1", ""
	sys.program = func(context.Context, io.Writer, string) error {
		sys.files[archives+"/nano_7.2_amd64.deb"] = "22"
		return nil
	}
	if err := a.Download(t.Context(), []servercare.Package{nano}); err != nil {
		t.Fatal(err)
	}
	a.Tidy()
	if sys.Exists(archives+"/nano_7.2_amd64.deb") || !sys.Exists(archives+"/old_1_amd64.deb") {
		t.Error("the wrong files are left")
	}
	files, err := a.Downloads()
	if err != nil || len(files) != 1 {
		t.Fatalf("%v %v", files, err)
	}
	if n, bytes, err := a.RemoveDownloads(t.Context(), files); n != 1 || bytes != 1 || err != nil || !sys.Exists(archives+"/lock") {
		t.Errorf("%d files, %d bytes, %v", n, bytes, err)
	}
	sys.busy = 1 // the archive lock is taken right after dpkg's was free
	a.patience = 0
	if _, _, err := a.RemoveDownloads(t.Context(), files); reasonOf(err) != servercare.FailedBusy {
		t.Error(err)
	}
}

func TestInterruptedDpkg(t *testing.T) {
	a, sys, seen := newApt(t, answer{part: "upgrade", text: "Conf nano (7.2 X:1/y [amd64])\n"}, answer{part: "policy"})
	found, err := a.Updates(t.Context())
	if err != nil || sys.did("--set-selections") {
		t.Fatalf("%v %q", err, sys.ran)
	}
	if p := find(t, found.Packages, "nano"); p.From != "7.2" || p.To != "7.2" {
		t.Errorf("%+v", p)
	}
	sys.files[dpkgJournal+"/0001"] = "Package: nano\n"
	if _, err = a.Updates(t.Context()); err != nil || !sys.did("dpkg --set-selections") || !strings.Contains(seen.String(), "cut short") {
		t.Errorf("%v %q %s", err, sys.ran, seen)
	}
}

func TestAutomatic(t *testing.T) {
	for text, want := range map[string]bool{
		"APT::Periodic::Unattended-Upgrade \"1\";\n":                                 true,
		"APT::Periodic::Unattended-Upgrade \"0\";\n":                                 false,
		"APT::Periodic::Enable \"0\";\nAPT::Periodic::Unattended-Upgrade \"1\";\n":   false,
		"APT::Periodic::Update-Package-Lists \"1\";\nAPT::Architecture \"amd64\";\n": false,
	} {
		a, sys, _ := newApt(t, answer{part: "dump", text: text})
		sys.files["/usr/bin/unattended-upgrade"] = ""
		if a.Automatic(t.Context()) != want {
			t.Errorf("%q: %v", text, !want)
		}
	}
}
