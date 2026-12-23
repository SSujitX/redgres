package hoststats

import (
	"bytes"
	"iter"
	"math"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// maxName is how much of a name is shown that others chose.
const maxName = 64

// name makes a name of others harmless to show: valid UTF-8, one line, nothing
// invisible that changes the direction of the text.
func name(raw string) string {
	text := strings.TrimSpace(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.In(r, unicode.Cf, unicode.Zl, unicode.Zp) {
			return -1
		}
		return r
	}, strings.ToValidUTF8(raw, "\uFFFD")))
	if utf8.RuneCountInString(text) > maxName {
		text = string([]rune(text)[:maxName])
	}
	if text == "" {
		return "?"
	}
	return text
}

func lines(data []byte) iter.Seq[string] {
	return func(yield func(string) bool) {
		for line := range bytes.Lines(data) {
			if !yield(string(bytes.TrimRight(line, "\n"))) {
				return
			}
		}
	}
}

func number(text string) (uint64, bool) {
	n, err := strconv.ParseUint(text, 10, 64)
	return n, err == nil
}

// processorTimes are hundredths of a second since the start of the server, of all
// cores together.
type processorTimes struct {
	busy, idle, waiting, stolen uint64
	cores                       int
	started                     time.Time
}

// parseStat reads /proc/stat.
func parseStat(data []byte) *processorTimes {
	var t processorTimes
	found := false
	for line := range lines(data) {
		f := strings.Fields(line)
		if len(f) == 0 {
			continue
		}
		switch {
		case f[0] == "cpu" && len(f) >= 5:
			var v [8]uint64 // user nice system idle iowait irq softirq steal; guests are part of user and nice
			for i := range min(len(v), len(f)-1) {
				n, ok := number(f[i+1])
				if !ok {
					return nil
				}
				v[i] = n
			}
			t.busy, t.idle, t.waiting, t.stolen = v[0]+v[1]+v[2]+v[5]+v[6], v[3], v[4], v[7]
			found = true
		case strings.HasPrefix(f[0], "cpu"):
			t.cores++
		case f[0] == "btime" && len(f) == 2:
			if n, ok := number(f[1]); ok && n > 0 && n < math.MaxInt32*4 {
				t.started = time.Unix(int64(n), 0).UTC()
			}
		}
	}
	if !found || t.cores == 0 {
		return nil
	}
	return &t
}

func parseLoad(data []byte) []float64 {
	f := strings.Fields(string(data))
	if len(f) < 3 {
		return nil
	}
	load := make([]float64, 3)
	for i := range load {
		n, err := strconv.ParseFloat(f[i], 64)
		if err != nil || math.IsNaN(n) || math.IsInf(n, 0) || n < 0 {
			return nil
		}
		load[i] = n
	}
	return load
}

// memoryValues reads /proc/meminfo, in bytes.
func memoryValues(data []byte) map[string]int64 {
	values := map[string]int64{}
	for line := range lines(data) {
		key, rest, _ := strings.Cut(line, ":")
		if f := strings.Fields(rest); len(f) == 2 && f[1] == "kB" {
			if n, ok := number(f[0]); ok && n < math.MaxInt64/1024 {
				values[key] = int64(n) * 1024
			}
		}
	}
	return values
}

// parseFileCache is how much memory holds copies of files that are the same on the
// disk, or -1. What programs share, such as the buffers of PostgreSQL, is not in it.
func parseFileCache(data []byte) int64 {
	values := memoryValues(data)
	active, ok1 := values["Active(file)"]
	inactive, ok2 := values["Inactive(file)"]
	if !ok1 || !ok2 {
		return -1
	}
	return max(0, active+inactive-values["Dirty"]-values["Writeback"])
}

func parseMemory(data []byte) *Memory {
	values := memoryValues(data)
	total, available := values["MemTotal"], values["MemAvailable"]
	if _, known := values["MemAvailable"]; !known || total <= 0 {
		return nil
	}
	available = min(available, total)
	return &Memory{
		TotalBytes: total, UsedBytes: total - available, AvailableBytes: available,
		SwapTotalBytes: values["SwapTotal"], SwapUsedBytes: max(0, values["SwapTotal"]-values["SwapFree"]),
	}
}

// flow is what went in and out of one device since it exists.
type flow struct{ in, out uint64 }

// parseNetwork reads /proc/net/dev.
func parseNetwork(data []byte) map[string]flow {
	devices := map[string]flow{}
	for line := range lines(data) {
		device, rest, ok := strings.Cut(line, ":")
		f := strings.Fields(rest)
		if !ok || len(f) < 16 {
			continue
		}
		in, ok1 := number(f[0])
		out, ok2 := number(f[8])
		if ok1 && ok2 {
			devices[strings.TrimSpace(device)] = flow{in, out}
		}
	}
	return devices
}

// parseDiskstats reads /proc/diskstats. Its sectors are 512 bytes on every disk.
func parseDiskstats(data []byte) map[string]flow {
	devices := map[string]flow{}
	for line := range lines(data) {
		f := strings.Fields(line)
		if len(f) < 14 {
			continue
		}
		in, ok1 := number(f[5])
		out, ok2 := number(f[9])
		if ok1 && ok2 {
			devices[f[2]] = flow{in * 512, out * 512}
		}
	}
	return devices
}

var (
	// virtualLink are interfaces whose traffic passes another one too, or never
	// leaves the server. They count only where /sys does not tell.
	virtualLink = regexp.MustCompile(`^(?:lo|docker|br-|bridge|virbr|veth|vnet|cali|cni|flannel|tap|tun|wg|tailscale|dummy|ifb|bond|team|sit|gre|ip6|vxlan)|[.:]`)
	wholeDisk   = regexp.MustCompile(`^(?:[shv]d[a-z]+|xvd[a-z]+|nvme\d+n\d+|mmcblk\d+)$`)
)

type mount struct {
	device string // what is the same for all mounts of one file system
	whole  bool   // not only a directory of it
	path   string
	kind   string
}

// localFileSystems hold data of this server. Those of other computers are left
// out also because asking them can hang.
var localFileSystems = []string{"ext4", "xfs", "btrfs", "zfs", "ext3", "ext2", "f2fs", "bcachefs", "jfs", "nilfs2", "reiserfs", "vfat", "exfat", "ntfs3"}

// parseMounts reads /proc/self/mountinfo. A file system can stand there many
// times; its real place comes first. redgres.service sees parts of the disk
// mounted a second time, because systemd locks it in, and in a container single
// files are mounts.
func parseMounts(data []byte) []mount {
	var all []mount
	for line := range lines(data) {
		about, source, ok := strings.Cut(line, " - ")
		f, g := strings.Fields(about), strings.Fields(source)
		if !ok || len(f) < 6 || len(g) < 2 {
			continue
		}
		m := mount{device: f[2], whole: f[3] == "/", path: unescape(f[4]), kind: g[0]}
		switch {
		case !path.IsAbs(m.path):
			continue
		case m.kind == "zfs": // every dataset is a device of its own; the pool is what fills up
			m.device, _, _ = strings.Cut(g[1], "/")
		case m.kind == "overlay" && m.path == "/": // inside a container
		case !slices.Contains(localFileSystems, m.kind):
			continue
		}
		all = append(all, m)
	}
	slices.SortStableFunc(all, func(a, b mount) int {
		if a.whole != b.whole {
			if a.whole {
				return -1
			}
			return 1
		}
		return len(a.path) - len(b.path)
	})
	return all
}

var octal = regexp.MustCompile(`\\[0-3][0-7]{2}`)

func unescape(text string) string {
	return octal.ReplaceAllStringFunc(text, func(code string) string {
		n, _ := strconv.ParseUint(code[1:], 8, 8)
		return string([]byte{byte(n)})
	})
}

type process struct {
	pid     int
	started uint64 // tells a process from a later one with the same number
	ticks   uint64 // processor time in hundredths of a second
	memory  int64
	name    string
}

// parseProcess reads /proc/<pid>/stat. The name can hold anything, brackets and
// line ends too.
func parseProcess(data []byte) (process, bool) {
	open, end := bytes.IndexByte(data, '('), bytes.LastIndexByte(data, ')')
	if open < 2 || end < open {
		return process{}, false
	}
	pid, err := strconv.Atoi(string(bytes.TrimSpace(data[:open])))
	if err != nil || pid <= 0 {
		return process{}, false
	}
	p := process{pid: pid, name: string(data[open+1 : end])}
	// The state is field 3 of proc(5).
	field := 3
	for value := range bytes.FieldsSeq(data[end+1:]) {
		switch field {
		case 14, 15, 22:
			n, ok := number(string(value))
			if !ok {
				return process{}, false
			}
			if field == 22 {
				p.started = n
				return p, true
			}
			p.ticks += n
		}
		field++
	}
	return process{}, false
}

// parseOwnPages reads /proc/<pid>/statm: what the process has in memory without
// what it shares.
func parseOwnPages(data []byte) uint64 {
	f := strings.Fields(string(data))
	if len(f) < 3 {
		return 0
	}
	resident, ok1 := number(f[1])
	shared, ok2 := number(f[2])
	if !ok1 || !ok2 || shared > resident {
		return 0
	}
	return resident - shared
}

// parseUser returns the account whose rights the process has, out of
// /proc/<pid>/status.
func parseUser(data []byte) (uid string, ok bool) {
	for line := range lines(data) {
		if rest, found := strings.CutPrefix(line, "Uid:"); found {
			f := strings.Fields(rest)
			if len(f) < 2 {
				return "", false
			}
			_, ok := number(f[1])
			return f[1], ok
		}
	}
	return "", false
}

func parseAccounts(passwd []byte) map[string]string {
	accounts := map[string]string{}
	for line := range lines(passwd) {
		if f := strings.Split(line, ":"); len(f) >= 3 && accounts[f[2]] == "" {
			accounts[f[2]] = f[0]
		}
	}
	return accounts
}

// parseValues reads files of a control group such as cpu.stat: a name and a
// number in each line.
func parseValues(data []byte) map[string]uint64 {
	values := map[string]uint64{}
	for line := range lines(data) {
		key, value, _ := strings.Cut(line, " ")
		if n, ok := number(value); ok {
			values[key] = n
		}
	}
	return values
}

// parseSetting finds NAME=value or NAME="value" in /etc/os-release, or
// "name : value" in /proc/cpuinfo.
func parseSetting(data []byte, wanted, sign string) string {
	for line := range lines(data) {
		key, value, ok := strings.Cut(line, sign)
		if ok && strings.TrimSpace(key) == wanted {
			return strings.Trim(strings.TrimSpace(value), `"'`)
		}
	}
	return ""
}
