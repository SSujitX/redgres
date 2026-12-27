package backupwork

import (
	"slices"
	"strings"
	"testing"
	"time"
)

// The rule itself is tested where it works, in backupops. Here is what the console asks.
func TestWhatMayGoForRoom(t *testing.T) {
	now := time.Date(2026, 12, 28, 12, 0, 0, 0, time.Local)
	set := func(id string, hours int, by By) StoredSet {
		return StoredSet{ID: id, At: now.Add(-time.Duration(hours) * time.Hour), By: by, Bytes: 10, Tested: true, Verified: []string{"shop"}, Dumped: []string{"shop"}, Redis: true, Records: true}
	}
	sets := []StoredSet{set("newest", 1, ByOwner), set("second", 2, ByOwner), set("noon", 3, ByOwner), set("night", 9, ByTimer), set("early", 11, ByTimer),
		set("yesterday", 20, ByOwner), set("yesterday early", 30, ByOwner), set("old", 60, ByTimer), set("older", 61, ByTimer)}
	names := func(sets []StoredSet) (names []string) {
		for _, one := range sets {
			names = append(names, one.ID)
		}
		return names
	}
	rule := Retain(sets, 7, now, nil)
	if got := names(rule.Spare); !slices.Equal(got, []string{"yesterday early", "early", "noon"}) || !slices.Equal(rule.Old, []string{"older"}) {
		t.Errorf("spare %q, old %q", got, rule.Old)
	}
	if rule = Retain(sets, 7, now, nil, "early"); slices.Contains(names(rule.Spare), "early") {
		t.Error("the one that the deletion of a database asks for may go")
	}
	rule = Retain(sets, 7, now, nil)
	for _, tc := range []struct {
		free, least, want int64
		goes              string
	}{
		{100, 50, 90, ""},
		{40, 40, 60, "yesterday early early"},
		{40, 50, 80, "yesterday early"}, // all three are not enough for the test, and one is for the backup
		{40, 71, 99, ""},                // nor for the backup
		{40, 70, 99, "yesterday early early noon"},
	} {
		if got := strings.Join(names(ForRoom(rule.Spare, tc.free, tc.least, tc.want)), " "); got != tc.goes {
			t.Errorf("%+v: %q", tc, got)
		}
	}
}

func TestABackupMayNameOthersThatGo(t *testing.T) {
	ids := func(n int) (ids []string) {
		for range n {
			ids = append(ids, id)
		}
		return ids
	}
	for _, tc := range []struct {
		remove []string
		good   bool
	}{{nil, true}, {ids(MaxRemove), true}, {ids(MaxRemove + 1), false}, {[]string{"../../etc"}, false}} {
		if err := (BackupRequest{ID: id, At: time.Now(), Remove: tc.remove}).Validate(); (err == nil) != tc.good {
			t.Errorf("%d of them: %v", len(tc.remove), err)
		}
	}
}

func TestWhoMadeABackupStandsInItsHead(t *testing.T) {
	for text, want := range map[string]By{
		`{"kind":"redgres-backup","version":1,"made_at":"2026-12-28T02:30:00Z","by":"timer","server":`: ByTimer,
		`{"by":"owner"}`: ByOwner,
		`{"by":"cron"}`:  ByUnknown,
		`{"databases":[{"name":"x","comment":"\"by\":\"owner\""}]}`: ByUnknown,
		"": ByUnknown,
	} {
		if got := MadeBy(strings.NewReader(text)); got != want {
			t.Errorf("%s: %q", text, got)
		}
	}
}
