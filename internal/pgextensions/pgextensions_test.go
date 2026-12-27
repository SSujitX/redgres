package pgextensions

import (
	"slices"
	"strings"
	"testing"

	"github.com/SSujitX/redgres/internal/hostsystem"
)

func TestTheListIsSound(t *testing.T) {
	seen := map[string]bool{}
	for _, e := range All() {
		if !Name.MatchString(e.Name) || seen[e.Name] {
			t.Errorf("%q is no name, or stands twice", e.Name)
		}
		seen[e.Name] = true
		if !slices.Contains(Groups, e.Group) {
			t.Errorf("%s has no group of the page", e.Name)
		}
		if (len(e.apt) == 0) != (len(e.dnf) == 0) {
			t.Errorf("%s has a package for one family only", e.Name)
		}
		// A library whose package can be removed would keep PostgreSQL from starting.
		if e.Preload != "" && !e.Bundled() {
			t.Errorf("%s is loaded at the start and does not come with PostgreSQL", e.Name)
		}
		for _, family := range []hostsystem.Family{hostsystem.Debian, hostsystem.RHEL} {
			for _, name := range e.Packages(family, 19) {
				if !strings.Contains(name, "19") || strings.ContainsAny(name, "% =*") {
					t.Errorf("%s: %q is no package for PostgreSQL 19", e.Name, name)
				}
				if !Package(family, name) {
					t.Errorf("%s: %q is not known as a package of the list", e.Name, name)
				}
			}
		}
	}
	if _, found := Find("vector"); !found {
		t.Error("vector is missing")
	}
}

// What reaches out of a database is never offered (ADR-028, point 2).
func TestWhatIsLeftOut(t *testing.T) {
	for _, name := range []string{"dblink", "postgres_fdw", "file_fdw", "http", "pg_net", "plpython3u", "plperlu", "pageinspect", "pg_surgery", "adminpack", "pg_cron", "timescaledb", "plpgsql", ""} {
		if _, found := Find(name); found {
			t.Errorf("%q is on the list", name)
		}
	}
}

func TestNamesAndPlaces(t *testing.T) {
	vector, _ := Find("vector")
	postgis, _ := Find("postgis")
	trgm, _ := Find("pg_trgm")
	statements, _ := Find("pg_stat_statements")
	for _, c := range []struct{ got, want any }{
		{vector.Packages(hostsystem.Debian, 19), []string{"postgresql-19-pgvector"}},
		{vector.Packages(hostsystem.RHEL, 18), []string{"pgvector_18"}},
		{postgis.Packages(hostsystem.Debian, 17), []string{"postgresql-17-postgis-3", "postgresql-17-postgis-3-scripts"}},
		{postgis.Packages(hostsystem.RHEL, 19), []string{"postgis37_19"}},
		{trgm.Packages(hostsystem.Debian, 19), []string{}},
		{vector.Bundled(), false},
		{trgm.Bundled(), true},
		{vector.Control(hostsystem.Debian, 19), "/usr/share/postgresql/19/extension/vector.control"},
		{vector.Control(hostsystem.RHEL, 18), "/usr/pgsql-18/share/extension/vector.control"},
		{statements.Library(hostsystem.Debian, 19), "/usr/lib/postgresql/19/lib/pg_stat_statements.so"},
		{statements.Library(hostsystem.RHEL, 17), "/usr/pgsql-17/lib/pg_stat_statements.so"},
		{vector.Library(hostsystem.Debian, 19), ""},
		{Package(hostsystem.RHEL, "pgvector_18"), true},
		{Package(hostsystem.Debian, "pgvector_18"), false},
		{Package(hostsystem.Debian, "postgresql-18"), false},
		{Package(hostsystem.RHEL, "postgresql18-server"), false},
	} {
		got, isList := c.got.([]string)
		if want, _ := c.want.([]string); isList {
			if !slices.Equal(got, want) {
				t.Errorf("got %v, want %v", got, want)
			}
		} else if c.got != c.want {
			t.Errorf("got %v, want %v", c.got, c.want)
		}
	}
}
