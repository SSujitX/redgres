package postgresadmin

import (
	"context"
	"errors"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

func (s *Service) Truncate(ctx context.Context, database string) (TruncateResult, error) {
	empty := TruncateResult{Failed: []string{}}
	if err := ValidateIdentifier(database); err != nil {
		return empty, err
	}
	if s == nil || s.catalog == nil {
		return empty, ErrUnavailable
	}
	unlock, err := s.lock(ctx, mutationTruncate, databaseResource(database))
	if err != nil {
		return empty, err
	}
	defer unlock()
	if s.policy.DatabaseDenied(database) {
		return empty, ErrNotFound
	}
	row, err := s.catalog.Lookup(ctx, database)
	if err != nil {
		return empty, mapCatalogError(err)
	}
	if !s.policy.Manageable(row.Name, row.Owner, row.AllowConn, row.IsTemplate) {
		return empty, ErrNotFound
	}
	listed, err := s.catalog.ListTables(ctx, row.Name)
	if err != nil {
		return empty, mapCatalogError(err)
	}
	if len(listed) > listCap {
		return empty, TableListTruncated{}
	}
	items := make([]TableItem, 0, len(listed))
	for _, item := range listed {
		if !item.Extension {
			items = append(items, item)
		}
	}
	if len(items) == 0 {
		return TruncateResult{Truncated: 0, Failed: []string{}, TotalTables: 0}, nil
	}
	if _, err := formatTruncateSQL(items); err != nil {
		return empty, mapCatalogError(err)
	}
	login, err := s.projectLogin(ctx, row)
	if err != nil {
		return empty, err
	}
	if err := s.catalog.Truncate(ctx, login, items); err != nil {
		return empty, mapCatalogError(err)
	}
	n := len(items)
	return TruncateResult{Truncated: n, Failed: []string{}, TotalTables: n}, nil
}

// truncateLockTimeout bounds the wait for ACCESS EXCLUSIVE locks. Every other
// session queues behind that wait, so it must stay short.
const truncateLockTimeout = "10s"

func (c PoolCatalog) Truncate(ctx context.Context, login ProjectLogin, tables []TableItem) error {
	if err := ValidateIdentifier(login.Database); err != nil {
		return err
	}
	sql, err := formatTruncateSQL(tables)
	if err != nil {
		return err
	}
	conn, err := c.connectProject(ctx, login)
	if err != nil {
		return err
	}
	defer closeConn(conn)
	return mapTruncateError(c.runTx(ctx, conn, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "SELECT pg_catalog.set_config('lock_timeout', $1, true)", truncateLockTimeout); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, sql)
		return err
	}))
}

func mapTruncateError(err error) error {
	if err == nil {
		return nil
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		switch pgErr.Code {
		case "0A000": // referenced by a table outside the statement
			return MutationBlocked{Message: truncateBlockedMessage}
		case "55P03", "40P01":
			return MutationBlocked{Message: truncateBusyMessage}
		case "42501":
			return MutationBlocked{Message: truncateNotAllowedMessage}
		}
	}
	return ErrUnavailable
}

func formatTruncateSQL(tables []TableItem) (string, error) {
	if len(tables) == 0 {
		return "", ErrUnavailable
	}
	parts := make([]string, 0, len(tables))
	for _, item := range tables {
		if _, err := QuoteCatalogIdentifier(item.Schema); err != nil {
			return "", ErrUnavailable
		}
		if _, err := QuoteCatalogIdentifier(item.Name); err != nil {
			return "", ErrUnavailable
		}
		parts = append(parts, pgx.Identifier{item.Schema, item.Name}.Sanitize())
	}
	return "TRUNCATE TABLE " + strings.Join(parts, ", ") + " RESTART IDENTITY", nil
}
