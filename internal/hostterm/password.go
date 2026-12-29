package hostterm

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/SSujitX/redgres/internal/auth"
	"github.com/SSujitX/redgres/internal/securefile"
)

// DefaultDir holds a hash of the owner password that belongs to the terminal
// alone. Only root can open it, which is the point: the web process can rewrite
// the hash in its own database, and must not get a root shell by that.
const DefaultDir = "/var/lib/redgres-terminal"

const (
	passwordName = "password.json"
	attemptsName = "attempts.json"

	// freeAttempts wrong passwords in a row cost nothing. Each further one
	// doubles the wait.
	freeAttempts = 5
	firstWait    = time.Minute
	longestWait  = 15 * time.Minute
)

var (
	ErrOff      = errors.New("the terminal is off")
	ErrPassword = errors.New("the password is not the one the terminal knows")
)

// PasswordError is ErrPassword together with the lock this attempt began. Wait
// is zero while attempts are left.
type PasswordError struct{ Wait time.Duration }

func (e PasswordError) Error() string        { return ErrPassword.Error() }
func (e PasswordError) Is(target error) bool { return target == ErrPassword }

// LockedError says how long wrong passwords keep the terminal closed.
type LockedError struct{ Wait time.Duration }

func (e LockedError) Error() string { return "too many wrong passwords for the terminal" }

// Passwords keeps the hash the terminal checks and the wrong attempts.
// Its methods are not safe for use at the same time; the helper serializes them.
type Passwords struct{ Dir string }

type storedPassword struct {
	Hash  string    `json:"hash"`
	SetAt time.Time `json:"set_at"`
}

type storedAttempts struct {
	Failures int       `json:"failures"`
	Last     time.Time `json:"last"`
}

// Set replaces the password and forgets earlier wrong attempts.
func (p Passwords) Set(password string, now time.Time) error {
	if err := auth.ValidatePassword(password, ""); err != nil {
		return err
	}
	hash, err := auth.Hash(password)
	if err != nil {
		return err
	}
	if err := p.ensureDir(); err != nil {
		return err
	}
	if err := p.write(passwordName, storedPassword{Hash: hash, SetAt: now.UTC()}); err != nil {
		return err
	}
	return p.write(attemptsName, storedAttempts{})
}

// Change replaces the password for a caller who knows the current one. A wrong one
// counts as it does at the opening, so this is no second way to guess.
func (p Passwords) Change(current, next string, now time.Time) error {
	if err := p.Check(current, now); err != nil {
		return err
	}
	return p.Set(next, now)
}

// Remove turns the terminal off. It is no error when it is off already.
func (p Passwords) Remove() error {
	for _, name := range []string{passwordName, attemptsName} {
		if err := os.Remove(filepath.Join(p.Dir, name)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	return nil
}

// On reports whether a password is set, and since when.
func (p Passwords) On() (time.Time, error) {
	stored, err := p.password()
	return stored.SetAt, err
}

// Wait is how long the terminal stays closed because of wrong passwords.
func (p Passwords) Wait(now time.Time) (time.Duration, error) {
	attempts, err := p.attempts(now)
	return attempts.wait(now), err
}

// Check counts the attempt before it looks at the password, so that stopping
// the helper in between gives no free guess.
func (p Passwords) Check(password string, now time.Time) error {
	stored, err := p.password()
	if err != nil {
		return err
	}
	attempts, err := p.attempts(now)
	if err != nil {
		return err
	}
	if wait := attempts.wait(now); wait > 0 {
		return LockedError{Wait: wait}
	}
	attempts.Failures++
	attempts.Last = now.UTC()
	if err := p.write(attemptsName, attempts); err != nil {
		return err
	}
	wrong := PasswordError{Wait: attempts.wait(now)}
	if len(password) > auth.MaxPasswordBytes {
		return wrong
	}
	if err := auth.Verify(stored.Hash, password); err != nil {
		if errors.Is(err, auth.ErrMismatchedHash) {
			return wrong
		}
		return err
	}
	return p.write(attemptsName, storedAttempts{})
}

// attempts reads the wrong ones. When the clock was set back after the last of them, that
// one counts as one of now, and is written down as such: with every look its wait would
// otherwise begin anew, until the clock gets there again.
func (p Passwords) attempts(now time.Time) (storedAttempts, error) {
	var attempts storedAttempts
	if err := p.read(attemptsName, &attempts); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return attempts, err
	}
	if attempts.Last.After(now) {
		attempts.Last = now.UTC()
		return attempts, p.write(attemptsName, attempts)
	}
	return attempts, nil
}

func (a storedAttempts) wait(now time.Time) time.Duration {
	over := a.Failures - freeAttempts
	if over < 0 {
		return 0
	}
	lock := longestWait
	if over < 4 {
		lock = min(firstWait<<over, longestWait)
	}
	return max(0, lock-now.Sub(a.Last))
}

func (p Passwords) password() (storedPassword, error) {
	var stored storedPassword
	err := p.read(passwordName, &stored)
	if errors.Is(err, fs.ErrNotExist) {
		return stored, ErrOff
	}
	if err == nil && stored.Hash == "" {
		err = errors.New("the stored hash of the terminal is empty")
	}
	return stored, err
}

func (p Passwords) ensureDir() error {
	if err := securefile.EnsureRealDir(p.Dir, 0o700); err != nil {
		return err
	}
	return os.Chmod(p.Dir, 0o700)
}

func (p Passwords) read(name string, dest any) error {
	content, err := securefile.ReadRegularInfo(filepath.Join(p.Dir, name), private)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(content, dest); err != nil {
		return fmt.Errorf("%s is damaged", name)
	}
	return nil
}

// write replaces the file as a whole and waits until it is on the disk: a
// counter that a power cut can take back would not limit anything.
func (p Passwords) write(name string, value any) error {
	content, err := json.Marshal(value)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(p.Dir, "."+name+".*") // created with mode 0600
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.Write(append(content, '\n'))
	err = errors.Join(err, tmp.Sync(), tmp.Close())
	if err != nil {
		return err
	}
	return os.Rename(tmp.Name(), filepath.Join(p.Dir, name))
}
