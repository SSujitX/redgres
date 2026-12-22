package postgresadmin

import (
	"context"
	"errors"

	"github.com/SSujitX/redgres/internal/secrets"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// ProjectLogin signs in to a project database as the role that owns it.
//
// Redgres touches project data only this way. Triggers, defaults, casts, row
// policies and index expressions belong to the project, and PostgreSQL runs them
// with the rights of whoever reads or changes a row. Switching the role inside
// an administrator session would not hold them back: a function can switch it
// back.
type ProjectLogin struct {
	Database string
	Role     string
	Password string
}

// String keeps the password out of whatever prints a login.
func (l ProjectLogin) String() string { return l.Role + "@" + l.Database }

func (l ProjectLogin) GoString() string { return l.String() }

// LoginRefused is a 409: Redgres cannot sign in as the role of a database.
type LoginRefused struct {
	Message string
}

func (e LoginRefused) Error() string { return e.Message }

func (LoginRefused) Unwrap() error { return ErrConflict }

func passwordMissing(role string) LoginRefused {
	return LoginRefused{Message: "Redgres opens tables as " + role + " and has no saved password for that role. Rotate the password to save a new one."}
}

func passwordStale(role string) LoginRefused {
	return LoginRefused{Message: "The saved password of " + role + " no longer works. Rotate the password to save a new one."}
}

func loginNotAllowed(role string) LoginRefused {
	return LoginRefused{Message: "PostgreSQL does not let " + role + " sign in to this database from Redgres."}
}

const connectionsUsedMessage = "All PostgreSQL connections for this role are in use. Try again in a moment."

func mapLoginError(err error, role string) error {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		switch pgErr.Code {
		case "28P01":
			return passwordStale(role)
		case "28000", "42501":
			return loginNotAllowed(role)
		case "53300":
			return LoginRefused{Message: connectionsUsedMessage}
		}
	}
	return ErrUnavailable
}

// projectLogin reads the saved password of the role that owns a database.
func (s *Service) projectLogin(ctx context.Context, row CatalogRow) (ProjectLogin, error) {
	if row.Owner == "" {
		return ProjectLogin{}, ErrNotFound
	}
	if s.vaultKey == "" {
		return ProjectLogin{}, passwordMissing(row.Owner)
	}
	token, err := s.catalog.EncryptedPassword(ctx, row.Owner)
	if errors.Is(err, ErrNotFound) {
		return ProjectLogin{}, passwordMissing(row.Owner)
	}
	if err != nil {
		return ProjectLogin{}, ErrUnavailable
	}
	plain, err := secrets.Decrypt(s.vaultKey, token)
	if err != nil || len(plain) == 0 {
		return ProjectLogin{}, passwordStale(row.Owner)
	}
	return ProjectLogin{Database: row.Name, Role: row.Owner, Password: string(plain)}, nil
}

// connectProject opens a short-lived connection as the role of the database. It
// keeps the search path of that role, so a trigger finds the tables it finds
// for the application.
func (c PoolCatalog) connectProject(ctx context.Context, login ProjectLogin) (*pgx.Conn, error) {
	if c.pool == nil {
		return nil, ErrUnavailable
	}
	connCfg := c.targetConfig(login.Database)
	connCfg.User, connCfg.Password = login.Role, login.Password
	connectCtx, cancel := context.WithTimeout(ctx, connectTimeout)
	defer cancel()
	conn, err := pgx.ConnectConfig(connectCtx, connCfg)
	if err != nil {
		return nil, mapLoginError(err, login.Role)
	}
	return conn, nil
}
