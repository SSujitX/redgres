package main

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/SSujitX/redgres/internal/auth"
	"github.com/SSujitX/redgres/internal/database"
)

// turnedOn puts the second step into a control state. Nobody checks a code here.
func turnedOn(t *testing.T, path string) {
	t.Helper()
	db, err := database.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := auth.EnsureSignIn(db); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO two_step (id, owner_id, secret, turned_on_at, last_step) SELECT 1, id, 'x', ?, 0 FROM owners`, time.Now().UTC().Format(time.RFC3339Nano)); err != nil {
		t.Fatal(err)
	}
}

func TestTwoStepOff(t *testing.T) {
	notInstalled(t)
	path := filepath.Join(t.TempDir(), "redgres.db")
	t.Setenv("REDGRES_SQLITE_PATH", path)
	ask := func(what, want string) {
		t.Helper()
		if said, err := twoStepOf(t.Context(), path, what); err != nil || said != want {
			t.Fatalf("%s says %q, %v", what, said, err)
		}
	}
	if _, err := twoStepOf(t.Context(), path, "off"); err == nil || !strings.Contains(err.Error(), "no account") {
		t.Fatalf("without a control state: %v", err)
	}
	hash, err := auth.Hash("a long enough password")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := writeOwner(path, "admin", hash, false); err != nil {
		t.Fatal(err)
	}
	ask("status", twoStepOffText)
	ask("off", twoStepWasOffText)
	turnedOn(t, path)
	ask("status", twoStepOnText)

	// A lost password is no lost phone, and the command says how both are helped.
	if _, _, err := writeOwner(path, "admin", hash, true); err != nil {
		t.Fatal(err)
	}
	var said strings.Builder
	twoStepStays(path, &said)
	if !strings.Contains(said.String(), "still asks for a code") || !strings.Contains(said.String(), turnTwoStepOff) {
		t.Fatalf("after a new password it says %q", said.String())
	}

	ask("off", twoStepEndedText)
	ask("status", twoStepOffText)
	said.Reset()
	if twoStepStays(path, &said); said.String() != "" {
		t.Fatalf("while it is off: %q", said.String())
	}

	db, err := database.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var events int
	var how string
	if err := db.QueryRow(`SELECT count(*), max(metadata) FROM audit_events WHERE action = 'owner.two_step.off' AND outcome = 'success'`).Scan(&events, &how); err != nil || events != 1 || !strings.Contains(how, "command") {
		t.Fatalf("audited %d times, %s, %v", events, how, err)
	}
	if _, err := db.Exec(`DELETE FROM owners`); err != nil {
		t.Fatal(err)
	}
	if _, err := twoStepOf(t.Context(), path, "off"); !errors.Is(err, errNoOwner) {
		t.Fatalf("without an owner: %v", err)
	}
}

func TestTwoStepTakesTwoWords(t *testing.T) {
	for _, args := range [][]string{nil, {"on"}, {"off", "now"}, {"--off"}, {"do", "/x/redgres.db", "on"}} {
		if args != nil && args[0] == twoStepDoCommand {
			args[1] = filepath.Join(t.TempDir(), "redgres.db")
		}
		if err := runTwoStep(args); err == nil || err.Error() != twoStepUsage {
			t.Errorf("%q: %v", args, err)
		}
	}
}
