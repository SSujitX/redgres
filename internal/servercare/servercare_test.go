package servercare

import (
	"testing"
	"time"
)

func TestValidate(t *testing.T) {
	const id = "0123456789abcdef0123456789abcdef"
	at := time.Unix(1, 0)
	good := []Request{
		{Action: Check},
		{Action: Reboot},
		{Action: Update, Plan: id, Scope: SecurityOnly},
		{Action: Update, Plan: id, Scope: AllUpdates, Databases: true},
		{Action: Clean, Plan: id, Parts: []Part{PartPackages, PartDownloads}},
		{Action: Restart, Service: ServiceRedis},
		{Action: Upgrade, Version: "1.10.0"},
		{Action: ExtensionInstall, Extension: "vector", Plan: id},
		{Action: ExtensionOn, Extension: "uuid-ossp", Database: "shop"},
		{Action: ExtensionOff, Extension: "postgis", Database: "_a9"},
		{Action: ExtensionLoad, Extension: "pg_stat_statements"},
	}
	for _, r := range good {
		r.ID, r.At = id, at
		if err := r.Validate(); err != nil {
			t.Errorf("%+v: %v", r, err)
		}
	}
	bad := []Request{
		{},
		{Action: "purge"},
		{Action: Check, Plan: id},
		{Action: Check, Databases: true},
		{Action: Check, Parts: []Part{}},
		{Action: Reboot, Service: ServiceRedis},
		{Action: Update, Plan: id},
		{Action: Update, Scope: AllUpdates},
		{Action: Update, Plan: id, Scope: "everything"},
		{Action: Update, Plan: id, Scope: AllUpdates, Version: "1.0.0"},
		{Action: Clean, Plan: id},
		{Action: Clean, Parts: []Part{PartPackages}},
		{Action: Clean, Plan: id, Parts: []Part{"logs"}},
		{Action: Clean, Plan: id, Parts: []Part{PartPackages, PartPackages}},
		{Action: Restart},
		{Action: Restart, Service: "ssh"},
		{Action: Restart, Service: "redis; reboot"},
		{Action: Upgrade},
		{Action: Upgrade, Version: "1.2.3-dev"},
		{Action: Upgrade, Version: "v1.2.3"},
		{Action: Upgrade, Version: "1.2.3\n"},
		// Only what is on the list, and never a package, a version or SQL.
		{Action: ExtensionInstall, Extension: "vector"},
		{Action: ExtensionInstall, Plan: id},
		{Action: ExtensionInstall, Extension: "postgresql-19-pgvector", Plan: id},
		{Action: ExtensionInstall, Extension: "dblink", Plan: id},
		{Action: ExtensionInstall, Extension: "pg_trgm", Plan: id}, // comes with PostgreSQL
		{Action: ExtensionInstall, Extension: "vector", Plan: id, Database: "shop"},
		{Action: ExtensionInstall, Extension: "vector", Plan: id, Databases: true},
		{Action: ExtensionOn, Extension: "vector"},
		{Action: ExtensionOn, Database: "shop"},
		{Action: ExtensionOn, Extension: "file_fdw", Database: "shop"},
		{Action: ExtensionOn, Extension: "vector", Database: "shop\"; DROP DATABASE shop; --"},
		{Action: ExtensionOn, Extension: "vector", Database: "sh op"},
		{Action: ExtensionOn, Extension: "vector", Database: "9shop"},
		{Action: ExtensionOn, Extension: "vector", Database: "shop", Plan: id},
		{Action: ExtensionOff, Extension: "Vector", Database: "shop"},
		{Action: ExtensionOff, Extension: "vector", Database: ""},
		{Action: ExtensionOff, Extension: "vector", Database: "shop", Service: ServicePostgreSQL},
		{Action: ExtensionLoad},
		{Action: ExtensionLoad, Extension: "vector"}, // needs no library at the start
		{Action: ExtensionLoad, Extension: "pg_cron"},
		{Action: ExtensionLoad, Extension: "pg_stat_statements", Database: "shop"},
		{Action: Restart, Service: ServiceRedis, Extension: "vector"},
		{Action: Check, Database: "shop"},
	}
	for _, r := range bad {
		r.ID, r.At = id, at
		if r.Validate() == nil {
			t.Errorf("%+v was let through", r)
		}
	}
	for _, r := range []Request{{Action: Check, At: at}, {Action: Check, ID: id}, {Action: Check, ID: "../" + id[3:], At: at}} {
		if r.Validate() == nil {
			t.Errorf("%+v was let through", r)
		}
	}
}
