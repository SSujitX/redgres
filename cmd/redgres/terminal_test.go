package main

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/SSujitX/redgres/internal/auth"
	"github.com/SSujitX/redgres/internal/database"
	"github.com/SSujitX/redgres/internal/hostterm"
	"github.com/SSujitX/redgres/migrations"
)

const consolePassword = "the password of the console"

func consoleHash(t *testing.T) string {
	t.Helper()
	hash, err := auth.Hash(consolePassword)
	if err != nil {
		t.Fatal(err)
	}
	return hash
}

// testTerminal is the command on a server whose owner has consolePassword, and
// where typed is entered.
func testTerminal(t *testing.T, typed string) (terminalCommand, *bytes.Buffer) {
	t.Helper()
	dir := t.TempDir()
	hash := consoleHash(t)
	out := &bytes.Buffer{}
	return terminalCommand{
		passwords: hostterm.Passwords{Dir: filepath.Join(dir, "terminal")},
		client:    hostterm.Client{Path: filepath.Join(dir, "none.sock")},
		database:  filepath.Join(dir, "redgres.db"),
		ownerHash: func(context.Context) (string, error) { return hash, nil },
		password:  func() (string, error) { return typed, nil },
		stop:      func(context.Context) (bool, error) { return false, nil },
		out:       out,
	}, out
}

func mustBeOff(t *testing.T, command terminalCommand) {
	t.Helper()
	if _, err := command.passwords.On(); !errors.Is(err, hostterm.ErrOff) {
		t.Fatalf("the terminal is on: %v", err)
	}
}

func TestTerminalOnTakesThePasswordOfTheConsole(t *testing.T) {
	t.Parallel()
	command, out := testTerminal(t, consolePassword)
	// It works without the helper too, and says so.
	err := command.on(context.Background())
	if err == nil || !strings.Contains(err.Error(), "systemctl enable --now redgres-terminal.socket") {
		t.Fatalf("err = %v", err)
	}
	if err := command.passwords.Check(consolePassword, time.Now()); err != nil {
		t.Fatal(err)
	}
	hash, _ := command.ownerHash(context.Background())
	stored, err := os.ReadFile(filepath.Join(command.passwords.Dir, "password.json"))
	if err != nil || strings.Contains(string(stored), hash) {
		t.Fatalf("the hash of the console was taken over: %v", err)
	}
	if strings.Contains(out.String(), consolePassword) {
		t.Fatal("the password is printed")
	}
	if err := command.off(context.Background()); err != nil {
		t.Fatal(err)
	}
	mustBeOff(t, command)
	out.Reset()
	if err := command.status(context.Background()); err != nil || !strings.Contains(out.String(), "is off") {
		t.Fatalf("status = %q, %v", out, err)
	}
}

func TestTerminalOnRefusesAnyOtherPassword(t *testing.T) {
	t.Parallel()
	command, _ := testTerminal(t, "a password of its own")
	if err := command.on(context.Background()); err == nil || !strings.Contains(err.Error(), "Nothing was changed") {
		t.Fatalf("err = %v", err)
	}
	mustBeOff(t, command)

	// Nor does a wrong one touch a terminal that is on.
	if err := command.passwords.Set("the password of before", time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := command.on(context.Background()); err == nil {
		t.Fatal("a wrong password was taken")
	}
	if err := command.passwords.Check("the password of before", time.Now()); err != nil {
		t.Fatal(err)
	}
}

func TestTerminalOnNeedsAnOwner(t *testing.T) {
	t.Parallel()
	command, _ := testTerminal(t, consolePassword)
	command.ownerHash = func(context.Context) (string, error) { return "", errNoOwner }
	command.password = func() (string, error) { t.Fatal("asked for a password that does not exist"); return "", nil }
	err := command.on(context.Background())
	if err == nil || !strings.Contains(err.Error(), "create-owner --username admin --sqlite-path "+command.database) {
		t.Fatalf("err = %v", err)
	}
	mustBeOff(t, command)

	command.ownerHash = func(context.Context) (string, error) { return "", fs.ErrPermission }
	if err := command.on(context.Background()); !errors.Is(err, fs.ErrPermission) {
		t.Fatalf("err = %v", err)
	}
	mustBeOff(t, command)
}

// The command of an emergency must not say that a shell is gone while it is not.
func TestTerminalOffStopsAHelperThatDoesNotAnswer(t *testing.T) {
	t.Parallel()
	command, out := testTerminal(t, "")
	command.stop = func(context.Context) (bool, error) { return true, nil }
	if err := command.off(context.Background()); err != nil || !strings.Contains(out.String(), "The open shell was ended.") {
		t.Fatalf("off = %q, %v", out, err)
	}
	out.Reset()
	command.stop = func(context.Context) (bool, error) { return true, errors.New("refused") }
	err := command.off(context.Background())
	if err == nil || !strings.Contains(err.Error(), "systemctl stop redgres-terminal.service") || strings.Contains(out.String(), "is off") {
		t.Fatalf("off = %q, %v", out, err)
	}
}

func TestPasswordLine(t *testing.T) {
	t.Parallel()
	for in, want := range map[string]string{
		"secret\n": "secret", "secret\r\n": "secret", "secret": "secret", " with spaces \nmore\n": " with spaces ", "\n": "", "": "",
	} {
		got, err := readPasswordLine(strings.NewReader(in))
		if got != want || (err == nil) != (want != "") {
			t.Fatalf("%q: %q, %v", in, got, err)
		}
	}
}

func TestWriteOwnerHash(t *testing.T) {
	path := filepath.Join(t.TempDir(), "redgres.db")
	out := &bytes.Buffer{}
	if err := writeOwnerHash(path, out); err != nil || out.String() != "\n" {
		t.Fatalf("without a database: %q, %v", out, err)
	}
	if _, err := os.Lstat(path); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("a database was made: %v", err)
	}
	db, err := database.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := database.Migrate(db, migrations.FS); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	if err := writeOwnerHash(path, out); err != nil || out.String() != "\n" {
		t.Fatalf("without an owner: %q, %v", out, err)
	}
	// The service has the database open while the command reads it.
	if _, err := auth.CreateOrReplaceOwner(db, "admin", consolePassword, false); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	if err := writeOwnerHash(path, out); err != nil {
		t.Fatal(err)
	}
	if err := auth.Verify(strings.TrimSpace(out.String()), consolePassword); err != nil {
		t.Fatal(err)
	}
}

func TestTerminalFollowsANewOwnerPassword(t *testing.T) {
	t.Parallel()
	const next = "the next password of the console"
	command, out := testTerminal(t, "")
	other := filepath.Join(t.TempDir(), "copy.db")
	for _, path := range []string{command.database, other} {
		if err := os.WriteFile(path, nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	follow := func(root bool, database string) error {
		out.Reset()
		return command.follow(context.Background(), root, database, next)
	}

	if err := follow(true, command.database); err != nil || out.Len() != 0 {
		t.Fatalf("off: %q, %v", out, err)
	}
	mustBeOff(t, command)

	if err := command.passwords.Set(consolePassword, time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := follow(true, other); err != nil || out.Len() != 0 {
		t.Fatalf("another database: %q, %v", out, err)
	}
	if err := follow(false, command.database); err != nil || out.Len() != 0 {
		t.Fatalf("not root, and no helper to ask: %q, %v", out, err)
	}
	if err := command.passwords.Check(consolePassword, time.Now()); err != nil {
		t.Fatalf("changed without a reason: %v", err)
	}
	if err := follow(true, command.database); err != nil || !strings.Contains(out.String(), "new password too") {
		t.Fatalf("on: %q, %v", out, err)
	}
	if err := command.passwords.Check(next, time.Now()); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(command.passwords.Dir, "password.json"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := follow(true, command.database); err == nil || !strings.Contains(err.Error(), turnTerminalOn) {
		t.Fatalf("damaged: %v", err)
	}
}
