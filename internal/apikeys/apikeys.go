// Package apikeys stores the keys that scripts and AI assistants use instead of
// the console session (ADR-017). Only a hash of a key is kept.
package apikeys

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
)

const (
	TokenPrefix = "rgk_"
	MaxKeys     = 50
	MaxDays     = 365

	secretBytes = 32
	shownChars  = 12
	keepExpired = 30 * 24 * time.Hour
	touchEvery  = time.Minute
)

// Always is part of every key.
const Always = "platform.read"

// Grantable lists the capabilities a key can have. What is missing here is
// missing on purpose: the terminal, the keys, the switches and the domain would
// let a key widen its own rights or cut the owner off.
var Grantable = []string{
	Always, "platform.logs", "audit.read",
	"postgres.read", "postgres.provision", "postgres.credentials", "postgres.destructive",
	"redis.read", "redis.provision", "redis.credentials", "redis.destructive",
}

var (
	ErrUnknown  = errors.New("unknown api key")
	ErrNameUsed = errors.New("an api key has this name")
	ErrTooMany  = errors.New("too many api keys")

	nameShape  = regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9 ._-]{0,58}[A-Za-z0-9])?$`)
	tokenShape = regexp.MustCompile(`^rgk_[A-Za-z0-9_-]{43}$`)
)

type Key struct {
	ID           string
	Name         string
	Prefix       string
	Capabilities []string
	CreatedAt    time.Time
	ExpiresAt    time.Time
	LastUsedAt   time.Time // zero: never
	LastUsedFrom string
}

func (k Key) Can(capability string) bool { return slices.Contains(k.Capabilities, capability) }

func (k Key) Expired(now time.Time) bool { return !now.Before(k.ExpiresAt) }

// Actor is how the audit log names what a key did.
func (k Key) Actor() string { return "key " + k.Name }

func NameOK(name string) bool { return nameShape.MatchString(name) }

func DaysOK(days int) bool { return days >= 1 && days <= MaxDays }

// Normalize returns the capabilities in their fixed order with Always, or false
// when one of them cannot be given to a key.
func Normalize(capabilities []string) ([]string, bool) {
	for _, name := range capabilities {
		if !slices.Contains(Grantable, name) {
			return nil, false
		}
	}
	out := []string{Always}
	for _, name := range Grantable[1:] {
		if slices.Contains(capabilities, name) {
			out = append(out, name)
		}
	}
	return out, true
}

type Store struct {
	DB *sql.DB
}

type execer interface {
	Exec(query string, args ...any) (sql.Result, error)
}

func ensure(db execer) error {
	if _, err := db.Exec(`
CREATE TABLE IF NOT EXISTS api_keys (
    id TEXT PRIMARY KEY,
    name TEXT NOT NULL COLLATE NOCASE UNIQUE,
    token_hash BLOB NOT NULL UNIQUE,
    prefix TEXT NOT NULL,
    capabilities TEXT NOT NULL,
    owner_mark BLOB NOT NULL,
    created_at INTEGER NOT NULL,
    expires_at INTEGER NOT NULL,
    last_used_at INTEGER NOT NULL DEFAULT 0,
    last_used_from TEXT NOT NULL DEFAULT ''
)`); err != nil {
		return fmt.Errorf("create api_keys: %w", err)
	}
	return nil
}

// Ensure creates the table outside the numbered migrations, so that a rollback
// to a release without it still opens the state file.
func (s Store) Ensure() error { return ensure(s.DB) }

// ownerMark ties a key to the owner password it was made under. A release that
// knows no keys, or a restored state file, can change the password without
// deleting them; the mark ends them all the same.
func ownerMark(passwordHash []byte) []byte {
	sum := sha256.Sum256(append([]byte("redgres api keys\x00"), passwordHash...))
	return sum[:]
}

func tokenHash(token string) []byte {
	sum := sha256.Sum256([]byte(token))
	return sum[:]
}

// CreateTx stores a new key and returns it with its secret, which exists nowhere
// else. An expired key gives its name free.
func CreateTx(tx *sql.Tx, name string, capabilities []string, days int, now time.Time) (Key, string, error) {
	capabilities, ok := Normalize(capabilities)
	if !ok || !NameOK(name) || !DaysOK(days) {
		return Key{}, "", errors.New("invalid api key")
	}
	var ownerHash []byte
	if err := tx.QueryRow(`SELECT password_hash FROM owners LIMIT 1`).Scan(&ownerHash); err != nil {
		return Key{}, "", err
	}
	if _, err := tx.Exec(`DELETE FROM api_keys WHERE expires_at <= ? AND (name = ? OR expires_at <= ?)`,
		now.Unix(), name, now.Add(-keepExpired).Unix()); err != nil {
		return Key{}, "", err
	}
	var used, live int
	if err := tx.QueryRow(`SELECT COALESCE(SUM(name = ?), 0), COALESCE(SUM(expires_at > ?), 0) FROM api_keys`, name, now.Unix()).Scan(&used, &live); err != nil {
		return Key{}, "", err
	}
	if used > 0 {
		return Key{}, "", ErrNameUsed
	}
	if live >= MaxKeys {
		return Key{}, "", ErrTooMany
	}
	raw := make([]byte, secretBytes+16)
	if _, err := rand.Read(raw); err != nil {
		return Key{}, "", err
	}
	token := TokenPrefix + base64.RawURLEncoding.EncodeToString(raw[:secretBytes])
	created := now.UTC().Truncate(time.Second)
	key := Key{
		ID:           hex.EncodeToString(raw[secretBytes:]),
		Name:         name,
		Prefix:       token[:shownChars],
		Capabilities: capabilities,
		CreatedAt:    created,
		ExpiresAt:    created.AddDate(0, 0, days),
	}
	_, err := tx.Exec(`
INSERT INTO api_keys (id, name, token_hash, prefix, capabilities, owner_mark, created_at, expires_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		key.ID, key.Name, tokenHash(token), key.Prefix, strings.Join(capabilities, ","), ownerMark(ownerHash),
		key.CreatedAt.Unix(), key.ExpiresAt.Unix())
	if err != nil {
		return Key{}, "", err
	}
	return key, token, nil
}

const columns = `k.id, k.name, k.prefix, k.capabilities, k.created_at, k.expires_at, k.last_used_at, k.last_used_from, k.owner_mark, o.password_hash`

// scan returns ErrUnknown for a key that was made under another owner password.
func scan(row interface{ Scan(...any) error }) (Key, error) {
	var key Key
	var capabilities string
	var created, expires, used int64
	var mark, ownerHash []byte
	if err := row.Scan(&key.ID, &key.Name, &key.Prefix, &capabilities, &created, &expires, &used, &key.LastUsedFrom, &mark, &ownerHash); err != nil {
		return Key{}, err
	}
	if subtle.ConstantTimeCompare(mark, ownerMark(ownerHash)) != 1 {
		return Key{}, ErrUnknown
	}
	// A capability this release does not give to keys is worth nothing.
	key.Capabilities = slices.DeleteFunc(strings.Split(capabilities, ","), func(name string) bool {
		return !slices.Contains(Grantable, name)
	})
	key.CreatedAt, key.ExpiresAt = time.Unix(created, 0).UTC(), time.Unix(expires, 0).UTC()
	if used > 0 {
		key.LastUsedAt = time.Unix(used, 0).UTC()
	}
	return key, nil
}

// List returns the keys that work and those that expired in the last 30 days,
// newest first.
func (s Store) List(now time.Time) ([]Key, error) {
	rows, err := s.DB.Query(`SELECT `+columns+` FROM api_keys k, (SELECT password_hash FROM owners LIMIT 1) o
WHERE k.expires_at > ? ORDER BY k.created_at DESC, k.rowid DESC`, now.Add(-keepExpired).Unix())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	keys := []Key{}
	for rows.Next() {
		key, err := scan(rows)
		if errors.Is(err, ErrUnknown) {
			continue
		}
		if err != nil {
			return nil, err
		}
		keys = append(keys, key)
	}
	return keys, rows.Err()
}

// Lookup returns the key a request was signed with. ErrUnknown covers every
// token that does not work; the caller must not say which case it is.
func (s Store) Lookup(token string, now time.Time) (Key, error) {
	if !tokenShape.MatchString(token) {
		return Key{}, ErrUnknown
	}
	key, err := scan(s.DB.QueryRow(`SELECT `+columns+` FROM api_keys k, (SELECT password_hash FROM owners LIMIT 1) o
WHERE k.token_hash = ?`, tokenHash(token)))
	if errors.Is(err, sql.ErrNoRows) || (err == nil && key.Expired(now)) {
		return Key{}, ErrUnknown
	}
	return key, err
}

// Touch notes the use of a key, at most once a minute.
func (s Store) Touch(key Key, clientIP string, now time.Time) error {
	if now.Sub(key.LastUsedAt) < touchEvery {
		return nil
	}
	_, err := s.DB.Exec(`UPDATE api_keys SET last_used_at = ?, last_used_from = ? WHERE id = ?`, now.Unix(), clientIP, key.ID)
	return err
}

// DeleteTx deletes one key and returns its name.
func DeleteTx(tx *sql.Tx, id string) (string, error) {
	var name string
	err := tx.QueryRow(`DELETE FROM api_keys WHERE id = ? RETURNING name`, id).Scan(&name)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrUnknown
	}
	return name, err
}

// DeleteAllTx deletes every key. It works on a state file that never had one.
func DeleteAllTx(tx *sql.Tx) error {
	if err := ensure(tx); err != nil {
		return err
	}
	_, err := tx.Exec(`DELETE FROM api_keys`)
	return err
}
