package backupops

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/SSujitX/redgres/internal/backupwork"
	"github.com/SSujitX/redgres/internal/config"
	"github.com/SSujitX/redgres/internal/redisadmin"
	"github.com/SSujitX/redgres/internal/release"
)

// These tests make containers of their own with redis:8.2.9 and redis:8.8.2, which are
// older than what this release brings, and with the images of this release. They need
// root, /usr/bin/docker and an engine that nobody else needs (docs/TESTING.md).
const (
	redis82 = "redis:8.2.9@sha256:66b7f4c2f3c6ef1b298bbd7b13c806bc6f71e61f1136a4f58710daf2cb053b21"
	redis88 = "redis:8.8.2@sha256:5d8b44c11651c3b5ab51357ecf38104737026837e7b6ce05dc7de326e3358e8a"

	livePassword = "p\"w \\ü 'x"
)

var redis812 = release.RedisImage(release.NewestRedis)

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
	return newLiveRedisWith(t, image, "512mb")
}

// newLiveRedisWith has another limit of memory. volume are the options for its folder.
func newLiveRedisWith(t *testing.T, image, memory string, volume ...string) *liveRedis {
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
		_, _ = docker(context.Background(), nil, "rm", "-f", "-v", name, name+"-restore", name+"-look", name+"-hold")
		_, _ = docker(context.Background(), nil, "volume", "rm", name+"-data", name+"-conf")
	})
	if len(volume) > 0 {
		live.docker(nil, append(append([]string{"volume", "create"}, volume...), name+"-data")...)
		// A folder in memory is empty again as soon as nobody has it.
		live.docker(nil, "run", "-d", "--name="+name+"-hold", "--network=none", "-v", name+"-data:/data", "--entrypoint=sleep", image, "900")
	}
	conf := "bind 0.0.0.0\nport 6379\nprotected-mode yes\nappendonly yes\ndir /data\naclfile /data/users.acl\nmaxmemory " + memory + "\nmaxmemory-policy noeviction\nenable-debug-command local\n"
	live.docker(strings.NewReader(conf), "run", "--rm", "-i", "--network=none", "-v", name+"-data:/data", "-v", name+"-conf:/conf", "--entrypoint=sh", image, "-ec",
		`cat >/conf/redis.conf; echo "$1" >/data/users.acl; chown -R 999:999 /conf /data; chmod 750 /data; chmod 600 /data/users.acl /conf/redis.conf`, "sh",
		fmt.Sprintf("user default on #%x ~* &* +@all", sha256.Sum256([]byte(livePassword))))
	live.docker(nil, "run", "-d", "--name="+name, "--restart=unless-stopped", "--network=none", "-e", "SKIP_FIX_PERMS=1", "-v", name+"-data:/data",
		"-v", name+"-conf:/usr/local/etc/redis:ro", image, "redis-server", "/usr/local/etc/redis/redis.conf")
	if _, err := live.start(t.Context(), nil); err != nil {
		t.Fatal(err)
	}
	return live
}

// setting changes one line of the settings file. Redis reads it at its next start.
func (l *liveRedis) setting(from, to string) {
	l.t.Helper()
	l.docker(nil, "run", "--rm", "--network=none", "-v", l.container+"-conf:/conf", "--entrypoint=sed", redis82, "-i", "s/^"+from+"$/"+to+"/", "/conf/redis.conf")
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
	for _, way := range [][2]string{{redis82, redis82}, {redis82, redis88}, {redis82, redis812}, {redis88, redis812}, {redis812, redis812}} {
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
			if _, err := live.start(ctx, nil); err != nil {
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
	newer := newLiveRedis(t, redis812)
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
		} else if known.code == backupwork.FailedRedisOld && known.detail != release.RedisImageVersion(redis812) {
			t.Errorf("%s: detail %q", what, known.detail)
		}
	}

	dump := openDump(t, path)
	live.setting("maxmemory 512mb", "maxmemory 1mb")
	live.dump = nil
	_, err = live.replace(ctx, dump, nil, "before")
	if known := wantCode(t, err, backupwork.FailedMemory); known.free != 1<<20 || known.need <= known.free {
		t.Errorf("memory: %+v", known)
	}
	live.setting("maxmemory 1mb", "maxmemory 512mb")

	if _, _, err := live.check(ctx, dump); err != nil {
		t.Fatal(err)
	}
	_, err = live.replace(ctx, other("exchanged", changed), nil, "before")
	wantCode(t, err, backupwork.FailedDamaged)
	if got := live.files(); got != "appendonlydir dump.rdb users.acl" {
		t.Errorf("a dump that changed after the check left %s", got)
	}
	live.dump = nil
	_, err = live.replace(ctx, dump, strings.NewReader("no users"), "before")
	wantCode(t, err, backupwork.FailedDamaged)
	live.do("CONFIG SET appendonly no")
	_, err = live.replace(ctx, dump, nil, "before")
	wantCode(t, err, backupwork.FailedUnsupported)
	live.do("CONFIG SET appendonly yes")
	live.setting("appendonly yes", "appendonly no")
	_, err = live.replace(ctx, dump, nil, "before")
	wantCode(t, err, backupwork.FailedUnsupported)
	live.setting("appendonly no", "appendonly yes")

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
	// One with the rules that Redgres gives to an application, as Redis tells them.
	app := strings.Replace(aclLine(t, "app", redisadmin.NamedPresets()[0]), hashB, fmt.Sprintf("#%x", sha256.Sum256([]byte("secret"))), 1)
	source.do("ACL SETUSER shop on >secret ~shop:* resetchannels -@all +GET +SET +XGROUP", "ACL SETUSER root on >secret ~* &* +@all", "ACL SETUSER default >old",
		"ACL SETUSER "+strings.TrimPrefix(app, "user "))
	users := source.do("ACL LIST")
	live := newLiveRedis(t, redis812)
	live.do("ACL SETUSER gone on >secret ~gone:* +get")
	keys, err := live.replace(ctx, source.dumpTo(filepath.Join(t.TempDir(), "redis.rdb")), strings.NewReader(users), "")
	if err != nil || keys != 11 || live.digest() != want {
		t.Fatalf("%d, %v", keys, err)
	}
	if got := live.leftOut; !slices.Equal(got, []backupwork.Left{{Kind: "REDIS USER", Name: "root"}}) {
		t.Errorf("left out: %v", got)
	}
	if got := live.do("ACL USERS"); got != "app\ndefault\nshop" {
		t.Errorf("users: %q", got)
	}
	if got := live.do("ACL LIST"); !strings.Contains(users, app+"\n") || !strings.Contains(got, app+"\n") {
		t.Errorf("the user of an application was\n%s\nand is\n%s", users, got)
	}
	if got := live.do("AUTH app secret", "PUBLISH app:news hello", "SET app:x 1"); got != "OK\n0\nOK" {
		t.Errorf("app: %q", got)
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

// The data of Redis is really lost only when it cannot read its files any more.
func TestLiveRedisTakesADumpWhenItCannotStart(t *testing.T) {
	ctx := t.Context()
	live := newLiveRedis(t, redis82)
	live.fillAll()
	want := live.digest()
	dump := live.dumpTo(filepath.Join(t.TempDir(), "redis.rdb"))
	live.do("SET present 1")
	live.docker(nil, "exec", live.container, "sh", "-c", "printf broken >/data/appendonlydir/"+redisBase)
	live.docker(nil, "restart", live.container)
	broken := func(when string) {
		t.Helper()
		if _, err := live.start(ctx, nil); !errors.Is(err, errUnreadable) {
			t.Fatalf("%s: Redis starts with a broken file: %v", when, err)
		}
	}
	broken("at first")
	if err := live.recover(ctx); err != nil {
		t.Fatalf("nothing was open: %v", err)
	}

	keys, _, err := live.check(ctx, dump)
	if err != nil || keys != 11 {
		t.Fatalf("check: %d, %v", keys, err)
	}
	checked := *live.dump
	live.dump.keys++
	_, err = live.replace(ctx, dump, nil, "before")
	wantCode(t, err, backupwork.FailedRedis)
	if !errors.Is(err, errUnreadable) {
		t.Errorf("it does not say that Redis is still broken: %v", err)
	}
	if err := live.recover(ctx); err != nil {
		t.Fatal(err)
	}
	broken("after a restore that failed")

	live.dump = &checked
	if keys, err := live.replace(ctx, dump, strings.NewReader(shopUser), "before"); err != nil || keys != 11 || live.digest() != want {
		t.Fatalf("replace: %d, %v", keys, err)
	}
	if got := live.do("ACL USERS"); got != "default\nshop" {
		t.Errorf("users: %q", got)
	}
	// What was there is broken as before, and an exchange with it does not stay.
	if _, err := live.exchange(ctx, "before"); !errors.Is(err, errUnreadable) || live.digest() != want {
		t.Errorf("exchange: %v", err)
	}
	if got := live.files(); got != "appendonlydir before users.acl" {
		t.Errorf("files: %s", got)
	}
}

// A Redis that is full refuses writes, and its memory is then a little above the limit.
func TestLiveRedisTakesItsOwnDumpWhenItIsFull(t *testing.T) {
	ctx := t.Context()
	live := newLiveRedisWith(t, redis82, "40mb")
	for i := 0; ; i++ {
		if got := live.do(fmt.Sprintf(`EVAL "for i=1,200 do redis.call('SET','k%d:'..i,string.rep('v',1000)) end return 1" 0`, i)); strings.HasPrefix(got, "OOM ") {
			break
		} else if got != "1" || i == 1000 {
			t.Fatal(got)
		}
	}
	want := live.digest()
	dump := live.dumpTo(filepath.Join(t.TempDir(), "redis.rdb"))
	if head, err := readDumpHead(dump); err != nil || head.used <= 40<<20 {
		t.Fatalf("this Redis was not full: %+v, %v", head, err)
	}
	live.do("FLUSHALL")
	if _, err := live.replace(ctx, dump, nil, ""); err != nil || live.digest() != want {
		t.Errorf("%v", err)
	}
}

// foreignDump is a dump that says it took 1 MB, with the keys and libraries in body.
func foreignDump(t *testing.T, body ...[]byte) *os.File {
	t.Helper()
	raw := slices.Concat([]byte("REDIS0012\xfa\x09redis-ver\x058.2.9\xfa\x08used-mem\x071000000"), slices.Concat(body...), []byte{0xff}, make([]byte, 8))
	path := filepath.Join(t.TempDir(), "foreign.rdb")
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	return openDump(t, path)
}

func dumpedText(text string) []byte {
	return append(binary.BigEndian.AppendUint32([]byte{0x80}, uint32(len(text))), text...)
}

// packedText is size times the letter x, as Redis packs it: about 88 to 1.
func packedText(size int) []byte {
	packed, left := []byte{0, 'x'}, size-1
	for ; left >= 264; left -= 264 {
		packed = append(packed, 0xe0, 255, 0) // 264 bytes again, from one before
	}
	for ; left > 0; left-- {
		packed = append(packed, 0, 'x')
	}
	out := binary.BigEndian.AppendUint32([]byte{0xc3, 0x80}, uint32(len(packed)))
	return append(binary.BigEndian.AppendUint32(append(out, 0x80), uint32(size)), packed...)
}

// What a dump does to Redis is only seen while Redis loads it. Then it goes back.
func TestLiveRedisStopsADumpThatHarmsIt(t *testing.T) {
	ctx := t.Context()
	patience := redisSilence
	t.Cleanup(func() { redisSilence = patience })
	redisSilence = 5 * time.Second
	live := newLiveRedisWith(t, redis82, "64mb")
	live.do("SET present 1")
	before := live.digest()
	var big []byte
	for i := range byte(24) {
		big = slices.Concat(big, []byte{0, 1, 'a' + i}, packedText(64<<20))
	}
	for what, test := range map[string]struct {
		dump *os.File
		keys int64
		code string
	}{
		"a library without an end":   {foreignDump(t, []byte{0xf5}, dumpedText("#!lua name=l\nwhile true do end"), []byte("\x00\x01k\x01v")), 1, backupwork.FailedRedis},
		"1.5 GB that say they are 1": {foreignDump(t, big), 24, backupwork.FailedMemory},
	} {
		if keys, used, err := live.check(ctx, test.dump); err != nil || keys != test.keys || used != 1_000_000 {
			t.Fatalf("%s: check: %d, %d, %v", what, keys, used, err)
		}
		began := time.Now()
		_, err := live.replace(ctx, test.dump, nil, "before")
		took := time.Since(began)
		t.Logf("%s: after %s: %v", what, took.Round(time.Second), err)
		if known := wantCode(t, err, test.code); known.need > 1<<30 {
			t.Errorf("%s: Redis loaded %d MiB before it was stopped", what, known.need>>20)
		}
		if took > 2*time.Minute {
			t.Errorf("%s: Redis was away for %s", what, took)
		}
		if live.digest() != before || live.files() != "appendonlydir users.acl" {
			t.Errorf("%s: what was there is not back: %s", what, live.files())
		}
	}
}

func TestLiveRedisNeedsRoomOnlyForACopy(t *testing.T) {
	ctx := t.Context()
	live := newLiveRedisWith(t, redis82, "64mb", "--opt=type=tmpfs", "--opt=device=tmpfs", "--opt=o=size=300m")
	live.do("SET here restored")
	dump := live.dumpTo(filepath.Join(t.TempDir(), "redis.rdb"))
	live.do("SET here before")
	if _, err := live.replace(ctx, dump, nil, "before"); err != nil {
		t.Fatal(err)
	}
	live.docker(nil, "exec", live.container, "sh", "-c", "head -c 60000000 /dev/zero >/data/other")
	started := live.docker(nil, "inspect", "-f", "{{.State.StartedAt}}", live.container)
	_, err := live.replace(ctx, dump, nil, "again")
	if known := wantCode(t, err, backupwork.FailedNoSpace); known.need < 256<<20 || known.free < 200<<20 || known.free >= known.need {
		t.Errorf("%+v", known)
	}
	if live.docker(nil, "inspect", "-f", "{{.State.StartedAt}}", live.container) != started || live.files() != "appendonlydir before other users.acl" {
		t.Errorf("Redis was stopped or changed: %s", live.files())
	}
	if _, err := live.exchange(ctx, "before"); err != nil || live.do("GET here") != "before" {
		t.Errorf("there is room enough to go back: %v", err)
	}
	live.docker(nil, "exec", live.container, "sh", "-c", "head -c 240000000 /dev/zero >/data/more")
	_, err = live.exchange(ctx, "before")
	wantCode(t, err, backupwork.FailedNoSpace)
}

// The owner can end a restore until Redis is stopped.
func TestLiveRedisStoppedWhileItCopies(t *testing.T) {
	live := newLiveRedis(t, redis82)
	var body []byte
	for i := range byte(64) {
		noise := make([]byte, 1<<20)
		_, _ = rand.Read(noise)
		body = slices.Concat(body, []byte{0, 1, 'A' + i}, dumpedText(string(noise)))
	}
	dump := foreignDump(t, body)
	if _, _, err := live.check(t.Context(), dump); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	go func() {
		for ctx.Err() == nil {
			if _, err := docker(t.Context(), nil, "exec", live.container, "test", "-s", "/data/"+newData+"/"+redisData+"/"+redisBase); err == nil {
				cancel()
			}
		}
	}()
	if _, err := live.replace(ctx, dump, nil, "before"); !errors.Is(err, context.Canceled) {
		t.Errorf("it was not cancelled in time: %v", err)
	}
	if got := live.files(); got != "appendonlydir users.acl" {
		t.Errorf("files: %s", got)
	}
}

// The time of some keys runs out between the backup and the restore.
func TestLiveRedisCountsOnlyKeysThatLive(t *testing.T) {
	ctx := t.Context()
	for _, image := range []string{redis82, redis88, redis812} {
		live := newLiveRedis(t, image)
		live.do("DEBUG SET-ACTIVE-EXPIRE 0", "SET a 1", "SET later 1 EX 86400", "SET gone 1 PX 1", "HSET hash f 1 g 2", "HPEXPIRE hash 1 FIELDS 1 f", "SELECT 3", "SET gone 1 PX 1")
		dump := live.dumpTo(filepath.Join(t.TempDir(), "redis.rdb"))
		if keys, _, err := live.check(ctx, dump); err != nil || keys != 3 {
			t.Errorf("%s: check: %d, %v", image, keys, err)
		}
		if keys, err := live.replace(ctx, dump, nil, ""); err != nil || keys != 3 {
			t.Errorf("%s: replace: %d, %v", image, keys, err)
		}
		if got := live.do("EXISTS a later hash gone", "SELECT 3", "EXISTS gone"); got != "3\nOK\n0" {
			t.Errorf("%s: %q", image, got)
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

// newComposedRedis starts an empty Redis from a compose file, with one user.
func newComposedRedis(t *testing.T, image string) *liveRedis {
	t.Helper()
	live := newLiveRedis(t, image)
	live.do("ACL SETUSER shop on >secret ~shop:* +get +set", "ACL SAVE")
	oldCompose, oldSettings := redisComposeFile, redisSettings
	t.Cleanup(func() { redisComposeFile, redisSettings = oldCompose, oldSettings })
	useRedisFiles(t.TempDir())
	_, series, err := live.running(t.Context())
	if err := errors.Join(err, os.WriteFile(redisComposeFile, []byte(live.compose(image)), 0o644), os.WriteFile(redisSettings, []byte(live.console(series)), 0o660)); err != nil {
		t.Fatal(err)
	}
	live.docker(nil, "rm", "-f", live.container)
	live.docker(nil, "compose", "-f", redisComposeFile, "up", "-d", "redis")
	if _, err := live.start(t.Context(), nil); err != nil {
		t.Fatal(err)
	}
	return live
}

// useRedisFiles has this process work on the Redis whose files are in dir.
func useRedisFiles(dir string) {
	redisComposeFile, redisSettings = filepath.Join(dir, "redis-compose.yml"), filepath.Join(dir, "redgres.env")
}

// console is what the settings of the console say about Redis.
func (l *liveRedis) console(series string) string {
	return "REDGRES_REDIS_ADMIN_URL_FILE=" + l.cfg.RedisAdminURLFile + "\nREDGRES_REDIS_EXPECTED_SERIES=" + series + "\n"
}

// compose has a name, because docker takes that of the folder otherwise, and two tests at
// the same time would have the same one.
func (l *liveRedis) compose(image string) string {
	return "name: " + l.container + "\nservices:\n  redis:\n    image: " + image + "\n    container_name: " + l.container + "\n    restart: unless-stopped\n    network_mode: none\n    environment:\n      SKIP_FIX_PERMS: \"1\"\n" +
		"    command: [\"redis-server\", \"" + redisConf + "\"]\n    volumes:\n      - " + l.container + "-data:/data\n      - " + l.container + "-conf:/usr/local/etc/redis:ro\n" +
		"volumes:\n  " + l.container + "-data:\n    external: true\n  " + l.container + "-conf:\n    external: true\n"
}

// is checks that image runs under its name, that both files say so, and that the user
// is there.
func (l *liveRedis) is(when, image, series string) {
	l.t.Helper()
	compose, err1 := os.ReadFile(redisComposeFile)
	settings, err2 := os.ReadFile(redisSettings)
	version, got, err3 := l.running(l.t.Context())
	if err := errors.Join(err1, err2, err3); err != nil || version != release.RedisImageVersion(image) || got != series || string(compose) != l.compose(image) || string(settings) != l.console(series) {
		l.t.Fatalf("%s: version %s, %v\n%s%s", when, version, err, settings, compose)
	}
	if got := l.do("AUTH shop secret"); got != "OK" {
		l.t.Errorf("%s: shop: %s", when, got)
	}
	if got := l.docker(nil, "ps", "--all", "--filter=name="+l.container, "--format={{.Names}}"); got != l.container+"\n" {
		l.t.Errorf("%s: containers: %q", when, got)
	}
}

// A restore of everything on a new server, from a backup that a newer Redis made.
func TestLiveRedisChangesItsSeries(t *testing.T) {
	for _, way := range [][3]string{{redis88, redis82, "8.2"}, {redis812, redis82, "8.2"}, {redis812, redis88, "8.8"}} {
		t.Run(way[0]+" to "+way[1], func(t *testing.T) {
			ctx := t.Context()
			source := newLiveRedis(t, way[0])
			source.fillAll()
			want := source.digest()
			dump := source.dumpTo(filepath.Join(t.TempDir(), "redis.rdb"))

			live := newComposedRedis(t, way[1])
			_, _, err := live.check(ctx, dump)
			wantCode(t, err, backupwork.FailedRedisOld)

			live.do("SELECT 7", "SET present 1")
			wantCode(t, live.changeSeries(ctx), backupwork.FailedNotAllowed)
			live.do("FLUSHALL")
			// An image that has another version than its name says does not stay.
			live.docker(nil, "tag", redis82, "redis:8.12.99999")
			t.Cleanup(func() {
				imageOf = release.RedisImage
				_, _ = docker(context.Background(), nil, "rmi", "redis:8.12.99999")
			})
			imageOf = func(string) string { return "redis:8.12.99999" }
			wantCode(t, live.changeSeries(ctx), backupwork.FailedRedis)
			live.is("after another image", way[1], way[2])

			imageOf = release.RedisImage
			for range 2 {
				if err := live.changeSeries(ctx); err != nil {
					t.Fatal(err)
				}
				live.is("after the change", redis812, release.NewestRedis)
			}
			if keys, err := live.replace(ctx, dump, nil, ""); err != nil || keys != 11 || live.digest() != want {
				t.Fatalf("%d, %v", keys, err)
			}
		})
	}
}

// killer takes the place of docker and notes each call. At one of them it kills the
// program that made it: before that call, or during it, a moment after its start.
const killer = `#!/bin/bash
real=/usr/bin/docker.real dir=/run/redgres-kill
[[ -f $dir/at ]] || exec $real "$@"
echo "$1" >>$dir/calls
read -r at mode <$dir/at
(($(wc -l <$dir/calls) == at)) || exec $real "$@"
rm $dir/at
if [[ $mode == before ]]; then
  kill -9 $PPID
else
  setsid $real "$@" <&0 &
  if [[ $mode == later ]]; then sleep 0.$((5 + RANDOM % 5)); else sleep 0.$((RANDOM % 4))5; fi
  kill -9 $PPID; kill -9 -- -$!
fi
`

// killable puts the killer in the place of docker for one test.
func killable(t *testing.T) {
	t.Helper()
	if err := errors.Join(os.Rename("/usr/bin/docker", "/usr/bin/docker.real"), os.WriteFile("/usr/bin/docker", []byte(killer), 0o755), os.MkdirAll("/run/redgres-kill", 0o755)); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Rename("/usr/bin/docker.real", "/usr/bin/docker") })
}

// killAt runs a job in a program of its own that is killed at one call of docker. It
// returns the calls it made, and whether it came to its end before that.
func killAt(t *testing.T, at int, mode string, job ...string) (calls []string, ended bool) {
	t.Helper()
	if err := errors.Join(os.WriteFile("/run/redgres-kill/calls", nil, 0o644), os.WriteFile("/run/redgres-kill/at", fmt.Appendf(nil, "%d %s\n", at, mode), 0o644)); err != nil {
		t.Fatal(err)
	}
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	child := exec.Command(executable, "-test.run=^TestLiveRedisChild$", "-test.v")
	child.Env = append(os.Environ(), "REDGRES_TEST_CHILD="+strings.Join(job, "|"))
	out, err := child.CombinedOutput()
	if err != nil && !strings.Contains(err.Error(), "killed") {
		t.Fatalf("%s, %s call %d: %v\n%s", job[0], mode, at, err, out)
	}
	_ = os.Remove("/run/redgres-kill/at")
	raw, _ := os.ReadFile("/run/redgres-kill/calls")
	return strings.Fields(string(raw)), err == nil
}

func TestLiveRedisSurvivesAKill(t *testing.T) {
	ctx := t.Context()
	live := newLiveRedis(t, redis82)
	live.fillAll()
	path := filepath.Join(t.TempDir(), "redis.rdb")
	live.dumpTo(path)
	restored := live.digest()
	live.do("SET present 1")
	before := live.digest()
	killable(t)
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
			went, ended := 0, false
			for at := 1; !ended; at++ {
				var calls []string
				calls, ended = killAt(t, at, mode, action, live.container, live.cfg.RedisAdminURLFile, path)
				if ended {
					if at < 15 {
						t.Fatalf("%s ended after %d calls", action, at-1)
					}
					t.Logf("%s, %s: %d places, at %d of them it was done", action, mode, at-1, went)
				}
				where := fmt.Sprintf("%s, %s call %d (%s)", action, mode, at, calls[len(calls)-1])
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
			}
		}
	}
}

// Nothing knows Redis under another name than its own, so the change has to come to its
// end under that name wherever it was cut off.
func TestLiveRedisSurvivesAKillInAnotherSeries(t *testing.T) {
	ctx := t.Context()
	live := newComposedRedis(t, redis82)
	killable(t)
	job := []string{"series", live.container, live.cfg.RedisAdminURLFile, filepath.Dir(redisComposeFile)}
	calls, ended := killAt(t, 0, "never", job...)
	first := slices.Index(calls, "compose") - 4 // it asks, stops, removes and looks before
	if !ended || first < 10 {
		t.Fatalf("the calls were %v", calls)
	}
	live.is("without a kill", redis812, release.NewestRedis)
	for at := first; at <= len(calls); at++ {
		for _, mode := range []string{"before", "during", "later"} {
			if err := live.runSeries(ctx, []byte(live.compose(redis82)), redis82, "8.2"); err != nil {
				t.Fatal(err)
			}
			if _, ended := killAt(t, at, mode, job...); ended && at < len(calls)-2 {
				t.Fatalf("it ended before call %d of %d", at, len(calls))
			}
			where := fmt.Sprintf("%s call %d (%s)", mode, at, calls[at-1])
			if err := live.changeSeries(ctx); err != nil {
				t.Fatalf("%s: %v", where, err)
			}
			live.is(where, redis812, release.NewestRedis)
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

// TestLiveRedisChild is the program that the tests with a kill run.
func TestLiveRedisChild(t *testing.T) {
	job := strings.Split(os.Getenv("REDGRES_TEST_CHILD"), "|")
	if len(job) != 4 {
		t.Skip("this is a part of the tests with a kill")
	}
	r := &redisRestorer{cfg: config.Config{RedisAdminURLFile: job[2]}, container: job[1]}
	var err error
	switch job[0] {
	case "replace":
		_, err = r.replace(t.Context(), openDump(t, job[3]), nil, "kept")
	case "exchange":
		_, err = r.exchange(t.Context(), "kept")
	case "series":
		useRedisFiles(job[3])
		err = r.changeSeries(t.Context())
	case "patch":
		useRedisFiles(job[3])
		err = (&liveRedis{r, t}).patches().Replace(t.Context())
	case "back":
		useRedisFiles(job[3])
		imageOf = func(string) string { return patchBroken }
		if err = (&liveRedis{r, t}).patches().Replace(t.Context()); err != nil && strings.Contains(err.Error(), "so 8.2.9 runs again") {
			err = nil
		}
	}
	if err != nil {
		t.Fatal(err)
	}
}
