package main

import (
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/SSujitX/redgres/internal/auth"
	"github.com/SSujitX/redgres/internal/bootstrap"
	"github.com/SSujitX/redgres/internal/database"
	"github.com/SSujitX/redgres/migrations"
)

var linkToken = regexp.MustCompile(`/setup#([A-Za-z0-9_-]{43})(?:\s|$)`)

// terminalFile stands for the controlling terminal.
func terminalFile(t *testing.T) (read func() string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "tty")
	before := openOwnerTTY
	openOwnerTTY = func() (*os.File, error) { return os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600) }
	t.Cleanup(func() { openOwnerTTY = before })
	return func() string {
		text, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return string(text)
	}
}

func settingsFile(t *testing.T, lines ...string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "redgres.env")
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	before := installedSettings
	installedSettings = path
	t.Cleanup(func() { installedSettings = before })
	for _, name := range []string{"REDGRES_SQLITE_PATH", "REDGRES_BASE_URL", "REDGRES_ADDRESS", "REDGRES_BOOTSTRAP_ADDRESS", "REDGRES_BOOTSTRAP_ALLOW_FROM"} {
		t.Setenv(name, "")
	}
}

func shownToken(t *testing.T, text string) string {
	t.Helper()
	found := linkToken.FindAllStringSubmatch(text, -1)
	if len(found) != 1 {
		t.Fatalf("%d links in %q", len(found), text)
	}
	return found[0][1]
}

func openState(t *testing.T, path string) *sql.DB {
	t.Helper()
	db, err := database.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func TestSetupLinkIsShownOnTheTerminalAndWorks(t *testing.T) {
	shown := terminalFile(t)
	path := filepath.Join(t.TempDir(), "redgres.db")
	if err := setupLink([]string{"--sqlite-path", path, "--base-url", "http://203.0.113.10:8989/"}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(shown(), "\n  http://203.0.113.10:8989/setup#") || strings.Contains(shown(), "ssh ") { // the link can have the letters ssh, but no space
		t.Fatalf("shown %q", shown())
	}
	first := shownToken(t, shown())
	db := openState(t, path)
	if err := auth.CheckSetupLink(db, first, time.Now()); err != nil {
		t.Fatalf("the link does not work: %v", err)
	}
	if err := auth.CheckSetupLink(db, first, time.Now().Add(31*time.Minute)); err == nil {
		t.Fatal("the link has no end")
	}
	_ = db.Close()

	// A second link replaces the first one.
	if err := setupLink([]string{"--sqlite-path", path, "--base-url", "https://console.example.com"}); err != nil {
		t.Fatal(err)
	}
	second := shownToken(t, strings.TrimPrefix(shown(), shown()[:strings.LastIndex(shown(), "Open this link")]))
	db = openState(t, path)
	if err := auth.CheckSetupLink(db, first, time.Now()); !errors.Is(err, auth.ErrSetupLink) {
		t.Fatalf("the first link: %v", err)
	}
	if err := auth.CheckSetupLink(db, second, time.Now()); err != nil {
		t.Fatalf("the second link: %v", err)
	}
}

func TestSetupLinkWithoutATerminalStoresNothing(t *testing.T) {
	before := openOwnerTTY
	openOwnerTTY = func() (*os.File, error) { return nil, os.ErrNotExist }
	t.Cleanup(func() { openOwnerTTY = before })
	path := filepath.Join(t.TempDir(), "redgres.db")
	err := setupLink([]string{"--sqlite-path", path, "--base-url", "http://203.0.113.10:8989"})
	if err == nil || !strings.Contains(err.Error(), "Nothing was stored") {
		t.Fatalf("err = %v", err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("the state was opened: %v", err)
	}
}

func TestSetupLinkRefusesABadPipeBeforeItStores(t *testing.T) {
	terminalFile(t)
	regular := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(regular, []byte("before"), 0o600); err != nil {
		t.Fatal(err)
	}
	for pipe, want := range map[string]string{regular: "named pipe", "relative.fifo": "absolute", regular + ".missing": "link-fifo"} {
		path := filepath.Join(t.TempDir(), "redgres.db")
		err := setupLink([]string{"--sqlite-path", path, "--base-url", "http://203.0.113.10:8989", "--link-fifo", pipe})
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", pipe, err)
		}
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Errorf("%s: the state was opened: %v", pipe, err)
		}
	}
	if text, _ := os.ReadFile(regular); string(text) != "before" {
		t.Fatalf("the file became %q", text)
	}
}

func TestSetupLinkWithAnOwnerNamesTheOtherCommand(t *testing.T) {
	terminalFile(t)
	path := filepath.Join(t.TempDir(), "redgres.db")
	db := openState(t, path)
	if err := database.Migrate(db, migrations.FS); err != nil {
		t.Fatal(err)
	}
	if _, err := auth.CreateOrReplaceOwner(db, "admin", "correct-horse-ok", false); err != nil {
		t.Fatal(err)
	}
	_ = db.Close()
	err := setupLink([]string{"--sqlite-path", path, "--base-url", "http://203.0.113.10:8989"})
	if err == nil || !strings.Contains(err.Error(), "there is an account already") ||
		!strings.Contains(err.Error(), "create-owner --generate --replace --sqlite-path "+path) {
		t.Fatalf("err = %v", err)
	}
	var links int
	if err := openState(t, path).QueryRow(`SELECT COUNT(*) FROM setup_link`).Scan(&links); err != nil || links != 0 {
		t.Fatalf("%d links, %v", links, err)
	}
}

func TestSetupLinkTakesOptionsOnly(t *testing.T) {
	for _, args := range [][]string{{"http://203.0.113.10"}, {"--token", "x"}, {"store"}, {"store", "a", "b"}} {
		if err := setupLink(args); err == nil {
			t.Errorf("%v was taken", args)
		}
	}
}

func TestWhereTheSetupLinkLeads(t *testing.T) {
	const firstRun, address = "REDGRES_BOOTSTRAP_ADDRESS=0.0.0.0:8989", "REDGRES_ADDRESS=127.0.0.1:8790"
	const base, allow = "REDGRES_BASE_URL=http://203.0.113.10:8989", "REDGRES_BOOTSTRAP_ALLOW_FROM=198.51.100.4"
	for name, tc := range map[string]struct {
		settings    []string
		closed      bool
		origin, ssh string
		forwardOnly bool
	}{
		"while the first-run port is open": {[]string{address, firstRun, base, allow}, false, "http://203.0.113.10:8989", "ssh -L 8790:127.0.0.1:8790 root@203.0.113.10", false},
		"after it closed":                  {[]string{address, firstRun, base, allow}, true, "http://127.0.0.1:8790", "ssh -L 8790:127.0.0.1:8790 root@203.0.113.10", true},
		"when it is off":                   {[]string{address, "REDGRES_BOOTSTRAP_ADDRESS=", base}, false, "http://127.0.0.1:8790", "ssh -L 8790:127.0.0.1:8790 root@203.0.113.10", true},
		"when only this server may use it": {[]string{firstRun, base, "REDGRES_BOOTSTRAP_ALLOW_FROM=127.0.0.1"}, false, "http://127.0.0.1:8790", "ssh -L 8790:127.0.0.1:8790 root@203.0.113.10", true},
		"with a domain":                    {[]string{firstRun, "REDGRES_BASE_URL=https://Console.example.com"}, true, "https://console.example.com", "", false},
		"at an IPv6 address":               {[]string{firstRun, "REDGRES_BASE_URL=http://[2001:db8::1]:8989"}, false, "http://[2001:db8::1]:8989", "ssh -L 8790:127.0.0.1:8790 root@2001:db8::1", false},
		"on another port":                  {[]string{"REDGRES_ADDRESS=127.0.0.1:9000", base}, false, "http://127.0.0.1:9000", "ssh -L 9000:127.0.0.1:9000 root@203.0.113.10", true},
		"without settings":                 {nil, false, "http://127.0.0.1:8790", "ssh -L 8790:127.0.0.1:8790 root@SERVER", true},
		"the last line counts":             {[]string{firstRun, "REDGRES_BASE_URL=http://192.0.2.1:8989", base}, false, "http://203.0.113.10:8989", "ssh -L 8790:127.0.0.1:8790 root@203.0.113.10", false},
		"control codes in the address":     {[]string{firstRun, "REDGRES_BASE_URL=http://203.0.113.10\x1b[2J:8989"}, false, "http://127.0.0.1:8790", "ssh -L 8790:127.0.0.1:8790 root@SERVER", true},
		"a command in the address":         {[]string{firstRun, "REDGRES_BASE_URL=http://a;reboot:8989"}, false, "http://127.0.0.1:8790", "ssh -L 8790:127.0.0.1:8790 root@SERVER", true},
		"a path in the address":            {[]string{firstRun, "REDGRES_BASE_URL=http://203.0.113.10:8989/x"}, false, "http://127.0.0.1:8790", "ssh -L 8790:127.0.0.1:8790 root@SERVER", true},
		"letters that turn the direction":  {[]string{firstRun, "REDGRES_BASE_URL=http://\u202eexample.com"}, false, "http://127.0.0.1:8790", "ssh -L 8790:127.0.0.1:8790 root@SERVER", true},
	} {
		t.Run(name, func(t *testing.T) {
			state := filepath.Join(t.TempDir(), "state", "redgres.db")
			settingsFile(t, tc.settings...)
			t.Setenv("REDGRES_SQLITE_PATH", state)
			if tc.closed {
				if err := bootstrap.WriteClosedState(state); err != nil {
					t.Fatal(err)
				}
			}
			path, way, err := setupPlace("", "")
			if err != nil {
				t.Fatal(err)
			}
			if path != state || way.origin != tc.origin || way.forward != tc.ssh || way.forwardOnly != tc.forwardOnly {
				t.Fatalf("%s %+v", path, way)
			}
			text := setupText(way, way.origin+"/setup#T")
			if strings.Count(text, "#T") != 1 || strings.Contains(text, "ssh -L") != (tc.ssh != "") {
				t.Fatalf("text %s", text)
			}
		})
	}
}

func TestSetupLinkRefusesABadAddress(t *testing.T) {
	terminalFile(t)
	for _, address := range []string{"203.0.113.10:8989", "ftp://203.0.113.10", "http://user@203.0.113.10", "http://203.0.113.10/x", "http://203.0.113.10?x", "http://203.0.113.10#x", "http://", "http://-a", "http://a:0", "http://a:70000"} {
		path := filepath.Join(t.TempDir(), "redgres.db")
		if err := setupLink([]string{"--sqlite-path", path, "--base-url", address}); err == nil || !strings.Contains(err.Error(), "--base-url") {
			t.Errorf("%s: %v", address, err)
		}
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Errorf("%s: the state was opened", address)
		}
	}
}

func TestSettingsOfThisServerCanBeUnreadable(t *testing.T) {
	settingsFile(t, "no assignment")
	if _, _, err := setupPlace("", ""); err == nil || !strings.Contains(err.Error(), "sudo") {
		t.Fatalf("err = %v", err)
	}
	// The web process can write the settings, and root would take the folder away from
	// everybody else, or print the path in a command.
	for _, path := range []string{"/x.db", "/etc/passwd", "/etc/sudoers.d/x", "/var/lib/redgres/../../../etc/x", "/var/lib/redgres/redgres.db;id>pwned;:", "/var/lib/redgres/\x1b[2Jx.db", "/var/lib/redgres/$(id)"} {
		settingsFile(t, "REDGRES_SQLITE_PATH="+path)
		if _, _, err := setupPlace("", ""); err == nil || !strings.Contains(err.Error(), "--sqlite-path") || strings.Contains(err.Error(), path) {
			t.Fatalf("%q: err = %v", path, err)
		}
	}
	settingsFile(t, "REDGRES_SQLITE_PATH=/var/lib/redgres/other/state-2.db")
	if path, _, err := setupPlace("", ""); err != nil || path != "/var/lib/redgres/other/state-2.db" {
		t.Fatalf("%s %v", path, err)
	}
	if path, way, err := setupPlace("own.db", "http://203.0.113.10:8989"); err != nil || path != "own.db" || way.origin != "http://203.0.113.10:8989" {
		t.Fatalf("%s %+v %v", path, way, err)
	}
}
