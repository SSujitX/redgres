package integration

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/SSujitX/redgres/internal/postgresadmin"
)

// A lock on pg_database makes DROP DATABASE slow, as a busy server does. pgx used
// to cancel it on the server after 18 seconds.
func TestLiveSlowDropIsNeverCancelled(t *testing.T) {
	if testing.Short() {
		t.Skip("waits for the real drop bound")
	}
	pg := openLiveAdmin(t, true)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	suffix := liveSuffix(t)
	name, owner := "slow_"+suffix, "app_slow_"+suffix
	pg.dropLater(t, []string{name}, []string{owner})
	if _, err := pg.svc.Create(ctx, name, owner); err != nil {
		t.Fatal(err)
	}
	mustExec(t, pg.super, "BEGIN")
	mustExec(t, pg.super, "LOCK TABLE pg_catalog.pg_database IN SHARE MODE")

	_, err := pg.svc.Drop(ctx, name)
	var unfinished postgresadmin.DropUnfinished
	if !errors.As(err, &unfinished) {
		t.Fatalf("Drop during the lock = %v", err)
	}
	if !pg.exists(t, "pg_database", "datname", name) {
		t.Fatal("the database is gone although the drop was blocked")
	}
	var inProgress postgresadmin.DropInProgress
	if _, err := pg.svc.Drop(ctx, name); !errors.As(err, &inProgress) {
		t.Fatalf("second drop = %v", err)
	}
	mustExec(t, pg.super, "COMMIT")
	select {
	case final := <-unfinished.Final:
		if final.Err != nil || final.Result.Dropped != name || final.Result.DroppedRole != owner {
			t.Fatalf("final = %+v", final)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("the drop did not finish after the lock was released")
	}
	if _, err := pg.svc.Details(ctx, name); !errors.Is(err, postgresadmin.ErrNotFound) {
		t.Fatalf("Details after the drop = %v", err)
	}
	if pg.exists(t, "pg_roles", "rolname", owner) {
		t.Fatal("the project role was left behind")
	}
}
