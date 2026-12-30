package postgresadmin

import (
	"errors"
	"net"
	"testing"

	"github.com/SSujitX/redgres/internal/config"
	"github.com/SSujitX/redgres/internal/localpeer/localpeertest"
	"github.com/jackc/pgx/v5"
)

// The real thing: another account of the server has the port. It wants no encryption.
func TestAnotherAccountTakesThePort(t *testing.T) {
	other := localpeertest.Take(t, "N")
	direct, pooled := installedPort, installedPooledPort
	defer func() { installedPort, installedPooledPort = direct, pooled }()
	_, port, _ := net.SplitHostPort(other.Addr)
	installedPort, installedPooledPort = port, port
	for host, tls := range map[string]string{"127.0.0.1": "require", "localhost": "prefer"} {
		cfg := config.Config{PostgresHost: host, PostgresPort: port, PostgresPooledPort: port, PostgresDatabase: "postgres", PostgresUser: "redgres_admin", PostgresSSLMode: tls}
		admin, err := adminPoolConfig(cfg, "canary-password")
		if err != nil {
			t.Fatal(err)
		}
		pooled, err := pooledPoolConfig(cfg, "canary-password")
		if err != nil {
			t.Fatal(err)
		}
		for _, one := range []*pgx.ConnConfig{admin.ConnConfig, pooled.ConnConfig} {
			_, err := pgx.ConnectConfig(t.Context(), one)
			var refused Unavailable
			if !errors.As(unavailable(err), &refused) || refused.Reason != ReasonOtherProgram || refused.Account != localpeertest.Account {
				t.Errorf("%s %s: %v", host, one.Database, err)
			}
		}
	}
	if callers, bytes := other.Leave(); callers < 4 || bytes != 0 {
		t.Fatalf("%d connections, and it got %d bytes", callers, bytes)
	}
}
