package integration

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/SSujitX/redgres/internal/auth"
	"github.com/SSujitX/redgres/internal/config"
	"github.com/SSujitX/redgres/internal/database"
	"github.com/SSujitX/redgres/internal/httpapi"
	"github.com/SSujitX/redgres/internal/redisadmin"
	"github.com/SSujitX/redgres/migrations"
	"github.com/redis/go-redis/v9"
)

// liveKeys drives the key routes against a real Redis. Every test uses names
// below its own prefix and removes them.
type liveKeys struct {
	t            *testing.T
	h            http.Handler
	cookie, csrf string
	rdb          *redis.Client
	prefix       string
}

type liveKeyAnswer struct {
	Error struct{ Code, Message string } `json:"error"`
	Keys  []liveKeyItem                  `json:"keys"`
	Key   liveKeyItem                    `json:"key"`
	Text  *string                        `json:"text"`
	Cut   bool                           `json:"cut"`

	Printable bool `json:"printable"`
	Entries   []struct {
		Field     *string `json:"field"`
		Value     string  `json:"value"`
		Cut       bool    `json:"cut"`
		Printable bool    `json:"printable"`
	} `json:"entries"`
	Groups []struct {
		Prefix string `json:"prefix"`
		Count  int64  `json:"count"`
		Deeper bool   `json:"deeper"`
	} `json:"groups"`
	Single   int64  `json:"single"`
	Scanned  int64  `json:"scanned"`
	DBSize   int64  `json:"db_size"`
	Complete bool   `json:"complete"`
	Cursor   string `json:"cursor"`
	Deleted  int64  `json:"deleted"`
	Changed  int64  `json:"changed"`
	Exists   bool   `json:"exists"`
	TTLMS    *int64 `json:"ttl_ms"`
}

type liveKeyItem struct {
	ID        string  `json:"id"`
	Name      string  `json:"name"`
	Printable bool    `json:"printable"`
	Type      string  `json:"type"`
	TTLMS     *int64  `json:"ttl_ms"`
	SizeBytes int64   `json:"size_bytes"`
	Length    int64   `json:"length"`
	Preview   *string `json:"preview"`
}

func newLiveKeys(t *testing.T, svc *redisadmin.Service, addr, prefix string) *liveKeys {
	t.Helper()
	db, err := database.Open(filepath.Join(t.TempDir(), "keys.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := database.Migrate(db, migrations.FS); err != nil {
		t.Fatal(err)
	}
	srv := httpapi.New(config.Config{
		Address:               "127.0.0.1:8790",
		BaseURL:               "http://127.0.0.1:8790",
		SessionTTL:            time.Hour,
		AbsoluteSessionTTL:    time.Hour,
		FeatureRedisKeyEdit:   true,
		FeatureRedisKeyDelete: true,
	}, db, fstest.MapFS{}, nil, nil, svc)
	if _, err := auth.CreateOrReplaceOwner(db, "admin", liveOwnerPassword, false); err != nil {
		t.Fatal(err)
	}
	k := &liveKeys{t: t, h: srv.Handler(), rdb: liveRedisClient(t, addr, "", ""), prefix: prefix}
	k.cookie, k.csrf = liveLogin(t, k.h)
	t.Cleanup(func() { dropLiveKeys(k.rdb, prefix) })
	return k
}

func dropLiveKeys(rdb *redis.Client, prefix string) {
	ctx, cancel := context.WithTimeout(context.Background(), behaviorTimeout)
	defer cancel()
	for cursor := uint64(0); ; {
		names, next, err := rdb.Scan(ctx, cursor, prefix+"*", 1000).Result()
		if err != nil {
			return
		}
		if len(names) > 0 {
			_ = rdb.Unlink(ctx, names...).Err()
		}
		if cursor = next; cursor == 0 {
			return
		}
	}
}

func openLiveKeys(t *testing.T, prefix string) *liveKeys {
	svc, addr := openLiveRedis(t)
	return newLiveKeys(t, svc, addr, prefix)
}

func liveKeyID(name string) string { return base64.RawURLEncoding.EncodeToString([]byte(name)) }

func (k *liveKeys) call(method, path, body string) (int, liveKeyAnswer) {
	k.t.Helper()
	rec := liveAuthed(k.t, k.h, method, "/api/v1/redis/keys"+path, k.cookie, k.csrf, body)
	var out liveKeyAnswer
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		k.t.Fatalf("%s %s: %v", method, path, err)
	}
	return rec.Code, out
}

func (k *liveKeys) read(name, cursor string) liveKeyAnswer {
	k.t.Helper()
	status, out := k.call(http.MethodGet, "/value?"+url.Values{"id": {liveKeyID(name)}, "cursor": {cursor}}.Encode(), "")
	if status != http.StatusOK {
		k.t.Fatalf("read %q: %d %+v", name, status, out.Error)
	}
	return out
}

func (k *liveKeys) edit(name string, changes ...map[string]any) (int, liveKeyAnswer) {
	k.t.Helper()
	keyType, err := k.rdb.Type(context.Background(), name).Result()
	must(k.t, err)
	return k.editAs(name, keyType, changes...)
}

// editAs sends the type that was read, which a replaced key no longer has.
func (k *liveKeys) editAs(name, keyType string, changes ...map[string]any) (int, liveKeyAnswer) {
	k.t.Helper()
	raw, err := json.Marshal(map[string]any{"id": liveKeyID(name), "type": keyType, "owner_password": liveOwnerPassword, "changes": changes})
	if err != nil {
		k.t.Fatal(err)
	}
	return k.call(http.MethodPatch, "/value", string(raw))
}

func (k *liveKeys) saved(name string, changes ...map[string]any) liveKeyAnswer {
	k.t.Helper()
	status, out := k.edit(name, changes...)
	if status != http.StatusOK {
		k.t.Fatalf("edit %q: %d %+v", name, status, out.Error)
	}
	return out
}

func (k *liveKeys) conflict(name string, changes ...map[string]any) {
	k.t.Helper()
	status, out := k.edit(name, changes...)
	if status != http.StatusConflict || out.Error.Message != "This key changed since you loaded it. Nothing was saved. Discard your changes to see it as it is now." {
		k.t.Fatalf("edit %q: %d %+v, want a conflict", name, status, out.Error)
	}
}

// pages follows the cursor and fails on a page over the limit or a loop.
func (k *liveKeys) pages(query url.Values, limit int) map[string]int {
	k.t.Helper()
	seen := map[string]int{}
	for _, id := range k.listed(query, limit) {
		seen[id]++
	}
	return seen
}

// listed returns the IDs of all pages in the order in which they came.
func (k *liveKeys) listed(query url.Values, limit int) []string {
	k.t.Helper()
	var ids []string
	query.Set("limit", fmt.Sprint(limit))
	query.Set("cursor", "")
	for page := 0; ; page++ {
		if page > 20_000 {
			k.t.Fatal("paging does not end")
		}
		status, out := k.call(http.MethodGet, "?"+query.Encode(), "")
		if status != http.StatusOK || len(out.Keys) > limit {
			k.t.Fatalf("page %d: %d, %d keys %+v", page, status, len(out.Keys), out.Error)
		}
		for _, key := range out.Keys {
			ids = append(ids, key.ID)
		}
		if out.Cursor == "" {
			return ids
		}
		query.Set("cursor", out.Cursor)
	}
}

func set(field, value, expected string) map[string]any {
	return map[string]any{"op": "set", "field": field, "value": value, "expected": expected}
}

func add(field, value string) map[string]any {
	return map[string]any{"op": "set", "field": field, "value": value}
}

func remove(field string) map[string]any { return map[string]any{"op": "remove", "field": field} }

func setText(value, expected string) map[string]any {
	return map[string]any{"op": "set", "value": value, "expected": expected}
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func TestLiveRedisKeysEveryType(t *testing.T) {
	k := openLiveKeys(t, "kt:")
	ctx, rdb := context.Background(), k.rdb
	must(t, rdb.Set(ctx, "kt:s", "hello\nworld", time.Hour).Err())
	must(t, rdb.HSet(ctx, "kt:h", "a", "1", "b", "2").Err())
	must(t, rdb.RPush(ctx, "kt:l", "x", "y", "x").Err())
	must(t, rdb.SAdd(ctx, "kt:m", "one", "two").Err())
	must(t, rdb.ZAdd(ctx, "kt:z", redis.Z{Score: 1.5, Member: "p"}, redis.Z{Score: math.Inf(1), Member: "q"}).Err())
	must(t, rdb.XAdd(ctx, &redis.XAddArgs{Stream: "kt:x", ID: "5-1", Values: []string{"f", "1", "e", "2", "f", "<3>"}}).Err())

	seen := map[string]liveKeyItem{}
	_, list := k.call(http.MethodGet, "?prefix=kt:", "")
	for _, key := range list.Keys {
		seen[key.Name] = key
	}
	for name, want := range map[string]struct {
		keyType string
		length  int64
	}{"kt:s": {"string", 11}, "kt:h": {"hash", 2}, "kt:l": {"list", 3}, "kt:m": {"set", 2}, "kt:z": {"zset", 2}, "kt:x": {"stream", 1}} {
		got := seen[name]
		if got.Type != want.keyType || got.Length != want.length || got.SizeBytes <= 0 || !got.Printable || (got.TTLMS != nil) != (name == "kt:s") || (got.Preview != nil) != (name == "kt:s") {
			t.Errorf("%s = %+v", name, got)
		}
		if only := k.pages(url.Values{"prefix": {"kt:"}, "type": {want.keyType}}, 50); len(only) != 1 || only[liveKeyID(name)] != 1 {
			t.Errorf("type %s lists %v", want.keyType, only)
		}
	}

	if got := k.read("kt:s", ""); *got.Text != "hello\nworld" || !got.Printable || got.Cut {
		t.Errorf("string = %+v", got)
	}
	if got := k.read("kt:l", ""); len(got.Entries) != 3 || *got.Entries[2].Field != "2" || got.Entries[2].Value != "x" {
		t.Errorf("list = %+v", got.Entries)
	}
	if got := k.read("kt:m", ""); len(got.Entries) != 2 || got.Entries[0].Field != nil {
		t.Errorf("set = %+v", got.Entries)
	}
	if got := k.read("kt:z", ""); *got.Entries[0].Field != "p" || got.Entries[0].Value != "1.5" || got.Entries[1].Value != "inf" {
		t.Errorf("zset = %+v", got.Entries)
	}
	if got := k.read("kt:x", ""); *got.Entries[0].Field != "5-1" || got.Entries[0].Value != `{"f":"1","e":"2","f":"<3>"}` {
		t.Errorf("stream = %+v", got.Entries)
	}

	k.saved("kt:s", setText("bye", "hello\nworld"))
	if v := rdb.Get(ctx, "kt:s").Val(); v != "bye" || rdb.TTL(ctx, "kt:s").Val() < 59*time.Minute {
		t.Errorf("string after edit = %q, ttl %v", v, rdb.TTL(ctx, "kt:s").Val())
	}
	k.saved("kt:h", set("a", "9", "1"), add("c", ""), remove("b"))
	if v := rdb.HGetAll(ctx, "kt:h").Val(); len(v) != 2 || v["a"] != "9" || v["c"] != "" {
		t.Errorf("hash after edit = %v", v)
	}
	k.saved("kt:l", set("1", "Y", "y"), set("2", "z", "x"))
	if v := rdb.LRange(ctx, "kt:l", 0, -1).Val(); fmt.Sprint(v) != "[x Y z]" {
		t.Errorf("list after edit = %v", v)
	}
	k.saved("kt:m", map[string]any{"op": "set", "field": "three"}, remove("one"))
	if v := rdb.SCard(ctx, "kt:m").Val(); v != 2 || !rdb.SIsMember(ctx, "kt:m", "three").Val() {
		t.Errorf("set after edit has %d members", v)
	}
	k.saved("kt:z", set("p", "-inf", "1.5"), set("q", "1e3", "inf"), add("r", "0.1"))
	if v := rdb.ZRangeWithScores(ctx, "kt:z", 0, -1).Val(); len(v) != 3 || !math.IsInf(v[0].Score, -1) || v[1].Score != 0.1 || v[2].Score != 1000 {
		t.Errorf("zset after edit = %v", v)
	}
	if status, out := k.edit("kt:z", set("r", "nan", "0.1")); status != http.StatusBadRequest {
		t.Errorf("NaN: %d %+v", status, out.Error)
	}
	k.saved("kt:x", remove("5-1"))
	if v := rdb.XLen(ctx, "kt:x").Val(); v != 0 {
		t.Errorf("stream after edit has %d entries", v)
	}

	// The string is a hash now: neither changed nor replaced.
	must(t, rdb.Del(ctx, "kt:s").Err())
	must(t, rdb.HSet(ctx, "kt:s", "a", "1").Err())
	if status, out := k.editAs("kt:s", "string", setText("x", "bye")); status != http.StatusConflict {
		t.Errorf("a string that became a hash: %d %+v", status, out.Error)
	}
	must(t, rdb.Del(ctx, "kt:s").Err())
	k.conflict("kt:s", setText("x", "bye"))
	if rdb.Exists(ctx, "kt:s").Val() != 0 {
		t.Error("an edit created the key again")
	}
}

func TestLiveRedisKeysBinaryAndGlobNames(t *testing.T) {
	k := openLiveKeys(t, "kb:")
	ctx, rdb := context.Background(), k.rdb
	binary := "kb:\xff\x00\r\n*"
	must(t, rdb.Set(ctx, binary, "\x00\xfe", 0).Err())
	must(t, rdb.HSet(ctx, "kb:h", "\x01f", "text", "g", "\x02").Err())
	for _, name := range []string{"kb:a*b", "kb:aXb", "kb:a?b", "kb:a[X]b", `kb:a\b`, "kb:a^b"} {
		must(t, rdb.Set(ctx, name, "v", 0).Err())
	}
	for query, want := range map[string]string{"a*b": "kb:a*b", "a?b": "kb:a?b", "a[X]b": "kb:a[X]b", `a\b`: `kb:a\b`, "aXb": "kb:aXb"} {
		for _, values := range []url.Values{{"prefix": {"kb:" + query}}, {"q": {query}}, {"prefix": {"kb:"}, "q": {"b:" + query}}} {
			if got := k.pages(values, 50); len(got) != 1 || got[liveKeyID(want)] != 1 {
				t.Errorf("%v finds %v", values, got)
			}
		}
	}
	got := k.read(binary, "")
	if got.Key.Printable || got.Key.Name != `"kb:\xff\x00\r\n*"` || got.Printable || *got.Text != `"\x00\xfe"` {
		t.Errorf("binary = %+v", got)
	}
	for _, entry := range k.read("kb:h", "").Entries {
		if entry.Printable {
			t.Errorf("entry = %+v", entry)
		}
	}
	// The escaped form is not the value.
	k.conflict(binary, setText("x", `"\x00\xfe"`))
	if status, out := k.call(http.MethodDelete, "", fmt.Sprintf(`{"ids":[%q],"owner_password":%q}`, liveKeyID(binary), liveOwnerPassword)); status != http.StatusOK || out.Deleted != 1 || rdb.Exists(ctx, binary).Val() != 0 {
		t.Errorf("delete binary: %d %+v", status, out)
	}
}

func TestLiveRedisKeysPagingGroupsAndDelete(t *testing.T) {
	k := openLiveKeys(t, "kp:")
	ctx, rdb := context.Background(), k.rdb
	const total = 5000
	ids, names := make([]string, 0, total), make([]string, 0, total)
	pipe := rdb.Pipeline()
	for i := range total {
		name := fmt.Sprintf("kp:%s:%d:%d", []string{"cart", "session"}[i%2], i%50, i)
		ids, names = append(ids, liveKeyID(name)), append(names, name)
		pipe.Set(ctx, name, i, 0)
	}
	_, err := pipe.Exec(ctx)
	must(t, err)

	for _, tc := range []struct {
		query url.Values
		limit int
	}{
		{url.Values{}, 50}, {url.Values{}, 200}, {url.Values{"prefix": {"kp:"}}, 200}, {url.Values{"q": {"kp:"}, "type": {"string"}}, 50},
	} {
		seen := k.pages(tc.query, tc.limit)
		for _, id := range ids {
			if seen[id] == 0 {
				t.Fatalf("%v, limit %d: a key is missing (%d of %d)", tc.query, tc.limit, len(seen), total)
			}
		}
	}
	if seen := k.pages(url.Values{"prefix": {"kp:cart:0:"}}, 7); len(seen) != 100 {
		t.Fatalf("limit 7 found %d of 100", len(seen))
	}

	// In a small database the pages follow the names, and show each one once.
	want := slices.Clone(names)
	slices.Sort(want)
	for i, id := range k.listed(url.Values{"prefix": {"kp:"}}, 200) {
		if i >= total || id != liveKeyID(want[i]) {
			t.Fatalf("key %d is out of order", i)
		}
	}

	_, groups := k.call(http.MethodGet, "/groups?prefix=kp:", "")
	if len(groups.Groups) != 2 || groups.Groups[0].Prefix != "kp:cart:" || groups.Groups[0].Count != total/2 || !groups.Groups[0].Deeper || !groups.Complete || groups.Scanned != groups.DBSize {
		t.Fatalf("groups = %+v", groups)
	}
	_, groups = k.call(http.MethodGet, "/groups?prefix=kp:cart:0:", "")
	if len(groups.Groups) != 0 || groups.Single != 100 {
		t.Fatalf("leaf = %+v", groups)
	}

	body, _ := json.Marshal(map[string]any{"ids": ids[:500], "owner_password": liveOwnerPassword})
	if status, out := k.call(http.MethodDelete, "", string(body)); status != http.StatusOK || out.Deleted != 500 {
		t.Fatalf("delete: %d %+v", status, out)
	}
	if status, out := k.call(http.MethodDelete, "", string(body)); status != http.StatusOK || out.Deleted != 0 {
		t.Fatalf("delete again: %d %+v", status, out)
	}
	if left := k.pages(url.Values{"prefix": {"kp:"}}, 200); len(left) != total-500 {
		t.Fatalf("%d keys left", len(left))
	}
}

// One key per page needs the smallest steps, and the cursor has to remember the
// names already shown whenever two keys share a slot of the key table.
func TestLiveRedisKeysOnePerPage(t *testing.T) {
	svc, addr := openLiveRedis(t)
	k := newLiveKeys(t, svc, addr, "k1:")
	ctx, cancel := context.WithTimeout(context.Background(), behaviorTimeout)
	defer cancel()
	// In a table of 32,768 slots about 15 pairs of them share one, so that none does never happens.
	const total = 1000
	pipe := k.rdb.Pipeline()
	for i := range total {
		pipe.Set(ctx, fmt.Sprintf("k1:one:%d", i), "", 0)
	}
	// Enough others that Redgres does not read and sort all names.
	for i := range 20_000 {
		pipe.Set(ctx, fmt.Sprintf("k1:other:%d", i), "", 0)
	}
	_, err := pipe.Exec(ctx)
	must(t, err)
	seen, inside := map[string]bool{}, 0
	for cursor, page := "", 0; page == 0 || cursor != ""; page++ {
		if page > 10*total {
			t.Fatal("paging does not end")
		}
		got, err := svc.ListKeys(ctx, redisadmin.KeyFilter{Prefix: "k1:one:"}, cursor, 1)
		must(t, err)
		if len(got.Keys) > 1 {
			t.Fatalf("page of %d keys", len(got.Keys))
		}
		for _, key := range got.Keys {
			seen[key.Name] = true
		}
		if cursor = got.Cursor; len(cursor) > 23 {
			inside++
		}
	}
	for i := range total {
		if !seen[fmt.Sprintf("k1:one:%d", i)] {
			t.Fatalf("k1:one:%d is missing", i)
		}
	}
	if inside == 0 {
		t.Fatal("no page ended inside a step")
	}
	t.Logf("%d pages ended inside a step", inside)
}

func TestLiveRedisKeysLargeScanIsBounded(t *testing.T) {
	k := openLiveKeys(t, "kl:")
	ctx := context.Background()
	for i := 0; i < 30_000; i += 5000 {
		pipe := k.rdb.Pipeline()
		for n := i; n < i+5000; n++ {
			pipe.Set(ctx, fmt.Sprintf("kl:%d:x", n), "", 0)
		}
		_, err := pipe.Exec(ctx)
		must(t, err)
	}
	_, groups := k.call(http.MethodGet, "/groups?prefix=kl:", "")
	if groups.Complete || groups.Scanned != 20_000 || len(groups.Groups) != 200 || groups.DBSize < 30_000 {
		t.Fatalf("complete %v scanned %d groups %d size %d", groups.Complete, groups.Scanned, len(groups.Groups), groups.DBSize)
	}
	if found := k.pages(url.Values{"prefix": {"kl:1"}}, 200); len(found) != 11_111 {
		t.Fatalf("found %d of 11111 keys", len(found))
	}
	_, page := k.call(http.MethodGet, "?q=nothing-has-this", "")
	if len(page.Keys) != 0 || page.Cursor == "" {
		t.Fatalf("one request read everything: %d keys, cursor %q", len(page.Keys), page.Cursor)
	}
}

func TestLiveRedisKeysLargeValues(t *testing.T) {
	k := openLiveKeys(t, "kv:")
	ctx, rdb := context.Background(), k.rdb
	must(t, rdb.Set(ctx, "kv:big", strings.Repeat("✓", 200_000), 0).Err())
	if got := k.read("kv:big", ""); !got.Cut || !got.Printable || len(*got.Text) > 256<<10 || len(*got.Text) < 256<<10-3 || got.Key.Length != 600_000 {
		t.Errorf("big string: cut %v printable %v, %d bytes", got.Cut, got.Printable, len(*got.Text))
	}
	k.conflict("kv:big", setText("x", "✓"))

	// 300 short entries stay in the compact form, the others do not.
	for name, value := range map[string]string{"kv:compact": "v", "kv:table": strings.Repeat("v", 100)} {
		pipe := rdb.Pipeline()
		for i := range 300 {
			pipe.HSet(ctx, name, fmt.Sprintf("f%d", i), value)
			pipe.SAdd(ctx, name+":set", fmt.Sprintf("%d%s", i, value[1:]))
			pipe.ZAdd(ctx, name+":zset", redis.Z{Score: float64(i), Member: fmt.Sprint(i, value)})
			pipe.RPush(ctx, name+":list", fmt.Sprint(i, value))
			pipe.XAdd(ctx, &redis.XAddArgs{Stream: name + ":stream", Values: []string{"n", fmt.Sprint(i)}})
		}
		_, err := pipe.Exec(ctx)
		must(t, err)
		for _, key := range []string{name, name + ":set", name + ":zset", name + ":list", name + ":stream"} {
			seen, pages := map[string]bool{}, 0
			for cursor := ""; pages == 0 || cursor != ""; pages++ {
				got := k.read(key, cursor)
				if len(got.Entries) > 100 || pages > 50 {
					t.Fatalf("%s: page %d with %d entries", key, pages, len(got.Entries))
				}
				for _, entry := range got.Entries {
					if entry.Field != nil {
						seen[*entry.Field] = true
					} else {
						seen[entry.Value] = true
					}
				}
				cursor = got.Cursor
			}
			if len(seen) != 300 {
				t.Errorf("%s: %d entries of 300 in %d pages", key, len(seen), pages)
			}
		}
	}
	must(t, rdb.HSet(ctx, "kv:cut", "a", strings.Repeat("x", 9000)).Err())
	if got := k.read("kv:cut", "").Entries[0]; !got.Cut || len(got.Value) != 8192 {
		t.Errorf("entry: cut %v, %d bytes", got.Cut, len(got.Value))
	}
}

// One entry may be 512 MB. Redgres stops taking it in, shows what comes before
// it and goes on working.
func TestLiveRedisKeysOneHugeEntry(t *testing.T) {
	k := openLiveKeys(t, "kx:")
	ctx, rdb := context.Background(), k.rdb
	huge := strings.Repeat("x", 20<<20)
	must(t, rdb.RPush(ctx, "kx:list", "a", "b", huge, "c").Err())
	must(t, rdb.HSet(ctx, "kx:hash", "small", "1", "huge", huge).Err())
	must(t, rdb.HSet(ctx, "kx:alone", "huge", huge).Err())
	must(t, rdb.XAdd(ctx, &redis.XAddArgs{Stream: "kx:stream", Values: []string{"n", huge}}).Err())

	first := k.read("kx:list", "")
	if len(first.Entries) != 2 || first.Entries[1].Value != "b" || first.Cursor == "" {
		t.Fatalf("list: %d entries, cursor %q", len(first.Entries), first.Cursor)
	}
	for name, cursor := range map[string]string{"kx:list": first.Cursor, "kx:alone": "", "kx:stream": ""} {
		status, out := k.call(http.MethodGet, "/value?"+url.Values{"id": {liveKeyID(name)}, "cursor": {cursor}}.Encode(), "")
		if status != http.StatusConflict || out.Error.Message != "The next entry of this key is too large: over 16 MB, or about 200,000 fields. Redgres does not load it." {
			t.Errorf("%s: %d %+v", name, status, out.Error)
		}
	}
	// The connection that was given up must not disturb the ones after it.
	for range 20 {
		if got := k.read("kx:list", ""); len(got.Entries) != 2 {
			t.Fatalf("list again: %d entries", len(got.Entries))
		}
	}
	k.saved("kx:hash", set("small", "2", "1"))
	k.saved("kx:list", set("3", "d", "c"))
	if status, out := k.edit("kx:hash", set("small", "3", "2"), set("huge", "y", "x")); status != http.StatusConflict || !strings.HasSuffix(out.Error.Message, "Nothing was saved.") {
		t.Errorf("change of the huge field: %d %+v", status, out.Error)
	}
	if got := rdb.HGet(ctx, "kx:hash", "small").Val(); got != "2" {
		t.Errorf("small = %q", got)
	}
	// Redis announces the length first; the memory for it must not be set aside.
	if got := allocated(func() { k.read("kx:list", "") }); got > 24<<20 {
		t.Errorf("reading past the large entry took %d MiB", got>>20)
	}
	k.saved("kx:hash", remove("huge"))
	if got := k.read("kx:hash", ""); len(got.Entries) != 1 {
		t.Errorf("hash after removing the huge field: %+v", got.Entries)
	}
}

// An entry of a stream can have millions of fields that are tiny on their own.
func TestLiveRedisKeysOneEntryWithManyFields(t *testing.T) {
	k := openLiveKeys(t, "kf:")
	ctx, rdb := context.Background(), k.rdb
	fields := make([]string, 0, 600_000)
	for range 300_000 {
		fields = append(fields, "f", "v")
	}
	must(t, rdb.XAdd(ctx, &redis.XAddArgs{Stream: "kf:s", ID: "1-0", Values: []string{"n", "1"}}).Err())
	must(t, rdb.XAdd(ctx, &redis.XAddArgs{Stream: "kf:s", ID: "2-0", Values: fields}).Err())
	fields = nil

	first := k.read("kf:s", "")
	if len(first.Entries) != 1 || first.Cursor == "" {
		t.Fatalf("%d entries, cursor %q", len(first.Entries), first.Cursor)
	}
	if got := allocated(func() {
		status, out := k.call(http.MethodGet, "/value?"+url.Values{"id": {liveKeyID("kf:s")}, "cursor": {first.Cursor}}.Encode(), "")
		if status != http.StatusConflict || !strings.Contains(out.Error.Message, "200,000 fields") {
			t.Errorf("the entry: %d %+v", status, out.Error)
		}
	}); got > 24<<20 {
		t.Errorf("refusing the entry took %d MiB", got>>20)
	}
}

// Names that fit one by one, but not all at once.
func TestLiveRedisKeysManyLongNames(t *testing.T) {
	k := openLiveKeys(t, "km:")
	ctx, rdb := context.Background(), k.rdb
	pipe := rdb.Pipeline()
	for i := range 1200 {
		pipe.Set(ctx, fmt.Sprintf("km:%04d%s", i, strings.Repeat("n", 20_000)), "x", 0)
	}
	_, err := pipe.Exec(ctx)
	must(t, err)
	if status, out := k.call(http.MethodGet, "/groups?prefix=km:", ""); status != http.StatusOK {
		t.Errorf("groups: %d %+v", status, out.Error)
	}
	if found := k.pages(url.Values{"prefix": {"km:"}}, 200); len(found) != 1200 {
		t.Errorf("the list has %d of 1200 keys", len(found))
	}
}

// A user may create such a key below its own prefix. Everything else must stay
// within reach.
func TestLiveRedisKeysOneHugeName(t *testing.T) {
	k := openLiveKeys(t, "kn:")
	ctx, rdb := context.Background(), k.rdb
	must(t, rdb.Set(ctx, "kn:ok:1", "x", 0).Err())
	must(t, rdb.Set(ctx, "kn:big:"+strings.Repeat("n", 17<<20), "x", 0).Err())
	const message = "Some of these keys have names too long to list. Redgres takes in at most 16 MB of names at once. Search for a prefix that leaves them out."
	for _, path := range []string{"?prefix=kn:", "/groups?prefix=kn:"} {
		if status, out := k.call(http.MethodGet, path, ""); status != http.StatusConflict || out.Error.Message != message {
			t.Errorf("%s: %d %+v", path, status, out.Error)
		}
	}
	if found := k.pages(url.Values{"prefix": {"kn:ok:"}}, 10); len(found) != 1 {
		t.Errorf("another prefix: %v", found)
	}
}

func TestLiveRedisKeysKeepExpiry(t *testing.T) {
	k := openLiveKeys(t, "ke:")
	ctx, rdb := context.Background(), k.rdb
	must(t, rdb.HSet(ctx, "ke:h", "a", "1", "b", "2").Err())
	must(t, rdb.HExpire(ctx, "ke:h", time.Hour, "a").Err())
	must(t, rdb.Expire(ctx, "ke:h", 2*time.Hour).Err())
	k.saved("ke:h", set("a", "9", "1"), set("b", "8", "2"))
	if ttl := rdb.HTTL(ctx, "ke:h", "a", "b").Val(); ttl[0] < 3500 || ttl[1] != -1 {
		t.Errorf("field expiry = %v", ttl)
	}
	if v := rdb.HMGet(ctx, "ke:h", "a", "b").Val(); fmt.Sprint(v) != "[9 8]" || rdb.TTL(ctx, "ke:h").Val() < 119*time.Minute {
		t.Errorf("hash = %v, ttl %v", v, rdb.TTL(ctx, "ke:h").Val())
	}

	// Replacing the only field must not make a new key without an expiry.
	must(t, rdb.HSet(ctx, "ke:one", "a", "1").Err())
	must(t, rdb.Expire(ctx, "ke:one", time.Hour).Err())
	if out := k.saved("ke:one", remove("a"), add("b", "1")); !out.Exists || rdb.TTL(ctx, "ke:one").Val() < 59*time.Minute {
		t.Errorf("exists %v, ttl %v", out.Exists, rdb.TTL(ctx, "ke:one").Val())
	}
	if out := k.saved("ke:one", remove("b")); out.Exists || rdb.Exists(ctx, "ke:one").Val() != 0 {
		t.Error("the key outlived its last entry")
	}

	expiry := func(ttl string) (int, liveKeyAnswer) {
		return k.call(http.MethodPatch, "/expiry", fmt.Sprintf(`{"id":%q,"owner_password":%q,"ttl_seconds":%s}`, liveKeyID("ke:h"), liveOwnerPassword, ttl))
	}
	if status, out := expiry("60"); status != http.StatusOK || *out.TTLMS != 60_000 || rdb.TTL(ctx, "ke:h").Val() > time.Minute {
		t.Errorf("set expiry: %d %+v", status, out)
	}
	if status, _ := expiry("3153600000"); status != http.StatusOK || *k.read("ke:h", "").Key.TTLMS < 3153599990000 {
		t.Errorf("a hundred years: %d", status)
	}
	if status, out := expiry("null"); status != http.StatusOK || out.TTLMS != nil || rdb.TTL(ctx, "ke:h").Val() != -1 {
		t.Errorf("clear expiry: %d", status)
	}
	must(t, rdb.Do(ctx, "PEXPIREAT", "ke:h", "253402300799000").Err())
	if got := k.read("ke:h", "").Key.TTLMS; got == nil || *got < 1e14 {
		t.Errorf("far expiry = %v", got)
	}
	must(t, rdb.Del(ctx, "ke:h").Err())
	if status, _ := expiry("60"); status != http.StatusConflict {
		t.Errorf("expiry of a gone key: %d", status)
	}
}

func TestLiveRedisKeysChangedMeanwhile(t *testing.T) {
	k := openLiveKeys(t, "kc:")
	ctx, rdb := context.Background(), k.rdb
	must(t, rdb.HSet(ctx, "kc:h", "a", "1", "b", "2").Err())
	must(t, rdb.RPush(ctx, "kc:l", "x", "y").Err())
	k.read("kc:h", "")
	k.read("kc:l", "")
	must(t, rdb.HSet(ctx, "kc:h", "b", "other").Err())
	must(t, rdb.LPush(ctx, "kc:l", "w").Err())
	k.conflict("kc:h", set("a", "9", "1"), set("b", "9", "2"))
	if v := rdb.HGet(ctx, "kc:h", "a").Val(); v != "1" {
		t.Errorf("half of the changes were saved: a = %q", v)
	}
	k.conflict("kc:l", set("0", "X", "x"))
	// The same member is in the new key, but it is another kind of key.
	must(t, rdb.Del(ctx, "kc:h").Err())
	must(t, rdb.SAdd(ctx, "kc:h", "a", "b").Err())
	if status, out := k.editAs("kc:h", "hash", remove("a")); status != http.StatusConflict || rdb.SCard(ctx, "kc:h").Val() != 2 {
		t.Errorf("a replaced key: %d %+v", status, out.Error)
	}
	if v := rdb.LRange(ctx, "kc:l", 0, -1).Val(); fmt.Sprint(v) != "[w x y]" {
		t.Errorf("list = %v", v)
	}
}

// The service is called directly so that another client writes after the reads
// and before EXEC. A busy writer hits that gap on some of the edits; how many
// edits that takes depends on the machine, so they go on until it happened.
func TestLiveRedisKeysWatchCatchesARace(t *testing.T) {
	svc, addr := openLiveRedis(t)
	k := newLiveKeys(t, svc, addr, "kr:")
	ctx, cancel := context.WithTimeout(context.Background(), behaviorTimeout)
	defer cancel()
	must(t, k.rdb.HSet(ctx, "kr:h", "a", "0", "n", "0").Err())
	stop, stopped := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(stopped)
		for {
			select {
			case <-stop:
				return
			default:
				_ = k.rdb.HIncrBy(ctx, "kr:h", "n", 1).Err()
				time.Sleep(10 * time.Millisecond)
			}
		}
	}()
	field, saved, refused, edits := "a", 0, 0, 0
	for start := time.Now(); edits < 100 || (refused < 3 && time.Since(start) < 20*time.Second); edits++ {
		i := edits
		value, expected := fmt.Sprint(i+1), fmt.Sprint(saved)
		_, err := svc.EditKey(ctx, "kr:h", "hash", []redisadmin.KeyChange{{Op: "set", Field: &field, Value: &value, Expected: &expected}})
		if err == nil {
			saved = i + 1
		} else if refused++; !errors.Is(err, redisadmin.ErrConflict) {
			t.Errorf("edit %d: %v", i, err)
			break
		}
	}
	close(stop)
	<-stopped
	value, expected := "last", fmt.Sprint(saved)
	if got := k.rdb.HGet(ctx, "kr:h", "a").Val(); got != fmt.Sprint(saved) {
		t.Fatalf("a = %s, last saved %d", got, saved)
	}
	if _, err := svc.EditKey(ctx, "kr:h", "hash", []redisadmin.KeyChange{{Op: "set", Field: &field, Value: &value, Expected: &expected}}); err != nil {
		t.Fatalf("edit without another writer: %v", err)
	}
	if refused == 0 {
		t.Fatal("no edit met another write; WATCH was not exercised")
	}
	t.Logf("%d of %d edits were refused", refused, edits)
}

func TestLiveRedisKeysRestrictedAdmin(t *testing.T) {
	k := openLiveKeys(t, "ka:")
	_, addr := openLiveRedis(t)
	ctx, rdb := context.Background(), k.rdb
	must(t, rdb.HSet(ctx, "ka:h", "a", "1").Err())
	must(t, rdb.HSet(ctx, "other:h", "a", "1").Err())
	t.Cleanup(func() { _ = rdb.Del(ctx, "other:h").Err(); _ = rdb.ACLDelUser(ctx, "keys_limited").Err() })
	const denied = "Redis does not allow this for the administrative user of Redgres."
	for name, tc := range map[string]struct {
		rules             []string
		groups, read      int
		edit, expiry, del int
	}{
		"read only":       {[]string{"~*", "+@read", "+info", "+@connection", "+@transaction", "+memory|usage"}, 200, 200, 403, 403, 403},
		"no size":         {[]string{"~*", "+@all", "-dbsize"}, 403, 200, 200, 200, 200},
		"no scan":         {[]string{"~*", "+@all", "-scan"}, 403, 200, 200, 200, 200},
		"no value":        {[]string{"~*", "+@all", "-hscan", "-hset"}, 200, 403, 403, 200, 200},
		"no transactions": {[]string{"~*", "+@all", "-multi"}, 200, 200, 403, 403, 403},
		"other keys":      {[]string{"~other:*", "+@all"}, 200, 403, 403, 403, 403},
	} {
		t.Run(name, func(t *testing.T) {
			must(t, rdb.HSet(ctx, "ka:h", "a", "1").Err())
			must(t, rdb.ACLSetUser(ctx, "keys_limited", append([]string{"reset", "on", ">limited-pass"}, tc.rules...)...).Err())
			svc := openLiveRedisAs(t, addr, "keys_limited", "limited-pass")
			limited := newLiveKeys(t, svc, addr, "ka:none:")
			check := func(what string, want int, status int, out liveKeyAnswer) {
				t.Helper()
				if status != want || (want == http.StatusForbidden && out.Error.Message != denied) {
					t.Errorf("%s: %d %+v, want %d", what, status, out.Error, want)
				}
			}
			status, out := limited.call(http.MethodGet, "/groups", "")
			check("groups", tc.groups, status, out)
			if name == "no size" {
				status, out = limited.call(http.MethodGet, "?prefix=ka:", "")
				check("list", http.StatusOK, status, out)
			}
			status, out = limited.call(http.MethodGet, "/value?id="+liveKeyID("ka:h"), "")
			check("read", tc.read, status, out)
			status, out = limited.edit("ka:h", set("a", "2", "1"))
			check("edit", tc.edit, status, out)
			if got := rdb.HGet(ctx, "ka:h", "a").Val(); (got == "2") != (tc.edit == 200) {
				t.Errorf("a = %q after status %d", got, status)
			}
			status, out = limited.call(http.MethodPatch, "/expiry", fmt.Sprintf(`{"id":%q,"owner_password":%q,"ttl_seconds":60}`, liveKeyID("ka:h"), liveOwnerPassword))
			check("expiry", tc.expiry, status, out)
			status, out = limited.call(http.MethodDelete, "", fmt.Sprintf(`{"ids":[%q],"owner_password":%q}`, liveKeyID("ka:h"), liveOwnerPassword))
			check("delete", tc.del, status, out)
			if gone := rdb.Exists(ctx, "ka:h").Val() == 0; gone != (tc.del == 200) {
				t.Errorf("gone = %v after status %d", gone, status)
			}
		})
	}
}

// A full Redis refuses writes. That is not an outage, and nothing is saved.
func TestLiveRedisKeysOutOfMemory(t *testing.T) {
	k := openLiveKeys(t, "ko:")
	ctx, rdb := context.Background(), k.rdb
	must(t, rdb.Set(ctx, "ko:s", "a", 0).Err())
	old := rdb.ConfigGet(ctx, "maxmemory").Val()["maxmemory"]
	must(t, rdb.ConfigSet(ctx, "maxmemory", "1").Err())
	defer func() { must(t, rdb.ConfigSet(ctx, "maxmemory", old).Err()) }()
	status, out := k.edit("ko:s", setText("b", "a"))
	if status != http.StatusServiceUnavailable || out.Error.Message != "Redis refused the change. Nothing was saved." || rdb.Get(ctx, "ko:s").Val() != "a" {
		t.Errorf("full: %d %+v", status, out.Error)
	}
}
