package auth

import (
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"time"

	"github.com/SSujitX/redgres/internal/apikeys"
	"github.com/SSujitX/redgres/internal/audit"
)

type Owner struct {
	ID           int64
	Username     string
	PasswordHash string
	CreatedAt    time.Time
}

func CreateOrReplaceOwner(db *sql.DB, username, password string, replace bool) (Owner, error) {
	hash, err := HashOwnerPassword(username, password)
	if err != nil {
		return Owner{}, err
	}
	return StoreOwner(db, username, hash, replace)
}

// DefaultOwnerName is the user name of an owner that nobody gave a name.
const DefaultOwnerName = "admin"

// HashOwnerPassword checks a new owner password and returns what is stored of it.
// Without a username the owner keeps the present one, and StoreOwner compares with it.
func HashOwnerPassword(username, password string) (string, error) {
	if username != "" {
		if err := ValidateUsername(username); err != nil {
			return "", err
		}
	}
	if err := ValidatePassword(password, NormalizeUsername(username)); err != nil {
		return "", err
	}
	return Hash(password)
}

// StoreOwner creates or replaces the owner with a hash from HashOwnerPassword. Replacing
// ends the sessions and API keys and clears the counted attempts.
// Without a username an owner keeps the present one, and a first one is called
// DefaultOwnerName.
func StoreOwner(db *sql.DB, username, hash string, replace bool) (Owner, error) {
	keep := username == ""
	if keep {
		username = DefaultOwnerName
	}
	if err := ValidateUsername(username); err != nil {
		return Owner{}, err
	}
	username = NormalizeUsername(username)
	now := time.Now().UTC().Format(time.RFC3339Nano)

	if err := EnsureSignIn(db); err != nil {
		return Owner{}, err
	}
	tx, err := db.Begin()
	if err != nil {
		return Owner{}, err
	}
	defer func() { _ = tx.Rollback() }()

	var existing Owner
	var existingCreated string
	err = tx.QueryRow(`SELECT id, username, created_at FROM owners LIMIT 1`).
		Scan(&existing.ID, &existing.Username, &existingCreated)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return Owner{}, err
	}
	found := err == nil
	if keep {
		name := username
		if found {
			name = existing.Username
		}
		if err := Verify(hash, name); err == nil {
			return Owner{}, ErrWeakPassword
		} else if !errors.Is(err, ErrMismatchedHash) {
			return Owner{}, err
		}
	}
	if found {
		if !replace {
			return Owner{}, ErrOwnerExists
		}
		if keep {
			username = existing.Username
		}
		if _, err := tx.Exec(`UPDATE owners SET username = ?, password_hash = ? WHERE id = ?`, username, []byte(hash), existing.ID); err != nil {
			return Owner{}, err
		}
		if err := noteEnded(tx, existing.ID, EndedByPassword, "", time.Now()); err != nil {
			return Owner{}, err
		}
		if _, err := tx.Exec(`DELETE FROM sessions WHERE owner_id = ?`, existing.ID); err != nil {
			return Owner{}, err
		}
		// Whoever guessed before this must not keep the owner waiting now. The second step
		// stays: a lost password is no lost phone.
		if err := forgetFailures(tx); err != nil {
			return Owner{}, err
		}
		if err := apikeys.DeleteAllTx(tx); err != nil {
			return Owner{}, err
		}
		requestID, err := ownerAuditRequestID()
		if err != nil {
			return Owner{}, err
		}
		if err := audit.RecordTx(
			tx,
			existing.Username,
			"owner.replace",
			username,
			"success",
			requestID,
			"",
			map[string]any{"previous_username": existing.Username, "username": username},
		); err != nil {
			return Owner{}, err
		}
		if err := tx.Commit(); err != nil {
			return Owner{}, err
		}
		created, _ := time.Parse(time.RFC3339Nano, existingCreated)
		return Owner{ID: existing.ID, Username: username, PasswordHash: hash, CreatedAt: created}, nil
	}

	res, err := tx.Exec(
		`INSERT INTO owners (username, password_hash, created_at) VALUES (?, ?, ?)`,
		username, []byte(hash), now,
	)
	if err != nil {
		return Owner{}, err
	}
	id, _ := res.LastInsertId()
	requestID, err := ownerAuditRequestID()
	if err != nil {
		return Owner{}, err
	}
	if err := audit.RecordTx(tx, username, "owner.create", username, "success", requestID, "",
		map[string]any{"username": username, "how": "command"}); err != nil {
		return Owner{}, err
	}
	if err := tx.Commit(); err != nil {
		return Owner{}, err
	}
	return Owner{ID: id, Username: username, PasswordHash: hash, CreatedAt: time.Now().UTC()}, nil
}

func ownerAuditRequestID() (string, error) {
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(raw[:]), nil
}

func GetOwner(db *sql.DB) (Owner, error) {
	var o Owner
	var hash []byte
	var created string
	err := db.QueryRow(`SELECT id, username, password_hash, created_at FROM owners LIMIT 1`).
		Scan(&o.ID, &o.Username, &hash, &created)
	if err != nil {
		return Owner{}, err
	}
	o.PasswordHash = string(hash)
	o.CreatedAt, _ = time.Parse(time.RFC3339Nano, created)
	return o, nil
}

func LookupOwnerByUsername(db *sql.DB, username string) (Owner, error) {
	var o Owner
	var hash []byte
	var created string
	err := db.QueryRow(
		`SELECT id, username, password_hash, created_at FROM owners WHERE username = ?`,
		NormalizeUsername(username),
	).Scan(&o.ID, &o.Username, &hash, &created)
	if err != nil {
		return Owner{}, err
	}
	o.PasswordHash = string(hash)
	o.CreatedAt, _ = time.Parse(time.RFC3339Nano, created)
	return o, nil
}
