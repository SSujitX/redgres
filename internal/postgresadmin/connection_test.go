package postgresadmin

import (
	"context"
	"maps"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
)

func TestMaskedProjectConnectionURLBothPorts(t *testing.T) {
	direct, err := MaskedProjectConnectionURL("db.example.com", "5432", "project_a_role", "project_a")
	if err != nil {
		t.Fatal(err)
	}
	if direct != "postgresql://project_a_role:********@db.example.com:5432/project_a?sslmode=require" {
		t.Fatalf("direct = %q", direct)
	}
	pooled, err := MaskedProjectConnectionURL("db.example.com", "6432", "project_a_role", "project_a")
	if err != nil {
		t.Fatal(err)
	}
	if pooled != "postgresql://project_a_role:********@db.example.com:6432/project_a?sslmode=require" {
		t.Fatalf("pooled = %q", pooled)
	}
	if !strings.Contains(direct, "********") || !strings.Contains(pooled, "********") {
		t.Fatal("password slot must be eight asterisks")
	}
	if strings.Contains(direct, "sslmode=prefer") || strings.Contains(pooled, "sslmode=prefer") {
		t.Fatal("must hardcode sslmode=require, not prefer")
	}
}

func TestMaskedProjectConnectionURLEncodesOwner(t *testing.T) {
	got, err := MaskedProjectConnectionURL("db.example.com", "5432", "app/user:name", "project_a")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got, "app%2Fuser%3Aname") {
		t.Fatalf("owner encoding = %q", got)
	}
	if strings.Contains(got, "app/user:name") {
		t.Fatalf("owner must be percent-encoded: %q", got)
	}
	spaced, err := MaskedProjectConnectionURL("db.example.com", "5432", "app user", "project_a")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(spaced, "app%20user") {
		t.Fatalf("space encoding = %q", spaced)
	}
	if strings.Contains(spaced, "app+user") {
		t.Fatalf("space must be %%20 not +: %q", spaced)
	}
}

func TestMaskedProjectConnectionURLNeverCopiesAdminHost(t *testing.T) {
	got, err := MaskedProjectConnectionURL("db.example.com", "5432", "project_a_role", "project_a")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(got, "10.0.0.1") {
		t.Fatalf("must not copy admin host: %q", got)
	}
}

func TestMaskedProjectConnectionURLRequiresHostAndPort(t *testing.T) {
	if _, err := MaskedProjectConnectionURL("", "5432", "project_a_role", "project_a"); err == nil {
		t.Fatal("expected missing host to fail")
	}
	if _, err := MaskedProjectConnectionURL("db.example.com", "", "project_a_role", "project_a"); err == nil {
		t.Fatal("expected missing port to fail")
	}
	if _, err := MaskedProjectConnectionURL("  ", "5432", "project_a_role", "project_a"); err == nil {
		t.Fatal("expected whitespace host to fail")
	}
	if _, err := MaskedProjectConnectionURL("db.example.com", "  ", "project_a_role", "project_a"); err == nil {
		t.Fatal("expected whitespace port to fail")
	}
}

func TestProjectConnectionURLEncodesPassword(t *testing.T) {
	got, err := ProjectConnectionURL("db.example.com", "5432", "project_a_role", "p@ss:word/x", "project_a")
	if err != nil {
		t.Fatal(err)
	}
	want := "postgresql://project_a_role:p%40ss%3Aword%2Fx@db.example.com:5432/project_a?sslmode=require"
	if got != want {
		t.Fatalf("url = %q want %q", got, want)
	}
	if strings.Contains(got, "10.0.0.1") {
		t.Fatalf("must not copy admin host: %q", got)
	}
}

func TestProjectConnectionURLRequiresHostAndPort(t *testing.T) {
	if _, err := ProjectConnectionURL("", "5432", "project_a_role", "secret", "project_a"); err == nil {
		t.Fatal("expected missing host to fail")
	}
	if _, err := ProjectConnectionURL("db.example.com", "", "project_a_role", "secret", "project_a"); err == nil {
		t.Fatal("expected missing port to fail")
	}
}

// The owner of a database can give it defaults. None of them may decide how the
// administrator works there.
func TestSessionsIgnoreTheDefaultsOfTheDatabase(t *testing.T) {
	pool, err := pgxpool.New(context.Background(), "postgres://admin@127.0.0.1:1/postgres?search_path=pg_catalog")
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	catalog := PoolCatalog{pool: pool}
	if path, ok := catalog.targetConfig("app").RuntimeParams["search_path"]; ok {
		t.Errorf("a project works with the search path %q of the console and not with its own", path)
	}
	project := map[string]string{
		"local_preload_libraries": "", "transaction_timeout": "0", "idle_session_timeout": "0", "idle_in_transaction_session_timeout": "0",
	}
	administrator := maps.Clone(project)
	maps.Copy(administrator, map[string]string{
		"role": "none", "quote_all_identifiers": "off", "statement_timeout": "0", "lock_timeout": "0",
		"default_transaction_read_only": "off", "search_path": tableSearchPath,
	})
	for name, want := range map[string]struct {
		got, want map[string]string
	}{
		"project":       {catalog.targetConfig("app").RuntimeParams, project},
		"administrator": {catalog.administratorConfig("app").RuntimeParams, administrator},
	} {
		for key, value := range want.want {
			if got, ok := want.got[key]; !ok || got != value {
				t.Errorf("%s: %s = %q, sent %v, want %q", name, key, got, ok, value)
			}
		}
	}
}
