package servercare

import (
	"encoding/json"
	"strconv"
	"strings"
	"testing"
	"time"
)

// many are names of databases as long as PostgreSQL allows, all of one character but for
// their number.
func many(n int, of string) []string {
	list := make([]string, n)
	for i := range list {
		list[i] = "d" + strconv.Itoa(1000+i) + strings.Repeat(of, 58)
	}
	return list
}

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
		{Action: ExtensionUpdate, Extension: "vector", Version: "1.0.0", Targets: []string{"shop"}},
		{Action: ExtensionUpdate, Extension: "pg_trgm", Version: "1.6", Targets: []string{"shop", "_a9", "Shop"}},
		{Action: ExtensionUpdate, Extension: "postgis", Version: "3.7.0rc1", Targets: many(MaxTargets, "x")},
		// A database that was made by hand or came from another server.
		{Action: ExtensionOn, Extension: "vector", Database: "my-shop"},
		{Action: ExtensionOff, Extension: "vector", Database: "shop.example.com"},
		{Action: ExtensionUpdate, Extension: "vector", Version: "1.0.0", Targets: []string{"shop", "my-shop", "4images", "My Shop", `Café "x"`, "sh'op", `a\b`, "магазин"}},
		// JSON writes this one with six characters.
		{Action: ExtensionUpdate, Extension: "vector", Version: "1.0.0", Targets: many(MaxTargets, "&")},
	}
	for _, r := range good {
		r.ID, r.At = id, at
		if err := r.Validate(); err != nil {
			t.Errorf("%+v: %v", r, err)
		}
		// The job does not read a longer one.
		if body, err := json.Marshal(r); err != nil || len(body) > MaxRequest {
			t.Errorf("%s has %d bytes: %v", r.Action, len(body), err)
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
		{Action: ExtensionOn, Extension: "vector", Database: "shop\n"},
		{Action: ExtensionOn, Extension: "vector", Database: "sh\x00op"},
		{Action: ExtensionOn, Extension: "vector", Database: "sh\xffop"},
		{Action: ExtensionOn, Extension: "vector", Database: "shop\u202egnp"}, // would be read backwards
		{Action: ExtensionOn, Extension: "vector", Database: "postgresql://a:b@c/d"},
		{Action: ExtensionOn, Extension: "vector", Database: strings.Repeat("x", 64)},
		{Action: ExtensionOn, Extension: "vector", Database: strings.Repeat("é", 32)}, // 64 bytes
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
		{Action: Check, Targets: []string{}},
		{Action: ExtensionUpdate, Extension: "vector", Version: "1.0.0"},
		{Action: ExtensionUpdate, Extension: "vector", Version: "1.0.0", Targets: []string{}},
		{Action: ExtensionUpdate, Extension: "vector", Version: "1.0.0", Targets: many(MaxTargets+1, "x")},
		{Action: ExtensionUpdate, Extension: "vector", Version: "1.0.0", Targets: []string{"shop", "shop"}},
		{Action: ExtensionUpdate, Extension: "vector", Version: "1.0.0", Targets: []string{"shop", ""}},
		{Action: ExtensionUpdate, Extension: "vector", Version: "1.0.0", Targets: []string{"shop", "sh\top"}},
		{Action: ExtensionUpdate, Extension: "vector", Version: "1.0.0", Database: "shop"},
		{Action: ExtensionUpdate, Extension: "vector", Version: "1.0.0", Targets: []string{"shop"}, Database: "shop"},
		{Action: ExtensionUpdate, Extension: "vector", Version: "1.0.0", Targets: []string{"shop"}, Databases: true},
		{Action: ExtensionUpdate, Extension: "vector", Targets: []string{"shop"}},
		{Action: ExtensionUpdate, Extension: "postgis_raster", Version: "3.7.1", Targets: []string{"shop"}},
		{Action: ExtensionUpdate, Version: "1.0.0", Targets: []string{"shop"}},
		// A step on the way of an update of PostGIS, and no version.
		{Action: ExtensionUpdate, Extension: "postgis", Version: "ANY", Targets: []string{"shop"}},
		{Action: ExtensionUpdate, Extension: "vector", Version: "1.0.0'; SELECT 1; --", Targets: []string{"shop"}},
		{Action: ExtensionUpdate, Extension: "vector", Version: "1.0.0\n", Targets: []string{"shop"}},
		{Action: ExtensionUpdate, Extension: "vector", Version: "1" + strings.Repeat(".0", 16), Targets: []string{"shop"}},
		{Action: ExtensionOn, Extension: "vector", Database: "shop", Version: "1.0.0"},
		{Action: ExtensionOn, Extension: "vector", Targets: []string{"shop"}},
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
