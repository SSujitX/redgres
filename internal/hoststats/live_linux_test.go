package hoststats

import (
	"context"
	"math"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

// output runs a program that also knows the answer.
func output(t *testing.T, name string, args ...string) string {
	t.Helper()
	path, err := exec.LookPath(name)
	if err != nil {
		t.Skipf("no %s here", name)
	}
	cmd := exec.Command(path, args...)
	cmd.Env = append(os.Environ(), "LC_ALL=C")
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return string(out)
}

func whole(t *testing.T, text string) int64 {
	t.Helper()
	n, err := strconv.ParseInt(text, 10, 64)
	if err != nil {
		t.Fatal(err)
	}
	return n
}

func close2(a, b, by int64) bool { return max(a-b, b-a) <= by }

func now(t *testing.T, s *Sampler) Stats {
	t.Helper()
	stats, err := s.Now(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return stats
}

func TestAgainstFreeAndDf(t *testing.T) {
	const room = 128 << 20 // others work on this machine too
	stats := now(t, New())
	f := strings.Fields(strings.Split(output(t, "free", "-b"), "\n")[1])
	// Not its column "used": before free 4.0, as on Ubuntu 22.04, that leaves out all of the cache.
	total, available := whole(t, f[1]), whole(t, f[6])
	if m := stats.Memory; m == nil || m.TotalBytes != total || !close2(m.UsedBytes, total-available, room) || !close2(m.AvailableBytes, available, room) {
		t.Errorf("memory %+v, free says %v", m, f)
	}
	if len(stats.Disks) == 0 || stats.Disks[0].Mount != "/" {
		t.Fatalf("disks: %+v", stats.Disks)
	}
	for _, d := range stats.Disks {
		f := strings.Fields(strings.Split(output(t, "df", "-B1", "--output=size,used,avail,ipcent,fstype", d.Mount), "\n")[1])
		if d.TotalBytes != whole(t, f[0]) || !close2(d.UsedBytes, whole(t, f[1]), room) || !close2(d.FreeBytes, whole(t, f[2]), room) || d.Type != f[4] {
			t.Errorf("%+v, df says %v", d, f)
		}
		if p := strings.TrimSuffix(f[3], "%"); p != "-" && (d.FilesPercent == nil || math.Abs(*d.FilesPercent-float64(whole(t, p))) > 1.1) {
			t.Errorf("files of %s: %v, df says %s", d.Mount, d.FilesPercent, p)
		}
	}
	if stats.System.Hostname == nil || *stats.System.Hostname != strings.TrimSpace(output(t, "uname", "-n")) || *stats.System.Kernel != strings.TrimSpace(output(t, "uname", "-r")) || stats.System.Arch != strings.TrimSpace(output(t, "uname", "-m")) {
		t.Errorf("system: %+v", stats.System)
	}
}

// One process keeps a core busy. It must take the share that the kernel counts for
// it, and the server at least as much. On a machine with other work that is less than
// one core, and others may be busier.
func TestABusyProcess(t *testing.T) {
	busy := exec.Command("/bin/sh", "-c", "while :; do :; done")
	if err := busy.Start(); err != nil {
		t.Skip(err)
	}
	defer func() { _ = busy.Process.Kill(); _ = busy.Wait() }()
	r := newReader("/")
	spent := func() (seconds float64, at time.Time) {
		p, ok := parseProcess(r.read("proc/" + strconv.Itoa(busy.Process.Pid) + "/stat"))
		if !ok {
			t.Fatal("the busy process is gone")
		}
		return float64(p.ticks) / 100, time.Now()
	}
	// The sampler looks somewhere between the two looks before and between the two after,
	// so its share lies between the least and the most that these four allow.
	s := New()
	used0, at0 := spent()
	now(t, s)
	used1, at1 := spent()
	time.Sleep(2 * time.Second)
	used2, at2 := spent()
	stats := now(t, s)
	used3, at3 := spent()
	const ticks = 0.03 // the kernel counts in hundredths of a second
	core := 100 / float64(stats.CPU.Cores)
	least := (used2 - used1 - ticks) / at3.Sub(at0).Seconds() * core
	most := (used3 - used0 + ticks) / at2.Sub(at1).Seconds() * core
	at := slices.IndexFunc(stats.Processes, func(p Process) bool { return p.PID == busy.Process.Pid })
	if at < 0 {
		t.Fatalf("not among the busiest: %+v", stats.Processes)
	}
	if p := stats.Processes[at]; p.Name != "sh" || p.CPUPercent == nil || *p.CPUPercent < least || *p.CPUPercent > most {
		t.Errorf("%+v, the kernel says between %v and %v percent, one core is %v", p, least, most, core)
	}
	for i, p := range stats.Processes[:at] {
		if *p.CPUPercent < *stats.Processes[i+1].CPUPercent {
			t.Errorf("process %d comes before a busier one", p.PID)
		}
	}
	if *stats.CPU.Percent < least-core/10 {
		t.Errorf("the server is at %v percent, one process at %v or more", *stats.CPU.Percent, least)
	}
}

// A program that renames itself into something ugly.
func TestAnUglyName(t *testing.T) {
	script := "import time\nopen('/proc/self/comm','wb').write(b'a) R 1\\n\\x1b[31m')\ntime.sleep(20)\n"
	cmd := exec.Command("python3", "-c", script)
	if err := cmd.Start(); err != nil {
		t.Skip("no python3 here")
	}
	defer func() { _ = cmd.Process.Kill(); _ = cmd.Wait() }()
	r := newReader("/")
	for range 100 {
		if p, ok := parseProcess(r.read("proc/" + strconv.Itoa(cmd.Process.Pid) + "/stat")); ok && strings.HasPrefix(p.name, "a)") {
			if got := name(p.name); got != "a) R 1[31m" {
				t.Fatalf("name = %q of %q", got, p.name)
			}
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("the process has no such name")
}

// BenchmarkLook with PROCESSES=500 says what one measurement costs.
func BenchmarkLook(b *testing.B) {
	extra, _ := strconv.Atoi(os.Getenv("PROCESSES"))
	for range extra {
		cmd := exec.Command("sleep", "600")
		if err := cmd.Start(); err != nil {
			b.Fatal(err)
		}
		defer func() { _ = cmd.Process.Kill(); _ = cmd.Wait() }()
	}
	r := newReader("/")
	last, _ := r.look(nil)
	b.ReportAllocs()
	for b.Loop() {
		last, _ = r.look(last)
	}
	b.ReportMetric(float64(last.count), "processes")
}
