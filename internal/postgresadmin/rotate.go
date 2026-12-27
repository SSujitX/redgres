package postgresadmin

import (
	"context"
	"errors"
	"time"

	"github.com/SSujitX/redgres/internal/secrets"
)

const (
	vaultUpsertAttempts = 3
	vaultUpsertTimeout  = 25 * time.Second
)

const upsertCredentialSQL = `INSERT INTO public.project_credentials (role_name, encrypted_password, updated_at) VALUES ($1, $2, now()) ON CONFLICT (role_name) DO UPDATE SET encrypted_password = EXCLUDED.encrypted_password, updated_at = now()`

func formatAlterRolePassword(owner, password string) (string, error) {
	quotedOwner, err := QuoteIdentifier(owner)
	if err != nil {
		return "", err
	}
	verifier, err := PasswordVerifier(password)
	if err != nil {
		return "", err
	}
	return "ALTER ROLE " + quotedOwner + " WITH PASSWORD " + quoteStringLiteral(verifier), nil
}

// lookupRotateTarget returns the database whose owner may get a new password.
func (s *Service) lookupRotateTarget(ctx context.Context, name string) (CatalogRow, error) {
	if s.policy.DatabaseDenied(name) {
		return CatalogRow{}, ErrNotFound
	}
	row, err := s.catalog.Lookup(ctx, name)
	if err != nil {
		return CatalogRow{}, mapCatalogError(err)
	}
	if row.Owner == "" || !row.AllowConn || (row.IsTemplate && row.OwnerIsSuperuser) {
		return CatalogRow{}, ErrNotFound
	}
	if !s.policy.Manageable(row) || s.policy.OwnerDenied(row.Owner) {
		return CatalogRow{}, ErrProtected
	}
	if !row.OwnerCanLogin || row.OwnerIsSuperuser {
		return CatalogRow{}, ErrProtected
	}
	if !row.Managed() {
		return CatalogRow{}, NotManaged{Role: row.Owner}
	}
	return row, nil
}

// lockOwner holds the user of a database for one change of that user, and then looks
// again: a drop can finish between the first look and the lock.
func (s *Service) lockOwner(ctx context.Context, by mutation, name string) (CatalogRow, func(), error) {
	row, err := s.lookupRotateTarget(ctx, name)
	if err != nil {
		return CatalogRow{}, nil, err
	}
	unlock, err := s.lock(ctx, by, roleResource(row.Owner), sharedDatabaseResource(row.Name))
	if err != nil {
		return CatalogRow{}, nil, err
	}
	locked, err := s.lookupRotateTarget(ctx, name)
	if err == nil && locked.Owner != row.Owner {
		err = ErrNotFound
	}
	if err != nil {
		unlock()
		return CatalogRow{}, nil, err
	}
	return locked, unlock, nil
}

func (s *Service) Rotate(ctx context.Context, name string) (CreatedDatabase, error) {
	if err := ValidateIdentifier(name); err != nil {
		return CreatedDatabase{}, err
	}
	if s == nil || s.catalog == nil {
		return CreatedDatabase{}, ErrUnavailable
	}
	if s.vaultKey == "" {
		return CreatedDatabase{}, ErrUnavailable
	}
	row, unlock, err := s.lockOwner(ctx, mutationRotate, name)
	if err != nil {
		return CreatedDatabase{}, err
	}
	defer unlock()
	if _, err := s.catalog.SavedRoleNames(ctx, []string{row.Owner}); err != nil {
		return CreatedDatabase{}, unavailable(err)
	}

	password, err := GeneratePassword()
	if err != nil {
		return CreatedDatabase{}, ErrUnavailable
	}
	token, err := secrets.Encrypt(s.vaultKey, []byte(password))
	if err != nil {
		return CreatedDatabase{}, ErrUnavailable
	}
	if err := s.catalog.AlterRolePassword(ctx, row.Owner, password); err != nil {
		if errors.Is(err, errOutcomeUnknown) {
			return CreatedDatabase{}, VaultUnsynced{Database: row.Name, Owner: row.Owner}
		}
		return CreatedDatabase{}, mapCatalogError(err)
	}

	// The old password is gone, so a canceled request must not stop the save.
	vctx, cancel := detached(ctx, vaultUpsertTimeout)
	defer cancel()
	for i := 0; i < vaultUpsertAttempts; i++ {
		if err := s.catalog.UpsertCredential(vctx, row.Owner, token); err == nil {
			return CreatedDatabase{Database: row.Name, Owner: row.Owner, Password: password}, nil
		}
	}
	return CreatedDatabase{}, VaultUnsynced{Database: row.Name, Owner: row.Owner}
}

func (c PoolCatalog) AlterRolePassword(ctx context.Context, owner, password string) error {
	sql, err := formatAlterRolePassword(owner, password)
	if err != nil {
		return err
	}
	return c.adminTx(ctx, sql)
}

func (c PoolCatalog) UpsertCredential(ctx context.Context, role, encrypted string) error {
	if err := ValidateIdentifier(role); err != nil {
		return err
	}
	return c.execVault(ctx, upsertCredentialSQL, role, encrypted)
}
