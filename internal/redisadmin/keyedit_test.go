package redisadmin

import (
	"context"
	"errors"
	"reflect"
	"testing"
)

func editKeys() map[string]*MemoryKey {
	ttl := int64(60_000)
	return map[string]*MemoryKey{
		"s":  {Type: TypeString, Text: "old", TTLMS: &ttl},
		"h":  {Type: TypeHash, Hash: map[string]string{"a": "1", "b": "2"}, FieldTTL: map[string]int64{"b": 50_000}, TTLMS: &ttl},
		"h1": {Type: TypeHash, Hash: map[string]string{"a": "1"}, TTLMS: &ttl},
		"l":  {Type: TypeList, List: []string{"x", "y"}},
		"m":  {Type: TypeSet, Set: map[string]bool{"x": true}},
		"z":  {Type: TypeZSet, Scores: map[string]float64{"x": 1.5}},
		"x":  {Type: TypeStream, Stream: []RawEntry{{Field: "1-0"}, {Field: "2-0"}}},
		"j":  {Type: "ReJSON-RL"},
	}
}

func set(field, value, expected string) KeyChange {
	return KeyChange{Op: ChangeSet, Field: text(field), Value: text(value), Expected: text(expected)}
}

func add(field, value string) KeyChange {
	return KeyChange{Op: ChangeSet, Field: text(field), Value: text(value)}
}

func remove(field string) KeyChange {
	return KeyChange{Op: ChangeRemove, Field: text(field)}
}

func TestEditKeyWrites(t *testing.T) {
	for name, tc := range map[string]struct {
		key     string
		changes []KeyChange
		want    []KeyWrite
		exists  bool
	}{
		"string":     {"s", []KeyChange{{Op: ChangeSet, Value: text("new"), Expected: text("old")}}, []KeyWrite{{WriteString, "", "new"}}, true},
		"hash":       {"h", []KeyChange{set("a", "9", "1"), set("b", "8", "2"), add("c", "")}, []KeyWrite{{WriteHashField, "a", "9"}, {WriteHashFieldKeepTTL, "b", "8"}, {WriteHashField, "c", ""}}, true},
		"sets first": {"h1", []KeyChange{remove("a"), add("b", "1")}, []KeyWrite{{WriteHashField, "b", "1"}, {RemoveHashField, "a", ""}}, true},
		"list":       {"l", []KeyChange{set("1", "z", "y")}, []KeyWrite{{WriteListItem, "1", "z"}}, true},
		"set":        {"m", []KeyChange{{Op: ChangeSet, Field: text("y")}, add("x", "x")}, []KeyWrite{{AddMember, "y", ""}}, true},
		"scores":     {"z", []KeyChange{set("x", "+INF", "1.50"), add("y", "-1e3")}, []KeyWrite{{WriteScore, "x", "inf"}, {WriteScore, "y", "-1000"}}, true},
		"stream":     {"x", []KeyChange{remove("1-0")}, []KeyWrite{{RemoveStreamEntry, "1-0", ""}}, true},
		"last entry": {"z", []KeyChange{remove("x")}, []KeyWrite{{RemoveScore, "x", ""}}, false},
	} {
		svc, mem := keyService(editKeys())
		edit, err := svc.EditKey(context.Background(), tc.key, mem.Keys[tc.key].Type, tc.changes)
		if err != nil || edit.Exists != tc.exists || edit.Set+edit.Removed != len(tc.changes) || !reflect.DeepEqual(mem.Writes, tc.want) {
			t.Errorf("%s: %+v %v, writes %+v", name, edit, err, mem.Writes)
		}
	}
	svc, mem := keyService(editKeys())
	if _, err := svc.EditKey(context.Background(), "h1", TypeHash, []KeyChange{remove("a"), add("b", "1")}); err != nil || mem.Keys["h1"].TTLMS == nil {
		t.Errorf("renaming the only field dropped the expiry: %v", err)
	}
}

func TestEditKeyRefusals(t *testing.T) {
	one := func(c KeyChange) []KeyChange { return []KeyChange{c} }
	many := make([]KeyChange, 0, MaxKeyChanges+1)
	for i := range MaxKeyChanges + 1 {
		many = append(many, remove(string(rune('a'+i))))
	}
	for name, tc := range map[string]struct {
		key     string
		changes []KeyChange
		want    error
	}{
		"value differs":        {"s", one(KeyChange{Op: ChangeSet, Value: text("n"), Expected: text("other")}), ErrConflict},
		"gone":                 {"absent", one(KeyChange{Op: ChangeSet, Value: text("n"), Expected: text("")}), ErrConflict},
		"one of two differs":   {"h", []KeyChange{set("a", "9", "1"), set("b", "9", "1")}, ErrConflict},
		"field was added":      {"h", one(add("a", "9")), ErrConflict},
		"field is gone":        {"h", one(set("zz", "9", "")), ErrConflict},
		"remove gone field":    {"h", one(remove("zz")), ErrConflict},
		"remove other value":   {"h", one(KeyChange{Op: ChangeRemove, Field: text("a"), Expected: text("7")}), ErrConflict},
		"list moved":           {"l", one(set("0", "z", "y")), ErrConflict},
		"list is shorter":      {"l", one(set("9", "z", "y")), ErrConflict},
		"score differs":        {"z", one(set("x", "2", "1.6")), ErrConflict},
		"entry is gone":        {"x", one(remove("3-0")), ErrConflict},
		"hash without field":   {"h", one(KeyChange{Op: ChangeSet, Value: text("n"), Expected: text("o")}), ErrInvalidKeyChange},
		"string with field":    {"s", one(remove("a")), ErrInvalidKeyChange},
		"list remove":          {"l", one(remove("0")), ErrUnsupportedType},
		"stream set":           {"x", one(add("1-0", "x")), ErrUnsupportedType},
		"module":               {"j", one(remove("a")), ErrUnsupportedType},
		"nan":                  {"z", one(set("x", "nan", "1.5")), ErrInvalidKeyChange},
		"hex score":            {"z", one(set("x", "0x1p3", "1.5")), ErrInvalidKeyChange},
		"score with space":     {"z", one(set("x", " 1", "1.5")), ErrInvalidKeyChange},
		"score overflow":       {"z", one(set("x", "1e999", "1.5")), ErrInvalidKeyChange},
		"negative index":       {"l", one(set("-1", "z", "y")), ErrInvalidKeyChange},
		"index 01":             {"l", one(set("01", "z", "y")), ErrInvalidKeyChange},
		"list without read":    {"l", one(add("0", "z")), ErrInvalidKeyChange},
		"set value":            {"m", one(add("y", "z")), ErrInvalidKeyChange},
		"stream id":            {"x", one(remove("*")), ErrInvalidKeyChange},
		"nothing":              {"h", nil, ErrInvalidKeyChange},
		"too many":             {"h", many, ErrInvalidKeyChange},
		"twice":                {"h", []KeyChange{remove("a"), set("a", "1", "1")}, ErrInvalidKeyChange},
		"unknown op":           {"h", one(KeyChange{Op: "rename", Field: text("a")}), ErrInvalidKeyChange},
		"string without value": {"s", one(KeyChange{Op: ChangeSet, Expected: text("old")}), ErrInvalidKeyChange},
		"string unread":        {"s", one(KeyChange{Op: ChangeSet, Value: text("n")}), ErrInvalidKeyChange},
	} {
		svc, mem := keyService(editKeys())
		keyType := TypeString
		if key := mem.Keys[tc.key]; key != nil {
			keyType = key.Type
		}
		if _, err := svc.EditKey(context.Background(), tc.key, keyType, tc.changes); !errors.Is(err, tc.want) {
			t.Errorf("%s: %v, want %v", name, err, tc.want)
		}
		if len(mem.Writes) != 0 || !reflect.DeepEqual(mem.Keys, editKeys()) {
			t.Errorf("%s: something was written: %+v", name, mem.Writes)
		}
	}
}

func TestEditKeyRefusesAnotherType(t *testing.T) {
	// The member exists in the set too, and nothing else would tell them apart.
	keys := map[string]*MemoryKey{
		"k": {Type: TypeSet, Set: map[string]bool{"a": true}},
		"s": {Type: TypeString, Text: "1"},
	}
	for _, tc := range []struct {
		key, read string
		change    KeyChange
	}{
		{"k", TypeHash, remove("a")},
		{"k", TypeZSet, remove("a")},
		{"k", "", remove("a")},
		{"s", TypeHash, KeyChange{Op: ChangeSet, Value: text("2"), Expected: text("1")}},
	} {
		svc, mem := keyService(keys)
		edit, err := svc.EditKey(context.Background(), tc.key, tc.read, []KeyChange{tc.change})
		if !errors.Is(err, ErrConflict) || edit.Type != keys[tc.key].Type || len(mem.Writes) != 0 {
			t.Errorf("%s read as %q: %+v %v, writes %+v", tc.key, tc.read, edit, err, mem.Writes)
		}
	}
}

func TestEditKeyRefusesAChangeBetweenReadAndWrite(t *testing.T) {
	svc, mem := keyService(editKeys())
	mem.BeforeExec = func() { mem.Keys["h"].Hash["other"] = "1" }
	if edit, err := svc.EditKey(context.Background(), "h", TypeHash, []KeyChange{set("a", "9", "1")}); !errors.Is(err, ErrConflict) || edit.Type != TypeHash {
		t.Fatalf("changed: %+v %v", edit, err)
	}
	mem.BeforeExec = func() { delete(mem.Keys, "s") }
	if _, err := svc.EditKey(context.Background(), "s", TypeString, []KeyChange{{Op: ChangeSet, Value: text("n"), Expected: text("old")}}); !errors.Is(err, ErrConflict) || mem.Keys["s"] != nil {
		t.Fatalf("vanished: %v", err)
	}
	mem.BeforeExec = nil
	mem.Keys["h"].FieldTTL["b"] = 10
	if _, err := svc.EditKey(context.Background(), "h", TypeHash, []KeyChange{set("b", "9", "2")}); !errors.Is(err, ErrConflict) {
		t.Fatalf("field about to run out: %v", err)
	}
	for _, failure := range []error{ErrRefused, ErrOutcomeUnknown, ErrPermissionDenied} {
		mem.WriteErr = failure
		if _, err := svc.EditKey(context.Background(), "h", TypeHash, []KeyChange{set("a", "9", "1")}); !errors.Is(err, failure) {
			t.Errorf("%v became %v", failure, err)
		}
	}
}

func TestKeyExpiryAndDelete(t *testing.T) {
	svc, mem := keyService(editKeys())
	hour, zero, far := int64(3600), int64(0), int64(MaxKeyTTL+1)
	if keyType, err := svc.SetKeyExpiry(context.Background(), "l", &hour); err != nil || keyType != TypeList || *mem.Keys["l"].TTLMS != 3_600_000 {
		t.Fatalf("set: %s %v", keyType, err)
	}
	if _, err := svc.SetKeyExpiry(context.Background(), "l", nil); err != nil || mem.Keys["l"].TTLMS != nil {
		t.Fatalf("clear: %v", err)
	}
	for _, seconds := range []*int64{&zero, &far} {
		if _, err := svc.SetKeyExpiry(context.Background(), "l", seconds); !errors.Is(err, ErrInvalidKeyChange) {
			t.Errorf("%d seconds: %v", *seconds, err)
		}
	}
	if _, err := svc.SetKeyExpiry(context.Background(), "absent", nil); !errors.Is(err, ErrConflict) {
		t.Errorf("absent: %v", err)
	}
	if n, err := svc.DeleteKeys(context.Background(), []string{"l", "h", "absent", "l"}); err != nil || n != 2 {
		t.Fatalf("delete: %d %v", n, err)
	}
	for _, names := range [][]string{nil, make([]string, MaxKeyDeletes+1)} {
		if _, err := svc.DeleteKeys(context.Background(), names); !errors.Is(err, ErrInvalidKeyChange) {
			t.Errorf("%d names: %v", len(names), err)
		}
	}
}

func TestScoreTextIsExact(t *testing.T) {
	for _, in := range []string{"0.1", "-3", "1e21", "1e-9", "9007199254740993", "inf", "-inf", "0"} {
		score, ok := parseScore(in)
		back, backOK := parseScore(formatScore(score))
		if !ok || !backOK || score != back {
			t.Errorf("%s -> %s", in, formatScore(score))
		}
	}
	if formatScore(1734900000000) != "1734900000000" {
		t.Errorf("a time in milliseconds reads as %s", formatScore(1734900000000))
	}
}
