package main

import (
	"errors"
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
	notInstalled(t)
	if path, err := ownerState(); err != nil || path != config.DefaultSQLitePath {
		t.Errorf("the state is %q, %v", path, err)
	}
}

// notInstalled is a machine without the service.
func notInstalled(t *testing.T) {
	t.Helper()
	settings, state := installedSettings, installedState
	none := filepath.Join(t.TempDir(), "none")
	installedSettings, installedState = none, none
	t.Cleanup(func() { installedSettings, installedState = settings, state })
}

func TestCreateOwnerSaysWhatItReplaced(t *testing.T) {
	path := filepath.Join(t.TempDir(), "redgres.db")
	hash, err := auth.Hash("a long enough password")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []struct {
		replace  string
		replaced bool
		err      error
	}{
		{"create", false, nil},
		{"create", true, auth.ErrOwnerExists},
		{"replace", true, nil},
	} {
		_, replaced, err := writeOwner(path, "admin", hash, want.replace == storeOwnerReplace)
		if !errors.Is(err, want.err) || replaced != want.replaced {
			t.Errorf("%+v: %v, %v", want, replaced, err)
		}
	}
	for _, c := range []struct{ mode, want string }{{storeOwnerReplace, "replaced admin\n"}, {"create", "exists\n"}} {
		var out strings.Builder
		if err := storeOwnerFromInput(path, "", c.mode == storeOwnerReplace, strings.NewReader(hash), &out); err != nil || out.String() != c.want {
			t.Errorf("%s: %q, %v", c.mode, out.String(), err)
		}
	}
}

func TestCreateOwnerReadsNoDotEnvOnAServer(t *testing.T) {
	terminalFile(t)
	t.Chdir(t.TempDir())
	// The .env counts only for a name that is not in the environment at all.
	notSet := func() {
		t.Setenv("REDGRES_SQLITE_PATH", "") // puts it back in the end
		if err := os.Unsetenv("REDGRES_SQLITE_PATH"); err != nil {
			t.Fatal(err)
		}
	}
	const own = "REDGRES_SQLITE_PATH=./here.db\n"

	// That of a clone names a database, and that of another application has a key in it.
	for _, text := range []string{own, "KEY=\"-----BEGIN KEY-----\nabc\n-----END KEY-----\"\n"} {
		if err := os.WriteFile(".env", []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		settingsFile(t, "REDGRES_SQLITE_PATH=/etc/redgres.db")
		notSet()
		if err := createOwner([]string{"--generate", "--replace"}); err == nil || !strings.Contains(err.Error(), "the place of the account is not known") {
			t.Errorf("%q: %v", text, err)
		}
		if err := createOwner([]string{"--generate", "--sqlite-path", filepath.Join(t.TempDir(), "redgres.db")}); err != nil {
			t.Errorf("%q: %v", text, err)
		}
		if _, err := os.Stat("here.db"); !os.IsNotExist(err) {
			t.Fatalf("%q made a database in the present folder: %v", text, err)
		}
	}

	// Only the settings are lost.
	notInstalled(t)
	installedState = ".env"
	if path, err := ownerState(); err != nil || path != "/var/lib/redgres/redgres.db" {
		t.Errorf("the state is %q, %v", path, err)
	}

	// Without an installed service it is a development checkout.
	if err := os.WriteFile(".env", []byte(own), 0o600); err != nil {
		t.Fatal(err)
	}
	notInstalled(t)
	notSet()
	if err := createOwner([]string{"--generate"}); err != nil {
		t.Fatal(err)
	}
	mustOwnerHash(t, "here.db")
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
