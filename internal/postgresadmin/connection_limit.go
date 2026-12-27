package postgresadmin

import (
	"context"
	"errors"
	"strconv"

	"github.com/jackc/pgx/v5"
)

const (
	// MinConnectionLimit leaves the application a connection while the console shows a
	// table: it signs in as the user of the database for that.
	MinConnectionLimit = 2
	MaxConnectionLimit = 500
	noConnectionLimit  = -1
)

const connectionLimitMessage = "Enter a number from 2 to 500. The console needs one connection of its own to show the tables."

// A role is safe to hand over when the console gets no right with it that it does not
// have yet. pg_has_role also finds what the role has through other roles, and the
// role itself.
const roleFactsSQL = `
SELECT
	(
		SELECT count(*)::int
		FROM pg_catalog.pg_stat_activity a
		WHERE a.usesysid = r.oid
		  AND ` + clientSessionSQL + `
	),
	NOT EXISTS (
		SELECT 1
		FROM pg_catalog.pg_roles g
		WHERE (g.rolsuper OR g.rolcreatedb OR g.rolcreaterole OR g.rolreplication OR g.rolbypassrls OR g.rolname LIKE 'pg\_%')
		  AND pg_catalog.pg_has_role(r.oid, g.oid, 'MEMBER')
	)
FROM pg_catalog.pg_roles r
WHERE r.rolname = $1
`

func (c PoolCatalog) RoleFacts(ctx context.Context, name string) (RoleFacts, error) {
	if c.pool == nil {
		return RoleFacts{}, ErrUnavailable
	}
	var facts RoleFacts
	err := c.pool.QueryRow(ctx, roleFactsSQL, name).Scan(&facts.Connections, &facts.CanTakeOver)
	if errors.Is(err, pgx.ErrNoRows) {
		return RoleFacts{}, ErrNotFound
	}
	if err != nil {
		return RoleFacts{}, unavailable(err)
	}
	return facts, nil
}

func formatConnectionLimit(role string, limit int) (string, error) {
	quoted, err := QuoteIdentifier(role)
	if err != nil {
		return "", err
	}
	return "ALTER ROLE " + quoted + " CONNECTION LIMIT " + strconv.Itoa(limit), nil
}

func (c PoolCatalog) SetConnectionLimit(ctx context.Context, role string, limit int) error {
	sql, err := formatConnectionLimit(role, limit)
	if err != nil {
		return err
	}
	return c.adminTx(ctx, sql)
}

// SetConnectionLimit works on the user of a database, so it also counts for the other
// databases of that user. Sessions that are open stay open.
func (s *Service) SetConnectionLimit(ctx context.Context, name string, limit *int) (string, error) {
	if err := ValidateIdentifier(name); err != nil {
		return "", err
	}
	value := noConnectionLimit
	if limit != nil {
		value = *limit
		if value < MinConnectionLimit || value > MaxConnectionLimit {
			return "", FieldError{Field: "connection_limit", Message: connectionLimitMessage}
		}
	}
	if s == nil || s.catalog == nil {
		return "", ErrUnavailable
	}
	row, unlock, err := s.lockOwner(ctx, mutationLimit, name)
	if err != nil {
		return "", err
	}
	defer unlock()
	if err := s.catalog.SetConnectionLimit(ctx, row.Owner, value); err != nil {
		return "", mapCatalogError(err)
	}
	return row.Owner, nil
}
