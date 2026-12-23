package hoststats

import (
	"context"
	"math"
	"os"
	"os/exec"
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
	if m := stats.Memory; m == nil || m.TotalBytes != whole(t, f[1]) || !close2(m.UsedBytes, whole(t, f[2]), room) || !close2(m.AvailableBytes, whole(t, f[6]), room) {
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

// One process keeps one core busy. It must take the share of one core, and the
// server at least as much.
func TestABusyProcess(t *testing.T) {
	busy := exec.Command("/bin/sh", "-c", "while :; do :; done")
	if err := busy.Start(); err != nil {
		t.Skip(err)
	}
	defer func() { _ = busy.Process.Kill(); _ = busy.Wait() }()
	s := New()
	now(t, s)
	time.Sleep(2 * time.Second)
	stats := now(t, s)
	core := 100 / float64(stats.CPU.Cores)
	if len(stats.Processes) == 0 || stats.Processes[0].PID != busy.Process.Pid {
		t.Fatalf("not the busiest: %+v", stats.Processes)
	}
	// Less than all of the core when others want it as well.
	if p := stats.Processes[0]; *p.CPUPercent < core/2 || *p.CPUPercent > core*1.1 || p.Name != "sh" {
		t.Errorf("%v percent, one core is %v: %+v", *p.CPUPercent, core, p)
	}
	if *stats.CPU.Percent < core/2 {
		t.Errorf("the server is at %v percent", *stats.CPU.Percent)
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
