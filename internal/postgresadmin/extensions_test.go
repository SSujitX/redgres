package postgresadmin

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/SSujitX/redgres/internal/config"
)

func extensionCatalog() *MemoryCatalog {
	return &MemoryCatalog{
		VersionNum: 190001,
		Rows: []CatalogRow{
			{Name: "storefront", Owner: "app_storefront", AllowConn: true},
			{Name: "analytics", Owner: "app_analytics", AllowConn: true},
			{Name: "ops_extra", Owner: "app_ops", AllowConn: true},
			{Name: "postgres", Owner: "postgres", AllowConn: true, OwnerIsSuperuser: true},
			{Name: "template1", Owner: "postgres", AllowConn: true, IsTemplate: true, OwnerIsSuperuser: true},
			{Name: "closed", Owner: "app_closed"},
		},
		Offered: map[string]string{"vector": "0.8.1", "pg_trgm": "1.6", "dblink": "1.2"},
		// The package of vector was updated since it was turned on in storefront.
		ExtensionsOn: map[string][]ExtensionOn{
			"storefront": {{"vector", "0.8.0"}, {"timescaledb", "2.24.0"}, {"pg_trgm", "1.6"}},
			"ops_extra":  {{"vector", "0.8.1"}},
			"postgres":   {{"vector", "0.8.1"}},
		},
	}
}

func extensionService(catalog Catalog) *Service {
	return NewService(catalog, NewPolicy(config.Config{PostgresDatabase: "postgres", PostgresUser: "redgres_admin", PostgresProtectedDatabases: []string{"ops_extra"}}))
}

func TestExtensionsAsksOnlyTheProjectDatabases(t *testing.T) {
	catalog := extensionCatalog()
	got, err := extensionService(catalog).Extensions(t.Context(), []string{"vector", "pg_trgm", "postgis"})
	if err != nil {
		t.Fatal(err)
	}
	// Only what was asked for, and only what the server has.
	if !maps.Equal(got.Offered, map[string]string{"vector": "0.8.1", "pg_trgm": "1.6"}) {
		t.Fatalf("offered = %v", got.Offered)
	}
	want := []DatabaseExtensions{
		{Name: "analytics", Known: true, On: []ExtensionOn{}},
		{Name: "storefront", Known: true, On: []ExtensionOn{{"pg_trgm", "1.6"}, {"timescaledb", "2.24.0"}, {"vector", "0.8.0"}}},
	}
	if got.Cut || !slices.EqualFunc(got.Databases, want, func(a, b DatabaseExtensions) bool {
		return a.Name == b.Name && a.Known == b.Known && a.On != nil && slices.Equal(a.On, b.On)
	}) {
		t.Fatalf("databases = %+v", got.Databases)
	}
	// The administrator never signs in to a database of the server for this.
	slices.Sort(catalog.ExtensionsInCalls)
	if !slices.Equal(catalog.ExtensionsInCalls, []string{"analytics", "storefront"}) {
		t.Fatalf("asked %q", catalog.ExtensionsInCalls)
	}
}

func TestExtensionsLeavesASlowDatabaseUnknown(t *testing.T) {
	catalog := extensionCatalog()
	catalog.ExtensionsSlow = []string{"analytics"}
	svc := extensionService(catalog)
	svc.extensionWait = 20 * time.Millisecond
	began := time.Now()
	got, err := svc.Extensions(t.Context(), []string{"vector"})
	if err != nil || len(got.Databases) != 2 {
		t.Fatalf("%+v %v", got, err)
	}
	if slow, next := got.Databases[0], got.Databases[1]; slow.Name != "analytics" || slow.Known || slow.On != nil || !next.Known || len(next.On) != 3 {
		t.Fatalf("databases = %+v", got.Databases)
	}
	if took := time.Since(began); took > extensionsFirstWait {
		t.Fatalf("it waited %s for one database", took)
	}
}

// When the time of the whole look is over, nothing more is asked.
func TestExtensionsStopsWhenItsTimeIsOver(t *testing.T) {
	catalog := extensionCatalog()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	got, err := extensionService(catalog).Extensions(ctx, []string{"vector"})
	if err != nil || len(got.Databases) != 2 || got.Databases[0].Known || got.Databases[1].Known || len(catalog.ExtensionsInCalls) != 0 {
		t.Fatalf("%+v %v, asked %q", got, err, catalog.ExtensionsInCalls)
	}
}

func TestExtensionsAsksFiveHundredDatabasesAtMost(t *testing.T) {
	catalog := &MemoryCatalog{VersionNum: 190001}
	for i := range ExtensionDatabases + 3 {
		catalog.Rows = append(catalog.Rows, CatalogRow{Name: fmt.Sprintf("shop_%03d", ExtensionDatabases+2-i), Owner: "app", AllowConn: true})
	}
	got, err := extensionService(catalog).Extensions(t.Context(), nil)
	if err != nil || !got.Cut || len(got.Databases) != ExtensionDatabases || len(catalog.ExtensionsInCalls) != ExtensionDatabases {
		t.Fatalf("%d databases, cut %v, %d asked, %v", len(got.Databases), got.Cut, len(catalog.ExtensionsInCalls), err)
	}
	if first, last := got.Databases[0].Name, got.Databases[ExtensionDatabases-1].Name; first != "shop_000" || last != "shop_499" {
		t.Fatalf("%s to %s", first, last)
	}
}

func TestExtensionsWithoutPostgreSQL(t *testing.T) {
	for name, catalog := range map[string]*MemoryCatalog{
		"nothing answers":        {Err: errors.New("refused")},
		"the list does not come": {Rows: extensionCatalog().Rows, OfferedErr: errors.New("refused")},
	} {
		_, err := extensionService(catalog).Extensions(t.Context(), []string{"vector"})
		if !errors.Is(err, ErrUnavailable) || len(catalog.ExtensionsInCalls) != 0 {
			t.Errorf("%s: %v, asked %q", name, err, catalog.ExtensionsInCalls)
		}
	}
	if _, err := extensionService(&MemoryCatalog{Err: errors.New("refused")}).OfferedExtension(t.Context(), "vector"); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("err = %v", err)
	}
	if _, err := NewService(nil, Policy{}).Extensions(t.Context(), nil); !errors.Is(err, ErrNotConfigured) {
		t.Fatalf("err = %v", err)
	}
	var none *Service
	if _, err := none.OfferedExtension(t.Context(), "vector"); !errors.Is(err, ErrNotConfigured) {
		t.Fatalf("err = %v", err)
	}
	if _, err := none.Extensions(t.Context(), nil); !errors.Is(err, ErrNotConfigured) {
		t.Fatalf("err = %v", err)
	}
}

// A name reaches PostgreSQL as a value, or as the database of the sign-in.
func TestExtensionStatementsHoldNoNames(t *testing.T) {
	if !strings.Contains(offeredExtensionsSQL, "ANY($1::pg_catalog.text[])") || strings.Contains(extensionsInSQL, "$") {
		t.Fatal("the statements changed")
	}
	for _, statement := range []string{offeredExtensionsSQL, extensionsInSQL} {
		for _, word := range []string{"vector", "postgis", "CREATE", "DROP", "ALTER", "INSERT", "UPDATE", "DELETE", ";"} {
			if strings.Contains(statement, word) {
				t.Errorf("%q is in %s", word, statement)
			}
		}
	}
	if _, err := (PoolCatalog{}).OfferedExtensions(t.Context(), []string{"vector"}); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("err = %v", err)
	}
	if _, err := (PoolCatalog{}).ExtensionsIn(t.Context(), "storefront"); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("err = %v", err)
	}
}
