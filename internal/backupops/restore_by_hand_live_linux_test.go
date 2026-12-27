package backupops

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"syscall"
	"testing"

	"github.com/SSujitX/redgres/internal/backupwork"
)

// A database whose user was made by hand is in every backup, but Redgres has no right on
// it: it cannot be restored, and a download leaves it out. After the one command that the
// console shows, the next backup has it like every other one.
func TestLiveRestoreOfADatabaseMadeByHand(t *testing.T) {
	h := liveRestore(t)
	h.sql("postgres", `CREATE ROLE app_legacy LOGIN PASSWORD 'legacy-pass'`)
	h.sql("postgres", `CREATE DATABASE legacy OWNER app_legacy`)
	h.sql("postgres", `REVOKE CONNECT ON DATABASE legacy FROM PUBLIC`)
	if out, err := h.as("app_legacy", "legacy-pass", "legacy", "5432",
		`CREATE TABLE orders (id int PRIMARY KEY, what text); INSERT INTO orders SELECT i, 'order ' || i FROM generate_series(1, 1000) i`); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	content := h.content("legacy")
	// taken says whether a download takes the database: the inventory names it, and the
	// console may read its dump.
	taken := func(id string) bool {
		t.Helper()
		raw, err := os.ReadFile(filepath.Join(liveCatalog, setsName, id, backupwork.InventoryName))
		noError(t, err)
		in, err := backupwork.ReadInventory(bytes.NewReader(raw))
		noError(t, err)
		info, err := os.Stat(h.file(id, "legacy"))
		noError(t, err)
		named := slices.ContainsFunc(in.Databases, func(d backupwork.Database) bool { return d.Name == "legacy" })
		outside := slices.Contains(in.Outside, backupwork.Outside{Kind: "database", Name: "legacy"})
		reads := int(info.Sys().(*syscall.Stat_t).Uid) == h.app.uid
		if named == outside || named != reads {
			t.Fatalf("the inventory names it: %v, as made by hand: %v, the console may read it: %v", named, outside, reads)
		}
		return named
	}

	before := h.backup(true)
	if taken(before) {
		t.Fatal("a download takes a database that Redgres has no right on")
	}
	wantRun(t, h.do(restoreOf(before, "legacy", backupwork.Beside)), backupwork.FailedNotAllowed)

	// The same as in web/src/features/postgres/takeOver.ts.
	h.sql("postgres", `GRANT "app_legacy" TO redgres_admin WITH ADMIN TRUE, INHERIT TRUE, SET TRUE`)
	wantRun(t, h.do(restoreOf(before, "legacy", backupwork.Beside)), backupwork.FailedNotAllowed)

	after := h.backup(true)
	if !taken(after) {
		t.Fatal("a download still leaves the database out")
	}
	run := h.do(restoreOf(after, "legacy", backupwork.Beside))
	wantRun(t, run, "")
	same(t, "the copy", h.content(run.Name), content)

	if out, err := h.as("app_legacy", "legacy-pass", "legacy", "5432", `DELETE FROM orders WHERE id > 10`); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	wantRun(t, h.do(restoreOf(after, "legacy", backupwork.Replace)), "")
	same(t, "the present one", h.content("legacy"), content)
	for _, port := range []string{"5432", "6432"} {
		if out, err := h.as("app_legacy", "legacy-pass", "legacy", port, `UPDATE orders SET what = 'later' WHERE id = 1 RETURNING what`); err != nil || out != "later" {
			t.Errorf("the application on port %s: %v %s", port, err, out)
		}
	}
}
