package redisadmin

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// Redis type names as TYPE reports them.
const (
	TypeString = "string"
	TypeHash   = "hash"
	TypeList   = "list"
	TypeSet    = "set"
	TypeZSet   = "zset"
	TypeStream = "stream"

	typeNone = "none"
)

const (
	MaxKeyPage     = 200
	DefaultKeyPage = 50
	MaxKeyChanges  = 100
	MaxKeyDeletes  = 500
	MaxKeyFilter   = 1024
	MaxKeyTTL      = 100 * 365 * 24 * 60 * 60 // seconds

	maxScannedKeys = 20_000
	keyScanBudget  = 2 * time.Second
	scanStep       = 1000
	// A Redis with few keys can have a much larger key table after a deletion.
	maxSortedSteps = 4 * maxScannedKeys / scanStep
	maxSortedBytes = 4 << 20
	// The names of one page or of all groups. A step that passes this is the last.
	maxNameBytes    = 16 << 20
	maxKeyGroups    = 200
	maxPreviewRunes = 120
	maxStringBytes  = 256 << 10
	maxEntryBytes   = 8 << 10
	entryPage       = 100
	entryPageBytes  = 8 << 20
	entryBatchBytes = 1 << 20
)

var (
	ErrInvalidCursor    = errors.New("invalid cursor")
	ErrInvalidKeyFilter = errors.New("invalid key filter")
	ErrInvalidKeyChange = errors.New("invalid key change")
	ErrUnsupportedType  = errors.New("unsupported key type")
	// ErrTooLarge means that one entry alone is more than Redgres takes in.
	ErrTooLarge = errors.New("value too large")
	// ErrNamesTooLarge means that the same is true for the names of some keys.
	ErrNamesTooLarge = errors.New("key names too large")
	// ErrRefused means that Redis answered with an error and changed nothing.
	ErrRefused = errors.New("refused by redis")
	// ErrOutcomeUnknown means that the answer to a change was lost.
	ErrOutcomeUnknown = errors.New("outcome unknown")
)

// KeyFacts is what one pipelined read tells about a key. A key that is gone has
// the type "none".
type KeyFacts struct {
	Name   string
	Type   string
	TTLMS  int64 // negative without an expiry
	Size   int64
	Length int64
	Head   string // the first bytes of a string
}

// RawEntry is one entry as Redis stores it: a hash field and its value, a list
// index and its value, a sorted-set member and its score, or a set member in
// Field. Fields holds the names and values of a stream entry.
type RawEntry struct {
	Field  string
	Value  string
	Fields []string
}

type KeyInfo struct {
	Name      string
	Type      string
	TTLMS     *int64
	SizeBytes int64
	Length    int64
	Preview   *string
}

type KeyGroup struct {
	Prefix string
	Count  int64
	Deeper bool
}

type KeyGroups struct {
	Groups   []KeyGroup
	Single   int64
	Scanned  int64
	DBSize   int64
	Complete bool
}

type KeyFilter struct {
	Prefix string
	Query  string
	Type   string
}

type KeyPage struct {
	Keys   []KeyInfo
	Cursor string
}

type KeyEntry struct {
	Field     *string
	Value     string
	Cut       bool
	Printable bool
}

type KeyValue struct {
	Key       KeyInfo
	Text      *string
	Cut       bool
	Printable bool
	Entries   []KeyEntry
	Cursor    string
}

// Printable returns a value as text. Bytes that are not text come back quoted
// and escaped, with false, so they cannot be taken for the value itself.
// A carriage return counts as unprintable because a browser drops it from an
// edited text.
func Printable(raw string) (string, bool) {
	return printable(raw, true)
}

// PrintableName is Printable for names, which hold no line breaks or tabs.
func PrintableName(raw string) (string, bool) {
	return printable(raw, false)
}

func printable(raw string, lines bool) (string, bool) {
	ok := utf8.ValidString(raw) && !strings.ContainsFunc(raw, func(r rune) bool {
		return unicode.IsControl(r) && !(lines && (r == '\n' || r == '\t'))
	})
	if ok {
		return raw, true
	}
	return strconv.Quote(raw), false
}

// cutText shortens raw to at most limit bytes without splitting a character.
func cutText(raw string, limit int) (string, bool) {
	if len(raw) <= limit {
		return raw, false
	}
	return trimPartialRune(raw[:limit]), true
}

func trimPartialRune(raw string) string {
	for back := 1; back < utf8.UTFMax && back <= len(raw); back++ {
		if c := raw[len(raw)-back]; utf8.RuneStart(c) {
			if !utf8.FullRuneInString(raw[len(raw)-back:]) {
				return raw[:len(raw)-back]
			}
			break
		}
	}
	return raw
}

func knownKeyType(name string) bool {
	switch name {
	case TypeString, TypeHash, TypeList, TypeSet, TypeZSet, TypeStream:
		return true
	}
	return false
}

func (f KeyFilter) valid() bool {
	return len(f.Prefix) <= MaxKeyFilter && len(f.Query) <= MaxKeyFilter && (f.Type == "" || knownKeyType(f.Type))
}

func (f KeyFilter) matches(name string) bool {
	return strings.HasPrefix(name, f.Prefix) && strings.Contains(name, f.Query)
}

// pattern is a glob that matches at least every wanted name. The query may
// overlap the prefix, which a glob cannot say; matches has the last word.
func (f KeyFilter) pattern() string {
	out := escapeGlob(f.Prefix) + "*"
	if f.Query == "" || strings.Contains(f.Prefix, f.Query) {
		return out
	}
	for n := 1; n < len(f.Query) && n <= len(f.Prefix); n++ {
		if strings.HasSuffix(f.Prefix, f.Query[:n]) {
			return out
		}
	}
	return out + escapeGlob(f.Query) + "*"
}

func escapeGlob(text string) string {
	var out strings.Builder
	for i := 0; i < len(text); i++ {
		if strings.IndexByte(`*?[]\`, text[i]) >= 0 {
			out.WriteByte('\\')
		}
		out.WriteByte(text[i])
	}
	return out.String()
}

// KeyGroups counts the keys below a prefix by their next part.
func (s *Service) KeyGroups(ctx context.Context, prefix string) (KeyGroups, error) {
	filter := KeyFilter{Prefix: prefix}
	if !filter.valid() {
		return KeyGroups{}, ErrInvalidKeyFilter
	}
	if s == nil || s.client == nil {
		return KeyGroups{}, ErrNotConfigured
	}
	start := time.Now()
	size, err := s.client.DBSize(ctx)
	if err != nil {
		return KeyGroups{}, classifyKeyError(err)
	}
	out := KeyGroups{DBSize: size}
	groups := map[string]*KeyGroup{}
	seen := map[string]struct{}{}
	var cursor uint64
	step, bytes := int64(scanStep), 0
	for {
		names, next, used, err := s.scanNames(ctx, cursor, filter, step)
		if err != nil {
			return KeyGroups{}, err
		}
		step = used
		out.Scanned += used
		for _, name := range names {
			if _, dup := seen[name]; dup || !filter.matches(name) {
				continue
			}
			seen[name] = struct{}{}
			bytes += len(name)
			part, rest, found := strings.Cut(name[len(prefix):], ":")
			if !found {
				out.Single++
				continue
			}
			key := prefix + part + ":"
			group := groups[key]
			if group == nil {
				group = &KeyGroup{Prefix: key}
				groups[key] = group
			}
			group.Count++
			group.Deeper = group.Deeper || strings.Contains(rest, ":")
		}
		cursor = next
		if cursor == 0 {
			out.Complete = true
			out.Scanned = size
			break
		}
		if out.Scanned >= maxScannedKeys || bytes >= maxNameBytes || time.Since(start) >= keyScanBudget {
			break
		}
	}
	// SCAN does not say how many keys it looked at, only how many matched.
	out.Scanned = min(out.Scanned, size)
	out.Groups = make([]KeyGroup, 0, len(groups))
	for _, group := range groups {
		out.Groups = append(out.Groups, *group)
	}
	sort.Slice(out.Groups, func(i, j int) bool {
		a, b := out.Groups[i], out.Groups[j]
		if a.Count != b.Count {
			return a.Count > b.Count
		}
		return a.Prefix < b.Prefix
	})
	if len(out.Groups) > maxKeyGroups {
		out.Groups = out.Groups[:maxKeyGroups]
		out.Complete = false
	}
	return out, nil
}

// scanNames asks for one step of names. Only the answer tells how long they are,
// so a step that does not fit is asked again in a smaller size. It returns the
// size that did fit.
func (s *Service) scanNames(ctx context.Context, cursor uint64, filter KeyFilter, step int64) ([]string, uint64, int64, error) {
	return scanNames(ctx, s.client, cursor, filter, step)
}

func scanNames(ctx context.Context, keys KeyClient, cursor uint64, filter KeyFilter, step int64) ([]string, uint64, int64, error) {
	for {
		names, next, err := keys.ScanKeys(ctx, cursor, filter.pattern(), filter.Type, step)
		if err == nil {
			return names, next, step, nil
		}
		if !errors.Is(err, ErrTooLarge) || step == 1 {
			return nil, 0, step, classifyScanError(err)
		}
		step = max(step/4, 1)
	}
}

// ListKeys returns one page: in the order of the names while the database has at
// most maxScannedKeys keys, else in the order in which Redis finds them.
func (s *Service) ListKeys(ctx context.Context, filter KeyFilter, cursor string, limit int) (KeyPage, error) {
	if !filter.valid() || limit < 1 || limit > MaxKeyPage {
		return KeyPage{}, ErrInvalidKeyFilter
	}
	pos, err := decodeKeyCursor(cursor, filter)
	if err != nil {
		return KeyPage{}, err
	}
	if s == nil || s.client == nil {
		return KeyPage{}, ErrNotConfigured
	}
	if cursor == "" {
		// Without an answer the scan below tells what is wrong.
		size, err := s.client.DBSize(ctx)
		pos.sorted = err == nil && size <= maxScannedKeys
	}
	if pos.sorted {
		names, whole, err := s.sortedNames(ctx, filter)
		if err == nil && whole {
			return s.sortedPage(ctx, names, pos, filter, limit)
		}
		if err != nil && cursor != "" {
			return KeyPage{}, err
		}
		if cursor != "" {
			return KeyPage{}, ErrInvalidCursor
		}
		pos.sorted = false
	}
	return s.scannedPage(ctx, pos, filter, limit)
}

// sortedNames reads all names that match. It answers false when that is too much
// for one request.
func (s *Service) sortedNames(ctx context.Context, filter KeyFilter) ([]string, bool, error) {
	start := time.Now()
	var names []string
	size := 0
	var cursor uint64
	for range maxSortedSteps {
		found, next, err := s.client.ScanKeys(ctx, cursor, filter.pattern(), filter.Type, scanStep)
		if err != nil {
			return nil, false, classifyScanError(err)
		}
		for _, name := range found {
			if filter.matches(name) {
				names = append(names, name)
				size += len(name)
			}
		}
		if size > maxSortedBytes {
			return nil, false, nil
		}
		if next == 0 {
			slices.Sort(names)
			return slices.Compact(names), true, nil
		}
		cursor = next
		if time.Since(start) >= keyScanBudget {
			break
		}
	}
	return nil, false, nil
}

func (s *Service) sortedPage(ctx context.Context, names []string, pos keyCursor, filter KeyFilter, limit int) (KeyPage, error) {
	from := pos.after(names)
	end := min(from+limit, len(names))
	next := keyCursor{}
	if end < len(names) {
		next.mark(names, from, end)
	}
	keys, err := s.describe(ctx, names[from:end])
	if err != nil {
		return KeyPage{}, err
	}
	return KeyPage{Keys: keys, Cursor: next.encode(filter)}, nil
}

// scannedPage follows SCAN, which may answer with more names than were asked
// for, so a step that does not fit is asked again in a smaller size. A page only
// ends inside a step when the smallest step is still too large; the cursor then
// carries the names of that step that were already shown.
func (s *Service) scannedPage(ctx context.Context, pos keyCursor, filter KeyFilter, limit int) (KeyPage, error) {
	largest := int64(scanStep)
	unfiltered := filter == KeyFilter{}
	if unfiltered {
		largest = int64(limit)
	}
	start := time.Now()
	// Steps grow from the page size, so that a filter that matches most keys does
	// not read far more than the page holds.
	step := int64(limit)
	scanned, bytes := int64(0), 0
	names := make([]string, 0, limit)
	seen := map[string]struct{}{}
	for done := false; !done && len(names) < limit; {
		if scanned > 0 && (scanned >= maxScannedKeys || bytes >= maxNameBytes || time.Since(start) >= keyScanBudget) {
			break
		}
		step = min(step, max(maxScannedKeys-scanned, 1))
		found, next, used, err := s.scanNames(ctx, pos.scan, filter, step)
		if err != nil {
			return KeyPage{}, err
		}
		if used < step {
			step, largest = used, used
		}
		scanned += step
		fresh := found[:0:0]
		inStep := map[string]struct{}{}
		for _, name := range found {
			if _, dup := inStep[name]; dup || !filter.matches(name) || pos.shown(name) {
				continue
			}
			inStep[name] = struct{}{}
			if _, dup := seen[name]; !dup {
				fresh = append(fresh, name)
			}
		}
		room := limit - len(names)
		if len(fresh) > room {
			if step > 1 {
				step = min(step/2, max(int64(room), 1))
				continue
			}
			if len(names) > 0 {
				break
			}
			sort.Strings(fresh)
			names = fresh[:room]
			pos.show(names)
			break
		}
		for _, name := range fresh {
			seen[name] = struct{}{}
			bytes += len(name)
		}
		names = append(names, fresh...)
		pos.advance(next)
		done = next == 0
		step = min(step*2, largest)
		if unfiltered {
			step = min(step, max(int64(limit-len(names)), 1))
		}
	}
	keys, err := s.describe(ctx, names)
	if err != nil {
		return KeyPage{}, err
	}
	return KeyPage{Keys: keys, Cursor: pos.encode(filter)}, nil
}

func (s *Service) describe(ctx context.Context, names []string) ([]KeyInfo, error) {
	out := make([]KeyInfo, 0, len(names))
	if len(names) == 0 {
		return out, nil
	}
	facts, err := s.client.DescribeKeys(ctx, names, maxPreviewRunes*utf8.UTFMax)
	if err != nil {
		return nil, classifyKeyError(err)
	}
	for _, fact := range facts {
		if fact.Type == typeNone {
			continue
		}
		out = append(out, keyInfo(fact))
	}
	return out, nil
}

func keyInfo(fact KeyFacts) KeyInfo {
	info := KeyInfo{Name: fact.Name, Type: fact.Type, SizeBytes: fact.Size, Length: fact.Length}
	if fact.TTLMS >= 0 {
		ttl := fact.TTLMS
		info.TTLMS = &ttl
	}
	if fact.Type == TypeString {
		head := fact.Head
		if int64(len(head)) < fact.Length {
			head = trimPartialRune(head)
		}
		runes := 0
		for at := range head {
			if runes == maxPreviewRunes {
				head = head[:at]
				break
			}
			runes++
		}
		text, _ := Printable(head)
		info.Preview = &text
	}
	return info
}

// ReadKey returns one page of a value.
func (s *Service) ReadKey(ctx context.Context, name, cursor string) (KeyValue, error) {
	if s == nil || s.client == nil {
		return KeyValue{}, ErrNotConfigured
	}
	keys, err := s.describe(ctx, []string{name})
	if err != nil {
		return KeyValue{}, err
	}
	if len(keys) == 0 {
		return KeyValue{}, ErrNotFound
	}
	info := keys[0]
	out := KeyValue{Key: info, Printable: true, Entries: []KeyEntry{}}
	pos, err := decodeEntryCursor(cursor, name, info.Type)
	if err != nil {
		return KeyValue{}, err
	}
	switch info.Type {
	case TypeString:
		raw, err := s.client.StringHead(ctx, name, maxStringBytes)
		if err != nil {
			return KeyValue{}, classifyKeyError(err)
		}
		if out.Cut = info.Length > maxStringBytes; out.Cut {
			raw = trimPartialRune(raw)
		}
		var text string
		text, out.Printable = Printable(raw)
		out.Text = &text
	case TypeHash, TypeSet:
		out.Entries, err = s.readScanned(ctx, info, &pos)
	case TypeList, TypeZSet, TypeStream:
		out.Entries, err = s.readOrdered(ctx, info, &pos)
	}
	if err != nil {
		return KeyValue{}, classifyKeyError(err)
	}
	out.Cursor = pos.encode(name, info.Type)
	return out, nil
}

// entryBatch keeps one read near entryBatchBytes by the average entry size.
func entryBatch(info KeyInfo) int64 {
	average := max(info.SizeBytes/max(info.Length, 1), 1)
	return min(max(entryBatchBytes/average, 1), entryPage)
}

func (s *Service) readOrdered(ctx context.Context, info KeyInfo, pos *entryCursor) ([]KeyEntry, error) {
	batch := entryBatch(info)
	out := make([]KeyEntry, 0, entryPage)
	for bytes := 0; len(out) < entryPage && bytes < entryPageBytes; {
		want := min(batch, int64(entryPage-len(out)))
		var raw []RawEntry
		var err error
		if info.Type == TypeStream {
			raw, err = s.client.StreamAfter(ctx, info.Name, pos.after, want)
		} else {
			raw, err = s.client.Range(ctx, info.Name, info.Type, int64(pos.scan), want)
		}
		if errors.Is(err, ErrTooLarge) {
			// The entries differ much in size. Find the large one.
			if want > 1 {
				batch = want / 2
				continue
			}
			if len(out) > 0 {
				return out, nil
			}
		}
		if err != nil {
			return nil, err
		}
		for _, item := range raw {
			bytes += entryBytes(item)
			out = append(out, keyEntry(item, info.Type))
		}
		if int64(len(raw)) < want {
			*pos = entryCursor{}
			return out, nil
		}
		if info.Type == TypeStream {
			pos.after = raw[len(raw)-1].Field
		} else {
			pos.scan += uint64(len(raw))
		}
		pos.open = true
	}
	// Do not offer an empty last page.
	if info.Type != TypeStream && pos.scan >= uint64(info.Length) {
		*pos = entryCursor{}
	}
	return out, nil
}

// entryBytes is about the memory that reading an entry takes. A stream entry can
// have many thousands of fields, and each takes room even when it is empty.
func entryBytes(item RawEntry) int {
	size := len(item.Field) + len(item.Value)
	for _, field := range item.Fields {
		size += len(field) + 16
	}
	return size
}

// readScanned reads a hash or a set. Small ones are stored in a compact form
// that HSCAN and SSCAN always return whole. Such an answer is paged in the order
// of a hash of the field, and the cursor remembers how far that went. The mark
// stays valid when the key grows in between and has to be scanned in steps.
func (s *Service) readScanned(ctx context.Context, info KeyInfo, pos *entryCursor) ([]KeyEntry, error) {
	start := time.Now()
	largest := entryBatch(info)
	step := largest
	out := make([]KeyEntry, 0, entryPage)
	seen := map[string]struct{}{}
	for bytes := 0; len(out) < entryPage && bytes < entryPageBytes && time.Since(start) < keyScanBudget; {
		found, next, err := s.client.ScanEntries(ctx, info.Name, info.Type, pos.scan, step)
		if errors.Is(err, ErrTooLarge) {
			if step > 1 {
				step /= 2
				largest = step
				continue
			}
			if len(out) > 0 {
				return out, nil
			}
		}
		if err != nil {
			return nil, err
		}
		fresh := make([]RawEntry, 0, len(found))
		for _, item := range found {
			if _, dup := seen[item.Field]; !dup && nameHash(item.Field) > pos.mark {
				seen[item.Field] = struct{}{}
				fresh = append(fresh, item)
			}
		}
		room := entryPage - len(out)
		if len(fresh) > room {
			if pos.scan == 0 && next == 0 {
				fresh, pos.mark = firstByHash(fresh, room, nameHash)
				for _, item := range fresh {
					out = append(out, keyEntry(item, info.Type))
				}
				pos.open = true
				return out, nil
			}
			if len(out) > 0 || step > 1 {
				for _, item := range fresh {
					delete(seen, item.Field)
				}
				if step > 1 {
					step = min(step/2, int64(room))
					continue
				}
				return out, nil
			}
			// One bucket with more than a page of entries: show all of it.
		}
		for _, item := range fresh {
			bytes += len(item.Field) + len(item.Value)
			out = append(out, keyEntry(item, info.Type))
		}
		if next == 0 {
			*pos = entryCursor{}
			return out, nil
		}
		pos.scan, pos.open = next, true
		step = min(step*2, largest)
	}
	return out, nil
}

// firstByHash returns the first entries in the order of the hash of their field,
// and the last hash. Fields with the same hash stay together, because the next
// page starts behind that hash.
func firstByHash(entries []RawEntry, count int, hash func(...string) uint64) ([]RawEntry, uint64) {
	slices.SortFunc(entries, func(a, b RawEntry) int {
		return cmp.Compare(hash(a.Field), hash(b.Field))
	})
	last := hash(entries[count-1].Field)
	for count < len(entries) && hash(entries[count].Field) == last {
		count++
	}
	return entries[:count], last
}

func keyEntry(raw RawEntry, keyType string) KeyEntry {
	entry := KeyEntry{Printable: true}
	value := raw.Value
	if keyType == TypeStream {
		value, entry.Printable = streamText(raw.Fields)
	}
	value, entry.Cut = cutText(value, maxEntryBytes)
	text, ok := Printable(value)
	entry.Value, entry.Printable = text, entry.Printable && ok
	if keyType != TypeSet {
		field, fieldOK := Printable(raw.Field)
		entry.Field = &field
		entry.Printable = entry.Printable && fieldOK
	}
	return entry
}

// streamText writes the fields of a stream entry as a JSON object. It is built
// by hand because a stream keeps the order of fields and may repeat a name.
func streamText(fields []string) (string, bool) {
	var out strings.Builder
	printable := true
	out.WriteByte('{')
	for i, raw := range fields {
		if i > 0 {
			out.WriteByte(",:"[i%2])
		}
		text, ok := Printable(raw)
		printable = printable && ok
		out.WriteString(jsonText(text))
	}
	out.WriteByte('}')
	return out.String(), printable
}

func jsonText(text string) string {
	var out strings.Builder
	enc := json.NewEncoder(&out)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(text)
	return strings.TrimSuffix(out.String(), "\n")
}

func classifyScanError(err error) error {
	if errors.Is(err, ErrTooLarge) {
		return ErrNamesTooLarge
	}
	return classifyKeyError(err)
}

// classifyKeyError keeps a refusal by Redis apart from an outage.
func classifyKeyError(err error) error {
	for _, known := range []error{ErrInvalidCursor, ErrConflict, ErrRefused, ErrOutcomeUnknown, ErrInvalidKeyChange, ErrUnsupportedType, ErrTooLarge} {
		if errors.Is(err, known) {
			return known
		}
	}
	if strings.HasPrefix(err.Error(), "WRONGTYPE") {
		return ErrConflict
	}
	return classifyRedisError(err)
}

// groupRe is a word that names a kind of keys. Tokens, numbers and addresses do
// not fit; a name in letters only, such as "janedoe", does.
var groupRe = regexp.MustCompile(`^([a-z][a-z_-]{0,15}|[A-Z][A-Z_-]{0,15})$`)

// KeyGroupName names a key in the audit without giving it away: the first part,
// when it can only be the name of a group. Anything after it may already belong
// to somebody, as in "session:<token>" or "user:<email>:cart".
func KeyGroupName(name string) string {
	group, _, found := strings.Cut(name, ":")
	if !found || !groupRe.MatchString(group) {
		return "*"
	}
	return group + ":*"
}
