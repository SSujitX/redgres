package postgresadmin

import (
	"context"
	"errors"
	"io"
	"net"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/SSujitX/redgres/internal/config"
	"github.com/SSujitX/redgres/internal/localpeer"
	"github.com/jackc/pgx/v5"
)

// A program that took the port could hand the sign-in on to PostgreSQL at another address.
// So it gets not a single byte, neither of the console nor of the user of a project.
func TestAnotherProgramGetsNothing(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	sent := make(chan int64, 16)
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			_ = conn.SetReadDeadline(time.Now().Add(time.Second))
			n, _ := io.Copy(io.Discard, conn)
			_ = conn.Close()
			sent <- n
		}
	}()
	port := strconv.Itoa(listener.Addr().(*net.TCPAddr).Port)
	direct, pooled, check := installedPort, installedPooledPort, checkServer
	defer func() { installedPort, installedPooledPort, checkServer = direct, pooled, check }()
	installedPort, installedPooledPort = port, port
	var allowed []string
	checkServer = func(_ context.Context, _ net.Conn, accounts ...string) error {
		allowed = accounts
		return localpeer.OtherAccount{Name: "www-data", Port: 5432}
	}

	cfg := config.Config{PostgresHost: "127.0.0.1", PostgresPort: port, PostgresPooledPort: port, PostgresDatabase: "postgres", PostgresUser: "redgres_admin", PostgresSSLMode: "require"}
	pool, err := connectPool(t.Context(), cfg, "canary-password")
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	catalog := PoolCatalog{pool: pool, own: &ownSessions{}}
	pooledCfg, err := pooledPoolConfig(cfg, "canary-password")
	if err != nil {
		t.Fatal(err)
	}
	for name, ask := range map[string]func() (string, error){
		"the pool": func() (string, error) { return "PostgreSQL", catalog.Ping(t.Context()) },
		"another database": func() (string, error) {
			_, err := catalog.connectTarget(t.Context(), "shop")
			return "PostgreSQL", err
		},
		"the user of a project": func() (string, error) {
			_, err := catalog.connectProject(t.Context(), ProjectLogin{Database: "shop", Role: "shop", Password: "canary-password"})
			return "PostgreSQL", err
		},
		"PgBouncer": func() (string, error) {
			_, err := pgx.ConnectConfig(t.Context(), pooledCfg.ConnConfig)
			return "PgBouncer", unavailable(err)
		},
	} {
		service, err := ask()
		var refused Unavailable
		if !errors.As(err, &refused) || !errors.Is(err, ErrUnavailable) || refused.StatusReason() != ReasonOtherProgram || refused.HeldBy() != "www-data" ||
			!strings.Contains(err.Error(), "the port of "+service+". It runs as the account www-data.") || strings.Contains(err.Error(), "canary") {
			t.Errorf("%s: %v", name, err)
		}
		if n := <-sent; n != 0 {
			t.Errorf("%s: it got %d bytes", name, n)
		}
		if want := map[string][]string{"PostgreSQL": {"postgres"}, "PgBouncer": {"postgres", "pgbouncer"}}[service]; !slices.Equal(allowed, want) {
			t.Errorf("%s: takes %v", name, allowed)
		}
	}

	// A server of the owner is used as always, and one whose certificate is checked.
	for name, change := range map[string]func(*config.Config){
		"another port":        func(c *config.Config) { installedPort = "5432" },
		"another role":        func(c *config.Config) { c.PostgresUser = "owner_role" },
		"with a certificate":  func(c *config.Config) { c.PostgresSSLMode = "verify-full" },
		"with an authority":   func(c *config.Config) { c.PostgresSSLMode = "verify-ca" },
		"another PgBouncer's": func(c *config.Config) { installedPooledPort = "6432" },
	} {
		installedPort, installedPooledPort = port, port
		one := cfg
		change(&one)
		made, err := adminPoolConfig(one, "canary-password")
		if strings.HasSuffix(name, "'s") {
			made, err = pooledPoolConfig(one, "canary-password")
		}
		if err != nil {
			t.Fatal(err)
		}
		allowed = nil
		conn, err := made.ConnConfig.DialFunc(t.Context(), "tcp", listener.Addr().String())
		if err != nil || allowed != nil {
			t.Errorf("%s: %v, asked for %v", name, err, allowed)
			continue
		}
		_ = conn.Close()
	}
}
