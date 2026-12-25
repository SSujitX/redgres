package backupops

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/SSujitX/redgres/internal/backupwork"
	"github.com/SSujitX/redgres/internal/config"
)

// These tests make containers of their own with the images redis:8.2.9 and
// redis:8.8.2. They need root, /usr/bin/docker and an engine that nobody else needs
// (docs/TESTING.md).
const (
	redis82 = "redis:8.2.9"
	redis88 = "redis:8.8.2"

	livePassword = "p\"w \\ü 'x"
)

type liveRedis struct {
	*redisRestorer
	t *testing.T
}

func requireDocker(t *testing.T) {
	t.Helper()
	if os.Getenv("REDGRES_TEST_REDIS_RESTORE") != "disposable" {
		t.Skip("REDGRES_TEST_REDIS_RESTORE=disposable is not set")
	}
}

// newLiveRedis starts a Redis as the installer makes it.
func newLiveRedis(t *testing.T, image string) *liveRedis {
	t.Helper()
	requireDocker(t)
	name := "redgres-live-" + randomID()[:12]
	address := filepath.Join(t.TempDir(), "redis.url")
	secret := url.URL{Scheme: "redis", User: url.UserPassword("default", livePassword), Host: "127.0.0.1:6380", Path: "/0"}
	if err := os.WriteFile(address, []byte(secret.String()+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	live := &liveRedis{&redisRestorer{cfg: config.Config{RedisAdminURLFile: address}, container: name}, t}
	t.Cleanup(func() {
		_, _ = docker(context.Background(), nil, "rm", "-f", "-v", name, name+"-restore")
		_, _ = docker(context.Background(), nil, "volume", "rm", name+"-data", name+"-conf")
	})
	conf := "bind 0.0.0.0\nport 6379\nprotected-mode yes\nappendonly yes\ndir /data\naclfile /data/users.acl\nmaxmemory 512mb\nmaxmemory-policy noeviction\nenable-debug-command local\n"
	live.docker(strings.NewReader(conf), "run", "--rm", "-i", "--network=none", "-v", name+"-data:/data", "-v", name+"-conf:/conf", "--entrypoint=sh", image, "-ec",
		`cat >/conf/redis.conf; echo "$1" >/data/users.acl; chown -R 999:999 /conf /data; chmod 750 /data; chmod 600 /data/users.acl /conf/redis.conf`, "sh",
		fmt.Sprintf("user default on #%x ~* &* +@all", sha256.Sum256([]byte(livePassword))))
	live.docker(nil, "run", "-d", "--name="+name, "--restart=unless-stopped", "--network=none", "-e", "SKIP_FIX_PERMS=1", "-v", name+"-data:/data",
		"-v", name+"-conf:/usr/local/etc/redis:ro", image, "redis-server", "/usr/local/etc/redis/redis.conf")
	if _, err := live.start(t.Context()); err != nil {
		t.Fatal(err)
	}
	return live
}

func (l *liveRedis) docker(stdin io.Reader, args ...string) string {
	l.t.Helper()
	out, err := docker(l.t.Context(), stdin, args...)
	if err != nil {
		l.t.Fatalf("docker %s: %v", args[0], err)
	}
	return out
}

func (l *liveRedis) do(commands ...string) string {
	l.t.Helper()
	answer, err := l.ask(l.t.Context(), strings.Join(commands, "\n"))
	if err != nil {
		l.t.Fatal(err)
	}
	return answer
}

func (l *liveRedis) digest() string { l.t.Helper(); return l.do("DEBUG DIGEST") }

func (l *liveRedis) files() string {
	l.t.Helper()
	return strings.TrimSpace(l.docker(nil, "exec", l.container, "sh", "-c", "ls -A /data | tr '\\n' ' '"))
}

const (
	shopUser = "user shop on sanitize-payload " + hashB + " ~shop:* resetchannels -@all +get +set"
	libHello = `FUNCTION LOAD "#!lua name=lib\nredis.register_function('hello', function() return 'there' end)"`
)

// fillAll puts one of everything into three databases.
func (l *liveRedis) fillAll() {
	l.t.Helper()
	big := strings.Repeat("0123456789abcdef", 4096)
	l.do("SELECT 0", "SET text hello", "SET later x EX 86400", "HSET hash a 1 b 2", "HEXPIRE hash 86400 FIELDS 1 a", "RPUSH list a b c", "SADD set 1 2 three", "ZADD sorted 1 a 2.5 b",
		"XADD stream 1-1 a 1", "XADD stream 1-2 a 2", "XGROUP CREATE stream workers 0", "XREADGROUP GROUP workers w1 COUNT 1 STREAMS stream >",
		`JSON.SET doc $ "{\"a\":[1,2]}"`, "SET big "+big, libHello,
		"SELECT 3", "SET other database", "SELECT 15", "SET last database PX 86400000")
}

// dumpTo saves and copies the dump.
func (l *liveRedis) dumpTo(path string) *os.File {
	l.t.Helper()
	if got := l.do("SAVE"); got != "OK" {
		l.t.Fatal(got)
	}
	raw := l.docker(nil, "exec", l.container, "cat", "/data/dump.rdb")
	if err := os.WriteFile(path, []byte(raw), 0o600); err != nil {
		l.t.Fatal(err)
	}
	return openDump(l.t, path)
}

func openDump(t *testing.T, path string) *os.File {
	t.Helper()
	file, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { file.Close() })
	return file
}

func wantCode(t *testing.T, err error, code string) *restoreError {
	t.Helper()
	var known *restoreError
	if !errors.As(err, &known) || known.code != code {
		t.Fatalf("%v instead of %s", err, code)
	}
	return known
}

func TestLiveRedisComesBackAndForth(t *testing.T) {
	for _, way := range [][2]string{{redis82, redis82}, {redis82, redis88}, {redis88, redis88}} {
		t.Run(way[0]+" to "+way[1], func(t *testing.T) {
			ctx := t.Context()
			source := newLiveRedis(t, way[0])
			source.fillAll()
			want := source.digest()
			dump := source.dumpTo(filepath.Join(t.TempDir(), "redis.rdb"))

			live := newLiveRedis(t, way[1])
			live.do("SET present 1", "SELECT 5", "SET present 5", "ACL SETUSER shop on >secret ~shop:* +get +set", "ACL SETUSER memory on >secret +get")
			before := live.digest()
			keys, used, err := live.check(ctx, dump)
			if err != nil || keys != 11 || used < 500_000 {
				t.Fatalf("check: %d keys, %d bytes, %v", keys, used, err)
			}
			if live.digest() != before {
				t.Fatal("the check changed something")
			}
			if keys, err := live.replace(ctx, dump, nil, "before_1"); err != nil || keys != 11 {
				t.Fatalf("replace: %d, %v", keys, err)
			}
			back := func(when string) {
				t.Helper()
				if got := live.digest(); got != want {
					t.Fatalf("%s: digest %s instead of %s", when, got, want)
				}
				if got := live.do("FCALL hello 0"); got != "there" {
					t.Errorf("%s: the function says %q", when, got)
				}
				if got := live.do("XPENDING stream workers"); !strings.HasPrefix(got, "1\n1-1\n") {
					t.Errorf("%s: pending %q", when, got)
				}
				// A user that was in memory only is there too.
				if got := live.do("AUTH shop secret", "GET shop:x", "AUTH memory secret"); got != "OK\n\nOK" {
					t.Errorf("%s: the users say %q", when, got)
				}
			}
			back("after the restore")
			if got := live.files(); got != "appendonlydir before_1 users.acl" {
				t.Errorf("files: %s", got)
			}
			live.docker(nil, "restart", "-t", "120", live.container)
			if _, err := live.start(ctx); err != nil {
				t.Fatal(err)
			}
			back("after a restart")
			live.do("SET written after", "BGREWRITEAOF")
			want = live.digest()

			if bytes, err := live.sizeOf(ctx, "before_1"); err != nil || bytes < 100 {
				t.Errorf("size: %d, %v", bytes, err)
			}
			if keys, err := live.exchange(ctx, "before_1"); err != nil || keys != 2 || live.digest() != before {
				t.Fatalf("exchange: %d, %v", keys, err)
			}
			if keys, err := live.exchange(ctx, "before_1"); err != nil || keys != 12 {
				t.Fatalf("exchange: %d, %v", keys, err)
			}
			back("after two exchanges")
			for range 2 {
				if err := live.forget(ctx, "before_1"); err != nil {
					t.Fatal(err)
				}
			}
			_, err = live.sizeOf(ctx, "before_1")
			wantCode(t, err, backupwork.FailedKept)
			_, err = live.exchange(ctx, "before_1")
			wantCode(t, err, backupwork.FailedKept)
			if got := live.files(); got != "appendonlydir users.acl" {
				t.Errorf("files: %s", got)
			}
			back("at the end")
		})
	}
}

func TestLiveRedisRefusesBeforeItStops(t *testing.T) {
	ctx, dir := t.Context(), t.TempDir()
	newer := newLiveRedis(t, redis88)
	newer.fillAll()
	fromNewer := newer.dumpTo(filepath.Join(dir, "newer.rdb"))

	live := newLiveRedis(t, redis82)
	live.fillAll()
	path := filepath.Join(dir, "redis.rdb")
	live.dumpTo(path)
	good, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	live.do("SET present 1")
	before, started := live.digest(), live.docker(nil, "inspect", "-f", "{{.State.StartedAt}}", live.container)

	other := func(name string, raw []byte) *os.File {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), raw, 0o600); err != nil {
			t.Fatal(err)
		}
		return openDump(t, filepath.Join(dir, name))
	}
	changed := slices.Clone(good)
	changed[len(changed)/2] ^= 1
	for what, test := range map[string]struct {
		dump *os.File
		code string
	}{
		"a newer Redis":   {fromNewer, backupwork.FailedRedisOld},
		"a changed byte":  {other("changed", changed), backupwork.FailedDamaged},
		"a cut":           {other("cut", good[:len(good)-1]), backupwork.FailedDamaged},
		"another file":    {other("text", []byte("hello world")), backupwork.FailedDamaged},
		"commands behind": {other("tail", append(slices.Clone(good), "*3\r\n$3\r\nSET\r\n$4\r\nevil\r\n$1\r\n1\r\n"...)), backupwork.FailedDamaged},
	} {
		live.dump = nil
		_, err := live.replace(ctx, test.dump, nil, "before")
		var known *restoreError
		if !errors.As(err, &known) || known.code != test.code {
			t.Errorf("%s: %v", what, err)
		} else if known.code == backupwork.FailedRedisOld && known.detail != "8.8.2" {
			t.Errorf("%s: detail %q", what, known.detail)
		}
	}

	dump := openDump(t, path)
	live.do("CONFIG SET maxmemory 1mb")
	live.dump = nil
	_, err = live.replace(ctx, dump, nil, "before")
	if known := wantCode(t, err, backupwork.FailedMemory); known.free != 1<<20 || known.need <= known.free {
		t.Errorf("memory: %+v", known)
	}
	live.do("CONFIG SET maxmemory 512mb")

	if _, _, err := live.check(ctx, dump); err != nil {
		t.Fatal(err)
	}
	_, err = live.replace(ctx, other("exchanged", changed), nil, "before")
	wantCode(t, err, backupwork.FailedDamaged)
	live.dump = nil
	_, err = live.replace(ctx, dump, strings.NewReader("no users"), "before")
	wantCode(t, err, backupwork.FailedDamaged)
	live.do("CONFIG SET appendonly no")
	_, err = live.replace(ctx, dump, nil, "before")
	wantCode(t, err, backupwork.FailedUnsupported)
	live.do("CONFIG SET appendonly yes")

	if live.digest() != before || live.docker(nil, "inspect", "-f", "{{.State.StartedAt}}", live.container) != started {
		t.Error("Redis was stopped or changed")
	}
	if err := live.recover(ctx); err != nil {
		t.Fatal(err)
	}
	if got := live.files(); got != "appendonlydir dump.rdb users.acl" {
		t.Errorf("files: %s", got)
	}
}

// A restore of everything: the users come along, and nothing is kept.
func TestLiveRedisUsersOfABackup(t *testing.T) {
	ctx := t.Context()
	source := newLiveRedis(t, redis82)
	source.fillAll()
	want := source.digest()
	source.do("ACL SETUSER shop on >secret ~shop:* resetchannels -@all +GET +SET +XGROUP", "ACL SETUSER root on >secret ~* &* +@all", "ACL SETUSER default >old")
	users := source.do("ACL LIST")
	live := newLiveRedis(t, redis88)
	live.do("ACL SETUSER gone on >secret ~gone:* +get")
	keys, err := live.replace(ctx, source.dumpTo(filepath.Join(t.TempDir(), "redis.rdb")), strings.NewReader(users), "")
	if err != nil || keys != 11 || live.digest() != want {
		t.Fatalf("%d, %v", keys, err)
	}
	if got := live.leftOut; !slices.Equal(got, []backupwork.Left{{Kind: "REDIS USER", Name: "root"}}) {
		t.Errorf("left out: %v", got)
	}
	if got := live.do("ACL USERS"); got != "default\nshop" {
		t.Errorf("users: %q", got)
	}
	if got := live.do("AUTH shop secret", "GET shop:x", "GET text"); !strings.HasPrefix(got, "OK\n\nNOPERM") {
		t.Errorf("shop: %q", got)
	}
	if got := live.do("AUTH default old"); !strings.HasPrefix(got, "WRONGPASS") {
		t.Errorf("the password of the old server: %q", got)
	}
	if got := live.files(); got != "appendonlydir users.acl" {
		t.Errorf("files: %s", got)
	}
}

func TestLiveRedisGoesBackWhenItCannotStart(t *testing.T) {
	ctx, dir := t.Context(), t.TempDir()
	live := newLiveRedis(t, redis82)
	live.fillAll()
	path := filepath.Join(dir, "redis.rdb")
	dump := live.dumpTo(path)
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	live.do("SET present 1")
	before := live.digest()
	if _, _, err := live.check(ctx, dump); err != nil {
		t.Fatal(err)
	}
	checked := *live.dump
	raw[len(raw)/2] ^= 1
	if err := os.WriteFile(filepath.Join(dir, "bad"), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	for what, test := range map[string]struct {
		dump *os.File
		seen checkedDump
	}{
		"a file that makes it loop": {openDump(t, filepath.Join(dir, "bad")), checkedDump{size: checked.size, keys: checked.keys, sum: sha256.Sum256(raw)}},
		"fewer keys than expected":  {dump, checkedDump{size: checked.size, keys: checked.keys + 1, sum: checked.sum}},
	} {
		live.dump = &test.seen
		_, err := live.replace(ctx, test.dump, nil, "before")
		wantCode(t, err, backupwork.FailedRedis)
		t.Logf("%s: %v", what, err)
		if live.digest() != before {
			t.Errorf("%s: the data from before is not back", what)
		}
		if got := live.files(); got != "appendonlydir dump.rdb users.acl" {
			t.Errorf("%s: files: %s", what, got)
		}
	}
}

// TestLiveRedisSurvivesAPowerCut stops after each step in the data folder, and also
// lets somebody start the container there by hand.
func TestLiveRedisSurvivesAPowerCut(t *testing.T) {
	ctx := t.Context()
	live := newLiveRedis(t, redis82)
	live.fillAll()
	dump := live.dumpTo(filepath.Join(t.TempDir(), "redis.rdb"))
	live.do("SET present 1")
	before := live.digest()
	if _, _, err := live.check(ctx, dump); err != nil {
		t.Fatal(err)
	}
	users := "user default on #" + fmt.Sprintf("%x", sha256.Sum256([]byte(livePassword))) + " ~* &* +@all\n" + shopUser + "\n"
	steps := []string{`mkdir "swap.$1"`, `mv -T appendonlydir "swap.$1/appendonlydir"`, `mv -T "$1/appendonlydir" appendonlydir`, `mv -T users.acl "swap.$1/users.acl"`, `mv -T "$1/users.acl" users.acl`}
	for _, from := range []string{newData, "kept_1"} {
		for done := 0; done <= len(steps); done++ {
			for _, byHand := range []bool{false, true} {
				if err := live.fill(ctx, dump, users); err != nil {
					t.Fatal(err)
				}
				if err := live.stop(ctx); err != nil {
					t.Fatal(err)
				}
				script := strings.Join(steps[:done], "\n")
				if from != newData {
					script = "[ -d \"$1\" ] && rm -rf restore.new || mv -T restore.new \"$1\"\n" + script
				}
				if _, err := live.box(ctx, "umask 077\n"+script, from); err != nil {
					t.Fatal(err)
				}
				if byHand {
					live.docker(nil, "start", live.container)
				}
				if err := live.recover(ctx); err != nil {
					t.Fatalf("%s, %d steps, by hand %v: %v", from, done, byHand, err)
				}
				if live.digest() != before || live.do("ACL USERS") != "default" {
					t.Errorf("%s, %d steps, by hand %v: the data from before is not back", from, done, byHand)
				}
				want := "appendonlydir dump.rdb users.acl"
				if from != newData {
					want = "appendonlydir dump.rdb kept_1 users.acl"
				}
				if got := live.files(); got != want {
					t.Errorf("%s, %d steps, by hand %v: files %s", from, done, byHand, got)
				}
			}
		}
	}
	// What was kept is still whole.
	if keys, err := live.exchange(ctx, "kept_1"); err != nil || keys != 11 || live.do("ACL USERS") != "default\nshop" {
		t.Errorf("%d, %v", keys, err)
	}
}

// A restore of everything on a new server, from a backup that Redis 8.8 made.
func TestLiveRedisChangesItsSeries(t *testing.T) {
	ctx, dir := t.Context(), t.TempDir()
	source := newLiveRedis(t, redis88)
	source.fillAll()
	want := source.digest()
	dump := source.dumpTo(filepath.Join(dir, "redis.rdb"))

	live := newLiveRedis(t, redis82)
	live.do("ACL SETUSER shop on >secret ~shop:* +get +set", "ACL SAVE")
	compose := func(image string) string {
		return "services:\n  redis:\n    image: " + image + "\n    container_name: " + live.container + "\n    restart: unless-stopped\n    network_mode: none\n    environment:\n      SKIP_FIX_PERMS: \"1\"\n" +
			"    command: [\"redis-server\", \"/usr/local/etc/redis/redis.conf\"]\n    volumes:\n      - " + live.container + "-data:/data\n      - " + live.container + "-conf:/usr/local/etc/redis:ro\n" +
			"volumes:\n  " + live.container + "-data:\n    external: true\n  " + live.container + "-conf:\n    external: true\n"
	}
	oldImage, oldCompose, oldSettings := redis88Image, redisComposeFile, redisSettings
	t.Cleanup(func() { redis88Image, redisComposeFile, redisSettings = oldImage, oldCompose, oldSettings })
	redisComposeFile, redisSettings = filepath.Join(dir, "redis-compose.yml"), filepath.Join(dir, "redgres.env")
	read := func(path string) string {
		t.Helper()
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return string(raw)
	}
	if err := errors.Join(os.WriteFile(redisComposeFile, []byte(compose(redis82)), 0o644), os.WriteFile(redisSettings, []byte("REDGRES_REDIS_EXPECTED_SERIES=8.2\n"), 0o660)); err != nil {
		t.Fatal(err)
	}
	live.docker(nil, "rm", "-f", live.container)
	live.docker(nil, "compose", "-f", redisComposeFile, "up", "-d", "redis")
	as := func(image, series string) {
		t.Helper()
		if got, err := live.series(ctx); err != nil || got != series || read(redisComposeFile) != compose(image) || read(redisSettings) != "REDGRES_REDIS_EXPECTED_SERIES="+series+"\n" {
			t.Fatalf("series %s, %v\n%s%s", got, err, read(redisSettings), read(redisComposeFile))
		}
		if got := live.do("AUTH shop secret"); got != "OK" {
			t.Errorf("shop: %s", got)
		}
	}
	if _, err := live.start(ctx); err != nil {
		t.Fatal(err)
	}
	_, _, err := live.check(ctx, dump)
	wantCode(t, err, backupwork.FailedRedisOld)

	live.do("SELECT 7", "SET present 1")
	wantCode(t, live.changeSeries(ctx), backupwork.FailedNotAllowed)
	live.do("FLUSHALL")
	// An image that is no Redis 8.8 does not stay.
	live.docker(nil, "tag", redis82, "redis:8.8.99999")
	t.Cleanup(func() { _, _ = docker(context.Background(), nil, "rmi", "redis:8.8.99999") })
	redis88Image = "redis:8.8.99999"
	wantCode(t, live.changeSeries(ctx), backupwork.FailedRedis)
	as(redis82, "8.2")

	redis88Image = redis88
	// Cut off before the container was made again.
	if err := errors.Join(os.WriteFile(redisComposeFile, []byte(compose(redis88)), 0o644), config.PersistRedisSeries(redisSettings, "8.8")); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := live.changeSeries(ctx); err != nil {
			t.Fatal(err)
		}
		as(redis88, "8.8")
	}
	if keys, err := live.replace(ctx, dump, nil, ""); err != nil || keys != 11 || live.digest() != want {
		t.Fatalf("%d, %v", keys, err)
	}
}

// killer takes the place of docker. At one call it kills the program that made it,
// before that call or a moment after its start.
const killer = `#!/bin/bash
real=/usr/bin/docker.real dir=/run/redgres-kill
[[ -f $dir/at ]] || exec $real "$@"
read -r at mode <$dir/at
n=$(($(<$dir/count) + 1)); echo $n >$dir/count
((n == at)) || exec $real "$@"
echo "$1" >$dir/killed
rm $dir/at
if [[ $mode == during ]]; then
  $real "$@" <&0 &
  sleep 0.$((RANDOM % 4))5
  kill -9 $PPID; kill -9 $!
else
  kill -9 $PPID
fi
`

func TestLiveRedisSurvivesAKill(t *testing.T) {
	ctx, dir := t.Context(), t.TempDir()
	live := newLiveRedis(t, redis82)
	live.fillAll()
	path := filepath.Join(dir, "redis.rdb")
	live.dumpTo(path)
	restored := live.digest()
	live.do("SET present 1")
	before := live.digest()
	if err := errors.Join(os.Rename("/usr/bin/docker", "/usr/bin/docker.real"), os.WriteFile("/usr/bin/docker", []byte(killer), 0o755), os.MkdirAll("/run/redgres-kill", 0o755)); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Rename("/usr/bin/docker.real", "/usr/bin/docker") })
	write := func(name, text string) {
		t.Helper()
		if err := os.WriteFile("/run/redgres-kill/"+name, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	// Before each try the present data is what it was, and for an exchange the dump is
	// the kept data.
	for _, action := range []string{"replace", "exchange"} {
		if action == "exchange" {
			if _, err := live.replace(ctx, openDump(t, path), nil, "kept"); err != nil {
				t.Fatal(err)
			}
			if _, err := live.exchange(ctx, "kept"); err != nil {
				t.Fatal(err)
			}
		}
		for _, mode := range []string{"before", "during"} {
			went := 0
			for at := 1; ; at++ {
				write("count", "0\n")
				write("at", strconv.Itoa(at)+" "+mode+"\n")
				child := exec.Command(executable, "-test.run=^TestLiveRedisChild$", "-test.v")
				child.Env = append(os.Environ(), "REDGRES_TEST_CHILD="+strings.Join([]string{action, live.container, live.cfg.RedisAdminURLFile, path}, "|"))
				out, err := child.CombinedOutput()
				if err == nil {
					if at < 15 {
						t.Fatalf("it ended after %d calls:\n%s", at, out)
					}
					t.Logf("%s, %s: %d places, at %d of them it was done", action, mode, at-1, went)
				} else if !strings.Contains(err.Error(), "killed") {
					t.Fatalf("%s, %s call %d: %v\n%s", action, mode, at, err, out)
				}
				_ = os.Remove("/run/redgres-kill/at")
				killed, _ := os.ReadFile("/run/redgres-kill/killed")
				where := fmt.Sprintf("%s, %s call %d (%s)", action, mode, at, bytes.TrimSpace(killed))
				if err := live.recover(ctx); err != nil {
					t.Fatalf("%s: %v", where, err)
				}
				files := live.files()
				switch digest := live.digest(); {
				case digest == before && action == "replace" && files != "appendonlydir users.acl" && files != "appendonlydir dump.rdb users.acl",
					digest == before && action == "exchange" && files != "appendonlydir kept users.acl",
					digest == restored && files != "appendonlydir kept users.acl",
					digest != before && digest != restored:
					t.Fatalf("%s: digest %s, files %s", where, digest, files)
				case digest == restored:
					went++
					if _, err := live.exchange(ctx, "kept"); err != nil || live.digest() != before {
						t.Fatalf("%s: what was kept is not what was there: %v", where, err)
					}
					if action == "replace" {
						if err := live.forget(ctx, "kept"); err != nil {
							t.Fatal(err)
						}
					}
				}
				if err == nil {
					break
				}
			}
		}
	}
}

func TestLiveRedisRemovesWhatAKilledJobLeft(t *testing.T) {
	live := newLiveRedis(t, redis82)
	left := live.container + "-restore"
	live.docker(nil, "run", "-d", "--name="+left, "--network=none", "--entrypoint=sleep", redis82, "600")
	volume := strings.TrimSpace(live.docker(nil, "inspect", "--format={{range .Mounts}}{{.Name}}{{end}}", left))
	if len(volume) != 64 {
		t.Fatalf("the container has the volume %q", volume)
	}
	if err := live.recover(t.Context()); err != nil {
		t.Fatal(err)
	}
	for _, gone := range [][]string{{"container", "inspect", left}, {"volume", "inspect", volume}} {
		if _, err := docker(t.Context(), nil, gone...); err == nil {
			t.Errorf("the %s is still there", gone[0])
		}
	}
	if files := live.files(); files != "appendonlydir users.acl" {
		t.Errorf("Redis has the files %s", files)
	}
}

// TestLiveRedisChild is the program that TestLiveRedisSurvivesAKill kills.
func TestLiveRedisChild(t *testing.T) {
	job := strings.Split(os.Getenv("REDGRES_TEST_CHILD"), "|")
	if len(job) != 4 {
		t.Skip("this is a part of TestLiveRedisSurvivesAKill")
	}
	r := &redisRestorer{cfg: config.Config{RedisAdminURLFile: job[2]}, container: job[1]}
	var err error
	if job[0] == "replace" {
		_, err = r.replace(t.Context(), openDump(t, job[3]), nil, "kept")
	} else {
		_, err = r.exchange(t.Context(), "kept")
	}
	if err != nil {
		t.Fatal(err)
	}
}
