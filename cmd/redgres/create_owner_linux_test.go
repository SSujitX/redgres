package main

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/SSujitX/redgres/internal/auth"
	"github.com/SSujitX/redgres/internal/database"
	"github.com/SSujitX/redgres/migrations"
)

const newOwnerPassword = "a password from create-owner"

func setOwner(t *testing.T, args ...string) error {
	t.Helper()
	before := terminalFollows
	terminalFollows = func(string, string) error { return nil }
	readPasswordPair = func() (string, string, error) { return newOwnerPassword, newOwnerPassword, nil }
	defer func() { terminalFollows, readPasswordPair = before, defaultReadPasswordPair }()
	return createOwner(append([]string{"-username", "admin"}, args...))
}

func newOwnerHash(t *testing.T) string {
	t.Helper()
	hash, err := auth.HashOwnerPassword("admin", newOwnerPassword)
	if err != nil {
		t.Fatal(err)
	}
	return hash
}

func TestCreateOwnerAsRootWritesAsTheService(t *testing.T) {
	path, uid, gid := serviceState(t)
	// A fresh installation has the folder and no database.
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := setOwner(t, "-sqlite-path", path); err != nil {
		t.Fatal(err)
	}
	info, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	if stat := info.Sys().(*syscall.Stat_t); info.Mode() != 0o600 || int(stat.Uid) != uid || int(stat.Gid) != gid {
		t.Fatalf("the database is %v of %d:%d", info.Mode(), stat.Uid, stat.Gid)
	}
	nothingOfRoot(t, path, uid)
	if err := setOwner(t, "-sqlite-path", path); !errors.Is(err, auth.ErrOwnerExists) || !strings.HasPrefix(err.Error(), auth.ErrOwnerExists.Error()+" and was not changed") {
		t.Fatalf("a second owner: %v", err)
	}

	// As it is while the service runs.
	db, err := database.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	owner, err := auth.GetOwner(db)
	if err != nil {
		t.Fatal(err)
	}
	if err := auth.Verify(owner.PasswordHash, newOwnerPassword); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	if _, err := auth.CreateSession(db, owner.ID, time.Hour, 24*time.Hour, now); err != nil {
		t.Fatal(err)
	}
	if err := setOwner(t, "-replace", "-sqlite-path", path); err != nil {
		t.Fatal(err)
	}
	var sessions, events int
	if err := db.QueryRow(`SELECT (SELECT COUNT(*) FROM sessions), (SELECT COUNT(*) FROM audit_events WHERE action = 'owner.replace')`).Scan(&sessions, &events); err != nil {
		t.Fatal(err)
	}
	if sessions != 0 || events != 1 {
		t.Fatalf("sessions %d, events %d", sessions, events)
	}
	nothingOfRoot(t, path, uid)
}

// What the service can plant beside its database points at a file of root.
func TestCreateOwnerAsRootFollowsNoLinkOfTheService(t *testing.T) {
	for _, suffix := range []string{"", "-journal", "-wal", "-shm"} {
		t.Run("redgres.db"+suffix, func(t *testing.T) {
			path, uid, _ := serviceState(t)
			victim := rootDatabase(t)
			before := readFile(t, victim)
			_ = os.Remove(path + suffix)
			if err := os.Symlink(victim, path+suffix); err != nil {
				t.Fatal(err)
			}
			if _, _, err := storeOwner(context.Background(), path, "admin", newOwnerHash(t), true); err == nil {
				t.Fatal("the link was not refused")
			}
			untouched(t, victim, before)
			nothingOfRoot(t, path, uid, path+suffix)
		})
	}
}

// The service can also exchange the file after it was looked at.
func TestCreateOwnerAsRootWinsTheRaceForTheDatabase(t *testing.T) {
	path, _, _ := serviceState(t)
	victim := rootDatabase(t)
	before := readFile(t, victim)
	stop := exchange(t, path, victim)
	hash := newOwnerHash(t)
	for end := time.Now().Add(3 * time.Second); time.Now().Before(end); {
		_, _, _ = storeOwner(context.Background(), path, "admin", hash, true)
	}
	stop()
	untouched(t, victim, before)
}

func TestBackupByHandDoesNotOpenTheStateAsRoot(t *testing.T) {
	path, uid, _ := serviceState(t)
	err := captureSQLite([]string{"-sqlite-path", path, "-staging-root", t.TempDir()})
	if err == nil || !strings.Contains(err.Error(), "run this as that user") {
		t.Fatalf("err = %v", err)
	}
	nothingOfRoot(t, path, uid)
}

func TestCreateOwnerAsRootInAFolderOfRoot(t *testing.T) {
	serviceState(t)
	path := filepath.Join(t.TempDir(), "copy", "redgres.db")
	if err := setOwner(t, "-sqlite-path", path); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if owner := info.Sys().(*syscall.Stat_t).Uid; owner != 0 {
		t.Fatalf("the copy belongs to %d", owner)
	}
}

func TestServiceControls(t *testing.T) {
	_, uid, gid := serviceState(t)
	other := uid - 1
	for name, tt := range map[string]struct {
		uid, gid int
		mode     fs.FileMode
		below    string
		want     bool
	}{
		"of root":                         {0, 0, 0o755, "", false},
		"of the service":                  {uid, gid, 0o700, "", true},
		"below one of the service":        {uid, gid, 0o700, "restore", true},
		"group may write":                 {0, gid, 0o770, "", true},
		"group may read":                  {0, gid, 0o750, "", false},
		"of somebody else":                {other, other, 0o775, "", false},
		"everybody may write":             {0, 0, 0o777, "", true},
		"sticky":                          {0, 0, 0o777 | fs.ModeSticky, "", true},
		"a folder of root in a sticky":    {0, 0, 0o777 | fs.ModeSticky, "restore", false},
		"a missing one of root":           {0, 0, 0o755, "missing/one", false},
		"a missing one of the service":    {uid, gid, 0o700, "missing/one", true},
		"a missing one in a sticky one":   {0, 0, 0o777 | fs.ModeSticky, "missing/one", true},
		"a folder of root in an open one": {0, 0, 0o777, "restore", true},
	} {
		t.Run(name, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "state")
			if err := os.MkdirAll(filepath.Join(dir, "restore"), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.Chown(dir, tt.uid, tt.gid); err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(dir, tt.mode); err != nil {
				t.Fatal(err)
			}
			got, err := serviceControls(filepath.Join(dir, tt.below, "redgres.db"))
			if err != nil || got != tt.want {
				t.Fatalf("got %v, %v", got, err)
			}
		})
	}
}

// rootDatabase is a database that only root may open, in a folder anybody may enter.
func rootDatabase(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "private.db")
	db, err := database.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := database.Migrate(db, migrations.FS); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

func readFile(t *testing.T, path string) []byte {
	t.Helper()
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return content
}

func untouched(t *testing.T, victim string, before []byte) {
	t.Helper()
	info, err := os.Lstat(victim)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode() != 0o600 || info.Sys().(*syscall.Stat_t).Uid != 0 || !bytes.Equal(before, readFile(t, victim)) {
		t.Fatalf("the file of root was touched: %v", info.Mode())
	}
	if entries, err := os.ReadDir(filepath.Dir(victim)); err != nil || len(entries) != 1 {
		t.Fatalf("beside the file of root: %v, %v", entries, err)
	}
}

// exchange keeps swapping the database for a link to victim until the returned
// function is called.
func exchange(t *testing.T, path, victim string) func() {
	t.Helper()
	real := path + ".real"
	if err := os.Link(path, real); err != nil {
		t.Fatal(err)
	}
	stop, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		next := path + ".next"
		for {
			select {
			case <-stop:
				return
			default:
			}
			_ = os.Symlink(victim, next)
			_ = os.Rename(next, path)
			_ = os.Link(real, next)
			_ = os.Rename(next, path)
			_ = os.Remove(next)
		}
	}()
	return func() { close(stop); <-done }
}

func TestTheServiceUsesAFolderOfRoot(t *testing.T) {
	path, _, gid := serviceState(t)
	dir := filepath.Dir(path)
	if err := os.Chown(dir, 0, gid); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o770|os.ModeSticky); err != nil {
		t.Fatal(err)
	}
	if err := setOwner(t, "-sqlite-path", path, "-replace"); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(dir)
	if err != nil || info.Mode().Perm() != 0o770 || info.Mode()&os.ModeSticky == 0 {
		t.Fatalf("the folder became %v, %v", info.Mode(), err)
	}
	if err := os.Chmod(dir, 0o777|os.ModeSticky); err != nil {
		t.Fatal(err)
	}
	if err := setOwner(t, "-sqlite-path", path, "-replace"); err == nil || !strings.Contains(err.Error(), "closed to others") {
		t.Fatalf("a folder open to everyone: %v", err)
	}
}

func TestAStateOfRootNamesTheRepair(t *testing.T) {
	path, uid, gid := serviceState(t)
	if err := os.Chown(path, 0, 0); err != nil {
		t.Fatal(err)
	}
	err := setOwner(t, "-sqlite-path", path, "-replace")
	if err == nil || !strings.Contains(err.Error(), "chown -h "+serviceAccount+":"+serviceAccount+" '"+path+"'*") {
		t.Fatalf("err = %v", err)
	}
	if err := os.Chown(path, uid, gid); err != nil {
		t.Fatal(err)
	}
	if err := setOwner(t, "-sqlite-path", path, "-replace"); err != nil {
		t.Fatalf("after the repair: %v", err)
	}
}

func TestServeIsRefusedToRootWhereTheServiceWrites(t *testing.T) {
	path, _, _ := serviceState(t)
	if err := refuseServeAsRoot(path); err == nil || !strings.Contains(err.Error(), "systemctl start redgres") {
		t.Fatalf("err = %v", err)
	}
	if err := refuseServeAsRoot(filepath.Join(t.TempDir(), "own", "redgres.db")); err != nil {
		t.Fatalf("a folder of root only: %v", err)
	}
}
