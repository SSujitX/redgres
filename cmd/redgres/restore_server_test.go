package main

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/SSujitX/redgres/internal/hostsystem"
	"github.com/SSujitX/redgres/internal/pgextensions"
	"github.com/SSujitX/redgres/internal/release"
)

func TestThePackageOfAnOfferedExtensionComesFromTheFixedList(t *testing.T) {
	for _, tc := range []struct {
		family     hostsystem.Family
		system     string
		extensions string
		major      string
		want       string
	}{
		{hostsystem.Debian, "24", "vector", "18", "apt-get install postgresql-18-pgvector"},
		{hostsystem.RHEL, "9", "vector", "17", "dnf install pgvector_17"},
		// The scripts of PostGIS are a package of their own on Ubuntu and Debian, which a
		// guess by the name did not find.
		{hostsystem.Debian, "24", "postgis", "19", "apt-get install postgresql-19-postgis-3 postgresql-19-postgis-3-scripts"},
		{hostsystem.RHEL, "10", "postgis", "19", "dnf install postgis37_19"},
		{hostsystem.Debian, "12", "h3", "19", "apt-get install postgresql-19-h3"},
		{hostsystem.RHEL, "9", "h3", "18", "dnf install h3-pg_18"},
		{hostsystem.Debian, "22", "ip4r", "17", "apt-get install postgresql-17-ip4r"},
		{hostsystem.RHEL, "10", "hypopg", "19", "dnf install hypopg_19"},
		// All of them in one command, and with CRB where PostGIS is among them on AlmaLinux 9.
		{hostsystem.RHEL, "9", "vector postgis", "19", "dnf --enablerepo=crb install pgvector_19 postgis37_19"},
		{hostsystem.RHEL, "10", "vector postgis", "19", "dnf install pgvector_19 postgis37_19"},
		{hostsystem.RHEL, "9", "vector h3 ip4r hypopg", "19", "dnf install pgvector_19 h3-pg_19 ip4r_19 hypopg_19"},
		{hostsystem.Debian, "26", "postgis vector postgis", "19", "apt-get install postgresql-19-postgis-3 postgresql-19-postgis-3-scripts postgresql-19-pgvector"},
	} {
		// No list of the server is asked for these, so this needs no apt and no dnf.
		if got, unknown, unanswered := installExtensions(t.Context(), tc.family, tc.system, strings.Fields(tc.extensions), tc.major); got != tc.want || len(unknown)+len(unanswered) > 0 {
			t.Errorf("%s for PostgreSQL %s on %s %s: %q without %q and %q, want %q", tc.extensions, tc.major, tc.family, tc.system, got, unknown, unanswered, tc.want)
		}
	}
	// One without a package does not take the command for the others away.
	if got, unknown, unanswered := installExtensions(t.Context(), hostsystem.RHEL, "9", []string{"My Own", "postgis"}, "19"); got != "dnf --enablerepo=crb install postgis37_19" || !slices.Equal(unknown, []string{"My Own"}) || len(unanswered) > 0 {
		t.Errorf("%q without %q and %q", got, unknown, unanswered)
	}
	// Neither do package lists that do not answer, and that is not the same as no package.
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if got, unknown, unanswered := installExtensions(ctx, hostsystem.RHEL, "9", []string{"My Own", "postgis_topology", "postgis"}, "19"); got != "dnf --enablerepo=crb install postgis37_19" || !slices.Equal(unknown, []string{"My Own"}) || !slices.Equal(unanswered, []string{"postgis_topology"}) {
		t.Errorf("%q without %q and %q", got, unknown, unanswered)
	}
	// Every extension on the list that has packages gets a command on every system and
	// for every version that Redgres installs. The others get none from the list.
	for _, x := range pgextensions.All() {
		for _, family := range []hostsystem.Family{hostsystem.Debian, hostsystem.RHEL} {
			for _, major := range release.PostgreSQLMajors {
				names := offeredPackages(family, x.Name, strconv.Itoa(major))
				if x.Bundled() != (len(names) == 0) || !slices.Equal(names, x.Packages(family, major)) {
					t.Errorf("%s for PostgreSQL %d on %s: the fixed list says %q", x.Name, major, family, names)
				}
				if !x.Bundled() && family.InstallPackages("9", names...) == "" {
					t.Errorf("%s for PostgreSQL %d on %s has no command: %q", x.Name, major, family, names)
				}
			}
		}
	}
}

func TestTheListsOfTheServerSayWhatTheFixedListDoesNot(t *testing.T) {
	for name, tc := range map[string]struct{ extension, major string }{
		"an extension that comes with PostgreSQL":   {"citext", "18"},
		"one that needs a library at the start":     {"pg_stat_statements", "19"},
		"one that the console does not offer":       {"pg_cron", "18"},
		"a part of PostGIS that is not on the list": {"postgis_topology", "18"},
		"a version that Redgres does not install":   {"vector", "16"},
		"a version of the far future":               {"vector", "190"},
		"no version":                                {"vector", ""},
		"a version with a command behind it":        {"vector", "18; reboot"},
		"no name":                                   {"", "18"},
		"a name with a command behind it":           {"vector; reboot", "18"},
	} {
		for _, family := range []hostsystem.Family{hostsystem.Debian, hostsystem.RHEL} {
			if names := offeredPackages(family, tc.extension, tc.major); len(names) > 0 {
				t.Errorf("%s on %s: the fixed list says %q", name, family, names)
			}
		}
	}
	// What is no name of an extension or no version gets no command from either.
	for _, tc := range [][2]string{{"vector; reboot", "18"}, {"vector", "18; reboot"}, {"-y", "18"}, {"", "18"}, {"../../etc/passwd", "18"}, {"vector", ""}} {
		for _, family := range []hostsystem.Family{hostsystem.Debian, hostsystem.RHEL} {
			if got, unknown, unanswered := installExtensions(t.Context(), family, "9", []string{tc[0]}, tc[1]); got != "" || !slices.Equal(unknown, []string{tc[0]}) || len(unanswered) > 0 {
				t.Errorf("%q for %q on %s gives %q without %q and %q", tc[0], tc[1], family, got, unknown, unanswered)
			}
		}
	}
}
