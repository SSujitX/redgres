package integration

import (
	"context"
	"os"
	"testing"
	"time"
)

var compLiveDB = "comp_live_" + runID

// TestLiveCreateCompensation verifies PG-003 against a real PostgreSQL: when the
// password cannot be saved, neither the role nor the database is there.
func TestLiveCreateCompensation(t *testing.T) {
	clearInheritedRedgresEnv(t)
	svc, host, port := openLivePostgresService(t)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	password := livePGPassword(t, os.Getenv("REDGRES_TEST_POSTGRES_PASSWORD_FILE"))
	superConn := livePGConn(t, host, port, "postgres", "postgres", password)
	vaultConn := livePGConn(t, host, port, "database_console_vault", "postgres", password)

	if _, err := vaultConn.Exec(ctx, "DROP TABLE public.project_credentials"); err != nil {
		t.Fatalf("drop vault table: %v", err)
	}
	t.Cleanup(func() {
		// Restore the vault table for later tests in the same package run and
		// remove any leftover partial create.
		cleanCtx, cleanCancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cleanCancel()
		vconn := livePGConn(t, host, port, "database_console_vault", "postgres", password)
		_, _ = vconn.Exec(cleanCtx, "CREATE TABLE IF NOT EXISTS public.project_credentials (role_name text PRIMARY KEY, encrypted_password text NOT NULL, updated_at timestamptz NOT NULL DEFAULT now())")
		_, _ = svc.Drop(cleanCtx, compLiveDB)
	})

	if _, err := svc.Create(ctx, compLiveDB, "app_"+compLiveDB); err == nil {
		t.Fatal("Create must fail when the vault INSERT fails")
	}

	var roleExists bool
	if err := superConn.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = $1)", "app_"+compLiveDB).Scan(&roleExists); err != nil {
		t.Fatalf("role check: %v", err)
	}
	if roleExists {
		t.Fatal("a role exists without its saved password")
	}
	var dbExists bool
	if err := superConn.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM pg_database WHERE datname = $1)", compLiveDB).Scan(&dbExists); err != nil {
		t.Fatalf("database check: %v", err)
	}
	if dbExists {
		t.Fatal("the database exists")
	}
}
