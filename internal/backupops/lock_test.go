package backupops

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestOnlyOneJobHoldsTheLock(t *testing.T) {
	requireLinux(t)
	dir := filepath.Join(t.TempDir(), "redgres-backup", "private")
	ctx := context.Background()
	release, err := lockAs(ctx, dir, "restore", 0)
	if err != nil {
		t.Fatal(err)
	}
	var busy *busyError
	started := time.Now()
	if _, err := lockAs(ctx, dir, "backup", time.Second); !errors.As(err, &busy) || !busy.by("restore") || busy.by("backup") {
		t.Fatalf("second lock = %v", err)
	}
	if took := time.Since(started); took < time.Second || took > 5*time.Second {
		t.Errorf("it waited %s for a second", took)
	}
	if !strings.HasPrefix(busy.Error(), "another job for backups is running: restore (process ") {
		t.Errorf("message = %q", busy)
	}
	stopped, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := lockAs(stopped, dir, "backup", time.Hour); !errors.Is(err, context.Canceled) {
		t.Errorf("a stopped wait = %v", err)
	}
	held := release
	go func() {
		time.Sleep(700 * time.Millisecond)
		held()
	}()
	release, err = lockAs(ctx, dir, "backup", time.Minute)
	if err != nil {
		t.Fatalf("lock after the release: %v", err)
	}
	release()
	if raw, err := os.ReadFile(filepath.Join(dir, "lock")); err != nil || len(raw) != 0 {
		t.Errorf("a free lock names a holder: %q, %v", raw, err)
	}
}

func TestAJobRemovesTheHalfRecordsOfKilledOnes(t *testing.T) {
	requireLinux(t)
	base := filepath.Join(t.TempDir(), "redgres-backup")
	private := filepath.Join(base, "private")
	outside := filepath.Join(t.TempDir(), "outside")
	if err := errors.Join(os.MkdirAll(private, 0o700), os.Chmod(base, 0o755), os.WriteFile(outside, []byte("x"), 0o600)); err != nil {
		t.Fatal(err)
	}
	old, young, link := ".tmp-"+randomID(), ".tmp-"+randomID(), ".tmp-"+randomID()
	long := time.Now().Add(-2 * tempLife)
	for _, dir := range []string{base, private} {
		for name, at := range map[string]time.Time{old: long, young: time.Now().Add(-tempLife / 2), "journal.json": long, ".tmp-of-somebody": long} {
			path := filepath.Join(dir, name)
			if err := errors.Join(os.WriteFile(path, []byte("{"), 0o600), os.Chtimes(path, at, at)); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.Symlink(outside, filepath.Join(dir, link)); err != nil {
			t.Fatal(err)
		}
	}
	release, err := lockAs(context.Background(), private, "backup", 0)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	for _, dir := range []string{base, private} {
		if _, err := os.Lstat(filepath.Join(dir, old)); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("the old one is still in %s: %v", dir, err)
		}
		for _, name := range []string{young, link, "journal.json", ".tmp-of-somebody"} {
			if _, err := os.Lstat(filepath.Join(dir, name)); err != nil {
				t.Errorf("%s is gone: %v", name, err)
			}
		}
	}
	if _, err := os.Stat(outside); err != nil {
		t.Error(err)
	}
}

func TestTheFolderOfTheLockBelongsToRootAlone(t *testing.T) {
	requireLinux(t)
	base := filepath.Join(t.TempDir(), "redgres-backup")
	dir := filepath.Join(base, "private")
	release, err := lockJobs(context.Background(), dir, 0)
	if err != nil {
		t.Fatal(err)
	}
	release()
	for path, mode := range map[string]fs.FileMode{base: 0o755, dir: 0o700, filepath.Join(dir, "lock"): 0o600} {
		if info, err := os.Stat(path); err != nil || info.Mode().Perm() != mode {
			t.Errorf("%s = %v, %v, want %v", path, info.Mode(), err, mode)
		}
	}
	if err := os.Chmod(dir, 0o777); err != nil {
		t.Fatal(err)
	}
	if _, err := lockJobs(context.Background(), dir, 0); err == nil {
		t.Error("a folder that everybody can write was accepted")
	}
	outside := t.TempDir()
	if err := errors.Join(os.RemoveAll(dir), os.Symlink(outside, dir)); err != nil {
		t.Fatal(err)
	}
	if _, err := lockJobs(context.Background(), dir, 0); err == nil {
		t.Error("a link was accepted as the folder")
	}
	if left, _ := os.ReadDir(outside); len(left) != 0 {
		t.Errorf("the link was followed: %v", left)
	}
}

func TestTheConsoleCannotHoldTheLockOfTheCatalog(t *testing.T) {
	requireLinux(t)
	if os.Geteuid() != 0 {
		t.Skip("needs root")
	}
	r := testRunner(t, &fakeSource{})
	r.owner = &account{uid: 12345, gid: 12345}
	mustRun(t, r)
	path := filepath.Join(r.catalogDir, lockName)
	if err := errors.Join(os.Remove(path), os.Symlink("/etc/shadow", path)); err != nil {
		t.Fatal(err)
	}
	mustRun(t, r)
	if err := errors.Join(os.Remove(path), os.WriteFile(path, nil, 0o600), os.Chown(path, 12345, 12345)); err != nil {
		t.Fatal(err)
	}
	held, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()
	if err := lockFile(held); err != nil {
		t.Fatal(err)
	}
	mustRun(t, r)
	if info, err := os.Lstat(path); err != nil || ownerOf(info) != 0 || !info.Mode().IsRegular() {
		t.Fatalf("lock = %v, %v", info, err)
	}
}
