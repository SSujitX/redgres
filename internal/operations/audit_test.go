package operations

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/SSujitX/redgres/internal/audit"
)

func auditedOf(t *testing.T, db *sql.DB, requestID string) []string {
	t.Helper()
	page, err := audit.Store{DB: db}.List(t.Context(), 0, 100)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range page.Events {
		if e.RequestID == requestID {
			out = append(out, e.Actor+" "+e.Action+" "+e.Target+" "+e.Outcome+" "+e.ClientIP)
		}
	}
	slices.Reverse(out)
	return out
}

// A copy has more than one way to its end: the worker, a restart in the middle, a retry
// hours later. Each of them is in the audit log, once.
func TestEveryEndOfACopyIsInTheAuditLog(t *testing.T) {
	now := time.Date(2026, 12, 30, 6, 0, 0, 0, time.UTC)
	for name, tc := range map[string]struct {
		end  func(ctx context.Context, store Store, id string) error
		want []string
	}{
		"the worker is done": {func(ctx context.Context, store Store, id string) error {
			return store.Transition(ctx, id, Transition{From: StatusRunning, To: StatusSucceeded, Result: &DuplicateResult{Database: "shop_copy", Owner: "app_shop_copy", Source: "shop"}})
		}, []string{"success"}},
		"the worker gives up": {func(ctx context.Context, store Store, id string) error {
			return store.Transition(ctx, id, Transition{From: StatusRunning, To: StatusFailed})
		}, []string{"failure"}},
		"nothing was made before a restart": {func(ctx context.Context, store Store, _ string) error {
			return store.Reconcile(ctx, &fakeProbe{}, nil, now)
		}, []string{"failure"}},
		"nobody knows for an hour, then it was not made": {func(ctx context.Context, store Store, _ string) error {
			unknown := &fakeProbe{err: errors.New("no answer")}
			var errs error
			for i := range 3 {
				errs = errors.Join(errs, store.Reconcile(ctx, unknown, nil, now.Add(time.Duration(i)*30*time.Minute)))
			}
			return errors.Join(errs, store.Reconcile(ctx, &fakeProbe{}, nil, now.Add(2*time.Hour)))
		}, []string{audit.NoAnswer, "failure"}},
	} {
		t.Run(name, func(t *testing.T) {
			db, store := newTestDB(t)
			op, locks := queuedDuplicate(t, "shop", "shop_copy", "app_shop_copy")
			op.ClientIP = "198.51.100.9"
			ctx := t.Context()
			if err := errors.Join(store.InsertQueued(ctx, op, locks),
				store.Transition(ctx, op.ID, Transition{From: StatusQueued, To: StatusRunning, Phase: PhaseCloning}), tc.end(ctx, store, op.ID)); err != nil {
				t.Fatal(err)
			}
			var want []string
			for _, outcome := range append([]string{"started"}, tc.want...) {
				want = append(want, op.Actor+" postgres.database.duplicate shop_copy "+outcome+" 198.51.100.9")
			}
			if got := auditedOf(t, db, op.AcceptedRequestID); !slices.Equal(got, want) {
				t.Fatalf("%q\nwant %q", got, want)
			}
		})
	}
}

// Release 1.6.2 wrote no start.
func TestACopyThatAnOlderReleaseBeganHasItsEnd(t *testing.T) {
	db, store := newTestDB(t)
	op, locks := queuedDuplicate(t, "shop", "shop_copy", "app_shop_copy")
	if err := store.InsertQueued(t.Context(), op, locks); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`DELETE FROM audit_events`); err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(store.Transition(t.Context(), op.ID, Transition{From: StatusQueued, To: StatusRunning}),
		store.Transition(t.Context(), op.ID, Transition{From: StatusRunning, To: StatusFailed})); err != nil {
		t.Fatal(err)
	}
	if got := auditedOf(t, db, op.AcceptedRequestID); len(got) != 1 || got[0] != op.Actor+" postgres.database.duplicate shop_copy failure " {
		t.Fatalf("%q", got)
	}
}

// Without its line in the log no copy begins.
func TestACopyBeginsOnlyWithItsAuditEvent(t *testing.T) {
	db, store := newTestDB(t)
	if _, err := db.Exec(`DROP TABLE audit_events`); err != nil {
		t.Fatal(err)
	}
	op, locks := queuedDuplicate(t, "shop", "shop_copy", "app_shop_copy")
	if err := store.InsertQueued(t.Context(), op, locks); err == nil {
		t.Fatal("a copy began without an audit event")
	}
	if _, err := store.Get(t.Context(), op.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("the copy is there: %v", err)
	}
}
