package integration

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/SSujitX/redgres/internal/redisadmin"
	"github.com/redis/go-redis/v9"
)

// The work of a cache, as a program does it: a command, and what Redis answers.
const cacheWork = `set shop:page hello EX 60 => OK
get shop:page => hello
ttl shop:page => 60
strlen shop:page => 5
setex shop:short 60 a => OK
psetex shop:shorter 60000 a => OK
set shop:lock me PX 60000 NX => OK
set shop:lock other PX 60000 NX => nil
setnx shop:lock other => 0
expire shop:page 120 => 1
persist shop:page => 1
ttl shop:page => -1
incr shop:hits => 1
incrby shop:hits 10 => 11
decr shop:hits => 10
decrby shop:hits 4 => 6
append shop:page ! => 6
getrange shop:page 0 3 => hell
getex shop:page EX 60 => hello!
hset shop:user:1 name ann age 30 => 2
hincrby shop:user:1 age 1 => 31
hmget shop:user:1 name age city => [ann 31 <nil>]
hgetall shop:user:1 => map[age:31 name:ann]
hdel shop:user:1 name => 1
mset shop:a 1 shop:b 2 shop:c 3 => OK
mget shop:a shop:none shop:c => [1 <nil> 3]
exists shop:a shop:b shop:none => 2
type shop:user:1 => hash
sadd shop:tags red blue => 2
sismember shop:tags red => 1
zadd shop:top 5 ann 7 bob => 2
zrange shop:top 0 -1 REV => [bob ann]
rpush shop:last a b c => 3
ltrim shop:last 0 1 => OK
lrange shop:last 0 -1 => [a b]
getdel shop:c => 3
del shop:a shop:b => 2
unlink shop:tags shop:top shop:last => 3`

const readWork = `get shop:made => by-another
mget shop:made shop:none => [by-another <nil>]
ttl shop:made => -1
type shop:made => string
strlen shop:made => 10
hgetall shop:made:hash => map[a:1]
hmget shop:made:hash a b => [1 <nil>]
smembers shop:made:set => [x]
lrange shop:made:list 0 -1 => [x y]
zrange shop:made:zset 0 -1 => [x]
exists shop:made shop:none => 1`

const madeForReaders = `set shop:made by-another => OK
hset shop:made:hash a 1 => 1
sadd shop:made:set x => 1
rpush shop:made:list x y => 2
zadd shop:made:zset 1 x => 1`

const listWork = `lpush shop:jobs a b => 2
rpush shop:jobs c => 3
llen shop:jobs => 3
lmove shop:jobs shop:busy LEFT RIGHT => b
rpoplpush shop:jobs shop:busy => c
lrange shop:busy 0 -1 => [c b]
ltrim shop:busy 1 0 => OK
rpop shop:jobs => a`

const streamWork = `xadd shop:events 1-1 kind order => 1-1
xadd shop:events MAXLEN ~ 100 1-2 kind paid => 1-2
xgroup CREATE shop:events workers 0 => OK
xreadgroup GROUP workers one COUNT 1 STREAMS shop:events > => map[shop:events:[[1-1 [kind order]]]]
xack shop:events workers 1-1 => 1
xlen shop:events => 2
xautoclaim shop:events workers two 0 0 => [0-0 [] []]
xdel shop:events 1-1 => 1
xgroup DESTROY shop:events workers => 1
xtrim shop:events MAXLEN 0 => 1`

const sortedWork = `zadd shop:later 10 a 20 b 30 c => 3
zrangebyscore shop:later 0 20 => [a b]
zpopmin shop:later => [a 10]
zincrby shop:later 5 b => 25
zrem shop:later b => 1
zremrangebyscore shop:later 0 100 => 1
zcard shop:later => 0`

// Only the preset for applications has these.
const appWork = `select 1 => OK
select 0 => OK
client setname web => OK
eval return_redis.call('incr',KEYS[1]) 1 shop:script => 1
publish shop:news hello => 0
incrbyfloat shop:price 1.5 => 1.5
getset shop:price 2 => 1.5
rename shop:price shop:cost => OK
hset shop:job:1 state waits => 1
hexpire shop:job:1 60 FIELDS 1 state => [1]
pfadd shop:visitors a b => 1
del shop:script shop:cost shop:job:1 shop:visitors => 4`

// What waits for work, and what then brings it.
var waitsForWork = map[string][][3]string{
	redisadmin.QueueLists: {
		{"blpop shop:jobs shop:mails 5", "rpush shop:mails a", "[shop:mails a]"},
		{"brpop shop:jobs 5", "lpush shop:jobs b", "[shop:jobs b]"},
		{"blmove shop:jobs shop:busy LEFT RIGHT 5", "rpush shop:jobs c", "c"},
		{"brpoplpush shop:jobs shop:busy 5", "rpush shop:jobs d", "d"},
		{"blmpop 5 1 shop:jobs LEFT COUNT 2", "rpush shop:jobs e f", "[shop:jobs [e f]]"},
	},
	redisadmin.QueueStreams: {
		{"xread BLOCK 5000 STREAMS shop:events $", "xadd shop:events 9-1 a b", "map[shop:events:[[9-1 [a b]]]]"},
		{"xreadgroup GROUP waiting one BLOCK 5000 STREAMS shop:events >", "xadd shop:events 9-2 a b", "map[shop:events:[[9-2 [a b]]]]"},
	},
	redisadmin.QueueSortedSets: {
		{"bzpopmin shop:later 5", "zadd shop:later 1 a", "[shop:later a 1]"},
		{"bzpopmax shop:later 5", "zadd shop:later 2 b", "[shop:later b 2]"},
		{"bzmpop 5 1 shop:later MIN", "zadd shop:later 3 c", "[shop:later [[c 3]]]"},
	},
}

// No preset lets a program do these.
const refusedByAll = `flushall
flushdb
keys *
config get maxmemory
acl list
monitor
client list
dbsize
script flush
function list
sort shop:a`

func TestLiveRedisPresetsWork(t *testing.T) {
	const appOnly = "eval return_1 0\nmulti\nselect 0\npublish shop:news x\nsubscribe shop:news\ninfo\nrename shop:a shop:b"
	for _, preset := range []struct {
		name, kind, before, work, refused string
	}{
		{redisadmin.PresetApp, "", "", strings.Join([]string{cacheWork, listWork, streamWork, sortedWork, appWork}, "\n"), ""},
		{redisadmin.PresetCacheReadWrite, "", "", cacheWork, appOnly + "\nblpop shop:jobs 1\nxadd shop:events * a b\nbzpopmin shop:later 1"},
		{redisadmin.PresetReadOnly, "", madeForReaders, readWork,
			appOnly + "\nset shop:made x\ndel shop:made\nunlink shop:made\nexpire shop:made 1\nincr shop:n\nhset shop:made:hash a 2\nsadd shop:made:set y\nlpush shop:made:list z\nlpop shop:made:list\nzadd shop:made:zset 2 y\ngetdel shop:made\ngetex shop:made EX 1\nblpop shop:made:list 1"},
		{redisadmin.PresetQueueWorker, redisadmin.QueueLists, "", listWork, appOnly + "\nset shop:a 1\nget shop:a\ndel shop:jobs\nscan 0\nxadd shop:events * a b\nzadd shop:later 1 a"},
		{redisadmin.PresetQueueWorker, redisadmin.QueueStreams, "", streamWork, appOnly + "\nset shop:a 1\nget shop:a\ndel shop:events\nscan 0\nlpush shop:jobs a\nzadd shop:later 1 a"},
		{redisadmin.PresetQueueWorker, redisadmin.QueueSortedSets, "", sortedWork, appOnly + "\nset shop:a 1\nget shop:a\ndel shop:later\nscan 0\nlpush shop:jobs a\nxadd shop:events * a b"},
	} {
		t.Run(strings.TrimSuffix(preset.name+" "+preset.kind, " "), func(t *testing.T) {
			svc, addr := openLiveRedis(t)
			made := createLiveRedisUser(t, svc, "shop", "shop", preset.name, preset.kind, nil)
			app, admin := liveRedisClient(t, addr, "shop", made.Password), adminOf(t, addr)
			ctx, cancel := context.WithTimeout(context.Background(), 2*behaviorTimeout)
			defer cancel()
			clear := func() {
				_, _ = svc.ClearUserKeys(context.Background(), "shop", "shop:")
				admin.Del(context.Background(), "other:a")
			}
			clear()
			t.Cleanup(clear)
			if err := admin.Set(ctx, "other:a", "canary", 0).Err(); err != nil {
				t.Fatal(err)
			}
			run := func(client redis.Cmdable, lines string) {
				t.Helper()
				for line := range strings.Lines(lines) {
					command, want, _ := strings.Cut(strings.TrimSpace(line), " => ")
					if got := answerOf(ctx, client, command); got != want {
						t.Errorf("%s: %s, and not %s", command, got, want)
					}
				}
			}
			if preset.before != "" {
				run(admin.Conn(), preset.before)
			}
			run(app.Conn(), preset.work)

			var refused []string
			refused = append(strings.Split(refusedByAll, "\n"), "get other:a", "set other:a x", "del other:a", "lpush other:list a", "xadd other:events * a b", "zadd other:later 1 a")
			if preset.refused != "" {
				refused = append(refused, strings.Split(preset.refused, "\n")...)
			}
			for _, command := range refused {
				if got := answerOf(ctx, app, command); !strings.HasPrefix(got, "NOPERM") {
					t.Errorf("%s: %s", command, got)
				}
			}
			if got := admin.Get(ctx, "other:a").Val(); got != "canary" {
				t.Errorf("the key of somebody else is %q now", got)
			}

			if preset.name == redisadmin.PresetCacheReadWrite || preset.name == redisadmin.PresetApp {
				if err := app.Set(ctx, "shop:gone", "x", 80*time.Millisecond).Err(); err != nil {
					t.Error(err)
				}
				time.Sleep(200 * time.Millisecond)
				if err := app.Get(ctx, "shop:gone").Err(); !errors.Is(err, redis.Nil) {
					t.Errorf("a key whose time is over: %v", err)
				}
			}
			if preset.name != redisadmin.PresetQueueWorker {
				scanAllOf(t, ctx, app, admin)
			}
			for _, kind := range []string{redisadmin.QueueLists, redisadmin.QueueStreams, redisadmin.QueueSortedSets} {
				if preset.name != redisadmin.PresetApp && preset.kind != kind {
					continue
				}
				if kind == redisadmin.QueueStreams {
					run(app, "xgroup CREATE shop:events waiting 9-1 MKSTREAM => OK")
				}
				for _, one := range waitsForWork[kind] {
					waitAndBring(t, ctx, app, admin, one[0], one[1], one[2])
				}
				// Nothing comes, and the program goes on when its time is over.
				first, rest, _ := strings.Cut(waitsForWork[kind][0][0], " ")
				short := strings.NewReplacer(" 5000 ", " 100 ", " 5", " 0.1").Replace(" " + rest)
				if got := answerOf(ctx, app, first+short); got != "nil" {
					t.Errorf("%s%s: %s", first, short, got)
				}
			}
		})
	}
}

// answerOf runs one line and writes its answer, or the reason, as text.
func answerOf(ctx context.Context, client redis.Cmdable, line string) string {
	args := words(line)
	for i, arg := range args {
		// The words of a script have underscores between them.
		if text, _ := arg.(string); strings.HasPrefix(text, "return_") {
			args[i] = strings.Replace(text, "_", " ", 1)
		}
	}
	got, err := client.(interface {
		Do(context.Context, ...any) *redis.Cmd
	}).Do(ctx, args...).Result()
	switch {
	case errors.Is(err, redis.Nil):
		return "nil"
	case err != nil:
		return err.Error()
	}
	return fmt.Sprint(got)
}

// scanAllOf finds every key of the program and deletes nothing.
func scanAllOf(t *testing.T, ctx context.Context, app, admin *redis.Client) {
	t.Helper()
	pipe := admin.Pipeline()
	for i := range 300 {
		pipe.Set(ctx, fmt.Sprintf("shop:many:%d", i), i, 0)
	}
	if _, err := pipe.Exec(ctx); err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	keys := app.Scan(ctx, 0, "shop:many:*", 50).Iterator()
	for keys.Next(ctx) {
		seen[keys.Val()] = true
	}
	if keys.Err() != nil || len(seen) != 300 {
		t.Errorf("SCAN found %d of 300, %v", len(seen), keys.Err())
	}
}

// waitAndBring lets one connection wait, and another one of the same user bring the work.
func waitAndBring(t *testing.T, ctx context.Context, app, admin *redis.Client, waits, brings, want string) {
	t.Helper()
	answer := make(chan string, 1)
	go func() { answer <- answerOf(ctx, app, waits) }()
	for range 200 {
		if strings.Contains(admin.Info(ctx, "clients").Val(), "blocked_clients:1") {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if early := len(answer); early > 0 {
		t.Errorf("%s did not wait: %s", waits, <-answer)
		return
	}
	if got := answerOf(ctx, app, brings); slices.ContainsFunc([]string{"NOPERM", "ERR", "WRONG"}, func(no string) bool { return strings.HasPrefix(got, no) }) {
		t.Errorf("%s: %s", brings, got)
	}
	if got := <-answer; got != want {
		t.Errorf("%s: %s, and not %s", waits, got, want)
	}
}
