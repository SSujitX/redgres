package redisadmin

import (
	"slices"
	"strings"
)

// CommandGroup is a part of the allow-list that belongs together. The page of the console
// has a sentence for each id.
type CommandGroup struct {
	ID       string   `json:"id"`
	Commands []string `json:"commands"`
}

// The allow-list of ADR-006 and ADR-029. Whatever is not here cannot be given to a user
// from Redgres. Every name exists in each series of docs/COMPATIBILITY.md, because Redis
// refuses a whole user when it does not know one of them. Each command that takes a key or a
// channel is held to the prefix of the user by Redis itself, also inside a script.
//
// A new entry needs a line in ADR-029, a look at what the command can reach beyond the
// prefix, and the live tests of integration/redis_apps_live_test.go.
var commandGroups = []CommandGroup{
	{ID: "connection", Commands: []string{
		"ping", "echo", "hello", "quit", "select",
		"client|getname", "client|id", "client|info", "client|setinfo", "client|setname",
	}},
	{ID: "server", Commands: []string{"info", "time"}},
	{ID: "keys", Commands: []string{
		"del", "unlink", "exists", "type", "scan", "touch", "copy", "rename", "renamenx",
		"expire", "pexpire", "expireat", "pexpireat", "expiretime", "pexpiretime", "ttl", "pttl", "persist",
	}},
	{ID: "strings", Commands: []string{
		"get", "set", "mget", "mset", "msetnx", "getdel", "getex", "getset", "setex", "psetex", "setnx",
		"strlen", "getrange", "setrange", "append", "lcs",
		"incr", "incrby", "incrbyfloat", "decr", "decrby",
	}},
	{ID: "bits", Commands: []string{
		"getbit", "setbit", "bitcount", "bitpos", "bitop", "bitfield", "bitfield_ro",
		"pfadd", "pfcount", "pfmerge",
	}},
	{ID: "hashes", Commands: []string{
		"hget", "hset", "hmget", "hmset", "hgetall", "hdel", "hexists", "hkeys", "hvals", "hlen", "hstrlen",
		"hincrby", "hincrbyfloat", "hsetnx", "hscan", "hrandfield", "hgetdel", "hgetex", "hsetex",
		"hexpire", "hpexpire", "hexpireat", "hpexpireat", "hexpiretime", "hpexpiretime", "httl", "hpttl", "hpersist",
	}},
	{ID: "lists", Commands: []string{
		"lpush", "rpush", "lpushx", "rpushx", "lpop", "rpop", "lrange", "llen", "lindex", "lset", "lrem",
		"ltrim", "linsert", "lpos", "lmove", "lmpop", "rpoplpush",
		"blpop", "brpop", "blmove", "blmpop", "brpoplpush",
	}},
	{ID: "sets", Commands: []string{
		"sadd", "srem", "sismember", "smismember", "smembers", "scard", "sscan", "spop", "srandmember", "smove",
		"sdiff", "sdiffstore", "sinter", "sintercard", "sinterstore", "sunion", "sunionstore",
	}},
	{ID: "sorted-sets", Commands: []string{
		"zadd", "zrem", "zrange", "zrevrange", "zrangebyscore", "zrevrangebyscore", "zrangebylex", "zrevrangebylex",
		"zrangestore", "zcard", "zscore", "zmscore", "zrank", "zrevrank", "zcount", "zlexcount", "zincrby", "zscan",
		"zrandmember", "zpopmin", "zpopmax", "zmpop", "bzpopmin", "bzpopmax", "bzmpop",
		"zremrangebyrank", "zremrangebyscore", "zremrangebylex",
		"zdiff", "zdiffstore", "zinter", "zintercard", "zinterstore", "zunion", "zunionstore",
		"geoadd", "geodist", "geohash", "geopos", "geosearch", "geosearchstore",
	}},
	{ID: "streams", Commands: []string{
		"xadd", "xread", "xreadgroup", "xgroup", "xack", "xackdel", "xpending", "xclaim", "xautoclaim",
		"xlen", "xrange", "xrevrange", "xdel", "xdelex", "xtrim", "xinfo", "xsetid",
	}},
	{ID: "transactions", Commands: []string{"multi", "exec", "discard", "watch", "unwatch"}},
	{ID: "scripts", Commands: []string{"eval", "evalsha", "eval_ro", "evalsha_ro", "script|load", "script|exists"}},
	{ID: "messages", Commands: []string{
		"publish", "subscribe", "unsubscribe", "psubscribe", "punsubscribe",
		"spublish", "ssubscribe", "sunsubscribe", "pubsub|numsub", "pubsub|numpat", "pubsub|shardnumsub",
	}},
}

// inspectApp is every command of the allow-list. The usual frameworks and job queues send
// so many of them, some only from their scripts, that a shorter list would fail one of them
// in a rare moment, such as a job that is tried again.
var inspectApp = func() []string {
	var all []string
	for _, group := range commandGroups {
		all = append(all, group.Commands...)
	}
	return uniqueSorted(all)
}()

// onAllowList is inspectApp for a quick look: a list of users asks it a million times.
var onAllowList = func() map[string]bool {
	all := make(map[string]bool, len(inspectApp))
	for _, command := range inspectApp {
		all[command] = true
	}
	return all
}()

// CommandGroups returns the allow-list in parts.
func CommandGroups() []CommandGroup {
	out := make([]CommandGroup, 0, len(commandGroups))
	for _, group := range commandGroups {
		out = append(out, CommandGroup{ID: group.ID, Commands: slices.Clone(group.Commands)})
	}
	return out
}

// channelCommands name a channel. Without one of them a user needs no channel at all.
var channelCommands = []string{"publish", "subscribe", "psubscribe", "spublish", "ssubscribe"}

// knownPatterns are what the usual libraries subscribe to with a pattern. Redis compares a
// pattern with the rules of the user letter by letter: with &shop:* alone it refuses
// PSUBSCRIBE shop:socket.io#/#*, although all of that is below shop:. So those that are
// known stand in the rules as well. They give nothing that &shop:* does not.
var knownPatterns = []string{
	"/0.celery.pidbox",     // Celery: remote control of its workers, with the database 0
	"/0.celeryev/*",        // Celery: its events, as Flower shows them
	"/0.celeryev/worker.*", // Celery: the workers find each other
	"socket.io#/#*",        // the older adapter of Socket.IO, for the main namespace
}

// channelsFor is what a user with these commands may send to and listen on: channels below
// its own prefix, and nothing without a command for them. keyPattern is a prefix with :*.
func channelsFor(keyPattern string, commands []string) []string {
	if !slices.ContainsFunc(commands, func(command string) bool { return slices.Contains(channelCommands, command) }) {
		return nil
	}
	channels := []string{keyPattern}
	if slices.Contains(commands, "psubscribe") {
		prefix := strings.TrimSuffix(keyPattern, "*")
		for _, pattern := range knownPatterns {
			channels = append(channels, prefix+pattern)
		}
	}
	return channels
}

func channelRules(keyPattern string, commands []string) []string {
	rules := []string{"resetchannels"}
	for _, channel := range channelsFor(keyPattern, commands) {
		rules = append(rules, "&"+channel)
	}
	return rules
}
