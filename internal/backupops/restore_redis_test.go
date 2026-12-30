package backupops

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/SSujitX/redgres/internal/backupwork"
	"github.com/SSujitX/redgres/internal/redisadmin"
	"github.com/SSujitX/redgres/internal/release"
)

func TestReadDumpHead(t *testing.T) {
	const good = "REDIS0012\xfa\x09redis-ver\x058.2.9\xfa\x0aredis-bits\xc0\x40\xfa\x05ctime\xc2\x01\x02\x03\x04\xfa\x08used-mem\xc2\xf0\x1c\x1b\x00\xfa\x08aof-base\xc0\x00"
	head, err := readDumpHead(strings.NewReader(good + "\xfe\x00"))
	if err != nil || head != (dumpHead{version: 12, redis: "8.2.9", used: 1776880}) {
		t.Fatalf("%+v, %v", head, err)
	}
	// 14 bits of length, and a number as text, as Redis writes one above 2 GiB.
	long := "REDIS0014\xfa\x41\x04" + strings.Repeat("x", 260) + "\x01y\xfa\x08used-mem\x0b17179869184\xff"
	if head, err := readDumpHead(strings.NewReader(long)); err != nil || head.used != 16<<30 || head.version != 14 {
		t.Errorf("%+v, %v", head, err)
	}
	for what, dump := range map[string]string{
		"nothing":            "",
		"a text":             "hello world, this is no dump",
		"no number":          "REDISabcd\xff",
		"form 0":             "REDIS0000\xfa\x08used-mem\xc0\x01\xff",
		"a cut":              good[:60],
		"a head without end": good,
		"no memory":          "REDIS0012\xfa\x09redis-ver\x058.2.9\xff",
		"negative memory":    "REDIS0012\xfa\x08used-mem\xc0\xff\xff",
		"memory in words":    "REDIS0012\xfa\x08used-mem\x03lot\xff",
		"a field of 4 GiB":   "REDIS0012\xfa\x80\xff\xff\xff\xffused-mem",
		"fields without end": "REDIS0012" + strings.Repeat("\xfa\x01a\x01b", 5000),
	} {
		if head, err := readDumpHead(strings.NewReader(dump)); !errors.Is(err, errDump) {
			t.Errorf("%s: %+v, %v", what, head, err)
		}
	}
}

const (
	hashA = "#aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	hashB = "#bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
)

func TestOnlyUsersOfProjectsComeBack(t *testing.T) {
	const here = "user default on sanitize-payload " + hashA + " ~* &* +@all\nuser present on sanitize-payload " + hashA + " ~here:* resetchannels -@all +get"
	const shop = "user shop on sanitize-payload " + hashB + " ~shop:* resetchannels -@all +get +set +xgroup"
	from := func(lines ...string) (string, []string, []string, error) {
		file, names, left, err := userFile(here, strings.NewReader(strings.Join(lines, "\n")+"\n"))
		var out []string
		for _, user := range left {
			out = append(out, user.Name)
		}
		return file, names, out, err
	}
	file, names, left, err := from("user default on nopass ~* &* +@all", shop, "", "user old off "+hashB+" ~old:* resetchannels -@all +ping")
	want := "user default on sanitize-payload " + hashA + " ~* &* +@all\n" + shop + "\nuser old off sanitize-payload " + hashB + " ~old:* resetchannels -@all +ping\n"
	if err != nil || file != want || !slices.Equal(names, []string{"default", "shop", "old"}) || len(left) > 0 {
		t.Fatalf("%v, %v, %v\n%s", names, left, err, file)
	}
	for what, line := range map[string]string{
		"all commands":          "user evil on " + hashB + " ~shop:* resetchannels +@all",
		"a category":            "user evil on " + hashB + " ~shop:* resetchannels -@all +@read",
		"a command of root":     "user evil on " + hashB + " ~shop:* resetchannels -@all +get +config",
		"a part of a command":   "user evil on " + hashB + " ~shop:* resetchannels -@all +config|get",
		"a command taken away":  "user evil on " + hashB + " ~shop:* resetchannels -@all +get -set",
		"commands before -@all": "user evil on " + hashB + " ~shop:* resetchannels +get -@all",
		"no command":            "user evil on " + hashB + " ~shop:* resetchannels -@all",
		"all keys":              "user evil on " + hashB + " ~* resetchannels -@all +get",
		"keys of two prefixes":  "user evil on " + hashB + " ~shop:* ~other:* resetchannels -@all +get",
		"a wild pattern":        "user evil on " + hashB + " ~s*p:* resetchannels -@all +get",
		"no keys":               "user evil on " + hashB + " resetchannels -@all +get",
		"keys to read":          "user evil on " + hashB + " %R~shop:* resetchannels -@all +get",
		"channels of others":    "user evil on " + hashB + " ~shop:* resetchannels &shop:* &other:* -@all +get",
		"all channels":          "user evil on " + hashB + " ~shop:* resetchannels &* -@all +get",
		"a longer prefix":       "user evil on " + hashB + " ~shop:* resetchannels &shopping:* -@all +get",
		"no password":           "user evil on ~shop:* resetchannels -@all +get",
		"any password":          "user evil on nopass ~shop:* resetchannels -@all +get",
		"two passwords":         "user evil on " + hashA + " " + hashB + " ~shop:* resetchannels -@all +get",
		"a password in clear":   "user evil on >secret ~shop:* resetchannels -@all +get",
		"a second rule":         "user evil on " + hashB + " ~shop:* resetchannels -@all +get (~* +@all)",
		"on and off":            "user evil on off " + hashB + " ~shop:* resetchannels -@all +get",
		"neither on nor off":    "user evil " + hashB + " ~shop:* resetchannels -@all +get",
	} {
		file, names, left, err := from(shop, line)
		if err != nil || !slices.Equal(left, []string{"evil"}) || strings.Contains(file, "evil") || !slices.Equal(names, []string{"default", "shop"}) {
			t.Errorf("%s: %v, %v, %v", what, names, left, err)
		}
	}
	rest := strings.TrimPrefix(shop, "user shop")
	for _, name := range []string{"admin", "redact_admin", "Shop", "DEFAULT", "a", "x\x1by", strings.Repeat("a", 200)} {
		file, _, left, err := from("user " + name + rest)
		if err != nil || len(left) != 1 || len(left[0]) > 100 || strings.Count(file, "\n") != 1 {
			t.Errorf("the name %q: %v, %v", name, left, err)
		}
	}
	for what, text := range map[string]string{"another text": "hello", "a user without a name": "user", "one user twice": shop + "\n" + shop} {
		var known *restoreError
		if _, _, _, err := from(text); !errors.As(err, &known) || known.code != backupwork.FailedDamaged {
			t.Errorf("%s: %v", what, err)
		}
	}
	if _, _, _, err := userFile("", strings.NewReader(shop)); err == nil {
		t.Error("a file without default was made")
	}
}

// aclLine is the line of ACL LIST for a user that Redgres makes. Redis writes the commands in
// lower case.
func aclLine(t *testing.T, name string, preset redisadmin.NamedPreset) string {
	t.Helper()
	client := &redisadmin.MemoryClient{}
	if _, err := redisadmin.NewService(client).CreateUser(t.Context(), name, name, preset.Preset, preset.QueueKind, nil); err != nil {
		t.Fatal(err)
	}
	rules := client.ACLSetUserCalls[0].Rules // reset on >password ~prefix:* …
	return "user " + name + " on sanitize-payload " + hashB + " " + strings.ToLower(strings.Join(rules[3:], " "))
}

func TestEveryPresetComesBack(t *testing.T) {
	for _, preset := range redisadmin.NamedPresets() {
		line := aclLine(t, "shop_1", preset)
		if got, ok := projectUser("shop_1", strings.Fields(line)[2:]); !ok || got != line {
			t.Errorf("%s %s: %v %s", preset.Preset, preset.QueueKind, ok, got)
		}
		// OPERATIONS.md names a pattern of Bull 4 that an owner can add.
		line = strings.Replace(line, " -@all", " &shop_1:bull:mails:active* -@all", 1)
		if got, ok := projectUser("shop_1", strings.Fields(line)[2:]); !ok || got != line {
			t.Errorf("%s %s with a pattern more: %v %s", preset.Preset, preset.QueueKind, ok, got)
		}
	}
}

// As many as Redgres promises to manage (NFR-003), and more of them than one answer of the
// console may have.
func TestAllUsersComeBack(t *testing.T) {
	model := aclLine(t, "shop-0000", redisadmin.NamedPresets()[0])
	var list strings.Builder
	for i := range 10_000 {
		list.WriteString(strings.ReplaceAll(model, "shop-0000", fmt.Sprintf("shop-%04d", i)) + "\n")
	}
	file, names, left, err := userFile("user default on "+hashA+" ~* &* +@all", strings.NewReader(list.String()))
	if err != nil || len(names) != 10_001 || len(left) != 0 || !strings.HasSuffix(file, list.String()) {
		t.Errorf("%d users of %d bytes, %d left out, %v", len(names), list.Len(), len(left), err)
	}
}

func TestQuoteRedis(t *testing.T) {
	if got := quoteRedis("a \"b\\c\n\xc3\xbc"); got != `"a \x22b\x5cc\x0a\xc3\xbc"` {
		t.Error(got)
	}
}

func TestNamesOfKeptData(t *testing.T) {
	for name, want := range map[string]bool{"before_20261225": true, "0123456789abcdef0123456789abcdef": true, "": false, "appendonlydir": false,
		"restore.new": false, "swap.x": false, "users.acl": false, "../x": false, "-rf": false, "a b": false, "$(id)": false, strings.Repeat("a", 65): false} {
		if validKeep(name) != want {
			t.Errorf("%q: %v", name, !want)
		}
	}
}

func TestEverySeriesOfRedisIsKnown(t *testing.T) {
	for series, form := range dumpVersions {
		image := imageOf(series)
		if !release.SupportedRedisSeries(series) || !redisImage.MatchString(image) || !redisImageLine.MatchString("services:\n    image: "+image+"\n") {
			t.Errorf("%s has %q", series, image)
		}
		if form > dumpVersions[release.NewestRedis] {
			t.Errorf("the newest series does not read what %s writes", series)
		}
	}
	for _, series := range []string{"8.2", "8.8", "8.12"} {
		if release.SupportedRedisSeries(series) != (dumpVersions[series] > 0) {
			t.Errorf("nobody knows what %s reads", series)
		}
	}
	for _, image := range []string{"redis:8.12", "redis:8", "redis:latest", "redis:8.12.2-alpine", "myredis:8.12.2", "redis:8.12.2@sha256:12", "redis:8.12.2\n"} {
		if redisImage.MatchString(image) {
			t.Errorf("%q is taken", image)
		}
	}
}

func TestTheNewestRedisHelpsWithADump(t *testing.T) {
	for _, test := range []struct {
		series string
		form   int
		helps  bool
	}{
		{"8.2", 12, false}, {"8.2", 14, true}, {"8.2", 15, true}, {"8.2", 17, true}, {"8.2", 18, false},
		{"8.8", 14, false}, {"8.8", 15, true}, {"8.8", 17, true}, {"8.8", 18, false},
		{"8.12", 17, false}, {"8.12", 18, false}, {"8.1", 14, false}, {"", 14, false},
	} {
		if newestHelps(test.series, test.form) != test.helps {
			t.Errorf("Redis %s and form %d: %v", test.series, test.form, !test.helps)
		}
	}
}

func TestEveryPostgreSQLHasASafeVersion(t *testing.T) {
	for _, major := range release.PostgreSQLMajors {
		if safe := backupwork.SafePostgres[major]; safe/10000 != major {
			t.Errorf("PostgreSQL %d: %d", major, safe)
		}
	}
}

func TestRedisSettingsAreThoseOfTheInstaller(t *testing.T) {
	const file = "bind 0.0.0.0\nport 6379\nprotected-mode yes\nappendonly yes\ndir /data\naclfile /data/users.acl\nmaxmemory 512mb\nmaxmemory-policy noeviction\n"
	for what, test := range map[string]struct {
		file  string
		right bool
	}{
		"as installed":         {file, true},
		"written another way":  {strings.ToUpper("appendonly") + "\t\"yes\"\r\n" + strings.Replace(file, "appendonly yes", "# appendonly no", 1), true},
		"off":                  {strings.Replace(file, "appendonly yes", "appendonly no", 1), false},
		"off in a later line":  {file + "appendonly no\n", false},
		"nothing about it":     {strings.Replace(file, "appendonly yes\n", "", 1), false},
		"another folder":       {file + "appenddirname other\n", false},
		"no file for users":    {strings.Replace(file, "aclfile /data/users.acl\n", "", 1), false},
		"two values in a line": {strings.Replace(file, "appendonly yes", "appendonly yes no", 1), false},
	} {
		var known *restoreError
		if err := asInstalled(redisSettingsIn(test.file)); (err == nil) != test.right || err != nil && (!errors.As(err, &known) || known.code != backupwork.FailedUnsupported) {
			t.Errorf("%s: %v", what, err)
		}
	}
	if got := redisSettingsIn(file)["maxmemory"]; got != "512mb" {
		t.Error(got)
	}
	if got := redisSettingsIn("dir /data")["maxmemory"]; got != "0" {
		t.Error(got)
	}
}

func TestRedisBytes(t *testing.T) {
	for text, want := range map[string]int64{"0": 0, "123": 123, "5b": 5, "1k": 1000, "1kb": 1024, "2M": 2_000_000, "512mb": 512 << 20, "1G": 1_000_000_000, "3GB": 3 << 30, "9223372036854775807": 1<<63 - 1} {
		if got, ok := redisBytes(text); !ok || got != want {
			t.Errorf("%s: %d, %v", text, got, ok)
		}
	}
	for _, text := range []string{"", "mb", "-1", "10%", "1tb", "1mbk", "1.5gb", "9223372036854775807kb", "1 mb", "\u0130mb"} {
		if got, ok := redisBytes(text); ok {
			t.Errorf("%q became %d", text, got)
		}
	}
}

func TestAFullRedisFitsWhereItWas(t *testing.T) {
	for _, test := range []struct {
		used, limit int64
		fits        bool
	}{{0, 1000, true}, {1000, 1000, true}, {1100, 1000, true}, {1101, 1000, false}, {1 << 62, 1000, false}, {1 << 62, 0, true}} {
		err := fitsMemory(test.used, test.limit)
		var known *restoreError
		if (err == nil) != test.fits || err != nil && (!errors.As(err, &known) || known.code != backupwork.FailedMemory || known.need != test.used || known.free != test.limit) {
			t.Errorf("%d of %d: %v", test.used, test.limit, err)
		}
	}
	if err := holds(map[string]string{"used_memory": "5"}); err == nil {
		t.Error("nothing is known about the limit")
	}
}

func TestAFailedDownloadIsNoFaultOfRedis(t *testing.T) {
	image := release.RedisImage(release.NewestRedis)
	for _, want := range []restoreError{
		{code: backupwork.FailedRedis, detail: "download", err: errSlowPull},
		{code: backupwork.FailedNoSpace, err: fmt.Errorf("docker: %w", syscall.ENOSPC)},
	} {
		why := reasonOf(notLoaded(image, want.err))
		if why.code != want.code || why.detail != want.detail || !errors.Is(why, want.err) || !strings.Contains(why.Error(), "download Redis "+release.RedisImageVersion(image)) {
			t.Errorf("%+v, want %+v", why, want)
		}
	}
}

func TestADownloadIsTriedThreeTimes(t *testing.T) {
	hiccup, full := errors.New("error from registry: unknown error"), errors.New("write /var/lib/x: No space left on device")
	busy := errors.New("error from registry: You have reached your unauthenticated pull rate limit. https://www.docker.com/increase-rate-limit")
	for name, c := range map[string]struct {
		says  []error // of each try; the last one counts for all that follow
		tries int
		want  error
	}{
		"at once":             {[]error{nil}, 1, nil},
		"the third works":     {[]error{hiccup, hiccup, nil}, 3, nil},
		"none works":          {[]error{hiccup}, 3, hiccup},
		"too many, Docker 29": {[]error{busy}, 1, busy},
		"the disk is full":    {[]error{full}, 1, full},
		"full after a fault":  {[]error{hiccup, full}, 2, full},
	} {
		tries := 0
		err := threeTries(t.Context(), time.Microsecond, func() error {
			tries++
			return c.says[min(tries, len(c.says))-1]
		})
		if err != c.want || tries != c.tries {
			t.Errorf("%s: %v after %d tries", name, err, tries)
		}
	}
	// When the time is over in the middle of a try, the fault before it says more.
	slow := errors.New("too slow")
	for name, c := range map[string]struct{ during, want error }{
		"in the first try":  {nil, slow},
		"in the second try": {hiccup, hiccup},
	} {
		ctx, cancel := context.WithCancelCause(t.Context())
		tries := 0
		err := threeTries(ctx, time.Microsecond, func() error {
			if tries++; tries == 1 && c.during != nil {
				return c.during
			}
			cancel(slow)
			return ctx.Err()
		})
		if err != c.want {
			t.Errorf("%s: %v after %d tries", name, err, tries)
		}
	}
	// Somebody who stops it does not wait for the break.
	ctx, cancel := context.WithCancel(t.Context())
	tries, began := 0, time.Now()
	stop := time.AfterFunc(20*time.Millisecond, cancel)
	defer stop.Stop()
	if err := threeTries(ctx, time.Hour, func() error { tries++; return hiccup }); err != hiccup || tries != 1 || time.Since(began) > time.Minute {
		t.Errorf("stopped: %v after %d tries", err, tries)
	}
}
