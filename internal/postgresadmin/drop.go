package postgresadmin

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

const (
	// DropWait bounds how long a request waits for DROP DATABASE. The statement
	// itself is never interrupted: it runs on, bounded only by dropRunLimit.
	DropWait = 28 * time.Second
	// DropCleanupTimeout bounds removing the role and its vault row afterwards.
	DropCleanupTimeout = 10 * time.Second
	dropRunLimit       = time.Hour
)

// The server answers this when a drop that was still running earlier is done.
const databaseMissingCode = "3D000"

func (s *Service) SystemIdentifier(ctx context.Context) (string, error) {
	if s == nil || s.catalog == nil {
		return "", ErrUnavailable
	}
	return s.catalog.SystemIdentifier(ctx)
}

func formatOperatorDropDatabase(database string) (string, error) {
	quotedDB, err := QuoteIdentifier(database)
	if err != nil {
		return "", err
	}
	return "DROP DATABASE " + quotedDB, nil
}

func (s *Service) Drop(ctx context.Context, database string) (DropResult, error) {
	return s.DropAfterValidation(ctx, database, nil)
}

// DropAfterValidation holds the per-database drop lock, validates the current
// target, runs beforeDrop, and then re-reads policy immediately before SQL.
// The callback is the seam for potentially expensive external preconditions
// such as backup artifact verification.
func (s *Service) DropAfterValidation(ctx context.Context, database string, beforeDrop func(context.Context) error) (DropResult, error) {
	if err := ValidateIdentifier(database); err != nil {
		return DropResult{}, err
	}
	if s == nil || s.catalog == nil {
		return DropResult{}, ErrUnavailable
	}
	unlock, err := s.lock(ctx, mutationDrop, databaseResource(database))
	if err != nil {
		return DropResult{}, err
	}
	// A drop that outlives this call keeps its locks until it is really over.
	unlocks := []func(){unlock}
	release := func() {
		for _, unlock := range unlocks {
			unlock()
		}
	}
	handedOver := false
	defer func() {
		if !handedOver {
			release()
		}
	}()
	row, err := s.lookupDropTarget(ctx, database)
	if err != nil {
		return DropResult{}, err
	}
	// The owner may be dropped too, so a rotation must not revive its vault row.
	unlockOwner, err := s.lock(ctx, mutationDrop, roleResource(row.Owner))
	if err != nil {
		return DropResult{}, err
	}
	unlocks = append(unlocks, unlockOwner)
	owner := row.Owner
	if beforeDrop != nil {
		if err := beforeDrop(ctx); err != nil {
			return DropResult{}, err
		}
		// External state can change while a backup is hashed. Re-read the target
		// under the held lock immediately before terminating sessions.
		row, err = s.lookupDropTarget(ctx, database)
		if err != nil {
			return DropResult{}, err
		}
		if row.Owner != owner {
			return DropResult{}, ErrNotFound
		}
	}
	if err := s.catalog.TerminateSessions(ctx, row.Name); err != nil {
		return DropResult{}, dropExecError(err)
	}
	// Nothing was dropped yet. Past this point a canceled request must not stop
	// halfway: an interrupted DROP DATABASE leaves an unusable database.
	if ctx.Err() != nil {
		return DropResult{}, ErrUnavailable
	}
	done := make(chan error, 1)
	go func() {
		runCtx, cancel := detached(ctx, dropRunLimit)
		defer cancel()
		done <- s.catalog.DropDatabase(runCtx, row.Name)
	}()
	wait := time.NewTimer(s.dropWait)
	defer wait.Stop()
	select {
	case err := <-done:
		return s.finishDrop(ctx, row, err)
	case <-wait.C:
	}
	handedOver = true
	final := make(chan DropOutcome, 1)
	go func() {
		result, err := s.finishDrop(ctx, row, <-done)
		release()
		final <- DropOutcome{Result: result, Err: err}
	}()
	return DropResult{}, DropUnfinished{Final: final}
}

// finishDrop turns the answer to DROP DATABASE into a result and removes the
// project role when it owns nothing else.
func (s *Service) finishDrop(ctx context.Context, row CatalogRow, dropErr error) (DropResult, error) {
	if dropErr != nil {
		return DropResult{}, dropExecError(dropErr)
	}
	result := DropResult{Dropped: row.Name, Owner: row.Owner}
	cleanupCtx, cancel := detached(ctx, DropCleanupTimeout)
	defer cancel()
	droppedRole, err := s.dropOwnerIfUnowned(cleanupCtx, row.Owner)
	if err != nil {
		return result, err
	}
	result.DroppedRole = droppedRole
	return result, nil
}

func (s *Service) lookupDropTarget(ctx context.Context, database string) (CatalogRow, error) {
	if s.policy.DatabaseDenied(database) {
		return CatalogRow{}, ErrNotFound
	}
	row, err := s.catalog.Lookup(ctx, database)
	if err != nil {
		return CatalogRow{}, mapCatalogError(err)
	}
	if !s.policy.Manageable(row) {
		return CatalogRow{}, ErrNotFound
	}
	if row.OwnerIsSuperuser {
		return CatalogRow{}, ErrProtected
	}
	if !row.Managed() {
		return CatalogRow{}, NotManaged{Role: row.Owner}
	}
	return row, nil
}

func dropExecError(err error) error {
	var blocked MutationBlocked
	if errors.Is(err, ErrInvalidIdentifier) || errors.As(err, &blocked) {
		return err
	}
	return unavailable(err)
}

func (s *Service) dropOwnerIfUnowned(ctx context.Context, owner string) (string, error) {
	if owner == "" || s.policy.OwnerDenied(owner) {
		return "", nil
	}
	n, err := s.catalog.OwnedDatabaseCount(ctx, owner)
	if err != nil || n != 0 {
		return "", nil
	}
	if err := s.catalog.DropRole(ctx, owner); err != nil {
		return "", RoleDropFailed{}
	}
	if err := s.catalog.DeleteCredential(ctx, owner); err != nil {
		return "", VaultDeleteFailed{}
	}
	return owner, nil
}

const templateMarkSQL = `SELECT datistemplate FROM pg_catalog.pg_database WHERE datname = $1`

// clearTemplateMark makes a database droppable that its owner has marked as a
// template: PostgreSQL drops no template.
func (c PoolCatalog) clearTemplateMark(ctx context.Context, database string) error {
	if c.pool == nil {
		return ErrUnavailable
	}
	var marked bool
	err := c.pool.QueryRow(ctx, templateMarkSQL, database).Scan(&marked)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && !marked) {
		return nil // DROP DATABASE says what is wrong
	}
	if err != nil {
		return unavailable(err)
	}
	quoted, err := QuoteIdentifier(database)
	if err != nil {
		return err
	}
	if _, err := c.pool.Exec(ctx, "ALTER DATABASE "+quoted+" IS_TEMPLATE false"); err != nil {
		return unavailable(err)
	}
	return nil
}

func (c PoolCatalog) DropDatabase(ctx context.Context, database string) error {
	sql, err := formatOperatorDropDatabase(database)
	if err != nil {
		return err
	}
	if err := c.clearTemplateMark(ctx, database); err != nil {
		return err
	}
	pid, err := c.execUninterrupted(ctx, sql)
	if pid == 0 {
		return err
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == databaseMissingCode {
		return nil
	}
	return c.settleDatabaseCommand(ctx, databaseCommand{
		prefix:     "DROP DATABASE",
		resultSQL:  databaseMissingSQL,
		resultArgs: []any{database},
	}, pid, err)
}
