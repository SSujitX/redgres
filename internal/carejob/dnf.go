package carejob

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/SSujitX/redgres/internal/hostsystem"
	"github.com/SSujitX/redgres/internal/pgextensions"
	"github.com/SSujitX/redgres/internal/servercare"
)

const (
	dnfProgram = "/usr/bin/dnf"
	rpmProgram = "/usr/bin/rpm"
	// The Python that dnf itself runs with, whatever else is installed.
	dnfPython = "/usr/libexec/platform-python"

	// rpm locks the first while it changes the system. dnf writes its process into
	// the others.
	rpmLock         = "/var/lib/rpm/.rpm.lock"
	dnfRunLock      = "/var/lib/dnf/rpmdb_lock.pid"
	dnfDownloadLock = "/var/cache/dnf/download_lock.pid"

	dnfCache     = "/var/cache/dnf"
	dnfAutomatic = "/etc/dnf/automatic.conf"
)

// What dnf.py ends with, besides 0 and 1.
const (
	dnfBusy    = 75
	dnfOffline = 69
	dnfMissing = 66
	dnfChanged = 65
	dnfFull    = 28
)

//go:embed dnf.py
var dnfScript string

// dnf is the package manager of AlmaLinux. To install or remove, dnf.py takes the
// lock of rpm, works out again what would happen, compares that with what was agreed
// and does it, so nothing can come between.
type dnf struct {
	sys  System
	out  io.Writer
	step func(step string)

	patience time.Duration
	poll     time.Duration
	fetched  []File
}

var dnfEnv = []string{
	"PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin",
	"LC_ALL=C.UTF-8",
	"HOME=/root",
}

var (
	rpmName    = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9._+-]{0,199}$`)
	rpmVersion = regexp.MustCompile(`^(?:[0-9]{1,9}:)?[A-Za-z0-9._+~^-]{1,200}$`)
	// An old kernel is named with its version, because a newer one stays.
	rpmFullName = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9._+:~^-]{0,399}$`)

	// Downloaded pgvector_18-0.8.1-1PGDG.rhel9.x86_64.rpm
	dnfFetched = regexp.MustCompile(`^Downloaded `)
	// Installing pgvector_18-0.8.1-1PGDG.rhel9.x86_64 (1/2)
	dnfSetUp = regexp.MustCompile(`^(?:Installing|Upgrading|Reinstalling) \S+ \([0-9]+/[0-9]+\)$`)

	kernelImage = regexp.MustCompile(`^kernel(?:-[a-z0-9-]+)?-core$`)
	processID   = regexp.MustCompile(`^[0-9]{1,10}$`)
	rebootFor   = regexp.MustCompile(`(?m)^  \* (\S+)$`)
	applyYes    = regexp.MustCompile(`(?mi)^\s*apply_updates\s*[=:]\s*(?:yes|true|1|on)\s*$`)
)

// dnfRestarts names the packages whose scripts restart a service.
var dnfRestarts = []struct {
	service servercare.Service
	names   string
}{
	{servercare.ServicePostgreSQL, `postgresql[0-9]*-server`},
	{servercare.ServicePgBouncer, `pgbouncer`},
	{servercare.ServiceRedis, `docker-ce|moby-engine|containerd|containerd\.io|redis|valkey`},
}

// restartsOf names the services that go down while a package is installed. It reads
// a name as dnf.py does for the updates: without what follows the first dot.
func restartsOf(name string) []servercare.Service {
	name, _, _ = strings.Cut(name, ".")
	var services []servercare.Service
	for _, r := range dnfRestarts {
		if regexp.MustCompile(`^(?:` + r.names + `)$`).MatchString(name) {
			services = append(services, r.service)
		}
	}
	return services
}

// dnfKept are packages that stay although dnf sees no use for them: the databases,
// what they run on, the ways into this server, what it starts with, and the programs
// that Redgres calls. Kernels are looked at on their own, and so are the packages of
// the extensions that the console offers.
const dnfKept = `postgresql.*|pgbouncer.*|libpq|pgdg-.*|redis.*|valkey.*|docker.*|containerd.*|container-selinux|moby-.*|runc|cloudflared` +
	`|certbot|python3-certbot.*|python3-acme|epel-release|almalinux-.*` +
	`|openssh.*|sudo|firewalld.*|python3-firewall|nftables|iptables.*|NetworkManager.*|iproute|cloud-init|cloud-utils.*|chrony|.*-guest-agent|open-vm-tools|hyperv.*` +
	`|grub2.*|grubby|shim.*|efi.*|mokutil|dracut.*|systemd.*|kmod|kexec-tools|linux-firmware.*|microcode_ctl|lvm2.*|mdadm|device-mapper.*|cryptsetup.*|xfsprogs|e2fsprogs|btrfs-progs|dosfstools` +
	`|selinux-policy.*|policycoreutils.*|libselinux-utils|python3-libselinux|audit|rsyslog.*|logrotate|cronie.*|crontabs` +
	`|curl.*|ca-certificates|openssl|python3|python3-dnf.*|python3-hawkey|python3-libdnf|tar|gzip|git.*|jq|util-linux.*|procps-ng|passwd|shadow-utils|glibc-.*langpack.*|dnf.*|yum.*|rpm.*`

type dnfPackage struct {
	servercare.Package
	Download int64 `json:"download"`
	Bytes    int64 `json:"bytes"` // once it is installed
	Was      int64 `json:"was"`   // of the version it replaces
}

func (d *dnf) Refresh(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, refreshTime)
	defer cancel()
	err := d.do(ctx, "refresh")
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return tooSlow(err)
	}
	return err
}

func tooSlow(err error) error {
	return failure{servercare.FailedOffline, fmt.Errorf("the package servers are too slow: %w", err)}
}

func (d *dnf) Updates(ctx context.Context) (updates, error) {
	var services []string
	for _, r := range dnfRestarts {
		services = append(services, string(r.service)+"="+r.names)
	}
	var answer struct {
		Packages []dnfPackage `json:"packages"`
		Held     []string     `json:"held"`
	}
	if err := d.question(ctx, &answer, "updates", services...); err != nil {
		return updates{}, err
	}
	list, err := plain(answer.Packages)
	if err != nil {
		return updates{}, err
	}
	for _, name := range answer.Held {
		if !rpmName.MatchString(name) {
			return updates{}, strange(name)
		}
	}
	return updates{Packages: list, HeldBack: answer.Held}, nil
}

// plain checks what the console will show and what goes back to dnf.py later.
func plain(rows []dnfPackage) ([]servercare.Package, error) {
	var list []servercare.Package
	for _, p := range rows {
		if !rpmName.MatchString(p.Name) || !rpmVersion.MatchString(p.To) || p.From != "" && !rpmVersion.MatchString(p.From) {
			return nil, strange(p.Name + " " + p.From + " " + p.To)
		}
		if len(p.Restarts) == 0 {
			p.Restarts = nil
		}
		list = append(list, p.Package)
	}
	return list, nil
}

func strange(text string) error {
	return fail(servercare.FailedPackages, fmt.Errorf("dnf said something unknown: %.200q", text))
}

// wanted names packages in their versions. New ones are left out: they come along
// because the others need them, and dnf remembers that. Only those that the owner
// chose are named, and dnf remembers them as chosen by hand.
func wanted(list []servercare.Package, chosen ...string) []string {
	var names []string
	for _, p := range list {
		if p.From != "" || slices.Contains(chosen, p.Name) {
			names = append(names, p.Name+"="+p.To)
		}
	}
	return names
}

// Offer asks for the newest version of each package and for nothing older: what the
// owner sees is what the lists have now.
func (d *dnf) Offer(ctx context.Context, names []string) ([]servercare.Package, int64, error) {
	var rows []dnfPackage
	if err := d.question(ctx, &rows, "offer", names...); err != nil {
		return nil, 0, err
	}
	list, err := plain(rows)
	if err != nil {
		return nil, 0, err
	}
	var download int64
	for i, p := range rows {
		if p.Download < 0 || p.Download > 1<<40 {
			return nil, 0, strange(fmt.Sprint(p))
		}
		download += p.Download
		list[i].Restarts = restartsOf(p.Name)
	}
	return list, download, nil
}

func (d *dnf) Resolve(ctx context.Context, want []servercare.Package, chosen ...string) ([]servercare.Package, error) {
	rows, err := d.resolve(ctx, want, chosen)
	if err != nil {
		return nil, err
	}
	return plain(rows)
}

func (d *dnf) resolve(ctx context.Context, want []servercare.Package, chosen []string) (rows []dnfPackage, err error) {
	return rows, d.question(ctx, &rows, "resolve", wanted(want, chosen...)...)
}

func (d *dnf) Fits(ctx context.Context, all []servercare.Package, chosen ...string) error {
	rows, err := d.resolve(ctx, all, chosen)
	if err != nil || len(rows) == 0 {
		return err
	}
	// rpm writes the new files of a package before it removes the old ones.
	var download, grow, largest int64
	kernel := false
	for _, p := range rows {
		if p.Download < 0 || p.Bytes < 0 || p.Was < 0 || p.Download > 1<<40 || p.Bytes > 1<<40 {
			return strange(fmt.Sprint(p))
		}
		download += p.Download
		grow += max(0, p.Bytes-p.Was)
		largest = max(largest, p.Bytes)
		kernel = kernel || kernelImage.MatchString(p.Name)
	}
	need := map[uint64]int64{}
	free := map[uint64]int64{}
	disks := map[string]int64{dnfCache: download, "/usr": grow + largest + spareSpace}
	if kernel {
		disks["/boot"] = bootSpace
	}
	for path, bytes := range disks {
		device, left, err := d.sys.Free(path)
		if err != nil {
			return err
		}
		need[device] += bytes
		free[device] = left
	}
	for device, bytes := range need {
		if free[device] < bytes {
			return fail(servercare.FailedNoSpace, fmt.Errorf("needs %d MB, %d MB are free", bytes>>20, free[device]>>20))
		}
	}
	return nil
}

func (d *dnf) Download(ctx context.Context, all []servercare.Package, chosen ...string) error {
	ctx, cancel := context.WithTimeout(ctx, downloadTime)
	defer cancel()
	before, err := d.Downloads()
	if err != nil {
		return err
	}
	err = d.do(ctx, "download", wanted(all, chosen...)...)
	after, listErr := d.Downloads()
	for _, file := range after {
		if !slices.Contains(before, file) {
			d.fetched = append(d.fetched, file)
		}
	}
	if err != nil && errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return tooSlow(err)
	}
	return errors.Join(err, listErr)
}

// Install gives dnf.py the whole list, and that does this or nothing.
func (d *dnf) Install(ctx context.Context, all []servercare.Package, chosen ...string) error {
	// From here on rpm must come to its end, also when the server goes down.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), installTime)
	defer cancel()
	args := append(wanted(all, chosen...), "--")
	for _, p := range all {
		args = append(args, p.Name+"="+p.From+"="+p.To)
	}
	return d.do(ctx, "install", args...)
}

func (d *dnf) Counted() (fetched, setUp *regexp.Regexp) { return dnfFetched, dnfSetUp }

func (d *dnf) Tidy() {
	for _, file := range d.fetched {
		_ = d.sys.Delete(dnfCache, file)
	}
	d.fetched = nil
}

func (d *dnf) Done(ctx context.Context, want []servercare.Package) (n int, err error) {
	var all []string
	for _, p := range want {
		all = append(all, p.Name+"="+p.To)
	}
	return n, d.question(ctx, &n, "count", all...)
}

func (d *dnf) Unused(ctx context.Context) ([]unused, error) {
	list, err := d.unused(ctx, dnfKept)
	if err != nil {
		return nil, err
	}
	// A package of an extension that the console offers stays, whoever installed it
	// and however: a database can use it (ADR-028). Ask again as if the owner had asked
	// for it, so that what it needs stays as well.
	extension := func(p unused) bool { return pgextensions.Package(hostsystem.RHEL, p.Name) }
	if slices.ContainsFunc(list, extension) {
		keep := dnfKept
		for _, p := range list {
			if extension(p) {
				keep += "|" + regexp.QuoteMeta(p.Name)
			}
		}
		if list, err = d.unused(ctx, keep); err != nil {
			return nil, err
		}
		if slices.ContainsFunc(list, extension) {
			return nil, fail(servercare.FailedPackages, errors.New("dnf would remove packages that this server needs"))
		}
	}
	return list, nil
}

// unused asks what nothing needs when the packages of this pattern stay.
func (d *dnf) unused(ctx context.Context, keep string) ([]unused, error) {
	var rows []struct {
		Name    string `json:"name"`
		Version string `json:"version"`
		Bytes   int64  `json:"bytes"`
	}
	if err := d.question(ctx, &rows, "unused", d.sys.Kernel(), keep); err != nil {
		return nil, err
	}
	var list []unused
	for _, p := range rows {
		if !rpmFullName.MatchString(p.Name) || !rpmVersion.MatchString(p.Version) {
			return nil, strange(p.Name + " " + p.Version)
		}
		list = append(list, unused{Name: p.Name, Version: p.Version, Bytes: max(0, p.Bytes)})
	}
	return list, nil
}

func (d *dnf) Remove(ctx context.Context, list []unused) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), installTime)
	defer cancel()
	args := []string{d.sys.Kernel(), dnfKept}
	for _, p := range list {
		args = append(args, p.Name+"="+p.Version)
	}
	return d.do(ctx, "remove", args...)
}

// Downloads looks below every package server.
func (d *dnf) Downloads() ([]File, error) {
	servers, err := d.sys.Folders(dnfCache)
	if err != nil {
		return nil, ignoreMissing(err)
	}
	var all []File
	for _, server := range servers {
		dir := server + "/packages"
		files, err := d.sys.Files(dnfCache + "/" + dir)
		if err = ignoreMissing(err); err != nil {
			return nil, err
		}
		for _, file := range files {
			if strings.HasSuffix(file.Name, ".rpm") {
				file.Name = dir + "/" + file.Name
				all = append(all, file)
			}
		}
	}
	return all, nil
}

func (d *dnf) RemoveDownloads(ctx context.Context, files []File) (int, int64, error) {
	if err := d.Idle(ctx); err != nil {
		return 0, 0, err
	}
	return remove(d.sys, dnfCache, files)
}

// Automatic knows both ways: the timer that always installs, and the one that does
// what its settings say.
func (d *dnf) Automatic(ctx context.Context) bool {
	active := func(timer string) bool {
		text := &said{}
		_ = d.sys.Run(ctx, text, dnfEnv, systemctl, "show", "--property=ActiveState", timer)
		return strings.TrimSpace(text.String()) == "ActiveState=active"
	}
	if active("dnf-automatic-install.timer") {
		return true
	}
	settings, err := d.sys.Read(dnfAutomatic)
	return err == nil && applyYes.Match(settings) && active("dnf-automatic.timer")
}

func (d *dnf) Reboot(ctx context.Context) (bool, []string) {
	ctx, cancel := context.WithTimeout(ctx, questionTime)
	defer cancel()
	// It ends with 1 when a restart is needed, and also when it does not work.
	text := &said{}
	_ = d.sys.Run(ctx, text, dnfEnv, dnfProgram, "-C", "-q", "needs-restarting", "-r")
	switch {
	case strings.Contains(text.String(), "Reboot is required"):
		var names []string
		for _, m := range rebootFor.FindAllStringSubmatch(text.String(), -1) {
			if rpmName.MatchString(m[1]) {
				names = append(names, m[1])
			}
		}
		return true, names
	case strings.Contains(text.String(), "Reboot should not be necessary"):
		return false, nil
	}
	// That is a plugin and can be missing. Newest first; one that does not run any
	// more waits for a restart.
	kernels := &said{}
	_ = d.sys.Run(ctx, kernels, dnfEnv, rpmProgram, "-q", "--last", "kernel-core")
	now, newest, here := "kernel-core-"+d.sys.Kernel(), "", false
	for line := range strings.Lines(kernels.String()) {
		name, _, _ := strings.Cut(line, " ")
		if newest == "" {
			newest = name
		}
		here = here || name == now
	}
	if here && newest != now {
		return true, []string{"kernel-core"}
	}
	return false, nil
}

func (d *dnf) Idle(ctx context.Context) error {
	for start := time.Now(); ; {
		free, err := d.free()
		if err != nil {
			return err
		}
		if free {
			d.step("")
			return nil
		}
		if time.Since(start) >= d.patience {
			return fail(servercare.FailedBusy, errors.New("another program installs packages"))
		}
		d.step(servercare.StepWaiting)
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(d.poll):
		}
	}
}

func (d *dnf) free() (bool, error) {
	for _, lock := range []string{dnfRunLock, dnfDownloadLock} {
		body, err := d.sys.Read(lock)
		if err = ignoreMissing(err); err != nil {
			return false, err
		}
		if id := strings.TrimSpace(string(body)); processID.MatchString(id) && d.sys.Exists("/proc/"+id) {
			return false, nil
		}
	}
	unlock, err := d.sys.TryLock(rpmLock)
	if err != nil || unlock == nil {
		return false, err
	}
	unlock()
	return true, nil
}

// do lets dnf.py work where the owner can read along.
func (d *dnf) do(ctx context.Context, verb string, args ...string) error {
	shown := args
	if i := slices.Index(args, "--"); i >= 0 {
		shown = args[:i]
	} else if verb == "remove" {
		shown = args[2:]
	}
	fmt.Fprintf(d.out, "dnf: %s %s\n", verb, strings.Join(shown, " "))
	_, err := d.script(ctx, d.out, true, verb, args...)
	return err
}

// question reads the answer of dnf.py. What it says is shown when it fails.
func (d *dnf) question(ctx context.Context, answer any, verb string, args ...string) error {
	ctx, cancel := context.WithTimeout(ctx, questionTime+d.patience)
	defer cancel()
	text, err := d.script(ctx, io.Discard, false, verb, args...)
	if err == nil && text.cut {
		err = fail(servercare.FailedPackages, errors.New("dnf said too much"))
	}
	if errors.Is(err, errNotOffered) {
		return err // an answer, and nothing that the owner has to read about
	}
	if err != nil {
		_, _ = d.out.Write(append(text.Bytes(), '\n'))
		return err
	}
	body := bytes.TrimSpace(text.Bytes())
	dec := json.NewDecoder(bytes.NewReader(body[bytes.LastIndexByte(body, '\n')+1:]))
	dec.DisallowUnknownFields()
	err = dec.Decode(answer)
	if _, more := dec.Token(); err == nil && !errors.Is(more, io.EOF) {
		err = errors.New("something follows it")
	}
	if err != nil {
		return fail(servercare.FailedPackages, fmt.Errorf("the answer of dnf cannot be read: %w", err))
	}
	return nil
}

func (d *dnf) script(ctx context.Context, out io.Writer, alone bool, verb string, args ...string) (*said, error) {
	for start := time.Now(); ; {
		if alone {
			if err := d.Idle(ctx); err != nil {
				return &said{}, err
			}
		}
		text := &said{}
		err := d.sys.Run(ctx, io.MultiWriter(out, text), dnfEnv, dnfPython, append([]string{"-I", "-u", "-c", dnfScript, verb}, args...)...)
		if err == nil {
			return text, nil
		}
		err = whyDnf(fmt.Errorf("dnf: %s: %w", verb, err))
		if reasonOf(err) != servercare.FailedBusy || time.Since(start) >= d.patience {
			return text, err
		}
		// Another program was quicker.
		d.step(servercare.StepWaiting)
		select {
		case <-ctx.Done():
			return text, errors.Join(ctx.Err(), err)
		case <-time.After(d.poll):
			d.step("")
		}
	}
}

func whyDnf(err error) error {
	if errors.Is(err, context.Canceled) {
		return err
	}
	var end interface{ ExitCode() int }
	if errors.As(err, &end) {
		switch end.ExitCode() {
		case dnfBusy:
			return fail(servercare.FailedBusy, err)
		case dnfOffline:
			return fail(servercare.FailedOffline, err)
		case dnfMissing:
			return errNotOffered
		case dnfChanged:
			return fail(servercare.FailedChanged, err)
		case dnfFull:
			return fail(servercare.FailedNoSpace, err)
		}
	}
	return fail(servercare.FailedPackages, err)
}
