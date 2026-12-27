package postgresadmin

import (
	"context"
	"errors"

	"github.com/SSujitX/redgres/internal/secrets"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// The passwords of the Redis ACL users that Redgres makes lie in the vault as well,
// encrypted with the same key, in a table of their own (ADR-023): a Redis user and a role
// can have the same name.

const redisPasswordSavedSQL = `SELECT EXISTS (SELECT 1 FROM public.redis_credentials WHERE username = $1)`

const encryptedRedisPasswordSQL = `SELECT encrypted_password FROM public.redis_credentials WHERE username = $1`

const saveRedisPasswordSQL = `INSERT INTO public.redis_credentials (username, encrypted_password, updated_at) VALUES ($1, $2, now()) ON CONFLICT (username) DO UPDATE SET encrypted_password = EXCLUDED.encrypted_password, updated_at = now()`

const deleteRedisPasswordSQL = `DELETE FROM public.redis_credentials WHERE username = $1`

// CreateRedisPasswordsSQL is what the installer does since 1.4. A vault from before gets
// the table with the first password. The vault itself is never made here.
const CreateRedisPasswordsSQL = `CREATE TABLE IF NOT EXISTS public.redis_credentials (
  username text PRIMARY KEY,
  encrypted_password text NOT NULL,
  updated_at timestamptz NOT NULL DEFAULT now()
)`

// RedisVault is the part of the catalog for these passwords.
type RedisVault interface {
	RedisPasswordSaved(ctx context.Context, username string) (bool, error)
	// EncryptedRedisPassword is ErrNotFound when there is none.
	EncryptedRedisPassword(ctx context.Context, username string) (string, error)
	SaveRedisPassword(ctx context.Context, username, encrypted string) error
	DeleteRedisPassword(ctx context.Context, username string) error
}

func tableMissing(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "42P01"
}

func (c PoolCatalog) RedisPasswordSaved(ctx context.Context, username string) (bool, error) {
	conn, vctx, closeVault, err := c.connectVault(ctx)
	if err != nil {
		return false, unavailable(err)
	}
	defer closeVault()
	var saved bool
	if err := conn.QueryRow(vctx, redisPasswordSavedSQL, username).Scan(&saved); err != nil {
		if tableMissing(err) {
			return false, nil
		}
		return false, ErrUnavailable
	}
	return saved, nil
}

func (c PoolCatalog) EncryptedRedisPassword(ctx context.Context, username string) (string, error) {
	conn, vctx, closeVault, err := c.connectVault(ctx)
	if err != nil {
		return "", unavailable(err)
	}
	defer closeVault()
	var token string
	if err := conn.QueryRow(vctx, encryptedRedisPasswordSQL, username).Scan(&token); err != nil {
		if errors.Is(err, pgx.ErrNoRows) || tableMissing(err) {
			return "", ErrNotFound
		}
		return "", ErrUnavailable
	}
	if token == "" {
		return "", ErrNotFound
	}
	return token, nil
}

func (c PoolCatalog) SaveRedisPassword(ctx context.Context, username, encrypted string) error {
	conn, vctx, closeVault, err := c.connectVault(ctx)
	if err != nil {
		return unavailable(err)
	}
	defer closeVault()
	_, err = conn.Exec(vctx, saveRedisPasswordSQL, username, encrypted)
	if tableMissing(err) {
		if _, err = conn.Exec(vctx, CreateRedisPasswordsSQL); err == nil {
			_, err = conn.Exec(vctx, saveRedisPasswordSQL, username, encrypted)
		}
	}
	if err != nil {
		return unavailable(err)
	}
	return nil
}

func (c PoolCatalog) DeleteRedisPassword(ctx context.Context, username string) error {
	conn, vctx, closeVault, err := c.connectVault(ctx)
	if err != nil {
		return unavailable(err)
	}
	defer closeVault()
	if _, err := conn.Exec(vctx, deleteRedisPasswordSQL, username); err != nil && !tableMissing(err) {
		return ErrUnavailable
	}
	return nil
}

// RedisPasswordSaved says whether the vault has a password for this Redis user. It reads
// and decrypts nothing.
func (s *Service) RedisPasswordSaved(ctx context.Context, username string) SavedCredential {
	if s == nil || s.catalog == nil || s.vaultKey == "" {
		return NoVault()
	}
	ctx, cancel := context.WithTimeout(ctx, readTimeout)
	defer cancel()
	saved, err := s.catalog.RedisPasswordSaved(ctx, username)
	if err != nil {
		return vaultUnavailable()
	}
	if !saved {
		return SavedCredential{Status: "missing"}
	}
	return SavedCredential{Status: "present"}
}

// RedisPassword is the saved password of this Redis user. Redis may have another one by
// now, so whoever shows it asks Redis first.
func (s *Service) RedisPassword(ctx context.Context, username string) (string, error) {
	if s == nil || s.catalog == nil || s.vaultKey == "" {
		return "", ErrUnavailable
	}
	ctx, cancel := context.WithTimeout(ctx, readTimeout)
	defer cancel()
	token, err := s.catalog.EncryptedRedisPassword(ctx, username)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			return "", ErrNotFound
		}
		return "", ErrUnavailable
	}
	plain, err := secrets.Decrypt(s.vaultKey, token)
	if err != nil || len(plain) == 0 {
		return "", ErrUnavailable
	}
	return string(plain), nil
}

// SaveRedisPassword keeps the password of a Redis user, in place of an earlier one.
func (s *Service) SaveRedisPassword(ctx context.Context, username, password string) error {
	if s == nil || s.catalog == nil || s.vaultKey == "" || password == "" {
		return ErrUnavailable
	}
	token, err := secrets.Encrypt(s.vaultKey, []byte(password))
	if err != nil {
		return unavailable(err)
	}
	ctx, cancel := context.WithTimeout(ctx, readTimeout)
	defer cancel()
	return s.catalog.SaveRedisPassword(ctx, username, token)
}

func (s *Service) ForgetRedisPassword(ctx context.Context, username string) error {
	if s == nil || s.catalog == nil {
		return ErrUnavailable
	}
	ctx, cancel := context.WithTimeout(ctx, readTimeout)
	defer cancel()
	return s.catalog.DeleteRedisPassword(ctx, username)
}
