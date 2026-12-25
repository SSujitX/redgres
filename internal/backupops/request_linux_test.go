package backupops

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/SSujitX/redgres/internal/backupwork"
)

func TestRootFollowsNothingTheConsolePutsInPlaceOfARequest(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("needs root")
	}
	const uid = 12345
	console := &account{uid: uid, gid: uid}
	dir := t.TempDir()
	path, secret := filepath.Join(dir, "backup.request"), filepath.Join(dir, "secret")
	body := `{"id":"` + randomID() + `","at":"2026-12-25T10:00:00Z"}`
	if err := os.WriteFile(secret, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	own := func() error {
		return errors.Join(os.WriteFile(path, []byte(body), 0o600), os.Chown(path, uid, uid))
	}
	for what, make := range map[string]func() error{
		"a link":                   func() error { return os.Symlink(secret, path) },
		"a second name":            func() error { return os.Link(secret, path) },
		"a pipe":                   func() error { return syscall.Mkfifo(path, 0o600) },
		"a folder":                 func() error { return os.Mkdir(path, 0o700) },
		"a file of somebody else":  func() error { return errors.Join(own(), os.Chown(path, uid+1, uid+1)) },
		"a full folder in its way": func() error { return os.MkdirAll(filepath.Join(path, "x"), 0o700) },
	} {
		if err := make(); err != nil {
			t.Fatal(err)
		}
		if err := takeRequest(path, console, &backupwork.BackupRequest{}); err == nil || errors.Is(err, errStuck) {
			t.Errorf("%s = %v", what, err)
		}
		if _, err := os.Lstat(path); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("%s stays: %v", what, err)
		}
	}
	if raw, err := os.ReadFile(secret); err != nil || string(raw) != body {
		t.Errorf("the file behind the link = %q, %v", raw, err)
	}
	if err := own(); err != nil {
		t.Fatal(err)
	}
	if err := takeRequest(path, console, &backupwork.BackupRequest{}); err != nil {
		t.Errorf("the request of the console = %v", err)
	}
}

func TestAStuckRequestDoesNotStartTheJobWithoutABreak(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("needs root")
	}
	j, _ := testJob(t, &fakeSource{onCapture: func() { t.Error("a backup was made") }})
	j.requestFile, j.stuckWait = "/proc/version", 300*time.Millisecond // nobody can remove this one
	started := time.Now()
	if err := j.run(t.Context()); err != nil || time.Since(started) < j.stuckWait {
		t.Fatalf("run ended after %s: %v", time.Since(started), err)
	}
}
