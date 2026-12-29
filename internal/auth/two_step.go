package auth

import (
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base32"
	"encoding/base64"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/SSujitX/redgres/internal/audit"
	"github.com/SSujitX/redgres/internal/secrets"
	"github.com/SSujitX/redgres/internal/securefile"
)

const (
	// RecoveryCodes is how many codes there are for the day the phone is gone.
	RecoveryCodes = 10

	recoveryCodeBytes = 10 // 80 random bits, so that a plain SHA-256 of it tells nothing
	twoStepKeyBytes   = 32

	// Whoever gets to the code has the right password already, and one code in a million
	// opens. So wrong ones are counted over all addresses, without an end, until a good one.
	freeWrongCodes = 10
	maxCodePause   = 15 * time.Minute
)

var (
	// ErrCodeWrong means that a code opens nothing: it is wrong, too old or was used.
	ErrCodeWrong = errors.New("the code is not right")
	// ErrTwoStepOff means that there is no second step, and ErrTwoStepOn that there is one.
	ErrTwoStepOff = errors.New("the second step at sign-in is off")
	ErrTwoStepOn  = errors.New("the second step at sign-in is on")
	// ErrTwoStepKey means that the key in the control state cannot be read, because the file
	// that opens it is gone or another one. Only a recovery code or root helps then.
	ErrTwoStepKey = errors.New("the key of the second step cannot be read")
)

var recoveryText = base32.NewEncoding("abcdefghijkmnpqrstuvwxyz23456789").WithPadding(base32.NoPadding)

// TwoStep is the second step at sign-in (ADR-032). The control state holds the key of the
// app encrypted, and KeyFile holds what opens it, because every backup has the control state.
type TwoStep struct {
	DB      *sql.DB
	KeyFile string
}

// TwoStepKeyFile is where the key lies that encrypts the one of the app.
func TwoStepKeyFile(statePath string) string {
	return filepath.Join(filepath.Dir(statePath), "secrets", "two-step.key")
}

// TwoStepStatus is what the owner may see of it.
type TwoStepStatus struct {
	On           bool
	Since        time.Time
	RecoveryLeft int
}

// EnsureSignIn creates what the sign-in keeps outside the numbered migrations, so that a
// rollback to a release without it still opens the control state. Such a release asks for
// the password alone; the next update brings the second step back.
func EnsureSignIn(db *sql.DB) error {
	if _, err := db.Exec(`
CREATE TABLE IF NOT EXISTS two_step (
    id INTEGER PRIMARY KEY CHECK (id = 1),
    owner_id INTEGER NOT NULL,
    secret TEXT NOT NULL,
    turned_on_at TEXT NOT NULL,
    last_step INTEGER NOT NULL,
    wrong INTEGER NOT NULL DEFAULT 0,
    wrong_at TEXT NOT NULL DEFAULT ''
);
CREATE TABLE IF NOT EXISTS recovery_codes (
    hash BLOB PRIMARY KEY,
    used_at TEXT
);
CREATE TABLE IF NOT EXISTS known_addresses (
    address TEXT PRIMARY KEY,
    last_at TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS session_facts (
    token_hash BLOB PRIMARY KEY,
    proved_at TEXT NOT NULL,
    before_at TEXT NOT NULL DEFAULT '',
    before_ip TEXT NOT NULL DEFAULT '',
    failed INTEGER NOT NULL DEFAULT 0,
    had_password INTEGER NOT NULL DEFAULT 0,
    ended_by TEXT NOT NULL DEFAULT '',
    ended_at TEXT NOT NULL DEFAULT '',
    ended_ip TEXT NOT NULL DEFAULT ''
)`); err != nil {
		return fmt.Errorf("create the tables of the sign-in: %w", err)
	}
	if err := rememberOlderSignIns(db, time.Now()); err != nil {
		return fmt.Errorf("remember where the owner signed in before: %w", err)
	}
	return nil
}

func (t TwoStep) Status() (TwoStepStatus, error) {
	var status TwoStepStatus
	var since string
	err := t.DB.QueryRow(`SELECT turned_on_at, (SELECT COUNT(*) FROM recovery_codes WHERE used_at IS NULL)
		FROM two_step WHERE owner_id IN (SELECT id FROM owners)`).Scan(&since, &status.RecoveryLeft)
	if errors.Is(err, sql.ErrNoRows) {
		return TwoStepStatus{}, nil
	}
	if err != nil {
		return TwoStepStatus{}, err
	}
	status.On = true
	status.Since, err = time.Parse(time.RFC3339Nano, since)
	return status, err
}

// ByOwner says who changes the second step, for the audit log. How is "console" or "command".
type ByOwner struct {
	Actor, RequestID, ClientIP, How string
}

// TurnOn keeps the key of the app when code proves that the app has it, and returns the
// recovery codes. They are shown once: only their hashes are kept.
func (t TwoStep) TurnOn(owner Owner, secret []byte, code string, by ByOwner, now time.Time) ([]string, error) {
	step, ok := matchTOTP(secret, plainCode(code), 0, now)
	if !ok {
		return nil, ErrCodeWrong
	}
	codes, err := newRecoveryCodes()
	if err != nil {
		return nil, err
	}
	// Everything after this waits for its turn, so that two requests at once do not make two
	// key files and keep a key that only the first one opens.
	tx, err := t.DB.Begin()
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	// A row of an owner who is gone counts for nobody.
	if _, err := tx.Exec(`DELETE FROM two_step WHERE owner_id <> ?`, owner.ID); err != nil {
		return nil, err
	}
	var on bool
	if err := tx.QueryRow(`SELECT EXISTS (SELECT 1 FROM two_step)`).Scan(&on); err != nil {
		return nil, err
	}
	if on {
		return nil, ErrTwoStepOn
	}
	key, err := t.key()
	if err != nil {
		if key, err = t.newKey(); err != nil {
			return nil, err
		}
	}
	sealed, err := secrets.Encrypt(key, []byte(TOTPText(secret)))
	if err != nil {
		return nil, err
	}
	if _, err := tx.Exec(`INSERT INTO two_step (id, owner_id, secret, turned_on_at, last_step) VALUES (1, ?, ?, ?, ?)`,
		owner.ID, sealed, now.UTC().Format(time.RFC3339Nano), step); err != nil {
		return nil, err
	}
	if err := storeRecoveryCodes(tx, codes); err != nil {
		return nil, err
	}
	if err := by.record(tx, "owner.two_step.on", owner.Username); err != nil {
		return nil, err
	}
	return codes, tx.Commit()
}

// TurnOff ends the second step. The caller has checked who asks for it.
func (t TwoStep) TurnOff(by ByOwner) (bool, error) {
	tx, err := t.DB.Begin()
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback() }()
	was, err := forgetTwoStep(tx)
	if err != nil || !was {
		return false, err
	}
	if err := by.record(tx, "owner.two_step.off", by.Actor); err != nil {
		return false, err
	}
	return true, tx.Commit()
}

func forgetTwoStep(tx *sql.Tx) (was bool, err error) {
	result, err := tx.Exec(`DELETE FROM two_step`)
	if err != nil {
		return false, err
	}
	gone, err := result.RowsAffected()
	if err != nil {
		return false, err
	}
	_, err = tx.Exec(`DELETE FROM recovery_codes`)
	return gone > 0, err
}

// NewRecoveryCodes makes ten new ones. Those of before open nothing any more.
func (t TwoStep) NewRecoveryCodes(by ByOwner) ([]string, error) {
	codes, err := newRecoveryCodes()
	if err != nil {
		return nil, err
	}
	tx, err := t.DB.Begin()
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	var on bool
	if err := tx.QueryRow(`SELECT EXISTS (SELECT 1 FROM two_step)`).Scan(&on); err != nil {
		return nil, err
	}
	if !on {
		return nil, ErrTwoStepOff
	}
	if err := storeRecoveryCodes(tx, codes); err != nil {
		return nil, err
	}
	if err := by.record(tx, "owner.recovery_codes.new", by.Actor); err != nil {
		return nil, err
	}
	return codes, tx.Commit()
}

// Use checks a code, from the app or a recovery code, and uses it up: each opens once.
// known says that it comes from where the owner signed in before. Everywhere else a guess
// has to wait after too many wrong codes, whatever address it comes from, with a
// RateLimitError. recovery says that it was a recovery code.
func (t TwoStep) Use(code string, known bool, now time.Time) (recovery bool, err error) {
	code = plainCode(code)
	key, keyErr := t.key()
	at := now.UTC().Format(time.RFC3339Nano)
	// As clockSetBack does for the attempts of an address.
	if _, err := t.DB.Exec(`UPDATE two_step SET wrong_at = ? WHERE wrong_at > ?`, at, at); err != nil {
		return false, err
	}
	tx, err := t.DB.Begin()
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback() }()
	// Counted before anybody looks at it, so that two guesses at once are two.
	if _, err := tx.Exec(`UPDATE two_step SET wrong = wrong + 1`); err != nil {
		return false, err
	}
	var sealed, wrongAt string
	var used int64
	var wrong int
	err = tx.QueryRow(`SELECT secret, last_step, wrong - 1, wrong_at FROM two_step WHERE owner_id IN (SELECT id FROM owners)`).Scan(&sealed, &used, &wrong, &wrongAt)
	if errors.Is(err, sql.ErrNoRows) {
		return false, ErrTwoStepOff
	}
	if err != nil {
		return false, err
	}
	if left := codePause(wrong, wrongAt, now); left > 0 && !known {
		return false, RateLimitError{Remaining: left}
	}
	if !looksLikeTOTP(code) {
		result, err := tx.Exec(`UPDATE recovery_codes SET used_at = ? WHERE hash = ? AND used_at IS NULL`, at, recoveryHash(code))
		if err != nil {
			return false, err
		}
		if fits, err := result.RowsAffected(); err != nil {
			return false, err
		} else if fits == 1 {
			return true, t.right(tx, used)
		}
		return true, t.wrong(tx, at)
	}
	if keyErr != nil {
		return false, keyErr
	}
	text, err := secrets.Decrypt(key, sealed)
	if err != nil {
		return false, ErrTwoStepKey
	}
	secret, err := totpText.DecodeString(string(text))
	if err != nil {
		return false, ErrTwoStepKey
	}
	if step, ok := matchTOTP(secret, code, used, now); ok {
		return false, t.right(tx, step)
	}
	return false, t.wrong(tx, at)
}

func (t TwoStep) right(tx *sql.Tx, step int64) error {
	if _, err := tx.Exec(`UPDATE two_step SET last_step = ?, wrong = 0, wrong_at = ''`, step); err != nil {
		return err
	}
	return tx.Commit()
}

func (t TwoStep) wrong(tx *sql.Tx, at string) error {
	if _, err := tx.Exec(`UPDATE two_step SET wrong_at = ?`, at); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	return ErrCodeWrong
}

// codePause is how long nobody at a new address may try a code: a second after the tenth
// wrong one, twice as long after each more, and a quarter of an hour at most.
func codePause(wrong int, wrongAt string, now time.Time) time.Duration {
	if wrong < freeWrongCodes {
		return 0
	}
	last, err := time.Parse(time.RFC3339Nano, wrongAt)
	if err != nil {
		return 0
	}
	pause := maxCodePause
	if more := wrong - freeWrongCodes; more < 10 {
		pause = min(pause, time.Second<<more)
	}
	return last.Add(pause).Sub(now)
}

// key reads what encrypts the key of the app.
func (t TwoStep) key() (string, error) {
	raw, err := securefile.ReadRegular(t.KeyFile, func(mode fs.FileMode) error {
		if runtime.GOOS != "windows" && mode.Perm()&0o077 != 0 {
			return errors.New("the file is open to others")
		}
		return nil
	})
	if err != nil {
		return "", ErrTwoStepKey
	}
	key := strings.TrimSpace(string(raw))
	if decoded, err := base64.URLEncoding.DecodeString(key); err != nil || len(decoded) != twoStepKeyBytes {
		return "", ErrTwoStepKey
	}
	return key, nil
}

// newKey makes it. Nothing is encrypted with the one of before while the second step is off.
func (t TwoStep) newKey() (string, error) {
	raw := make([]byte, twoStepKeyBytes)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	key := base64.URLEncoding.EncodeToString(raw)
	dir := filepath.Dir(t.KeyFile)
	if err := securefile.EnsureRealDir(dir, 0o700); err != nil {
		return "", fmt.Errorf("the folder for the key of the second step: %w", err)
	}
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(t.KeyFile)+".*") // created with mode 0600
	if err != nil {
		return "", fmt.Errorf("the key file of the second step: %w", err)
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.WriteString(key + "\n")
	if err := errors.Join(err, tmp.Sync(), tmp.Close()); err != nil {
		return "", fmt.Errorf("the key file of the second step: %w", err)
	}
	if err := os.Rename(tmp.Name(), t.KeyFile); err != nil {
		return "", fmt.Errorf("the key file of the second step: %w", err)
	}
	return key, nil
}

func newRecoveryCodes() ([]string, error) {
	codes := make([]string, RecoveryCodes)
	for i := range codes {
		raw := make([]byte, recoveryCodeBytes)
		if _, err := rand.Read(raw); err != nil {
			return nil, err
		}
		text := recoveryText.EncodeToString(raw)
		codes[i] = text[:4] + "-" + text[4:8] + "-" + text[8:12] + "-" + text[12:]
	}
	return codes, nil
}

func storeRecoveryCodes(tx *sql.Tx, codes []string) error {
	if _, err := tx.Exec(`DELETE FROM recovery_codes`); err != nil {
		return err
	}
	for _, code := range codes {
		if _, err := tx.Exec(`INSERT INTO recovery_codes (hash) VALUES (?)`, recoveryHash(plainCode(code))); err != nil {
			return err
		}
	}
	return nil
}

func recoveryHash(plain string) []byte {
	sum := sha256.Sum256([]byte("redgres-recovery-code-v1:" + plain))
	return sum[:]
}

func (by ByOwner) record(tx *sql.Tx, action, target string) error {
	requestID := by.RequestID
	if requestID == "" {
		var err error
		if requestID, err = ownerAuditRequestID(); err != nil {
			return err
		}
	}
	return audit.RecordTx(tx, by.Actor, action, target, "success", requestID, by.ClientIP, map[string]any{"how": by.How})
}
