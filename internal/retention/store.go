package retention

import (
	"database/sql"
	"fmt"
	"slices"
	"time"
)

// Setting is one choice of the owner.
type Setting string

const (
	LogLimitMB    Setting = "log_limit_mb"
	AuditKeepDays Setting = "audit_keep_days"
)

// Choices lists what a setting can be. An unknown setting has none.
func (s Setting) Choices() []int {
	switch s {
	case LogLimitMB:
		return LogChoicesMB
	case AuditKeepDays:
		return AuditChoicesDays
	}
	return nil
}

func (s Setting) Allows(value int) bool { return slices.Contains(s.Choices(), value) }

type Store struct {
	DB *sql.DB
}

// Ensure creates the table outside the numbered migrations, so that a rollback
// to a release without it still opens the state file.
func (s Store) Ensure() error {
	if _, err := s.DB.Exec(`
CREATE TABLE IF NOT EXISTS retention_settings (
    name TEXT PRIMARY KEY,
    value INTEGER NOT NULL,
    updated_at TEXT NOT NULL
)`); err != nil {
		return fmt.Errorf("create retention_settings: %w", err)
	}
	return nil
}

// Load returns every setting. A stored value that is not a choice of this
// release counts as the default. With an error all of them are the defaults,
// which delete the least of the audit log.
func (s Store) Load() (map[Setting]int, error) {
	out := defaults()
	rows, err := s.DB.Query(`SELECT name, value FROM retention_settings WHERE typeof(value) = 'integer'`)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var name string
		var value int
		if err := rows.Scan(&name, &value); err != nil {
			return defaults(), err
		}
		if Setting(name).Allows(value) {
			out[Setting(name)] = value
		}
	}
	if err := rows.Err(); err != nil {
		return defaults(), err
	}
	return out, nil
}

func defaults() map[Setting]int {
	return map[Setting]int{LogLimitMB: DefaultLogMB, AuditKeepDays: DefaultAuditDays}
}

func SetTx(tx *sql.Tx, setting Setting, value int, now time.Time) error {
	if !setting.Allows(value) {
		return fmt.Errorf("%d is not a choice of %q", value, setting)
	}
	_, err := tx.Exec(`
INSERT INTO retention_settings (name, value, updated_at) VALUES (?, ?, ?)
ON CONFLICT (name) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at`,
		string(setting), value, now.UTC().Format(time.RFC3339Nano))
	return err
}
