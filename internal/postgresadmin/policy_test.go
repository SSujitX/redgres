package postgresadmin

import (
	"testing"

	"github.com/SSujitX/redgres/internal/config"
)

func TestPolicyDeniesHardCodedAndConfigured(t *testing.T) {
	p := NewPolicy(config.Config{
		PostgresDatabase:           "postgres",
		PostgresUser:               "redgres_console",
		PostgresProtectedDatabases: []string{"ops_extra"},
		PostgresProtectedRoles:     []string{"ops_role"},
	})
	deniedDB := []string{"postgres", "template0", "template1", "database_console_vault", "ops_extra", "redgres_restore_0a1b2c3d"}
	for _, name := range deniedDB {
		if !p.DatabaseDenied(name) {
			t.Fatalf("expected database %q denied", name)
		}
	}
	if p.DatabaseDenied("Postgres") {
		t.Fatal("deny set is case-sensitive")
	}
	deniedOwner := []string{"postgres", "database_console", "onelife_pg_admin", "redgres_console", "ops_role", "pg_signal_backend", "redgres_restore_0a1b2c3d"}
	for _, owner := range deniedOwner {
		if !p.OwnerDenied(owner) {
			t.Fatalf("expected owner %q denied", owner)
		}
	}
	row := func(change func(*CatalogRow)) CatalogRow {
		row := CatalogRow{Name: "project_a", Owner: "project_a_role", AllowConn: true}
		change(&row)
		return row
	}
	for name, tc := range map[string]struct {
		row  CatalogRow
		want bool
	}{
		"project":                          {row(func(*CatalogRow) {}), true},
		"closed":                           {row(func(r *CatalogRow) { r.AllowConn = false }), false},
		"template of a project":            {row(func(r *CatalogRow) { r.IsTemplate = true }), true},
		"template of a superuser":          {row(func(r *CatalogRow) { r.IsTemplate, r.OwnerIsSuperuser = true, true }), false},
		"template1 given to a project":     {row(func(r *CatalogRow) { r.Name, r.IsTemplate = "template1", true }), false},
		"template of the administrator":    {row(func(r *CatalogRow) { r.Owner, r.IsTemplate = "redgres_console", true }), false},
		"on its way out of a backup":       {row(func(r *CatalogRow) { r.Name = "redgres_restore_0a1b2c3d" }), false},
		"template in the configured names": {row(func(r *CatalogRow) { r.Name, r.IsTemplate = "ops_extra", true }), false},
	} {
		if got := p.Manageable(tc.row); got != tc.want {
			t.Errorf("%s: manageable = %v", name, got)
		}
	}
}
