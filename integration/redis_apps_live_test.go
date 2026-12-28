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

// What the libraries send, seen with MONITOR while they worked: BullMQ 5, Bull 4, Socket.IO with
// its three adapters, Celery 5, RQ 2, django-redis, channels_redis, dramatiq, Laravel with Horizon.
// "shop:" stands for the prefix that the library was given. A script is judged by its calls, which
// stand here as calls of their own.
var libraryCalls = map[string]string{
	"every client": "hello 3\nclient setinfo LIB-NAME x\nclient setname web\nclient getname\nclient id\nclient info\nping\necho hi\nselect 0\nselect 1\ninfo\ninfo memory\nquit",
	"BullMQ, prefix": `evalsha abc 3 shop:bull:mails:wait shop:bull:mails:active shop:bull:mails:events x
eval return_1 1 shop:bull:mails:id
bzpopmin shop:bull:mails:marker 5
hgetall shop:bull:mails:1
hmget shop:bull:mails:1 a b
hmset shop:bull:mails:1 a b
hset shop:bull:mails:meta a b
xread BLOCK 100 STREAMS shop:bull:mails:events $
xadd shop:bull:mails:events MAXLEN ~ 100 * a b
xtrim shop:bull:mails:events MAXLEN ~ 100
multi
exec
rpoplpush shop:bull:mails:wait shop:bull:mails:active
lrem shop:bull:mails:active 1 1
zrangebyscore shop:bull:mails:delayed 0 1 LIMIT 0 10
zrevrangebyscore shop:bull:mails:prioritized 1 0
zpopmin shop:bull:mails:prioritized
smembers shop:bull:mails:stalled
srem shop:bull:mails:stalled 1
hexists shop:bull:mails:1 a
hincrby shop:bull:mails:1 a 1
pexpire shop:bull:mails:1:lock 1
llen shop:bull:mails:wait
incr shop:bull:mails:id
del shop:bull:mails:1`,
	"Bull 4, prefix": `brpoplpush shop:bull:mails:wait shop:bull:mails:active 5
subscribe shop:bull:mails:delayed
publish shop:bull:mails:delayed 1`,
	"Celery, global_keyprefix": `brpop shop:celery shop:celery3 1
lpush shop:celery x
hset shop:unacked a b
zadd shop:unacked_index 1 a
zrevrangebyscore shop:unacked_index 1 0 WITHSCORES
zrem shop:unacked_index a
hget shop:unacked a
hdel shop:unacked a
sadd shop:_kombu.binding.celery x
smembers shop:_kombu.binding.celery
set shop:unacked_mutex x EX 300 NX
setex shop:celery-task-meta-1 60 x
mget shop:celery-task-meta-1 shop:celery-task-meta-2
subscribe shop:celery-task-meta-1
publish shop:celery-task-meta-1 x
psubscribe shop:/0.celery.pidbox
psubscribe shop:/0.celeryev/*
psubscribe shop:/0.celeryev/worker.*
publish shop:/0.celeryev/worker.heartbeat x
unsubscribe shop:celery-task-meta-1
punsubscribe shop:/0.celery.pidbox
watch shop:a
unwatch
time
script load return_1
script exists abc`,
	"Sidekiq and RQ, whose names begin the same": `brpop shop:queue:default 2
lmove shop:queue:default shop:intermediate RIGHT LEFT
blmove shop:queue:default shop:intermediate RIGHT LEFT 2
hincrbyfloat shop:worker:1 seconds 0.5
zremrangebyscore shop:finished 0 1
persist shop:job:1
hsetnx shop:job:1 a b
rpush shop:queue:default 1
lpos shop:queue:default 1`,
	"Socket.IO, key": `psubscribe shop:socket.io#/#*
subscribe shop:socket.io-request#/# shop:socket.io-response#/#
publish shop:socket.io#/#room# x
pubsub numsub shop:socket.io-request#/#
ssubscribe shop:socket.io#/#
ssubscribe shop:socket.io#/admin#
spublish shop:socket.io#/admin# x
spublish shop:socket.io#/# x
sunsubscribe shop:socket.io#/#
pubsub shardnumsub shop:socket.io#/#`,
	"django-redis, KEY_PREFIX": `scan 0 MATCH shop:1:* COUNT 10
set shop:1:a b EX 60
incrby shop:1:n 1
expire shop:1:a 1
pttl shop:1:a
touch shop:1:a
sscan shop:1:tags 0`,
	"channels_redis and dramatiq, prefix and namespace": `bzpopmin shop:asgi:specific.x 5
zadd shop:asgi:group:chat 1 a
zrange shop:asgi:group:chat 0 -1
zpopmin shop:asgi:x$inflight
zcount shop:dramatiq:acks 0 1
hlen shop:dramatiq:default.msgs`,
	"Laravel with Horizon, REDIS_PREFIX": `setnx shop:laravel-cache-lock 1
set shop:laravel-cache-lock a EX 10 NX
zadd shop:laravel-cache-tag:people:entries 1 a
zscan shop:laravel-cache-tag:people:entries 0
zremrangebyscore shop:laravel-cache-tag:people:entries 0 1
zremrangebyrank shop:horizon:recent_jobs 0 1
hmset shop:horizon:1 a b
expireat shop:horizon:1 1999999999
lrange shop:queues:default 0 -1
ltrim shop:horizon:metrics 0 1
incrby shop:laravel-cache-hits 1
decrby shop:laravel-cache-hits 1`,
	"the object cache of WordPress, WP_REDIS_PREFIX": "mget shop:wp:options:alloptions shop:wp:posts:1\nsetex shop:wp:options:a 60 b\nunlink shop:wp:options:a\ninfo server",
}

// ADR-029 gives the reason for each.
const refusedCalls = `flushall
flushdb
keys shop:*
randomkey
dbsize
config get dir
config set dir /tmp
acl whoami
acl list
acl setuser shop on
debug sleep 0
module list
shutdown nosave
replicaof no one
slaveof no one
monitor
client list
client kill user default
client pause 10
client unblock 1
client no-evict on
client tracking on
swapdb 0 1
move shop:a 1
migrate 127.0.0.1 1 shop:a 0 10
dump shop:a
restore shop:a 0 x
sort shop:a
sort_ro shop:a
object encoding shop:a
function list
function load x
function flush
fcall x 0
script flush
script kill
script debug no
pubsub channels
pubsub shardchannels
command count
slowlog get
latency latest
memory usage shop:a
save
bgsave
bgrewriteaof
lastsave
role
wait 0 0`

// What the articles of the console say does not work: Redis compares a pattern letter by letter
// with the rules, and Action Cable of Rails has a channel without a prefix.
const refusedPatterns = `psubscribe shop:socket.io#/admin#*
psubscribe shop:bull:mails:active*
psubscribe shop:bull:mails:waiting*
subscribe _action_cable_internal`

// Names that are not below the prefix.
const foreignCalls = `get other:a
set shopping 1
mget shop:a other:a
rename shop:a other:a
eval return_1 1 other:a
lmove shop:a other:a LEFT LEFT
sinterstore other:a shop:a shop:b
publish other:news x
subscribe shop:a other:news
psubscribe *
psubscribe shop*
psubscribe shop:s*
spublish other:news x
ssubscribe other:news`

func words(line string) []any {
	args := []any{}
	for _, word := range strings.Fields(line) {
		args = append(args, word)
	}
	return args
}

func adminOf(t *testing.T, addr string) *redis.Client {
	t.Helper()
	return liveRedisClient(t, addr, "", "")
}

func TestLiveRedisApplicationsRunWithTheirPrefix(t *testing.T) {
	svc, addr := openLiveRedis(t)
	createLiveRedisUser(t, svc, "shop", "shop", redisadmin.PresetApp, "", nil)
	ctx, cancel := context.WithTimeout(context.Background(), behaviorTimeout)
	defer cancel()
	read, err := svc.GetUser(ctx, "shop")
	if err != nil || read.Preset != redisadmin.PresetApp || read.RuleFidelity != redisadmin.RuleExact || len(read.ByHand) != 0 {
		t.Fatalf("Redis lists it as %+v, %v", read, err)
	}
	admin := adminOf(t, addr)
	may := func(line string) bool {
		t.Helper()
		answer, err := admin.Do(ctx, append([]any{"ACL", "DRYRUN", "shop"}, words(line)...)...).Text()
		if err != nil {
			t.Fatalf("%s: %v", line, err)
		}
		return answer == "OK"
	}
	for library, calls := range libraryCalls {
		for _, line := range strings.Split(calls, "\n") {
			if !may(line) {
				t.Errorf("%s: Redis refuses %s", library, line)
			}
		}
	}
	for _, line := range strings.Split(refusedCalls+"\n"+refusedPatterns+"\n"+foreignCalls, "\n") {
		if may(line) {
			t.Errorf("Redis allows %s", line)
		}
	}
	// The narrower presets give nobody a script or a channel of others.
	createLiveRedisUser(t, svc, "small", "shop", redisadmin.PresetCacheReadWrite, "", nil)
	for _, line := range []string{"eval return_1 0", "publish shop:a x", "subscribe shop:a", "info", "script load x"} {
		if answer, err := admin.Do(ctx, append([]any{"ACL", "DRYRUN", "small"}, words(line)...)...).Text(); err != nil || answer == "OK" {
			t.Errorf("the preset for caches allows %s: %v", line, err)
		}
	}
}

// Redis checks every call of a script as the user who sends it, also for keys that were not declared.
func TestLiveRedisScriptsStayInsideTheUser(t *testing.T) {
	svc, addr := openLiveRedis(t)
	user := createLiveRedisUser(t, svc, "shop", "shop", redisadmin.PresetApp, "", nil)
	app, admin := liveRedisClient(t, addr, "shop", user.Password), adminOf(t, addr)
	ctx, cancel := context.WithTimeout(context.Background(), behaviorTimeout)
	defer cancel()
	for _, name := range []string{"other:secret", "shopping"} {
		if err := admin.Set(ctx, name, "canary", 0).Err(); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() {
		admin.Del(context.Background(), "other:secret", "shopping", "shop:a", "shop:b", "shop:n")
	})
	for _, script := range []string{
		`return redis.call('set', KEYS[1], 'x')`,
		`return redis.call('set', 'shop:b', 'x')`, // Not declared, but its own.
		`redis.call('select', 1); local n = redis.call('incr', 'shop:n'); redis.call('del', 'shop:n'); return n`,
		`return redis.call('publish', 'shop:news', 'x')`,
		`return redis.call('time')`,
	} {
		if err := app.Eval(ctx, script, []string{"shop:a"}).Err(); err != nil && !errors.Is(err, redis.Nil) {
			t.Errorf("%s: %v", script, err)
		}
	}
	for _, script := range []string{
		`return redis.call('get', 'other:secret')`,
		`return redis.call('get', 'shopping')`,
		`redis.call('select', 1); return redis.call('get', 'other:secret')`,
		`local r = redis.pcall('get', 'other:secret'); if r.err then return redis.error_reply(r.err) end; return r`,
		`return redis.call('flushall')`, `return redis.call('flushdb')`, `return redis.call('keys', '*')`,
		`return redis.call('config', 'get', 'requirepass')`, `return redis.call('acl', 'list')`,
		`return redis.call('publish', 'other:news', 'x')`, `return redis.call('eval', 'return 1', 0)`,
		`return redis.call('debug', 'sleep', '0')`, `return redis.call('replicaof', 'no', 'one')`,
		`return redis.call('client', 'kill', 'user', 'default')`, `return redis.call('script', 'flush')`,
		`return redis.acl_check_cmd('get', 'other:secret') and 'allowed' or redis.error_reply('no')`,
	} {
		if got, err := app.Eval(ctx, script, nil).Result(); err == nil {
			t.Errorf("%s: %v", script, got)
		}
	}
	if err := app.Eval(ctx, `return 1`, []string{"other:secret"}).Err(); err == nil || !strings.Contains(err.Error(), "NOPERM") {
		t.Errorf("a foreign key that is declared: %v", err)
	}
	for _, name := range []string{"other:secret", "shopping"} {
		if got, err := admin.Get(ctx, name).Result(); err != nil || got != "canary" {
			t.Errorf("%s is %q now, %v", name, got, err)
		}
	}
}

func TestLiveRedisRefusedDisableAndRotate(t *testing.T) {
	svc, addr := openLiveRedis(t)
	user := createLiveRedisUser(t, svc, "shop", "shop", redisadmin.PresetCacheReadWrite, "", nil)
	admin := adminOf(t, addr)
	ctx, cancel := context.WithTimeout(context.Background(), behaviorTimeout)
	defer cancel()
	if err := admin.Do(ctx, "ACL", "LOG", "RESET").Err(); err != nil {
		t.Fatal(err)
	}
	app := liveRedisClient(t, addr, "shop", user.Password)
	for range 3 {
		if err := app.Eval(ctx, "return 1", nil).Err(); err == nil {
			t.Fatal("the preset for caches runs a script")
		}
	}
	app.Get(ctx, "laravel-cache:people:4711")
	wrong := liveRedisClient(t, addr, "shop", "wrong")
	wrong.Ping(ctx)
	found, err := svc.Refused(ctx, "shop")
	if err != nil {
		t.Fatal(err)
	}
	got := []string{}
	for _, one := range found {
		got = append(got, fmt.Sprintf("%s %s %s %v", one.Reason, one.Command, one.NameStart, one.CanAllow))
		if one.Count < 1 || time.Since(one.Last).Abs() > time.Minute || one.First.After(one.Last) {
			t.Errorf("%+v", one)
		}
	}
	slices.Sort(got)
	if want := []string{"auth   false", "command eval  true", "key get laravel-cache:… false"}; !slices.Equal(got, want) {
		t.Fatalf("refused = %q", got)
	}
	// The step to allow it.
	if _, err := svc.UpdatePermissions(ctx, "shop", "shop", redisadmin.PresetApp, "", nil, nil); err != nil {
		t.Fatal(err)
	}
	if err := app.Eval(ctx, "return 1", nil).Err(); err != nil {
		t.Fatalf("the same connection, with more: %v", err)
	}
	if found, err := svc.Refused(ctx, "shop"); err != nil || slices.ContainsFunc(found, func(r redisadmin.Refusal) bool { return r.Command == "eval" }) {
		t.Fatalf("still in the list: %+v, %v", found, err)
	}
	// A pattern below the prefix that is not in the rules, as Socket.IO sends it for a namespace.
	if err := app.Do(ctx, "PSUBSCRIBE", "shop:socket.io#/admin#*").Err(); err == nil || !strings.Contains(err.Error(), "NOPERM") {
		t.Fatalf("a pattern that is not in the rules: %v", err)
	}
	if found, err := svc.Refused(ctx, "shop"); err != nil || !slices.ContainsFunc(found, func(r redisadmin.Refusal) bool { return r.Command == "psubscribe" && r.BelowPrefix }) {
		t.Fatalf("refused: %+v, %v", found, err)
	}
	// Redis keeps the whole name of what it refused.
	app.Get(ctx, strings.Repeat("k", 17<<20))
	if _, err := svc.Refused(ctx, "shop"); !errors.Is(err, redisadmin.ErrTooLarge) {
		t.Fatalf("with a name of 17 MB: %v", err)
	}
	if err := admin.Do(ctx, "ACL", "LOG", "RESET").Err(); err != nil {
		t.Fatal(err)
	}
	if found, err := svc.Refused(ctx, "shop"); err != nil || len(found) != 0 {
		t.Fatalf("after ACL LOG RESET: %+v, %v", found, err)
	}

	open := func(password string) *redis.Conn {
		t.Helper()
		conn := liveRedisClient(t, addr, "shop", password).Conn()
		if err := conn.Ping(ctx).Err(); err != nil {
			t.Fatal(err)
		}
		return conn
	}
	conn := open(user.Password)
	rotated, err := svc.RotateUser(ctx, "shop", false)
	if err != nil || rotated.Ended != nil || conn.Ping(ctx).Err() != nil {
		t.Fatalf("rotate alone ended the connection: %+v, %v", rotated.Ended, err)
	}
	if rotated, err = svc.RotateUser(ctx, "shop", true); err != nil || rotated.Ended == nil || *rotated.Ended < 1 {
		t.Fatalf("rotate and end: %v, %v", rotated.Ended, err)
	}
	if err := conn.Ping(ctx).Err(); err == nil {
		t.Fatal("the connection with the old password goes on")
	}
	conn = open(rotated.Password)
	off, err := svc.SetEnabled(ctx, "shop", false)
	if err != nil || off.Ended == nil || *off.Ended < 1 {
		t.Fatalf("disable: %+v, %v", off, err)
	}
	if err := conn.Ping(ctx).Err(); err == nil {
		t.Fatal("a user that is off goes on")
	}
}

func TestLiveRedisClearsOnlyTheKeysOfTheUser(t *testing.T) {
	svc, addr := openLiveRedis(t)
	user := createLiveRedisUser(t, svc, "shop", "shop", redisadmin.PresetApp, "", nil)
	ctx, cancel := context.WithTimeout(context.Background(), behaviorTimeout)
	defer cancel()
	app, admin := liveRedisClient(t, addr, "shop", user.Password).Conn(), adminOf(t, addr).Conn()
	const each = 1500
	for database := range 2 {
		if err := app.Select(ctx, database).Err(); err != nil {
			t.Fatal(err)
		}
		pipe := app.Pipeline()
		for i := range each {
			pipe.Set(ctx, fmt.Sprintf("shop:%d", i), strings.Repeat("x", 100), 0)
		}
		if _, err := pipe.Exec(ctx); err != nil {
			t.Fatal(err)
		}
		if err := admin.Select(ctx, database).Err(); err != nil {
			t.Fatal(err)
		}
		if err := admin.MSet(ctx, "shopping", 1, "other:a", 1).Err(); err != nil {
			t.Fatal(err)
		}
	}
	found, err := svc.UserKeys(ctx, "shop")
	if err != nil || found.Keys != 2*each || !found.Complete || !slices.Equal(found.Databases, []int{0, 1}) || found.Bytes < 2*each*100 || found.Bytes > 2*each*400 {
		t.Fatalf("%+v, %v", found, err)
	}
	if _, err := svc.ClearUserKeys(ctx, "shop", "other"); !errors.Is(err, redisadmin.ErrConflict) {
		t.Fatalf("another prefix: %v", err)
	}
	cleared, err := svc.ClearUserKeys(ctx, "shop", "shop:")
	if err != nil || cleared.Deleted != 2*each || !cleared.Complete {
		t.Fatalf("%+v, %v", cleared, err)
	}
	for database := range 2 {
		admin.Select(ctx, database)
		if n, err := admin.Exists(ctx, "shopping", "other:a").Result(); err != nil || n != 2 {
			t.Errorf("database %d kept %d of the 2 keys of others, %v", database, n, err)
		}
		admin.Del(ctx, "shopping", "other:a")
	}
	if found, err := svc.UserKeys(ctx, "shop"); err != nil || found.Keys != 0 || found.Bytes != 0 {
		t.Fatalf("left: %+v, %v", found, err)
	}
}
