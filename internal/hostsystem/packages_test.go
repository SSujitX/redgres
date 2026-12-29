package hostsystem

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestTitleAndRelease(t *testing.T) {
	for release, want := range map[string][2]string{
		"ID=ubuntu\nVERSION_ID=\"24.04\"\n":       {"Ubuntu 24.04", "24"},
		"VERSION_ID=\"12\"\nID=debian\n":          {"Debian 12", "12"},
		"ID=\"almalinux\"\nVERSION_ID=\"9.7\"\n":  {"AlmaLinux 9.7", "9"},
		"ID=\"almalinux\"\nVERSION_ID=\"10.1\"\n": {"AlmaLinux 10.1", "10"},
		"ID=other\n":                        {"other", ""},
		"NAME=\"Ubuntu\"\nID_LIKE=debian\n": {"", ""},
	} {
		root := t.TempDir()
		if err := os.MkdirAll(filepath.Join(root, "etc"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, "etc", "os-release"), []byte(release), 0o644); err != nil {
			t.Fatal(err)
		}
		if got := [2]string{Title(root), Release(root)}; got != want {
			t.Errorf("%q is called %q, not %q", release, got, want)
		}
	}
}

func TestThePackageOfAnExtension(t *testing.T) {
	lists := []string{"postgresql-18-postgis-3", "postgresql-18-postgis-3-scripts", "postgresql-18-postgis-3-dbgsym", "postgresql-18-pgvector", "postgresql-18-pgvector-dbgsym",
		"postgresql-18-h3", "postgresql-18-cron", "postgresql-18-pg-stat-kcache", "postgresql-18-pgrouting", "postgresql-18-pgrouting-scripts", "postgresql-18-hll", "postgresql-18-ogr-fdw", "postgresql-18-old-1", "postgresql-18-old-2"}
	for extension, want := range map[string]string{
		"postgis": "postgresql-18-postgis-3", "postgis_raster": "postgresql-18-postgis-3", "address_standardizer": "postgresql-18-postgis-3",
		"address_standardizer_data_us": "postgresql-18-postgis-3", "postgis_topology": "postgresql-18-postgis-3", "postgis_tiger_geocoder": "postgresql-18-postgis-3", "postgis_sfcgal": "postgresql-18-postgis-3",
		"h3": "postgresql-18-h3", "h3_postgis": "postgresql-18-h3", "vector": "postgresql-18-pgvector", "pg_cron": "postgresql-18-cron",
		"pg_stat_kcache": "postgresql-18-pg-stat-kcache", "pgrouting": "postgresql-18-pgrouting", "hll": "postgresql-18-hll", "ogr_fdw": "postgresql-18-ogr-fdw",
		"old": "", "timescaledb": "", "scripts": "", "plpython3u": "",
		// Those of a project, whose names only begin like a known one.
		"address_book": "", "postgis_mine": "", "h3_mine": "", "address": "",
	} {
		if got := debianPackage(lists, "postgresql-18-", extension); got != want {
			t.Errorf("%s is in %q, not in %q", extension, got, want)
		}
	}
	if got := newestOf([]string{"postgis36_18", "postgis35_18", "postgis9_18"}); got != "postgis36_18" {
		t.Errorf("the newest is %q", got)
	}
}

func TestPackagesByTheirNamesAreOneCommand(t *testing.T) {
	for _, tc := range []struct {
		family  Family
		release string
		names   []string
		want    string
	}{
		{Debian, "24", []string{"postgresql-19-pgvector"}, "apt-get install postgresql-19-pgvector"},
		{Debian, "13", []string{"postgresql-18-postgis-3", "postgresql-18-postgis-3-scripts"}, "apt-get install postgresql-18-postgis-3 postgresql-18-postgis-3-scripts"},
		// AlmaLinux 9 has the repository CRB turned off, and what uses GDAL needs it.
		{RHEL, "9", []string{"postgis37_19"}, "dnf --enablerepo=crb install postgis37_19"},
		{RHEL, "9", []string{"pgvector_19", "postgis37_19"}, "dnf --enablerepo=crb install pgvector_19 postgis37_19"},
		{RHEL, "9", []string{"postgis36_18"}, "dnf --enablerepo=crb install postgis36_18"},
		{RHEL, "9", []string{"ogr_fdw_19"}, "dnf --enablerepo=crb install ogr_fdw_19"},
		{RHEL, "10", []string{"ogr_fdw_19"}, "dnf install ogr_fdw_19"},
		{RHEL, "9", []string{"mysql_fdw_19"}, "dnf install mysql_fdw_19"},
		{RHEL, "9", []string{"pgvector_19"}, "dnf install pgvector_19"},
		{RHEL, "9", []string{"pgvector_19", "h3-pg_19", "ip4r_19", "hypopg_19", "postgresql19-contrib"}, "dnf install pgvector_19 h3-pg_19 ip4r_19 hypopg_19 postgresql19-contrib"},
		{RHEL, "10", []string{"pgvector_19", "postgis37_19"}, "dnf install pgvector_19 postgis37_19"},
		{RHEL, "", []string{"postgis37_19"}, "dnf install postgis37_19"},
		{RHEL, "10", []string{"h3-pg_17"}, "dnf install h3-pg_17"},
		{Debian, "9", []string{"postgresql-19-postgis-3"}, "apt-get install postgresql-19-postgis-3"},
		{Debian, "24", nil, ""},
		{RHEL, "9", []string{}, ""},
		// One name that is none takes the whole command away.
		{Debian, "24", []string{"postgresql-18-pgvector", ""}, ""},
		{Debian, "24", []string{"postgresql-18-pgvector", "-y"}, ""},
		{RHEL, "9", []string{"pgvector_18; reboot"}, ""},
		{RHEL, "9", []string{"postgis37_18", "a b"}, ""},
		{Debian, "24", []string{"Postgresql-18-pgvector"}, ""},
		{Debian, "24", []string{"../../etc/passwd"}, ""},
	} {
		if got := tc.family.InstallPackages(tc.release, tc.names...); got != tc.want {
			t.Errorf("%s %s installs %q with %q, not with %q", tc.family, tc.release, tc.names, got, tc.want)
		}
	}
}

// One package can hold several extensions, and then it is named once.
func TestThePackagesOfSeveralExtensions(t *testing.T) {
	debian := "postgresql-19-postgis-3 postgresql-19-postgis-3-scripts postgresql-19-pgvector postgresql-19-cron"
	rhel := map[string]string{"postgis_topology": "postgis36_19 postgis37_19 postgis38_19", "postgis_raster": "postgis36_19 postgis37_19 postgis38_19",
		"postgis_tiger_geocoder": "postgis35_19 postgis36_19", "citext": "postgresql19-contrib", "hstore": "postgresql19-contrib", "pg_cron": "pg_cron_19"}
	for name, tc := range map[string]struct {
		family       Family
		extensions   []string
		there        []string
		all, unknown []string
		asked        int
	}{
		"parts of what is there already": {RHEL, []string{"postgis_topology", "postgis_raster"}, []string{"pgvector_19", "postgis37_19"}, []string{"pgvector_19", "postgis37_19"}, nil, 2},
		"parts of the same, alone":       {RHEL, []string{"postgis_topology", "postgis_raster"}, nil, []string{"postgis38_19"}, nil, 2},
		// Two releases of PostGIS cannot be installed together, so the older one is not named.
		"a part that only another release has": {RHEL, []string{"postgis_tiger_geocoder", "pg_cron"}, []string{"pgvector_19", "postgis37_19"}, []string{"pgvector_19", "postgis37_19", "pg_cron_19"}, []string{"postgis_tiger_geocoder"}, 2},
		"the same with that release":           {RHEL, []string{"postgis_tiger_geocoder"}, []string{"postgis36_19"}, []string{"postgis36_19"}, nil, 1},
		"the same alone":                       {RHEL, []string{"postgis_tiger_geocoder"}, []string{"pgvector_19"}, []string{"pgvector_19", "postgis36_19"}, nil, 1},
		"two of contrib, and another":          {RHEL, []string{"citext", "pg_cron", "hstore"}, nil, []string{"postgresql19-contrib", "pg_cron_19"}, nil, 3},
		"one that nobody has":                  {RHEL, []string{"anon", "pg_cron", "My Own"}, nil, []string{"pg_cron_19"}, []string{"anon", "My Own"}, 2},
		"only such":                            {RHEL, []string{"anon"}, nil, nil, []string{"anon"}, 1},
		"the names of Debian, once": {Debian, []string{"postgis_topology", "address_standardizer", "pg_cron", "anon"}, []string{"postgresql-19-postgis-3", "postgresql-19-postgis-3-scripts"},
			[]string{"postgresql-19-postgis-3", "postgresql-19-postgis-3-scripts", "postgresql-19-cron"}, []string{"anon"}, 1},
	} {
		asked := 0
		there := slices.Clone(tc.there)
		all, unknown, unanswered := tc.family.packagesOf(tc.extensions, "19", there, func(program string, args ...string) ([]string, error) {
			asked++
			if tc.family == Debian {
				return strings.Fields(debian), nil
			}
			extension := strings.TrimSuffix(filepath.Base(args[len(args)-1]), ".control")
			return strings.Fields(rhel[extension]), nil
		})
		if !slices.Equal(all, tc.all) || !slices.Equal(unknown, tc.unknown) || len(unanswered) > 0 || asked != tc.asked || !slices.Equal(there, tc.there) {
			t.Errorf("%s: %q without %q and %q after %d questions, not %q without %q after %d", name, all, unknown, unanswered, asked, tc.all, tc.unknown, tc.asked)
		}
	}
}

// A question that fails says nothing about the extension, and the next would wait as long.
func TestListsThatDoNotAnswerAreNoAnswer(t *testing.T) {
	broken := errors.New("signal: killed")
	for name, tc := range map[string]struct {
		family                   Family
		good                     int // questions that are answered before
		all, unknown, unanswered []string
	}{
		"dnf, from the first on": {RHEL, 0, []string{"postgis37_19"}, []string{"My Own"}, []string{"pg_cron", "postgis_topology", "hll"}},
		"dnf, after one":         {RHEL, 1, []string{"postgis37_19", "pg_cron_19"}, []string{"My Own"}, []string{"postgis_topology", "hll"}},
		"apt":                    {Debian, 0, []string{"postgis37_19"}, []string{"My Own"}, []string{"pg_cron", "postgis_topology", "hll"}},
	} {
		asked := 0
		all, unknown, unanswered := tc.family.packagesOf([]string{"pg_cron", "postgis_topology", "My Own", "hll"}, "19", []string{"postgis37_19"}, func(string, ...string) ([]string, error) {
			if asked++; asked <= tc.good {
				return []string{"pg_cron_19"}, nil
			}
			return []string{"half_an_answer"}, broken
		})
		if !slices.Equal(all, tc.all) || !slices.Equal(unknown, tc.unknown) || !slices.Equal(unanswered, tc.unanswered) || asked != tc.good+1 {
			t.Errorf("%s: %q without %q and %q after %d questions", name, all, unknown, unanswered, asked)
		}
	}
	// The same from a program that is not here, or was stopped.
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	for _, family := range []Family{Debian, RHEL} {
		if all, unknown, unanswered := family.ExtensionPackages(ctx, []string{"pg_cron"}, "19", nil); len(all) > 0 || len(unknown) > 0 || !slices.Equal(unanswered, []string{"pg_cron"}) {
			t.Errorf("%s: %q without %q and %q", family, all, unknown, unanswered)
		}
	}
}

func TestAForeignNameIsNoPackage(t *testing.T) {
	for _, extension := range []string{"", "-y", "a b", "../../etc/passwd", "a;reboot", "Post", "*"} {
		for _, family := range []Family{Debian, RHEL} {
			if got, unknown, unanswered := family.ExtensionPackages(t.Context(), []string{extension}, "18", nil); len(got) > 0 || len(unanswered) > 0 || !slices.Equal(unknown, []string{extension}) {
				t.Errorf("%q gives %q without %q and %q", extension, got, unknown, unanswered)
			}
		}
	}
	if got, unknown, unanswered := Debian.ExtensionPackages(t.Context(), []string{"postgis"}, "18; reboot", nil); len(got) > 0 || len(unknown) != 1 || len(unanswered) > 0 {
		t.Errorf("a foreign version gives %q", got)
	}
}
