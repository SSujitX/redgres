package backupops

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/SSujitX/redgres/internal/backup"
	"github.com/SSujitX/redgres/internal/backupwork"
)

// theConsole is an account that nobody has.
var theConsole = &account{uid: 12345, gid: 12345}

// fullSet makes a backup with one file of each kind. It is complete, but still root's,
// as when the power goes during its restore test.
func fullSet(t *testing.T, r *runner, c *catalog, inventory bool) *backupSet {
	t.Helper()
	set, err := c.newSet()
	if err != nil {
		t.Fatal(err)
	}
	set.manifest.CompletedAt, set.manifest.Cluster.SystemIdentifier = day(0, 1).UTC(), "7300000000000000001"
	for _, file := range []struct{ kind, name, path string }{
		{backup.ArtifactKindPostgresGlobals, "globals", "postgres-globals.sql"}, {backup.ArtifactKindPostgresDatabase, "app", "postgres-0001.dump"},
		{backup.ArtifactKindPostgresDatabase, vaultDatabase, "postgres-0002.dump"}, {backup.ArtifactKindRedisRDB, "rdb", "redis.rdb"},
		{backup.ArtifactKindRedisACL, "acl", "redis-users.acl"}, {backup.ArtifactKindRedgresSQLite, "state", "redgres.sqlite"},
	} {
		if _, err := set.add(t.Context(), file.kind, file.name, file.path, func(f *os.File) error { _, err := f.WriteString(file.name); return err }); err != nil {
			t.Fatal(err)
		}
	}
	if inventory {
		set.shared = []string{"postgres-0001.dump"}
		in := backupwork.Inventory{Kind: backupwork.InventoryKind, Version: 1, Databases: []backupwork.Database{aProject("app", "postgres-0001.dump")}, Roles: []backupwork.Role{{Name: "app_app"}}}
		raw, err := json.Marshal(in)
		if err := errors.Join(err, set.describe(raw)); err != nil {
			t.Fatal(err)
		}
	}
	if err := errors.Join(set.writeManifest(), set.place()); err != nil {
		t.Fatal(err)
	}
	return set
}

// filesOf names what belongs to the console in a backup, and "." for the folder.
func filesOf(t *testing.T, r *runner, id string) (theirs []string) {
	t.Helper()
	dir := filepath.Join(r.catalogDir, setsName, id)
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	names := []string{"."}
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	for _, name := range names {
		if info, err := os.Lstat(filepath.Join(dir, name)); err != nil {
			t.Fatal(err)
		} else if ownerOf(info) == theConsole.uid {
			theirs = append(theirs, name)
		}
	}
	return theirs
}

func needsRoot(t *testing.T) {
	t.Helper()
	if os.Geteuid() != 0 {
		t.Skip("needs root")
	}
}

func consolesCatalog(t *testing.T) (*runner, *catalog) {
	t.Helper()
	needsRoot(t)
	r := testRunner(t, &fakeSource{})
	r.owner = theConsole
	c, err := openCatalog(r.catalogDir, r.owner)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.close)
	return r, c
}

var (
	projectFiles = []string{".", "inventory.json", "manifest.json", "postgres-0001.dump", "redgres.sqlite", "redis-users.acl", "redis.rdb"}
	// Without an inventory nobody knows whose the dumps are.
	oldFiles = []string{".", "manifest.json", "redgres.sqlite", "redis-users.acl", "redis.rdb"}
)

func TestTheConsoleGetsWhatItCanReadAnyway(t *testing.T) {
	r, c := consolesCatalog(t)
	set := fullSet(t, r, c, true)
	defer set.close()
	if theirs := filesOf(t, r, set.id); len(theirs) != 0 {
		t.Fatalf("before the end of the test it has %q", theirs)
	}
	if err := set.handOver(); err != nil {
		t.Fatal(err)
	}
	if theirs := filesOf(t, r, set.id); !slices.Equal(theirs, projectFiles) {
		t.Errorf("it has %q", theirs)
	}
}

// Whoever can write in the folder could give the globals the name of a file that is
// about to change hands.
func TestTheFolderOfABackupChangesHandsLast(t *testing.T) {
	r, c := consolesCatalog(t)
	set := fullSet(t, r, c, true)
	defer set.close()
	set.shared = append(set.shared, "missing")
	if err := set.handOver(); err == nil {
		t.Fatal("a missing file was handed over")
	}
	if theirs := filesOf(t, r, set.id); slices.Contains(theirs, ".") {
		t.Errorf("the folder was open while files changed hands: %q", theirs)
	}
}

func TestABackupIsNotWrittenIntoAFolderOfTheConsole(t *testing.T) {
	_, c := consolesCatalog(t)
	for what, change := range map[string]func(path string) error{
		"its own folder":              func(path string) error { return os.Chown(path, theConsole.uid, theConsole.gid) },
		"one that everybody can open": func(path string) error { return os.Chmod(path, 0o777) },
	} {
		id := randomID()
		path := filepath.Join(c.dir, setsName, partialPrefix+id)
		if err := errors.Join(os.Mkdir(path, 0o700), change(path)); err != nil {
			t.Fatal(err)
		}
		if root, err := c.openNew(id); err == nil {
			_ = root.Close()
			t.Errorf("%s was taken", what)
		}
	}
}

func TestABackupThatWasCutOffGoesToTheConsole(t *testing.T) {
	r, c := consolesCatalog(t)
	cut, old, theirs := fullSet(t, r, c, true), fullSet(t, r, c, false), fullSet(t, r, c, true)
	foreign := filepath.Join(r.catalogDir, setsName, randomID())
	// The console has this one already, and writes that the dump of the vault is a project's.
	inventory := filepath.Join(theirs.path(), backupwork.InventoryName)
	raw, err := os.ReadFile(inventory)
	raw = bytes.ReplaceAll(raw, []byte("postgres-0001"), []byte("postgres-0002"))
	theirs.manifest.CompletedAt = day(1, 1).UTC() // else it is too old to stay
	if err := errors.Join(err, os.WriteFile(inventory, raw, 0o600), theirs.writeManifest(), theirs.handOver()); err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(cut.close(), old.close(), theirs.close(), os.Mkdir(foreign, 0o700)); err != nil {
		t.Fatal(err)
	}
	c.close()
	r.sources = []source{&fakeSource{prepareErr: errors.New("PostgreSQL is not up yet")}}
	if err := r.run(t.Context()); err == nil {
		t.Fatal("run succeeded")
	}
	if files := filesOf(t, r, cut.id); !slices.Equal(files, projectFiles) {
		t.Errorf("it has %q", files)
	}
	if files := filesOf(t, r, old.id); !slices.Equal(files, oldFiles) {
		t.Errorf("of one without an inventory it has %q", files)
	}
	if files := filesOf(t, r, filepath.Base(foreign)); len(files) != 0 {
		t.Errorf("a folder without a manifest was handed over: %q", files)
	}
	if files := filesOf(t, r, theirs.id); !slices.Equal(files, projectFiles) {
		t.Errorf("the console got what it asked for: %q", files)
	}
}
