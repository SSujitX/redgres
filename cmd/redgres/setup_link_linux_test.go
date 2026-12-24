package main

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/SSujitX/redgres/internal/auth"
)

// newState is what an installation without an owner has.
func newState(t *testing.T) (path string, uid int) {
	t.Helper()
	path, uid, _ = serviceState(t)
	for _, suffix := range []string{"", "-wal", "-shm"} {
		if err := os.Remove(path + suffix); err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
	}
	return path, uid
}

func TestSetupLinkGoesIntoThePipeOnce(t *testing.T) {
	fifo := filepath.Join(t.TempDir(), "link.fifo")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Fatal(err)
	}
	before := openOwnerTTY
	openOwnerTTY = func() (*os.File, error) { t.Error("the terminal was opened"); return nil, os.ErrNotExist }
	t.Cleanup(func() { openOwnerTTY = before })
	got := make(chan string, 1)
	go func() {
		f, err := os.Open(fifo)
		if err != nil {
			got <- err.Error()
			return
		}
		defer f.Close()
		text, _ := io.ReadAll(f)
		got <- string(text)
	}()
	path := filepath.Join(t.TempDir(), "redgres.db")
	if err := setupLink([]string{"--sqlite-path", path, "--base-url", "http://203.0.113.10:8989", "--link-fifo", fifo}); err != nil {
		t.Fatal(err)
	}
	line := <-got
	if !strings.HasPrefix(line, "http://203.0.113.10:8989/setup#") || strings.Count(line, "\n") != 1 || !strings.HasSuffix(line, "\n") {
		t.Fatalf("pipe %q", line)
	}
	if err := auth.CheckSetupLink(openState(t, path), shownToken(t, line), time.Now()); err != nil {
		t.Fatal(err)
	}
	link := fifo + ".link"
	if err := os.Symlink(fifo, link); err != nil {
		t.Fatal(err)
	}
	if err := setupLink([]string{"--sqlite-path", path, "--base-url", "http://203.0.113.10:8989", "--link-fifo", link}); err == nil || !strings.Contains(err.Error(), "symlink") {
		t.Fatalf("a link to the pipe: %v", err)
	}
}

func TestSetupLinkAsRootWritesAsTheService(t *testing.T) {
	path, uid := newState(t)
	shown := terminalFile(t)
	settingsFile(t, "REDGRES_BASE_URL=http://203.0.113.10:8989", "REDGRES_BOOTSTRAP_ADDRESS=0.0.0.0:8989", "REDGRES_BOOTSTRAP_ALLOW_FROM=198.51.100.4")
	t.Setenv("REDGRES_SQLITE_PATH", path)
	if err := setupLink(nil); err != nil {
		t.Fatal(err)
	}
	nothingOfRoot(t, path, uid)
	db := openState(t, path)
	if err := auth.CheckSetupLink(db, shownToken(t, shown()), time.Now()); err != nil {
		t.Fatal(err)
	}
	// Beside the running service, and then with an owner.
	if err := setupLink(nil); err != nil {
		t.Fatal(err)
	}
	if err := setOwner(t, "-sqlite-path", path); err != nil {
		t.Fatal(err)
	}
	if err := setupLink(nil); err == nil || !strings.Contains(err.Error(), "there is an account already") {
		t.Fatalf("err = %v", err)
	}
	nothingOfRoot(t, path, uid)
}

func TestSetupLinkAsRootFollowsNoLinkOfTheService(t *testing.T) {
	for _, suffix := range []string{"", "-journal", "-wal", "-shm"} {
		t.Run("redgres.db"+suffix, func(t *testing.T) {
			path, uid := newState(t)
			victim := rootDatabase(t)
			before := readFile(t, victim)
			if err := os.Symlink(victim, path+suffix); err != nil {
				t.Fatal(err)
			}
			if err := storeSetupLink(context.Background(), path, auth.HashToken("x")); err == nil || !strings.Contains(err.Error(), "the link was not stored") {
				t.Fatalf("err = %v", err)
			}
			untouched(t, victim, before)
			nothingOfRoot(t, path, uid, path+suffix)
		})
	}
}

// The process that stores the hash belongs to the service, whose other programs can
// look into it. It must not find the token there, and neither can `ps`.
func TestTheServiceNeverGetsTheTokenOfASetupLink(t *testing.T) {
	path, _ := newState(t)
	shown := terminalFile(t)
	if err := setupLink([]string{"--sqlite-path", path, "--base-url", "http://203.0.113.10:8989"}); err != nil {
		t.Fatal(err)
	}
	token := shownToken(t, shown())
	for _, suffix := range []string{"", "-wal"} {
		if raw, err := os.ReadFile(path + suffix); err == nil && strings.Contains(string(raw), token) {
			t.Fatalf("redgres.db%s holds the token", suffix)
		}
	}
	for _, input := range []string{"", token, "zz", strings.Repeat("ab", 31)} {
		if _, err := runAsService(context.Background(), strings.NewReader(input), "setup-link", storeSetupLinkCommand, path); err == nil {
			t.Errorf("%d characters were taken for a hash", len(input))
		}
	}
}
