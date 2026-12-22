package audit

import (
	"context"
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

func TestPruneDropsEventsPastRetentionAge(t *testing.T) {
	store := listTestStore(t)
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	insertAt(t, store, "too.old", now.Add(-RetentionAge-48*time.Hour).Format(time.RFC3339Nano), nil, nil, nil)
	insertAt(t, store, "inside", now.Add(-RetentionAge+time.Hour).Format(time.RFC3339Nano), nil, nil, nil)
	insertAt(t, store, "recent", now.Format(time.RFC3339Nano), nil, nil, nil)
	removed, err := store.Prune(context.Background(), now)
	if err != nil || removed != 1 {
		t.Fatalf("removed = %d err = %v", removed, err)
	}
	if got := auditActions(t, store); len(got) != 2 || got[0] != "inside:success" || got[1] != "recent:success" {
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
	if _, err := store.prune(context.Background(), now, 10, 3); err != nil {
		t.Fatal(err)
	}
	got := auditActions(t, store)
	if len(got) != 5 || got[0] != "postgres.database.drop:success" || got[4] != "owner.login:success" {
		t.Fatalf("left = %v", got)
	}
}

func TestPruneKeepsNewestRows(t *testing.T) {
	store := listTestStore(t)
	ids := seedEvents(t, store, 8)
	removed, err := store.prune(context.Background(), time.Now(), 5, 5)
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
	if removed, err := store.prune(context.Background(), time.Now(), 5, 5); err != nil || removed != 0 {
		t.Fatalf("second prune removed = %d err = %v", removed, err)
	}
}
