package backupops

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/SSujitX/redgres/internal/backup"
	"github.com/SSujitX/redgres/internal/backupwork"
	"github.com/SSujitX/redgres/internal/redisadmin"
	"github.com/SSujitX/redgres/internal/secrets"
)

// describe makes the fake one tell the same as PostgreSQL would.
func (f *fakeSource) describe(in *backupwork.Inventory) error {
	if f.onDescribe != nil {
		f.onDescribe(in)
	}
	return nil
}

func aProject(name, file string) backupwork.Database {
	return backupwork.Database{Name: name, File: file, Owner: "app_" + name, Encoding: "UTF8", Provider: "libc", Collate: "C", Ctype: "C", ConnectionLimit: -1}
}

func readInventory(t *testing.T, r *runner, id string) *backupwork.Inventory {
	t.Helper()
	file, err := os.Open(filepath.Join(r.catalogDir, setsName, id, backupwork.InventoryName))
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	in, err := backupwork.ReadInventory(file)
	if err != nil {
		t.Fatal(err)
	}
	return in
}

func TestABackupHasAnInventoryBesideItsManifest(t *testing.T) {
	r := testRunner(t, &fakeSource{closed: []string{"shut"}, onDescribe: func(in *backupwork.Inventory) {
		in.PostgreSQL, in.Databases = 180006, []backupwork.Database{aProject("app", "postgres-0001.dump")}
		in.Roles = []backupwork.Role{{Name: "app_app", Login: true}}
	}})
	r.by = backupwork.ByOwner
	if r.run(t.Context()) == nil {
		t.Fatal("a database without a dump went unnoticed")
	}
	manifest := loadCurrent(t, r)
	in := readInventory(t, r, manifest.BackupSetID)
	if in.By != backupwork.ByOwner || !in.MadeAt.Equal(manifest.CompletedAt) || in.Redgres != "test" || in.PostgreSQL != 180006 || len(in.Databases) != 1 {
		t.Fatalf("inventory = %+v", in)
	}
	if want := (backupwork.Forgotten{Name: "shut", Reason: backup.ReasonNoConnections}); !slices.Equal(in.Missing, []backupwork.Forgotten{want}) {
		t.Fatalf("missing = %+v", in.Missing)
	}
	for _, artifact := range manifest.Artifacts {
		if strings.Contains(artifact.Path, backupwork.InventoryName) {
			t.Fatal("the inventory is in the manifest, where one more can make it too long for version 1.4")
		}
	}
}

func TestRowsOfTablesWithAnyName(t *testing.T) {
	got, err := tableCounts("app.t|3\n\"My Schema\".\"a|7\nb.\"\"c\"|100000\npublic.\"x\xffy\"|0\n")
	want := map[string]int64{"app.t": 3, "\"My Schema\".\"a|7\nb.\"\"c\"": 100000, "public.\"x\uFFFDy\"": 0}
	if err != nil || !maps.Equal(got, want) {
		t.Fatalf("counts = %v, %v", got, err)
	}
	for _, broken := range []string{"t|3\n", "app.t|3", "app.t|x\n", "app.t\n", "app.|3\n", ".t|3\n", "\"app.t|3\n", "app.t 3\n", "app.t|3\nx"} {
		if got, err := tableCounts(broken); err == nil {
			t.Errorf("%q was read as %v", broken, got)
		}
	}
	if got, err := tableCounts(""); err != nil || got == nil || len(got) != 0 {
		t.Fatalf("no table: %v, %v", got, err)
	}
}

// One project can write almost anything into its own part.
func TestOneProjectCannotSpoilTheInventoryOfTheOthers(t *testing.T) {
	good, bad, odd, foreign := aProject("good", "postgres-0001.dump"), aProject("bad", "postgres-0002.dump"), aProject("odd", "postgres-0003.dump"), aProject("foreign", "postgres-0004.dump")
	good.Grants = []backupwork.Grant{{To: "app_good", Right: "CONNECT"}}
	bad.Comment = strings.Repeat("x", 100<<10)
	odd.Owner, foreign.Owner = "app_\xff\x01", "redgres_admin"
	in := backupwork.Inventory{
		Databases: []backupwork.Database{good, bad, odd, foreign},
		Roles: []backupwork.Role{
			{Name: "app_good", MemberOf: []backupwork.Member{{Role: "group"}, {Role: "wide"}}}, {Name: "app_bad"}, {Name: "group"},
			{Name: "wide", Settings: []string{strings.Repeat("x", 100<<10)}}, {Name: strings.Repeat("n", 64)},
		},
		Vault: []backupwork.Saved{
			{Kind: savedPostgres, Name: "app_good", Password: "sealed"}, {Kind: savedPostgres, Name: "app_bad", Password: strings.Repeat("x", 17<<10)},
			{Kind: savedPostgres, Name: "deleted", Password: "sealed"}, {Kind: savedRedis, Name: "cache", Password: "sealed"},
			{Kind: savedRedis, Name: "app_good", Password: "sealed"},
		},
	}
	soundInventory(&in, []string{"cache"}, func(string, ...any) {})
	if !readable(in) {
		t.Fatal("nobody can read the rest")
	}
	if len(in.Databases) != 1 || in.Databases[0].Name != "good" || len(in.Roles) != 3 {
		t.Fatalf("databases %+v, roles %+v", in.Databases, in.Roles)
	}
	if member := in.Roles[0].MemberOf; len(member) != 1 || member[0].Role != "group" {
		t.Errorf("memberships = %+v", member)
	}
	want := []backupwork.Saved{{Kind: savedPostgres, Name: "app_good", Password: "sealed"}, {Kind: savedRedis, Name: "cache", Password: "sealed"}}
	if !slices.Equal(in.Vault, want) {
		t.Errorf("vault = %+v", in.Vault)
	}
	if len(in.Outside) != 5 {
		t.Errorf("outside = %+v", in.Outside)
	}
}

func TestATooLargeInventoryLosesTheTablesOfTheLargest(t *testing.T) {
	in := backupwork.Inventory{}
	for i, tables := range []int{1, 30_000, 15_000, 14_000} { // the second is too large alone, the others together
		name := fmt.Sprintf("d%d", i)
		database := aProject(name, fmt.Sprintf("postgres-%04d.dump", i+1))
		database.Tables = map[string]int64{}
		for n := range tables {
			database.Tables[fmt.Sprintf("public.%01200d", n)] = 1
		}
		in.Databases = append(in.Databases, database)
		in.Roles = append(in.Roles, backupwork.Role{Name: database.Owner})
	}
	soundInventory(&in, nil, func(string, ...any) {})
	var left []int
	for _, database := range in.Databases {
		left = append(left, len(database.Tables))
	}
	if !readable(in) || !slices.Equal(left, []int{1, 0, 0, 14_000}) || in.Databases[1].Tables != nil {
		t.Fatalf("tables left: %v, readable %v", left, readable(in))
	}
}

// A project that gives rights on objects of an extension without end must not stop the
// backups of the whole server.
func TestAFloodOfRightsCostsOnlyWhoMadeIt(t *testing.T) {
	flood := aProject("evil", "postgres-0002.dump")
	flood.Extensions = []backupwork.Extension{{Name: "hstore", Schema: "public", Version: "1.8"}, {Name: "citext", Schema: "public", Version: "1.6"}}
	for i := range 9700 {
		flood.Extensions[0].Grants = append(flood.Extensions[0].Grants, backupwork.ObjectGrant{
			Kind: "FUNCTION", Name: fmt.Sprintf("public.f%d(%s)", i, strings.Repeat("text, ", 550)), Grant: backupwork.Grant{To: "redgres_admin", Right: "EXECUTE"},
		})
	}
	flood.Tables = map[string]int64{"public.t": 1}
	r := testRunner(t, &fakeSource{onDescribe: func(in *backupwork.Inventory) {
		app := aProject("app", "postgres-0001.dump")
		app.Tables = map[string]int64{}
		for i := range 10000 {
			app.Tables[fmt.Sprintf("public.%0100d", i)] = 1
		}
		in.Databases = []backupwork.Database{app, flood}
		in.Roles = []backupwork.Role{{Name: "app_app"}, {Name: "app_evil"}}
	}})
	in := readInventory(t, r, mustRun(t, r).BackupSetID)
	if len(in.Databases) != 2 || len(in.Databases[0].Tables) != 10000 || len(in.Databases[1].Tables) != 1 {
		t.Fatalf("%d databases, outside %+v", len(in.Databases), in.Outside)
	}
	if left := in.Databases[1].Extensions; len(left) != 2 || left[0].Name != "hstore" || left[0].Grants != nil {
		t.Errorf("extensions = %+v", left)
	}
}

func TestAFloodOfDefaultRightsCostsOnlyTheRights(t *testing.T) {
	flood := aProject("evil", "postgres-0001.dump")
	flood.Extensions = []backupwork.Extension{{Name: "hstore", Schema: "public", Version: "1.8"}}
	for i := range 9000 {
		flood.Defaults = append(flood.Defaults, backupwork.DefaultGrant{
			Schema: fmt.Sprintf("s%050d", i), On: "TABLES", Grants: []backupwork.Grant{{To: "app_evil", Right: "SELECT"}},
		})
	}
	in := backupwork.Inventory{Databases: []backupwork.Database{flood}, Roles: []backupwork.Role{{Name: "app_evil"}}}
	var log []string
	soundInventory(&in, nil, func(format string, args ...any) { log = append(log, fmt.Sprintf(format, args...)) })
	if len(in.Databases) != 1 || in.Databases[0].Defaults != nil || len(in.Databases[0].Extensions) != 1 {
		t.Fatalf("%d databases, outside %+v", len(in.Databases), in.Outside)
	}
	if len(log) != 1 || !strings.Contains(log[0], "default rights") {
		t.Errorf("log = %q", log)
	}
}

func TestATooLargeInventoryLosesItsLargestDatabasesAtLast(t *testing.T) {
	in := backupwork.Inventory{Outside: []backupwork.Outside{{Kind: "role", Name: "stranger"}}}
	for i := range 50 {
		name := fmt.Sprintf("d%d", i)
		database := aProject(name, fmt.Sprintf("postgres-%04d.dump", i+1))
		if i%10 != 0 { // each is small enough alone
			rights := make([]backupwork.ObjectGrant, 150-i)
			for i := range rights {
				rights[i] = backupwork.ObjectGrant{Kind: "FUNCTION", Name: strings.Repeat("f", 6000), Grant: backupwork.Grant{Right: "EXECUTE"}}
			}
			database.Extensions = []backupwork.Extension{{Name: "hstore", Schema: "public", Version: "1.8", Grants: rights}}
		}
		in.Databases = append(in.Databases, database)
		in.Roles = append(in.Roles, backupwork.Role{Name: database.Owner})
	}
	soundInventory(&in, nil, func(string, ...any) {})
	var left []string
	for _, database := range in.Databases {
		left = append(left, database.Name)
	}
	if !readable(in) || len(left) < 25 || len(left) == 50 || len(left)+len(in.Outside) != 51 {
		t.Fatalf("readable %v, %d databases and %d outside", readable(in), len(left), len(in.Outside))
	}
	for _, small := range []string{"d0", "d10", "d20", "d30", "d40", "d49"} {
		if !slices.Contains(left, small) {
			t.Errorf("%s had to go for larger ones", small)
		}
	}
	if slices.Contains(left, "d1") {
		t.Error("the largest one is still there")
	}
}

func TestOnlyDatabasesMadeByHandAreOutside(t *testing.T) {
	for _, filled := range []bool{false, true} {
		p := &postgresSource{vaultKey: filepath.Join(t.TempDir(), "none"), dumped: map[string]dumpedDatabase{
			"shop": {rowCounts: "public.t|1\n"}, vaultDatabase: {rowCounts: "public.project_credentials|1\n"}, "postgres": {},
		}}
		p.cluster.Databases = []clusterDatabase{{Name: "shop", Shared: true}, {Name: vaultDatabase}, {Name: "postgres"}, {Name: "legacy"}}
		p.cluster.Skipped = []clusterDatabase{{Name: "closed", Shared: true}, {Name: "closedlegacy"}}
		want := []backupwork.Outside{{Kind: "database", Name: "closedlegacy"}, {Kind: "database", Name: "legacy"}}
		if filled {
			p.dumped["postgres"] = dumpedDatabase{rowCounts: "public.t|0\n"}
			want = slices.Insert(want, 1, backupwork.Outside{Kind: "database", Name: "postgres"})
		}
		var in backupwork.Inventory
		if err := p.describe(&in); err != nil || !slices.Equal(in.Outside, want) {
			t.Errorf("outside = %+v, %v, want %+v", in.Outside, err, want)
		}
	}
}

func TestWithoutItsRolesThereIsNoInventory(t *testing.T) {
	lost := errors.New("psql ended early")
	if err := (&postgresSource{rolesErr: lost}).describe(&backupwork.Inventory{}); !errors.Is(err, lost) {
		t.Fatalf("describe: %v", err)
	}
}

func TestWhatARestoreLeftBesideIsKnownByNumberAndName(t *testing.T) {
	const answer = `{"version":180006,"skipped":[{"name":"closed","oid":16399},{"name":"closed_from_20261225","oid":16402}],"databases":[
{"name":"shop_before_20261225","oid":16400,"bytes":5},{"name":"shop_before_20261224","oid":16401,"bytes":5},{"name":"shop","oid":16403,"bytes":5},{"name":"","oid":16500,"bytes":5}]}`
	names := func(p *postgresSource) (out []string) {
		if err := p.readCluster(answer); err != nil {
			t.Fatal(err)
		}
		for _, database := range slices.Concat(p.cluster.Skipped, p.cluster.Databases) {
			out = append(out, database.Name)
		}
		return out
	}
	kept := []backupwork.Kept{
		{What: backupwork.WhatDatabase, Name: "shop_before_20261225", OID: 16400}, {What: backupwork.WhatDatabase, Name: "closed_from_20261225", OID: 16402},
		{What: backupwork.WhatDatabase, Name: "shop_before_20261224", OID: 16400}, {What: backupwork.WhatDatabase, Name: "shop_from_20261224", OID: 16403},
		{What: backupwork.WhatRedis, OID: 16500},
	}
	if got := names(&postgresSource{kept: func() []backupwork.Kept { return kept }}); !slices.Equal(got, []string{"closed", "shop_before_20261224", "shop", ""}) {
		t.Errorf("databases = %q", got)
	}
	if got := names(&postgresSource{}); len(got) != 6 {
		t.Errorf("without a list: %q", got)
	}
	if err := (&postgresSource{}).readCluster("x"); err == nil {
		t.Error("an answer that is none was taken")
	}
}

func TestTheVaultKeyIsOnlyKnownByItsFingerprint(t *testing.T) {
	path := filepath.Join(t.TempDir(), "key")
	if print, err := vaultFingerprint(path); print != "" || err != nil {
		t.Fatalf("without a key: %q, %v", print, err)
	}
	if err := os.WriteFile(path, []byte("the secret\r\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if print, err := vaultFingerprint(path); err != nil || print != secrets.VaultKeyFingerprint(secrets.DeriveVaultKey("the secret")) {
		t.Fatalf("fingerprint %q, %v", print, err)
	}
	for _, content := range [][]byte{nil, []byte("\n"), bytes.Repeat([]byte("x"), 5000)} {
		if err := os.WriteFile(path, content, 0o600); err != nil {
			t.Fatal(err)
		}
		if print, err := vaultFingerprint(path); err == nil {
			t.Errorf("%d bytes gave %q", len(content), print)
		}
	}
	requireLinux(t)
	if err := errors.Join(os.WriteFile(path, []byte("the secret"), 0o600), os.Chmod(path, 0o640)); err != nil {
		t.Fatal(err)
	}
	if print, err := vaultFingerprint(path); err == nil {
		t.Errorf("a key that others can read gave %q", print)
	}
}

func TestRedisTellsItsUsersButDefault(t *testing.T) {
	r := &redisSource{version: "8.2.9", memory: 5, snapshot: redisadmin.Snapshot{MaxKeys: 7, ACL: []string{"user default on nopass ~* +@all", "user cache on ~c:* +get", "user queue off"}}}
	var in backupwork.Inventory
	if err := r.describe(&in); err != nil {
		t.Fatal(err)
	}
	if in.Redis != "8.2.9" || in.RedisData != (backupwork.RedisData{Keys: 7, Users: 2, UsedBytes: 5}) || !slices.Equal(r.users(), []string{"cache", "queue"}) {
		t.Fatalf("inventory = %+v, users %v", in, r.users())
	}
}

func TestAnInventoryThatCannotBeMadeDoesNotCostTheBackup(t *testing.T) {
	r := testRunner(t, &fakeSource{onDescribe: func(in *backupwork.Inventory) { in.Redis = strings.Repeat("x", 40<<20) }})
	id := mustRun(t, r).BackupSetID
	if _, err := os.Lstat(filepath.Join(r.catalogDir, setsName, id, backupwork.InventoryName)); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("inventory: %v", err)
	}
	if log := r.out.(*bytes.Buffer).String(); !strings.Contains(log, "has no inventory") {
		t.Errorf("nothing says so: %s", log)
	}
}
