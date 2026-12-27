package redisadmin

import (
	"context"
	"errors"
	"strings"
	"testing"
)

// Frozen inspect membership from 74e41a2 (identical on 6ac634f). Independent of
// the inspect* variables so a silent grant-set edit fails this test.
var frozenConnectionSafe = []string{"ping", "echo", "hello", "quit"}

var frozenCacheReadWriteExtra = []string{
	"get", "set", "mget", "mset", "del", "unlink", "exists", "expire", "pexpire",
	"expireat", "pexpireat", "ttl", "pttl", "persist", "type", "strlen",
	"getrange", "setrange", "append", "incr", "incrby", "decr", "decrby",
	"getdel", "getex", "setex", "psetex", "setnx", "scan",
	"hget", "hset", "hmget", "hgetall", "hdel", "hexists", "hkeys", "hvals",
	"hlen", "hincrby", "hincrbyfloat", "hsetnx", "hscan", "hrandfield",
	"sadd", "srem", "sismember", "smembers", "scard", "sscan", "spop",
	"srandmember", "smove",
	"lpush", "rpush", "lpop", "rpop", "lrange", "llen", "lindex", "lset",
	"ltrim", "linsert", "lpos", "lmove",
	"zadd", "zrem", "zrange", "zrevrange", "zrangebyscore", "zcard", "zscore",
	"zrank", "zrevrank", "zcount", "zincrby", "zscan", "zpopmin", "zpopmax", "zmscore",
	"getbit", "setbit", "bitcount", "bitpos",
}

var frozenReadOnlyExtra = []string{
	"get", "mget", "exists", "ttl", "pttl", "type", "strlen", "getrange", "scan",
	"hget", "hmget", "hgetall", "hexists", "hkeys", "hvals", "hlen", "hscan", "hrandfield",
	"sismember", "smembers", "scard", "sscan", "srandmember",
	"lrange", "llen", "lindex", "lpos",
	"zrange", "zrevrange", "zrangebyscore", "zcard", "zscore", "zrank", "zrevrank",
	"zcount", "zscan", "zmscore",
	"getbit", "bitcount", "bitpos",
}

var frozenQueueListsExtra = []string{
	"lpush", "rpush", "lpop", "rpop", "blpop", "brpop", "llen", "lrange", "lindex",
	"ltrim", "lmove", "blmove", "lpos", "linsert", "rpoplpush", "brpoplpush", "lmpop", "blmpop",
}

var frozenQueueStreamsExtra = []string{
	"xadd", "xread", "xreadgroup", "xgroup", "xack", "xpending", "xclaim", "xautoclaim",
	"xlen", "xrange", "xrevrange", "xdel", "xtrim", "xinfo", "xsetid",
}

var frozenQueueSortedSetsExtra = []string{
	"zadd", "zrem", "zrange", "zrevrange", "zpopmin", "zpopmax", "bzpopmin", "bzpopmax",
	"zcard", "zscore", "zrank", "zcount", "zincrby", "zmscore", "zrangebyscore",
	"zremrangebyrank", "zremrangebyscore", "zscan", "bzmpop", "zmpop",
}

// What stays refused, for the reasons in ADR-029.
var allowListDangerousFixture = []string{
	"acl", "config", "debug", "module", "shutdown", "flushall", "flushdb", "keys", "@all",
	"monitor", "replicaof", "slaveof", "failover", "psync", "sync", "cluster", "save", "bgsave", "bgrewriteaof",
	"swapdb", "move", "migrate", "dump", "restore", "restore-asking", "randomkey", "dbsize", "object", "sort", "sort_ro",
	"script", "script|flush", "script|kill", "script|debug", "function", "function|load", "fcall", "fcall_ro",
	"client", "client|list", "client|kill", "client|pause", "client|unblock", "client|tracking", "client|no-evict",
	"pubsub", "pubsub|channels", "pubsub|shardchannels", "slowlog", "latency", "memory", "command", "role", "wait", "waitaof", "reset",
}

func TestInspectSetsEqual74e41a2(t *testing.T) {
	cases := []struct {
		name string
		got  []string
		want []string
	}{
		{name: "cache-read-write", got: inspectCacheReadWrite, want: concat(frozenConnectionSafe, frozenCacheReadWriteExtra)},
		{name: "read-only", got: inspectReadOnly, want: concat(frozenConnectionSafe, frozenReadOnlyExtra)},
		{name: "queue-lists", got: inspectQueueLists, want: concat(frozenConnectionSafe, frozenQueueListsExtra)},
		{name: "queue-streams", got: inspectQueueStreams, want: concat(frozenConnectionSafe, frozenQueueStreamsExtra)},
		{name: "queue-sorted-sets", got: inspectQueueSortedSets, want: concat(frozenConnectionSafe, frozenQueueSortedSetsExtra)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if !equalSet(tc.got, tc.want) {
				t.Fatalf("inspect membership drifted from 74e41a2")
			}
		})
	}
}

func TestAllowedCommandsIsUniqueSortedUnionOfNamedPresets(t *testing.T) {
	got := AllowedCommands()
	if got == nil {
		t.Fatal("AllowedCommands returned nil")
	}
	var union []string
	for _, p := range NamedPresets() {
		union = append(union, p.Commands...)
	}
	want := uniqueSorted(union)
	if !equalSet(got, want) {
		t.Fatalf("AllowedCommands is not the NamedPresets union")
	}
	if len(got) == 0 {
		t.Fatal("AllowedCommands empty")
	}
	for i := 1; i < len(got); i++ {
		if got[i-1] >= got[i] {
			t.Fatalf("not unique-sorted: %#v", got)
		}
		if got[i] != strings.ToLower(got[i]) {
			t.Fatalf("not lowercase: %q", got[i])
		}
	}
}

// Frozen as 1.6.0 releases it. A user is known by its list, so this one stays: more commands
// need a preset of their own, and a line in ADR-029.
var frozenApp = strings.Fields(`
	ping echo hello quit select client|getname client|id client|info client|setinfo client|setname info time
	del unlink exists type scan touch copy rename renamenx
	expire pexpire expireat pexpireat expiretime pexpiretime ttl pttl persist
	get set mget mset msetnx getdel getex getset setex psetex setnx strlen getrange setrange append lcs
	incr incrby incrbyfloat decr decrby
	getbit setbit bitcount bitpos bitop bitfield bitfield_ro pfadd pfcount pfmerge
	hget hset hmget hmset hgetall hdel hexists hkeys hvals hlen hstrlen hincrby hincrbyfloat hsetnx hscan hrandfield
	hgetdel hgetex hsetex hexpire hpexpire hexpireat hpexpireat hexpiretime hpexpiretime httl hpttl hpersist
	lpush rpush lpushx rpushx lpop rpop lrange llen lindex lset lrem ltrim linsert lpos lmove lmpop rpoplpush
	blpop brpop blmove blmpop brpoplpush
	sadd srem sismember smismember smembers scard sscan spop srandmember smove
	sdiff sdiffstore sinter sintercard sinterstore sunion sunionstore
	zadd zrem zrange zrevrange zrangebyscore zrevrangebyscore zrangebylex zrevrangebylex zrangestore zcard zscore zmscore
	zrank zrevrank zcount zlexcount zincrby zscan zrandmember zpopmin zpopmax zmpop bzpopmin bzpopmax bzmpop
	zremrangebyrank zremrangebyscore zremrangebylex zdiff zdiffstore zinter zintercard zinterstore zunion zunionstore
	geoadd geodist geohash geopos geosearch geosearchstore
	xadd xread xreadgroup xgroup xack xackdel xpending xclaim xautoclaim xlen xrange xrevrange xdel xdelex xtrim xinfo xsetid
	multi exec discard watch unwatch eval evalsha eval_ro evalsha_ro script|load script|exists
	publish subscribe unsubscribe psubscribe punsubscribe spublish ssubscribe sunsubscribe
	pubsub|numsub pubsub|numpat pubsub|shardnumsub`)

func TestTheListForApplicationsIsFrozen(t *testing.T) {
	if !equalSet(inspectApp, frozenApp) {
		t.Fatal("the list for applications is not the one that was released")
	}
	if len(inspectApp) > maxACLCommands {
		t.Fatalf("%d commands do not fit into one user", len(inspectApp))
	}
	seen, ids := map[string]bool{}, map[string]bool{}
	for _, group := range CommandGroups() {
		if group.ID == "" || ids[group.ID] || len(group.Commands) == 0 {
			t.Fatalf("group %#v", group)
		}
		ids[group.ID] = true
		for _, command := range group.Commands {
			if seen[command] || !allowedCommandNameRe.MatchString(command) {
				t.Fatalf("%q is there twice, or no name", command)
			}
			seen[command] = true
		}
	}
	// "Custom" with every tick is the same user.
	if got := inferPreset(AllowedCommands()); got.preset != PresetApp {
		t.Fatalf("every command = %#v", got)
	}
}

func TestAllowedCommandsDisjointFromDangerousFixture(t *testing.T) {
	allowed := map[string]struct{}{}
	for _, cmd := range AllowedCommands() {
		allowed[cmd] = struct{}{}
	}
	for _, bad := range allowListDangerousFixture {
		if _, ok := allowed[bad]; ok {
			t.Fatalf("dangerous %q is in AllowedCommands", bad)
		}
	}
}

func TestUpdatePermissionsCustomGrantVectors(t *testing.T) {
	cases := []struct {
		name     string
		commands []string
		want     []string
	}{
		{name: "cache-read-write-subset", commands: []string{"ECHO", " get ", "ping", "GET"}, want: []string{"echo", "get", "ping"}},
		{name: "connection-safe-only", commands: []string{"quit", "hello", "echo", "ping"}, want: []string{"echo", "hello", "ping", "quit"}},
		{name: "queue-lists-subset", commands: []string{"lpush", "blpop", "rpop"}, want: []string{"blpop", "lpush", "rpop"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			mem := &MemoryClient{ACLLines: []string{updateACLLine}}
			svc := NewService(mem)
			got, err := svc.UpdatePermissions(context.Background(), "project_a", "other_app", PresetCustom, "", tc.commands, nil)
			if err != nil {
				t.Fatal(err)
			}
			if got.Username != "project_a" || !got.Enabled || got.KeyPattern != "other_app:*" {
				t.Fatalf("user = %#v", got)
			}
			if got.Preset != PresetCustom {
				t.Fatalf("preset = %q", got.Preset)
			}
			if got.QueueKind != "" || got.Protected || got.RuleFidelity != RuleExact {
				t.Fatalf("user = %#v", got)
			}
			if !equalSet(got.Commands, tc.want) {
				t.Fatalf("commands = %#v want %#v", got.Commands, tc.want)
			}
			if len(mem.ACLSetUserCalls) != 1 {
				t.Fatalf("ACLSetUser calls = %d", len(mem.ACLSetUserCalls))
			}
			assertUpdateRules(t, mem.ACLSetUserCalls[0].Rules, "other_app:*", tc.want)
			assertUpdateLinePreserved(t, mem.ACLLines, "project_a", "on", "other_app:*", "#9f86d081884c7d659a2feaa0c55ad015a3bf4f1b2b0b822cd15d6c15b0f00a08")
		})
	}
}

func TestUpdatePermissionsCustomMatchingNamedSetInfersNamedPreset(t *testing.T) {
	mem := &MemoryClient{ACLLines: []string{updateACLLine}}
	svc := NewService(mem)
	got, err := svc.UpdatePermissions(context.Background(), "project_a", "project_a", PresetCustom, "", inspectReadOnly, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got.Preset != PresetReadOnly {
		t.Fatalf("inferPreset = %q want %s", got.Preset, PresetReadOnly)
	}
	if !equalSet(got.Commands, inspectReadOnly) {
		t.Fatalf("commands mismatch")
	}
}

func TestUpdatePermissionsCustomRejectsBeforeRedis(t *testing.T) {
	cases := []struct {
		name     string
		commands []string
	}{
		{name: "flushall", commands: []string{"flushall"}},
		{name: "acl", commands: []string{"acl"}},
		{name: "config", commands: []string{"config"}},
		{name: "keys", commands: []string{"keys"}},
		{name: "whole container", commands: []string{"client"}},
		{name: "part of a container", commands: []string{"script|flush"}},
		{name: "at-all", commands: []string{"@all"}},
		{name: "plus", commands: []string{"+get"}},
		{name: "minus", commands: []string{"-@all"}},
		{name: "tilde", commands: []string{"~project:*"}},
		{name: "gt", commands: []string{">secret"}},
		{name: "pipe", commands: []string{"get|set"}},
		{name: "space", commands: []string{"get extra"}},
		{name: "reset", commands: []string{"reset"}},
		{name: "unknown", commands: []string{"notacommand"}},
		{name: "empty", commands: nil},
		{name: "blank", commands: []string{"", "  "}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			mem := &MemoryClient{
				ACLLines:   []string{updateACLLine},
				ACLListErr: errors.New("acl list should not run"),
			}
			svc := NewService(mem)
			_, err := svc.UpdatePermissions(context.Background(), "project_a", "project_a", PresetCustom, "", tc.commands, nil)
			if !errors.Is(err, ErrInvalidCommands) {
				t.Fatalf("err = %v", err)
			}
			if len(mem.ACLSetUserCalls) != 0 {
				t.Fatalf("SETUSER on reject: %#v", mem.ACLSetUserCalls)
			}
		})
	}
}

func TestUpdatePermissionsNamedRejectsCommandsBeforeRedis(t *testing.T) {
	mem := &MemoryClient{
		ACLLines:   []string{updateACLLine},
		ACLListErr: errors.New("acl list should not run"),
	}
	svc := NewService(mem)
	_, err := svc.UpdatePermissions(context.Background(), "project_a", "project_a", PresetReadOnly, "", []string{"get"}, nil)
	if !errors.Is(err, ErrInvalidCommands) {
		t.Fatalf("err = %v", err)
	}
	if len(mem.ACLSetUserCalls) != 0 {
		t.Fatalf("SETUSER on named+commands: %#v", mem.ACLSetUserCalls)
	}
}

func TestUpdatePermissionsCustomTooManyCommands(t *testing.T) {
	mem := &MemoryClient{ACLLines: []string{updateACLLine}}
	svc := NewService(mem)
	cmds := make([]string, maxACLCommands+1)
	for i := range cmds {
		cmds[i] = "ping"
	}
	_, err := svc.UpdatePermissions(context.Background(), "project_a", "project_a", PresetCustom, "", cmds, nil)
	if !errors.Is(err, ErrInvalidCommands) {
		t.Fatalf("err = %v", err)
	}
	if len(mem.ACLSetUserCalls) != 0 {
		t.Fatalf("SETUSER on oversized commands: %#v", mem.ACLSetUserCalls)
	}
}

func TestCreateUserCustomGrantVectors(t *testing.T) {
	cases := []struct {
		name     string
		commands []string
		want     []string
	}{
		{name: "cache-read-write-subset", commands: []string{"ECHO", " get ", "ping", "GET"}, want: []string{"echo", "get", "ping"}},
		{name: "connection-safe-only", commands: []string{"quit", "hello", "echo", "ping"}, want: []string{"echo", "hello", "ping", "quit"}},
		{name: "queue-lists-subset", commands: []string{"lpush", "blpop", "rpop"}, want: []string{"blpop", "lpush", "rpop"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			mem := &MemoryClient{}
			svc := NewService(mem)
			got, err := svc.CreateUser(context.Background(), "project_a", "project_a", PresetCustom, "", tc.commands)
			if err != nil {
				t.Fatal(err)
			}
			if !got.User.Enabled || got.User.Protected || got.User.RuleFidelity != RuleExact {
				t.Fatalf("user = %#v", got.User)
			}
			if got.User.Preset != PresetCustom {
				t.Fatalf("preset = %q", got.User.Preset)
			}
			if !equalSet(got.User.Commands, tc.want) {
				t.Fatalf("commands = %#v want %#v", got.User.Commands, tc.want)
			}
			if len(mem.ACLSetUserCalls) != 1 {
				t.Fatalf("ACLSetUser calls = %d", len(mem.ACLSetUserCalls))
			}
			assertCreateRules(t, mem.ACLSetUserCalls[0].Rules, got.Password, "project_a:*", tc.want)
		})
	}
}

func TestCreateUserCustomRejectsBeforeRedis(t *testing.T) {
	cases := []struct {
		name     string
		commands []string
	}{
		{name: "flushall", commands: []string{"flushall"}},
		{name: "acl", commands: []string{"acl"}},
		{name: "config", commands: []string{"config"}},
		{name: "keys", commands: []string{"keys"}},
		{name: "whole container", commands: []string{"client"}},
		{name: "part of a container", commands: []string{"script|flush"}},
		{name: "at-all", commands: []string{"@all"}},
		{name: "plus", commands: []string{"+get"}},
		{name: "minus", commands: []string{"-@all"}},
		{name: "tilde", commands: []string{"~project:*"}},
		{name: "gt", commands: []string{">secret"}},
		{name: "pipe", commands: []string{"get|set"}},
		{name: "space", commands: []string{"get extra"}},
		{name: "reset", commands: []string{"reset"}},
		{name: "unknown", commands: []string{"notacommand"}},
		{name: "empty", commands: nil},
		{name: "empty-array", commands: []string{}},
		{name: "blank", commands: []string{"", "  "}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			mem := &MemoryClient{
				ACLListErr: errors.New("acl list should not run"),
			}
			svc := NewService(mem)
			_, err := svc.CreateUser(context.Background(), "project_a", "project_a", PresetCustom, "", tc.commands)
			if !errors.Is(err, ErrInvalidCommands) {
				t.Fatalf("err = %v", err)
			}
			if len(mem.ACLSetUserCalls) != 0 {
				t.Fatalf("SETUSER on reject: %#v", mem.ACLSetUserCalls)
			}
		})
	}
}

func TestCreateUserNamedRejectsCommandsBeforeRedis(t *testing.T) {
	mem := &MemoryClient{
		ACLListErr: errors.New("acl list should not run"),
	}
	svc := NewService(mem)
	_, err := svc.CreateUser(context.Background(), "project_a", "project_a", PresetReadOnly, "", []string{"get"})
	if !errors.Is(err, ErrInvalidCommands) {
		t.Fatalf("err = %v", err)
	}
	if len(mem.ACLSetUserCalls) != 0 {
		t.Fatalf("SETUSER on named+commands: %#v", mem.ACLSetUserCalls)
	}
}

func TestCreateUserCustomTooManyCommands(t *testing.T) {
	mem := &MemoryClient{ACLListErr: errors.New("acl list should not run")}
	svc := NewService(mem)
	cmds := make([]string, maxACLCommands+1)
	for i := range cmds {
		cmds[i] = "ping"
	}
	_, err := svc.CreateUser(context.Background(), "project_a", "project_a", PresetCustom, "", cmds)
	if !errors.Is(err, ErrInvalidCommands) {
		t.Fatalf("err = %v", err)
	}
	if len(mem.ACLSetUserCalls) != 0 {
		t.Fatalf("SETUSER on oversized commands: %#v", mem.ACLSetUserCalls)
	}
}
