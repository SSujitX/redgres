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

// livePooler is what the service needs to ask PgBouncer. Its console lets in only the account
// of the installer, which scripts/live-services.sh makes with the password of postgres.
func livePooler(t *testing.T) config.Config {
	t.Helper()
	clearInheritedRedgresEnv(t)
	host, port, passwordFile, ok := livePostgresEnv(t)
	if !ok {
		t.Skip(skipLiveEnv)
	}
	pooledPort := strings.TrimSpace(os.Getenv("REDGRES_TEST_PGBOUNCER_PORT"))
	if pooledPort == "" {
		t.Skip("REDGRES_TEST_PGBOUNCER_PORT not set")
	}
	return config.Config{
		Environment:           config.EnvironmentDevelopment,
		PostgresHost:          host,
		PostgresPort:          port,
		PostgresDatabase:      "postgres",
		PostgresUser:          "redgres_admin",
		PostgresPasswordFile:  passwordFile,
		PostgresSSLMode:       "prefer",
		PostgresExpectedMajor: livePostgresExpectedMajor(t),
		PostgresPooledPort:    pooledPort,
	}
}

// TestLivePgBouncerConsole verifies the pooled admin path against a real
// PgBouncer: postgresadmin.PingPooled executes SHOW VERSION on the pgbouncer
// console database, and the HTTP /status pgbouncer component reports ok.
func TestLivePgBouncerConsole(t *testing.T) {
	cfg := livePooler(t)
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
		c.PostgresUser, c.PostgresPooledPort = cfg.PostgresUser, cfg.PostgresPooledPort
	})
	states := statusStates(t, liveAuthed(t, h, http.MethodGet, "/api/v1/status", cookie, csrf, ""))
	if states["pgbouncer"] != "ok" {
		t.Fatalf("pgbouncer status = %q want ok (states %v)", states["pgbouncer"], states)
	}
}

// PgBouncer lets the console in even when it is full, so only a real one shows whether the
// page tells what an application gets.
func TestLivePgBouncerIsFull(t *testing.T) {
	cfg := livePooler(t)
	l := openLiveAdmin(t, true)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	svc, closer, err := postgresadmin.Open(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer closer()
	var held []*pgx.Conn
	defer func() {
		for _, conn := range held {
			_ = conn.Close(context.Background())
		}
	}()
	// One website does not get all the places (ADR-033), so it takes a few to fill them.
	var perWebsite []int
	for i := 0; i < 4 && err == nil; i++ {
		name := "pooled_" + liveSuffix(t)
		l.dropLater(t, []string{name}, []string{name})
		created, createErr := l.svc.Create(ctx, name, name)
		if createErr != nil {
			t.Fatal(createErr)
		}
		before := len(held)
		for len(held) < 2000 {
			conn, connectErr := pgx.Connect(ctx, livePGDSN(l.host, cfg.PostgresPooledPort, name, name, created.Password))
			if connectErr != nil {
				break
			}
			held = append(held, conn)
		}
		perWebsite = append(perWebsite, len(held)-before)
		err = svc.PingPooled(ctx)
	}
	var refused postgresadmin.Unavailable
	if !errors.As(err, &refused) || refused.Reason != postgresadmin.ReasonTooManyConnections || !strings.Contains(refused.Message, "PgBouncer") || refused.Limit < len(held) {
		t.Fatalf("%v connections are open, and PgBouncer says %#v", perWebsite, err)
	}
	if len(perWebsite) < 2 || perWebsite[0]*2 > refused.Limit {
		t.Fatalf("of %d places the websites got %v: one can take them from the others", refused.Limit, perWebsite)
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

// What a website does with the pooled address of its project: it checks the certificate, its
// prepared statements survive that every transaction can get another connection, and a new
// password counts at once.
func TestLiveProjectThroughPgBouncer(t *testing.T) {
	cfg := livePooler(t)
	ca := strings.TrimSpace(os.Getenv("REDGRES_TEST_TLS_POSTGRES_CA"))
	if ca == "" {
		t.Skip("REDGRES_TEST_TLS_POSTGRES_CA not set")
	}
	l := openLiveAdmin(t, true)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	name := "through_" + liveSuffix(t)
	l.dropLater(t, []string{name}, []string{name})
	created, err := l.svc.Create(ctx, name, name)
	if err != nil {
		t.Fatal(err)
	}
	connect := func(password, tls string) (*pgx.Conn, error) {
		return pgx.Connect(ctx, "host="+l.host+" port="+cfg.PostgresPooledPort+" user="+name+" dbname="+name+
			" password="+password+" connect_timeout=10 "+tls)
	}
	checked := "sslmode=verify-full sslrootcert='" + ca + "'"

	var visitors []*pgx.Conn
	for range 3 {
		conn, err := connect(created.Password, checked)
		if err != nil {
			t.Fatalf("the pooled address with its certificate: %v", err)
		}
		defer conn.Close(context.Background())
		visitors = append(visitors, conn)
	}
	if _, err := visitors[0].Exec(ctx, "CREATE TABLE visits (id bigint PRIMARY KEY, page text NOT NULL)"); err != nil {
		t.Fatal(err)
	}
	// One of them holds a connection to PostgreSQL, so the others get another one than before.
	busy, err := visitors[0].Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for i := range 12 {
		visitor := visitors[1+i%2]
		if _, err := visitor.Exec(ctx, "INSERT INTO visits VALUES ($1, $2)", i, "/"); err != nil {
			t.Fatalf("statement %d: %v", i, err)
		}
	}
	if err := busy.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	for i, visitor := range visitors {
		var rows int
		if err := visitor.QueryRow(ctx, "SELECT count(*) FROM visits WHERE page = $1", "/").Scan(&rows); err != nil || rows != 12 {
			t.Fatalf("visitor %d counts %d rows of 12: %v", i, rows, err)
		}
	}

	if conn, err := connect(created.Password, "sslmode=disable"); err == nil {
		conn.Close(ctx)
		t.Fatal("PgBouncer takes a password that is not encrypted")
	}
	if conn, err := connect("wrong", checked); err == nil {
		conn.Close(ctx)
		t.Fatal("PgBouncer takes a wrong password")
	}
	rotated, err := l.svc.Rotate(ctx, name)
	if err != nil {
		t.Fatal(err)
	}
	if conn, err := connect(created.Password, checked); err == nil {
		conn.Close(ctx)
		t.Fatal("PgBouncer still takes the old password")
	}
	conn, err := connect(rotated.Password, checked)
	if err != nil {
		t.Fatalf("the new password: %v", err)
	}
	conn.Close(ctx)
}
