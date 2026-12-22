package postgresadmin

import (
	"context"
	"errors"
	"time"
)

const (
	dropDatabaseTimeout = 18 * time.Second
	dropCleanupTimeout  = 10 * time.Second
)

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
	defer unlock()
	row, err := s.lookupDropTarget(ctx, database)
	if err != nil {
		return DropResult{}, err
	}
	// The owner may be dropped too, so a rotation must not revive its vault row.
	unlockOwner, err := s.lock(ctx, mutationDrop, roleResource(row.Owner))
	if err != nil {
		return DropResult{}, err
	}
	defer unlockOwner()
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
	dropCtx, cancelDrop := detached(ctx, dropDatabaseTimeout)
	defer cancelDrop()
	if err := s.catalog.DropDatabase(dropCtx, row.Name); err != nil {
		return DropResult{}, dropExecError(err)
	}
	result := DropResult{Dropped: row.Name, Owner: row.Owner}
	cleanupCtx, cancelCleanup := detached(ctx, dropCleanupTimeout)
	defer cancelCleanup()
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
	if !s.policy.Manageable(row.Name, row.Owner, row.AllowConn, row.IsTemplate) {
		return CatalogRow{}, ErrNotFound
	}
	return row, nil
}

func dropExecError(err error) error {
	if errors.Is(err, ErrInvalidIdentifier) {
		return err
	}
	return ErrUnavailable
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

func (c PoolCatalog) DropDatabase(ctx context.Context, database string) error {
	sql, err := formatOperatorDropDatabase(database)
	if err != nil {
		return err
	}
	return c.execDatabaseCommand(ctx, databaseCommand{
		sql:    sql,
		prefix: "DROP DATABASE",
		applied: func(ctx context.Context) (bool, error) {
			exists, err := c.DatabaseExists(ctx, database)
			return !exists, err
		},
	})
}
