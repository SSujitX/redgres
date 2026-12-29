package hostterm

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/SSujitX/redgres/internal/auth"
)

const goodPassword = "a long terminal password"

func newPasswords(t *testing.T) Passwords {
	t.Helper()
	p := Passwords{Dir: filepath.Join(t.TempDir(), "terminal")}
	if err := p.Set(goodPassword, time.Now()); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestPasswordOnAndOff(t *testing.T) {
	t.Parallel()
	p := Passwords{Dir: filepath.Join(t.TempDir(), "terminal")}
	now := time.Now()
	if _, err := p.On(); !errors.Is(err, ErrOff) {
		t.Fatalf("without a directory: %v", err)
	}
	if err := p.Check(goodPassword, now); !errors.Is(err, ErrOff) {
		t.Fatalf("without a password: %v", err)
	}
	if err := p.Remove(); err != nil {
		t.Fatalf("off when it is off: %v", err)
	}
	if err := p.Set("short", now); err == nil {
		t.Fatal("a short password was taken")
	}
	if err := p.Set(goodPassword, now); err != nil {
		t.Fatal(err)
	}
	if err := p.Check(goodPassword, now); err != nil {
		t.Fatal(err)
	}
	if err := p.Check("", now); !errors.Is(err, ErrPassword) {
		t.Fatalf("empty password: %v", err)
	}
	if err := p.Check(goodPassword+string(make([]byte, auth.MaxPasswordBytes)), now); !errors.Is(err, ErrPassword) {
		t.Fatalf("endless password: %v", err)
	}
	if err := p.Remove(); err != nil {
		t.Fatal(err)
	}
	if err := p.Check(goodPassword, now); !errors.Is(err, ErrOff) {
		t.Fatalf("after off: %v", err)
	}
}

func TestWrongPasswordsLock(t *testing.T) {
	t.Parallel()
	p := newPasswords(t)
	now := time.Now()
	// The answer to a wrong password says how long the lock lasts that it began.
	wrong := func(want time.Duration) {
		t.Helper()
		var wrong PasswordError
		if err := p.Check("wrong password", now); !errors.Is(err, ErrPassword) || !errors.As(err, &wrong) || wrong.Wait != want {
			t.Fatalf("err = %v, wait %v, want %v", err, wrong.Wait, want)
		}
	}
	for range freeAttempts - 1 {
		wrong(0)
	}
	wrong(time.Minute)
	for _, want := range []time.Duration{1, 2, 4, 8, 15, 15, 15} {
		want *= time.Minute
		// The right password does not help while it is locked, and a new
		// process knows of it as well.
		var locked LockedError
		if err := (Passwords{Dir: p.Dir}).Check(goodPassword, now); !errors.As(err, &locked) || locked.Wait != want {
			t.Fatalf("err = %v, wait %v, want %v", err, locked.Wait, want)
		}
		now = now.Add(want)
		if wait, err := p.Wait(now); err != nil || wait != 0 {
			t.Fatalf("wait = %v, %v after the lock", wait, err)
		}
		wrong(min(2*want, longestWait))
	}
	// A clock that goes back a year does not lock the terminal for a year.
	now = now.AddDate(-1, 0, 0)
	if wait, _ := p.Wait(now); wait <= 0 || wait > longestWait {
		t.Fatalf("wait = %v after the clock went back", wait)
	}
	now = now.Add(longestWait)
	if err := p.Check(goodPassword, now); err != nil {
		t.Fatal(err)
	}
	if err := p.Check("wrong password", now); !errors.Is(err, ErrPassword) {
		t.Fatal(err)
	}
	if wait, _ := p.Wait(now); wait != 0 {
		t.Fatalf("one wrong password after a good one locks for %v", wait)
	}
}

func TestDamagedPasswordFileFailsClosed(t *testing.T) {
	t.Parallel()
	for name, content := range map[string]string{
		"not JSON": "x", "empty hash": `{"hash":""}`, "no hash": `{}`, "not a hash": `{"hash":"a long terminal password"}`,
	} {
		p := newPasswords(t)
		if err := os.WriteFile(filepath.Join(p.Dir, passwordName), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := p.Check(goodPassword, time.Now()); err == nil || errors.Is(err, ErrOff) {
			t.Fatalf("%s: err = %v", name, err)
		}
	}
	p := newPasswords(t)
	if err := os.WriteFile(filepath.Join(p.Dir, attemptsName), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := p.Check(goodPassword, time.Now()); err == nil {
		t.Fatal("a damaged counter lets everybody in")
	}
}

func TestChangeNeedsTheCurrentPassword(t *testing.T) {
	t.Parallel()
	const next = "the next long password"
	p := newPasswords(t)
	now := time.Now()
	before, _ := p.On()
	for range freeAttempts - 1 {
		if err := p.Change("wrong password", next, now); !errors.Is(err, ErrPassword) {
			t.Fatal(err)
		}
	}
	// The opening and the change share one count.
	var wrong PasswordError
	if err := p.Check("wrong password", now); !errors.As(err, &wrong) || wrong.Wait != firstWait {
		t.Fatalf("err = %v, wait %v", err, wrong.Wait)
	}
	var locked LockedError
	if err := p.Change(goodPassword, next, now); !errors.As(err, &locked) {
		t.Fatalf("while it is locked: %v", err)
	}
	if set, err := p.On(); err != nil || !set.Equal(before) {
		t.Fatalf("a refused change wrote something: %v, %v", set, err)
	}
	now = now.Add(firstWait)
	if err := p.Change(goodPassword, next, now); err != nil {
		t.Fatal(err)
	}
	if err := p.Check(goodPassword, now); !errors.Is(err, ErrPassword) {
		t.Fatalf("the old password: %v", err)
	}
	if err := p.Check(next, now); err != nil {
		t.Fatal(err)
	}
	if err := p.Remove(); err != nil {
		t.Fatal(err)
	}
	if err := p.Change(next, goodPassword, now); !errors.Is(err, ErrOff) {
		t.Fatalf("while it is off: %v", err)
	}
	if _, err := p.On(); !errors.Is(err, ErrOff) {
		t.Fatal("a change turned the terminal on")
	}
}
