package backupops

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/SSujitX/redgres/internal/backup"
	"github.com/SSujitX/redgres/internal/backupwork"
	"github.com/SSujitX/redgres/internal/secrets"
)

// TestLiveInventory compares the inventory of a real backup with what was set up in
// the cluster, by projects that go to the limits of what they may do.
func TestLiveInventory(t *testing.T) {
	r, sql, out := liveBackup(t)
	key := filepath.Join(t.TempDir(), "key")
	if err := os.WriteFile(key, []byte("a secret of the vault\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	const hex8 = "redgres_restore_0a1b2c3d"
	sql("postgres", `
DO $$ BEGIN CREATE ROLE redgres_admin; EXCEPTION WHEN duplicate_object THEN END $$;
ALTER ROLE redgres_admin LOGIN CREATEDB CREATEROLE;
SET password_encryption = 'scram-sha-256';
SET ROLE redgres_admin;
CREATE ROLE inv_shop LOGIN PASSWORD 'one' CONNECTION LIMIT 7 VALID UNTIL '2030-01-02 03:04:05+00';
CREATE ROLE "inv Reader" NOLOGIN NOINHERIT;
GRANT inv_shop TO redgres_admin WITH INHERIT TRUE, SET TRUE;
GRANT "inv Reader" TO inv_shop WITH INHERIT FALSE, SET TRUE;
COMMENT ON ROLE inv_shop IS 'the shop';
ALTER ROLE inv_shop SET work_mem = '8MB';
RESET ROLE;
CREATE ROLE inv_wide CREATEDB LOGIN; GRANT inv_wide TO redgres_admin;
CREATE ROLE inv_stranger LOGIN;
CREATE ROLE inv_old LOGIN; GRANT inv_old TO redgres_admin; UPDATE pg_authid SET rolpassword = 'md5' || md5('oldinv_old') WHERE rolname = 'inv_old';
CREATE ROLE `+hex8+` LOGIN;
CREATE DATABASE inv_shop OWNER inv_shop TEMPLATE template0 ENCODING 'UTF8' LOCALE_PROVIDER icu ICU_LOCALE 'de-DE' LOCALE 'C';
CREATE DATABASE "inv ""Odd""" OWNER inv_old TEMPLATE template0 ENCODING 'UTF8' LOCALE_PROVIDER builtin BUILTIN_LOCALE 'C.UTF-8' LOCALE 'C';
CREATE DATABASE inv_wide OWNER inv_wide;
CREATE DATABASE inv_legacy OWNER inv_stranger;
CREATE DATABASE inv_closed OWNER inv_shop ALLOW_CONNECTIONS false;
CREATE DATABASE inv_shop_before_20261225 OWNER redgres_admin;
CREATE DATABASE `+hex8+`;
CREATE DATABASE `+hex8+`x;
COMMENT ON DATABASE inv_shop IS 'orders';
ALTER DATABASE inv_shop CONNECTION LIMIT 20;
ALTER DATABASE inv_shop SET statement_timeout = '30s';
ALTER ROLE inv_shop IN DATABASE inv_shop SET search_path = app, public;
REVOKE ALL ON DATABASE inv_shop FROM PUBLIC;
GRANT CONNECT ON DATABASE inv_shop TO "inv Reader" WITH GRANT OPTION;`)
	t.Cleanup(func() {
		sql("postgres", `DROP TABLE IF EXISTS mine; DROP DATABASE inv_shop; DROP DATABASE "inv ""Odd"""; DROP DATABASE inv_wide; DROP DATABASE inv_legacy; DROP DATABASE inv_closed;
DROP DATABASE inv_shop_before_20261225; DROP DATABASE `+hex8+`; DROP DATABASE `+hex8+`x; DROP DATABASE IF EXISTS database_console_vault;
DROP ROLE inv_shop, "inv Reader", inv_wide, inv_stranger, inv_old, `+hex8+`;`)
	})
	sql("inv_shop", `
CREATE EXTENSION postgres_fdw; CREATE EXTENSION hstore; CREATE EXTENSION pg_stat_statements;
GRANT USAGE ON FOREIGN DATA WRAPPER postgres_fdw TO inv_shop;
REVOKE ALL ON pg_stat_statements FROM PUBLIC; GRANT SELECT ON pg_stat_statements TO "inv Reader";
GRANT EXECUTE ON FUNCTION postgres_fdw_disconnect(text) TO inv_shop;
SET ROLE inv_shop;
CREATE SCHEMA app;
ALTER DEFAULT PRIVILEGES IN SCHEMA app GRANT SELECT ON TABLES TO "inv Reader";
ALTER DEFAULT PRIVILEGES REVOKE EXECUTE ON FUNCTIONS FROM PUBLIC;
CREATE TABLE app.t (id int); INSERT INTO app.t SELECT generate_series(1, 100001);
CREATE TABLE app."a|1
b" (id int); INSERT INTO app."a|1
b" VALUES (1), (2);
CREATE VIEW app.v AS SELECT 1;`)
	sql(`inv "Odd"`, `GRANT ALL ON SCHEMA public TO inv_old`)
	sql("postgres", `CREATE DATABASE database_console_vault OWNER redgres_admin;`)
	sql("database_console_vault", `SET ROLE redgres_admin;
CREATE SCHEMA own; GRANT ALL ON SCHEMA own TO redgres_admin;
CREATE TABLE project_credentials (role_name text PRIMARY KEY, encrypted_password text NOT NULL, updated_at timestamptz NOT NULL DEFAULT now());
CREATE TABLE redis_credentials (username text PRIMARY KEY, encrypted_password text NOT NULL, updated_at timestamptz NOT NULL DEFAULT now());
INSERT INTO project_credentials VALUES ('inv_shop', 'gAAAA,"x"
y'), ('inv_stranger', 'gAAAB'), ('nobody', 'gAAAC');
INSERT INTO redis_credentials VALUES ('cache', 'gAAAD');`)

	source := r.sources[0].(*postgresSource)
	source.vaultKey = key
	var err error
	if r.owner, err = lookupAccount(appOSUser); err != nil {
		t.Fatal(err)
	}
	if _, err := source.prepare(t.Context()); err != nil {
		t.Fatal(err)
	}
	oid, err := source.query(t.Context(), postgresSocketDir, "postgres", "SELECT oid FROM pg_database WHERE datname = 'inv_shop_before_20261225';")
	if err != nil {
		t.Fatal(err)
	}
	number, err := strconv.ParseUint(strings.TrimSpace(oid), 10, 32)
	if err != nil {
		t.Fatal(err)
	}
	source.kept = func() []backupwork.Kept {
		return []backupwork.Kept{{What: backupwork.WhatDatabase, Name: "inv_shop_before_20261225", OID: uint32(number)}}
	}

	err = r.run(t.Context())
	wantFailure(t, r, err, backup.FailurePostgresBackup) // inv_closed
	manifest := loadCurrent(t, r)
	in := readInventory(t, r, manifest.BackupSetID)
	raw, _ := json.MarshalIndent(in, "", " ")
	t.Logf("%v\n%s\n%s", err, out, raw)

	var names []string
	for _, database := range in.Databases {
		names = append(names, database.Name)
	}
	if !slices.Equal(names, []string{"inv_shop", `inv "Odd"`}) {
		t.Fatalf("databases = %q", names)
	}
	shop, odd := in.Databases[0], in.Databases[1]
	if shop.Owner != "inv_shop" || shop.Encoding != "UTF8" || shop.Provider != "icu" || shop.Locale != "de-DE" || shop.Collate != "C" ||
		shop.ConnectionLimit != 20 || shop.Comment != "orders" || shop.Bytes < 1<<20 {
		t.Errorf("shop = %+v", shop)
	}
	if odd.Provider != "builtin" || odd.Locale != "C.UTF-8" || odd.ConnectionLimit != -1 || len(odd.Tables) != 0 || odd.Tables == nil {
		t.Errorf("odd = %+v", odd)
	}
	wantJSON(t, "tables", shop.Tables, map[string]int64{"app.t": 100000, "app.\"a|1\nb\"": 2})
	wantJSON(t, "settings", shop.Settings, []backupwork.Settings{
		{Values: []string{"statement_timeout=30s"}}, {Role: "inv_shop", Values: []string{"search_path=app, public"}},
	})
	for _, want := range []backupwork.Grant{{To: "inv Reader", Right: "CONNECT", Grantable: true}, {To: "inv_shop", Right: "CREATE"}} {
		if !slices.Contains(shop.Grants, want) {
			t.Errorf("grants %+v lack %+v", shop.Grants, want)
		}
	}
	if slices.ContainsFunc(shop.Grants, func(g backupwork.Grant) bool { return g.To == "" }) {
		t.Errorf("grants = %+v", shop.Grants)
	}
	wantJSON(t, "default rights", shop.Defaults[1], backupwork.DefaultGrant{Schema: "", On: "FUNCTIONS", Grants: []backupwork.Grant{{To: "inv_shop", Right: "EXECUTE"}}})
	if d := shop.Defaults[0]; d.Schema != "app" || d.On != "TABLES" || !slices.Contains(d.Grants, backupwork.Grant{To: "inv Reader", Right: "SELECT"}) {
		t.Errorf("default rights = %+v", d)
	}
	trusted := map[string]bool{}
	for _, extension := range shop.Extensions {
		trusted[extension.Name] = extension.Trusted
	}
	wantJSON(t, "extensions", trusted, map[string]bool{"postgres_fdw": false, "hstore": true, "pg_stat_statements": false})
	fdw := []backupwork.ObjectGrant{
		{Kind: "FOREIGN DATA WRAPPER", Name: "postgres_fdw", Grant: backupwork.Grant{To: "inv_shop", Right: "USAGE"}},
		{Kind: "FUNCTION", Name: "public.postgres_fdw_disconnect(text)", Grant: backupwork.Grant{To: "inv_shop", Right: "EXECUTE"}},
	}
	got := slices.Clone(shop.Extensions[0].Grants)
	slices.SortFunc(got, func(a, b backupwork.ObjectGrant) int { return strings.Compare(a.Kind+b.Kind, b.Kind+a.Kind) })
	wantJSON(t, "rights on postgres_fdw", got, fdw)
	wantJSON(t, "rights on hstore", len(shop.Extensions[1].Grants), 0)
	wantJSON(t, "rights on pg_stat_statements", shop.Extensions[2].Grants, []backupwork.ObjectGrant{
		{Kind: "TABLE", Name: "public.pg_stat_statements", Grant: backupwork.Grant{To: "inv Reader", Right: "SELECT"}},
	})

	roles := map[string]backupwork.Role{}
	for _, role := range in.Roles {
		roles[role.Name] = role
	}
	role := roles["inv_shop"]
	if len(roles) != 3 || !role.Login || !role.Inherit || role.ConnectionLimit != 7 || !strings.HasPrefix(role.Verifier, "SCRAM-SHA-256$") || role.Comment != "the shop" ||
		role.ValidUntil.Unix() != 1893553445 || !slices.Equal(role.Settings, []string{"work_mem=8MB"}) {
		t.Errorf("roles = %+v", in.Roles)
	}
	wantJSON(t, "memberships", role.MemberOf, []backupwork.Member{{Role: "inv Reader", Set: true}})
	if reader := roles["inv Reader"]; reader.Login || reader.Inherit || reader.Verifier != "" || !reader.ValidUntil.IsZero() {
		t.Errorf("reader = %+v", reader)
	}
	if old := roles["inv_old"]; old.Verifier != "" || old.Name == "" {
		t.Errorf("a password that is not SCRAM: %+v", old)
	}
	if want := secrets.VaultKeyFingerprint(secrets.DeriveVaultKey("a secret of the vault")); in.VaultKey != want {
		t.Errorf("vault key = %q", in.VaultKey)
	}
	wantJSON(t, "vault", in.Vault, []backupwork.Saved{{Kind: savedPostgres, Name: "inv_shop", Password: "gAAAA,\"x\"\ny"}})
	wantJSON(t, "missing", in.Missing, []backupwork.Forgotten{{Name: "inv_closed", Reason: backup.ReasonNoConnections}})
	outside := map[string]bool{}
	for _, thing := range in.Outside {
		outside[thing.Kind+" "+thing.Name] = true
	}
	for _, want := range []string{"database inv_legacy", "database inv_wide", "database " + hex8 + "x", "role inv_wide", "role inv_stranger"} {
		if !outside[want] {
			t.Errorf("outside lacks %s: %+v", want, in.Outside)
		}
		delete(outside, want)
	}
	for thing := range outside {
		if strings.Contains(thing, "inv") || strings.Contains(thing, "redgres") || strings.Contains(thing, "vault") || strings.Contains(thing, "database postgres") {
			t.Errorf("outside names %s", thing)
		}
	}
	for _, artifact := range manifest.Artifacts {
		if artifact.Name == hex8 || artifact.Name == "inv_shop_before_20261225" {
			t.Errorf("%s is in the backup", artifact.Name)
		}
	}
	// inv_wide is not in the inventory, but the console can drop it.
	wantOwners(t, r, manifest, "inv_shop", `inv "Odd"`, "inv_wide")
}

// TestLiveFloodOfRights lets one project add functions to an extension and give rights
// on them without end. The 36 MB that this takes cost only the project itself.
func TestLiveFloodOfRights(t *testing.T) {
	r, sql, out := liveBackup(t)
	sql("postgres", `
DO $$ BEGIN CREATE ROLE redgres_admin; EXCEPTION WHEN duplicate_object THEN END $$;
ALTER ROLE redgres_admin LOGIN CREATEDB CREATEROLE;
CREATE ROLE flood_evil; CREATE ROLE flood_honest; GRANT flood_evil, flood_honest TO redgres_admin;
CREATE DATABASE flood_evil OWNER flood_evil; CREATE DATABASE flood_honest OWNER flood_honest;`)
	t.Cleanup(func() {
		sql("postgres", `DROP DATABASE flood_evil; DROP DATABASE flood_honest; DROP ROLE flood_evil, flood_honest;`)
	})
	sql("flood_honest", `SET ROLE flood_honest; CREATE SCHEMA app; CREATE TABLE app.t AS SELECT generate_series(1, 5) AS id;`)
	sql("flood_evil", `SET ROLE flood_evil; CREATE EXTENSION hstore;
SELECT repeat('x', 60) AS long \gset
CREATE SCHEMA :long; CREATE DOMAIN :long.:long AS int;
SELECT 'CREATE FUNCTION ' || f || ' RETURNS int LANGUAGE sql RETURN 1', 'ALTER EXTENSION hstore ADD FUNCTION ' || f, 'GRANT EXECUTE ON FUNCTION ' || f || ' TO redgres_admin'
FROM generate_series(1, 3000) i, LATERAL (SELECT format('%s.f%s(%s)', :'long', i, repeat(:'long' || '.' || :'long' || ', ', 99) || 'int') AS f) \gexec`)

	err := r.run(t.Context())
	t.Logf("%v\n%s", err, out)
	sets := setNames(t, r)
	if len(sets) != 1 {
		t.Fatalf("sets = %v", sets)
	}
	in := readInventory(t, r, sets[0])
	if len(in.Databases) != 2 {
		t.Fatalf("outside = %+v", in.Outside)
	}
	evil, honest := in.Databases[0], in.Databases[1]
	if evil.Name != "flood_evil" || len(evil.Extensions) != 1 || evil.Extensions[0].Grants != nil {
		t.Errorf("evil = %+v", evil)
	}
	wantJSON(t, "tables", honest.Tables, map[string]int64{"app.t": 5})
	if !strings.Contains(out.String(), `the rights on extensions in "flood_evil" are too many`) {
		t.Error("the log does not say what is missing")
	}
	for _, database := range loadStatus(t, r).LastBackup.FailedDatabases {
		if database.Name != "flood_evil" {
			t.Errorf("%s failed: %s", database.Name, database.Reason)
		}
	}
}

func wantJSON(t *testing.T, what string, got, want any) {
	t.Helper()
	a, err1 := json.Marshal(got)
	b, err2 := json.Marshal(want)
	if errors.Join(err1, err2) != nil || string(a) != string(b) {
		t.Errorf("%s = %s, want %s", what, a, b)
	}
}

// wantOwners checks who may read what: the web process only what it can read from the
// services too, and of the dumps these.
func wantOwners(t *testing.T, r *runner, manifest backup.Manifest, databases ...string) {
	t.Helper()
	dir := filepath.Join(r.catalogDir, setsName, manifest.BackupSetID)
	theirs := map[string]bool{manifestName: true, backupwork.InventoryName: true, "redis.rdb": true, "redis-users.acl": true, "redgres.sqlite": true}
	for _, artifact := range manifest.Artifacts {
		if slices.Contains(databases, artifact.Name) {
			theirs[filepath.Base(artifact.Path)] = true
		}
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		info, err := entry.Info()
		if err != nil || info.Mode().Perm() != 0o600 || info.Mode().Type() != fs.FileMode(0) {
			t.Fatalf("%s: %v, %v", entry.Name(), info, err)
		}
		if want := map[bool]int{true: r.owner.uid, false: 0}[theirs[entry.Name()]]; ownerOf(info) != want {
			t.Errorf("%s belongs to %d, not to %d", entry.Name(), ownerOf(info), want)
		}
	}
}
