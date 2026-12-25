package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SSujitX/redgres/internal/auth"
	"github.com/SSujitX/redgres/internal/config"
	"github.com/SSujitX/redgres/internal/database"
	"github.com/SSujitX/redgres/migrations"
)

func TestCreateOwnerRefusesOverwriteWithoutReplace(t *testing.T) {
	path := filepath.Join(t.TempDir(), "redgres.db")
	readPasswordPair = func() (string, string, error) {
		return "correct-horse-ok", "correct-horse-ok", nil
	}
	t.Cleanup(func() { readPasswordPair = defaultReadPasswordPair })

	if err := createOwner([]string{"-username", "admin", "-sqlite-path", path}); err != nil {
		t.Fatal(err)
	}
	first := mustOwnerHash(t, path)
	if err := createOwner([]string{"-username", "other", "-sqlite-path", path}); err == nil {
		t.Fatal("expected overwrite refusal")
	} else if !strings.Contains(err.Error(), "already exists") {
		t.Fatalf("error = %v", err)
	}
	if mustOwnerHash(t, path) != first {
		t.Fatal("hash changed without --replace")
	}
}

func TestCreateOwnerReplace(t *testing.T) {
	path := filepath.Join(t.TempDir(), "redgres.db")
	readPasswordPair = func() (string, string, error) {
		return "correct-horse-ok", "correct-horse-ok", nil
	}
	t.Cleanup(func() { readPasswordPair = defaultReadPasswordPair })
	if err := createOwner([]string{"-username", "admin", "-sqlite-path", path}); err != nil {
		t.Fatal(err)
	}
	readPasswordPair = func() (string, string, error) {
		return "correct-horse-ok2", "correct-horse-ok2", nil
	}
	if err := createOwner([]string{"-username", "operator", "-sqlite-path", path, "-replace"}); err != nil {
		t.Fatal(err)
	}
	db, err := database.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	owner, err := auth.GetOwner(db)
	if err != nil {
		t.Fatal(err)
	}
	if owner.Username != "operator" {
		t.Fatalf("username = %q", owner.Username)
	}
}

func TestCreateOwnerFindsTheStateOfTheInstalledService(t *testing.T) {
	terminalFile(t)
	t.Chdir(t.TempDir())
	state := filepath.Join(t.TempDir(), "redgres.db")

	// The settings of a server name a place below its own folder, or none.
	settingsFile(t, "REDGRES_SQLITE_PATH=/var/lib/redgres/state/redgres.db")
	if path, err := ownerState(); err != nil || path != "/var/lib/redgres/state/redgres.db" {
		t.Errorf("the state is %q, %v", path, err)
	}
	settingsFile(t, "REDGRES_ENVIRONMENT=production")
	if path, err := ownerState(); err != nil || path != "/var/lib/redgres/redgres.db" {
		t.Errorf("the state is %q, %v", path, err)
	}
	settingsFile(t, "REDGRES_SQLITE_PATH=/etc/redgres.db")
	if err := createOwner([]string{"--generate", "--replace"}); err == nil || !strings.Contains(err.Error(), "--sqlite-path") {
		t.Errorf("a place outside the folder of the service: %v", err)
	}
	if made, err := os.ReadDir("."); err != nil || len(made) > 0 {
		t.Errorf("something was made in the present folder: %v, %v", made, err)
	}

	t.Setenv("REDGRES_SQLITE_PATH", state)
	if err := createOwner([]string{"--generate"}); err != nil {
		t.Fatal(err)
	}
	first := mustOwnerHash(t, state)
	err := createOwner([]string{"--generate"})
	if err == nil || err.Error() != "owner already exists and was not changed. To give it a new password, add --replace" {
		t.Errorf("err = %v", err)
	}
	// Without quotes a path with a space ends early, and the rest of it must not be lost.
	if err := createOwner([]string{"--generate", "--replace", "--sqlite-path", state, "backup/redgres.db"}); err == nil || !strings.Contains(err.Error(), "options only") {
		t.Errorf("err = %v", err)
	}
	if mustOwnerHash(t, state) != first {
		t.Error("the hash changed without --replace")
	}

	// Without an installed service it is the state of the development checkout.
	t.Setenv("REDGRES_SQLITE_PATH", "")
	installedSettings = filepath.Join(t.TempDir(), "none")
	if path, err := ownerState(); err != nil || path != config.DefaultSQLitePath {
		t.Errorf("the state is %q, %v", path, err)
	}
}

func TestCreateOwnerHasNoPasswordFlag(t *testing.T) {
	err := createOwner([]string{"-username", "admin", "-password", "must-not-be-accepted"})
	if err == nil {
		t.Fatal("expected unknown -password flag")
	}
	if !strings.Contains(err.Error(), "password") {
		t.Fatalf("error = %v", err)
	}
}

func mustOwnerHash(t *testing.T, path string) string {
	t.Helper()
	db, err := database.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := database.Migrate(db, migrations.FS); err != nil {
		t.Fatal(err)
	}
	owner, err := auth.GetOwner(db)
	if err != nil {
		t.Fatal(err)
	}
	return owner.PasswordHash
}
