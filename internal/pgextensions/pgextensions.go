// Package pgextensions is the fixed list of extensions of PostgreSQL that the console
// offers (ADR-028). The console and the root job read the same list, so a request
// needs nothing but a name from it: never a package, a version, a path or SQL.
//
// What is on the list has a package for PostgreSQL 17, 18 and 19 on all seven
// systems, or is part of PostgreSQL itself, and gives a project no way to the files
// of the server, to the network or to other databases.
package pgextensions

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"

	"github.com/SSujitX/redgres/internal/hostsystem"
)

// PreloadFile is the file in conf.d of the cluster in which the job keeps the
// libraries that PostgreSQL loads at its start. Nothing else is ever in it.
const PreloadFile = "redgres-preload.conf"

// Group is where an extension stands on the page.
type Group string

const (
	Search Group = "search" // finding text and vectors
	Places Group = "places" // maps and coordinates
	Types  Group = "types"  // kinds of values for columns
	Speed  Group = "speed"  // indexes and what queries cost
	Tools  Group = "tools"  // functions for the SQL of an application
)

// Groups is the order on the page.
var Groups = []Group{Search, Places, Types, Speed, Tools}

// Extension is one entry of the list.
type Extension struct {
	// Name is what PostgreSQL calls it, as in CREATE EXTENSION.
	Name  string
	Group Group
	// Preload is the library that PostgreSQL has to load at its start before the
	// extension works. Only libraries that come with PostgreSQL itself may stand here:
	// removing the package of an extension must never keep PostgreSQL from starting. On
	// AlmaLinux they are in the package contrib, which the installer brings.
	Preload string

	// The packages that hold it, with %d for the major version of PostgreSQL. Both are
	// empty for what comes with PostgreSQL itself.
	apt, dnf []string
}

var (
	// Name is the shape of every name on the list. uuid-ossp has the hyphen.
	Name = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,62}$`)

	list = []Extension{
		{Name: "vector", Group: Search, apt: []string{"postgresql-%d-pgvector"}, dnf: []string{"pgvector_%d"}},
		{Name: "pg_trgm", Group: Search},
		{Name: "fuzzystrmatch", Group: Search},
		{Name: "unaccent", Group: Search},
		{Name: "dict_int", Group: Search},

		// The scripts are a package of their own on Ubuntu and Debian. AlmaLinux has a
		// package for every release of PostGIS; 3.7 is the one that all three versions of
		// PostgreSQL have.
		{Name: "postgis", Group: Places, apt: []string{"postgresql-%d-postgis-3", "postgresql-%d-postgis-3-scripts"}, dnf: []string{"postgis37_%d"}},
		{Name: "h3", Group: Places, apt: []string{"postgresql-%d-h3"}, dnf: []string{"h3-pg_%d"}},
		{Name: "cube", Group: Places},

		{Name: "citext", Group: Types},
		{Name: "hstore", Group: Types},
		{Name: "ltree", Group: Types},
		{Name: "intarray", Group: Types},
		{Name: "ip4r", Group: Types, apt: []string{"postgresql-%d-ip4r"}, dnf: []string{"ip4r_%d"}},
		{Name: "isn", Group: Types},
		{Name: "seg", Group: Types},
		{Name: "uuid-ossp", Group: Types},
		{Name: "lo", Group: Types},

		{Name: "btree_gin", Group: Speed},
		{Name: "btree_gist", Group: Speed},
		{Name: "bloom", Group: Speed},
		{Name: "hypopg", Group: Speed, apt: []string{"postgresql-%d-hypopg"}, dnf: []string{"hypopg_%d"}},
		{Name: "pg_stat_statements", Group: Speed, Preload: "pg_stat_statements"},

		{Name: "pgcrypto", Group: Tools},
		{Name: "tablefunc", Group: Tools},
		{Name: "tcn", Group: Tools},
		{Name: "tsm_system_rows", Group: Tools},
		{Name: "tsm_system_time", Group: Tools},
	}
)

// All is the list in the order of the page: by group, the best known first.
func All() []Extension { return slices.Clone(list) }

// Find looks an extension up by its name in SQL.
func Find(name string) (Extension, bool) {
	for _, e := range list {
		if e.Name == name {
			return e, true
		}
	}
	return Extension{}, false
}

// Bundled says that it comes with PostgreSQL itself, so there is nothing to
// install.
func (e Extension) Bundled() bool { return len(e.apt) == 0 && len(e.dnf) == 0 }

// Packages are the packages to ask the package manager for, the one with the
// library first. It is empty for a bundled extension.
func (e Extension) Packages(family hostsystem.Family, major int) []string {
	names := e.apt
	if family == hostsystem.RHEL {
		names = e.dnf
	}
	out := make([]string, 0, len(names))
	for _, name := range names {
		out = append(out, fmt.Sprintf(name, major))
	}
	return out
}

// Control is the file that tells PostgreSQL about the extension. When it is there,
// the extension can be turned on.
func (e Extension) Control(family hostsystem.Family, major int) string {
	if family == hostsystem.RHEL {
		return "/usr/pgsql-" + strconv.Itoa(major) + "/share/extension/" + e.Name + ".control"
	}
	return "/usr/share/postgresql/" + strconv.Itoa(major) + "/extension/" + e.Name + ".control"
}

// Library is the file of Preload.
func (e Extension) Library(family hostsystem.Family, major int) string {
	if e.Preload == "" {
		return ""
	}
	if family == hostsystem.RHEL {
		return "/usr/pgsql-" + strconv.Itoa(major) + "/lib/" + e.Preload + ".so"
	}
	return "/usr/lib/postgresql/" + strconv.Itoa(major) + "/lib/" + e.Preload + ".so"
}

// Package says whether a package of the system belongs to an extension of the list,
// for any version of PostgreSQL that Redgres installs. The clean-up never offers
// such a package.
func Package(family hostsystem.Family, name string) bool {
	for _, e := range list {
		for major := 10; major < 100; major++ {
			if slices.Contains(e.Packages(family, major), name) {
				return true
			}
		}
	}
	return false
}
