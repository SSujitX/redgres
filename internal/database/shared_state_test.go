package database

import (
	"database/sql"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const otherProgram = "REDGRES_TEST_OPEN_STATE"

// TestOtherProgram is not a test of its own: it is the second program of the
// tests below, such as `redgres setup-link` beside the service.
func TestOtherProgram(t *testing.T) {
	path := os.Getenv(otherProgram)
	if path == "" {
		t.Skip("only started by the other tests")
	}
	db, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if statement := os.Getenv(otherProgram + "_SQL"); statement != "" {
		if _, err := db.Exec(statement); err != nil {
			t.Fatal(err)
		}
	}
}

func runOtherProgram(t *testing.T, path, statement string) {
	t.Helper()
	command := exec.Command(os.Args[0], "-test.run=^TestOtherProgram$", "-test.count=1")
	command.Env = append(os.Environ(), otherProgram+"="+path, otherProgram+"_SQL="+statement)
	if out, err := command.CombinedOutput(); err != nil {
		t.Fatalf("the other program: %v\n%s", err, out)
	}
}

func things(t *testing.T, db *sql.DB) string {
	t.Helper()
	var all string
	if err := db.QueryRow(`SELECT COALESCE(group_concat(name, ' '), '') FROM (SELECT name FROM things ORDER BY id)`).Scan(&all); err != nil {
		t.Fatal(err)
	}
	return all
}

// The lock of SQLite says that a database is in use. POSIX takes it away from the
// whole process when the process closes any descriptor of the file. Another program
// then believes that it is alone, and deletes the write-ahead log of the service,
// which goes on to write into a file that no longer has a name.
func TestOtherProgramsKeepTheLogOfARunningService(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state", "redgres.db")
	// Every start but the very first finds a database.
	first, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := first.Exec(`CREATE TABLE things (id INTEGER PRIMARY KEY, name TEXT)`); err != nil {
		t.Fatal(err)
	}
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}
	service, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer service.Close()
	write := func(name string) {
		t.Helper()
		if _, err := service.Exec(`INSERT INTO things (name) VALUES (?)`, name); err != nil {
			t.Fatal(err)
		}
	}
	write("before")
	sidecars := map[string]os.FileInfo{}
	for _, suffix := range []string{"-wal", "-shm"} {
		if sidecars[suffix], err = os.Lstat(path + suffix); err != nil {
			t.Fatal(err)
		}
	}

	runOtherProgram(t, path, `INSERT INTO things (name) VALUES ('other')`)
	for suffix, before := range sidecars {
		if after, err := os.Lstat(path + suffix); err != nil || !os.SameFile(before, after) {
			t.Errorf("the other program took %s away from the service: %v", suffix, err)
		}
	}
	write("after")
	if got := things(t, service); got != "before other after" {
		t.Errorf("the service sees %q", got)
	}

	// Without the end that a service has in order: power off, or killed.
	copied := filepath.Join(t.TempDir(), "state", "redgres.db")
	if err := os.MkdirAll(filepath.Dir(copied), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, suffix := range []string{"", "-wal"} {
		content, err := os.ReadFile(path + suffix)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(copied+suffix, content, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	survivor, err := Open(copied)
	if err != nil {
		t.Fatal(err)
	}
	defer survivor.Close()
	if got := things(t, survivor); got != "before other after" {
		t.Errorf("after a power failure there is %q", got)
	}
	var state string
	if err := survivor.QueryRow(`PRAGMA integrity_check`).Scan(&state); err != nil || !strings.EqualFold(state, "ok") {
		t.Errorf("integrity %q %v", state, err)
	}
}
