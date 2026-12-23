package main

import (
	"bytes"
	"context"
	"errors"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/SSujitX/redgres/internal/auth"
	"github.com/SSujitX/redgres/internal/hostterm"
)

func newTerminalCommand(t *testing.T, first, second string) (terminalCommand, *bytes.Buffer) {
	t.Helper()
	dir := t.TempDir()
	out := &bytes.Buffer{}
	return terminalCommand{
		passwords: hostterm.Passwords{Dir: filepath.Join(dir, "terminal")},
		client:    hostterm.Client{Path: filepath.Join(dir, "none.sock")},
		readPair:  func() (string, string, error) { return first, second, nil },
		stop:      func(context.Context) (bool, error) { return false, nil },
		out:       out,
	}, out
}

func TestTerminalOnStoresThePasswordEvenWithoutTheHelper(t *testing.T) {
	t.Parallel()
	const password = "a long terminal password"
	command, out := newTerminalCommand(t, password, password)
	err := command.on(context.Background())
	if err == nil || !strings.Contains(err.Error(), "systemctl enable --now redgres-terminal.socket") {
		t.Fatalf("err = %v", err)
	}
	if err := command.passwords.Check(password, time.Now()); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out.String(), password) {
		t.Fatal("a password that was typed is printed")
	}
	if err := command.off(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := command.passwords.On(); !errors.Is(err, hostterm.ErrOff) {
		t.Fatalf("err = %v", err)
	}
	out.Reset()
	if err := command.status(context.Background()); err != nil || !strings.Contains(out.String(), "is off") {
		t.Fatalf("status = %q, %v", out, err)
	}
}

// The command of an emergency must not say that a shell is gone while it is not.
func TestTerminalOffStopsAHelperThatDoesNotAnswer(t *testing.T) {
	t.Parallel()
	command, out := newTerminalCommand(t, "", "")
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

func TestTerminalOnMakesAPassword(t *testing.T) {
	t.Parallel()
	command, out := newTerminalCommand(t, "", "")
	_ = command.on(context.Background())
	found := regexp.MustCompile(`Terminal password: (\S+)`).FindStringSubmatch(out.String())
	if found == nil {
		t.Fatalf("no password in %q", out)
	}
	if err := command.passwords.Check(found[1], time.Now()); err != nil {
		t.Fatal(err)
	}
}

func TestTerminalOnRefusesABadPassword(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		first, second string
		want          error
	}{
		"too short":   {"short", "short", auth.ErrWeakPassword},
		"not twice":   {"a long terminal password", "another long password", auth.ErrPasswordConfirm},
		"only spaces": {strings.Repeat(" ", 20), strings.Repeat(" ", 20), auth.ErrWeakPassword},
	} {
		command, _ := newTerminalCommand(t, test.first, test.second)
		if err := command.on(context.Background()); !errors.Is(err, test.want) {
			t.Fatalf("%s: err = %v", name, err)
		}
		if _, err := command.passwords.On(); !errors.Is(err, hostterm.ErrOff) {
			t.Fatalf("%s: the terminal is on: %v", name, err)
		}
	}
}
