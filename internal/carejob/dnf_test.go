package carejob

import (
	"context"
	"errors"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/SSujitX/redgres/internal/hostsystem"
	"github.com/SSujitX/redgres/internal/servercare"
)

// ended is a program that ended with this code.
type ended int

func (e ended) Error() string { return fmt.Sprint("exit status ", int(e)) }
func (e ended) ExitCode() int { return int(e) }

// newDnf answers a verb of dnf.py, or another program, with the text of the first
// key that the command begins with.
func newDnf(t *testing.T, answers ...answer) (*dnf, *fakeSystem, *strings.Builder) {
	t.Helper()
	sys := newFakeSystem()
	sys.family, sys.kernel = hostsystem.RHEL, "5.14.0-570.el9.x86_64"
	sys.program = func(_ context.Context, out io.Writer, line string) error {
		line = strings.Replace(line, "platform-python -I -u -c "+dnfScript+" ", "", 1)
		sys.ran[len(sys.ran)-1] = line
		for _, a := range answers {
			if strings.HasPrefix(line, a.part) {
				_, _ = io.WriteString(out, a.text)
				return a.err
			}
		}
		t.Errorf("nobody expected %s", line)
		return nil
	}
	seen := &strings.Builder{}
	return &dnf{sys: sys, out: seen, step: func(string) {}, patience: 20 * time.Millisecond, poll: time.Millisecond}, sys, seen
}

var (
	glibc  = servercare.Package{Name: "glibc", From: "2.34-1.el9", To: "2.34-2.el9", Security: true}
	pg18   = servercare.Package{Name: "postgresql18-server", From: "18.6-1PGDG.rhel9", To: "18.7-1PGDG.rhel9", Restarts: []servercare.Service{servercare.ServicePostgreSQL}}
	newLib = servercare.Package{Name: "libnew", To: "1:3.0~rc1-1.el9"}
)

const offered = `{"packages": [
 {"name": "glibc", "from": "2.34-1.el9", "to": "2.34-2.el9", "security": true, "download": 1, "bytes": 2, "was": 3, "restarts": []},
 {"name": "libnew", "from": "", "to": "1:3.0~rc1-1.el9", "security": false, "download": 1, "bytes": 2, "was": 0, "restarts": []},
 {"name": "postgresql18-server", "from": "18.6-1PGDG.rhel9", "to": "18.7-1PGDG.rhel9", "security": false, "download": 1, "bytes": 2, "was": 3, "restarts": ["postgresql"]}
], "held": ["nano"]}`

// oneLine is how dnf.py prints it.
func oneLine(text string) string { return strings.ReplaceAll(text, "\n", "") + "\n" }

func TestDnfUpdates(t *testing.T) {
	d, sys, _ := newDnf(t, answer{part: "updates", text: "a warning of a plugin\n" + oneLine(offered)})
	found, err := d.Updates(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if want := []servercare.Package{glibc, newLib, pg18}; fmt.Sprint(found.Packages) != fmt.Sprint(want) || strings.Join(found.HeldBack, " ") != "nano" {
		t.Errorf("%+v", found)
	}
	for _, service := range []string{"postgresql=", "pgbouncer=", "redis="} {
		if !strings.Contains(sys.ran[0], service) {
			t.Errorf("%s is not asked for: %s", service, sys.ran[0])
		}
	}
}

func TestDnfRefusesAnAnswerItDoesNotKnow(t *testing.T) {
	row := func(name, from, to string) string {
		return fmt.Sprintf(`{"packages":[{"name":%q,"from":%q,"to":%q}],"held":[]}`, name, from, to)
	}
	for _, text := range []string{
		"", "Nothing to do.\n", "{}x", `{"packages":[],"held":[],"more":1}`, `{"packages":[],"held":["--setopt=x"]}`,
		row("-y", "1-1", "2-1"), row("a b", "1-1", "2-1"), row("a;id", "1-1", "2-1"), row("a=b", "1-1", "2-1"), row("", "1-1", "2-1"),
		row("a", "1-1", ""), row("a", "1 1", "2-1"), row("a", "1-1", "2\n1"), row("a", "1-1", "../2"),
	} {
		d, _, _ := newDnf(t, answer{part: "updates", text: text})
		if found, err := d.Updates(t.Context()); reasonOf(err) != servercare.FailedPackages {
			t.Errorf("%q went through: %+v %v", text, found, err)
		}
	}
}

func TestDnfRestarts(t *testing.T) {
	for name, want := range map[string]servercare.Service{
		"postgresql18-server": servercare.ServicePostgreSQL, "postgresql17-server": servercare.ServicePostgreSQL, "postgresql-server": servercare.ServicePostgreSQL,
		"pgbouncer": servercare.ServicePgBouncer, "docker-ce": servercare.ServiceRedis, "containerd.io": servercare.ServiceRedis,
		"postgresql18": "", "postgresql18-libs": "", "postgresql18-contrib": "", "docker-ce-cli": "", "docker-compose-plugin": "", "containerdXio": "",
	} {
		var got servercare.Service
		for _, r := range dnfRestarts {
			if regexp.MustCompile(`^(?:` + r.names + `)$`).MatchString(name) {
				got = r.service
			}
		}
		if got != want {
			t.Errorf("%s: %q", name, got)
		}
	}
}

func TestDnfInstallsWhatTheOwnerSaw(t *testing.T) {
	const all = `[{"name":"glibc","from":"2.34-1.el9","to":"2.34-2.el9"},{"name":"libnew","from":"","to":"1:3.0~rc1-1.el9"}]`
	want := []servercare.Package{glibc, newLib}
	d, sys, seen := newDnf(t, answer{part: "resolve", text: all}, answer{part: "download", text: "Downloaded glibc\n"}, answer{part: "install", text: "Upgrading glibc\n"})
	if err := d.Install(t.Context(), want); err == nil || len(sys.ran) > 0 {
		t.Errorf("nobody asked what it does: %q", sys.ran)
	}
	if _, err := d.Resolve(t.Context(), want); err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(d.Download(t.Context(), want), d.Install(t.Context(), want)); err != nil {
		t.Fatal(err)
	}
	// Named, dnf would take a new package for a wish of the owner. It stands in the
	// second list with its version: that and nothing else may happen.
	for i, want := range []string{
		"download glibc=2.34-2.el9",
		"install glibc=2.34-2.el9 -- glibc=2.34-1.el9=2.34-2.el9 libnew==1:3.0~rc1-1.el9",
	} {
		if sys.ran[i+1] != want {
			t.Errorf("%q", sys.ran[i+1])
		}
	}
	if text := seen.String(); !strings.Contains(text, "Upgrading glibc") || strings.Contains(text, "import dnf") || strings.Contains(text, "--") {
		t.Error(text)
	}
}

func TestDnfSaysWhyItFailed(t *testing.T) {
	for code, want := range map[error]string{
		ended(dnfBusy): servercare.FailedBusy, ended(dnfChanged): servercare.FailedChanged, ended(dnfOffline): servercare.FailedOffline, ended(dnfFull): servercare.FailedNoSpace,
		ended(1): servercare.FailedPackages, errors.New("no such file"): servercare.FailedPackages,
	} {
		d, _, seen := newDnf(t, answer{part: "", text: "the reason\n", err: code})
		if err := d.Refresh(t.Context()); reasonOf(err) != want {
			t.Errorf("%v: %v", code, err)
		}
		if _, err := d.Updates(t.Context()); reasonOf(err) != want || strings.Count(seen.String(), "the reason") < 2 {
			t.Errorf("%v: %v, %s", code, err, seen)
		}
	}
}

func TestDnfWaits(t *testing.T) {
	d, sys, _ := newDnf(t, answer{part: "install"})
	d.resolved = map[string][]servercare.Package{"glibc=2.34-2.el9": {glibc}}
	var steps []string
	d.step = func(step string) { steps = append(steps, step) }
	sys.busy = 2
	// Long where the wait has to succeed: a test on a busy computer is slow.
	short := d.patience
	d.patience = time.Minute
	if err := d.Install(t.Context(), []servercare.Package{glibc}); err != nil || strings.Join(steps, ",") != "waiting,waiting," {
		t.Errorf("%v %q", err, steps)
	}
	for _, lock := range []string{dnfRunLock, dnfDownloadLock} {
		sys.files[lock], sys.files["/proc/77"], sys.ran = "77", "", nil
		d.patience = short
		if err := d.Install(t.Context(), []servercare.Package{glibc}); reasonOf(err) != servercare.FailedBusy || len(sys.ran) > 0 {
			t.Errorf("%s: %v %q", lock, err, sys.ran)
		}
		// Left behind by a process that is gone.
		delete(sys.files, "/proc/77")
		if err := d.Idle(t.Context()); err != nil {
			t.Error(err)
		}
		delete(sys.files, lock)
	}

	// Another program was quicker once.
	d.patience = time.Minute
	n := 0
	sys.program = func(context.Context, io.Writer, string) error {
		if n++; n == 1 {
			return ended(dnfBusy)
		}
		return nil
	}
	if err := d.Install(t.Context(), []servercare.Package{glibc}); err != nil || n != 2 {
		t.Errorf("%d tries: %v", n, err)
	}
}

func TestDnfFits(t *testing.T) {
	const kernel = `[{"name":"kernel-core","from":"5.14.0-1.el9","to":"5.14.0-2.el9","download":20000000,"bytes":60000000,"was":0}]`
	const small = `[{"name":"glibc","from":"1-1","to":"2-1","download":2000000,"bytes":6000000,"was":5000000}]`
	for _, c := range []struct {
		free         int64
		text, failed string
	}{
		{10 << 30, kernel, ""},
		{230 << 20, small, ""},
		{205 << 20, small, servercare.FailedNoSpace},
		{400 << 20, kernel, servercare.FailedNoSpace}, // the start files of a kernel
		{0, `[]`, ""},
		{10 << 30, `[{"name":"a","to":"1-1","download":-5}]`, servercare.FailedPackages},
	} {
		d, sys, _ := newDnf(t, answer{part: "resolve", text: c.text})
		sys.free = c.free
		if err := d.Fits(t.Context(), []servercare.Package{glibc}); reasonOf(err) != c.failed {
			t.Errorf("%d MB for %s: %v", c.free>>20, c.text, err)
		}
	}
}

func TestDnfUnused(t *testing.T) {
	const old = "kernel-core-5.14.0-503.el9.x86_64"
	d, sys, _ := newDnf(t,
		answer{part: "unused", text: `[{"name":"cowsay","version":"3.7-1.el9","bytes":100},{"name":"` + old + `","version":"5.14.0-503.el9","bytes":200}]`},
		answer{part: "remove", text: "Erasing\n"})
	list, err := d.Unused(t.Context())
	if err != nil || fmt.Sprint(list) != "[{cowsay 3.7-1.el9 100} {"+old+" 5.14.0-503.el9 200}]" {
		t.Fatalf("%v %v", list, err)
	}
	if want := "unused 5.14.0-570.el9.x86_64 " + dnfKept; sys.ran[0] != want {
		t.Error(sys.ran[0])
	}
	if err := d.Remove(t.Context(), list); err != nil || sys.ran[1] != "remove 5.14.0-570.el9.x86_64 "+dnfKept+" cowsay=3.7-1.el9 "+old+"=5.14.0-503.el9" {
		t.Errorf("%v %q", err, sys.ran)
	}

	stays := regexp.MustCompile(`^(?:` + dnfKept + `)$`)
	for _, name := range []string{
		"postgresql18-server", "postgresql18-libs", "pgbouncer", "docker-ce", "containerd.io", "container-selinux", "certbot", "python3-certbot-dns-cloudflare",
		"openssh-server", "sudo", "firewalld", "python3-firewall", "grub2-efi-x64", "shim-x64", "dracut", "lvm2", "selinux-policy-targeted", "NetworkManager",
		"dnf-automatic", "epel-release", "qemu-guest-agent", "xfsprogs", "logrotate", "glibc-langpack-en", "util-linux-core",
	} {
		if !stays.MatchString(name) {
			t.Errorf("%s could be called unused", name)
		}
	}
	for _, name := range []string{"cowsay", "libevent", "perl-libs", "nginx", "kernel-core"} {
		if stays.MatchString(name) {
			t.Errorf("%s never goes", name)
		}
	}
}

func TestDnfDownloads(t *testing.T) {
	const base = dnfCache + "/baseos-522ed8e2b2f761ff"
	d, sys, _ := newDnf(t)
	sys.files[base+"/packages/old-1-1.el9.x86_64.rpm"], sys.files[base+"/repodata/primary.xml.gz"], sys.files[dnfCache+"/baseos.solv"] = "1", "", ""
	sys.program = func(context.Context, io.Writer, string) error {
		sys.files[base+"/packages/glibc-2.34-2.el9.x86_64.rpm"] = "22"
		return nil
	}
	if err := d.Download(t.Context(), []servercare.Package{glibc}); err != nil {
		t.Fatal(err)
	}
	d.Tidy()
	if sys.Exists(base+"/packages/glibc-2.34-2.el9.x86_64.rpm") || !sys.Exists(base+"/packages/old-1-1.el9.x86_64.rpm") {
		t.Error("the wrong files are left")
	}
	files, err := d.Downloads()
	if err != nil || len(files) != 1 {
		t.Fatalf("%v %v", files, err)
	}
	if entry, _ := (leftovers{downloads: files}).describe(servercare.PartDownloads); entry.Items[0] != "old-1-1.el9.x86_64.rpm" {
		t.Errorf("%q", entry.Items)
	}
	if n, bytes, err := d.RemoveDownloads(t.Context(), files); n != 1 || bytes != 1 || err != nil || !sys.Exists(dnfCache+"/baseos.solv") {
		t.Errorf("%d files, %d bytes, %v", n, bytes, err)
	}
}

func TestDnfAutomatic(t *testing.T) {
	const on, off = "ActiveState=active\n", "ActiveState=inactive\n"
	for _, c := range []struct {
		always, timer, settings string
		want                    bool
	}{
		{on, off, "", true},
		{off, on, "[commands]\napply_updates = yes\n", true},
		{off, on, "[commands]\napply_updates=True\n", true},
		{off, on, "[commands]\n# apply_updates = yes\napply_updates = no\n", false},
		{off, off, "[commands]\napply_updates = yes\n", false},
		{off, on, "", false},
		{"", "", "[commands]\napply_updates = yes\n", false},
	} {
		d, sys, _ := newDnf(t, answer{part: "systemctl show --property=ActiveState dnf-automatic-install.timer", text: c.always}, answer{part: "systemctl", text: c.timer})
		if c.settings != "" {
			sys.files[dnfAutomatic] = c.settings
		}
		if d.Automatic(t.Context()) != c.want {
			t.Errorf("%+v", c)
		}
	}
}

func TestDnfReboot(t *testing.T) {
	const (
		needed  = "Core libraries or services have been updated since boot-up:\n  * glibc\n  * kernel-core\n  * <b>\n\nReboot is required to fully utilize these updates.\nMore information: https://access.redhat.com/solutions/27943\n"
		fine    = "No core libraries or services have been updated since boot-up.\nReboot should not be necessary.\n"
		missing = "No such command: needs-restarting. Please use /usr/bin/dnf --help\n"
		now     = "kernel-core-5.14.0-570.el9.x86_64            Thu Dec 24 02:00:00 2026\n"
		next    = "kernel-core-5.14.0-611.el9.x86_64            Thu Dec 24 03:00:00 2026\n"
	)
	for _, c := range []struct {
		plugin, kernels, names string
		want                   bool
	}{
		{needed, "", "glibc kernel-core", true},
		{fine, next + now, "", false},
		{missing, next + now, "kernel-core", true},
		{missing, now, "", false},
		{missing, next, "", false}, // a kernel that rpm does not know runs, as in a container
		{missing, "package kernel-core is not installed\n", "", false},
	} {
		d, _, _ := newDnf(t, answer{"dnf -C -q needs-restarting -r", c.plugin, ended(1)}, answer{"rpm -q --last kernel-core", c.kernels, nil})
		if got, names := d.Reboot(t.Context()); got != c.want || strings.Join(names, " ") != c.names {
			t.Errorf("%q: %v %q", c.plugin+c.kernels, got, names)
		}
	}
}

func TestJobKnowsTheSystem(t *testing.T) {
	sys := newFakeSystem()
	sys.files[aptGet], sys.files[dnfProgram], sys.files[dnfPython] = "", "", ""
	if _, ok := New(sys, nil).packages.(*apt); !ok {
		t.Error("no apt on Debian")
	}
	sys.family = hostsystem.RHEL
	job := New(sys, nil)
	if _, ok := job.packages.(*dnf); !ok {
		t.Error("no dnf on AlmaLinux")
	}
	if unit := job.unit(servercare.ServicePostgreSQL); unit != "postgresql-18.service" {
		t.Error(unit)
	}
	delete(sys.files, dnfProgram)
	if New(sys, nil).packages != nil {
		t.Error("a package manager of another system")
	}
}

func TestDnfScriptHasEveryVerb(t *testing.T) {
	for _, verb := range []string{"refresh", "updates", "resolve", "download", "install", "count", "unused", "remove"} {
		if !regexp.MustCompile(`(?m)^def ` + verb + `\(base`).MatchString(dnfScript) {
			t.Errorf("dnf.py has no %s", verb)
		}
	}
	// Each of these is a promise: an update removes nothing, takes nothing from
	// another maker and leaves old kernels to the clean-up; a removal takes only what
	// was named.
	for _, line := range []string{"conf.obsoletes = False", "conf.allow_vendor_change = False", "conf.installonly_limit = 0", "conf.clean_requirements_on_remove = False", "conf.exit_on_lock = True"} {
		if !strings.Contains(dnfScript, "    "+line) {
			t.Errorf("dnf.py lost %q", line)
		}
	}
	if slices.Contains(strings.Split(dnfScript, "\n"), "\r") || len(dnfScript) > 100<<10 {
		t.Error("too long for one argument of a program")
	}
}
