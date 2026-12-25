package postgresadmin

import (
	"errors"
	"maps"
	"os"
	"path/filepath"
	"testing"

	"github.com/SSujitX/redgres/internal/config"
)

func TestProjectsNamesEveryDatabaseAndKnowsWhichAreManaged(t *testing.T) {
	policy := NewPolicy(config.Config{PostgresProtectedDatabases: []string{"ops_extra"}})
	svc := NewService(&MemoryCatalog{VersionNum: 180007, Rows: []CatalogRow{
		{Name: "storefront", Owner: "app_storefront", AllowConn: true},
		{Name: "ops_extra", Owner: "app_ops", AllowConn: true},
		{Name: "postgres", Owner: "postgres", AllowConn: true},
	}}, policy)
	got, err := svc.Projects(t.Context())
	if err != nil || got.Version != 180007 || !maps.Equal(got.Databases, map[string]bool{"storefront": true, "ops_extra": false, "postgres": false}) {
		t.Fatalf("%+v %v", got, err)
	}
	if _, err := NewService(&MemoryCatalog{Err: errors.New("refused")}, policy).Projects(t.Context()); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("err = %v", err)
	}
	if _, err := NewService(nil, policy).Projects(t.Context()); !errors.Is(err, ErrNotConfigured) {
		t.Fatalf("err = %v", err)
	}
}

func TestVaultKeyFileIsTheWholeFile(t *testing.T) {
	if key, err := VaultKeyFile(config.Config{}); key != nil || err != nil {
		t.Fatalf("without a vault: %q %v", key, err)
	}
	path := filepath.Join(t.TempDir(), "vault")
	if _, err := VaultKeyFile(config.Config{LegacyVaultSecretFile: path}); err == nil {
		t.Fatal("a missing key is no key")
	}
	if err := os.WriteFile(path, []byte(" key \r\n\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if key, err := VaultKeyFile(config.Config{LegacyVaultSecretFile: path}); err != nil || string(key) != " key \r\n\n" {
		t.Fatalf("%q %v", key, err)
	}
}
