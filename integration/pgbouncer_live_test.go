package integration

import (
	"context"
	"errors"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/SSujitX/redgres/internal/config"
	"github.com/SSujitX/redgres/internal/postgresadmin"
	"github.com/jackc/pgx/v5"
)

// TestLivePgBouncerConsole verifies the pooled admin path against a real
// PgBouncer: postgresadmin.PingPooled executes SHOW VERSION on the pgbouncer
// console database, and the HTTP /status pgbouncer component reports ok.
// Requires REDGRES_TEST_PGBOUNCER_PORT (a loopback PgBouncer port proxying to
// the same PostgreSQL); the disposable CI cells do not run PgBouncer, so this
// test skips when it is unset.
func TestLivePgBouncerConsole(t *testing.T) {
	clearInheritedRedgresEnv(t)
	host, port, passwordFile, ok := livePostgresEnv(t)
	if !ok {
		t.Skip(skipLiveEnv)
	}
	pooledPort := strings.TrimSpace(os.Getenv("REDGRES_TEST_PGBOUNCER_PORT"))
	if pooledPort == "" {
		t.Skip("REDGRES_TEST_PGBOUNCER_PORT not set")
	}
	if !allowedLoopbackHost(host) {
		t.Fatalf("REDGRES_TEST_POSTGRES_HOST %q is not loopback", host)
	}

	cfg := config.Config{
		Environment:           config.EnvironmentDevelopment,
		PostgresHost:          host,
		PostgresPort:          port,
		PostgresDatabase:      "postgres",
		PostgresUser:          "postgres",
		PostgresPasswordFile:  passwordFile,
		PostgresSSLMode:       "prefer",
		PostgresExpectedMajor: livePostgresExpectedMajor(t),
		PostgresPooledPort:    pooledPort,
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	svc, closer, err := postgresadmin.Open(ctx, cfg)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer closer()
	if err := svc.PingPooled(ctx); err != nil {
		t.Fatalf("PingPooled (SHOW VERSION on pgbouncer console): %v", err)
	}

	// HTTP /status must report the pgbouncer component ok.
	h, cookie, csrf, _, _, _ := buildLiveHTTPServer(t, func(c *config.Config) {
		c.PostgresPooledPort = pooledPort
	})
	states := statusStates(t, liveAuthed(t, h, http.MethodGet, "/api/v1/status", cookie, csrf, ""))
	if states["pgbouncer"] != "ok" {
		t.Fatalf("pgbouncer status = %q want ok (states %v)", states["pgbouncer"], states)
	}
}

// PgBouncer lets the console in even when it is full, so only a real one shows whether the
// page tells what an application gets.
func TestLivePgBouncerIsFull(t *testing.T) {
	pooledPort := strings.TrimSpace(os.Getenv("REDGRES_TEST_PGBOUNCER_PORT"))
	if pooledPort == "" {
		t.Skip("REDGRES_TEST_PGBOUNCER_PORT not set")
	}
	l := openLiveAdmin(t, true)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	name := "pooled_" + liveSuffix(t)
	l.dropLater(t, []string{name}, []string{name})
	created, err := l.svc.Create(ctx, name, name)
	if err != nil {
		t.Fatal(err)
	}
	var held []*pgx.Conn
	defer func() {
		for _, conn := range held {
			_ = conn.Close(context.Background())
		}
	}()
	const most = 1000
	for len(held) < most {
		conn, err := pgx.Connect(ctx, livePGDSN(l.host, pooledPort, name, name, created.Password))
		if err != nil {
			break
		}
		held = append(held, conn)
	}
	if len(held) == 0 || len(held) == most {
		t.Fatalf("PgBouncer took %d connections", len(held))
	}
	svc, closer, err := postgresadmin.Open(ctx, config.Config{
		Environment:          config.EnvironmentDevelopment,
		PostgresHost:         l.host,
		PostgresPort:         l.port,
		PostgresDatabase:     "postgres",
		PostgresUser:         "postgres",
		PostgresPasswordFile: os.Getenv("REDGRES_TEST_POSTGRES_PASSWORD_FILE"),
		PostgresSSLMode:      "prefer",
		PostgresPooledPort:   pooledPort,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer closer()
	var refused postgresadmin.Unavailable
	if err := svc.PingPooled(ctx); !errors.As(err, &refused) || refused.Reason != postgresadmin.ReasonTooManyConnections || !strings.Contains(refused.Message, "PgBouncer") || refused.Limit < len(held) {
		t.Fatalf("%d connections are open, and PgBouncer says %#v", len(held), err)
	}
	for _, conn := range held {
		_ = conn.Close(ctx)
	}
	held = nil
	for i := 0; ; i++ {
		if err = svc.PingPooled(ctx); err == nil {
			break
		}
		if i == 40 {
			t.Fatalf("every connection is closed, and PgBouncer says %#v", err)
		}
		time.Sleep(250 * time.Millisecond)
	}
	if err := svc.Ping(ctx); err != nil {
		t.Fatalf("PostgreSQL itself: %v", err)
	}
}
