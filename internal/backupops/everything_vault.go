package backupops

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/SSujitX/redgres/internal/backupwork"
	"github.com/SSujitX/redgres/internal/postgresadmin"
	"github.com/SSujitX/redgres/internal/secrets"
	"github.com/jackc/pgx/v5"
)

// maxVaultKey is what vaultFingerprint takes of a key.
const maxVaultKey = 4096

// vaultBefore is the vault as it was, for the way back. It lies in the record of root
// for as long as the restore runs.
type vaultBefore struct {
	Key  []byte             `json:"key"`
	Rows []backupwork.Saved `json:"rows"`
}

// vaultTables are where the console keeps the passwords. The second one is missing in a
// vault from before 1.4.
var vaultTables = []struct{ kind, name, column string }{
	{savedPostgres, "public.project_credentials", "role_name"},
	{savedRedis, "public.redis_credentials", "username"},
}

func vaultKeyOf(secret []byte) string {
	return secrets.DeriveVaultKey(strings.TrimRight(string(secret), "\r\n"))
}

// key returns the key of the saved passwords in the file, or nil when there is none
// that fits to them.
func (c *chosen) key(ctx context.Context) ([]byte, error) {
	f, err := c.named(backupwork.VaultKeyName)
	if err != nil || f.Bytes == 0 || f.Bytes > maxVaultKey {
		return nil, nil
	}
	file, err := c.take(ctx, f)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	raw, err := io.ReadAll(io.NewSectionReader(file, 0, f.Bytes))
	if err != nil {
		return nil, err
	}
	if len(bytes.TrimRight(raw, "\r\n")) == 0 || secrets.VaultKeyFingerprint(vaultKeyOf(raw)) != c.inventory.VaultKey {
		return nil, nil
	}
	return raw, nil
}

func (s *server) savedPasswords(ctx context.Context) (rows []backupwork.Saved, err error) {
	err = s.asAdminRole(ctx, vaultDatabase, func(conn *pgx.Conn) error {
		for _, table := range vaultTables {
			var there bool
			if err := conn.QueryRow(ctx, `SELECT to_regclass($1) IS NOT NULL`, table.name).Scan(&there); err != nil {
				return withoutText(err)
			}
			if !there {
				continue
			}
			row := backupwork.Saved{Kind: table.kind}
			found, _ := conn.Query(ctx, `SELECT `+table.column+`, encrypted_password FROM `+table.name)
			if _, err := pgx.ForEachRow(found, []any{&row.Name, &row.Password}, func() error { rows = append(rows, row); return nil }); err != nil {
				return withoutText(err)
			}
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("read the saved passwords: %w", err)
	}
	return rows, nil
}

// savePasswords writes rows of the vault. When onlyRedis is set, the present ones of
// Redis go: its users are others then.
func (s *server) savePasswords(ctx context.Context, rows []backupwork.Saved, onlyRedis bool) error {
	err := s.asAdminRole(ctx, vaultDatabase, func(conn *pgx.Conn) error {
		return pgx.BeginFunc(ctx, conn, func(tx pgx.Tx) error {
			if onlyRedis {
				if _, err := tx.Exec(ctx, postgresadmin.CreateRedisPasswordsSQL); err != nil {
					return err
				}
				if _, err := tx.Exec(ctx, `DELETE FROM public.redis_credentials`); err != nil {
					return err
				}
			}
			for _, row := range rows {
				for _, table := range vaultTables {
					if table.kind != row.Kind || onlyRedis != (row.Kind == savedRedis) {
						continue
					}
					if _, err := tx.Exec(ctx, `INSERT INTO `+table.name+` AS t (`+table.column+`, encrypted_password, updated_at) VALUES ($1, $2, now())
						ON CONFLICT (`+table.column+`) DO UPDATE SET encrypted_password = EXCLUDED.encrypted_password, updated_at = now()`, row.Name, row.Password); err != nil {
						return err
					}
				}
			}
			return nil
		})
	})
	if err != nil {
		return fmt.Errorf("write the saved passwords: %w", withoutText(err))
	}
	done()
	return nil
}

// bringKey puts the key of the old server in the place of this one's, and encrypts what
// is saved here already with it. The rows and the key from before are written down
// first, so it can begin again anywhere.
func (j *restoreJob) bringKey(ctx context.Context, e *everything, files *chosen) error {
	if err := j.openPostgres(ctx, bootWait); err != nil {
		return err
	}
	defer j.closePostgres()
	key, err := files.key(ctx)
	if err != nil {
		return err
	}
	if key == nil {
		j.log.Warn("the file has no key that fits, so the logins get new passwords")
	}
	if e.Before == nil {
		present, err := readOwn(vaultKeyFile)
		if err != nil {
			return failedf(backupwork.FailedUnsupported, "key of the saved passwords: %w", err)
		}
		rows, err := j.server.savedPasswords(ctx)
		if err != nil {
			return err
		}
		e.Before = &vaultBefore{Key: present, Rows: rows}
		e.Restart = e.Restart || key != nil && !bytes.Equal(key, present)
		if err := e.keep(j); err != nil {
			return err
		}
	}
	if key != nil && !bytes.Equal(key, e.Before.Key) {
		ctx := context.WithoutCancel(ctx)
		if err := replaceFile(vaultKeyFile, key); err != nil {
			return fmt.Errorf("exchange the key of the saved passwords: %w", err)
		}
		done()
		var rows []backupwork.Saved
		for _, row := range e.Before.Rows {
			if password, err := secrets.Decrypt(vaultKeyOf(e.Before.Key), row.Password); err == nil {
				if row.Password, err = secrets.Encrypt(vaultKeyOf(key), password); err != nil {
					return err
				}
				rows = append(rows, row)
			}
		}
		if err := j.server.savePasswords(ctx, rows, false); err != nil {
			return err
		}
	}
	return j.startConsoleAgain(ctx, e)
}

// startConsoleAgain is only needed after a change that the console reads at its start.
func (j *restoreJob) startConsoleAgain(ctx context.Context, e *everything) error {
	if !e.Restart {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), consoleTime)
	defer cancel()
	if err := restartConsole(ctx); err != nil {
		return failedf(backupwork.FailedInterrupted, "start the console again: %w", err)
	}
	done()
	e.Restart = false
	return e.keep(j)
}

// redisPasswords are those of the users that came back, if the key of this server opens
// them now.
func redisPasswords(in *backupwork.Inventory, users []string, key string) (rows []backupwork.Saved) {
	there := map[string]bool{}
	for _, name := range users {
		there[name] = true
	}
	for _, row := range in.Vault {
		if _, err := secrets.Decrypt(key, row.Password); row.Kind == savedRedis && there[row.Name] && err == nil {
			rows = append(rows, row)
		}
	}
	return rows
}

// vaultBack puts everything in the vault back as it was.
func (j *restoreJob) vaultBack(ctx context.Context, e *everything) error {
	if e.Before == nil {
		return nil
	}
	present, err := readOwn(vaultKeyFile)
	if err != nil {
		return err
	}
	if !bytes.Equal(present, e.Before.Key) {
		e.Restart = true
		if err := e.keep(j); err != nil {
			return err
		}
	}
	if err := errors.Join(j.server.savePasswords(ctx, e.Before.Rows, false), j.server.savePasswords(ctx, e.Before.Rows, true)); err != nil {
		return err
	}
	if err := replaceFile(vaultKeyFile, e.Before.Key); err != nil {
		return err
	}
	done()
	return nil
}
