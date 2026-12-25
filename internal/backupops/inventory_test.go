package backupops

import (
	"bytes"
	"errors"
	"fmt"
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
func (f *fakeSource) describe(in *backupwork.Inventory) {
	if f.onDescribe != nil {
		f.onDescribe(in)
	}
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
	for i, tables := range []int{1, 300_000, 150_000, 120_000} { // the second is too large alone, the others together
		name := fmt.Sprintf("d%d", i)
		database := aProject(name, fmt.Sprintf("postgres-%04d.dump", i+1))
		database.Tables = map[string]int64{}
		for n := range tables {
			database.Tables[fmt.Sprintf("public.%0120d", n)] = 1
		}
		in.Databases = append(in.Databases, database)
		in.Roles = append(in.Roles, backupwork.Role{Name: database.Owner})
	}
	soundInventory(&in, nil, func(string, ...any) {})
	var left []int
	for _, database := range in.Databases {
		left = append(left, len(database.Tables))
	}
	if !readable(in) || !slices.Equal(left, []int{1, 0, 0, 120_000}) || in.Databases[1].Tables != nil {
		t.Fatalf("tables left: %v, readable %v", left, readable(in))
	}
}

func TestOnlyDatabasesMadeByHandAreOutside(t *testing.T) {
	p := &postgresSource{}
	p.nameOutside(clusterDatabase{Name: "shop", Shared: true}, "public.t|1\n")
	p.nameOutside(clusterDatabase{Name: vaultDatabase}, "public.project_credentials|1\n")
	p.nameOutside(clusterDatabase{Name: "postgres"}, "")
	if len(p.outside) != 0 {
		t.Fatalf("outside = %+v", p.outside)
	}
	p.nameOutside(clusterDatabase{Name: "postgres"}, "public.t|0\n")
	p.nameOutside(clusterDatabase{Name: "legacy"}, "")
	if want := []backupwork.Outside{{Kind: "database", Name: "postgres"}, {Kind: "database", Name: "legacy"}}; !slices.Equal(p.outside, want) {
		t.Fatalf("outside = %+v", p.outside)
	}
}

func TestWhatARestoreLeftBesideIsKnownByNumberAndName(t *testing.T) {
	kept := []backupwork.Kept{
		{What: backupwork.WhatDatabase, Name: "shop_before_20261225", OID: 16400}, {What: backupwork.WhatRedis, OID: 16500},
	}
	for database, want := range map[clusterDatabase]bool{
		{Name: "shop_before_20261225", OID: 16400}: true,
		{Name: "shop_before_20261225", OID: 16401}: false,
		{Name: "shop", OID: 16400}:                 false,
		{Name: "", OID: 16500}:                     false,
	} {
		if database.isKept(kept) != want {
			t.Errorf("%+v: left out = %v", database, !want)
		}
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
}

func TestRedisTellsItsUsersButDefault(t *testing.T) {
	r := &redisSource{version: "8.2.9", memory: 5, snapshot: redisadmin.Snapshot{MaxKeys: 7, ACL: []string{"user default on nopass ~* +@all", "user cache on ~c:* +get", "user queue off"}}}
	var in backupwork.Inventory
	r.describe(&in)
	if in.Redis != "8.2.9" || in.RedisData != (backupwork.RedisData{Keys: 7, Users: 2, UsedBytes: 5}) || !slices.Equal(r.users(), []string{"cache", "queue"}) {
		t.Fatalf("inventory = %+v, users %v", in, r.users())
	}
}

func TestABackupWithoutAnInventoryIsNotMade(t *testing.T) {
	r := testRunner(t, &fakeSource{onDescribe: func(in *backupwork.Inventory) { in.Redis = strings.Repeat("x", 40<<20) }})
	if err := r.run(t.Context()); !errors.Is(err, backupwork.ErrInventory) {
		t.Fatalf("run: %v", err)
	}
	if names := setNames(t, r); len(names) != 0 {
		t.Fatalf("sets = %v", names)
	}
}
