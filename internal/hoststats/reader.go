package hoststats

import (
	"bytes"
	"cmp"
	"io"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	// maxFile is how much of a file is read. The longest one here is the list of
	// mounts on a server with hundreds of containers.
	maxFile = 1 << 20
	// maxProcesses is how many processes are looked at. The count beside them is
	// complete.
	maxProcesses = 20_000
	maxDisks     = 32
	maxMounts    = 256
	// aboutLife is how long the name, the version and the accounts of the server
	// are not read again.
	aboutLife = time.Minute
)

// reader reads the files of the kernel. It is not safe for concurrent use.
type reader struct {
	root   string
	page   uint64
	space  func(mount string) (space, bool)
	buffer []byte

	containers map[string]string // group of a container of ours, and its service

	aboutAt  time.Time
	about    System
	accounts map[string]string
}

// space is what a file system says about itself, in blocks.
type space struct {
	device                                          string
	block, total, free, available, files, freeFiles uint64
}

func newReader(root string) *reader {
	return &reader{root: root, page: uint64(os.Getpagesize()), space: spaceOf, buffer: make([]byte, 64<<10)}
}

func (r *reader) file(name string) string { return filepath.Join(r.root, name) }

func (r *reader) exists(name string) bool {
	_, err := os.Stat(r.file(name))
	return err == nil
}

// read returns what a file holds, or nothing. The bytes are good until the next
// read.
func (r *reader) read(name string) []byte {
	f, err := os.Open(r.file(name))
	if err != nil {
		return nil
	}
	defer f.Close()
	n := 0
	for {
		if n == len(r.buffer) {
			if n >= maxFile {
				// Cut in the middle of a line, which could then say something else.
				return r.buffer[:bytes.LastIndexByte(r.buffer, '\n')+1]
			}
			r.buffer = append(r.buffer, make([]byte, len(r.buffer))...)
		}
		m, err := f.Read(r.buffer[n:])
		n += m
		if err != nil || m == 0 {
			if err != nil && err != io.EOF {
				return nil
			}
			return r.buffer[:n]
		}
	}
}

func (r *reader) glob(pattern string) []string {
	found, _ := filepath.Glob(r.file(pattern))
	for i, name := range found {
		if rel, err := filepath.Rel(r.root, name); err == nil {
			found[i] = filepath.ToSlash(rel)
		}
	}
	return found
}

func (r *reader) directories(name string) []string {
	f, err := os.Open(r.file(name))
	if err != nil {
		return nil
	}
	defer f.Close()
	entries, _ := f.ReadDir(4096)
	var names []string
	for _, e := range entries {
		if e.IsDir() {
			names = append(names, e.Name())
		}
	}
	return names
}

// snapshot is what the counters say at one moment.
type snapshot struct {
	at        time.Time
	processor *processorTimes
	load      []float64
	memory    *Memory
	disks     []Disk
	activity  map[string]flow
	network   map[string]flow

	processes []process
	count     int  // of all processes, also those that were not looked at
	complete  bool // processes holds all that could be read

	grouped   bool // this system has control groups
	groups    []group
	installed []string
}

// look measures the server and compares it with the look before, which is nil at
// the first time.
func (r *reader) look(before *snapshot) (*snapshot, Stats) {
	now := &snapshot{at: time.Now()}
	now.processor = parseStat(r.read("proc/stat"))
	now.load = parseLoad(r.read("proc/loadavg"))
	now.memory = parseMemory(r.read("proc/meminfo"))
	now.network = r.networkLinks(parseNetwork(r.read("proc/net/dev")))
	now.activity = r.wholeDisks(parseDiskstats(r.read("proc/diskstats")))
	now.disks = r.disks()
	r.readProcesses(now)
	names := make(map[int]string, len(now.processes))
	for _, p := range now.processes {
		names[p.pid] = p.name
	}
	now.groups, now.grouped = r.services(names)
	for _, i := range installed {
		if !slices.Contains(now.installed, i.service) && len(r.glob(i.pattern)) > 0 {
			now.installed = append(now.installed, i.service)
		}
	}
	return now, Stats{
		At:           stamp(now.at),
		System:       r.system(now),
		CPU:          now.cpuSince(before),
		Memory:       now.memory,
		Disks:        now.disks,
		DiskActivity: now.disksSince(before),
		Network:      now.networkSince(before),
		Services:     now.servicesSince(before),
		Processes:    r.busiest(now, before),
	}
}

func stamp(t time.Time) time.Time { return t.UTC().Truncate(time.Millisecond) }

func round(value float64) float64 { return math.Round(value*100) / 100 }

func percent(part, whole float64) float64 {
	return round(100 * min(1, max(0, part/whole)))
}

// share is percent, or nil when there is nothing to compare with.
func share(part, whole float64) *float64 {
	if whole <= 0 {
		return nil
	}
	p := percent(part, whole)
	return &p
}

// grown is how much a counter went up. One that went back began again.
func grown(before, now uint64) uint64 {
	if now < before {
		return now
	}
	return now - before
}

func (now *snapshot) cpuSince(before *snapshot) *CPU {
	t := now.processor
	if t == nil {
		return nil
	}
	cpu := &CPU{Cores: t.cores, Load: now.load}
	if before == nil || before.processor == nil {
		return cpu
	}
	b := before.processor
	// These are allowed to go back a little. The kernel says so of the time that
	// it waits for disks.
	forward := func(before, now uint64) float64 { return float64(now - min(before, now)) }
	busy, idle := forward(b.busy, t.busy), forward(b.idle, t.idle)
	waiting, stolen := forward(b.waiting, t.waiting), forward(b.stolen, t.stolen)
	all := busy + idle + waiting + stolen
	cpu.Percent, cpu.WaitingPercent, cpu.StolenPercent = share(busy, all), share(waiting, all), share(stolen, all)
	return cpu
}

// flowSince adds up what went through all devices per second. A device that is
// new or that began again at 0 is left out this time.
func flowSince(now, before map[string]flow, elapsed time.Duration) (in, out *int64) {
	if before == nil || elapsed <= 0 {
		return nil, nil
	}
	var sum flow
	for device, n := range now {
		if b, seen := before[device]; seen && n.in >= b.in && n.out >= b.out {
			sum.in += n.in - b.in
			sum.out += n.out - b.out
		}
	}
	perSecond := func(n uint64) *int64 {
		rate := int64(math.Round(float64(n) / elapsed.Seconds()))
		return &rate
	}
	return perSecond(sum.in), perSecond(sum.out)
}

func (now *snapshot) networkSince(before *snapshot) *Network {
	if now.network == nil {
		return nil
	}
	n := &Network{}
	for _, f := range now.network {
		n.ReceivedBytes += int64(min(f.in, math.MaxInt64/1024))
		n.SentBytes += int64(min(f.out, math.MaxInt64/1024))
	}
	if before != nil {
		n.ReceivedPerSecond, n.SentPerSecond = flowSince(now.network, before.network, now.at.Sub(before.at))
	}
	return n
}

func (now *snapshot) disksSince(before *snapshot) *DiskActivity {
	if now.activity == nil || before == nil {
		return nil
	}
	in, out := flowSince(now.activity, before.activity, now.at.Sub(before.at))
	if in == nil {
		return nil
	}
	return &DiskActivity{ReadPerSecond: *in, WrittenPerSecond: *out}
}

// networkLinks keeps the interfaces that lead out of the server. The traffic of a
// container, a bridge or a tunnel goes through one of them as well.
func (r *reader) networkLinks(all map[string]flow) map[string]flow {
	if len(all) == 0 {
		return nil
	}
	const links = "sys/class/net/"
	real := map[string]flow{}
	for link, f := range all {
		// At some providers a fast card stands behind another one, and both count.
		if r.exists(links+link+"/device") && !r.exists(links+link+"/master/device") {
			real[link] = f
		}
	}
	if len(real) > 0 {
		return real
	}
	// A container has none of its own.
	for link, f := range all {
		if !virtualLink.MatchString(link) {
			real[link] = f
		}
	}
	return real
}

func (r *reader) wholeDisks(all map[string]flow) map[string]flow {
	real := map[string]flow{}
	for disk, f := range all {
		// /sys names a slash in a name with an exclamation mark.
		if r.exists("sys/block/" + strings.ReplaceAll(disk, "/", "!") + "/device") {
			real[disk] = f
		}
	}
	if len(real) == 0 {
		for disk, f := range all {
			if wholeDisk.MatchString(disk) {
				real[disk] = f
			}
		}
	}
	if len(real) == 0 {
		return nil
	}
	return real
}

func (r *reader) disks() []Disk {
	var disks []Disk
	done := map[string]bool{}
	mounts := parseMounts(r.read("proc/self/mountinfo"))
	var container space // whose / lies on one of the other disks
	for _, m := range mounts[:min(len(mounts), maxMounts)] {
		if done[m.device] || len(disks) == maxDisks {
			continue
		}
		s, ok := r.space(r.file(m.path))
		// Something else can stand on top of a mount: systemd hides /home from
		// redgres.service. Devices with the number 0 have another one inside.
		covered := s.device != m.device && !strings.HasPrefix(m.device, "0:") && m.kind != "zfs"
		again := container.total != 0 && s.block == container.block && s.total == container.total && s.files == container.files
		if !ok || s.total == 0 || covered || again {
			continue
		}
		if m.kind == "overlay" {
			container = s
		}
		done[m.device] = true
		disks = append(disks, Disk{
			Mount: name(m.path), Type: m.kind,
			TotalBytes: int64(s.total * s.block), UsedBytes: int64((s.total - min(s.free, s.total)) * s.block), FreeBytes: int64(s.available * s.block),
			FilesPercent: share(float64(s.files-min(s.freeFiles, s.files)), float64(s.files)),
		})
	}
	slices.SortFunc(disks, func(a, b Disk) int { return strings.Compare(a.Mount, b.Mount) })
	return disks
}

func (r *reader) readProcesses(now *snapshot) {
	dir, err := os.Open(r.file("proc"))
	if err != nil {
		return
	}
	defer dir.Close()
	now.complete = true
	for {
		names, err := dir.Readdirnames(1024)
		for _, pid := range names {
			if pid[0] < '1' || pid[0] > '9' {
				continue
			}
			now.count++
			if len(now.processes) == maxProcesses {
				now.complete = false
				continue
			}
			// One that ended meanwhile is no longer there.
			if p, ok := parseProcess(r.read("proc/" + pid + "/stat")); ok {
				p.memory = int64(parseOwnPages(r.read("proc/"+pid+"/statm")) * r.page)
				now.processes = append(now.processes, p)
			}
		}
		if err != nil || len(names) == 0 {
			return
		}
	}
}

// containerGroup is the control group of a process in a container, whichever
// program made it.
var containerGroup = regexp.MustCompile(`(?:^|[/-])(?:docker|lxc|libpod|crio|cri-containerd|kubepods)[./-]`)

// busiest lists the processes that use the processor most, and then those that
// have the most memory.
func (r *reader) busiest(now, before *snapshot) []Process {
	type measured struct {
		process
		cpu *float64
	}
	all := make([]measured, len(now.processes))
	var earlier map[int]process
	if before != nil && now.processor != nil {
		earlier = make(map[int]process, len(before.processes))
		for _, p := range before.processes {
			earlier[p.pid] = p
		}
	}
	for i, p := range now.processes {
		all[i].process = p
		if earlier == nil {
			continue
		}
		old, seen := earlier[p.pid]
		if seen = seen && old.started == p.started; !seen && !before.complete {
			continue
		}
		used := p.ticks // it began after the look before
		if seen {
			used -= min(old.ticks, p.ticks)
		}
		all[i].cpu = share(float64(used)/100, now.at.Sub(before.at).Seconds()*float64(now.processor.cores))
	}
	list, listed := []Process{}, map[int]bool{}
	add := func(first func(a, b measured) int) {
		slices.SortFunc(all, func(a, b measured) int { return cmp.Or(first(a, b), cmp.Compare(a.pid, b.pid)) })
		for _, p := range all[:min(busiest, len(all))] {
			if !listed[p.pid] {
				listed[p.pid] = true
				list = append(list, r.describe(now, p.process, p.cpu))
			}
		}
	}
	byMemory := func(a, b measured) int { return cmp.Compare(b.memory, a.memory) }
	add(func(a, b measured) int {
		none := new(float64)
		return cmp.Or(cmp.Compare(*cmp.Or(b.cpu, none), *cmp.Or(a.cpu, none)), byMemory(a, b))
	})
	add(byMemory)
	return list
}

func (r *reader) describe(now *snapshot, p process, cpu *float64) Process {
	d := Process{PID: p.pid, Name: name(p.name), CPUPercent: cpu, MemoryBytes: p.memory, Service: Other}
	dir := "proc/" + strconv.Itoa(p.pid)
	where := ""
	for line := range lines(r.read(dir + "/cgroup")) {
		if rest, ok := strings.CutPrefix(line, "0::"); ok {
			where = rest
		}
	}
	for _, g := range now.groups {
		if where == g.path || strings.HasPrefix(where, g.path+"/") {
			d.Service = g.service
		}
	}
	uid, ok := parseUser(r.read(dir + "/status"))
	switch {
	case !ok: // it ended meanwhile
	case uid != "0" && containerGroup.MatchString(where):
		d.Account = uid // a container has its own accounts, which only share the number
	case r.accounts[uid] != "":
		d.Account = name(r.accounts[uid])
	default:
		d.Account = uid
		// An account that systemd made up for one unit, such as the tunnel.
		if made, err := os.Readlink(r.file("run/systemd/dynamic-uid/direct:" + uid)); err == nil {
			d.Account = name(made)
		}
	}
	return d
}

func (r *reader) system(now *snapshot) System {
	if r.about.Arch == "" || now.at.Sub(r.aboutAt) >= aboutLife {
		r.aboutAt = now.at
		r.accounts = parseAccounts(r.read("etc/passwd"))
		known := func(text string) *string {
			if text = strings.TrimSpace(text); text == "" {
				return nil
			}
			text = name(text)
			return &text
		}
		model := r.about.CPUModel // it stays, and reading it asks every core
		if model == nil {
			model = known(parseSetting(r.read("proc/cpuinfo"), "model name", ":"))
		}
		r.about = System{
			OS: known(parseSetting(r.release(), "PRETTY_NAME", "=")), Hostname: known(string(r.read("proc/sys/kernel/hostname"))),
			Kernel: known(string(r.read("proc/sys/kernel/osrelease"))), Arch: arch(), CPUModel: model, Timezone: known(r.timezone()),
			StartedAt: r.about.StartedAt,
		}
	}
	// The kernel works this time out again at every read and can be off by a second.
	if t := now.processor; t != nil && !t.started.IsZero() && (r.about.StartedAt == nil || t.started.Sub(*r.about.StartedAt).Abs() > 2*time.Second) {
		r.about.StartedAt = &t.started
	}
	return r.about
}

func (r *reader) release() []byte {
	if body := r.read("etc/os-release"); len(body) > 0 {
		return body
	}
	return r.read("usr/lib/os-release")
}

func arch() string {
	switch runtime.GOARCH {
	case "amd64":
		return "x86_64"
	case "arm64":
		return "aarch64"
	}
	return runtime.GOARCH
}

// Zone returns the name of the time zone of this server, such as Europe/Berlin, or ""
// when nobody knows it.
func Zone() string {
	r := reader{root: "/"}
	return zoneName(strings.TrimSpace(r.timezone()))
}

// zoneName leaves out Etc/GMT+3 and its like, which are three hours behind UTC and not
// ahead of it, as everybody reads them.
func zoneName(zone string) string {
	switch zone {
	case "Etc/UTC", "Etc/UCT", "Etc/Universal", "Etc/Zulu":
		return "UTC"
	}
	if strings.HasPrefix(zone, "Etc/") {
		return ""
	}
	return zone
}

// Location is the time zone of this server as it is now. A process that runs for months
// would otherwise keep the one that it was started in.
func Location() *time.Location {
	r := reader{root: "/"}
	return r.location()
}

func (r *reader) location() *time.Location {
	if raw, err := os.ReadFile(r.file("etc/localtime")); err == nil {
		if here, err := time.LoadLocationFromTZData(r.timezone(), raw); err == nil {
			return here
		}
	}
	return time.Local
}

func (r *reader) timezone() string {
	if target, err := os.Readlink(r.file("etc/localtime")); err == nil {
		if _, zone, ok := strings.Cut(filepath.ToSlash(target), "zoneinfo/"); ok {
			return zone
		}
	}
	return string(r.read("etc/timezone"))
}
