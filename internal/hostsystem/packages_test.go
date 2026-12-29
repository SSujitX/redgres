package hostsystem

import (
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
		"postgresql-18-h3", "postgresql-18-cron", "postgresql-18-pg-stat-kcache", "postgresql-18-pgrouting", "postgresql-18-pgrouting-scripts", "postgresql-18-hll", "postgresql-18-old-1", "postgresql-18-old-2"}
	for extension, want := range map[string]string{
		"postgis": "postgresql-18-postgis-3", "postgis_raster": "postgresql-18-postgis-3", "address_standardizer": "postgresql-18-postgis-3",
		"address_standardizer_data_us": "postgresql-18-postgis-3", "h3": "postgresql-18-h3", "h3_postgis": "postgresql-18-h3", "vector": "postgresql-18-pgvector", "pg_cron": "postgresql-18-cron",
		"pg_stat_kcache": "postgresql-18-pg-stat-kcache", "pgrouting": "postgresql-18-pgrouting", "hll": "postgresql-18-hll",
		"old": "", "timescaledb": "", "scripts": "", "plpython3u": "",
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
		// AlmaLinux 9 has the repository CRB turned off, and PostGIS alone needs it.
		{RHEL, "9", []string{"postgis37_19"}, "dnf --enablerepo=crb install postgis37_19"},
		{RHEL, "9", []string{"pgvector_19", "postgis37_19"}, "dnf --enablerepo=crb install pgvector_19 postgis37_19"},
		{RHEL, "9", []string{"postgis36_18"}, "dnf --enablerepo=crb install postgis36_18"},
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
		"citext": "postgresql19-contrib", "hstore": "postgresql19-contrib", "pg_cron": "pg_cron_19"}
	for name, tc := range map[string]struct {
		family       Family
		extensions   []string
		there        []string
		all, unknown []string
		asked        int
	}{
		"parts of what is there already": {RHEL, []string{"postgis_topology", "postgis_raster"}, []string{"pgvector_19", "postgis37_19"}, []string{"pgvector_19", "postgis37_19"}, nil, 2},
		"parts of the same, alone":       {RHEL, []string{"postgis_topology", "postgis_raster"}, nil, []string{"postgis38_19"}, nil, 2},
		"two of contrib, and another":    {RHEL, []string{"citext", "pg_cron", "hstore"}, nil, []string{"postgresql19-contrib", "pg_cron_19"}, nil, 3},
		"one that nobody has":            {RHEL, []string{"anon", "pg_cron", "My Own"}, nil, []string{"pg_cron_19"}, []string{"anon", "My Own"}, 2},
		"only such":                      {RHEL, []string{"anon"}, nil, nil, []string{"anon"}, 1},
		"the names of Debian, once": {Debian, []string{"postgis_topology", "address_standardizer", "pg_cron", "anon"}, []string{"postgresql-19-postgis-3", "postgresql-19-postgis-3-scripts"},
			[]string{"postgresql-19-postgis-3", "postgresql-19-postgis-3-scripts", "postgresql-19-cron"}, []string{"anon"}, 1},
	} {
		asked := 0
		there := slices.Clone(tc.there)
		all, unknown := tc.family.packagesOf(tc.extensions, "19", there, func(program string, args ...string) []string {
			asked++
			if tc.family == Debian {
				return strings.Fields(debian)
			}
			extension := strings.TrimSuffix(filepath.Base(args[len(args)-1]), ".control")
			return strings.Fields(rhel[extension])
		})
		if !slices.Equal(all, tc.all) || !slices.Equal(unknown, tc.unknown) || asked != tc.asked || !slices.Equal(there, tc.there) {
			t.Errorf("%s: %q without %q after %d questions, not %q without %q after %d", name, all, unknown, asked, tc.all, tc.unknown, tc.asked)
		}
	}
}

func TestAForeignNameIsNoPackage(t *testing.T) {
	for _, extension := range []string{"", "-y", "a b", "../../etc/passwd", "a;reboot", "Post", "*"} {
		for _, family := range []Family{Debian, RHEL} {
			if got, unknown := family.ExtensionPackages(t.Context(), []string{extension}, "18", nil); len(got) > 0 || !slices.Equal(unknown, []string{extension}) {
				t.Errorf("%q gives %q without %q", extension, got, unknown)
			}
		}
	}
	if got, unknown := Debian.ExtensionPackages(t.Context(), []string{"postgis"}, "18; reboot", nil); len(got) > 0 || len(unknown) != 1 {
		t.Errorf("a foreign version gives %q", got)
	}
}
