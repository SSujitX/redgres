package postgresadmin

import (
	"context"
	"errors"
	"net"
	"strings"

	"github.com/SSujitX/redgres/internal/config"
	"github.com/SSujitX/redgres/internal/localpeer"
	"github.com/jackc/pgx/v5/pgconn"
)

// installedRole signs in to a PostgreSQL that the installer made, at the ports below. Another
// one belongs to the owner, and nobody knows as which account it runs.
const installedRole = "redgres_admin"

var (
	installedPort, installedPooledPort = "5432", "6432"

	// The packages of Debian and Ubuntu start PgBouncer as postgres.
	postgresAccounts  = []string{"postgres"}
	pgBouncerAccounts = []string{"postgres", "pgbouncer"}

	checkServer = localpeer.CheckServer
)

// onlyServer makes the console say nothing to a program of another account that took the
// port of a service while it did not run. require_auth=!password keeps the password from it.
// But it could hand the sign-in on to PostgreSQL, which may still listen at another address,
// and would then have a session of the console: sslmode=require takes every certificate.
func onlyServer(to *pgconn.Config, cfg config.Config, pooled bool) {
	service, port, installed, accounts := "PostgreSQL", cfg.PostgresPort, installedPort, postgresAccounts
	if pooled {
		service, port, installed, accounts = "PgBouncer", cfg.PostgresPooledPort, installedPooledPort, pgBouncerAccounts
	}
	if port != installed || cfg.PostgresUser != installedRole || strings.HasPrefix(cfg.PostgresSSLMode, "verify-") {
		return // with a checked certificate that says who it is
	}
	dial := to.DialFunc
	to.DialFunc = func(ctx context.Context, network, addr string) (net.Conn, error) {
		conn, err := dial(ctx, network, addr)
		if err != nil {
			return nil, err
		}
		if err := checkServer(ctx, conn, accounts...); err != nil {
			_ = conn.Close()
			var other localpeer.OtherAccount
			if errors.As(err, &other) {
				return nil, otherProgram(service, other.Name)
			}
			return nil, err
		}
		return conn, nil
	}
}
