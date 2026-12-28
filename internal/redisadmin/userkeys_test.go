package redisadmin

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
)

func userLine(name, pattern string, commands ...string) string {
	return "user " + name + " on sanitize-payload " + testHash + " ~" + pattern + " resetchannels -@all +" + strings.Join(commands, " +")
}

func manyKeys(prefix string, count int, size int64) map[string]*MemoryKey {
	keys := map[string]*MemoryKey{}
	for i := range count {
		keys[fmt.Sprintf("%s%05d", prefix, i)] = &MemoryKey{Type: TypeString, Text: "x", Size: size}
	}
	return keys
}

func keysClient() *MemoryClient {
	mem := &MemoryClient{ACLLines: []string{
		"user default on nopass ~* &* +@all", userLine("shop", "shop:*", "get"), userLine("api", "shop:api:*", "get"),
		userLine("blog", "blog:*", "get"), userLine("wide", "sho*", "get"),
	}}
	mem.Keys = manyKeys("shop:", 3000, 100)
	mem.Keys["blog:1"] = &MemoryKey{Type: TypeString, Size: 9999}
	mem.Keys["shopping"] = &MemoryKey{Type: TypeString, Size: 9999}
	mem.OtherDatabases = map[int]*MemoryKeys{1: {Keys: manyKeys("shop:cache:", 1200, 100)}, 2: {Keys: manyKeys("blog:", 5, 1)}}
	return mem
}

func TestUserKeysInEveryDatabase(t *testing.T) {
	svc := NewService(keysClient())
	got, err := svc.UserKeys(context.Background(), "shop")
	if err != nil {
		t.Fatal(err)
	}
	if got.Prefix != "shop:" || got.Keys != 4200 || got.Bytes != 420_000 || !got.Complete || !slices.Equal(got.Databases, []int{0, 1}) || !slices.Equal(got.Others, []string{"api", "wide"}) {
		t.Fatalf("%+v", got)
	}
	for name, want := range map[string]error{"wide": ErrNoPrefix, "default": ErrProtectedUser, "nobody": ErrNotFound} {
		if _, err := svc.UserKeys(context.Background(), name); !errors.Is(err, want) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestClearUserKeys(t *testing.T) {
	mem := keysClient()
	svc := NewService(mem)
	for _, wrong := range []string{"", "blog", "shop:api", "*"} {
		if got, err := svc.ClearUserKeys(context.Background(), "shop", wrong); !errors.Is(err, ErrConflict) || got.Deleted != 0 || len(mem.Keys) != 3002 {
			t.Fatalf("confirmed %q: %+v, %v", wrong, got, err)
		}
	}
	got, err := svc.ClearUserKeys(context.Background(), "shop", "shop:")
	if err != nil || got.Deleted != 4200 || !got.Complete {
		t.Fatalf("%+v, %v", got, err)
	}
	if len(mem.Keys) != 2 || len(mem.OtherDatabases[1].Keys) != 0 || len(mem.OtherDatabases[2].Keys) != 5 {
		t.Fatalf("left: %d, %d, %d", len(mem.Keys), len(mem.OtherDatabases[1].Keys), len(mem.OtherDatabases[2].Keys))
	}
	if got, err := svc.ClearUserKeys(context.Background(), "wide", "sho"); !errors.Is(err, ErrNoPrefix) || got.Deleted != 0 {
		t.Fatalf("without a prefix: %+v, %v", got, err)
	}
}

func TestClearUserKeysSaysWhatIsLeft(t *testing.T) {
	mem := keysClient()
	defer func(before time.Duration) { clearBudget = before }(clearBudget)
	clearBudget = 0
	if got, err := NewService(mem).ClearUserKeys(context.Background(), "shop", "shop"); err != nil || got.Complete || got.Deleted != 0 {
		t.Fatalf("no time: %+v, %v", got, err)
	}
	clearBudget = time.Minute
	mem.OtherDatabases[1].WriteErr = errors.New("connection lost")
	if got, err := NewService(mem).ClearUserKeys(context.Background(), "shop", "shop"); err == nil || got.Complete || got.Deleted != 3000 {
		t.Fatalf("cut off: %+v, %v", got, err)
	}
}

func TestRefused(t *testing.T) {
	now := time.Date(2026, 12, 28, 10, 0, 0, 0, time.UTC)
	at := func(minutes int) time.Time { return now.Add(-time.Duration(minutes) * time.Minute) }
	mem := &MemoryClient{ACLLines: []string{userLine("shop", "shop:*", "get", "client|setname")}, Log: []ACLLogEntry{
		{Count: 200, Reason: RefusedCommand, Object: "eval", Username: "shop", Command: "eval", First: at(30), Last: at(2)},
		{Count: 14, Reason: RefusedCommand, Object: "eval", Username: "shop", Command: "eval", First: at(90), Last: at(60)},
		{Count: 1, Reason: RefusedCommand, Object: "flushdb", Username: "shop", Command: "flushdb", First: at(5), Last: at(5)},
		{Count: 1, Reason: RefusedCommand, Object: "get", Username: "shop", Command: "get", First: at(1), Last: at(1)},
		{Count: 1, Reason: RefusedCommand, Object: "set", InScript: true, Username: "shop", Command: "evalsha", First: at(8), Last: at(8)},
		{Count: 7, Reason: RefusedKey, Object: "laravel-database-queues:default", Username: "shop", Command: "rpush", First: at(3), Last: at(3)},
		{Count: 2, Reason: RefusedKey, Object: "laravel-database-queues:mails", Username: "shop", Command: "rpush", First: at(4), Last: at(4)},
		{Count: 1, Reason: RefusedKey, Object: "shop:now", Username: "shop", Command: "get", First: at(3), Last: at(3)},
		{Count: 1, Reason: RefusedKey, Object: strings.Repeat("k", 100), Username: "shop", Command: "get", First: at(9), Last: at(9)},
		{Count: 1, Reason: RefusedChannel, Object: "news", Username: "shop", Command: "subscribe", First: at(10), Last: at(10)},
		{Count: 1, Reason: RefusedChannel, Object: "shop:socket.io#/admin#*", Username: "shop", Command: "psubscribe", First: at(10), Last: at(10)},
		{Count: 4, Reason: RefusedSignIn, Object: "AUTH", Username: "shop", Command: "auth", First: at(11), Last: at(11)},
		{Count: 800, Reason: RefusedCommand, Object: "client|setinfo", Username: "shop", Command: "client", First: at(90), Last: at(1)},
		{Count: 9, Reason: RefusedCommand, Object: "keys", Username: "blog", Command: "keys", First: at(1), Last: at(1)},
	}}
	got, err := NewService(mem).Refused(context.Background(), "shop")
	if err != nil {
		t.Fatal(err)
	}
	var lines []string
	for _, r := range got {
		lines = append(lines, fmt.Sprintf("%s %s %s %d %v %v", r.Reason, r.Command, r.NameStart, r.Count, r.CanAllow, r.InScript))
		if r.BelowPrefix != (r.Command == "psubscribe") {
			t.Errorf("below the prefix: %+v", r)
		}
	}
	want := []string{
		"command eval  214 true false", "key rpush laravel-database-queues:… 9 false false", "command flushdb  1 false false",
		"command set  1 true true", "key get " + strings.Repeat("k", 40) + "… 1 false false", "channel psubscribe shop:… 1 false false", "channel subscribe news 1 false false", "auth   4 false false",
	}
	if !slices.Equal(lines, want) {
		t.Fatalf("got\n%s", strings.Join(lines, "\n"))
	}
	if !got[0].First.Equal(at(90)) || !got[0].Last.Equal(at(2)) {
		t.Fatalf("eval from %s to %s", got[0].First, got[0].Last)
	}
	mem.LogErr = errors.New("NOPERM User admin has no permissions to run the 'acl|log' command")
	if _, err := NewService(mem).Refused(context.Background(), "shop"); !errors.Is(err, ErrPermissionDenied) {
		t.Fatalf("refused: %v", err)
	}
	mem.LogErr = fmt.Errorf("read: %w", ErrTooLarge)
	if _, err := NewService(mem).Refused(context.Background(), "shop"); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("a name of many megabytes: %v", err)
	}
}

func TestACLLogEntryInBothForms(t *testing.T) {
	info := "id=9 addr=127.0.0.1:5 name=web cmd=rpush user=shop read-events=2"
	names := []any{"count", int64(3), "reason", "key", "context", "lua", "object", "a:b", "username", "shop", "age-seconds", "0.5", "client-info", info,
		"entry-id", int64(1), "timestamp-created", int64(1000), "timestamp-last-updated", int64(2000)}
	pairs := map[any]any{}
	for pair := range slices.Chunk(names, 2) {
		pairs[pair[0]] = pair[1]
	}
	want := ACLLogEntry{Count: 3, Reason: "key", InScript: true, Object: "a:b", Username: "shop", Command: "rpush", First: time.UnixMilli(1000).UTC(), Last: time.UnixMilli(2000).UTC()}
	for _, raw := range []any{names, pairs} {
		if got := aclLogEntry(raw); got != want {
			t.Errorf("%+v", got)
		}
	}
	if got := aclLogEntry("nothing"); got.Count != 0 || got.Username != "" {
		t.Errorf("%+v", got)
	}
}
