package hoststats

import (
	"strings"
	"time"
)

// Boot tells one start of the server from another. Both are zero where the kernel
// does not say.
func Boot() (id string, startedAt time.Time) {
	r := newReader("/")
	id = strings.TrimSpace(string(r.read("proc/sys/kernel/random/boot_id")))
	if t := parseStat(r.read("proc/stat")); t != nil {
		startedAt = t.started
	}
	return id, startedAt
}

// Names are what the system and the server call themselves. Either is a question mark
// where it cannot be read.
func Names() (system, server string) {
	r := newReader("/")
	return name(parseSetting(r.release(), "PRETTY_NAME", "=")), name(string(r.read("proc/sys/kernel/hostname")))
}

// FileCache is how much memory holds nothing but copies of files, in bytes, or -1
// where the kernel does not say.
func FileCache() int64 { return parseFileCache(newReader("/").read("proc/meminfo")) }

// UnitRuns tells whether a unit of systemd has processes. known is false where
// that cannot be seen.
func UnitRuns(unit string) (runs, known bool) { return newReader("/").unitRuns(unit) }

func (r *reader) unitRuns(unit string) (runs, known bool) {
	if !r.exists(systemUnit) || !r.exists(groups+"/cgroup.controllers") {
		return false, false
	}
	return len(r.members(systemUnit+unit)) > 0, true
}
