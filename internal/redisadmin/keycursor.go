package redisadmin

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"slices"
	"strings"
)

// Cursors hold positions and hashes, never a key name or a field.
const (
	keyCursorVersion    = 1
	entryCursorVersion  = 2
	sortedCursorVersion = 4 // 3 had no numbers
	maxShownNames       = 1024
	maxMarkNames        = 50
	maxCursorLen        = 16 << 10
)

var cursorEncoding = base64.RawURLEncoding.Strict()

func nameHash(parts ...string) uint64 {
	sum := sha256.New()
	var size [8]byte
	for _, part := range parts {
		binary.BigEndian.PutUint64(size[:], uint64(len(part)))
		sum.Write(size[:])
		sum.Write([]byte(part))
	}
	return binary.BigEndian.Uint64(sum.Sum(nil))
}

// markSecret keeps anyone from preparing two names with the same mark, which
// would hide the names between them. A cursor that outlives the process finds
// none of its marks again and goes on with its numbers.
var markSecret = func() []byte {
	secret := make([]byte, sha256.Size)
	_, _ = rand.Read(secret) // never fails
	return secret
}()

// marker returns the function that makes marks. A listing may ask it about every
// name, so it sets up the secret only once.
func marker() func(name string) uint64 {
	mac := hmac.New(sha256.New, markSecret)
	sum := make([]byte, 0, sha256.Size)
	return func(name string) uint64 {
		mac.Reset()
		mac.Write([]byte(name))
		return binary.BigEndian.Uint64(mac.Sum(sum))
	}
}

// keyCursor is a scan cursor, or the end of a page in the order of the names.
type keyCursor struct {
	scan   uint64
	skip   []uint64 // marks of names of the step at scan, or of the end of the sorted page, that were shown
	sorted bool
	open   bool
	// How many names a sorted listing has passed, and how many were left.
	passed, left uint64
}

func (c *keyCursor) shown(name string) bool {
	return len(c.skip) > 0 && slices.Contains(c.skip, marker()(name))
}

func (c *keyCursor) show(names []string) {
	mark := marker()
	for _, name := range names {
		c.skip = append(c.skip, mark(name))
	}
	c.open = true
}

func (c *keyCursor) advance(next uint64) {
	*c = keyCursor{scan: next, open: next != 0}
}

// after returns where the next sorted page starts: behind the last name of the
// page before that still exists. When none does, the numbers decide, so that a
// listing gets past names that are replaced all the time. The number left finds
// the place when names that were passed are gone, as after deleting a page; the
// number passed finds it when names were added behind. The smaller one shows a
// name twice rather than leaving one out.
func (c *keyCursor) after(names []string) int {
	if len(c.skip) == 0 {
		return 0
	}
	mark := marker()
	for i := len(names); i > 0; i-- {
		if slices.Contains(c.skip, mark(names[i-1])) {
			return i
		}
	}
	total := uint64(len(names))
	return int(min(c.passed, total-min(c.left, total)))
}

// mark ends a sorted page in front of names[end]. Only names of this page count:
// an older one that lasts would lead back to its place again and again.
func (c *keyCursor) mark(names []string, start, end int) {
	*c = keyCursor{sorted: true, passed: uint64(end), left: uint64(len(names) - end)}
	c.show(names[max(end-maxMarkNames, start):end])
}

func (c *keyCursor) encode(filter KeyFilter) string {
	if !c.open {
		return ""
	}
	raw := []byte{keyCursorVersion}
	if c.sorted {
		raw[0] = sortedCursorVersion
	}
	raw = binary.BigEndian.AppendUint64(raw, filter.hash())
	if c.sorted {
		raw = binary.BigEndian.AppendUint64(raw, c.passed)
		raw = binary.BigEndian.AppendUint64(raw, c.left)
	} else {
		raw = binary.BigEndian.AppendUint64(raw, c.scan)
	}
	for _, hash := range c.skip {
		raw = binary.BigEndian.AppendUint64(raw, hash)
	}
	return cursorEncoding.EncodeToString(raw)
}

func (f KeyFilter) hash() uint64 {
	return nameHash(f.Prefix, f.Query, f.Type)
}

func decodeCursor(text string, version byte, owner uint64) ([]byte, error) {
	if len(text) > maxCursorLen || strings.ContainsAny(text, "\r\n") {
		return nil, ErrInvalidCursor
	}
	raw, err := cursorEncoding.DecodeString(text)
	if err != nil || len(raw) < 17 || raw[0] != version || binary.BigEndian.Uint64(raw[1:]) != owner {
		return nil, ErrInvalidCursor
	}
	return raw[9:], nil
}

// decodeKeyCursor refuses a cursor of another filter: the scan would go on in
// the middle and leave keys out.
func decodeKeyCursor(text string, filter KeyFilter) (keyCursor, error) {
	if text == "" {
		return keyCursor{open: true}, nil
	}
	out := keyCursor{open: true}
	raw, err := decodeCursor(text, keyCursorVersion, filter.hash())
	if err == nil {
		out.scan, raw = binary.BigEndian.Uint64(raw), raw[8:]
	} else if raw, err = decodeCursor(text, sortedCursorVersion, filter.hash()); err != nil {
		return keyCursor{}, err
	} else if len(raw) <= 16 {
		return keyCursor{}, ErrInvalidCursor
	} else {
		out.sorted = true
		out.passed, out.left, raw = binary.BigEndian.Uint64(raw), binary.BigEndian.Uint64(raw[8:]), raw[16:]
	}
	if len(raw)%8 != 0 || len(raw)/8 > maxShownNames || (out.scan == 0 && len(raw) == 0) {
		return keyCursor{}, ErrInvalidCursor
	}
	for ; len(raw) > 0; raw = raw[8:] {
		out.skip = append(out.skip, binary.BigEndian.Uint64(raw))
	}
	return out, nil
}

// entryCursor is an offset for lists and sorted sets, the last ID of a stream,
// or a scan cursor plus mark for hashes and sets.
type entryCursor struct {
	scan  uint64
	mark  uint64
	after string
	open  bool
}

func (c *entryCursor) encode(name, keyType string) string {
	if !c.open {
		return ""
	}
	raw := []byte{entryCursorVersion}
	raw = binary.BigEndian.AppendUint64(raw, nameHash(name, keyType))
	raw = binary.BigEndian.AppendUint64(raw, c.scan)
	raw = binary.BigEndian.AppendUint64(raw, c.mark)
	return cursorEncoding.EncodeToString(append(raw, c.after...))
}

func decodeEntryCursor(text, name, keyType string) (entryCursor, error) {
	if text == "" {
		return entryCursor{}, nil
	}
	raw, err := decodeCursor(text, entryCursorVersion, nameHash(name, keyType))
	if err != nil || len(raw) < 16 {
		return entryCursor{}, ErrInvalidCursor
	}
	out := entryCursor{
		scan:  binary.BigEndian.Uint64(raw),
		mark:  binary.BigEndian.Uint64(raw[8:]),
		after: string(raw[16:]),
		open:  true,
	}
	ok := false
	switch keyType {
	case TypeHash, TypeSet:
		ok = out.after == "" && (out.scan != 0 || out.mark != 0)
	case TypeList, TypeZSet:
		ok = out.after == "" && out.mark == 0 && out.scan > 0 && out.scan < 1<<62
	case TypeStream:
		ok = out.scan == 0 && out.mark == 0 && validStreamID(out.after)
	}
	if !ok {
		return entryCursor{}, ErrInvalidCursor
	}
	return out, nil
}
