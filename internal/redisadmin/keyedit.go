package redisadmin

import (
	"context"
	"math"
	"regexp"
	"strconv"
	"strings"
)

const (
	ChangeSet    = "set"
	ChangeRemove = "remove"

	// minFieldLifetime is the time in milliseconds a hash field must have left.
	// WATCH does not see a field that runs out before EXEC.
	minFieldLifetime = 1000
	// maxCompareBytes is more than a request body can hold, so a longer string
	// never equals the expected one and need not be read in full.
	maxCompareBytes = 64 << 10
)

var scoreRe = regexp.MustCompile(`^[+-]?([0-9]+(\.[0-9]*)?|\.[0-9]+)([eE][+-]?[0-9]+)?$|^(?i:[+-]?inf)$`)

// KeyChange is one reviewed change. Field is nil for a string. Expected is the
// value that was read; without it a set only adds and never replaces.
type KeyChange struct {
	Op       string
	Field    *string
	Value    *string
	Expected *string
}

type KeyEdit struct {
	Type    string
	Set     int
	Removed int
	Exists  bool
}

// KeyWant names an entry to read, with its value or only whether it exists.
type KeyWant struct {
	Field string
	Value bool
}

// KeyHave is an entry as it is now. TTLMS is negative without an expiry of its
// own, which only a hash field can have.
type KeyHave struct {
	Exists bool
	Value  string
	TTLMS  int64
}

type WriteOp int

const (
	WriteString WriteOp = iota
	WriteHashField
	WriteHashFieldKeepTTL
	RemoveHashField
	WriteListItem
	WriteScore
	RemoveScore
	AddMember
	RemoveMember
	RemoveStreamEntry
	SetExpiry // Value holds the seconds
	ClearExpiry
)

type KeyWrite struct {
	Op    WriteOp
	Field string
	Value string
}

// KeyTx reads a watched key.
type KeyTx interface {
	Type(ctx context.Context) (string, error)
	Read(ctx context.Context, keyType string, wants []KeyWant) ([]KeyHave, error)
}

// KeyClient is the part of Client that reads and changes keys.
type KeyClient interface {
	ScanKeys(ctx context.Context, cursor uint64, pattern, keyType string, count int64) ([]string, uint64, error)
	// DescribeKeys reads the facts of all names, with headBytes of each string.
	DescribeKeys(ctx context.Context, names []string, headBytes int64) ([]KeyFacts, error)
	StringHead(ctx context.Context, name string, limit int64) (string, error)
	ScanEntries(ctx context.Context, name, keyType string, cursor uint64, count int64) ([]RawEntry, uint64, error)
	Range(ctx context.Context, name, keyType string, start, count int64) ([]RawEntry, error)
	StreamAfter(ctx context.Context, name, after string, count int64) ([]RawEntry, error)
	// ChangeKey watches the key, runs plan and applies its writes in one
	// transaction. It returns ErrConflict when the key changed in between.
	ChangeKey(ctx context.Context, name string, plan func(KeyTx) ([]KeyWrite, error)) (exists bool, err error)
	UnlinkKeys(ctx context.Context, names []string) (int64, error)
	// KeySizes returns the bytes that each key takes, without those that are gone.
	KeySizes(ctx context.Context, names []string) ([]int64, error)
}

// CheckKeyChanges refuses changes that are wrong for every type of key.
func CheckKeyChanges(changes []KeyChange) error {
	if len(changes) < 1 || len(changes) > MaxKeyChanges {
		return ErrInvalidKeyChange
	}
	seen := map[string]struct{}{}
	for _, change := range changes {
		switch {
		case change.Op != ChangeSet && change.Op != ChangeRemove:
			return ErrInvalidKeyChange
		case change.Field == nil && (change.Op == ChangeRemove || len(changes) > 1 || change.Value == nil || change.Expected == nil):
			return ErrInvalidKeyChange
		case change.Field == nil:
			continue
		}
		if _, dup := seen[*change.Field]; dup {
			return ErrInvalidKeyChange
		}
		seen[*change.Field] = struct{}{}
	}
	return nil
}

// EditKey applies all changes or none, and only while the key still has the type
// that was read. The result names the type even when the edit is refused, for
// the audit.
func (s *Service) EditKey(ctx context.Context, name, keyType string, changes []KeyChange) (KeyEdit, error) {
	var edit KeyEdit
	if err := CheckKeyChanges(changes); err != nil {
		return edit, err
	}
	if s == nil || s.client == nil {
		return edit, ErrNotConfigured
	}
	exists, err := s.client.ChangeKey(ctx, name, func(tx KeyTx) ([]KeyWrite, error) {
		now, err := tx.Type(ctx)
		if err != nil {
			return nil, err
		}
		if now == typeNone {
			return nil, ErrConflict
		}
		edit.Type = now
		if now != keyType {
			return nil, ErrConflict
		}
		return planChanges(ctx, tx, keyType, changes)
	})
	if err != nil {
		return edit, classifyKeyError(err)
	}
	edit.Exists = exists
	for _, change := range changes {
		if change.Op == ChangeRemove {
			edit.Removed++
		} else {
			edit.Set++
		}
	}
	return edit, nil
}

func planChanges(ctx context.Context, tx KeyTx, keyType string, changes []KeyChange) ([]KeyWrite, error) {
	wants := make([]KeyWant, 0, len(changes))
	for _, change := range changes {
		field, err := changeField(keyType, change)
		if err != nil {
			return nil, err
		}
		wants = append(wants, KeyWant{Field: field, Value: change.Expected != nil})
	}
	have, err := tx.Read(ctx, keyType, wants)
	if err != nil {
		return nil, err
	}
	// Redis deletes a key with its last entry, and adding one afterwards would
	// make a new key without the expiry. So everything is set before removing.
	var sets, removes []KeyWrite
	for i, change := range changes {
		write, needed, err := planChange(keyType, change, wants[i].Field, have[i])
		switch {
		case err != nil:
			return nil, err
		case !needed:
		case change.Op == ChangeRemove:
			removes = append(removes, write)
		default:
			sets = append(sets, write)
		}
	}
	return append(sets, removes...), nil
}

// changeField checks one change against the type of the key.
func changeField(keyType string, change KeyChange) (string, error) {
	if !knownKeyType(keyType) {
		return "", ErrUnsupportedType
	}
	if keyType == TypeString {
		if change.Field != nil && *change.Field != "" {
			return "", ErrInvalidKeyChange
		}
		if change.Op != ChangeSet {
			return "", ErrUnsupportedType
		}
		if change.Value == nil || change.Expected == nil {
			return "", ErrInvalidKeyChange
		}
		return "", nil
	}
	if change.Field == nil {
		return "", ErrInvalidKeyChange
	}
	field, set := *change.Field, change.Op == ChangeSet
	if (keyType == TypeList && !set) || (keyType == TypeStream && set) {
		return "", ErrUnsupportedType
	}
	ok := true
	switch keyType {
	case TypeHash:
		ok = !set || change.Value != nil
	case TypeList:
		index, err := strconv.ParseInt(field, 10, 64)
		ok = err == nil && index >= 0 && strconv.FormatInt(index, 10) == field && change.Value != nil && change.Expected != nil
	case TypeZSet:
		if set {
			ok = change.Value != nil
			if ok {
				_, ok = parseScore(*change.Value)
			}
		}
		if ok && change.Expected != nil {
			_, ok = parseScore(*change.Expected)
		}
	case TypeSet:
		ok = change.Value == nil || *change.Value == field
	case TypeStream:
		ok = validStreamID(field)
	}
	if !ok {
		return "", ErrInvalidKeyChange
	}
	return field, nil
}

func planChange(keyType string, change KeyChange, field string, have KeyHave) (write KeyWrite, needed bool, err error) {
	write.Field = field
	if change.Op == ChangeRemove {
		if !have.Exists || !sameValue(keyType, change.Expected, have.Value) {
			return write, false, ErrConflict
		}
		write.Op = map[string]WriteOp{TypeHash: RemoveHashField, TypeZSet: RemoveScore, TypeSet: RemoveMember, TypeStream: RemoveStreamEntry}[keyType]
		return write, true, nil
	}
	if keyType == TypeSet {
		write.Op = AddMember
		return write, !have.Exists, nil
	}
	if have.Exists != (change.Expected != nil) || !sameValue(keyType, change.Expected, have.Value) {
		return write, false, ErrConflict
	}
	write.Value = *change.Value
	switch keyType {
	case TypeString:
		write.Op = WriteString
	case TypeHash:
		write.Op = WriteHashField
		if have.Exists && have.TTLMS >= 0 {
			if have.TTLMS < minFieldLifetime {
				return write, false, ErrConflict
			}
			write.Op = WriteHashFieldKeepTTL
		}
	case TypeList:
		write.Op = WriteListItem
	case TypeZSet:
		score, _ := parseScore(*change.Value)
		write.Op, write.Value = WriteScore, formatScore(score)
	}
	return write, true, nil
}

func sameValue(keyType string, expected *string, now string) bool {
	if expected == nil || keyType == TypeSet || keyType == TypeStream {
		return true
	}
	if keyType != TypeZSet {
		return *expected == now
	}
	want, ok := parseScore(*expected)
	have, haveOK := parseScore(now)
	return ok && haveOK && want == have
}

func parseScore(text string) (float64, bool) {
	if !scoreRe.MatchString(text) {
		return 0, false
	}
	score, err := strconv.ParseFloat(text, 64)
	return score, err == nil
}

// formatScore is exact: parsing the text gives the same number.
func formatScore(score float64) string {
	switch {
	case math.IsInf(score, 1):
		return "inf"
	case math.IsInf(score, -1):
		return "-inf"
	case score == 0:
		return "0"
	}
	if size := math.Abs(score); size >= 1e-6 && size < 1e21 {
		return strconv.FormatFloat(score, 'f', -1, 64)
	}
	return strconv.FormatFloat(score, 'g', -1, 64)
}

func validStreamID(id string) bool {
	ms, seq, found := strings.Cut(id, "-")
	if !found {
		return false
	}
	for _, part := range []string{ms, seq} {
		n, err := strconv.ParseUint(part, 10, 64)
		if err != nil || strconv.FormatUint(n, 10) != part {
			return false
		}
	}
	return true
}

// SetKeyExpiry sets the time to live, or removes the expiry with nil.
func (s *Service) SetKeyExpiry(ctx context.Context, name string, seconds *int64) (keyType string, err error) {
	write := KeyWrite{Op: ClearExpiry}
	if seconds != nil {
		if *seconds < 1 || *seconds > MaxKeyTTL {
			return "", ErrInvalidKeyChange
		}
		write = KeyWrite{Op: SetExpiry, Value: strconv.FormatInt(*seconds, 10)}
	}
	if s == nil || s.client == nil {
		return "", ErrNotConfigured
	}
	_, err = s.client.ChangeKey(ctx, name, func(tx KeyTx) ([]KeyWrite, error) {
		found, err := tx.Type(ctx)
		if err != nil {
			return nil, err
		}
		if found == typeNone {
			return nil, ErrConflict
		}
		keyType = found
		return []KeyWrite{write}, nil
	})
	if err != nil {
		return keyType, classifyKeyError(err)
	}
	return keyType, nil
}

// DeleteKeys returns how many of the keys were still there.
func (s *Service) DeleteKeys(ctx context.Context, names []string) (int64, error) {
	if len(names) < 1 || len(names) > MaxKeyDeletes {
		return 0, ErrInvalidKeyChange
	}
	if s == nil || s.client == nil {
		return 0, ErrNotConfigured
	}
	deleted, err := s.client.UnlinkKeys(ctx, names)
	if err != nil {
		return 0, classifyKeyError(err)
	}
	return deleted, nil
}
