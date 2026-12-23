package httpapi

import (
	"bufio"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/SSujitX/redgres/internal/auth"
	"github.com/SSujitX/redgres/internal/hostterm"
)

const nextOwnerPassword = "new-owner-secret-17"

// onePasswordFixture is a server where the terminal has the owner password.
func onePasswordFixture(t *testing.T) *terminalFixture {
	t.Helper()
	f := newTerminalFixture(t)
	if err := f.helper.Passwords.Set(ownerPassword, time.Now()); err != nil {
		t.Fatal(err)
	}
	return f
}

// changeOwnerPassword changes it in the console, and says what became of the terminal.
func (f *terminalFixture) changeOwnerPassword(current, next string) string {
	f.t.Helper()
	reply := f.do(http.MethodPost, "/api/v1/auth/password", changePasswordJSON(current, next), nil)
	state, _ := reply.body["terminal"].(string)
	if reply.code != http.StatusOK || reply.body["ok"] != true || state == "" {
		f.t.Fatalf("change: %d %s", reply.code, reply.raw)
	}
	owner, err := auth.GetOwner(f.srv.db)
	if err != nil {
		f.t.Fatal(err)
	}
	if err := auth.Verify(owner.PasswordHash, next); err != nil {
		f.t.Fatalf("the owner password was not changed: %v", err)
	}
	return state
}

func (f *terminalFixture) openWith(password string) terminalReply {
	f.t.Helper()
	return f.do(http.MethodPost, "/api/v1/terminal/open", `{"password":"`+password+`","cols":80,"rows":24}`, nil)
}

func (f *terminalFixture) outcomes(action string) string {
	f.t.Helper()
	var outcomes []string
	for _, event := range f.events(action) {
		if event.Actor != "admin" || event.Target != terminalTarget || len(event.Metadata) != 0 {
			f.t.Fatalf("audit = %+v", event)
		}
		outcomes = append(outcomes, event.Outcome)
	}
	return strings.Join(outcomes, " ")
}

func (f *terminalFixture) signInWith(password string) {
	f.t.Helper()
	res := f.do(http.MethodPost, "/api/v1/auth/login", `{"username":"admin","password":"`+password+`"}`, nil)
	for _, c := range res.cookies {
		if c.Name == sessionCookieName {
			f.cookie = c.Value
		}
	}
	f.csrf, _ = res.body["csrf_token"].(string)
	if res.code != http.StatusOK {
		f.t.Fatalf("login: %d %s", res.code, res.raw)
	}
}

func TestOwnerPasswordChangeReachesTheTerminal(t *testing.T) {
	f := onePasswordFixture(t)
	reply := f.openWith(ownerPassword)
	key, _ := reply.terminal()["key"].(string)
	conn, _ := f.attach(key, 0)
	if got := f.changeOwnerPassword(ownerPassword, nextOwnerPassword); got != terminalFollowed {
		t.Fatalf("terminal = %s", got)
	}
	// The page is locked at once; the shell stays.
	f.closed(conn, "locked")
	f.signInWith(nextOwnerPassword)
	if reply := f.openWith(ownerPassword); reply.code != http.StatusForbidden || !strings.Contains(reply.raw, terminalPasswordMessage) {
		t.Fatalf("old password: %d %s", reply.code, reply.raw)
	}
	if reply := f.openWith(nextOwnerPassword); reply.code != http.StatusOK || reply.terminal()["resumed"] != true {
		t.Fatalf("new password: %d %s", reply.code, reply.raw)
	}
	if got := f.outcomes("terminal.password"); got != "success" {
		t.Fatalf("audit = %s", got)
	}
}

func TestOwnerPasswordChangeNeverTurnsTheTerminalOn(t *testing.T) {
	f := onePasswordFixture(t)
	if err := f.helper.Passwords.Remove(); err != nil {
		t.Fatal(err)
	}
	if got := f.changeOwnerPassword(ownerPassword, nextOwnerPassword); got != terminalNotOn {
		t.Fatalf("terminal = %s", got)
	}
	if _, err := f.helper.Passwords.On(); !errors.Is(err, hostterm.ErrOff) {
		t.Fatalf("the terminal is on: %v", err)
	}
	if got := f.outcomes("terminal.password"); got != "" {
		t.Fatalf("audit = %s", got)
	}
}

func TestOwnerPasswordChangesWhateverTheTerminalDoes(t *testing.T) {
	for _, test := range []struct {
		name, state, outcome string
		prepare              func(*testing.T, *terminalFixture)
	}{
		{"it has another password", terminalUnchanged, "failure", func(t *testing.T, f *terminalFixture) {
			if err := f.helper.Passwords.Set(terminalPassword, time.Now()); err != nil {
				t.Fatal(err)
			}
		}},
		{"it is locked", terminalUnchanged, "rate_limited", func(t *testing.T, f *terminalFixture) {
			for range 5 {
				f.openWith("wrong")
			}
		}},
		{"its helper is stopped", terminalUnknown, "failure", func(t *testing.T, f *terminalFixture) {
			f.srv.cfg.TerminalSocket, f.srv.terminalDir = filepath.Join(t.TempDir(), "none"), t.TempDir()
		}},
		{"it never ran here", terminalNotOn, "", func(t *testing.T, f *terminalFixture) {
			f.srv.cfg.TerminalSocket, f.srv.terminalDir = filepath.Join(t.TempDir(), "none"), filepath.Join(t.TempDir(), "none")
		}},
		{"its helper hangs up", terminalUnknown, "failure", func(t *testing.T, f *terminalFixture) {
			f.srv.cfg.TerminalSocket = fakeHelper(t, "")
		}},
		{"its helper is from an earlier release", terminalUnchanged, "failure", func(t *testing.T, f *terminalFixture) {
			f.srv.cfg.TerminalSocket = fakeHelper(t, `{"refused":"request"}`+"\n")
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			f := onePasswordFixture(t)
			test.prepare(t, f)
			if got := f.changeOwnerPassword(ownerPassword, nextOwnerPassword); got != test.state {
				t.Fatalf("terminal = %s", got)
			}
			if got := f.outcomes("terminal.password"); got != test.outcome {
				t.Fatalf("audit = %q", got)
			}
		})
	}
}

// fakeHelper gives the same answer to every call.
func fakeHelper(t *testing.T, answer string) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "fh")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	path := filepath.Join(dir, "s")
	listener, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			_, _ = bufio.NewReader(conn).ReadString('\n')
			_, _ = io.WriteString(conn, answer)
			_ = conn.Close()
		}
	}()
	return path
}

// The helper has a hash of its own because of this: whoever controls the web
// process can write the one in SQLite.
func TestForgedOwnerHashDoesNotOpenTheTerminal(t *testing.T) {
	f := onePasswordFixture(t)
	const forged = "a password of the intruder"
	hash, err := auth.Hash(forged)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.srv.db.Exec(`UPDATE owners SET password_hash = ?`, []byte(hash)); err != nil {
		t.Fatal(err)
	}
	if reply := f.openWith(forged); reply.code != http.StatusForbidden || len(f.shells) != 0 {
		t.Fatalf("open: %d %s", reply.code, reply.raw)
	}
	// Nor does a change that starts from the forged one.
	if got := f.changeOwnerPassword(forged, nextOwnerPassword); got != terminalUnchanged {
		t.Fatalf("terminal = %s", got)
	}
	if err := f.helper.Passwords.Check(ownerPassword, time.Now()); err != nil {
		t.Fatalf("the terminal lost its password: %v", err)
	}
}

// Trying again would never help here, so the answer names the command.
func TestTerminalWithAnOlderPasswordSaysSo(t *testing.T) {
	f := newTerminalFixture(t)
	reply := f.openWith(ownerPassword)
	fields, _ := reply.body["error"].(map[string]any)["fields"].(map[string]any)
	if reply.code != http.StatusForbidden || fields["password"] != "older" || !strings.Contains(reply.raw, "redgres terminal on") {
		t.Fatalf("open: %d %s", reply.code, reply.raw)
	}
	reply = f.openWith("wrong")
	if reply.code != http.StatusForbidden || strings.Contains(reply.raw, "older") {
		t.Fatalf("open: %d %s", reply.code, reply.raw)
	}
}
