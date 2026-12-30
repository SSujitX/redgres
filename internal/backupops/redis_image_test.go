package backupops

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/SSujitX/redgres/internal/backupwork"
	"github.com/SSujitX/redgres/internal/release"
)

// fakeDocker stands in for Docker and for the Redis in the container.
type fakeDocker struct {
	t       *testing.T
	pulled  []string // images that are here
	image   string   // of the container, empty without one
	status  string
	conf    string
	next    string   // the settings after a restart, when somebody has changed the file
	users   []string // in the file
	working []string // users in memory
	keys    int
	// functions, deleted and expired are what INFO says about them.
	functions, deleted, expired int
	restarts                    int
	loading                     int               // how often Redis still says that it reads its data
	going                       int               // after so many calls Docker has removed the container, as a killed job told it
	stopping                    int               // after so many calls it has ended, as a killed job told it, and answers nobody until then
	busy                        bool              // with a script that does not end
	broken                      string            // the image whose Redis ends at once
	gaveUp                      bool              // Docker starts it only once a minute by now
	rotten                      string            // the image that Docker cannot start
	log                         string            // of the container
	hidden                      int               // from so many lines on Docker shows nothing of it; 0 is never
	password                    string            // when it is not the one that the console knows
	versions                    map[string]string // of images whose name does not say it
	started                     func()            // after every start
	networks                    string            // as Docker lists them
	joined                      []string          // the networks that the container is in
	ends                        int               // how often Redis still ends at its start, before it works
	rewrites                    int               // how often it wrote its file anew
	writing, slow               int               // how many looks that still takes, and takes each time
	fullDisk                    bool              // it cannot write its file anew
	lacks                       int64             // how many bytes too few are free for a new one

	calls []string
	// synced is the call before each wait for the disk.
	synced []string
	// The power goes at this call, or right after it when late is set.
	cut  int
	late bool
	// fails is a call that has an error. It is a part of its words.
	fails string
}

type powerCut struct{}

const confOfRedis = "appendonly yes\ndir /data\naclfile /data/users.acl\nmaxmemory 512mb\n"

func oldImage(version string) string {
	return "redis:" + version + "@sha256:" + strings.Repeat("a", 64)
}

// newFakeRedis is a server as the installer made it, whose Redis has this version, with one
// user that is only in memory.
func newFakeRedis(t *testing.T, version string) (*fakeDocker, *RedisImage) {
	f := &fakeDocker{t: t, image: oldImage(version), pulled: []string{oldImage(version)}, status: "running", conf: confOfRedis,
		users: []string{"default", "shop"}, working: []string{"default", "shop", "new"}, keys: 1000, functions: 2,
		joined: []string{"redgres_default", "shop-redis"}}
	dir := t.TempDir()
	oldDocker, oldCompose, oldConf, oldSettings, oldPoll, oldLook, oldHeeds := runDocker, redisComposeFile, redisConfFile, redisSettings, redisPoll, redisLook, redisHeeds
	oldDisk := imagesToDisk
	t.Cleanup(func() {
		runDocker, redisComposeFile, redisConfFile, redisSettings, redisPoll, redisLook, redisHeeds = oldDocker, oldCompose, oldConf, oldSettings, oldPoll, oldLook, oldHeeds
		imagesToDisk = oldDisk
	})
	redisComposeFile, redisConfFile, redisSettings = filepath.Join(dir, "redis-compose.yml"), filepath.Join(dir, "redis.conf"), filepath.Join(dir, "redgres.env")
	runDocker, redisPoll, redisHeeds = f.run, time.Millisecond, time.Millisecond
	imagesToDisk = func(folder string) { f.synced = append(f.synced, f.calls[len(f.calls)-2]+" to "+folder) }
	address, series := filepath.Join(dir, "redis.url"), version[:strings.LastIndex(version, ".")]
	if err := errors.Join(os.WriteFile(redisComposeFile, []byte(composeWith(f.image)), 0o644),
		os.WriteFile(redisConfFile, []byte(confOfRedis), 0o600),
		os.WriteFile(address, []byte("redis://default:secret@127.0.0.1:6379/0\n"), 0o600),
		os.WriteFile(redisSettings, []byte("REDGRES_REDIS_ADMIN_URL_FILE="+address+"\nREDGRES_REDIS_ALLOW_PLAINTEXT=true\nREDGRES_REDIS_EXPECTED_SERIES="+series+"\n"), 0o600),
		os.Mkdir(filepath.Join(dir, "backup"), 0o755), os.Mkdir(filepath.Join(dir, "backup", "private"), 0o700)); err != nil {
		t.Fatal(err)
	}
	r := NewRedisImage()
	r.redis.cfg.Environment = "" // Windows knows no mode for the file with the password
	r.dir, r.patience = filepath.Join(dir, "backup", "private"), time.Minute
	return f, r
}

func TestAnImageIsOnTheDiskBeforeItIsUsed(t *testing.T) {
	f, _ := newFakeRedis(t, "8.2.9")
	image := oldImage("8.2.13")
	for range 2 {
		if err := pullImage(t.Context(), image); err != nil {
			t.Fatal(err)
		}
	}
	if want := []string{"pull --quiet " + image + " to /srv/docker"}; !slices.Equal(f.synced, want) {
		t.Errorf("waited for the disk after %q, want %q", f.synced, want)
	}
}

func composeWith(image string) string {
	return "services:\n  redis:\n    image: " + image + "\n    container_name: redgres-redis\n    restart: unless-stopped\n    volumes:\n      - /var/lib/redgres/redis/data:/data\n"
}

func (f *fakeDocker) run(command tool, ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	words := strings.Join(command.args, " ")
	if command.stdin != nil {
		raw, err := io.ReadAll(command.stdin)
		if err != nil {
			f.t.Error(err)
		}
		signIn, asked, _ := strings.Cut(strings.TrimSpace(string(raw)), "\n")
		if signIn != `AUTH "default" "secret"` {
			f.t.Errorf("sign in with %s", signIn)
		}
		words = "redis> " + asked
	}
	if strings.Contains(strings.Join(command.args, " "), "secret") {
		f.t.Errorf("everybody can read the password: %q", command.args)
	}
	f.calls = append(f.calls, words)
	at := len(f.calls) == f.cut
	if at && !f.late {
		panic(powerCut{})
	}
	if f.fails != "" && strings.Contains(words, f.fails) {
		return errors.New("exit status 1")
	}
	answer, err := f.do(command.args, words)
	if f.going > 0 {
		if f.going--; f.going == 0 {
			f.image, f.status = "", ""
		}
	}
	if f.stopping > 0 {
		if f.stopping--; f.stopping == 0 {
			f.status = "exited"
		}
	}
	if at {
		panic(powerCut{})
	}
	if err == nil {
		_, err = io.WriteString(command.stdout, answer)
	}
	return err
}

func (f *fakeDocker) do(args []string, words string) (string, error) {
	none := errors.New("exit status 1")
	if asked, ok := strings.CutPrefix(words, "redis> "); ok {
		if f.status != "running" || f.image == f.broken || f.ends > 0 || f.stopping > 0 {
			return "", none
		}
		if f.password != "" {
			return "WRONGPASS invalid username-password pair or user is disabled.\nNOAUTH Authentication required.\n", nil
		}
		if f.busy {
			return "OK\nBUSY Redis is busy running a script. You can only call SCRIPT KILL or SHUTDOWN NOSAVE.\n", nil
		}
		return "OK\n" + f.answer(asked) + "\n", nil
	}
	switch args[0] {
	case "image":
		if !slices.Contains(f.pulled, args[2]) {
			return "", none
		}
	case "pull":
		f.pulled = append(f.pulled, args[2])
	case "info":
		return "/srv/docker\n", nil
	case "container":
		if f.image != "" {
			return f.status + "\n", nil
		}
	case "inspect":
		if f.image == "" {
			return "", none
		}
		switch format := args[2]; {
		case strings.Contains(format, "StartedAt"):
			return "2026-12-29T14:00:00.5Z\n", nil
		case strings.Contains(format, "RestartCount") && f.ends > 0:
			f.ends--
			f.restarts++
			return fmt.Sprintf("restarting %d sha256:1", f.restarts), nil
		case strings.Contains(format, "RestartCount"):
			if f.image == f.broken && f.status == "running" {
				if !f.gaveUp {
					f.restarts++
				}
				return fmt.Sprintf("restarting %d sha256:1", f.restarts), nil
			}
			return fmt.Sprintf("%s %d sha256:1\n", f.status, f.restarts), nil
		case strings.Contains(format, "NetworkSettings"):
			return strings.Join(f.joined, " ") + "\n", nil
		case strings.Contains(format, "Mounts"):
			return f.image + " /var/lib/redgres/redis/data\n", nil
		}
		return f.status + " " + f.image + "\n", nil
	case "exec":
		if f.image == "" || f.status != "running" {
			return "", none
		}
		if slices.Contains(args, "df") {
			return fmt.Sprintf("     Avail\n%d\n", spareBytes+1000-f.lacks), nil
		}
		return f.about(f.conf), nil
	case "stop":
		if f.image == "" {
			return "", none
		}
		f.status = "exited"
	case "rm":
		if args[len(args)-1] == redisContainer {
			if f.going > 0 {
				f.status = "removing"
				return "", none
			}
			f.image, f.status, f.joined = "", "", nil
		}
	case "compose":
		if f.image != "" {
			f.t.Error("Docker Compose makes the container again under another name")
		}
		raw, err := os.ReadFile(redisComposeFile)
		if err != nil {
			f.t.Error(err)
		}
		_, image, _ := strings.Cut(string(redisImageLine.Find(raw)), "image: ")
		if !slices.Contains(f.pulled, image) {
			f.t.Errorf("%q is not here", image)
		}
		f.joined = []string{"redgres_default"}
		if f.image, f.status = image, "created"; image == f.rotten {
			return "", none
		}
		f.start()
	case "start":
		if f.image == "" || f.image == f.rotten {
			return "", none
		}
		f.start()
	case "logs":
		if f.image == "" {
			return "", none
		}
		lines := 1 << 30 // --since begins at the first one
		if tail, ok := strings.CutPrefix(args[1], "--tail="); ok {
			lines, _ = strconv.Atoi(tail)
		}
		if f.hidden > 0 && lines >= f.hidden {
			return "", nil
		}
		return f.log, nil
	case "network":
		if args[1] == "connect" {
			if f.image == "" || slices.Contains(f.joined, args[2]) {
				return "", none
			}
			f.joined = append(f.joined, args[2])
			return "", nil
		}
		return f.networks, nil
	case "run":
		if slices.Contains(args, aboutRedis) {
			return f.about(cmp.Or(f.next, f.conf)), nil
		}
	default:
		f.t.Errorf("docker %s", words)
	}
	return "", nil
}

func (f *fakeDocker) start() {
	f.status, f.working, f.deleted, f.expired = "running", slices.Clone(f.users), 0, 0
	if f.started != nil {
		f.started()
	}
}

func (f *fakeDocker) about(conf string) string {
	return "Redis server v=" + f.version() + " sha=00000000:0 malloc=jemalloc bits=64\n" + conf
}

func (f *fakeDocker) version() string {
	if version := f.versions[f.image]; version != "" {
		return version
	}
	return release.RedisImageVersion(f.image)
}

func (f *fakeDocker) answer(asked string) (answer string) {
	switch asked {
	case "ACL SAVE":
		f.users = slices.Clone(f.working)
		return "OK"
	case "ACL USERS":
		return strings.Join(f.working, "\n")
	case "ACL CAT write":
		return "del\nset\nflushall"
	case "CLIENT PAUSE 30000 WRITE", "CLIENT UNPAUSE", `CONFIG SET save ""`:
		return "OK"
	case "BGREWRITEAOF":
		if f.fullDisk {
			return "ERR Can't execute an AOF background rewriting. Please check the server logs for more information."
		}
		f.rewrites++
		f.writing = f.slow
		return "Background append only file rewriting started"
	case "FUNCTION LIST":
		return strings.Repeat("library_name\nx\n", f.functions)
	}
	if strings.HasPrefix(asked, "CONFIG GET ") {
		for name, value := range redisAsInstalled {
			answer += name + "\n" + value + "\n"
		}
		return strings.TrimSpace(answer)
	}
	sections, ok := strings.CutPrefix(asked, "INFO ")
	if !ok {
		f.t.Errorf("Redis was asked for %q", asked)
	}
	keys, loading := f.keys, 0
	if f.loading > 0 {
		keys, loading = 1, 1
		f.loading--
	}
	rewrite, writing, status := cmp.Or(f.rewrites, -1), 0, "ok"
	if f.writing > 0 {
		f.writing--
		rewrite, writing = -1, 1
	}
	if f.fullDisk {
		status = "err"
	}
	for section := range strings.FieldsSeq(sections) {
		answer += map[string]string{
			"server":       "redis_version:" + f.version() + "\r\n",
			"persistence":  fmt.Sprintf("loading:%d\r\naof_enabled:1\r\naof_rewrite_in_progress:%d\r\naof_rewrite_scheduled:0\r\naof_last_rewrite_time_sec:%d\r\naof_last_bgrewrite_status:%s\r\n", loading, writing, rewrite, status),
			"memory":       fmt.Sprintf("used_memory:1000\r\nmaxmemory:0\r\nnumber_of_functions:%d\r\n", f.functions),
			"keyspace":     fmt.Sprintf("db0:keys=%d,expires=0,avg_ttl=0\r\ndb3:keys=5,expires=0\r\n", keys),
			"stats":        fmt.Sprintf("expired_keys:%d\r\nexpired_subkeys:0\r\nevicted_keys:0\r\n", f.expired),
			"commandstats": fmt.Sprintf("cmdstat_del:calls=%d,usec=1\r\ncmdstat_info:calls=1000,usec=1\r\n", f.deleted),
		}[section]
	}
	return answer
}

// cutAt runs what until the power goes at a call. Then the server starts again. What was
// stopped by hand stays stopped, as Docker does it.
func (f *fakeDocker) cutAt(call int, late bool, what func() error) (cut bool) {
	f.calls, f.cut, f.late = nil, call, late
	defer func() {
		f.cut = 0
		if gone := recover(); gone != nil {
			if _, ok := gone.(powerCut); !ok {
				panic(gone)
			}
			cut = true
			if f.status == "running" {
				f.start()
			}
		}
	}()
	if err := what(); err != nil {
		f.t.Errorf("without a cut: %v", err)
	}
	return false
}

// is checks which Redis runs, that the compose file has the same, and that everything is
// there.
func (f *fakeDocker) is(when, image string) {
	f.t.Helper()
	raw, err := os.ReadFile(redisComposeFile)
	if err != nil {
		f.t.Fatal(err)
	}
	if f.image != image || f.status != "running" || string(raw) != composeWith(image) {
		f.t.Errorf("%s: the container is %s and has %s, instead of %s\n%s", when, f.status, f.image, image, raw)
	}
	if !slices.Equal(f.working, []string{"default", "shop", "new"}) || f.keys != 1000 || f.functions != 2 {
		f.t.Errorf("%s: users %v, %d keys, %d functions", when, f.working, f.keys, f.functions)
	}
	f.hasNetworks(when)
}

func (f *fakeDocker) hasNetworks(when string) {
	f.t.Helper()
	if !slices.Equal(f.joined, []string{"redgres_default", "shop-redis"}) {
		f.t.Errorf("%s: the container is in the networks %v", when, f.joined)
	}
}

// noRoom has nobody write the compose file, as on a full disk: with a name this long there
// is no other one beside it.
func noRoom(t *testing.T) (again func()) {
	t.Helper()
	was, long := redisComposeFile, filepath.Join(filepath.Dir(redisComposeFile), strings.Repeat("c", 250))
	if err := os.Rename(was, long); err != nil {
		t.Fatal(err)
	}
	redisComposeFile = long
	return func() {
		if err := os.Rename(long, was); err != nil {
			t.Fatal(err)
		}
		redisComposeFile = was
	}
}

func (f *fakeDocker) noNote(when string, r *RedisImage) {
	f.t.Helper()
	if _, err := os.Stat(r.note()); !errors.Is(err, os.ErrNotExist) {
		f.t.Errorf("%s: the note is still there: %v", when, err)
	}
}

func seriesInSettings(t *testing.T) string {
	t.Helper()
	raw, err := os.ReadFile(redisSettings)
	if err != nil {
		t.Fatal(err)
	}
	_, series, _ := strings.Cut(string(raw), "EXPECTED_SERIES=")
	return strings.TrimSpace(series)
}

func TestAPatchOfRedisComesWithItsSeries(t *testing.T) {
	for series, version := range map[string]string{"8.2": "8.2.9", "8.8": "8.8.2", "8.12": "8.12.0"} {
		t.Run(series, func(t *testing.T) {
			f, r := newFakeRedis(t, version)
			ctx, image := t.Context(), release.RedisImage(series)
			from, to, err := r.Versions(ctx)
			if err != nil || from != version || to != release.RedisImageVersion(image) {
				t.Fatalf("%q to %q, %v", from, to, err)
			}
			if slices.ContainsFunc(f.calls, func(call string) bool { return strings.HasPrefix(call, "redis> ") }) {
				t.Errorf("a look waits for Redis: %q", f.calls)
			}
			for range 2 {
				if err := r.Fetch(ctx); err != nil {
					t.Fatal(err)
				}
			}
			if !slices.Equal(f.pulled, []string{oldImage(version), image}) || f.image != oldImage(version) {
				t.Errorf("after the download: %v, and %s runs", f.pulled, f.image)
			}
			if err := r.Replace(ctx); err != nil {
				t.Fatal(err)
			}
			f.is("after the change", image)
			f.noNote("after the change", r)
			if got := seriesInSettings(t); got != series {
				t.Errorf("the console expects %s", got)
			}
			f.calls = nil
			if from, to, err := r.Versions(ctx); err != nil || from+to != "" {
				t.Errorf("then %q to %q, %v", from, to, err)
			}
			if err := errors.Join(r.Fetch(ctx), r.Replace(ctx)); err != nil {
				t.Error(err)
			}
			if slices.ContainsFunc(f.calls, func(call string) bool { return !strings.HasPrefix(call, "inspect") && !strings.HasPrefix(call, "exec") }) {
				t.Errorf("a newest Redis was changed: %q", f.calls)
			}
		})
	}
}

func TestThereIsNoPatchForRedis(t *testing.T) {
	for what, change := range map[string]func(*fakeDocker){
		"no container":        func(f *fakeDocker) { f.image = "" },
		"a newer one":         func(f *fakeDocker) { f.image = oldImage("8.2.99") },
		"another series":      func(f *fakeDocker) { f.image = oldImage("8.6.1") },
		"an old major":        func(f *fakeDocker) { f.versions = map[string]string{f.image: "7.2.5"} },
		"a series like 8.2":   func(f *fakeDocker) { f.versions = map[string]string{f.image: "8.20.1"} },
		"no version of Redis": func(f *fakeDocker) { f.versions = map[string]string{f.image: "8.2"} },
	} {
		f, r := newFakeRedis(t, "8.2.9")
		change(f)
		image := f.image
		if from, to, err := r.Versions(t.Context()); err != nil || from+to != "" {
			t.Errorf("%s: %q to %q, %v", what, from, to, err)
		}
		if err := errors.Join(r.Fetch(t.Context()), r.Replace(t.Context())); err != nil || f.image != image || len(f.pulled) != 1 {
			t.Errorf("%s: %v, %s, %v", what, err, f.image, f.pulled)
		}
	}
	f, r := newFakeRedis(t, "8.2.9")
	stopped, cancel := context.WithCancel(t.Context())
	cancel()
	if _, _, err := r.Versions(stopped); !errors.Is(err, context.Canceled) {
		t.Errorf("a look that was stopped: %v", err)
	}
	// Without an answer nobody knows, and that is not the same as nothing to do.
	for _, fails := range []string{"exec", "inspect", "container"} {
		f.fails = fails
		if _, _, err := r.Versions(t.Context()); err == nil || errors.Is(err, ErrRedisForeign) || errors.Is(err, ErrRedisDown) {
			t.Errorf("Docker does not answer %q: %v", fails, err)
		}
		if err := r.Replace(t.Context()); err == nil || f.image != oldImage("8.2.9") || f.status != "running" {
			t.Errorf("Docker does not answer %q: %v, %s", fails, err, f.image)
		}
	}
}

// An error would say that the old version runs.
func TestANoteThatStaysIsNoFailureOfThePatch(t *testing.T) {
	f, r := newFakeRedis(t, "8.2.9")
	image := release.RedisImage("8.2")
	f.started = func() { // nobody can remove a folder with something in it
		if err := errors.Join(os.Remove(r.note()), os.MkdirAll(filepath.Join(r.note(), "x"), 0o700)); err != nil {
			t.Error(err)
		}
	}
	if err := r.Replace(t.Context()); err != nil {
		t.Error(err)
	}
	f.is("with a note that stays", image)
	if _, _, err := r.Versions(t.Context()); err == nil {
		t.Error("the next look says nothing about the note")
	}
}

// Such a Redis may have the hole, so silence would be wrong.
func TestARedisThatDoesNotRunIsNotUpToDate(t *testing.T) {
	for what, change := range map[string]func(*fakeDocker){
		"stopped":              func(f *fakeDocker) { f.status = "exited" },
		"paused":               func(f *fakeDocker) { f.status = "paused" },
		"again and again":      func(f *fakeDocker) { f.broken = f.image },
		"stopped, a newer one": func(f *fakeDocker) { f.image, f.status = oldImage("8.2.99"), "exited" },
	} {
		f, r := newFakeRedis(t, "8.2.9")
		change(f)
		image := f.image
		if from, to, err := r.Versions(t.Context()); !errors.Is(err, ErrRedisDown) || from+to != "" {
			t.Errorf("%s: %q to %q, %v", what, from, to, err)
		}
		if err := r.Replace(t.Context()); !errors.Is(err, ErrRedisDown) || f.image != image || len(f.pulled) != 1 {
			t.Errorf("%s: %v, %s, %v", what, err, f.image, f.pulled)
		}
	}
}

// Installers before 1.3.0 wrote no file for the users. That is said before anything else,
// because what helps a foreign container would delete them.
func TestARedisWithItsUsersInMemory(t *testing.T) {
	for what, compose := range map[string]string{
		"as installed":        composeWith(oldImage("8.2.9")),
		"with another image":  composeWith("redis:8.2"),
		"without its volumes": "services: {}\n",
	} {
		f, r := newFakeRedis(t, "8.2.9")
		f.conf = "appendonly yes\ndir /data\nrequirepass x\n"
		if err := os.WriteFile(redisComposeFile, []byte(compose), 0o644); err != nil {
			t.Fatal(err)
		}
		from, to, err := r.Versions(t.Context())
		if !errors.Is(err, ErrRedisUsers) || errors.Is(err, ErrRedisForeign) || from != "8.2.9" || to == "" {
			t.Errorf("%s: %q to %q, %v", what, from, to, err)
		}
		if err := r.Replace(t.Context()); !errors.Is(err, ErrRedisUsers) || f.image != oldImage("8.2.9") || f.status != "running" || !slices.Contains(f.working, "new") {
			t.Errorf("%s: %v, %s is %s, %v", what, err, f.image, f.status, f.working)
		}
	}
	// Without a newer version there is nothing to wait for.
	f, r := newFakeRedis(t, "8.2.99")
	f.conf = "appendonly yes\n"
	if from, to, err := r.Versions(t.Context()); err != nil || from+to != "" {
		t.Errorf("a new one: %q to %q, %v", from, to, err)
	}
}

// withNetwork is what the installer adds for the containers of the owner.
func withNetwork(compose string) string {
	return strings.Replace(compose, "    restart:", "    networks:\n      default: {}\n      redgres:\n        aliases:\n          - redgres-redis\n    restart:", 1) +
		"networks:\n  redgres:\n    name: redgres\n    internal: true\n"
}

func TestAPatchKeepsTheNetworkForContainers(t *testing.T) {
	for _, networks := range []string{"", "bridge  \nredgres redgres redgres\nredgres_default redgres default\n"} { // Compose makes one that is gone
		f, r := newFakeRedis(t, "8.2.9")
		f.networks = networks
		if err := os.WriteFile(redisComposeFile, []byte(withNetwork(composeWith(f.image))), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := r.Replace(t.Context()); err != nil {
			t.Fatal(err)
		}
		raw, err := os.ReadFile(redisComposeFile)
		if err != nil || string(raw) != withNetwork(composeWith(release.RedisImage("8.2"))) {
			t.Fatalf("%s, %v", raw, err)
		}
		if f.image != release.RedisImage("8.2") || f.status != "running" || f.keys != 1000 {
			t.Fatalf("the container is %s and has %s with %d keys", f.status, f.image, f.keys)
		}
	}
}

// A network that the owner has deleted meanwhile does not take a Redis back that works.
func TestANetworkThatIsGoneIsNoFailureOfThePatch(t *testing.T) {
	f, r := newFakeRedis(t, "8.2.9")
	f.fails = "network connect"
	if err := r.Replace(t.Context()); err != nil || f.image != release.RedisImage("8.2") || !slices.Equal(f.joined, []string{"redgres_default"}) {
		t.Fatalf("%v, %s in %v", err, f.image, f.joined)
	}
	f.noNote("then", r)
}

func TestAForeignRedisStaysAsItIs(t *testing.T) {
	mine := composeWith(oldImage("8.2.9"))
	for what, change := range map[string]func(f *fakeDocker) (compose string){
		"another image":    func(f *fakeDocker) string { return strings.Replace(mine, "image: redis:", "image: valkey/valkey:", 1) },
		"two images":       func(f *fakeDocker) string { return mine + "    image: " + oldImage("8.2.9") + "\n" },
		"a floating image": func(f *fakeDocker) string { return composeWith("redis:8.2") },
		"another version":  func(f *fakeDocker) string { return composeWith(release.RedisImage("8.12")) },
		"another name":     func(f *fakeDocker) string { return strings.Replace(mine, "name: redgres-redis", "name: my-redis", 1) },
		"another folder": func(f *fakeDocker) string {
			return strings.Replace(mine, "/var/lib/redgres/redis/data:", "/srv/redis:", 1)
		},
		"other users":           func(f *fakeDocker) string { f.conf = "appendonly yes\ndir /data\naclfile /data/my.acl\n"; return mine },
		"no append-only file":   func(f *fakeDocker) string { f.conf = "dir /data\naclfile /data/users.acl\n"; return mine },
		"an image of their own": func(f *fakeDocker) string { f.versions = map[string]string{f.image: "8.2.7"}; return mine },
		"no compose file":       func(f *fakeDocker) string { return "" },
		"another network":       func(f *fakeDocker) string { f.networks = "redgres  \n"; return withNetwork(mine) },
		"a network of a shop":   func(f *fakeDocker) string { f.networks = "redgres shop redgres\n"; return withNetwork(mine) },
	} {
		f, r := newFakeRedis(t, "8.2.9")
		err := os.WriteFile(redisComposeFile, []byte(change(f)), 0o644)
		if what == "no compose file" {
			err = os.Remove(redisComposeFile)
		}
		if err != nil {
			t.Fatal(err)
		}
		from, to, err := r.Versions(t.Context())
		if !errors.Is(err, ErrRedisForeign) || from != f.version() || to != release.RedisImageVersion(release.RedisImage("8.2")) {
			t.Errorf("%s: %q to %q, %v", what, from, to, err)
		}
		if err := r.Replace(t.Context()); !errors.Is(err, ErrRedisForeign) || f.image != oldImage("8.2.9") || f.status != "running" || len(f.pulled) != 1 {
			t.Errorf("%s: %v, %s is %s", what, err, f.image, f.status)
		}
	}
}

func TestRedisGoesBackWhenThePatchDoesNotWork(t *testing.T) {
	image := release.RedisImage("8.2")
	for what, test := range map[string]struct {
		say    string
		change func(f *fakeDocker)
	}{
		"it does not start":    {"starts again and again", func(f *fakeDocker) { f.broken = image }},
		"another version":      {`has version "8.2.12"`, func(f *fakeDocker) { f.versions = map[string]string{image: "8.2.12"} }},
		"keys are missing":     {"had: 904 keys instead of 1005", func(f *fakeDocker) { f.keys = 899 }},
		"everything is gone":   {"had: 5 keys instead of 1005", func(f *fakeDocker) { f.keys, f.deleted = 0, 1 }},
		"a user is missing":    {`user "shop" is missing`, func(f *fakeDocker) { f.working = []string{"default", "new"} }},
		"functions are gone":   {"had: 0 functions instead of 2", func(f *fakeDocker) { f.functions = 0 }},
		"it cannot be counted": {"ask Redis", func(f *fakeDocker) { f.fails = "redis> ACL CAT" }},
	} {
		f, r := newFakeRedis(t, "8.2.9")
		f.started = func() {
			if f.keys, f.functions, f.fails = 1000, 2, ""; f.image == image {
				test.change(f)
			}
		}
		err := r.Replace(t.Context())
		if err == nil || !strings.Contains(err.Error(), test.say) || !strings.Contains(err.Error(), "so 8.2.9 runs again") || errors.Is(err, ErrRedisDown) {
			t.Errorf("%s: %v", what, err)
		}
		f.is(what, oldImage("8.2.9"))
		f.noNote(what, r)
	}
}

// Its container goes with the way back, and its log with it.
func TestWhyAPatchDoesNotWorkIsInTheError(t *testing.T) {
	image := release.RedisImage("8.2")
	const start = "1:M 26 Dec 2026 10:00:00.000 # "
	for log, want := range map[string]string{
		"": "starts again and again",
		start + "Can't handle RDB format version 99\n\x1b[31mred\r\n":                                                                           "starts again and again\nThe last lines of the log of Redis:\n  " + start + "Can't handle RDB format version 99\n  [31mred",
		"*** FATAL CONFIG FILE ERROR (Redis 8.2.13) ***\nReading the configuration file, at line 7\n>>> 'requirepass hunter2'\nBad directive\n": "ERROR (Redis 8.2.13) ***\n  Reading the configuration file, at line 7\n  >>> [hidden]\n  Bad directive",
		`argv[1]: '"hun\"ter2"'` + "\n(00007ffd3a1b2c3d) -> 68756e7465723200\n":                                                                 "\n  argv[1]: [hidden]\n  ([hidden]) -> [hidden]",
		"Fatal error, can't open config file '/etc/hunter2': Permission denied":                                                                 "\n  Fatal error, can't open config file [hidden]: Permission denied",
		start + "'" + strings.Repeat("a line that was cut ", 1000) + "hunter2'\n" + start + "its end":                                           "Redis:\n  " + start + "its end",
	} {
		f, r := newFakeRedis(t, "8.2.9")
		f.log, f.broken = log, image
		err := r.Replace(t.Context())
		if err == nil || !strings.HasSuffix(err.Error(), want) || strings.Contains(err.Error(), "hunter2") || len(err.Error()) > 10<<10 {
			t.Errorf("%q: %v", log, err)
		}
		f.is("after the log", oldImage("8.2.9"))
	}

	// The same for an empty Redis that becomes a newer series.
	f, r := newEmptyRedis(t, "8.2.9")
	f.log, f.broken = "Illegal instruction\n", release.RedisImage(release.NewestRedis)
	if err := r.changeSeries(t.Context()); err == nil || !strings.HasSuffix(err.Error(), "\n  Illegal instruction") {
		t.Error(err)
	}
}

// Who asked for the patch has to say that Redis is away, and not that it goes on as before.
func TestNeitherVersionOfRedisWorks(t *testing.T) {
	image, old := release.RedisImage("8.2"), oldImage("8.2.9")
	for what, change := range map[string]func(f *fakeDocker){
		"the old one does not start": func(f *fakeDocker) { f.rotten = old; f.broken = image },
		"the old one starts again and again": func(f *fakeDocker) {
			f.rotten = image
			f.started = func() { f.broken = f.image }
		},
		"the disk is full, and the new one is there": func(f *fakeDocker) {
			f.started = func() { f.keys = 0; noRoom(t) }
		},
	} {
		f, r := newFakeRedis(t, "8.2.9")
		change(f)
		if err := r.Replace(t.Context()); !errors.Is(err, ErrRedisDown) || !strings.Contains(err.Error(), "8.2.13 does not work here") || !strings.Contains(err.Error(), "8.2.9 does not run again either") {
			t.Errorf("%s: %v", what, err)
		}
		if _, err := os.Stat(r.note()); err != nil {
			t.Errorf("%s: the next look knows nothing of it: %v", what, err)
		}
	}

	// A change that was cut off, and now Docker does nothing, or the console has no address.
	f, r := newFakeRedis(t, "8.2.9")
	if err := writeRecord(r.note(), imageChange{From: old, To: image}); err != nil {
		t.Fatal(err)
	}
	f.fails = "container ls"
	if _, _, err := r.Versions(t.Context()); !errors.Is(err, ErrRedisDown) {
		t.Errorf("a look when Docker does not answer: %v", err)
	}
	if err := r.Replace(t.Context()); !errors.Is(err, ErrRedisDown) {
		t.Errorf("when Docker does not answer: %v", err)
	}
	f.fails, f.pulled, f.image = "", append(f.pulled, image), image
	if err := os.Remove(redisSettings); err != nil {
		t.Fatal(err)
	}
	if err := r.Replace(t.Context()); !errors.Is(err, ErrRedisDown) {
		t.Errorf("when nobody can ask it: %v", err)
	}
}

// Applications are back before the keys are counted.
func TestRedisIsUsedWhileItsKeysAreCounted(t *testing.T) {
	f, r := newFakeRedis(t, "8.2.9")
	f.started = func() { f.keys, f.deleted, f.expired = 990, 6, 4 }
	if err := r.Replace(t.Context()); err != nil || f.image != release.RedisImage("8.2") {
		t.Errorf("%v, %s", err, f.image)
	}
}

// Half of the keys would be right for a patch that has lost the other half.
func TestRedisIsCountedWhenItHasReadItsData(t *testing.T) {
	f, r := newFakeRedis(t, "8.2.9")
	f.loading = 20
	f.started = func() {
		if f.keys = 1000; f.image == release.RedisImage("8.2") {
			f.keys = 500
		}
	}
	if err := r.Replace(t.Context()); err == nil || !strings.Contains(err.Error(), "505 keys instead of 1005") {
		t.Errorf("%v, %s", err, f.image)
	}
	f.is("after a loss", oldImage("8.2.9"))
}

func TestRedisIsNotStoppedForWhatWouldNotStartAgain(t *testing.T) {
	for what, change := range map[string]func(*fakeDocker){
		"a new file without users":     func(f *fakeDocker) { f.next = "appendonly yes\ndir /data\n" },
		"a file that nobody can write": func(*fakeDocker) { noRoom(t) },
	} {
		f, r := newFakeRedis(t, "8.2.9")
		change(f)
		if err := r.Replace(t.Context()); err == nil || strings.Contains(err.Error(), "runs again") || errors.Is(err, ErrRedisDown) {
			t.Errorf("%s: %v", what, err)
		}
		f.is(what, oldImage("8.2.9"))
		f.noNote(what, r)
		if slices.ContainsFunc(f.calls, func(call string) bool { return strings.HasPrefix(call, "stop") || strings.Contains(call, "PAUSE") }) {
			t.Errorf("%s: the applications notice it: %q", what, f.calls)
		}
	}
}

func TestRedisIsNotCalledDownWhenNobodyCanAskIt(t *testing.T) {
	for what, change := range map[string]func(f *fakeDocker) error{
		"no address of Redis": func(*fakeDocker) error {
			return os.WriteFile(redisSettings, []byte("REDGRES_REDIS_ALLOW_PLAINTEXT=true\n"), 0o600)
		},
		"another password": func(f *fakeDocker) error { f.password = "newer"; return nil },
	} {
		f, r := newFakeRedis(t, "8.2.9")
		if err := change(f); err != nil {
			t.Fatal(err)
		}
		started := time.Now()
		if err := r.Replace(t.Context()); err == nil || errors.Is(err, ErrRedisDown) || time.Since(started) > 10*time.Second {
			t.Errorf("%s: %v after %s", what, err, time.Since(started))
		}
		f.is(what, oldImage("8.2.9"))
		f.noNote(what, r)
	}
}

func TestRedisIsNotStoppedWhileItRunsAScript(t *testing.T) {
	f, r := newFakeRedis(t, "8.2.9")
	was := redisSilence
	t.Cleanup(func() { redisSilence = was })
	f.busy, redisSilence = true, 50*time.Millisecond
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	if err := r.Replace(ctx); !errors.Is(err, ErrRedisDown) || !strings.Contains(err.Error(), "does not answer") {
		t.Error(err)
	}
	f.is("with a script", oldImage("8.2.9"))
}

func TestRedisIsNotStoppedWhenItCannotBeSaved(t *testing.T) {
	for _, fails := range []string{"pull", "redis> CONFIG GET", "redis> ACL SAVE", "redis> CLIENT PAUSE", "redis> INFO keyspace", "redis> INFO stats"} {
		f, r := newFakeRedis(t, "8.2.9")
		f.fails = fails
		if err := r.Replace(t.Context()); err == nil || errors.Is(err, ErrRedisDown) {
			t.Errorf("%s: %v", fails, err)
		}
		f.is(fails, oldImage("8.2.9"))
		f.noNote(fails, r)
		if slices.ContainsFunc(f.calls, func(call string) bool { return strings.HasPrefix(call, "stop") }) {
			t.Errorf("%s: Redis was stopped", fails)
		}
		if strings.Contains(fails, "INFO") && f.calls[len(f.calls)-1] != "redis> CLIENT UNPAUSE" {
			t.Errorf("%s: the applications still wait: %q", fails, f.calls)
		}
	}
}

// Cut off anywhere, the next look has Redis run again, and the next call brings the patch.
func TestThePowerGoesWhileRedisIsChanged(t *testing.T) {
	image := release.RedisImage("8.2")
	for _, late := range []bool{false, true} {
		for call := 1; ; call++ {
			f, r := newFakeRedis(t, "8.2.9")
			f.users = f.working // without a cut they would be saved
			if !f.cutAt(call, late, func() error { return r.Replace(t.Context()) }) {
				if call < 20 {
					t.Errorf("only %d calls", call)
				}
				break
			}
			where := fmt.Sprintf("cut at call %d, %q, late %v", call, f.calls[len(f.calls)-1], late)
			f.calls = nil
			from, to, err := r.Versions(t.Context())
			if err != nil {
				t.Fatalf("%s: %v", where, err)
			}
			f.is(where+", then a look", f.image)
			f.noNote(where+", then a look", r)
			if wanted := f.image == oldImage("8.2.9"); (to != "") != wanted || (from != "") != wanted {
				t.Errorf("%s: %q to %q with %s", where, from, to, f.image)
			}
			if err := r.Replace(t.Context()); err != nil {
				t.Errorf("%s: %v", where, err)
			}
			f.is(where+", then another call", image)
		}
	}
}

// The same with a patch that does not work here, also when the next look is cut off too.
func TestThePowerGoesWhileRedisGoesBack(t *testing.T) {
	image, old := release.RedisImage("8.2"), oldImage("8.2.9")
	for call := 1; ; call++ {
		again := 1
		for ; ; again++ {
			f, r := newFakeRedis(t, "8.2.9")
			f.users, f.broken = f.working, image
			if !f.cutAt(call, true, func() error { _ = r.Replace(t.Context()); return nil }) {
				if again == 1 {
					return
				}
				t.Fatal("not cut")
			}
			where := fmt.Sprintf("cut at %d, %q", call, f.calls[len(f.calls)-1])
			cut := f.cutAt(again, true, func() error { _, _, err := r.Versions(t.Context()); return err })
			where += fmt.Sprintf(" and at %d, %q", again, f.calls[len(f.calls)-1])
			if from, to, err := r.Versions(t.Context()); err != nil || from != "8.2.9" || to == "" {
				t.Errorf("%s: %q to %q, %v", where, from, to, err)
			}
			// Nobody has to ask for the way back.
			f.is(where+", then a look", old)
			f.noNote(where+", then a look", r)
			if err := r.Replace(t.Context()); err == nil || !strings.Contains(err.Error(), "so 8.2.9 runs again") {
				t.Errorf("%s: %v", where, err)
			}
			f.is(where, old)
			f.noNote(where, r)
			if !cut {
				break
			}
		}
	}
}

// A look long after the cut finds one that Docker starts once a minute, and one that a
// killed job was just removing.
func TestALateLookAtARedisThatWasCutOff(t *testing.T) {
	image, old := release.RedisImage("8.2"), oldImage("8.2.9")
	cut := func() (*fakeDocker, *RedisImage) {
		f, r := newFakeRedis(t, "8.2.9")
		if f.users = f.working; writeRecord(r.note(), imageChange{From: old, To: image, Networks: f.joined}) != nil {
			t.Fatal("no note")
		}
		return f, r
	}
	f, r := cut()
	redisLook = 100 * time.Millisecond
	f.pulled, f.image, f.status, f.broken, f.gaveUp = append(f.pulled, image), image, "restarting", image, true
	if from, to, err := r.Versions(t.Context()); err != nil || from != "8.2.9" || to == "" {
		t.Errorf("%q to %q, %v", from, to, err)
	}
	f.is("one that does not start", old)

	// The image had just been downloaded, and the power went before it was on the disk.
	f, r = cut()
	f.pulled, f.image, f.status, f.rotten = append(f.pulled, image), image, "created", image
	if from, to, err := r.Versions(t.Context()); err != nil || from != "8.2.9" || to == "" {
		t.Errorf("%q to %q, %v", from, to, err)
	}
	f.is("one that Docker cannot start", old)

	// Docker removes it right now, and says so or not yet, or could not remove it as a whole.
	for status, going := range map[string]int{"removing": 5, "exited": 1, "dead": 0} {
		f, r = cut()
		f.status, f.going = status, going
		if _, _, err := r.Versions(t.Context()); err != nil {
			t.Errorf("%s: %v", status, err)
		}
		f.is("one that goes, "+status, old)
	}
	for going := 1; going <= 20; going++ { // the job was killed on its way back
		f, r = cut()
		f.pulled, f.image, f.broken, f.going = append(f.pulled, image), image, image, going
		if _, _, err := r.Versions(t.Context()); err != nil {
			t.Errorf("gone after %d calls: %v", going, err)
		}
		if f.is(fmt.Sprintf("gone after %d calls", going), old); going == 20 && f.going > 0 {
			t.Error("it was still there at the end")
		}
	}
	for stopping := 1; stopping <= 20; stopping++ { // or while it stopped the old one
		f, r = cut()
		f.stopping = stopping
		if from, to, err := r.Versions(t.Context()); err != nil || from != "8.2.9" || to == "" {
			t.Errorf("stopped after %d calls: %q to %q, %v", stopping, from, to, err)
		}
		if f.is(fmt.Sprintf("stopped after %d calls", stopping), old); f.stopping > 0 {
			t.Errorf("it had not stopped after %d calls", stopping)
		}
	}
	f, r = cut() // one that takes longer to end than a look waits
	f.stopping = 1 << 30
	_, _, _ = r.Versions(t.Context())
	f.stopping = 1
	if from, to, err := r.Versions(t.Context()); err != nil || from != "8.2.9" || to == "" {
		t.Errorf("the look after that: %q to %q, %v", from, to, err)
	}
	f.is("one that ended after the look", old)
	f.noNote("one that ended after the look", r)
	f, r = cut()
	f.status = "removing"
	short, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	if _, _, err := r.Versions(short); !errors.Is(err, ErrRedisDown) {
		t.Errorf("one that never goes: %v", err)
	}
	f, r = cut()
	f.status, f.fails = "dead", "rm --force"
	if _, _, err := r.Versions(t.Context()); !errors.Is(err, ErrRedisDown) {
		t.Errorf("one that Docker cannot remove: %v", err)
	}
}

// The new version has lost keys, and the way back did not work, or the power went before
// anybody had counted. A look must not take it for a Redis that works.
func TestALateLookAtARedisThatLostKeys(t *testing.T) {
	image, old := release.RedisImage("8.2"), oldImage("8.2.9")
	f, r := newFakeRedis(t, "8.2.9")
	var room func()
	f.started = func() { f.keys, room = 500, noRoom(t) }
	if err := r.Replace(t.Context()); !errors.Is(err, ErrRedisDown) {
		t.Errorf("on a full disk: %v", err)
	}
	if _, _, err := r.Versions(t.Context()); !errors.Is(err, ErrRedisDown) || f.image != image || f.status != "running" {
		t.Errorf("on a full disk even that one went: %v, %q is %q", err, f.image, f.status)
	}
	room()
	f.started = func() { f.keys = 1000 }
	if from, to, err := r.Versions(t.Context()); err != nil || from != "8.2.9" || to == "" {
		t.Errorf("%q to %q, %v", from, to, err)
	}
	f.is("when the disk has room again", old)
	f.noNote("when the disk has room again", r)

	for call := 1; ; call++ {
		f, r := newFakeRedis(t, "8.2.9")
		f.users = f.working
		f.started = func() {
			if f.keys = 1000; f.image == image {
				f.keys = 500
			}
		}
		if !f.cutAt(call, true, func() error { _ = r.Replace(t.Context()); return nil }) {
			break
		}
		where := fmt.Sprintf("cut at call %d, %q", call, f.calls[len(f.calls)-1])
		if _, _, err := r.Versions(t.Context()); err != nil {
			t.Errorf("%s: %v", where, err)
		}
		f.is(where, old)
		f.noNote(where, r)
	}
}

func TestAnotherRedisCameMeanwhile(t *testing.T) {
	f, r := newFakeRedis(t, "8.2.9")
	if err := writeRecord(r.note(), imageChange{From: oldImage("8.2.9"), To: release.RedisImage("8.2")}); err != nil {
		t.Fatal(err)
	}
	f.image, f.status = release.RedisImage("8.12"), "exited"
	if from, to, err := r.Versions(t.Context()); !errors.Is(err, ErrRedisDown) || from+to != "" || f.status != "exited" {
		t.Errorf("%q to %q, %v, %s", from, to, err, f.status)
	}
	f.noNote("after another Redis", r)
	f.status = "running"
	if from, to, err := r.Versions(t.Context()); err != nil || from+to != "" {
		t.Errorf("when it runs: %q to %q, %v", from, to, err)
	}
}

func TestRedisWaitsForABackupAndNotForARestore(t *testing.T) {
	requireLinux(t)
	f, r := newFakeRedis(t, "8.2.9")
	holds := func(who string) (free func()) {
		free, err := lockAs(t.Context(), r.dir, who, 0)
		if err != nil {
			t.Fatal(err)
		}
		return free
	}
	free := holds(restoreCommand)
	started := time.Now()
	if err := r.Replace(t.Context()); !errors.Is(err, ErrRedisBusy) || time.Since(started) > 10*time.Second {
		t.Errorf("while a restore works: %v after %s", err, time.Since(started))
	}
	// It makes the container again itself.
	if err := writeRecord(r.note(), imageChange{From: oldImage("8.2.9"), To: release.RedisImage("8.2")}); err != nil {
		t.Fatal(err)
	}
	f.status = "exited"
	if _, _, err := r.Versions(t.Context()); !errors.Is(err, ErrRedisDown) || f.status != "exited" {
		t.Errorf("a look while a restore works: %v, %s", err, f.status)
	}
	free()

	free = holds(backupCommand)
	if _, _, err := r.Versions(t.Context()); err != nil || f.status != "running" {
		t.Errorf("a look while a backup works: %v, %s", err, f.status)
	}
	f.working = []string{"default", "shop", "new"}
	r.patience = 0
	if err := r.Replace(t.Context()); !errors.Is(err, ErrRedisBusy) {
		t.Errorf("while a backup works: %v", err)
	}
	r.patience = time.Minute
	go func() {
		time.Sleep(time.Second)
		free()
	}()
	if err := r.Replace(t.Context()); err != nil {
		t.Errorf("after the backup: %v", err)
	}
	f.is("after the backup", release.RedisImage("8.2"))
}

// An empty Redis for a backup of a newer series.
func newEmptyRedis(t *testing.T, version string) (*fakeDocker, *redisRestorer) {
	f, r := newFakeRedis(t, version)
	f.keys, f.functions = -5, 0 // the other five are in db3
	if err := r.signIn(); err != nil {
		t.Fatal(err)
	}
	return f, r.redis
}

func (f *fakeDocker) hasSeries(when, image, series string) {
	f.t.Helper()
	raw, err := os.ReadFile(redisComposeFile)
	if err != nil {
		f.t.Fatal(err)
	}
	if got := seriesInSettings(f.t); f.image != image || f.status != "running" || string(raw) != composeWith(image) || got != series || !slices.Equal(f.working, []string{"default", "shop", "new"}) {
		f.t.Errorf("%s: the container is %s and has %s, the console expects %s, users %v\n%s", when, f.status, f.image, got, f.working, raw)
	}
}

// Series 8.2 does not start with the line for a damaged end, so it comes and goes with the series.
func (f *fakeDocker) hasTail(when string, want string) {
	f.t.Helper()
	if raw, err := os.ReadFile(redisConfFile); err != nil || string(raw) != want {
		f.t.Errorf("%s: the settings of Redis are %q, %v", when, raw, err)
	}
}

func TestAnEmptyRedisBecomesTheNewestSeries(t *testing.T) {
	newest := release.RedisImage(release.NewestRedis)
	for series, version := range map[string]string{"8.2": "8.2.9", "8.8": "8.8.2"} {
		f, r := newEmptyRedis(t, version)
		if err := r.changeSeries(t.Context()); err != nil {
			t.Errorf("%s: %v", series, err)
		}
		f.hasSeries("from "+series, newest, release.NewestRedis)
		f.hasNetworks("from " + series)
		f.hasTail("from "+series, confOfRedis+redisTail)

		f, r = newEmptyRedis(t, version)
		f.broken = newest
		if err := r.changeSeries(t.Context()); err == nil {
			t.Errorf("%s: no error", series)
		}
		f.hasSeries("back to "+series, oldImage(version), series)
		f.hasNetworks("back to " + series)
		f.hasTail("back to "+series, confOfRedis)

		for call := 1; ; call++ {
			f, r = newEmptyRedis(t, version)
			f.users = f.working
			if !f.cutAt(call, call%2 == 0, func() error { return r.changeSeries(t.Context()) }) {
				break
			}
			where := fmt.Sprintf("from %s, cut at call %d, %q", series, call, f.calls[len(f.calls)-1])
			if err := r.changeSeries(t.Context()); err != nil {
				t.Errorf("%s: %v", where, err)
			}
			f.hasSeries(where, newest, release.NewestRedis)
			f.hasTail(where, confOfRedis+redisTail)
		}
	}
	f, r := newEmptyRedis(t, "8.8.2")
	own := confOfRedis + "AOF-load-corrupt-tail-max-size 0\n"
	if err := errors.Join(os.WriteFile(redisConfFile, []byte(own), 0o600), r.changeSeries(t.Context())); err != nil {
		t.Error(err)
	}
	f.hasTail("with a line of the owner", own)

	f, r = newEmptyRedis(t, "8.8.2")
	f.keys = 1
	if err := r.changeSeries(t.Context()); reasonOf(err).code != backupwork.FailedNotAllowed {
		t.Errorf("with a key: %v", err)
	}
	f.hasSeries("with a key", oldImage("8.8.2"), "8.8")

	// The way back was cut off after the files, and now the newest one works.
	f, r = newEmptyRedis(t, "8.8.2")
	f.image = newest
	if err := r.changeSeries(t.Context()); err != nil {
		t.Error(err)
	}
	f.hasSeries("with older files", newest, release.NewestRedis)

	// Docker still removes the old one, as a job that was killed told it.
	for going := 1; going <= 6; going++ {
		f, r = newEmptyRedis(t, "8.2.9")
		f.users, f.status, f.going = f.working, "removing", going
		if err := r.changeSeries(t.Context()); err != nil {
			t.Errorf("gone after %d calls: %v", going, err)
		}
		f.hasSeries(fmt.Sprintf("gone after %d calls", going), newest, release.NewestRedis)
	}
}

// Root can end the restore of everything right after a power cut. What Redis is and what
// the console expects have to be the same then as well.
func TestAnEmptyRedisIsTakenBackAfterACut(t *testing.T) {
	for call := 1; ; call++ {
		f, r := newEmptyRedis(t, "8.2.9")
		f.users = f.working
		if !f.cutAt(call, false, func() error { return r.changeSeries(t.Context()) }) {
			break
		}
		where := fmt.Sprintf("cut at call %d, %q", call, f.calls[len(f.calls)-1])
		if err := (&restoreJob{redis: r}).redisBack(t.Context(), &everything{Series: true}); err != nil {
			t.Errorf("%s: %v", where, err)
		}
		series := "8.2"
		if f.image != oldImage("8.2.9") {
			series = release.NewestRedis
		}
		f.hasSeries(where, f.image, series)
	}
}

func TestTheInstallerWritesTheSameLineForADamagedEnd(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "deploy", "lib", "mutate.sh"))
	if err != nil {
		t.Fatal(err)
	}
	note, line, _ := strings.Cut(strings.TrimSpace(redisTail), "\n")
	for _, want := range []string{"REDGRES_REDIS_TAIL_NOTE='" + note + "'\n", ` '` + line + "'\n"} {
		if !strings.Contains(string(raw), want) {
			t.Errorf("mutate.sh does not have %q", want)
		}
	}
}

func TestRedisAnswersAfterItsStart(t *testing.T) {
	const start = "1:M 29 Dec 2026 14:46:56.792 # "
	was := redisSilence
	t.Cleanup(func() { redisSilence = was })
	redisSilence = 50 * time.Millisecond
	for what, c := range map[string]struct {
		change func(*fakeDocker)
		data   bool
		want   string // the end of the error, or empty
	}{
		"it works":                           {func(*fakeDocker) {}, false, ""},
		"it reads for long":                  {func(f *fakeDocker) { f.loading = 200 }, false, ""},
		"another password":                   {func(f *fakeDocker) { f.password = "newer" }, false, ""},
		"it was stopped":                     {func(f *fakeDocker) { f.status = "exited" }, false, ""},
		"the first start repaired its files": {func(f *fakeDocker) { f.ends = 5 }, false, ""},
		"it says nothing":                    {func(f *fakeDocker) { f.busy = true }, false, "does not answer"},
		"Docker cannot start it":             {func(f *fakeDocker) { f.status, f.rotten = "exited", f.image }, false, "exit status 1"},
		"it ends": {func(f *fakeDocker) {
			f.broken, f.log = f.image, "*** FATAL CONFIG FILE ERROR (Redis 8.2.13) ***\n"
		}, false, "Redis ends at every start\nThe last lines of the log of Redis:\n  *** FATAL CONFIG FILE ERROR (Redis 8.2.13) ***"},
		"zeros in its file": {func(f *fakeDocker) {
			f.broken, f.log = f.image, start+"Bad file format reading the append only file: make a backup of your AOF file, then use ./redis-check-aof --fix <filename>\n"+strings.Repeat("Server initialized\n", 90)
		}, true, "then use ./redis-check-aof --fix <filename>"},
		"Docker's log is damaged too": {func(f *fakeDocker) {
			f.broken, f.log, f.hidden = f.image, start+"Bad file format reading the append only file\n", 200
		}, true, start + "Bad file format reading the append only file"},
		"half a command": {func(f *fakeDocker) {
			f.broken, f.log = f.image, start+"Unknown command 'EX hunter2' reading the append only file: make a backup\n"
		}, true, start + "Unknown command [hidden] reading the append only file: make a backup"},
		"the first part of its data": {func(f *fakeDocker) {
			f.broken, f.log = f.image, start+"Internal error in RDB reading offset 0, function at rdb.c:439 -> Invalid LZF compressed string\n"
		}, true, "Invalid LZF compressed string"},
		"its list of files": {func(f *fakeDocker) {
			f.broken, f.log = f.image, "*** FATAL AOF MANIFEST FILE ERROR ***\n"+start+"The AOF manifest file contains too long line\n"
		}, true, "FATAL AOF MANIFEST FILE ERROR ***"},
	} {
		f, r := newFakeRedis(t, "8.12.2")
		c.change(f)
		err := r.Answers(t.Context())
		if (err == nil) != (c.want == "") || errors.Is(err, ErrRedisData) != c.data || err != nil && !strings.HasSuffix(err.Error(), c.want) {
			t.Errorf("%s: %v", what, err)
		}
	}
	// The server goes down, and nobody waits any more.
	f, r := newFakeRedis(t, "8.12.2")
	f.loading = 1 << 30
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer cancel()
	if err := r.Answers(ctx); err == nil {
		t.Error("a Redis that still reads counts as working")
	}
}

// What Redis writes behind an open transaction would be gone after its next start.
func TestRedisWritesItsFileAnewAfterADamagedEnd(t *testing.T) {
	const cut, ready = "* AOF appendonly.aof.1.incr.aof loaded anyway because aof-load-truncated is enabled\n", "* Ready to accept connections tcp\n"
	always := func() bool { return true }
	for what, c := range map[string]struct {
		change func(*fakeDocker)
		want   int
		stops  int // the same for a Redis that is about to be stopped
	}{
		"a whole file":                   {func(f *fakeDocker) { f.log = ready }, 0, 0},
		"it left out the end":            {func(f *fakeDocker) { f.log = cut + ready + strings.Repeat("later\n", 20000) }, 1, 1},
		"it takes long":                  {func(f *fakeDocker) { f.log, f.slow = cut, 20 }, 1, 1},
		"it is at it":                    {func(f *fakeDocker) { f.log, f.rewrites, f.writing = cut, 1, 20 }, 1, 1},
		"the log is damaged":             {func(f *fakeDocker) { f.log, f.hidden = cut+ready, 1 }, 1, 1},
		"it still reads":                 {func(f *fakeDocker) { f.log, f.loading = cut, 5 }, 1, 0},
		"it repairs its files and works": {func(f *fakeDocker) { f.log, f.ends = cut, 2 }, 1, 0},
		"it ends at every start":         {func(f *fakeDocker) { f.log, f.broken = cut, f.image }, 0, 0},
		"another password":               {func(f *fakeDocker) { f.log, f.password = cut, "newer" }, 0, 0},
		"it did it already":              {func(f *fakeDocker) { f.log, f.rewrites = cut, 7 }, 7, 7},
		"the owner stopped it":           {func(f *fakeDocker) { f.log, f.status = cut, "exited" }, 0, 0},
	} {
		for _, stops := range []bool{false, true} {
			f, r := newFakeRedis(t, "8.12.2")
			c.change(f)
			status, wait, want := f.status, always, c.want
			if stops {
				wait, want = nil, c.stops
			}
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			err := r.WriteAnew(ctx, wait)
			if err != nil || f.rewrites != want || f.writing > 0 || f.status != status {
				t.Errorf("%s, about to be stopped %t: %d times, %d looks left, the container is %s, %v", what, stops, f.rewrites, f.writing, f.status, err)
			}
			if err = r.WriteAnew(ctx, wait); err != nil || f.rewrites > c.want {
				t.Errorf("%s: once more, %v", what, err)
			}
			cancel()
		}
	}
	// It never ends reading or writing, and somebody else waits for the job.
	for _, change := range []func(*fakeDocker){func(f *fakeDocker) { f.loading = 1 << 30 }, func(f *fakeDocker) { f.busy = true }, func(f *fakeDocker) { f.slow = 1 << 30 }} {
		f, r := newFakeRedis(t, "8.12.2")
		f.log = cut
		change(f)
		looks := 3
		if err := r.WriteAnew(t.Context(), func() bool { looks--; return looks > 0 }); err != nil || looks != 0 {
			t.Errorf("it waited on, %d, %v", looks, err)
		}
		ctx, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
		if err := r.WriteAnew(ctx, always); !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("the job was stopped: %v", err)
		}
		cancel()
	}
	// Without room the next start still loses something, so nobody may think that all is well.
	f, r := newFakeRedis(t, "8.12.2")
	f.log, f.fullDisk = cut+"# Error writing append only file on disk: No space left on device\n", true
	for range 2 {
		if err := r.WriteAnew(t.Context(), nil); err == nil || !strings.Contains(err.Error(), "No space left on device") {
			t.Errorf("on a full disk: %v", err)
		}
	}
	f.fullDisk = false
	if err := r.WriteAnew(t.Context(), nil); err != nil || f.rewrites != 1 {
		t.Errorf("with room again: %d times, %v", f.rewrites, err)
	}
	// A new file that would fill the disk is not begun: PostgreSQL stops on a full one.
	f, r = newFakeRedis(t, "8.12.2")
	f.log, f.lacks = cut, 1
	if err := r.WriteAnew(t.Context(), nil); err == nil || !strings.Contains(err.Error(), "enough free space") || f.rewrites != 0 {
		t.Errorf("without room for the new file: %d times, %v", f.rewrites, err)
	}
	f.lacks = 0
	if err := r.WriteAnew(t.Context(), nil); err != nil || f.rewrites != 1 {
		t.Errorf("with room for it: %d times, %v", f.rewrites, err)
	}
	// A rewrite that failed after it had begun has a time as well.
	f.fullDisk = true
	if err := r.WriteAnew(t.Context(), nil); err == nil {
		t.Error("a rewrite that failed counts as done")
	}
}
