package auth

import (
	"crypto/rand"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"errors"
	"fmt"
	"time"

	"github.com/SSujitX/redgres/internal/audit"
)

const (
	// SetupLinkLife is how long a setup link works (ADR-022).
	SetupLinkLife = 30 * time.Minute

	setupTokenBytes = 32

	// The attempts of the setup page have an address and a name of their own, so
	// that they never count against the sign-in of the owner.
	setupIPPrefix = "\x00setup:"
	setupName     = "setup"
)

// ErrSetupLink means that a setup link opens nothing. It does not say why: the
// link can be wrong, used or too old, or there is an owner already.
var ErrSetupLink = errors.New("the setup link is not valid")

// NewSetupToken makes the secret part of a setup link, and the hash that is all
// the control state keeps of it.
func NewSetupToken() (token string, hash []byte, err error) {
	raw := make([]byte, setupTokenBytes)
	if _, err := rand.Read(raw); err != nil {
		return "", nil, err
	}
	token = base64.RawURLEncoding.EncodeToString(raw)
	return token, HashToken(token), nil
}

// EnsureSetupLink creates the table outside the numbered migrations, so that a
// rollback to a release without it still opens the state file.
func EnsureSetupLink(db *sql.DB) error {
	if _, err := db.Exec(`
CREATE TABLE IF NOT EXISTS setup_link (
    id INTEGER PRIMARY KEY CHECK (id = 1),
    token_hash BLOB NOT NULL,
    expires_at INTEGER NOT NULL
)`); err != nil {
		return fmt.Errorf("create setup_link: %w", err)
	}
	return nil
}

// StoreSetupLink keeps the hash of a new link instead of the one before. With an
// owner there is nothing to set up: ErrOwnerExists.
func StoreSetupLink(db *sql.DB, hash []byte, now time.Time) error {
	if len(hash) != len(HashToken("")) {
		return errors.New("invalid setup link hash")
	}
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	// Writing first takes the lock, so nothing can change between the look and the end.
	if _, err := tx.Exec(`INSERT INTO setup_link (id, token_hash, expires_at) VALUES (1, ?, ?)
		ON CONFLICT (id) DO UPDATE SET token_hash = excluded.token_hash, expires_at = excluded.expires_at`,
		hash, now.Add(SetupLinkLife).Unix()); err != nil {
		return err
	}
	var owned bool
	if err := tx.QueryRow(`SELECT EXISTS (SELECT 1 FROM owners)`).Scan(&owned); err != nil {
		return err
	}
	if owned {
		return ErrOwnerExists
	}
	return tx.Commit()
}

type rowQuery interface {
	QueryRow(query string, args ...any) *sql.Row
}

// CheckSetupLink returns ErrSetupLink unless this token makes the owner now. It
// looks at the same things in every case, so that its time says no more than its
// answer.
func CheckSetupLink(q rowQuery, token string, now time.Time) error {
	var (
		owned   bool
		stored  []byte
		expires sql.NullInt64
	)
	if err := q.QueryRow(`SELECT EXISTS (SELECT 1 FROM owners),
		(SELECT token_hash FROM setup_link WHERE id = 1), (SELECT expires_at FROM setup_link WHERE id = 1)`).
		Scan(&owned, &stored, &expires); err != nil {
		return err
	}
	hash := HashToken(token)
	known := len(stored) == len(hash)
	if !known {
		stored = make([]byte, len(hash))
	}
	same := subtle.ConstantTimeCompare(stored, hash) == 1
	left := time.Unix(expires.Int64, 0).Sub(now)
	// A link never has more time left than it was made with, unless the clock was set back.
	inTime := left > 0 && left <= SetupLinkLife
	if owned || !known || !same || !inTime {
		return ErrSetupLink
	}
	return nil
}

// SetupOwner is who a setup link makes the owner. PasswordHash comes from
// HashOwnerPassword.
type SetupOwner struct {
	Username     string
	PasswordHash string
	ClientIP     string
	RequestID    string
}

// CreateOwnerWithLink makes the owner and signs them in. The link is checked
// again, and the owner, the end of the link, the audit event and the session are
// one transaction: all of it happens, or nothing.
func CreateOwnerWithLink(db *sql.DB, token string, owner SetupOwner, idle, absolute time.Duration, now time.Time) (IssuedSession, error) {
	if err := ValidateUsername(owner.Username); err != nil {
		return IssuedSession{}, err
	}
	username := NormalizeUsername(owner.Username)
	tx, err := db.Begin()
	if err != nil {
		return IssuedSession{}, err
	}
	defer func() { _ = tx.Rollback() }()
	// Writing first takes the lock: of two requests, or a request and a command of
	// root, the second one sees what the first one did.
	if _, err := tx.Exec(`DELETE FROM setup_link WHERE expires_at <= ?`, now.Unix()); err != nil {
		return IssuedSession{}, err
	}
	if err := CheckSetupLink(tx, token, now); err != nil {
		return IssuedSession{}, err
	}
	res, err := tx.Exec(`INSERT INTO owners (username, password_hash, created_at) VALUES (?, ?, ?)`,
		username, []byte(owner.PasswordHash), now.UTC().Format(time.RFC3339Nano))
	if err != nil {
		return IssuedSession{}, err
	}
	ownerID, err := res.LastInsertId()
	if err != nil {
		return IssuedSession{}, err
	}
	if _, err := tx.Exec(`DELETE FROM setup_link`); err != nil {
		return IssuedSession{}, err
	}
	if err := audit.RecordTx(tx, username, "owner.create", username, "success", owner.RequestID, owner.ClientIP,
		map[string]any{"username": username, "how": "browser"}); err != nil {
		return IssuedSession{}, err
	}
	issued, err := createSession(tx, ownerID, idle, absolute, now)
	if err != nil {
		return IssuedSession{}, err
	}
	issued.Username = username
	return issued, tx.Commit()
}

func (s AttemptStore) ReserveSetupFailure(ip string, now time.Time) error {
	return s.ReserveFailure(setupName, setupIPPrefix+ip, now)
}

func (s AttemptStore) RecordSetupSuccess(ip string, now time.Time) error {
	return s.RecordSuccess(setupName, setupIPPrefix+ip, now)
}
