package hoststats

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

// The files in testdata come from systems with Ubuntu 24.04 (noble) and 26.04
// (resolute). noble-mountinfo-sandbox is what redgres.service sees.
func sample(t testing.TB, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestParseStat(t *testing.T) {
	got := parseStat(sample(t, "noble-stat"))
	want := &processorTimes{busy: 656474 + 2639 + 596697 + 106019, idle: 15143112, waiting: 152384, cores: 6, started: time.Unix(1798024442, 0).UTC()}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("noble: %+v", got)
	}
	if got := parseStat(sample(t, "resolute-stat")); got == nil || got.cores != 6 || got.started.IsZero() {
		t.Fatalf("resolute: %+v", got)
	}
	// Guests are already in user and nice; an old kernel has fewer columns.
	if got := parseStat([]byte("cpu  10 1 5 80 4 1 2 7 6 1\ncpu0 1\nbtime 0\n")); got == nil || got.busy != 19 || got.stolen != 7 || !got.started.IsZero() {
		t.Fatalf("guests: %+v", got)
	}
	if got := parseStat([]byte("cpu 10 1 5 80\ncpu0 1\n")); got == nil || got.busy != 16 || got.idle != 80 {
		t.Fatalf("few columns: %+v", got)
	}
	for _, bad := range []string{"", "cpu", "cpu a b c d\ncpu0 1\n", "cpu -1 2 3 4\ncpu0 1\n", "cpu 1 2 3 4\n", "cpu0 1 2 3 4\n", "\x00\xff\n"} {
		if got := parseStat([]byte(bad)); got != nil {
			t.Errorf("%q: %+v", bad, got)
		}
	}
}

func TestParseLoadAndMemory(t *testing.T) {
	if got := parseLoad(sample(t, "noble-loadavg")); !slices.Equal(got, []float64{4.69, 4.22, 3.15}) {
		t.Errorf("load = %v", got)
	}
	for _, bad := range []string{"", "1 2", "a b c", "NaN 1 1", "+Inf 1 1", "-1 1 1"} {
		if got := parseLoad([]byte(bad)); got != nil {
			t.Errorf("load %q = %v", bad, got)
		}
	}
	got := parseMemory(sample(t, "noble-meminfo"))
	if got == nil || got.TotalBytes != 8089704*1024 || got.AvailableBytes != 6075480*1024 || got.UsedBytes != (8089704-6075480)*1024 || got.SwapTotalBytes != 2<<30 || got.SwapUsedBytes <= 0 {
		t.Errorf("memory = %+v", got)
	}
	if got := parseMemory(sample(t, "resolute-meminfo")); got == nil || got.UsedBytes <= 0 {
		t.Errorf("resolute memory = %+v", got)
	}
	// Inside some containers more is available than there is.
	if got := parseMemory([]byte("MemTotal: 100 kB\nMemAvailable: 300 kB\nSwapTotal: 0 kB\nSwapFree: 9 kB\n")); got == nil || got.UsedBytes != 0 || got.AvailableBytes != 102400 || got.SwapUsedBytes != 0 {
		t.Errorf("too much available: %+v", got)
	}
	for _, bad := range []string{"", "MemTotal: 100 kB\n", "MemTotal: 0 kB\nMemAvailable: 0 kB\n", "MemTotal: 99999999999999999999 kB\nMemAvailable: 1 kB\n", "MemTotal 100 kB\n"} {
		if got := parseMemory([]byte(bad)); got != nil {
			t.Errorf("memory %q = %+v", bad, got)
		}
	}
}

func TestParseFileCache(t *testing.T) {
	for data, want := range map[string]int64{
		string(sample(t, "noble-meminfo")):                        (1280924 + 3288852 - 206520) * 1024,
		string(sample(t, "resolute-meminfo")):                     (1287928 + 3409852 - 24200 - 36) * 1024,
		"Active(file): 5 kB\nInactive(file): 1 kB\nDirty: 9 kB\n": 0,
		"Active(file): 5 kB\n":                                    -1,
		"MemTotal: 9 kB\nMemAvailable: 9 kB\n":                    -1,
		"":                                                        -1,
	} {
		if got := parseFileCache([]byte(data)); got != want {
			t.Errorf("%.40q: %d, want %d", data, got, want)
		}
	}
}

func TestParseDevices(t *testing.T) {
	links := parseNetwork(sample(t, "noble-netdev"))
	if len(links) != 6 || links["eth0"] != (flow{156312546, 4149680}) || links["docker0"] != (flow{252, 526}) {
		t.Errorf("links = %v", links)
	}
	if got := parseNetwork([]byte("ens3:123456789012 1 0 0 0 0 0 0 5 1 0 0 0 0 0 0\nbad: x\n: 1 2\n")); len(got) != 1 || got["ens3"] != (flow{123456789012, 5}) {
		t.Errorf("no space behind the colon: %v", got)
	}
	disks := parseDiskstats(sample(t, "noble-diskstats"))
	if disks["sdd"] != (flow{17845850 * 512, 120105864 * 512}) || disks["loop1"].in == 0 {
		t.Errorf("disks = %v", disks)
	}
	if got := parseDiskstats([]byte("8 0 sda 1 2 3\n\n8 0 sdb a b c d e f g h i j k\n")); len(got) != 0 {
		t.Errorf("bad disks = %v", got)
	}
}

func paths(mounts []mount) (list []string) {
	for _, m := range mounts {
		list = append(list, m.device+" "+m.path)
	}
	return list
}

func TestParseMounts(t *testing.T) {
	// The mounts that systemd adds for the sandbox must not become disks.
	got := paths(parseMounts(sample(t, "noble-mountinfo-sandbox")))
	want := []string{"0:100 /", "8:48 /etc/hosts", "8:48 /etc/hostname", "8:48 /var/lib/docker", "8:48 /etc/resolv.conf", "8:48 /var/lib/containerd"}
	if !slices.Equal(got, want) {
		t.Errorf("sandbox: %q", got)
	}
	if got := paths(parseMounts(sample(t, "resolute-mountinfo"))); len(got) == 0 || !strings.HasSuffix(got[0], " /") {
		t.Errorf("resolute: %q", got)
	}
	got = paths(parseMounts([]byte(`22 1 252:1 / / rw,relatime shared:1 - ext4 /dev/vda1 rw
23 22 252:1 /var/lib/redgres /var/lib/redgres rw - ext4 /dev/vda1 rw
24 22 252:16 / /boot/efi rw - vfat /dev/vda15 rw
25 22 253:0 /www /w rw - xfs /dev/vdb rw
26 22 253:0 / /mnt/my\040data rw shared:2 master:3 - xfs /dev/vdb rw
27 22 0:50 / /mnt/nas rw - nfs4 nas:/x rw
28 22 0:51 / /mnt/far rw - fuse.sshfs x rw
29 22 7:1 / /snap/core/1 ro - squashfs /dev/loop1 ro
30 22 0:52 / /var/lib/docker/overlay2/x/merged rw - overlay overlay rw
31 22 0:60 / /tank rw - zfs tank rw
32 22 0:61 / /tank/a rw - zfs tank/a rw
33 22 0:70 /@ /b rw - btrfs /dev/vdc rw
broken line
34 22 0:71 / relative rw - ext4 /dev/x rw
35 22 0:72 / /cut rw`)))
	want = []string{"252:1 /", "tank /tank", "tank /tank/a", "252:16 /boot/efi", "253:0 /mnt/my data", "253:0 /w", "0:70 /b", "252:1 /var/lib/redgres"}
	if !slices.Equal(got, want) {
		t.Errorf("server: %q", got)
	}
}

func TestParseProcess(t *testing.T) {
	for file, want := range map[string]process{
		"noble-postgres-stat":   {pid: 2415, started: 2801057, ticks: 0 + 9, name: "postgres"},
		"resolute-process-stat": {pid: 1, started: 2822167, ticks: 13 + 8, name: "bash"},
	} {
		if got, ok := parseProcess(sample(t, file)); !ok || got != want {
			t.Errorf("%s: %+v %v", file, got, ok)
		}
	}
	// A program chooses its own name.
	const rest = " S 1 1 1 0 -1 0 0 0 0 0 7 5 9 9 20 0 1 0 77 0 0\n"
	for _, given := range []string{"a) R 9 9 9 (b", "x\ny", "", ")", "\xff\xfe"} {
		got, ok := parseProcess([]byte("42 (" + given + ")" + rest))
		if !ok || got != (process{pid: 42, started: 77, ticks: 12, name: given}) {
			t.Errorf("%q: %+v %v", given, got, ok)
		}
	}
	for _, bad := range []string{"", "42", "42 (a", "a (b)" + rest, "-1 (b)" + rest, "0 (b)" + rest, "42 (a) S 1 2", "42 (a) S 1 1 1 0 -1 0 0 0 0 0 x 5 9 9 20 0 1 0 77", ")("} {
		if got, ok := parseProcess([]byte(bad)); ok {
			t.Errorf("%q: %+v", bad, got)
		}
	}
	if got := parseOwnPages(sample(t, "noble-postgres-statm")); got != 7844-7222 {
		t.Errorf("own pages = %d", got)
	}
	for _, bad := range []string{"", "1 2", "1 2 3", "1 a b"} {
		if got := parseOwnPages([]byte(bad)); got != 0 {
			t.Errorf("own pages of %q = %d", bad, got)
		}
	}
	if uid, ok := parseUser(sample(t, "noble-postgres-status")); !ok || uid != "101" {
		t.Errorf("user = %q", uid)
	}
	if uid, _ := parseUser([]byte("Name:\tx\nUid:\t1000\t0\t0\t0\n")); uid != "0" { // sudo
		t.Errorf("effective user = %q", uid)
	}
	if _, ok := parseUser([]byte("Name:\tUid: 7\nUid:\tx y\n")); ok {
		t.Error("a user that is no number")
	}
}

func TestParseSmallFiles(t *testing.T) {
	for file, want := range map[string]string{"noble-os-release": "Ubuntu 24.04.5 LTS", "resolute-os-release": "Ubuntu 26.04.1 LTS"} {
		if got := parseSetting(sample(t, file), "PRETTY_NAME", "="); got != want {
			t.Errorf("%s: %q", file, got)
		}
	}
	if got := parseSetting([]byte("processor\t: 0\nmodel name\t: AMD EPYC 7543P\n"), "model name", ":"); got != "AMD EPYC 7543P" {
		t.Errorf("model = %q", got)
	}
	if got := parseValues(sample(t, "noble-cgroup-cpu.stat")); got["usage_usec"] != 1381272 {
		t.Errorf("cpu.stat = %v", got)
	}
	if got := parseAccounts([]byte("root:x:0:0:root:/root:/bin/bash\ntoor:x:0:0::/:/bin/sh\nbroken\npostgres:x:101:102::/var/lib/postgresql:/bin/bash\n")); got["0"] != "root" || got["101"] != "postgres" || len(got) != 2 {
		t.Errorf("accounts = %v", got)
	}
}

func TestNamesOfOthersAreHarmless(t *testing.T) {
	for given, want := range map[string]string{
		"postgres":               "postgres",
		"kworker/0:1-events":     "kworker/0:1-events",
		"a\nb\x1b[31mc\x00":      "ab[31mc",
		"\u202egnp.exe\u2066x":   "gnp.exex",
		"\xff\xfeabc":            "\uFFFDabc",
		"":                       "?",
		" \t\n":                  "?",
		strings.Repeat("ä", 200): strings.Repeat("ä", 64),
		"日本語":                    "日本語",
	} {
		if got := name(given); got != want {
			t.Errorf("%q: %q, want %q", given, got, want)
		}
	}
}
