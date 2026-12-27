package auth

import (
	"cmp"
	"database/sql"
	"errors"
	"time"

	"github.com/SSujitX/redgres/internal/audit"
)

const (
	// ProofLife is how long a typed owner password allows to see saved passwords.
	ProofLife = 30 * time.Minute

	// EndedBySignIn and EndedByPassword say why a session is gone although its time was
	// not over: somebody signed in elsewhere, or root set a new password.
	EndedBySignIn   = "sign_in"
	EndedByPassword = "password"

	// CodeTime is how long the code may come after the password.
	CodeTime = 5 * time.Minute

	endedNoteLife = 24 * time.Hour
	maxEndedNotes = 20

	// SignInRefused and CodeRefused are the audit events of a refused sign-in. The second
	// one means that somebody had the password. Its outcome is audit.NoAnswer when no code came.
	SignInRefused = "owner.login"
	CodeRefused   = "owner.login.code"
)

// SignedIn is who signs in now, and from where. Counted is the address for the brake, when
// that is not ClientIP. SecondStep says what came after the password: "app",
// "recovery_code" or nothing.
type SignedIn struct {
	Owner      Owner
	ClientIP   string
	Counted    string
	SecondStep string
	RequestID  string
}

// SignIn makes the session of an owner who proved to be the owner. It ends the one of
// before, leaves a note for its browser, remembers what happened since the last sign-in,
// and writes the audit event: all of it, or nothing.
func SignIn(db *sql.DB, in SignedIn, idle, absolute time.Duration, now time.Time) (IssuedSession, error) {
	tx, err := db.Begin()
	if err != nil {
		return IssuedSession{}, err
	}
	defer func() { _ = tx.Rollback() }()
	if err := noteEnded(tx, in.Owner.ID, EndedBySignIn, in.ClientIP, now); err != nil {
		return IssuedSession{}, err
	}
	issued, err := createSession(tx, in.Owner.ID, idle, absolute, now)
	if err != nil {
		return IssuedSession{}, err
	}
	issued.Username = in.Owner.Username
	before, err := lastSignIn(tx, in.ClientIP, now)
	if err != nil {
		return IssuedSession{}, err
	}
	if _, err := tx.Exec(`INSERT INTO session_facts (token_hash, proved_at, before_at, before_ip, failed, had_password) VALUES (?, ?, ?, ?, ?, ?)`,
		issued.TokenHash, now.UTC().Format(time.RFC3339Nano), before.At, before.ClientIP, before.Failed, before.HadPassword); err != nil {
		return IssuedSession{}, err
	}
	if err := rememberAddress(tx, cmp.Or(in.Counted, in.ClientIP), now); err != nil {
		return IssuedSession{}, err
	}
	about := map[string]any{"username": in.Owner.Username}
	if in.SecondStep != "" {
		about["second_step"] = in.SecondStep
	}
	if err := audit.RecordTx(tx, in.Owner.Username, "owner.login", in.Owner.Username, "success", in.RequestID, in.ClientIP, about); err != nil {
		return IssuedSession{}, err
	}
	return issued, tx.Commit()
}

// LastSignIn is the sign-in before the present one. At is empty when there was none.
type LastSignIn struct {
	At, ClientIP string
	Failed       int // refused sign-ins since then
	HadPassword  int // how many of them had the right password
}

// lastSignIn reads the audit log before the present sign-in is in it. A wrong code just
// before it from the same address was a slip of the owner, who got in now.
func lastSignIn(tx *sql.Tx, clientIP string, now time.Time) (LastSignIn, error) {
	var last LastSignIn
	var id int64
	err := tx.QueryRow(`SELECT id, created_at, client_ip FROM audit_events
		WHERE action IN ('owner.login', 'owner.create') AND outcome = 'success' AND client_ip IS NOT NULL ORDER BY id DESC LIMIT 1`).
		Scan(&id, &last.At, &last.ClientIP)
	if errors.Is(err, sql.ErrNoRows) {
		return LastSignIn{}, nil
	}
	if err != nil {
		return LastSignIn{}, err
	}
	err = tx.QueryRow(`SELECT COUNT(*), COUNT(*) FILTER (WHERE action = ? AND NOT (client_ip = ? AND created_at >= ?))
		FROM audit_events WHERE id > ? AND action IN (?, ?) AND outcome IN ('failure', ?)`,
		CodeRefused, clientIP, now.Add(-CodeTime).UTC().Format(time.RFC3339Nano), id, SignInRefused, CodeRefused, audit.NoAnswer).
		Scan(&last.Failed, &last.HadPassword)
	return last, err
}

// SignInBefore is what SignIn remembered for this session. Without a note, as for the
// session that a setup link made, it is empty.
func SignInBefore(db *sql.DB, sess Session) (LastSignIn, error) {
	var last LastSignIn
	err := db.QueryRow(`SELECT before_at, before_ip, failed, had_password FROM session_facts WHERE token_hash = ?`, sess.TokenHash).
		Scan(&last.At, &last.ClientIP, &last.Failed, &last.HadPassword)
	if errors.Is(err, sql.ErrNoRows) {
		return LastSignIn{}, nil
	}
	return last, err
}

// Proved reports whether the owner password was typed in this session during the last 30
// minutes, at the sign-in or for anything that asks for it again.
func Proved(db *sql.DB, sess Session, now time.Time) (bool, error) {
	last := sess.CreatedAt // of a session without a note: it began with the password
	var raw string
	err := db.QueryRow(`SELECT proved_at FROM session_facts WHERE token_hash = ?`, sess.TokenHash).Scan(&raw)
	if err == nil {
		last, err = time.Parse(time.RFC3339Nano, raw)
	}
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return false, err
	}
	age := now.Sub(last)
	return age >= -time.Minute && age < ProofLife, nil
}

// Prove notes that the owner password was typed now.
func Prove(db *sql.DB, sess Session, now time.Time) error {
	_, err := db.Exec(`INSERT INTO session_facts (token_hash, proved_at) SELECT ?, ? WHERE EXISTS (SELECT 1 FROM sessions WHERE token_hash = ?)
		ON CONFLICT (token_hash) DO UPDATE SET proved_at = excluded.proved_at`,
		sess.TokenHash, now.UTC().Format(time.RFC3339Nano), sess.TokenHash)
	return err
}

// Ended says what ended a session before its time.
type Ended struct {
	By, At, ClientIP string
}

// noteEnded leaves a note for each session of the owner that is still good, just before it
// is deleted. Only the browser that has the token of the session can read it.
func noteEnded(tx *sql.Tx, ownerID int64, by, clientIP string, now time.Time) error {
	at := now.UTC().Format(time.RFC3339Nano)
	if _, err := tx.Exec(`DELETE FROM session_facts WHERE token_hash NOT IN (SELECT token_hash FROM sessions)
		AND (ended_by = '' OR ended_at < ? OR token_hash NOT IN (SELECT token_hash FROM session_facts WHERE ended_by <> '' ORDER BY ended_at DESC LIMIT ?))`,
		now.Add(-endedNoteLife).UTC().Format(time.RFC3339Nano), maxEndedNotes-1); err != nil {
		return err
	}
	_, err := tx.Exec(`INSERT INTO session_facts (token_hash, proved_at, ended_by, ended_at, ended_ip)
		SELECT token_hash, created_at, ?, ?, ? FROM sessions WHERE owner_id = ? AND idle_expires_at > ? AND absolute_expires_at > ?
		ON CONFLICT (token_hash) DO UPDATE SET ended_by = excluded.ended_by, ended_at = excluded.ended_at, ended_ip = excluded.ended_ip`,
		by, at, clientIP, ownerID, at, at)
	return err
}

// EndedSession says for a day why the session of this token is gone, when another sign-in
// or root ended it. ok is false when it ran out or its owner signed out.
func EndedSession(db *sql.DB, rawToken string, now time.Time) (ended Ended, ok bool, err error) {
	if rawToken == "" {
		return Ended{}, false, nil
	}
	err = db.QueryRow(`SELECT ended_by, ended_at, ended_ip FROM session_facts WHERE token_hash = ? AND ended_by <> '' AND ended_at >= ?`,
		HashToken(rawToken), now.Add(-endedNoteLife).UTC().Format(time.RFC3339Nano)).Scan(&ended.By, &ended.At, &ended.ClientIP)
	if errors.Is(err, sql.ErrNoRows) {
		return Ended{}, false, nil
	}
	return ended, err == nil, err
}
