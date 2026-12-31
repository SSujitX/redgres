package auth

import (
	"database/sql"
	"errors"
	"time"

	"github.com/SSujitX/redgres/internal/apikeys"
	"github.com/SSujitX/redgres/internal/audit"
)

// RestoredOwner is the account of another server that root brings to this one.
type RestoredOwner struct {
	Username     string
	PasswordHash string
	// Replaces is the name of the account here whose place it takes.
	Replaces  string
	RequestID string
}

// ErrOtherOwner means that an account is here that root did not agree to replace.
var ErrOtherOwner = errors.New("another owner exists")

// UsableHash reports whether a hash from another server is one that this program could
// have made. To check a password with any other could take all memory of the server.
func UsableHash(encoded string) bool {
	p, salt, sum, err := decode(encoded)
	return err == nil && encode(p, salt, sum) == encoded &&
		p.Memory >= 8*uint32(p.Parallelism) && p.Memory <= 4*DefaultMemoryKiB && p.Time >= 1 && p.Time <= 4*DefaultTime && p.Parallelism >= 1 && p.Parallelism <= 4*DefaultParallelism &&
		p.SaltLen >= DefaultSaltLen && p.SaltLen <= 64 && p.KeyLen >= DefaultKeyLen && p.KeyLen <= 64
}

// BringOwner makes the account and ends whatever let somebody in before: sessions, API
// keys, the setup link and the second step at sign-in, whose key stays with the old server.
// It is one transaction, and does nothing when this request has done it already.
func BringOwner(db *sql.DB, owner RestoredOwner) error {
	if err := ValidateUsername(owner.Username); err != nil {
		return err
	}
	if owner.Username != NormalizeUsername(owner.Username) || !UsableHash(owner.PasswordHash) || owner.RequestID == "" {
		return ErrInvalidHash
	}
	// It comes before EnsureSignIn, which would take the addresses of the old server from its log.
	var done bool
	if err := db.QueryRow(`SELECT EXISTS (SELECT 1 FROM audit_events WHERE request_id = ? AND action IN ('owner.create', 'owner.replace'))`, owner.RequestID).Scan(&done); err != nil || done {
		return err
	}
	if err := errors.Join(EnsureSetupLink(db), EnsureSignIn(db)); err != nil {
		return err
	}
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	// Writing first takes the lock, so no other account can be made meanwhile.
	if _, err := tx.Exec(`DELETE FROM setup_link`); err != nil {
		return err
	}
	var id int64
	var present string
	switch err := tx.QueryRow(`SELECT id, username FROM owners LIMIT 1`).Scan(&id, &present); {
	case errors.Is(err, sql.ErrNoRows):
		if _, err := tx.Exec(`INSERT INTO owners (username, password_hash, created_at) VALUES (?, ?, ?)`,
			owner.Username, []byte(owner.PasswordHash), time.Now().UTC().Format(time.RFC3339Nano)); err != nil {
			return err
		}
		err = audit.RecordTx(tx, owner.Username, "owner.create", owner.Username, "success", owner.RequestID, "", map[string]any{"username": owner.Username, "how": "restore"})
		if err != nil {
			return err
		}
	case err != nil:
		return err
	case present != owner.Replaces:
		return ErrOtherOwner
	default:
		if _, err := tx.Exec(`UPDATE owners SET username = ?, password_hash = ? WHERE id = ?`, owner.Username, []byte(owner.PasswordHash), id); err != nil {
			return err
		}
		if err := audit.RecordTx(tx, present, "owner.replace", owner.Username, "success", owner.RequestID, "",
			map[string]any{"previous_username": present, "username": owner.Username}); err != nil {
			return err
		}
	}
	for _, statement := range []string{`DELETE FROM sessions`, `DELETE FROM session_facts`, `DELETE FROM login_attempts`, `DELETE FROM known_addresses`, `DELETE FROM two_step`, `DELETE FROM recovery_codes`} {
		if _, err := tx.Exec(statement); err != nil {
			return err
		}
	}
	if err := apikeys.DeleteAllTx(tx); err != nil {
		return err
	}
	return tx.Commit()
}
