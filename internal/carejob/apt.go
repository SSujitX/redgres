package carejob

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/SSujitX/redgres/internal/hostsystem"
	"github.com/SSujitX/redgres/internal/pgextensions"
	"github.com/SSujitX/redgres/internal/servercare"
)

const (
	aptGet    = "/usr/bin/apt-get"
	aptCache  = "/usr/bin/apt-cache"
	aptConfig = "/usr/bin/apt-config"
	aptMark   = "/usr/bin/apt-mark"
	dpkg      = "/usr/bin/dpkg"
	dpkgQuery = "/usr/bin/dpkg-query"

	dpkgLock    = "/var/lib/dpkg/lock-frontend"
	aptLists    = "/var/lib/apt/lists"
	listsLock   = aptLists + "/lock"
	archives    = "/var/cache/apt/archives"
	archiveLock = archives + "/lock"
	// dpkg writes here while it works. What is left belongs to a run that was cut
	// short.
	dpkgJournal = "/var/lib/dpkg/updates"
	autoMarks   = "/var/lib/apt/extended_states"
	ownPins     = "/etc/apt/preferences"

	pinsFile  = servercare.Dir + "/apt-preferences"
	marksFile = servercare.Dir + "/apt-marks"

	refreshTime  = 4 * time.Minute
	questionTime = 2 * time.Minute
	downloadTime = time.Hour
	installTime  = 2 * time.Hour

	// spareSpace stays free for the databases while packages are installed.
	spareSpace = 200 << 20
	// bootSpace is what a kernel and its first file system take.
	bootSpace = 250 << 20
)

type apt struct {
	sys  System
	out  io.Writer         // what the owner may read
	step func(step string) // says what is going on; an empty step means the one from before

	patience time.Duration // how long to wait for another program that installs packages
	poll     time.Duration
	fetched  []File
}

var aptEnv = []string{
	"PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin",
	// Every answer that is read here is an English one.
	"LC_ALL=C.UTF-8",
	"HOME=/root",
	"DEBIAN_FRONTEND=noninteractive",
	"APT_LISTCHANGES_FRONTEND=none",
	// Without these needrestart would restart services on its own.
	"NEEDRESTART_SUSPEND=1",
	"NEEDRESTART_MODE=l",
	// Changed settings files stay as they are, those that ucf looks after too.
	"UCF_FORCE_CONFFOLD=1",
}

// aptOptions come first and win over what apt.conf says.
var aptOptions = []string{
	"-q",
	"-o", "Dpkg::Use-Pty=false",
	"-o", "Dpkg::Options::=--force-confdef",
	"-o", "Dpkg::Options::=--force-confold",
	"-o", "APT::Install-Recommends=false",
	"-o", "APT::Get::Show-User-Simulation-Note=false",
	"-o", "APT::Get::Allow-Downgrades=false",
	// apt 3 would add the server of PostgreSQL to an update of its client.
	"-o", "APT::Get::Upgrade-By-Source-Package=false",
	// An update removes nothing, and a removal leaves the settings.
	"-o", "APT::Get::AutomaticRemove=false",
	"-o", "APT::Get::Purge=false",
	"-o", "Acquire::Retries=2",
	"-o", "Acquire::http::Timeout=20",
	"-o", "Acquire::https::Timeout=20",
}

const (
	nameExpr    = `[a-z0-9][a-z0-9+.-]{0,127}(?::[a-z0-9-]{1,32})?`
	versionExpr = `[0-9A-Za-z][0-9A-Za-z.+:~-]{0,127}`
)

var (
	packageName = regexp.MustCompile(`^` + nameExpr + `$`)

	// Inst libc6 [2.39-0ubuntu8.5] (2.39-0ubuntu8.6 Ubuntu:24.04/noble-updates, Ubuntu:24.04/noble-security [amd64]) [mount:amd64 ]
	instLine = regexp.MustCompile(`^(Inst|Conf) (` + nameExpr + `)(?: \[(` + versionExpr + `)\])? \((` + versionExpr + `)(?: (.*))? \[[a-z0-9-]+\]\)(?: \[.*\])*$`)
	remvLine = regexp.MustCompile(`^(?:Remv|Purg) (` + nameExpr + `) \[(` + versionExpr + `)\](?: \[.*\])*$`)

	// The label and the suite of a source of security updates.
	securityOrigin = regexp.MustCompile(`^(?:Ubuntu|UbuntuESM|UbuntuESMApps|Debian-Security|Debian):[0-9.]*/[a-z0-9-]+-security$`)
	// 500 http://security.ubuntu.com/ubuntu noble-security/main amd64 Packages
	securitySource = regexp.MustCompile(`^\s+-?\d+ \S+ [a-z]+-security/\S+ \S+ Packages$`)

	serverPackage = regexp.MustCompile(`^postgresql-[0-9]+(?:\.[0-9]+)?$`)

	lockedText  = regexp.MustCompile(`(?i)could not get lock|unable to (?:acquire|lock)|locked by another process`)
	spaceText   = regexp.MustCompile(`(?i)no space left on device|enough free space`)
	offlineText = regexp.MustCompile(`(?i)failed to fetch|unable to fetch|could not resolve|temporary failure|could not connect|connection timed out|connection failed`)
	// What apt says when its lists have no such package, no version of it that can be
	// installed, or not all that it needs, or only with another package gone.
	notOfferedText = regexp.MustCompile(`(?m)^(?:E|Error): (?:Unable to locate package |Package '[^']*' has no installation candidate|Unable to correct problems|Unable to satisfy dependencies|Packages need to be removed)`)

	// Get:3 http://apt.postgresql.org/pub/repos/apt noble-pgdg/main amd64 postgresql-18-pgvector amd64 0.8.1-1.pgdg24.04+1 [271 kB]
	aptFetched = regexp.MustCompile(`^Get:[0-9]+ `)
	// Setting up postgresql-18-pgvector (0.8.1-1.pgdg24.04+1) ...
	aptSetUp = regexp.MustCompile(`^Setting up \S+ \(\S+\) \.\.\.`)
)

// restarts names the services that go down while a package is installed. The
// scripts of PostgreSQL and Docker stop them; containerd belongs to Docker.
func restarts(name string) []servercare.Service {
	name, _, _ = strings.Cut(name, ":")
	switch {
	case serverPackage.MatchString(name):
		return []servercare.Service{servercare.ServicePostgreSQL}
	case name == "pgbouncer":
		return []servercare.Service{servercare.ServicePgBouncer}
	case slices.Contains([]string{"docker.io", "docker-ce", "moby-engine", "containerd", "containerd.io", "moby-containerd", "redis-server", "valkey-server"}, name):
		return []servercare.Service{servercare.ServiceRedis}
	}
	return nil
}

func (a *apt) Refresh(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, refreshTime)
	defer cancel()
	text, err := a.do(ctx, listsLock, nil, "update")
	// apt goes on without the servers that do not answer and calls that a success.
	var dead []string
	answered := false
	for line := range strings.Lines(text) {
		f := strings.Fields(line)
		if len(f) < 3 {
			continue
		}
		switch kind, _, _ := strings.Cut(f[0], ":"); kind {
		case "Hit", "Get":
			answered = true
		case "Err":
			dead = append(dead, strings.TrimSuffix(f[1], "/")+"|"+f[2])
		}
	}
	switch {
	case reasonOf(err) == servercare.FailedBusy || reasonOf(err) == servercare.FailedNoSpace:
		return err
	case !answered && (len(dead) > 0 || ctx.Err() != nil):
		return fail(servercare.FailedOffline, errors.New("no package server answered"))
	case len(dead) > 0:
		// A dead server that somebody added must not keep this one from its security
		// updates. The console would call old lists of the system itself up to date.
		own, askErr := a.ownSources(ctx)
		if askErr != nil {
			return askErr
		}
		for _, source := range dead {
			if slices.Contains(own, source) {
				return fail(servercare.FailedOffline, errors.New("a package server of the system or of PostgreSQL did not answer"))
			}
		}
		return nil
	}
	return err
}

// ownSources are the package servers of the system and of PostgreSQL.
func (a *apt) ownSources(ctx context.Context) ([]string, error) {
	text, err := a.ask(ctx, aptGet, "indextargets", "--format", "$(ORIGIN)|$(SITE)|$(RELEASE)")
	if err != nil {
		return nil, err
	}
	var own []string
	for line := range strings.Lines(text) {
		origin, source, _ := strings.Cut(strings.TrimSpace(line), "|")
		if slices.Contains([]string{"Ubuntu", "UbuntuESM", "UbuntuESMApps", "Debian", "apt.postgresql.org"}, origin) {
			site, release, _ := strings.Cut(source, "|")
			own = append(own, strings.TrimSuffix(site, "/")+"|"+release)
		}
	}
	return own, nil
}

func (a *apt) Updates(ctx context.Context) (updates, error) {
	if err := a.finishJournal(ctx); err != nil {
		return updates{}, err
	}
	all, err := a.upgrade(ctx, nil)
	if err != nil {
		return updates{}, err
	}
	// The package "postgresql" moves on to the next major version, which would
	// bring a second, empty server. That needs a plan of its own.
	var pins []string
	for _, p := range all.Packages {
		if p.From == "" && serverPackage.MatchString(p.Name) {
			pins = append(pins, pin(p.Name, "*", -1))
		}
	}
	if len(pins) > 0 {
		if all, err = a.upgrade(ctx, pins); err != nil {
			return updates{}, err
		}
	}
	held := map[servercare.Service][]string{}
	for i := range all.Packages {
		p := &all.Packages[i]
		p.Restarts = restarts(p.Name)
		for _, service := range p.Restarts {
			if p.From == "" {
				held[service] = append(held[service], pin(p.Name, "*", -1))
			} else {
				held[service] = append(held[service], pin(p.Name, p.From, 1001))
			}
		}
	}
	// What apt leaves out when the packages of a service stay as they are cannot be
	// installed without them.
	for _, service := range servercare.Services {
		if held[service] == nil {
			continue
		}
		without, err := a.upgrade(ctx, append(slices.Clone(pins), held[service]...))
		if err != nil {
			return updates{}, err
		}
		for i := range all.Packages {
			p := &all.Packages[i]
			if !slices.Contains(p.Restarts, service) && !slices.ContainsFunc(without.Packages, func(q servercare.Package) bool { return same(*p, q) }) {
				p.Restarts = append(p.Restarts, service)
			}
		}
	}
	return all, a.markSecurity(ctx, all.Packages)
}

func same(a, b servercare.Package) bool {
	return a.Name == b.Name && a.From == b.From && a.To == b.To && a.Image == b.Image
}

func pin(name, version string, priority int) string {
	return fmt.Sprintf("Package: %s\nPin: version %s\nPin-Priority: %d\n\n", name, version, priority)
}

// upgrade asks what apt would do when every update is wanted.
func (a *apt) upgrade(ctx context.Context, pins []string) (updates, error) {
	args := []string{"-s", "--with-new-pkgs", "upgrade"}
	if len(pins) > 0 {
		own, err := a.sys.Read(ownPins)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return updates{}, err
		}
		if err := a.sys.Write(pinsFile, append([]byte(strings.Join(pins, "")), own...), 0o644); err != nil {
			return updates{}, err
		}
		args = append([]string{"-o", "Dir::Etc::Preferences=" + pinsFile}, args...)
	}
	text, err := a.simulate(ctx, args...)
	if err != nil {
		return updates{}, err
	}
	found, removed, err := parse(text)
	if err == nil && len(removed) > 0 {
		err = fail(servercare.FailedPackages, errors.New("apt would remove packages for an update"))
	}
	return updates{Packages: found, HeldBack: keptBack(text)}, err
}

// parse reads what a simulation prints. A line it does not know means that it does
// not know what would happen.
func parse(text string) (install []servercare.Package, remove []unused, err error) {
	unpacked := map[string]bool{}
	for line := range strings.Lines(text) {
		line = strings.TrimRight(line, " \r\n")
		verb, _, _ := strings.Cut(line, " ")
		switch verb {
		case "Inst", "Conf":
			m := instLine.FindStringSubmatch(line)
			if m == nil {
				return nil, nil, fail(servercare.FailedPackages, fmt.Errorf("apt said something unknown: %.200q", line))
			}
			p := servercare.Package{Name: m[2], From: m[3], To: m[4]}
			if verb == "Conf" {
				if unpacked[p.Name] {
					continue
				}
				// Unpacked by a run that did not get to its end.
				p.From = p.To
			}
			unpacked[p.Name] = true
			for origin := range strings.SplitSeq(m[5], ", ") {
				p.Security = p.Security || securityOrigin.MatchString(origin)
			}
			install = append(install, p)
		case "Remv", "Purg":
			m := remvLine.FindStringSubmatch(line)
			if m == nil {
				return nil, nil, fail(servercare.FailedPackages, fmt.Errorf("apt said something unknown: %.200q", line))
			}
			remove = append(remove, unused{Name: m[1], Version: m[2]})
		}
	}
	slices.SortFunc(install, func(a, b servercare.Package) int { return cmp.Compare(a.Name, b.Name) })
	slices.SortFunc(remove, func(a, b unused) int { return cmp.Compare(a.Name, b.Name) })
	return install, remove, nil
}

func keptBack(text string) []string {
	held, listing := []string{}, false
	for line := range strings.Lines(text) {
		if !strings.HasPrefix(line, "  ") {
			listing = strings.HasPrefix(line, "The following packages have been kept back:")
			continue
		}
		for _, name := range strings.Fields(line) {
			if listing && packageName.MatchString(name) {
				held = append(held, name)
			}
		}
	}
	slices.Sort(held)
	return slices.Compact(held)
}

// markSecurity finds the security updates that the simulation does not name: when
// the ordinary updates already hold a newer version, it names only that one.
func (a *apt) markSecurity(ctx context.Context, all []servercare.Package) error {
	args := []string{"policy"}
	for _, p := range all {
		if !p.Security && p.From != "" && p.From != p.To {
			args = append(args, p.Name)
		}
	}
	if len(args) == 1 {
		return nil
	}
	text, err := a.ask(ctx, aptCache, args...)
	if err != nil {
		return err
	}
	name, newer := "", false
	for line := range strings.Lines(text) {
		line = strings.TrimRight(line, "\r\n")
		switch {
		case line != "" && line[0] != ' ':
			name, newer = strings.TrimSuffix(line, ":"), false
		case line == "  Version table:":
			newer = true
		case strings.HasPrefix(line, " *** "): // the installed one, newest first
			newer = false
		case newer && securitySource.MatchString(line):
			for i := range all {
				all[i].Security = all[i].Security || all[i].Name == name
			}
		}
	}
	return nil
}

// finishJournal lets dpkg write down what it had already done when it was cut
// short. Without that apt refuses to work. No package is touched: what is left to
// do shows up as an update that the owner can agree to.
func (a *apt) finishJournal(ctx context.Context) error {
	files, err := a.sys.Files(dpkgJournal)
	if err != nil || len(files) == 0 {
		return ignoreMissing(err)
	}
	if err := a.idle(ctx, dpkgLock); err != nil {
		return err
	}
	fmt.Fprintln(a.out, "An earlier installation was cut short. dpkg completes its records.")
	_, err = a.ask(ctx, dpkg, "--set-selections")
	return err
}

func (a *apt) Automatic(ctx context.Context) bool {
	text, err := a.ask(ctx, aptConfig, "dump")
	if err != nil {
		return false
	}
	value := map[string]string{}
	for line := range strings.Lines(text) {
		if key, v, ok := strings.Cut(strings.TrimSpace(line), " "); ok {
			value[key] = strings.Trim(v, `";`)
		}
	}
	every := value["APT::Periodic::Unattended-Upgrade"]
	return every != "" && every != "0" && value["APT::Periodic::Enable"] != "0" && a.sys.Exists("/usr/bin/unattended-upgrade")
}

// targets names packages in their exact versions, the new ones too: apt would
// otherwise choose their version itself. What was cut short needs no name.
func targets(want []servercare.Package) []string {
	var names []string
	for _, p := range want {
		if p.From != p.To {
			names = append(names, p.Name+"="+p.To)
		}
	}
	return names
}

// Offer asks apt for the packages by their names alone, so that it takes the newest
// version of each that its lists have.
func (a *apt) Offer(ctx context.Context, names []string) ([]servercare.Package, int64, error) {
	text, err := a.hear(ctx, aptGet, append(append(slices.Clone(aptOptions), "-s", "--no-remove", "install"), names...)...)
	if err != nil {
		if ctx.Err() != nil || !notOfferedText.MatchString(text) {
			_, _ = a.out.Write(append([]byte(text), '\n'))
			return nil, 0, err
		}
		// Without lists apt knows no package at all, and that says nothing about what
		// the package servers have.
		if files, listErr := a.sys.Files(aptLists); listErr != nil || !slices.ContainsFunc(files, func(f File) bool { return strings.Contains(f.Name, "_Packages") }) {
			return nil, 0, fail(servercare.FailedOffline, errors.New("the lists of the package servers are not here"))
		}
		return nil, 0, errNotOffered
	}
	all, removed, err := parse(text)
	if err == nil && len(removed) > 0 {
		err = fail(servercare.FailedPackages, errors.New("apt would remove packages for an installation"))
	}
	if err != nil {
		return nil, 0, err
	}
	for i := range all {
		all[i].Restarts = restarts(all[i].Name)
	}
	return all, a.toFetch(ctx, all), nil
}

// toFetch is the size of the files of these packages, or 0 when apt does not say.
func (a *apt) toFetch(ctx context.Context, all []servercare.Package) int64 {
	names := targets(all)
	if len(names) == 0 {
		return 0
	}
	text, err := a.hear(ctx, aptCache, append([]string{"show", "--no-all-versions"}, names...)...)
	if err != nil {
		return 0
	}
	var bytes int64
	for _, field := range shown(text) {
		if size, _ := strconv.ParseInt(field["Size"], 10, 64); size > 0 && size <= 1<<40 {
			bytes += size
		}
	}
	return bytes
}

// shown reads what apt-cache show prints: one record for every package.
func shown(text string) []map[string]string {
	var records []map[string]string
	for record := range strings.SplitSeq(text, "\n\n") {
		field := map[string]string{}
		for line := range strings.Lines(record) {
			if key, v, ok := strings.Cut(line, ": "); ok {
				field[key] = strings.TrimSpace(v)
			}
		}
		records = append(records, field)
	}
	return records
}

// Resolve names every package in its version, so it needs no word about the chosen
// ones.
func (a *apt) Resolve(ctx context.Context, want []servercare.Package, _ ...string) ([]servercare.Package, error) {
	text, err := a.simulate(ctx, append([]string{"-s", "--no-remove", "install"}, targets(want)...)...)
	if err != nil {
		return nil, err
	}
	all, removed, err := parse(text)
	if err == nil && len(removed) > 0 {
		err = fail(servercare.FailedPackages, errors.New("apt would remove packages for an update"))
	}
	return all, err
}

func (a *apt) Fits(ctx context.Context, all []servercare.Package, _ ...string) error {
	args := []string{"show", "--no-all-versions"}
	kernel := false
	for _, p := range all {
		if p.From != p.To {
			args = append(args, p.Name+"="+p.To)
			kernel = kernel || p.From == "" && strings.HasPrefix(p.Name, "linux-image-")
		}
	}
	if len(args) == 2 {
		return nil
	}
	text, err := a.ask(ctx, aptCache, args...)
	if err != nil {
		return err
	}
	installed, err := a.installed(ctx)
	if err != nil {
		return err
	}
	// dpkg writes the new files of a package before it removes the old ones.
	var download, grow, largest int64
	for _, field := range shown(text) {
		size, _ := strconv.ParseInt(field["Size"], 10, 64)
		after, _ := strconv.ParseInt(field["Installed-Size"], 10, 64)
		if size < 0 || after < 0 || size > 1<<40 || after > 1<<30 {
			continue
		}
		after <<= 10
		download += size
		grow += max(0, after-installed[field["Package"]].bytes)
		largest = max(largest, after)
	}
	need := map[uint64]int64{}
	free := map[uint64]int64{}
	for path, bytes := range map[string]int64{archives: download, "/usr": grow + largest, "/boot": 0} {
		if path == "/boot" && kernel {
			bytes = bootSpace
		}
		device, left, err := a.sys.Free(path)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		need[device] += bytes
		free[device] = left
	}
	root, _, err := a.sys.Free("/usr")
	if err != nil {
		return err
	}
	need[root] += spareSpace
	for device, bytes := range need {
		if bytes > 0 && free[device] < bytes {
			return fail(servercare.FailedNoSpace, fmt.Errorf("needs %d MB, %d MB are free", bytes>>20, free[device]>>20))
		}
	}
	return nil
}

func (a *apt) Download(ctx context.Context, want []servercare.Package, _ ...string) error {
	ctx, cancel := context.WithTimeout(ctx, downloadTime)
	defer cancel()
	before, err := a.Downloads()
	if err != nil {
		return err
	}
	_, err = a.do(ctx, dpkgLock, nil, append([]string{"-y", "--download-only", "--no-remove", "install"}, targets(want)...)...)
	after, listErr := a.Downloads()
	for _, file := range after {
		if !slices.Contains(before, file) {
			a.fetched = append(a.fetched, file)
		}
	}
	if ctx.Err() != nil && err != nil {
		return fail(servercare.FailedOffline, err)
	}
	return errors.Join(err, listErr)
}

func (a *apt) Install(ctx context.Context, want []servercare.Package, chosen ...string) error {
	// From here on dpkg must come to its end, also when the server goes down.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), installTime)
	defer cancel()
	var automatic []string
	_, err := a.do(ctx, dpkgLock, func() error {
		automatic = nil // a try that stops here has installed nothing
		now, err := a.Resolve(ctx, want)
		if err != nil {
			return failure{servercare.FailedChanged, err}
		}
		if !slices.EqualFunc(now, want, same) {
			return fail(servercare.FailedChanged, errors.New("apt would install something else by now"))
		}
		automatic = a.automatic(ctx, want, chosen)
		return nil
	}, append([]string{"-y", "--no-download", "--no-remove", "install"}, targets(want)...)...)
	if reasonOf(err) == servercare.FailedBusy {
		automatic = nil // the last try met the lock of somebody else
	}
	if len(automatic) > 0 {
		if _, err := a.ask(ctx, aptMark, append([]string{"auto"}, automatic...)...); err != nil {
			fmt.Fprintln(a.out, notMarked)
		}
	}
	return err
}

const notMarked = "It is not noted which of these packages only came along with others. A clean-up will not offer them."

// automatic names the packages that nobody wished for: those that come along now, and
// those that came that way before. apt would never call them unused, because Install
// names them: the new ones for every apt, the others for the one of Debian 12. What
// the owner chose is left as apt notes it: chosen by hand.
func (a *apt) automatic(ctx context.Context, want []servercare.Package, chosen []string) []string {
	var names, here []string
	for _, p := range want {
		switch {
		case slices.Contains(chosen, p.Name), p.From == p.To:
		case p.From == "":
			names = append(names, p.Name)
		default:
			here = append(here, p.Name)
		}
	}
	if len(here) == 0 {
		return names
	}
	text, err := a.ask(ctx, aptMark, append([]string{"showauto"}, here...)...)
	if err != nil {
		fmt.Fprintln(a.out, notMarked)
	}
	return append(names, strings.Fields(text)...)
}

func (a *apt) Counted() (fetched, setUp *regexp.Regexp) { return aptFetched, aptSetUp }

func (a *apt) Tidy() {
	for _, file := range a.fetched {
		_ = a.sys.Delete(archives, file)
	}
	a.fetched = nil
}

func (a *apt) Done(ctx context.Context, want []servercare.Package) (int, error) {
	installed, err := a.installed(ctx)
	n := 0
	for _, p := range want {
		if now := installed[p.Name]; now.complete && now.version == p.To {
			n++
		}
	}
	return n, err
}

type installedPackage struct {
	version  string
	bytes    int64
	complete bool
	needed   bool // the system does not work without it
}

func (a *apt) installed(ctx context.Context) (map[string]installedPackage, error) {
	native, err := a.ask(ctx, dpkg, "--print-architecture")
	if err != nil {
		return nil, err
	}
	text, err := a.ask(ctx, dpkgQuery, "-W", "-f", `${binary:Package}|${Version}|${Installed-Size}|${db:Status-Status}|${Essential}|${Protected}|${Priority}\n`)
	if err != nil {
		return nil, err
	}
	all := map[string]installedPackage{}
	for line := range strings.Lines(text) {
		f := strings.Split(strings.TrimSpace(line), "|")
		if len(f) != 7 {
			continue
		}
		size, _ := strconv.ParseInt(f[2], 10, 64)
		all[strings.TrimSuffix(f[0], ":"+strings.TrimSpace(native))] = installedPackage{
			version:  f[1],
			bytes:    size << 10,
			complete: f[3] == "installed",
			needed:   f[4] == "yes" || f[5] == "yes" || f[6] == "required",
		}
	}
	return all, nil
}

// kept are packages that stay although apt sees no use for them: the databases,
// what they run on, the ways into this server, and the programs that an update of
// Redgres calls. The packages of the extensions that the console offers stay as
// well: a database can use one (ADR-028).
var kept = regexp.MustCompile(`^(?:postgresql.*|pgbouncer.*|libpq5|redis.*|valkey.*|docker.*|containerd.*|moby-.*|runc|cloudflared|certbot|python3-certbot.*|python3-acme|openssh-.*|ssh|ssh-.*|sudo|ufw|curl|ca-certificates|ssl-cert|python3|python3-minimal|tar|util-linux|unattended-upgrades|needrestart)$`)

func (a *apt) keeps(name string, installed map[string]installedPackage) bool {
	base, _, _ := strings.Cut(name, ":")
	kernel := a.sys.Kernel()
	return kept.MatchString(base) || pgextensions.Package(hostsystem.Debian, base) || installed[name].needed || kernel == "" || strings.Contains(base, kernel)
}

func (a *apt) Unused(ctx context.Context) ([]unused, error) {
	installed, err := a.installed(ctx)
	if err != nil {
		return nil, err
	}
	keeps := func(p unused) bool { return a.keeps(p.Name, installed) }
	list, err := a.autoremove(ctx)
	if err != nil {
		return nil, err
	}
	if slices.ContainsFunc(list, keeps) {
		// Ask again as if the owner had asked for those, so that what they need
		// stays as well.
		if err := a.writeMarks(keeps); err != nil {
			return nil, err
		}
		if list, err = a.autoremove(ctx, "-o", "Dir::State::extended_states="+marksFile); err != nil {
			return nil, err
		}
		if slices.ContainsFunc(list, keeps) {
			return nil, fail(servercare.FailedPackages, errors.New("apt would remove packages that this server needs"))
		}
	}
	for i := range list {
		list[i].Bytes = installed[list[i].Name].bytes
	}
	return list, nil
}

func (a *apt) autoremove(ctx context.Context, options ...string) ([]unused, error) {
	text, err := a.simulate(ctx, append(options, "-s", "autoremove")...)
	if err != nil {
		return nil, err
	}
	changed, removed, err := parse(text)
	if err == nil && slices.ContainsFunc(changed, func(p servercare.Package) bool { return p.From != p.To }) {
		err = fail(servercare.FailedPackages, errors.New("apt would install packages for a removal"))
	}
	return removed, err
}

func (a *apt) writeMarks(keeps func(unused) bool) error {
	body, err := a.sys.Read(autoMarks)
	if err != nil {
		return err
	}
	var marks strings.Builder
	for record := range strings.SplitSeq(string(body), "\n\n") {
		name, _, _ := strings.Cut(strings.TrimPrefix(strings.TrimSpace(record), "Package: "), "\n")
		if name != "" && !keeps(unused{Name: name}) {
			marks.WriteString(strings.TrimSpace(record) + "\n\n")
		}
	}
	return a.sys.Write(marksFile, []byte(marks.String()), 0o644)
}

// Remove uses dpkg, which refuses when something needs one of these packages. apt
// would take that along.
func (a *apt) Remove(ctx context.Context, list []unused) error {
	unlock, err := a.hold(ctx, dpkgLock)
	if err != nil {
		return err
	}
	defer unlock()
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), installTime)
	defer cancel()
	// Whoever had the lock may have installed something that needs them.
	now, err := a.Unused(ctx)
	if err != nil {
		return err
	}
	args := []string{"--remove"}
	for _, p := range list {
		if !slices.ContainsFunc(now, func(q unused) bool { return q.Name == p.Name && q.Version == p.Version }) {
			return fail(servercare.FailedChanged, fmt.Errorf("%s is needed by now, or another version", p.Name))
		}
		args = append(args, p.Name)
	}
	fmt.Fprintf(a.out, "$ dpkg %s\n", strings.Join(args, " "))
	text := &said{}
	env := append(slices.Clone(aptEnv), "DPKG_FRONTEND_LOCKED=1") // by this job
	if err := a.sys.Run(ctx, io.MultiWriter(a.out, text), env, dpkg, args...); err != nil {
		return whyApt(err, text.String())
	}
	return nil
}

func (a *apt) Downloads() ([]File, error) {
	files, err := a.sys.Files(archives)
	return slices.DeleteFunc(files, func(f File) bool { return !strings.HasSuffix(f.Name, ".deb") }), ignoreMissing(err)
}

func (a *apt) RemoveDownloads(ctx context.Context, files []File) (int, int64, error) {
	if err := a.idle(ctx, dpkgLock); err != nil {
		return 0, 0, err
	}
	unlock, err := a.sys.TryLock(archiveLock)
	if err != nil {
		return 0, 0, err
	}
	if unlock == nil {
		return 0, 0, fail(servercare.FailedBusy, errors.New("another program downloads packages"))
	}
	defer unlock()
	return remove(a.sys, archives, files)
}

func (a *apt) Idle(ctx context.Context) error { return a.idle(ctx, dpkgLock) }

// idle waits until nobody holds the lock. It cannot keep it: apt takes it itself.
func (a *apt) idle(ctx context.Context, lock string) error {
	unlock, err := a.hold(ctx, lock)
	if err == nil {
		unlock()
	}
	return err
}

// hold waits until nobody else holds the lock, and keeps it.
func (a *apt) hold(ctx context.Context, lock string) (unlock func(), err error) {
	for start := time.Now(); ; {
		unlock, err := a.sys.TryLock(lock)
		if err != nil {
			return nil, err
		}
		if unlock != nil {
			a.step("")
			return unlock, nil
		}
		if time.Since(start) >= a.patience {
			return nil, fail(servercare.FailedBusy, errors.New("another program installs packages"))
		}
		a.step(servercare.StepWaiting)
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(a.poll):
		}
	}
}

// do runs apt-get where the owner can read along. Every wait can change what apt
// would do, so check has the last word before each try.
func (a *apt) do(ctx context.Context, lock string, check func() error, args ...string) (string, error) {
	for start := time.Now(); ; {
		if err := a.idle(ctx, lock); err != nil {
			return "", err
		}
		if check != nil {
			if err := check(); err != nil {
				return "", err
			}
		}
		fmt.Fprintf(a.out, "$ apt-get %s\n", strings.Join(args, " "))
		text := &said{}
		err := a.sys.Run(ctx, io.MultiWriter(a.out, text), aptEnv, aptGet, append(slices.Clone(aptOptions), args...)...)
		if err != nil {
			err = whyApt(err, text.String())
			// Another program was quicker.
			if reasonOf(err) == servercare.FailedBusy && time.Since(start) < a.patience && ctx.Err() == nil {
				time.Sleep(a.poll)
				continue
			}
		}
		return text.String(), err
	}
}

func (a *apt) simulate(ctx context.Context, args ...string) (string, error) {
	return a.ask(ctx, aptGet, append(slices.Clone(aptOptions), args...)...)
}

// ask runs a program that only answers. What it says is shown when it fails.
func (a *apt) ask(ctx context.Context, program string, args ...string) (string, error) {
	text, err := a.hear(ctx, program, args...)
	if err != nil {
		_, _ = a.out.Write(append([]byte(text), '\n'))
		return "", err
	}
	return text, nil
}

// hear is ask for a program whose words also count when it fails. It shows nothing.
func (a *apt) hear(ctx context.Context, program string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, questionTime)
	defer cancel()
	text := &said{}
	err := a.sys.Run(ctx, text, aptEnv, program, args...)
	if err == nil && text.cut {
		err = errors.New("said too much")
	}
	if err != nil {
		return text.String(), whyApt(fmt.Errorf("%s: %w", program, err), text.String())
	}
	return text.String(), nil
}

func whyApt(err error, text string) error {
	switch {
	case errors.Is(err, context.Canceled):
		return err
	case lockedText.MatchString(text):
		return fail(servercare.FailedBusy, err)
	case spaceText.MatchString(text):
		return fail(servercare.FailedNoSpace, err)
	case offlineText.MatchString(text):
		return fail(servercare.FailedOffline, err)
	}
	return fail(servercare.FailedPackages, err)
}

func ignoreMissing(err error) error {
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}

// remove deletes listed files and says how many and how much that was.
func remove(sys System, dir string, files []File) (n int, bytes int64, err error) {
	for _, file := range files {
		if e := sys.Delete(dir, file); e != nil {
			err = errors.Join(err, e)
			continue
		}
		n++
		bytes += file.Bytes
	}
	return n, bytes, err
}
