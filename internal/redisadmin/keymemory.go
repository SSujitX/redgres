package redisadmin

import (
	"context"
	"maps"
	"reflect"
	"slices"
	"strconv"
	"strings"
)

// MemoryKey is one key of MemoryClient. Only the field of its type is used.
type MemoryKey struct {
	Type     string
	Text     string
	Hash     map[string]string
	FieldTTL map[string]int64
	List     []string
	Set      map[string]bool
	Scores   map[string]float64
	Stream   []RawEntry
	TTLMS    *int64
	Size     int64
	// Scanned hashes and sets are read in steps; others are returned whole, as
	// Redis does for small ones.
	Scanned bool
}

// MemoryKeys is the key space of MemoryClient.
type MemoryKeys struct {
	Keys map[string]*MemoryKey
	Err  error
	// WriteErr is returned instead of applying a change.
	WriteErr error
	// Bucket is the smallest number of names one SCAN step returns.
	Bucket int
	// BeforeExec runs between the reads and the writes of a change.
	BeforeExec func()
	// ReplyLimit, when set, is the most one answer with names or entries may hold.
	ReplyLimit int
	Scans      int
	Writes     []KeyWrite
	sorted     []string
}

func (k *MemoryKey) clone() *MemoryKey {
	if k == nil {
		return nil
	}
	out := *k
	out.Hash, out.FieldTTL = maps.Clone(k.Hash), maps.Clone(k.FieldTTL)
	out.Set, out.Scores = maps.Clone(k.Set), maps.Clone(k.Scores)
	out.List, out.Stream = slices.Clone(k.List), slices.Clone(k.Stream)
	return &out
}

func (k *MemoryKey) length() int64 {
	switch k.Type {
	case TypeString:
		return int64(len(k.Text))
	case TypeHash:
		return int64(len(k.Hash))
	case TypeList:
		return int64(len(k.List))
	case TypeSet:
		return int64(len(k.Set))
	case TypeZSet:
		return int64(len(k.Scores))
	case TypeStream:
		return int64(len(k.Stream))
	}
	return 0
}

func (k *MemoryKeys) ready(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return k.Err
}

func (k *MemoryKeys) step(cursor uint64, count int64, total int) (from, to int, next uint64) {
	bucket := max(k.Bucket, 1)
	from = min(int(cursor), total)
	to = min(from+(int(count)+bucket-1)/bucket*bucket, total)
	if to < total {
		next = uint64(to)
	}
	return from, to, next
}

func (k *MemoryKeys) ScanKeys(ctx context.Context, cursor uint64, pattern, keyType string, count int64) ([]string, uint64, error) {
	k.Scans++
	if err := k.ready(ctx); err != nil {
		return nil, 0, err
	}
	// Sorted once for a scan: with many keys a busy machine would else use up the time that a scan may take.
	// What goes meanwhile moves nothing: as in Redis, a key that is there all the time is seen.
	if cursor == 0 || len(k.sorted) < len(k.Keys) {
		k.sorted = slices.Sorted(maps.Keys(k.Keys))
	}
	names := k.sorted
	from, to, next := k.step(cursor, count, len(names))
	out, size := []string{}, 0
	for _, name := range names[from:to] {
		if key := k.Keys[name]; key != nil && globMatch(pattern, name) && (keyType == "" || key.Type == keyType) {
			out = append(out, name)
			size += len(name)
		}
	}
	if k.ReplyLimit > 0 && size > k.ReplyLimit {
		return nil, 0, ErrTooLarge
	}
	return out, next, nil
}

// globMatch knows only what escapeGlob writes: "*" and escaped characters.
func globMatch(pattern, text string) bool {
	switch {
	case pattern == "":
		return text == ""
	case pattern[0] == '*':
		return globMatch(pattern[1:], text) || (text != "" && globMatch(pattern, text[1:]))
	case pattern[0] == '\\' && len(pattern) > 1:
		pattern = pattern[1:]
	}
	return text != "" && text[0] == pattern[0] && globMatch(pattern[1:], text[1:])
}

func (k *MemoryKeys) DescribeKeys(ctx context.Context, names []string, headBytes int64) ([]KeyFacts, error) {
	if err := k.ready(ctx); err != nil {
		return nil, err
	}
	out := make([]KeyFacts, 0, len(names))
	for _, name := range names {
		key := k.Keys[name]
		if key == nil {
			out = append(out, KeyFacts{Name: name, Type: typeNone, TTLMS: -2})
			continue
		}
		fact := KeyFacts{Name: name, Type: key.Type, TTLMS: -1, Size: key.Size, Length: key.length()}
		if key.TTLMS != nil {
			fact.TTLMS = *key.TTLMS
		}
		if key.Type == TypeString {
			fact.Head = key.Text[:min(int64(len(key.Text)), headBytes)]
		}
		out = append(out, fact)
	}
	return out, nil
}

func (k *MemoryKeys) StringHead(ctx context.Context, name string, limit int64) (string, error) {
	if err := k.ready(ctx); err != nil {
		return "", err
	}
	if key := k.Keys[name]; key != nil {
		return key.Text[:min(int64(len(key.Text)), limit)], nil
	}
	return "", nil
}

func (k *MemoryKeys) bounded(entries []RawEntry) error {
	size := 0
	for _, entry := range entries {
		size += len(entry.Field) + len(entry.Value)
	}
	if k.ReplyLimit > 0 && size > k.ReplyLimit {
		return ErrTooLarge
	}
	return nil
}

func (k *MemoryKeys) ScanEntries(ctx context.Context, name, keyType string, cursor uint64, count int64) ([]RawEntry, uint64, error) {
	if err := k.ready(ctx); err != nil {
		return nil, 0, err
	}
	key := k.Keys[name]
	if key == nil {
		return nil, 0, nil
	}
	all := []RawEntry{}
	for _, field := range slices.Sorted(maps.Keys(key.Hash)) {
		all = append(all, RawEntry{Field: field, Value: key.Hash[field]})
	}
	for _, member := range slices.Sorted(maps.Keys(key.Set)) {
		all = append(all, RawEntry{Field: member, Value: member})
	}
	if !key.Scanned {
		return all, 0, k.bounded(all)
	}
	from, to, next := k.step(cursor, count, len(all))
	return all[from:to], next, k.bounded(all[from:to])
}

func (k *MemoryKeys) Range(ctx context.Context, name, keyType string, start, count int64) ([]RawEntry, error) {
	if err := k.ready(ctx); err != nil {
		return nil, err
	}
	all := []RawEntry{}
	if key := k.Keys[name]; key != nil {
		for i, item := range key.List {
			all = append(all, RawEntry{Field: strconv.Itoa(i), Value: item})
		}
		members := slices.SortedFunc(maps.Keys(key.Scores), func(a, b string) int {
			if key.Scores[a] != key.Scores[b] {
				if key.Scores[a] < key.Scores[b] {
					return -1
				}
				return 1
			}
			return strings.Compare(a, b)
		})
		for _, member := range members {
			all = append(all, RawEntry{Field: member, Value: formatScore(key.Scores[member])})
		}
	}
	from := min(start, int64(len(all)))
	all = all[from:min(from+count, int64(len(all)))]
	return all, k.bounded(all)
}

func (k *MemoryKeys) StreamAfter(ctx context.Context, name, after string, count int64) ([]RawEntry, error) {
	if err := k.ready(ctx); err != nil {
		return nil, err
	}
	key := k.Keys[name]
	if key == nil {
		return nil, nil
	}
	from := 0
	if after != "" {
		from = slices.IndexFunc(key.Stream, func(e RawEntry) bool { return e.Field == after }) + 1
	}
	return key.Stream[from:min(from+int(count), len(key.Stream))], nil
}

type memoryTx struct{ key *MemoryKey }

func (t memoryTx) Type(context.Context) (string, error) {
	if t.key == nil {
		return typeNone, nil
	}
	return t.key.Type, nil
}

func (t memoryTx) Read(_ context.Context, keyType string, wants []KeyWant) ([]KeyHave, error) {
	out := make([]KeyHave, 0, len(wants))
	for _, want := range wants {
		have := KeyHave{TTLMS: -1}
		switch keyType {
		case TypeString:
			have.Exists, have.Value = true, t.key.Text
		case TypeHash:
			have.Value, have.Exists = t.key.Hash[want.Field]
			if ttl, ok := t.key.FieldTTL[want.Field]; ok {
				have.TTLMS = ttl
			}
		case TypeList:
			if at, err := strconv.Atoi(want.Field); err == nil && at < len(t.key.List) {
				have.Exists, have.Value = true, t.key.List[at]
			}
		case TypeZSet:
			score, ok := t.key.Scores[want.Field]
			have.Exists, have.Value = ok, formatScore(score)
		case TypeSet:
			have.Exists = t.key.Set[want.Field]
		case TypeStream:
			have.Exists = slices.ContainsFunc(t.key.Stream, func(e RawEntry) bool { return e.Field == want.Field })
		}
		out = append(out, have)
	}
	return out, nil
}

func (k *MemoryKeys) ChangeKey(ctx context.Context, name string, plan func(KeyTx) ([]KeyWrite, error)) (bool, error) {
	if err := k.ready(ctx); err != nil {
		return false, err
	}
	watched := k.Keys[name].clone()
	writes, err := plan(memoryTx{key: watched.clone()})
	if err != nil {
		return false, err
	}
	if k.BeforeExec != nil {
		k.BeforeExec()
	}
	if len(writes) == 0 {
		return true, nil
	}
	if !reflect.DeepEqual(watched, k.Keys[name]) {
		return false, ErrConflict
	}
	if k.WriteErr != nil {
		return false, k.WriteErr
	}
	for _, write := range writes {
		k.apply(name, watched.Type, write)
	}
	k.Writes = append(k.Writes, writes...)
	return k.Keys[name] != nil, nil
}

// apply deletes a key with its last entry and creates it again on the next
// write, without an expiry, as Redis does.
func (k *MemoryKeys) apply(name, keyType string, write KeyWrite) {
	key := k.Keys[name]
	if key == nil {
		key = &MemoryKey{Type: keyType, Hash: map[string]string{}, Set: map[string]bool{}, Scores: map[string]float64{}}
		k.Keys[name] = key
	}
	switch write.Op {
	case WriteString:
		key.Text = write.Value
	case WriteHashField:
		key.Hash[write.Field] = write.Value
		delete(key.FieldTTL, write.Field)
	case WriteHashFieldKeepTTL:
		key.Hash[write.Field] = write.Value
	case RemoveHashField:
		delete(key.Hash, write.Field)
	case WriteListItem:
		at, _ := strconv.Atoi(write.Field)
		key.List[at] = write.Value
	case WriteScore:
		key.Scores[write.Field], _ = parseScore(write.Value)
	case RemoveScore:
		delete(key.Scores, write.Field)
	case AddMember:
		key.Set[write.Field] = true
	case RemoveMember:
		delete(key.Set, write.Field)
	case RemoveStreamEntry:
		key.Stream = slices.DeleteFunc(key.Stream, func(e RawEntry) bool { return e.Field == write.Field })
	case SetExpiry:
		seconds, _ := strconv.ParseInt(write.Value, 10, 64)
		ttl := seconds * 1000
		key.TTLMS = &ttl
	case ClearExpiry:
		key.TTLMS = nil
	}
	if key.length() == 0 && (keyType == TypeHash || keyType == TypeSet || keyType == TypeZSet) {
		delete(k.Keys, name)
	}
}

func (k *MemoryKeys) UnlinkKeys(ctx context.Context, names []string) (int64, error) {
	if err := k.ready(ctx); err != nil {
		return 0, err
	}
	if k.WriteErr != nil {
		return 0, k.WriteErr
	}
	deleted := int64(0)
	for _, name := range names {
		if k.Keys[name] != nil {
			delete(k.Keys, name)
			deleted++
		}
	}
	return deleted, nil
}

func (k *MemoryKeys) KeySizes(ctx context.Context, names []string) ([]int64, error) {
	if err := k.ready(ctx); err != nil {
		return nil, err
	}
	out := []int64{}
	for _, name := range names {
		if key := k.Keys[name]; key != nil {
			out = append(out, key.Size)
		}
	}
	return out, nil
}
