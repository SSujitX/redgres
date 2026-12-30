package postgresadmin

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

var (
	// errPasswordRefused is the answer of PostgreSQL to a password that is not the one of the role.
	errPasswordRefused = errors.New("password refused")
	// errPasswordEnded: it gives the same answer to every password of a role past its VALID UNTIL.
	errPasswordEnded = errors.New("password past its end date")
)

func passwordEnded(owner string) LoginRefused {
	return LoginRefused{Message: "PostgreSQL refuses every password of " + owner + ", because the date that was set as its end (VALID UNTIL) has passed. A new password does not change the date, so set another one in psql."}
}

func passwordOutdated(row CatalogRow) LoginRefused {
	message := "The password that Redgres saved for " + row.Owner + " is no longer the one that PostgreSQL has, so it is not shown. "
	if !row.Managed() {
		return LoginRefused{Message: message + "Redgres has no rights on this user, so it cannot set a new one."}
	}
	return LoginRefused{Message: message + "Rotate the password to get one that works."}
}

const passwordEndedSQL = `SELECT COALESCE(rolvaliduntil < now(), false) FROM pg_roles WHERE rolname = $1`

func (c PoolCatalog) passwordEnded(ctx context.Context, role string) (ended bool) {
	return c.pool != nil && c.pool.QueryRow(ctx, passwordEndedSQL, role).Scan(&ended) == nil && ended
}

// TryPassword signs in as the role, like its applications, and closes at once. The console
// may not read the passwords of PostgreSQL, so nothing else can tell whether a saved one
// still works. Any other error than the two above means that nobody knows.
func (c PoolCatalog) TryPassword(ctx context.Context, login ProjectLogin) error {
	if c.pool == nil {
		return ErrUnavailable
	}
	connCfg := c.projectConfig(login)
	// A server that lets the role in without asking says nothing about the password, and
	// one that wants it in clear may be a stranger on the port of PostgreSQL.
	connCfg.RequireAuth = "!none,!password"
	connectCtx, cancel := context.WithTimeout(ctx, connectTimeout)
	defer cancel()
	conn, err := pgx.ConnectConfig(connectCtx, connCfg)
	if err != nil {
		if err = passwordAnswer(err); errors.Is(err, errPasswordRefused) && c.passwordEnded(ctx, login.Role) {
			return errPasswordEnded
		}
		return err
	}
	closeConn(conn)
	return nil
}

func passwordAnswer(err error) error {
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) {
		return ErrUnavailable
	}
	switch {
	case pgErr.Code == "28P01":
		return errPasswordRefused
	case pgErr.Routine == roleLimitRoutine || pgErr.Routine == databaseLimitRoutine:
		// PostgreSQL looks at the limits and rights of the role after the password.
		return nil
	}
	return unavailable(err)
}
