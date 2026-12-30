package postgresadmin

import (
	"strings"

	"github.com/SSujitX/redgres/internal/backupwork"
	"github.com/SSujitX/redgres/internal/config"
)

var hardcodedProtectedDatabases = []string{
	"postgres",
	"template0",
	"template1",
	"database_console_vault",
}

var hardcodedProtectedRoles = []string{
	"postgres",
	"database_console",
	"onelife_pg_admin",
	"pg_database_owner",
	"pg_read_all_data",
	"pg_write_all_data",
}

type Policy struct {
	databases map[string]struct{}
	roles     map[string]struct{}
	adminUser string
}

func NewPolicy(cfg config.Config) Policy {
	databases := setOf(hardcodedProtectedDatabases)
	addAll(databases, cfg.PostgresProtectedDatabases)
	if cfg.PostgresDatabase != "" {
		databases[cfg.PostgresDatabase] = struct{}{}
	}
	roles := setOf(hardcodedProtectedRoles)
	addAll(roles, cfg.PostgresProtectedRoles)
	if cfg.PostgresUser != "" {
		roles[cfg.PostgresUser] = struct{}{}
	}
	return Policy{databases: databases, roles: roles, adminUser: cfg.PostgresUser}
}

func (p Policy) AdminUser() string {
	return p.adminUser
}

// DatabaseDenied also covers what a restore makes for itself. Until it is complete it
// is nobody's project.
func (p Policy) DatabaseDenied(name string) bool {
	if strings.HasPrefix(name, backupwork.RestoreDatabasePrefix) {
		return true
	}
	_, ok := p.databases[name]
	return ok
}

func (p Policy) OwnerDenied(owner string) bool {
	if strings.HasPrefix(owner, "pg_") || strings.HasPrefix(owner, backupwork.RestoreRolePrefix) {
		return true
	}
	_, ok := p.roles[owner]
	return ok
}

// NewDatabaseDenied and NewOwnerDenied are for a name that somebody wants to give. They
// refuse a protected one in capitals too: PostgreSQL reads Postgres without quotes as
// postgres. A database that has such a name already stays a project.
func (p Policy) NewDatabaseDenied(name string) bool {
	return p.DatabaseDenied(strings.ToLower(name)) || inOtherCase(p.databases, name)
}

func (p Policy) NewOwnerDenied(owner string) bool {
	return p.OwnerDenied(strings.ToLower(owner)) || inOtherCase(p.roles, owner)
}

func inOtherCase(names map[string]struct{}, name string) bool {
	for denied := range names {
		if strings.EqualFold(denied, name) {
			return true
		}
	}
	return false
}

// Manageable reports a project database. A template of a superuser belongs to the
// server. Any other one is the mark of its owner, who could otherwise hide the
// database from the console with it.
func (p Policy) Manageable(row CatalogRow) bool {
	if !row.AllowConn || (row.IsTemplate && row.OwnerIsSuperuser) {
		return false
	}
	return !p.DatabaseDenied(row.Name) && !p.OwnerDenied(row.Owner)
}

func setOf(values []string) map[string]struct{} {
	out := make(map[string]struct{}, len(values))
	addAll(out, values)
	return out
}

func addAll(dst map[string]struct{}, values []string) {
	for _, value := range values {
		if value != "" {
			dst[value] = struct{}{}
		}
	}
}
