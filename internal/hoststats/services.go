package hoststats

import (
	"cmp"
	"path"
	"slices"
	"strconv"
	"strings"
)

// Which control group belongs to which service. systemd gives every unit one, and
// Docker every container.
//
// The name of a container is only known to the Docker socket, which is as good as
// root. But the directories that a container was given stand in the mountinfo of
// its processes, and the installer gives each of the three its own
// (deploy/lib/mutate.sh). A database that somebody else runs in a container is
// known by the name of the program, and counts only when this server has no
// other. Programs in containers that nothing of this fits are part of Other.

const (
	groups     = "sys/fs/cgroup"
	systemUnit = groups + "/system.slice/"

	// maxGroups and maxMembers bound what one container can make us read by
	// making groups of its own.
	maxGroups  = 64
	maxMembers = 5000
)

var units = []struct{ service, pattern string }{
	{PostgreSQL, "system-postgresql.slice/postgresql@*.service"},
	{PostgreSQL, "postgresql-[0-9]*.service"}, // AlmaLinux
	{PgBouncer, "pgbouncer.service"},
	{Redis, "redis-server.service"}, // a Redis that was here before Redgres
	{Redis, "redis.service"},
	{Redgres, "redgres.service"},
	{Tunnel, "cloudflared-redgres.service"},
}

// ours are the mounts that only the containers of the installer have.
var ours = []struct{ service, source, target string }{
	{Redis, "/redgres/redis.conf", "/usr/local/etc/redis/redis.conf"},
	{PgAdmin, "/redgres/pgadmin", "/var/lib/pgadmin"},
	{RedisInsight, "/redgres/redisinsight", "/data"},
}

var programs = map[string]string{"postgres": PostgreSQL, "pgbouncer": PgBouncer, "redis-server": Redis}

// installed are files that say that a service exists here although it does not run.
var installed = []struct{ service, pattern string }{
	{PostgreSQL, "etc/postgresql/*/*/postgresql.conf"},
	{PgBouncer, "etc/pgbouncer/pgbouncer.ini"},
	{Redis, "etc/redgres/redis-compose.yml"},
	{Redgres, "etc/systemd/system/redgres.service"},
	{Tunnel, "var/lib/redgres/secrets/cloudflared-tunnel-token"},
	{PgAdmin, "etc/redgres/expert-tools-compose.yml"},
	{RedisInsight, "etc/redgres/expert-tools-compose.yml"},
}

// How sure it is that a group belongs to a service. Only the best ones count.
const (
	byMount = iota
	byUnit
	byProgram
)

type group struct {
	path    string // below the root of the control groups
	service string
	rank    int
	members int
	usage   uint64 // microseconds of processor time
	timed   bool   // usage is known
	memory  *int64
}

// services finds the groups of the services. It returns false when this system
// has no control groups of the second version.
func (r *reader) services(names map[int]string) ([]group, bool) {
	if !r.exists(groups + "/cgroup.controllers") {
		return nil, false
	}
	var found []group
	add := func(dir, service string, rank int, members []int) {
		g := group{path: strings.TrimPrefix(dir, groups), service: service, rank: rank, members: len(members)}
		if usage, ok := parseValues(r.read(dir + "/cpu.stat"))["usage_usec"]; ok {
			g.usage, g.timed = usage, true
		}
		g.memory = r.groupMemory(dir)
		found = append(found, g)
	}
	for _, unit := range units {
		for _, dir := range r.glob(systemUnit + unit.pattern) {
			if members := r.members(dir); len(members) > 0 {
				add(dir, unit.service, byUnit, members)
			}
		}
	}
	// With and without the systemd driver of Docker.
	running := r.glob(systemUnit + "docker-*.scope")
	for _, id := range r.directories(groups + "/docker") {
		running = append(running, groups+"/docker/"+id)
	}
	alive := map[string]string{}
	for _, dir := range running {
		members := r.members(dir)
		if len(members) == 0 {
			continue
		}
		// Only a match is remembered: a container that is just starting does not have
		// its mounts yet.
		if service := cmp.Or(r.containers[dir], r.byMounts(members)); service != "" {
			alive[dir] = service
			add(dir, service, byMount, members)
			continue
		}
		for _, pid := range members {
			if service := programs[names[pid]]; service != "" {
				add(dir, service, byProgram, members)
				break
			}
		}
	}
	r.containers = alive

	best := map[string]int{}
	for _, g := range found {
		if rank, seen := best[g.service]; !seen || g.rank < rank {
			best[g.service] = g.rank
		}
	}
	return slices.DeleteFunc(found, func(g group) bool { return g.rank != best[g.service] }), true
}

func (r *reader) byMounts(members []int) string {
	for _, pid := range members {
		data := r.read("proc/" + strconv.Itoa(pid) + "/mountinfo")
		for line := range lines(data) {
			f := strings.Fields(line)
			if len(f) < 5 {
				continue
			}
			// An update of Redgres puts another redis.conf in the place of the one that runs.
			source := strings.TrimSuffix(f[3], "//deleted")
			for _, m := range ours {
				if f[4] == m.target && strings.HasSuffix(source, m.source) {
					return m.service
				}
			}
		}
		if len(data) > 0 {
			return "" // all processes of a container have the same mounts
		}
	}
	return ""
}

// members returns the processes in a group and in the groups below it.
func (r *reader) members(dir string) []int {
	var pids []int
	for queue, looked := []string{dir}, 0; len(queue) > 0 && looked < maxGroups && len(pids) < maxMembers; looked++ {
		for line := range lines(r.read(queue[0] + "/cgroup.procs")) {
			if pid, err := strconv.Atoi(line); err == nil {
				pids = append(pids, pid)
			}
		}
		for _, below := range r.directories(queue[0]) {
			queue = append(queue, path.Join(queue[0], below))
		}
		queue = queue[1:]
	}
	return pids
}

// groupMemory is what a group really needs: without the cache of files and
// without the lists that the kernel drops when somebody else needs the room.
func (r *reader) groupMemory(dir string) *int64 {
	current, ok := number(strings.TrimSpace(string(r.read(dir + "/memory.current"))))
	if !ok {
		return nil
	}
	v := parseValues(r.read(dir + "/memory.stat"))
	droppable := v["active_file"] + v["inactive_file"] + v["slab_reclaimable"]
	memory := int64(current - min(current, droppable))
	return &memory
}

// servicesSince adds up the groups of each service.
func (now *snapshot) servicesSince(before *snapshot) []Service {
	if !now.grouped {
		return []Service{}
	}
	comparable := before != nil && before.grouped && now.processor != nil
	list := make([]Service, 0, len(serviceOrder)+1)
	var known struct {
		cpu       float64
		memory    int64
		processes int
	}
	for _, id := range serviceOrder {
		s := Service{ID: id}
		var used uint64
		var memory int64
		timed, weighed := true, true
		for _, g := range now.groups {
			if g.service != id {
				continue
			}
			s.Running = true
			s.Processes += g.members
			timed = timed && g.timed
			if comparable {
				used += grown(before.usage(g.path), g.usage)
			}
			if weighed = weighed && g.memory != nil; weighed {
				memory += *g.memory
			}
		}
		if !s.Running && !slices.Contains(now.installed, id) {
			continue
		}
		if comparable && timed {
			s.CPUPercent = share(float64(used), float64(now.at.Sub(before.at).Microseconds())*float64(now.processor.cores))
			known.cpu += *cmp.Or(s.CPUPercent, new(float64))
		}
		if weighed {
			s.MemoryBytes = &memory
			known.memory += memory
		}
		known.processes += s.Processes
		list = append(list, s)
	}
	other := Service{ID: Other, Running: true, Processes: max(0, now.count-known.processes)}
	if cpu := now.cpuSince(before); comparable && cpu != nil && cpu.Percent != nil {
		rest := round(max(0, *cpu.Percent-known.cpu))
		other.CPUPercent = &rest
	}
	if now.memory != nil {
		rest := max(0, now.memory.UsedBytes-known.memory)
		other.MemoryBytes = &rest
	}
	return append(list, other)
}

// usage of a group that did not exist yet is 0: all it used came later.
func (s *snapshot) usage(path string) uint64 {
	for _, g := range s.groups {
		if g.path == path {
			return g.usage
		}
	}
	return 0
}
