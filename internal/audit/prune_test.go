package audit

import (
	"context"
	"slices"
	"testing"
	"time"
)

func auditActions(t *testing.T, store Store) []string {
	t.Helper()
	rows, err := store.DB.Query(`SELECT action || ':' || outcome FROM audit_events ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var item string
		if err := rows.Scan(&item); err != nil {
			t.Fatal(err)
		}
		out = append(out, item)
	}
	return out
}

func TestPruneDropsEventsOlderThanTheChosenDays(t *testing.T) {
	store := listTestStore(t)
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	for name, age := range map[string]int{"400": 400, "364": 364, "100": 100, "89": 89, "31": 31, "29": 29, "0": 0} {
		insertAt(t, store, name, now.AddDate(0, 0, -age).Format(time.RFC3339Nano), nil, nil, nil)
	}
	for _, tc := range []struct {
		days    int
		removed int64
	}{{365, 1}, {365, 0}, {90, 2}, {180, 0}, {30, 2}} {
		if removed, err := store.Prune(context.Background(), now, tc.days); err != nil || removed != tc.removed {
			t.Fatalf("%d days: removed = %d err = %v", tc.days, removed, err)
		}
	}
	got := auditActions(t, store)
	slices.Sort(got)
	if !slices.Equal(got, []string{"0:success", "29:success"}) {
		t.Fatalf("left = %v", got)
	}
}

func TestPruneRejectedLoginsCannotPushOutHistory(t *testing.T) {
	store := listTestStore(t)
	now := time.Now().UTC()
	insertAt(t, store, "postgres.database.drop", now.Format(time.RFC3339Nano), nil, nil, nil)
	for i := 0; i < 50; i++ {
		if err := store.Record("admin", "owner.login", "admin", "failure", "id", "192.0.2.1", nil); err != nil {
			t.Fatal(err)
		}
	}
	insertAt(t, store, "owner.login", now.Format(time.RFC3339Nano), nil, nil, nil)
	if _, err := store.prune(context.Background(), now, 365, 10, 3, 10); err != nil {
		t.Fatal(err)
	}
	got := auditActions(t, store)
	if len(got) != 5 || got[0] != "postgres.database.drop:success" || got[4] != "owner.login:success" {
		t.Fatalf("left = %v", got)
	}
}

func TestPruneWrongKeysCannotPushOutHistory(t *testing.T) {
	store := listTestStore(t)
	insertAt(t, store, "postgres.database.drop", time.Now().UTC().Format(time.RFC3339Nano), "admin", nil, nil)
	for range 20 {
		if err := store.Record("", "apikey.refused", "", "rate_limited", "id", "192.0.2.1", nil); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := store.prune(context.Background(), time.Now(), 365, 10, 3, 10); err != nil {
		t.Fatal(err)
	}
	if got := auditActions(t, store); len(got) != 4 || got[0] != "postgres.database.drop:success" {
		t.Fatalf("left = %v", got)
	}
}

func TestPruneOneKeyOnlyPushesOutItsOwnRows(t *testing.T) {
	store := listTestStore(t)
	record := func(actor, action string, times int) {
		t.Helper()
		for range times {
			if err := store.Record(actor, action, "x", "success", "id", "192.0.2.1", nil); err != nil {
				t.Fatal(err)
			}
		}
	}
	record("admin", "postgres.database.drop", 1)
	record("key quiet", "postgres.database.drop", 2)
	record("key noisy", "postgres.database.create", 1)
	// Somebody typed the name of the key at the sign-in page.
	record("key noisy", "owner.login", 1)
	record("key noisy", "postgres.database.truncate", 45)
	// Nothing goes while there is room for all of it.
	if removed, err := store.prune(context.Background(), time.Now(), 365, 50, 3, 5); err != nil || removed != 0 {
		t.Fatalf("with room left: removed = %d err = %v", removed, err)
	}
	removed, err := store.prune(context.Background(), time.Now(), 365, 10, 3, 5)
	if err != nil || removed != 41 {
		t.Fatalf("removed = %d err = %v", removed, err)
	}
	want := []string{"postgres.database.drop:success", "postgres.database.drop:success", "postgres.database.drop:success", "owner.login:success"}
	for range 5 {
		want = append(want, "postgres.database.truncate:success")
	}
	if got := auditActions(t, store); !slices.Equal(got, want) {
		t.Fatalf("left = %v", got)
	}
}

// Anybody who reaches the setup page can cause these, so they never push out the rest.
func TestPruneCutsRefusedSetupsFirst(t *testing.T) {
	store := listTestStore(t)
	record := func(outcome string, times int) {
		t.Helper()
		for range times {
			if err := store.Record("", "owner.create", "", outcome, "id", "192.0.2.1", map[string]any{"how": "browser"}); err != nil {
				t.Fatal(err)
			}
		}
	}
	record("success", 1)
	record("rate_limited", 30)
	if removed, err := store.prune(context.Background(), time.Now(), 365, 10, 3, 5); err != nil || removed != 27 {
		t.Fatalf("removed = %d err = %v", removed, err)
	}
	if got := auditActions(t, store); got[0] != "owner.create:success" || len(got) != 4 {
		t.Fatalf("left = %v", got)
	}
}

func TestPruneKeepsNewestRows(t *testing.T) {
	store := listTestStore(t)
	ids := seedEvents(t, store, 8)
	removed, err := store.prune(context.Background(), time.Now(), 365, 5, 5, 5)
	if err != nil || removed != 3 {
		t.Fatalf("removed = %d err = %v", removed, err)
	}
	var oldest int64
	if err := store.DB.QueryRow(`SELECT min(id) FROM audit_events`).Scan(&oldest); err != nil {
		t.Fatal(err)
	}
	if oldest != ids[3] {
		t.Fatalf("oldest = %d want %d", oldest, ids[3])
	}
	if removed, err := store.prune(context.Background(), time.Now(), 365, 5, 5, 5); err != nil || removed != 0 {
		t.Fatalf("second prune removed = %d err = %v", removed, err)
	}
}

func TestPruneDeletesMoreThanOneBatch(t *testing.T) {
	store := listTestStore(t)
	const old = 2*pruneBatch + 1
	if _, err := store.DB.Exec(`WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < ?)
INSERT INTO audit_events (action, outcome, request_id, created_at) SELECT 'old', 'success', '', '2025-01-01T00:00:00Z' FROM n`, old); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	insertAt(t, store, "new", now.Format(time.RFC3339Nano), nil, nil, nil)
	if removed, err := store.Prune(context.Background(), now, 30); err != nil || removed != old {
		t.Fatalf("removed = %d err = %v", removed, err)
	}
	if got := auditActions(t, store); len(got) != 1 || got[0] != "new:success" {
		t.Fatalf("left = %v", got)
	}
}
