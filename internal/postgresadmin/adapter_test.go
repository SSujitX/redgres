package postgresadmin

import (
	"context"
	"errors"
	"net"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/SSujitX/redgres/internal/config"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgproto3"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Another account of the server listens on the port while PostgreSQL is down.
func TestWhoeverTakesThePortDoesNotGetThePassword(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	got := make(chan string, 1)
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		server := pgproto3.NewBackend(conn, conn)
		_, _ = server.ReceiveStartupMessage()
		server.Send(&pgproto3.AuthenticationCleartextPassword{})
		_ = server.Flush()
		_ = server.SetAuthType(pgproto3.AuthTypeCleartextPassword)
		if message, err := server.Receive(); err == nil {
			if password, ok := message.(*pgproto3.PasswordMessage); ok {
				got <- password.Password
				return
			}
		}
		got <- ""
	}()
	port := strconv.Itoa(listener.Addr().(*net.TCPAddr).Port)
	cfg := config.Config{PostgresHost: "127.0.0.1", PostgresPort: port, PostgresPooledPort: port, PostgresDatabase: "postgres", PostgresUser: "redgres_admin", PostgresSSLMode: "disable"}
	admin, err := adminPoolConfig(cfg, "canary-password")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	if conn, err := pgx.ConnectConfig(ctx, admin.ConnConfig); err == nil {
		_ = conn.Close(ctx)
		t.Error("it is taken for PostgreSQL")
	}
	select {
	case password := <-got:
		if password != "" {
			t.Errorf("it got the password %q", password)
		}
	case <-ctx.Done():
		t.Error("nothing was asked")
	}

	// The same for PgBouncer. Another server of the owner says itself how he signs in.
	pooled, err := pooledPoolConfig(cfg, "canary-password")
	if err != nil || pooled.ConnConfig.RequireAuth == "" {
		t.Errorf("PgBouncer: %v", err)
	}
	for host, want := range map[string]string{"localhost": "!password", "::1": "!password", "db.example.test": "", "/run/postgresql": ""} {
		cfg.PostgresHost = host
		if other, err := adminPoolConfig(cfg, "canary-password"); err != nil || other.ConnConfig.RequireAuth != want {
			t.Errorf("%s: %v", host, err)
		}
	}
}

func TestPooledPoolConfigUsesSimpleProtocolAndPgbouncerDB(t *testing.T) {
	cfg := config.Config{
		PostgresHost:       "127.0.0.1",
		PostgresPort:       "5432",
		PostgresDatabase:   "postgres",
		PostgresUser:       "redgres_console",
		PostgresSSLMode:    "prefer",
		PostgresPooledPort: "6432",
	}
	poolCfg, err := pooledPoolConfig(cfg, "unused-password")
	if err != nil {
		t.Fatal(err)
	}
	if poolCfg.ConnConfig.DefaultQueryExecMode != pgx.QueryExecModeSimpleProtocol {
		t.Fatalf("DefaultQueryExecMode = %v want QueryExecModeSimpleProtocol", poolCfg.ConnConfig.DefaultQueryExecMode)
	}
	if poolCfg.ConnConfig.DefaultQueryExecMode == pgx.QueryExecModeExec {
		t.Fatal("must not use QueryExecModeExec (extended protocol)")
	}
	if poolCfg.ConnConfig.Database != "pgbouncer" {
		t.Fatalf("database = %q", poolCfg.ConnConfig.Database)
	}
	if poolCfg.ConnConfig.Port != 6432 {
		t.Fatalf("port = %d", poolCfg.ConnConfig.Port)
	}
	for _, fb := range poolCfg.ConnConfig.Fallbacks {
		if fb.Port != 6432 {
			t.Fatalf("sslmode=prefer fallback port = %d want 6432 (post-parse port loss)", fb.Port)
		}
	}
	if poolCfg.ConnConfig.Host != "127.0.0.1" {
		t.Fatalf("host = %q", poolCfg.ConnConfig.Host)
	}
	if poolCfg.ConnConfig.User != "redgres_console" {
		t.Fatalf("user = %q", poolCfg.ConnConfig.User)
	}
	if poolCfg.MinConns != 0 {
		t.Fatalf("MinConns = %d (startup must not connect)", poolCfg.MinConns)
	}
	if poolCfg.ShouldPing == nil {
		t.Fatal("pooled pool must disable acquire Ping")
	}
	if poolCfg.ShouldPing(context.Background(), pgxpool.ShouldPingParams{IdleDuration: time.Hour}) {
		t.Fatal("ShouldPing must not ping the PgBouncer console")
	}
}

func TestAdminPoolConfigKeepsExtendedProtocolAndCatalogDB(t *testing.T) {
	cfg := config.Config{
		PostgresHost:     "127.0.0.1",
		PostgresPort:     "5432",
		PostgresDatabase: "postgres",
		PostgresUser:     "redgres_console",
		PostgresSSLMode:  "prefer",
	}
	poolCfg, err := adminPoolConfig(cfg, "unused-password")
	if err != nil {
		t.Fatal(err)
	}
	if poolCfg.ConnConfig.DefaultQueryExecMode == pgx.QueryExecModeSimpleProtocol {
		t.Fatal("admin pool must not use QueryExecModeSimpleProtocol")
	}
	if path := poolCfg.ConnConfig.RuntimeParams["search_path"]; path != "pg_catalog" {
		t.Fatalf("search_path = %q: a function that a project put into this database would run", path)
	}
	if poolCfg.ConnConfig.Database != "postgres" {
		t.Fatalf("database = %q", poolCfg.ConnConfig.Database)
	}
	if poolCfg.ConnConfig.Port != 5432 {
		t.Fatalf("port = %d", poolCfg.ConnConfig.Port)
	}
	for _, fb := range poolCfg.ConnConfig.Fallbacks {
		if fb.Port != 5432 {
			t.Fatalf("sslmode=prefer fallback port = %d want 5432 (post-parse port loss)", fb.Port)
		}
	}
}

func TestPoolConfigPreferFallbackCarriesCustomPort(t *testing.T) {
	cfg := config.Config{
		PostgresHost:       "127.0.0.1",
		PostgresPort:       "55432",
		PostgresDatabase:   "postgres",
		PostgresUser:       "redgres_console",
		PostgresSSLMode:    "prefer",
		PostgresPooledPort: "56432",
	}
	admin, err := adminPoolConfig(cfg, "unused-password")
	if err != nil {
		t.Fatal(err)
	}
	if admin.ConnConfig.Port != 55432 {
		t.Fatalf("admin port = %d want 55432", admin.ConnConfig.Port)
	}
	if len(admin.ConnConfig.Fallbacks) == 0 {
		t.Fatal("sslmode=prefer must produce a plaintext fallback")
	}
	for _, fb := range admin.ConnConfig.Fallbacks {
		if fb.Port != 55432 {
			t.Fatalf("admin fallback port = %d want 55432 (post-parse port loss)", fb.Port)
		}
	}
	pooled, err := pooledPoolConfig(cfg, "unused-password")
	if err != nil {
		t.Fatal(err)
	}
	if pooled.ConnConfig.Port != 56432 {
		t.Fatalf("pooled port = %d want 56432", pooled.ConnConfig.Port)
	}
	for _, fb := range pooled.ConnConfig.Fallbacks {
		if fb.Port != 56432 {
			t.Fatalf("pooled fallback port = %d want 56432 (post-parse port loss)", fb.Port)
		}
	}
}

func TestCatalogSQLStaysOnDirectAndPooledProbeIsShowVersion(t *testing.T) {
	if strings.Contains(catalogSQL, "SHOW VERSION") || strings.Contains(catalogSQL, "pgbouncer") {
		t.Fatal("catalog SQL must stay on the 5432 admin path")
	}
	if pooledShowVersionSQL != "SHOW VERSION" {
		t.Fatalf("pooled probe SQL = %q", pooledShowVersionSQL)
	}
	if strings.Contains(listConnectionGroupsSQL, "SHOW VERSION") {
		t.Fatal("connection groups SQL must stay on 5432")
	}
}

func TestPoolCatalogPingPooledNilObserverIsNotConfigured(t *testing.T) {
	var c PoolCatalog
	if err := c.PingPooled(context.Background()); err != ErrNotConfigured {
		t.Fatalf("err = %v", err)
	}
}

func TestMapVaultErrorMapsMissingCatalogAndUndefinedTable(t *testing.T) {
	for _, code := range []string{"3D000", "42P01"} {
		err := mapVaultError(&pgconn.PgError{Code: code, Message: "canary postgresql://secret"})
		if !errors.Is(err, ErrVaultUnavailable) {
			t.Fatalf("%s: %v", code, err)
		}
		if errors.Is(err, ErrUnavailable) {
			t.Fatalf("%s mapped to ErrUnavailable", code)
		}
		if strings.Contains(err.Error(), "canary") || strings.Contains(err.Error(), "secret") || strings.Contains(err.Error(), "postgresql://") {
			t.Fatalf("leaked %v", err)
		}
	}
	if !errors.Is(mapVaultError(ErrUnavailable), ErrVaultUnavailable) {
		t.Fatal("connectTarget ErrUnavailable must remap")
	}
}

func TestPoolCatalogSavedRoleNamesEmptyDoesNotRequirePool(t *testing.T) {
	var c PoolCatalog
	got, err := c.SavedRoleNames(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 0 {
		t.Fatalf("got = %#v", got)
	}
}

func TestPoolCatalogSavedRoleNamesNilPoolIsVaultUnavailable(t *testing.T) {
	var c PoolCatalog
	_, err := c.SavedRoleNames(context.Background(), []string{"project_a_role"})
	if !errors.Is(err, ErrVaultUnavailable) {
		t.Fatalf("err = %v", err)
	}
	if errors.Is(err, ErrUnavailable) {
		t.Fatal("must not return ErrUnavailable")
	}
}

func TestCheckServerVersion(t *testing.T) {
	for _, tc := range []struct {
		version  string
		expected int
	}{
		{"17.11 (Ubuntu 17.11-1.pgdg24.04+1)", 0},
		{"17.11", 17},
		{"18.6 (Debian 18.6-1.pgdg13+2)", 18},
		{"19.1", 0},
		{"19beta2", 19},
	} {
		if err := checkServerVersion(tc.version, tc.expected); err != nil {
			t.Fatalf("%q, expected %d: %v", tc.version, tc.expected, err)
		}
	}
	for _, tc := range []struct {
		version  string
		expected int
		says     string
	}{
		{"", 0, "PostgreSQL does not say which version it is"},
		{"garbage", 0, "PostgreSQL does not say which version it is"},
		{"16.4", 0, "PostgreSQL 16 runs, and this version of Redgres does not work with it."},
		{"20.0", 0, "PostgreSQL 20 runs, and this version of Redgres does not work with it."},
		{"19.1", 18, "PostgreSQL 19 runs, but the settings of Redgres expect 18"},
		{"18.6", 19, "PostgreSQL 18 runs, but the settings of Redgres expect 19"},
	} {
		err := checkServerVersion(tc.version, tc.expected)
		var refused Unavailable
		if !errors.Is(err, ErrUnavailable) || !errors.As(err, &refused) || refused.Reason != ReasonWrongVersion || !strings.HasPrefix(refused.Message, tc.says) {
			t.Fatalf("%q, expected %d: %v", tc.version, tc.expected, err)
		}
	}
}
