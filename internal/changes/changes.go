// Package changes stores which data changes the owner allowed from the console.
package changes

import (
	"database/sql"
	"fmt"
	"time"
)

type Name string

const (
	RowEdit     Name = "postgres_row_edit"
	RowDelete   Name = "postgres_row_delete"
	Truncate    Name = "postgres_truncate"
	Drop        Name = "postgres_drop"
	RedisEdit   Name = "redis_key_edit"
	RedisDelete Name = "redis_key_delete"
)

// Names lists every switch. All of them are off until someone turns them on.
var Names = []Name{RowEdit, RowDelete, Truncate, Drop, RedisEdit, RedisDelete}

func Known(name Name) bool {
	for _, known := range Names {
		if name == known {
			return true
		}
	}
	return false
}

type Store struct {
	DB *sql.DB
}

// Ensure creates the table outside the numbered migrations. An older release
// refuses a state file with a newer schema version, so a migration would block
// the rollback to it; a table it does not know is ignored.
func (s Store) Ensure() error {
	if _, err := s.DB.Exec(`
CREATE TABLE IF NOT EXISTS change_switches (
    name TEXT PRIMARY KEY,
    allowed INTEGER NOT NULL CHECK (allowed IN (0, 1)),
    updated_at TEXT NOT NULL
)`); err != nil {
		return fmt.Errorf("create change_switches: %w", err)
	}
	return nil
}

func (s Store) Load() (map[Name]bool, error) {
	rows, err := s.DB.Query(`SELECT name, allowed FROM change_switches`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[Name]bool, len(Names))
	for rows.Next() {
		var name string
		var allowed bool
		if err := rows.Scan(&name, &allowed); err != nil {
			return nil, err
		}
		if Known(Name(name)) {
			out[Name(name)] = allowed
		}
	}
	return out, rows.Err()
}

func SetTx(tx *sql.Tx, name Name, allowed bool, now time.Time) error {
	if !Known(name) {
		return fmt.Errorf("unknown change switch %q", name)
	}
	_, err := tx.Exec(`
INSERT INTO change_switches (name, allowed, updated_at) VALUES (?, ?, ?)
ON CONFLICT (name) DO UPDATE SET allowed = excluded.allowed, updated_at = excluded.updated_at`,
		string(name), allowed, now.UTC().Format(time.RFC3339Nano))
	return err
}
