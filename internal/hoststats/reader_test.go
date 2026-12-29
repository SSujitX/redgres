package hoststats

import (
	"encoding/binary"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// fakeServer is a directory that looks like the root of a server.
type fakeServer struct {
	testing.TB
	r *reader
}

func newFakeServer(t testing.TB) *fakeServer {
	f := &fakeServer{TB: t, r: newReader(t.TempDir())}
	f.r.page = 4096
	f.r.space = func(string) (space, bool) { return space{}, false }
	for file, source := range map[string]string{"proc/stat": "stat", "proc/meminfo": "meminfo", "proc/loadavg": "loadavg", "proc/diskstats": "diskstats", "proc/net/dev": "netdev", "etc/os-release": "os-release", "proc/self/mountinfo": "mountinfo-sandbox"} {
		f.write(file, string(sample(t, "noble-"+source)))
	}
	f.write("sys/fs/cgroup/cgroup.controllers", "cpu memory\n")
	f.write("etc/passwd", "root:x:0:0::/root:/bin/sh\npostgres:x:101:101::/:/bin/sh\nother:x:999:999::/:/bin/sh\n")
	return f
}

func (f *fakeServer) write(name, content string) {
	f.Helper()
	path := f.r.file(name)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		f.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		f.Fatal(err)
	}
}

func (f *fakeServer) process(pid int, name string, uid, ticks, ownPages int, group string) {
	f.Helper()
	dir := fmt.Sprintf("proc/%d/", pid)
	f.write(dir+"stat", fmt.Sprintf("%d (%s) S 1 1 1 0 -1 0 0 0 0 0 %d 0 0 0 20 0 1 0 %d 0 0\n", pid, name, ticks, pid*10))
	f.write(dir+"statm", fmt.Sprintf("9999 %d 50 0 0 0 0\n", ownPages+50))
	f.write(dir+"status", fmt.Sprintf("Name:\t%s\nUid:\t%d\t%d\t%d\t%d\n", name, uid, uid, uid, uid))
	f.write(dir+"cgroup", "0::"+group+"\n")
}

func (f *fakeServer) group(path string, usage, current, cache int, pids ...int) {
	f.Helper()
	dir := "sys/fs/cgroup" + path + "/"
	f.write(dir+"cgroup.procs", strings.Trim(strings.ReplaceAll(fmt.Sprint(pids), " ", "\n"), "[]")+"\n")
	f.write(dir+"cpu.stat", fmt.Sprintf("usage_usec %d\nuser_usec 1\n", usage))
	f.write(dir+"memory.current", fmt.Sprintf("%d\n", current))
	f.write(dir+"memory.stat", fmt.Sprintf("anon 1\nfile %d\ninactive_file %d\nactive_file %d\nslab_reclaimable %d\n", cache, cache-300, 200, 100))
}

func (f *fakeServer) processor(busy, idle, waiting, stolen int) {
	f.write("proc/stat", fmt.Sprintf("cpu  %d 0 0 %d %d 0 0 %d 0 0\ncpu0 1\ncpu1 1\ncpu2 1\ncpu3 1\nbtime 1798024442\n", busy, idle, waiting, stolen))
}

// after compares two looks that are exactly ten seconds apart.
func (f *fakeServer) after(change func()) Stats {
	f.Helper()
	before, _ := f.r.look(nil)
	change()
	before.at = time.Now().Add(-10 * time.Second)
	_, stats := f.r.look(before)
	return stats
}

const (
	unitPostgres = "/system.slice/system-postgresql.slice/postgresql@18-main.service"
	unitRedgres  = "/system.slice/redgres.service"
	inDocker     = "/system.slice/docker-"
)

// AlmaLinux has no slice of its own for PostgreSQL.
func TestPostgresOnAlmaLinux(t *testing.T) {
	t.Parallel()
	f := newFakeServer(t)
	const unit = "/system.slice/postgresql-18.service"
	f.group(unit, 1_000_000, 90_000, 40_000, 100, 101)
	f.process(100, "postgres", 26, 0, 300, unit)
	f.process(101, "postgres", 26, 0, 10, unit)
	f.group("/system.slice/postgresql-setup.service", 1, 70_000, 0, 102)
	stats := f.after(func() {})
	if got := stats.Services[0]; got.ID != PostgreSQL || !got.Running || got.Processes != 2 || got.MemoryBytes == nil || *got.MemoryBytes != 50_000 {
		t.Errorf("PostgreSQL: %+v", got)
	}
}

func TestTheNameOfATimeZone(t *testing.T) {
	for zone, want := range map[string]string{
		"Europe/Berlin": "Europe/Berlin", "UTC": "UTC", "Etc/UTC": "UTC", "Etc/Zulu": "UTC", "Etc/GMT+3": "", "": "",
	} {
		if got := zoneName(zone); got != want {
			t.Errorf("%q is called %q, want %q", zone, got, want)
		}
	}
}

// The console runs for months, and Go reads the time zone only once.
func TestTheTimeZoneOfTheServerCanChange(t *testing.T) {
	t.Parallel()
	f := newFakeServer(t)
	if got := f.r.location(); got != time.Local {
		t.Errorf("without a file: %s", got)
	}
	for hours, name := range map[int]string{1: "CET", 6: "+06"} {
		seconds := binary.BigEndian.AppendUint32(nil, uint32(hours*3600))
		// Version 1 of RFC 9636: 15 unused bytes, 6 counts, one type, its name.
		f.write("etc/localtime", "TZif"+strings.Repeat("\x00", 16)+strings.Repeat("\x00", 16)+"\x00\x00\x00\x01"+"\x00\x00\x00\x04"+string(seconds)+"\x00\x00"+name+"\x00")
		if zone, offset := time.Now().In(f.r.location()).Zone(); zone != name || offset != hours*3600 {
			t.Errorf("the zone is %s with %d seconds, want %s", zone, offset, name)
		}
	}
	f.write("etc/localtime", "no time zone")
	if got := f.r.location(); got != time.Local {
		t.Errorf("with a broken file: %s", got)
	}
}

func near(got *float64, want float64) bool { return got != nil && *got > want-0.2 && *got < want+0.2 }

func TestLookAtABusyServer(t *testing.T) {
	t.Parallel()
	f := newFakeServer(t)
	f.processor(1000, 5000, 100, 10)
	f.write("proc/meminfo", "MemTotal: 1000000 kB\nMemAvailable: 600000 kB\nSwapTotal: 0 kB\nSwapFree: 0 kB\n")
	f.group(unitPostgres, 1_000_000, 90_000, 40_000, 100, 101)
	f.group(unitRedgres, 500_000, 9_000, 4_000, 200)
	f.group(inDocker+"aa.scope", 100, 5_000, 1_000, 300)
	f.group(inDocker+"bb.scope", 100, 5_000, 1_000, 301)
	f.process(100, "postgres", 101, 50, 300, unitPostgres)
	f.process(101, "postgres", 101, 0, 10, unitPostgres)
	f.process(200, "redgres", 998, 10, 20, unitRedgres)
	f.process(300, "redis-server", 999, 0, 30, inDocker+"aa.scope")
	f.process(301, "redis-server", 999, 0, 40, inDocker+"bb.scope")
	f.process(400, "backup", 0, 0, 5, "/user.slice/x")
	f.process(2, "kthreadd", 0, 0, 0, "/")
	f.write("proc/300/mountinfo", string(sample(t, "noble-redis-mountinfo")))
	f.write("proc/301/mountinfo", "1 2 8:1 /srv/cache /data rw - ext4 /dev/sda rw\n")
	f.write("etc/redgres/expert-tools-compose.yml", "")
	for _, disk := range []string{"sdc", "sdd"} {
		f.write("sys/block/"+disk+"/device/x", "")
	}
	f.write("sys/class/net/eth0/device/x", "")

	stats := f.after(func() {
		// Ten seconds of four cores are 4000 hundredths: a quarter busy.
		f.processor(2000, 7800, 300, 110)
		f.group(unitPostgres, 1_000_000+8_000_000, 90_000, 40_000, 100, 101)
		f.group(unitRedgres, 200_000, 9_000, 4_000, 200) // it began again
		f.process(100, "postgres", 101, 50+800, 300, unitPostgres)
		f.write("proc/diskstats", strings.Replace(string(sample(t, "noble-diskstats")), "sdd 203322 45488 17845850 264246 908662 2020821 120105864", "sdd 203322 45488 17845870 264246 908662 2020821 120105964", 1))
		f.write("proc/net/dev", "eth0: 156322546 1 0 0 0 0 0 0 4150680 1 0 0 0 0 0 0\ndocker0: 99999999 1 0 0 0 0 0 0 99999999 1 0 0 0 0 0 0\n")
	})

	if c := stats.CPU; !near(c.Percent, 24.4) || !near(c.WaitingPercent, 4.88) || !near(c.StolenPercent, 2.44) || c.Cores != 4 || len(c.Load) != 3 {
		t.Errorf("cpu: %v %v %v %+v", *c.Percent, *c.WaitingPercent, *c.StolenPercent, c)
	}
	if n := stats.Network; n == nil || *n.ReceivedPerSecond != 1000 || *n.SentPerSecond != 100 || n.ReceivedBytes != 156322546 {
		t.Errorf("network: %+v", n)
	}
	if d := stats.DiskActivity; d == nil || d.ReadPerSecond != 1024 || d.WrittenPerSecond != 5120 {
		t.Errorf("disk activity: %+v", d)
	}

	type row struct {
		id        string
		running   bool
		cpu       float64
		memory    int64
		processes int
	}
	var got []row
	for _, s := range stats.Services {
		got = append(got, row{s.ID, s.Running, *s.CPUPercent, *s.MemoryBytes, s.Processes})
	}
	const known = 50_000 + 5_000 + 4_000
	want := []row{
		{PostgreSQL, true, 20, 50_000, 2},
		{Redis, true, 0, 4_000, 1},
		{Redgres, true, 0.5, 5_000, 1},
		{PgAdmin, false, 0, 0, 0},
		{RedisInsight, false, 0, 0, 0},
		{Other, true, 3.9, 400_000*1024 - known, 3},
	}
	if len(got) != len(want) {
		t.Fatalf("services: %+v", got)
	}
	for i := range want {
		if !near(&got[i].cpu, want[i].cpu) {
			t.Errorf("%s: %v percent, want %v", want[i].id, got[i].cpu, want[i].cpu)
		}
		got[i].cpu = want[i].cpu
		if got[i] != want[i] {
			t.Errorf("service: %+v, want %+v", got[i], want[i])
		}
	}

	first := stats.Processes[0]
	if first.PID != 100 || first.Name != "postgres" || first.Account != "postgres" || first.Service != PostgreSQL || !near(first.CPUPercent, 20) || first.MemoryBytes != 300*4096 {
		t.Errorf("busiest: %+v", first)
	}
	accounts := map[int]string{}
	for _, p := range stats.Processes {
		if accounts[p.PID] != "" {
			t.Errorf("%d is listed twice", p.PID)
		}
		accounts[p.PID] = p.Account + " " + p.Service
	}
	// In a container the number 999 is not the account "other" of this server.
	for pid, want := range map[int]string{200: "998 redgres", 300: "999 redis", 301: "999 other", 400: "root other", 2: "root other"} {
		if accounts[pid] != want {
			t.Errorf("%d: %q, want %q", pid, accounts[pid], want)
		}
	}
}

func TestWhichRedisIsMeant(t *testing.T) {
	t.Parallel()
	f := newFakeServer(t)
	redis := func() (paths []string) {
		now, _ := f.r.look(nil)
		for _, g := range now.groups {
			if g.service == Redis {
				paths = append(paths, g.path)
			}
		}
		return paths
	}
	f.process(301, "redis-server", 999, 0, 40, inDocker+"bb.scope")
	f.group(inDocker+"bb.scope", 1, 1, 1000, 301)
	if got := redis(); !slices.Equal(got, []string{inDocker + "bb.scope"}) {
		t.Errorf("only somebody's container: %q", got)
	}
	f.process(302, "redis-server", 110, 0, 40, "/system.slice/redis-server.service")
	f.group("/system.slice/redis-server.service", 1, 1, 1000, 302)
	if got := redis(); !slices.Equal(got, []string{"/system.slice/redis-server.service"}) {
		t.Errorf("a package too: %q", got)
	}
	// Docker without systemd puts its groups elsewhere.
	f.process(300, "redis-server", 999, 0, 30, "/docker/aa")
	f.group("/docker/aa", 1, 1, 1000, 300)
	f.write("proc/300/mountinfo", string(sample(t, "noble-redis-mountinfo")))
	if got := redis(); !slices.Equal(got, []string{"/docker/aa"}) {
		t.Errorf("ours too: %q", got)
	}
	// An update of Redgres has put another file in the place of its settings.
	f.r.containers = nil
	f.write("proc/300/mountinfo", strings.Replace(string(sample(t, "noble-redis-mountinfo")), "/redgres/redis.conf ", "/redgres/redis.conf//deleted ", 1))
	if got := redis(); !slices.Equal(got, []string{"/docker/aa"}) {
		t.Errorf("ours after an update: %q", got)
	}
	// It is remembered, and forgotten when the container is gone.
	f.write("proc/300/mountinfo", "")
	if got := redis(); !slices.Equal(got, []string{"/docker/aa"}) || len(f.r.containers) != 1 {
		t.Errorf("remembered: %q", got)
	}
	f.write("sys/fs/cgroup/docker/aa/cgroup.procs", "")
	if got := redis(); !slices.Equal(got, []string{"/system.slice/redis-server.service"}) || len(f.r.containers) != 0 {
		t.Errorf("gone: %q", got)
	}
}

func TestNothingCanBeMeasured(t *testing.T) {
	t.Parallel()
	f := &fakeServer{TB: t, r: newReader(t.TempDir())}
	stats := f.after(func() {})
	raw, err := json.Marshal(stats)
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	for _, part := range []string{"cpu", "memory", "disks", "disk_activity", "network"} {
		if value, present := got[part]; !present || value != nil {
			t.Errorf("%s = %v", part, value)
		}
	}
	for _, part := range []string{"services", "processes"} {
		if list, ok := got[part].([]any); !ok || len(list) != 0 {
			t.Errorf("%s = %v", part, got[part])
		}
	}
}

func TestStrangeFilesDoNotBreakIt(t *testing.T) {
	t.Parallel()
	junk := []string{"", "\n", "\x00\x00\x00", strings.Repeat("9", 5000), strings.Repeat("cpu 1 2 3\n", 9), "(((", ")))", ": : :\n", " - - \n", strings.Repeat("a b c d e f g h i j k l m n o p - q r s\n", 3)}
	for i, text := range junk {
		t.Run(fmt.Sprint(i), func(t *testing.T) {
			t.Parallel()
			f := newFakeServer(t)
			f.process(7, "x", 0, 1, 1, unitRedgres)
			f.group(unitRedgres, 1, 1, 1000, 7)
			for _, file := range []string{"proc/stat", "proc/meminfo", "proc/loadavg", "proc/diskstats", "proc/net/dev", "proc/self/mountinfo", "proc/7/stat", "proc/7/statm", "proc/7/status", "proc/7/cgroup", "etc/passwd", "etc/os-release",
				"sys/fs/cgroup" + unitRedgres + "/cpu.stat", "sys/fs/cgroup" + unitRedgres + "/memory.stat", "sys/fs/cgroup" + unitRedgres + "/memory.current"} {
				f.write(file, text)
				if _, err := json.Marshal(f.after(func() {})); err != nil {
					t.Errorf("%s with %.20q: %v", file, text, err)
				}
			}
		})
	}
}

func TestReadsAreBounded(t *testing.T) {
	t.Parallel()
	f := newFakeServer(t)
	f.write("big", strings.Repeat("0123456789\n", maxFile/5))
	if got := f.r.read("big"); len(got) > maxFile || len(got) < maxFile-20 || got[len(got)-1] != '\n' {
		t.Errorf("read %d bytes", len(got))
	}
	if got := f.r.read("proc/loadavg"); string(got) != string(sample(t, "noble-loadavg")) {
		t.Errorf("after a big one: %q", got)
	}
	if got := f.r.read("proc"); got != nil {
		t.Errorf("a directory: %q", got)
	}
}

func TestDevicesCountOnce(t *testing.T) {
	t.Parallel()
	f := newFakeServer(t)
	links := func(names ...string) string {
		all := map[string]flow{}
		for _, n := range names {
			all[n] = flow{1, 1}
		}
		var kept []string
		for n := range f.r.networkLinks(all) {
			kept = append(kept, n)
		}
		slices.Sort(kept)
		return strings.Join(kept, " ")
	}
	// Without /sys only the names tell.
	if got := links("lo", "eth0", "docker0", "br-1a2b", "veth12", "wg0", "tun0", "ens3.100"); got != "eth0" {
		t.Errorf("by name: %q", got)
	}
	for _, card := range []string{"ens3", "eth1", "enP1"} {
		f.write("sys/class/net/"+card+"/device/x", "")
	}
	f.write("sys/class/net/enP1/master/device/x", "") // the fast half of eth1
	if got := links("lo", "ens3", "eth1", "enP1", "bond0", "docker0"); got != "ens3 eth1" {
		t.Errorf("by /sys: %q", got)
	}
	disks := func() string {
		var kept []string
		for n := range f.r.wholeDisks(map[string]flow{"sda": {}, "sda1": {}, "nvme0n1": {}, "nvme0n1p1": {}, "dm-0": {}, "loop0": {}, "md0": {}, "vda": {}, "xvda": {}, "ram0": {}, "sr0": {}}) {
			kept = append(kept, n)
		}
		slices.Sort(kept)
		return strings.Join(kept, " ")
	}
	if got := disks(); got != "nvme0n1 sda vda xvda" {
		t.Errorf("disks by name: %q", got)
	}
	f.write("sys/block/vda/device/x", "")
	if got := disks(); got != "vda" {
		t.Errorf("disks by /sys: %q", got)
	}
}

func TestDisks(t *testing.T) {
	t.Parallel()
	f := newFakeServer(t)
	f.write("proc/self/mountinfo", `22 1 252:1 / / rw - ext4 /dev/vda1 rw
23 22 252:1 /var/lib/redgres /var/lib/redgres rw - ext4 /dev/vda1 rw
24 22 253:0 / /home rw - ext4 /dev/vdb rw
25 22 254:0 / /srv rw - xfs /dev/vdc rw
26 22 0:70 /@ /data rw - btrfs /dev/vdd rw
`)
	f.r.space = func(path string) (space, bool) {
		rel, _ := filepath.Rel(f.r.root, path)
		s, ok := map[string]space{
			".":    {"252:1", 4096, 1000, 400, 350, 200, 150},
			"home": {"0:25", 4096, 10, 10, 10, 10, 10}, // systemd put something empty on top
			"srv":  {"254:0", 512, 10, 20, 5, 0, 0},    // more free than there is
			"data": {"0:71", 4096, 100, 40, 40, 0, 0},
		}[filepath.ToSlash(rel)]
		return s, ok
	}
	got := f.after(func() {}).Disks
	if len(got) != 3 || got[0].Mount != "/" || got[1].Mount != "/data" || got[2].Mount != "/srv" {
		t.Fatalf("disks: %+v", got)
	}
	if d := got[0]; d.TotalBytes != 4096000 || d.UsedBytes != 600*4096 || d.FreeBytes != 350*4096 || !near(d.FilesPercent, 25) || d.Type != "ext4" {
		t.Errorf("/: %+v", d)
	}
	if got[1].FilesPercent != nil || got[2].UsedBytes != 0 {
		t.Errorf("others: %+v", got[1:])
	}
}

// The root of a container is a part of a disk that can also be mounted in it.
func TestDisksInAContainer(t *testing.T) {
	t.Parallel()
	f := newFakeServer(t)
	f.write("proc/self/mountinfo", `22 1 0:70 / / rw - overlay overlay rw
23 22 8:48 /volumes/a /var/lib/docker rw - ext4 /dev/sdd rw
24 22 8:64 /b /backup rw - ext4 /dev/sde rw
`)
	f.r.space = func(path string) (space, bool) {
		rel, _ := filepath.Rel(f.r.root, path)
		s, ok := map[string]space{
			".":              {"0:70", 4096, 1000, 400, 350, 200, 150},
			"var/lib/docker": {"8:48", 4096, 1000, 399, 349, 200, 149}, // somebody wrote in between
			"backup":         {"8:64", 4096, 1000, 400, 350, 300, 150},
		}[filepath.ToSlash(rel)]
		return s, ok
	}
	got := f.after(func() {}).Disks
	if len(got) != 2 || got[0].Mount != "/" || got[0].Type != "overlay" || got[1].Mount != "/backup" {
		t.Fatalf("disks: %+v", got)
	}
}

func TestCountersThatGoBack(t *testing.T) {
	t.Parallel()
	f := newFakeServer(t)
	f.processor(1000, 5000, 100, 0)
	f.process(100, "postgres", 101, 900, 1, "/")
	f.process(101, "worker", 101, 900, 1, "/")
	stats := f.after(func() {
		f.processor(1100, 5100, 50, 0) // the time spent waiting may do that
		f.process(100, "postgres", 101, 10, 1, "/")
		f.write("proc/net/dev", "eth0: 5 1 0 0 0 0 0 0 5 1 0 0 0 0 0 0\nens9: 5000 1 0 0 0 0 0 0 5000 1 0 0 0 0 0 0\n")
		// The number of a process that ended, given again.
		f.write("proc/101/stat", "101 (new) S 1 1 1 0 -1 0 0 0 0 0 40 0 0 0 20 0 1 0 999999 0 0\n")
	})
	if !near(stats.CPU.Percent, 50) || *stats.CPU.WaitingPercent != 0 {
		t.Errorf("cpu: %v %v", *stats.CPU.Percent, *stats.CPU.WaitingPercent)
	}
	if *stats.Network.ReceivedPerSecond != 0 || *stats.Network.SentPerSecond != 0 {
		t.Errorf("network: %v %v", *stats.Network.ReceivedPerSecond, *stats.Network.SentPerSecond)
	}
	for _, p := range stats.Processes {
		if want := map[int]float64{100: 0, 101: 1}[p.PID]; *p.CPUPercent != want {
			t.Errorf("%d: %v percent, want %v", p.PID, *p.CPUPercent, want)
		}
	}
}

func TestOnlyTheBusiestAndTheLargest(t *testing.T) {
	t.Parallel()
	f := newFakeServer(t)
	f.processor(1000, 5000, 0, 0)
	for pid := 1000; pid < 1060; pid++ {
		f.process(pid, "p", 0, 0, pid-1000, "/")
	}
	stats := f.after(func() {
		f.processor(2000, 6000, 0, 0)
		for pid := 1000; pid < 1020; pid++ {
			f.process(pid, "p", 0, pid-990, pid-1000, "/")
		}
	})
	if len(stats.Processes) != 40 || stats.Processes[0].PID != 1019 || stats.Processes[19].PID != 1000 || stats.Processes[20].PID != 1059 || stats.Processes[39].PID != 1040 {
		t.Errorf("%d processes: %+v", len(stats.Processes), stats.Processes)
	}
}

func TestUnitRuns(t *testing.T) {
	t.Parallel()
	f := newFakeServer(t)
	if _, known := f.r.unitRuns("redgres-care.service"); known {
		t.Error("known without any unit")
	}
	f.group(unitRedgres, 1, 1, 1000, 7)
	if runs, known := f.r.unitRuns("redgres-care.service"); runs || !known {
		t.Errorf("not there: %v %v", runs, known)
	}
	f.group("/system.slice/redgres-care.service", 1, 1, 1000, 8)
	if runs, known := f.r.unitRuns("redgres-care.service"); !runs || !known {
		t.Errorf("there: %v %v", runs, known)
	}
}
