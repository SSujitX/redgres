package redisadmin

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"
)

func text(s string) *string { return &s }

func stringKeys(names ...string) map[string]*MemoryKey {
	out := map[string]*MemoryKey{}
	for _, name := range names {
		out[name] = &MemoryKey{Type: TypeString, Text: "v"}
	}
	return out
}

func keyService(keys map[string]*MemoryKey) (*Service, *MemoryClient) {
	mem := &MemoryClient{MemoryKeys: MemoryKeys{Keys: keys}, Size: int64(len(keys))}
	return NewService(mem), mem
}

// allKeys reads every page and returns the names in order.
func allKeys(t *testing.T, svc *Service, filter KeyFilter, limit int) []string {
	t.Helper()
	names := pagedKeys(t, svc, filter, limit)
	slices.Sort(names)
	return names
}

func pagedKeys(t *testing.T, svc *Service, filter KeyFilter, limit int) []string {
	t.Helper()
	names, cursor := []string{}, ""
	for page := 0; ; page++ {
		if page > 10_000 {
			t.Fatal("paging does not end")
		}
		got, err := svc.ListKeys(context.Background(), filter, cursor, limit)
		if err != nil {
			t.Fatal(err)
		}
		if len(got.Keys) > limit {
			t.Fatalf("page holds %d keys, limit %d", len(got.Keys), limit)
		}
		for _, key := range got.Keys {
			names = append(names, key.Name)
		}
		if cursor = got.Cursor; cursor == "" {
			break
		}
	}
	return names
}

func TestKeyPagesLoseNothingWhenAStepReturnsMoreThanAPage(t *testing.T) {
	names := make([]string, 0, 700)
	for i := range 700 {
		names = append(names, fmt.Sprintf("app:%04d", i))
	}
	slices.Sort(names)
	for _, bucket := range []int{1, 3, 64, 500} {
		for _, limit := range []int{1, 7, 50, 200} {
			for _, filter := range []KeyFilter{{}, {Prefix: "app:"}} {
				svc, mem := keyService(stringKeys(names...))
				mem.Bucket = bucket
				if got := pagedKeys(t, svc, filter, limit); !slices.Equal(got, names) {
					t.Fatalf("sorted, bucket %d, limit %d, filter %+v: %d keys, want %d in order", bucket, limit, filter, len(got), len(names))
				}
				mem.Size = maxScannedKeys + 1
				if got := allKeys(t, svc, filter, limit); !slices.Equal(got, names) {
					t.Fatalf("bucket %d, limit %d, filter %+v: %d keys, want %d", bucket, limit, filter, len(got), len(names))
				}
			}
		}
	}
}

// What is deleted between two pages must not hide what is left.
func TestSortedKeyPagesSurviveDeletedKeys(t *testing.T) {
	const total = 40
	names := make([]string, 0, total)
	for i := range total {
		names = append(names, fmt.Sprintf("k%02d", i))
	}
	for name, gone := range map[string][]string{
		"the last one shown": names[19:20],
		"the end of a page":  names[12:20],
		"a whole page":       names[10:20],
		"the page before":    names[0:10],
		"everything shown":   names[0:20],
		"the next page":      names[20:30],
	} {
		svc, mem := keyService(stringKeys(names...))
		ctx := context.Background()
		first, err := svc.ListKeys(ctx, KeyFilter{}, "", 10)
		if err != nil {
			t.Fatal(err)
		}
		second, err := svc.ListKeys(ctx, KeyFilter{}, first.Cursor, 10)
		if err != nil {
			t.Fatal(err)
		}
		if len(first.Keys) != 10 || first.Keys[0].Name != "k00" || len(second.Keys) != 10 || second.Keys[9].Name != "k19" {
			t.Fatalf("%s: pages %+v %+v", name, first.Keys, second.Keys)
		}
		for _, key := range gone {
			delete(mem.Keys, key)
		}
		seen := map[string]bool{}
		for cursor := second.Cursor; cursor != ""; {
			page, err := svc.ListKeys(ctx, KeyFilter{}, cursor, 10)
			if err != nil {
				t.Fatal(err)
			}
			for _, key := range page.Keys {
				seen[key.Name] = true
			}
			cursor = page.Cursor
		}
		for _, key := range names[20:] {
			if !seen[key] && !slices.Contains(gone, key) {
				t.Errorf("%s: %s is missing", name, key)
			}
		}
	}
}

// Names that cannot be sorted in one request are still all listed.
func TestSortedKeyPagesGiveWayWhenThereIsTooMuch(t *testing.T) {
	names := make([]string, 0, 9)
	for i := range 9 {
		names = append(names, strings.Repeat(string(rune('a'+i)), maxSortedBytes/8))
	}
	svc, mem := keyService(stringKeys(names...))
	if got := allKeys(t, svc, KeyFilter{}, 2); !slices.Equal(got, names) {
		t.Fatalf("long names: %d of %d", len(got), len(names))
	}
	page, err := svc.ListKeys(context.Background(), KeyFilter{}, "", 2)
	if err != nil {
		t.Fatal(err)
	}
	if pos, err := decodeKeyCursor(page.Cursor, KeyFilter{}); err != nil || pos.sorted {
		t.Fatalf("more than %d bytes of names were sorted (%v)", maxSortedBytes, err)
	}

	svc, mem = keyService(stringKeys("a", "b", "c"))
	first, err := svc.ListKeys(context.Background(), KeyFilter{}, "", 1)
	if err != nil || first.Cursor == "" {
		t.Fatalf("%+v %v", first, err)
	}
	for i := range (maxSortedSteps + 1) * scanStep {
		mem.Keys[fmt.Sprintf("new:%d", i)] = &MemoryKey{Type: TypeString}
	}
	if _, err := svc.ListKeys(context.Background(), KeyFilter{}, first.Cursor, 1); !errors.Is(err, ErrInvalidCursor) {
		t.Fatalf("a database that grew too large: %v", err)
	}
}

type repeatingClient struct{ *MemoryClient }

func (c repeatingClient) ScanKeys(ctx context.Context, cursor uint64, pattern, keyType string, count int64) ([]string, uint64, error) {
	names, next, err := c.MemoryClient.ScanKeys(ctx, cursor, pattern, keyType, count)
	return append(names, names...), next, err
}

// SCAN may name a key twice.
func TestSortedKeyPagesShowAKeyOnce(t *testing.T) {
	_, mem := keyService(stringKeys("a", "b", "c", "d", "e"))
	got := pagedKeys(t, NewService(repeatingClient{mem}), KeyFilter{}, 2)
	if !slices.Equal(got, []string{"a", "b", "c", "d", "e"}) {
		t.Fatalf("keys = %q", got)
	}
}

func TestKeyPagesDoNotNeedTheSize(t *testing.T) {
	svc, mem := keyService(stringKeys("a", "b", "c"))
	mem.DBSizeErr = errors.New("NOPERM this user has no permissions to run the 'dbsize' command")
	if got := allKeys(t, svc, KeyFilter{}, 1); len(got) != 3 {
		t.Fatalf("keys = %q", got)
	}
}

func TestKeyPageStaysBoundedWhenNothingMatches(t *testing.T) {
	names := make([]string, 0, 30_000)
	for i := range 30_000 {
		names = append(names, fmt.Sprintf("k%d", i))
	}
	svc, mem := keyService(stringKeys(names...))
	page, err := svc.ListKeys(context.Background(), KeyFilter{Query: "absent"}, "", 50)
	if err != nil || len(page.Keys) != 0 || page.Cursor == "" {
		t.Fatalf("page = %+v, %v", page, err)
	}
	// 50, 100, 200, 400 and 800 keys, then 1,000 at a time and the rest.
	if mem.Scans != 24 {
		t.Fatalf("scans = %d", mem.Scans)
	}
}

func TestKeyFilterTreatsGlobCharactersAsText(t *testing.T) {
	svc, _ := keyService(stringKeys(`a*b:1`, `aXb:1`, `a?b:1`, `a[x]b:1`, `axb:1`, `a\b:1`, `ab:front:1`))
	for _, tc := range []struct {
		filter KeyFilter
		want   []string
	}{
		{KeyFilter{Prefix: `a*b`}, []string{`a*b:1`}},
		{KeyFilter{Prefix: `a?b`}, []string{`a?b:1`}},
		{KeyFilter{Query: `[x]`}, []string{`a[x]b:1`}},
		{KeyFilter{Query: `\`}, []string{`a\b:1`}},
		{KeyFilter{Prefix: `ab:fr`, Query: `b:f`}, []string{`ab:front:1`}},
		{KeyFilter{Prefix: `ab:fr`, Query: `front`}, []string{`ab:front:1`}},
		{KeyFilter{Prefix: `ab:fr`, Query: `t:1`}, []string{`ab:front:1`}},
		{KeyFilter{Type: TypeHash}, []string{}},
	} {
		if got := allKeys(t, svc, tc.filter, 50); !slices.Equal(got, tc.want) {
			t.Errorf("%+v = %q, want %q", tc.filter, got, tc.want)
		}
	}
	if _, err := svc.ListKeys(context.Background(), KeyFilter{Type: "module"}, "", 50); !errors.Is(err, ErrInvalidKeyFilter) {
		t.Fatalf("unknown type: %v", err)
	}
}

func TestKeyCursorIsStrict(t *testing.T) {
	names := make([]string, 0, 300)
	for i := range 300 {
		names = append(names, fmt.Sprintf("k%d", i))
	}
	svc, mem := keyService(stringKeys(names...))
	sorted, err := svc.ListKeys(context.Background(), KeyFilter{}, "", 10)
	if err != nil || sorted.Cursor == "" {
		t.Fatalf("first sorted page: %+v %v", sorted, err)
	}
	mem.Size = maxScannedKeys + 1
	page, err := svc.ListKeys(context.Background(), KeyFilter{}, "", 10)
	if err != nil || page.Cursor == "" {
		t.Fatalf("first page: %+v %v", page, err)
	}
	if strings.Contains(page.Cursor+sorted.Cursor, "=") || page.Cursor == sorted.Cursor {
		t.Fatalf("cursors: %q %q", page.Cursor, sorted.Cursor)
	}
	before := mem.Scans
	for name, tc := range map[string]struct {
		cursor string
		filter KeyFilter
	}{
		"other filter":         {page.Cursor, KeyFilter{Query: "k1"}},
		"sorted, other filter": {sorted.Cursor, KeyFilter{Query: "k1"}},
		"sorted, no name":      {(&keyCursor{sorted: true, open: true}).encode(KeyFilter{}), KeyFilter{}},
		"sorted, cut":          {cursorEncoding.EncodeToString(append(binary.BigEndian.AppendUint64([]byte{sortedCursorVersion}, KeyFilter{}.hash()), make([]byte, 12)...)), KeyFilter{}},
		"not base64":           {"!!", KeyFilter{}},
		"short":                {page.Cursor[:8], KeyFilter{}},
		"line break":           {page.Cursor + "\n", KeyFilter{}},
		"a number":             {"17", KeyFilter{}},
		"too long":             {strings.Repeat("A", maxCursorLen+1), KeyFilter{}},
		"start":                {(&keyCursor{open: true}).encode(KeyFilter{}), KeyFilter{}},
		"value cursor":         {(&entryCursor{scan: 1, open: true}).encode("k1", TypeHash), KeyFilter{}},
	} {
		if _, err := svc.ListKeys(context.Background(), tc.filter, tc.cursor, 10); !errors.Is(err, ErrInvalidCursor) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if mem.Scans != before {
		t.Fatal("a refused cursor reached Redis")
	}
}

func TestKeyGroups(t *testing.T) {
	svc, _ := keyService(stringKeys("shop:cart:1", "shop:cart:2", "shop:x", "user:1", "plain", "other", ":odd", "user:"))
	got, err := svc.KeyGroups(context.Background(), "")
	if err != nil {
		t.Fatal(err)
	}
	want := []KeyGroup{{"shop:", 3, true}, {"user:", 2, false}, {":", 1, false}}
	if !slices.Equal(got.Groups, want) || got.Single != 2 || !got.Complete || got.Scanned != 8 || got.DBSize != 8 {
		t.Fatalf("groups = %+v", got)
	}
	got, err = svc.KeyGroups(context.Background(), "shop:")
	if err != nil || !slices.Equal(got.Groups, []KeyGroup{{"shop:cart:", 2, false}}) || got.Single != 1 {
		t.Fatalf("below shop: %+v %v", got, err)
	}

	many := map[string]*MemoryKey{}
	for i := range maxScannedKeys + 5000 {
		many[fmt.Sprintf("g%d:x", i)] = &MemoryKey{Type: TypeString}
	}
	svc, mem := keyService(many)
	got, err = svc.KeyGroups(context.Background(), "")
	if err != nil || got.Complete || got.Scanned != maxScannedKeys || len(got.Groups) != maxKeyGroups || mem.Scans != maxScannedKeys/scanStep {
		t.Fatalf("large: complete %v scanned %d groups %d scans %d err %v", got.Complete, got.Scanned, len(got.Groups), mem.Scans, err)
	}
}

func TestPrintable(t *testing.T) {
	for raw, want := range map[string]bool{
		"plain": true, "ünï ✓": true, "a\nb\tc": true, "": true, `"\x00"`: true,
		"a\rb": false, "\x00": false, "\xff": false, "\x1b[2J": false, "\u0085": false,
	} {
		shown, ok := Printable(raw)
		if ok != want || (ok && shown != raw) || (!ok && !strings.HasPrefix(shown, `"`)) {
			t.Errorf("Printable(%q) = %q, %v", raw, shown, ok)
		}
	}
	if _, ok := PrintableName("a\nb"); ok {
		t.Error("a name with a line break must not count as printable")
	}
}

func TestKeyInfoPreviewKeepsWholeCharacters(t *testing.T) {
	svc, _ := keyService(map[string]*MemoryKey{
		"long":   {Type: TypeString, Text: strings.Repeat("✓", 500)},
		"binary": {Type: TypeString, Text: "\x00\x01"},
		"module": {Type: "ReJSON-RL"},
	})
	page, err := svc.ListKeys(context.Background(), KeyFilter{}, "", 50)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]KeyInfo{}
	for _, key := range page.Keys {
		got[key.Name] = key
	}
	if p := got["long"].Preview; p == nil || *p != strings.Repeat("✓", maxPreviewRunes) {
		t.Errorf("preview = %v", p)
	}
	if p := got["binary"].Preview; p == nil || *p != `"\x00\x01"` {
		t.Errorf("binary preview = %v", *p)
	}
	if m := got["module"]; m.Type != "ReJSON-RL" || m.Preview != nil || m.TTLMS != nil {
		t.Errorf("module = %+v", m)
	}
	value, err := svc.ReadKey(context.Background(), "module", "")
	if err != nil || value.Text != nil || len(value.Entries) != 0 || value.Cursor != "" {
		t.Errorf("module value = %+v, %v", value, err)
	}
}

func readAll(t *testing.T, svc *Service, name string) []KeyEntry {
	t.Helper()
	out, cursor := []KeyEntry{}, ""
	for page := 0; ; page++ {
		if page > 1000 {
			t.Fatal("paging does not end")
		}
		got, err := svc.ReadKey(context.Background(), name, cursor)
		if err != nil {
			t.Fatal(err)
		}
		if len(got.Entries) > entryPage {
			t.Fatalf("page of %d entries", len(got.Entries))
		}
		out = append(out, got.Entries...)
		if cursor = got.Cursor; cursor == "" {
			return out
		}
	}
}

func TestEntryPagesReadEveryEntryOnce(t *testing.T) {
	hash, set, scores := map[string]string{}, map[string]bool{}, map[string]float64{}
	list, stream := []string{}, []RawEntry{}
	for i := range 450 {
		id := fmt.Sprint(i)
		hash["f"+id], set["m"+id], scores["z"+id] = "v"+id, true, float64(i)
		list = append(list, "same")
		stream = append(stream, RawEntry{Field: fmt.Sprintf("%d-0", i+1), Fields: []string{"a", id, "a", "again"}})
	}
	svc, mem := keyService(map[string]*MemoryKey{
		"hash": {Type: TypeHash, Hash: hash}, "bighash": {Type: TypeHash, Hash: hash, Scanned: true},
		"set": {Type: TypeSet, Set: set}, "bigset": {Type: TypeSet, Set: set, Scanned: true},
		"list": {Type: TypeList, List: list}, "zset": {Type: TypeZSet, Scores: scores}, "stream": {Type: TypeStream, Stream: stream},
	})
	mem.Bucket = 3
	for _, name := range slices.Sorted(maps.Keys(mem.Keys)) {
		entries := readAll(t, svc, name)
		unique := map[string]bool{}
		for _, entry := range entries {
			if entry.Field != nil {
				unique[*entry.Field] = true
			} else {
				unique[entry.Value] = true
			}
		}
		if len(entries) != 450 || len(unique) != 450 {
			t.Errorf("%s: %d entries, %d unique", name, len(entries), len(unique))
		}
	}
	if got := readAll(t, svc, "stream")[0]; *got.Field != "1-0" || got.Value != `{"a":"0","a":"again"}` {
		t.Errorf("stream entry = %+v", got)
	}
}

// A small hash is returned whole and paged by mark. When it grows between two
// pages it is scanned in steps, and the mark must still hold.
func TestEntryPagesSurviveAHashThatGrows(t *testing.T) {
	hash := map[string]string{}
	for i := range 300 {
		hash[fmt.Sprintf("old%d", i)] = "v"
	}
	key := &MemoryKey{Type: TypeHash, Hash: hash}
	svc, _ := keyService(map[string]*MemoryKey{"h": key})
	first, err := svc.ReadKey(context.Background(), "h", "")
	if err != nil || len(first.Entries) != entryPage || first.Cursor == "" {
		t.Fatalf("first page: %d %v", len(first.Entries), err)
	}
	for i := range 700 {
		hash[fmt.Sprintf("new%d", i)] = "v"
	}
	key.Scanned = true
	seen := map[string]bool{}
	for _, entry := range first.Entries {
		seen[*entry.Field] = true
	}
	for cursor := first.Cursor; cursor != ""; {
		page, err := svc.ReadKey(context.Background(), "h", cursor)
		if err != nil {
			t.Fatal(err)
		}
		for _, entry := range page.Entries {
			if seen[*entry.Field] {
				t.Fatalf("%s twice", *entry.Field)
			}
			seen[*entry.Field] = true
		}
		cursor = page.Cursor
	}
	for i := range 300 {
		if !seen[fmt.Sprintf("old%d", i)] {
			t.Fatalf("old%d is lost", i)
		}
	}
}

func TestReadKeyShowsEverythingBeforeAnEntryThatIsTooLarge(t *testing.T) {
	list, hash := []string{}, map[string]string{}
	for i := range 60 {
		value := "v"
		if i == 37 {
			value = strings.Repeat("x", 1000)
		}
		list = append(list, value)
		hash[fmt.Sprintf("f%02d", i)] = value
	}
	svc, mem := keyService(map[string]*MemoryKey{
		"l": {Type: TypeList, List: list},
		"h": {Type: TypeHash, Hash: hash, Scanned: true},
	})
	mem.ReplyLimit = 900
	for _, name := range []string{"l", "h"} {
		page, err := svc.ReadKey(context.Background(), name, "")
		if err != nil || len(page.Entries) != 37 || page.Cursor == "" {
			t.Fatalf("%s: %d entries, cursor %q, %v", name, len(page.Entries), page.Cursor, err)
		}
		if _, err := svc.ReadKey(context.Background(), name, page.Cursor); !errors.Is(err, ErrTooLarge) {
			t.Fatalf("%s: the large entry gave %v", name, err)
		}
	}
	// The entries fit once they are read in smaller steps.
	mem.ReplyLimit = 1003
	for _, name := range []string{"l", "h"} {
		if got := len(readAll(t, svc, name)); got != 60 {
			t.Errorf("%s: %d entries", name, got)
		}
	}
}

func TestReadKeyCutsAndLabels(t *testing.T) {
	svc, _ := keyService(map[string]*MemoryKey{
		"big":    {Type: TypeString, Text: strings.Repeat("✓", 100_000)},
		"binary": {Type: TypeString, Text: "\xff\x00"},
		"hash":   {Type: TypeHash, Hash: map[string]string{"a": strings.Repeat("x", maxEntryBytes+1), "b": "\x00", "\x00c": "text"}},
	})
	big, err := svc.ReadKey(context.Background(), "big", "")
	if err != nil || !big.Cut || !big.Printable || len(*big.Text) > maxStringBytes || strings.Trim(*big.Text, "✓") != "" {
		t.Fatalf("big: cut %v printable %v len %d err %v", big.Cut, big.Printable, len(*big.Text), err)
	}
	binary, err := svc.ReadKey(context.Background(), "binary", "")
	if err != nil || binary.Printable || *binary.Text != `"\xff\x00"` {
		t.Fatalf("binary = %+v %v", binary, err)
	}
	for _, entry := range readAll(t, svc, "hash") {
		switch *entry.Field {
		case "a":
			if !entry.Cut || len(entry.Value) != maxEntryBytes || !entry.Printable {
				t.Errorf("a: cut %v len %d", entry.Cut, len(entry.Value))
			}
		case "b", `"\x00c"`:
			if entry.Printable || entry.Cut {
				t.Errorf("%s = %+v", *entry.Field, entry)
			}
		default:
			t.Errorf("unexpected field %q", *entry.Field)
		}
	}
	if _, err := svc.ReadKey(context.Background(), "absent", ""); !errors.Is(err, ErrNotFound) {
		t.Errorf("absent: %v", err)
	}
	for _, cursor := range []string{"x", (&entryCursor{scan: 5, open: true}).encode("other", TypeHash), (&entryCursor{after: "1-0", open: true}).encode("hash", TypeHash)} {
		if _, err := svc.ReadKey(context.Background(), "hash", cursor); !errors.Is(err, ErrInvalidCursor) {
			t.Errorf("cursor %q: %v", cursor, err)
		}
	}
}

func TestKeyReadsNameTheFailure(t *testing.T) {
	svc, mem := keyService(stringKeys("a"))
	for text, want := range map[string]error{
		"NOPERM this user has no permissions to run the 'scan' command": ErrPermissionDenied,
		"WRONGPASS invalid username-password pair":                      ErrAuthFailed,
		"dial tcp 127.0.0.1:6379: refused":                              ErrUnavailable,
	} {
		mem.Err = errors.New(text)
		if _, err := svc.ListKeys(context.Background(), KeyFilter{}, "", 50); !errors.Is(err, want) || err.Error() == text {
			t.Errorf("%s: %v", text, err)
		}
	}
	mem.Err = nil
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := svc.KeyGroups(ctx, ""); !errors.Is(err, ErrUnavailable) {
		t.Errorf("cancelled: %v", err)
	}
	if _, err := NewService(nil).KeyGroups(context.Background(), ""); !errors.Is(err, ErrNotConfigured) {
		t.Errorf("no client: %v", err)
	}
}

func TestKeyGroupName(t *testing.T) {
	for name, want := range map[string]string{
		"plain":                             "*",
		"":                                  "*",
		":a":                                "*",
		"shop:session:abc":                  "shop:*",
		"rate_limit:10.0.0.7":               "rate_limit:*",
		"my-app:x":                          "my-app:*",
		"session:9f9f9f9f:data":             "session:*",
		"user:anna.berg@example.com:cart":   "user:*",
		"otp:4915112345678:code":            "otp:*",
		"9f9f9f9f:data":                     "*",
		"anna@example.com:cart":             "*",
		"4915112345678:code":                "*",
		"user42:cart":                       "*",
		"-x:a":                              "*",
		"größe:a":                           "*",
		"a\x00b:c":                          "*",
		"two words:c":                       "*",
		"sixteenletterabc:x":                "sixteenletterabc:*",
		"seventeenletterab:x":               "*",
		"SHOP:cart":                         "SHOP:*",
		"QmFzZVNpeHRZRm:x":                  "*",
		"redis://user:pw@host:6379":         "redis:*",
		strings.Repeat("abcdefg:", 30) + "": "abcdefg:*",
	} {
		if got := KeyGroupName(name); got != want {
			t.Errorf("KeyGroupName(%q) = %q, want %q", name, got, want)
		}
	}
}

// Many long names that fit one by one, but not all in one answer.
func TestManyLongNames(t *testing.T) {
	keys := map[string]*MemoryKey{}
	for i := range 60 {
		keys[fmt.Sprintf("long:%02d%s", i, strings.Repeat("x", 100))] = &MemoryKey{Type: TypeString, Text: "x"}
	}
	svc, mem := keyService(keys)
	mem.ReplyLimit = 400
	ctx := context.Background()
	groups, err := svc.KeyGroups(ctx, "")
	if err != nil || !groups.Complete || !slices.Equal(groups.Groups, []KeyGroup{{"long:", 60, false}}) {
		t.Fatalf("groups = %+v %v", groups, err)
	}
	for _, filter := range []KeyFilter{{}, {Prefix: "long:"}} {
		seen := map[string]bool{}
		cursor := ""
		for range 60 {
			page, err := svc.ListKeys(ctx, filter, cursor, 50)
			if err != nil {
				t.Fatal(err)
			}
			for _, key := range page.Keys {
				if seen[key.Name] {
					t.Fatalf("%s came twice", key.Name)
				}
				seen[key.Name] = true
			}
			if cursor = page.Cursor; cursor == "" {
				break
			}
		}
		if len(seen) != 60 {
			t.Fatalf("%+v showed %d of 60 keys", filter, len(seen))
		}
	}
}

func TestNamesThatAreTooLarge(t *testing.T) {
	svc, mem := keyService(map[string]*MemoryKey{
		"a:1":                           {Type: TypeString, Text: "x"},
		"b:" + strings.Repeat("x", 100): {Type: TypeString, Text: "x"},
	})
	mem.ReplyLimit = 50
	ctx := context.Background()
	if _, err := svc.ListKeys(ctx, KeyFilter{}, "", 10); !errors.Is(err, ErrNamesTooLarge) {
		t.Errorf("list: %v", err)
	}
	if _, err := svc.KeyGroups(ctx, ""); !errors.Is(err, ErrNamesTooLarge) {
		t.Errorf("groups: %v", err)
	}
	// A prefix that leaves the long name out still works, as the message says.
	if page, err := svc.ListKeys(ctx, KeyFilter{Prefix: "a:"}, "", 10); err != nil || len(page.Keys) != 1 {
		t.Errorf("other prefix: %+v %v", page, err)
	}
	if groups, err := svc.KeyGroups(ctx, "a:"); err != nil || groups.Single != 1 {
		t.Errorf("groups of the other prefix: %+v %v", groups, err)
	}
}
