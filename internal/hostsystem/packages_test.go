package hostsystem

import (
	"os"
	"path/filepath"
	"testing"
)

func TestTitle(t *testing.T) {
	for release, want := range map[string]string{
		"ID=ubuntu\nVERSION_ID=\"24.04\"\n":      "Ubuntu 24.04",
		"VERSION_ID=\"12\"\nID=debian\n":         "Debian 12",
		"ID=\"almalinux\"\nVERSION_ID=\"9.7\"\n": "AlmaLinux 9.7",
		"ID=other\n":                             "other",
		"NAME=\"Ubuntu\"\nID_LIKE=debian\n":      "",
	} {
		root := t.TempDir()
		if err := os.MkdirAll(filepath.Join(root, "etc"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, "etc", "os-release"), []byte(release), 0o644); err != nil {
			t.Fatal(err)
		}
		if got := Title(root); got != want {
			t.Errorf("%q is called %q, not %q", release, got, want)
		}
	}
}

func TestThePackageOfAnExtension(t *testing.T) {
	lists := []string{"postgresql-18-postgis-3", "postgresql-18-postgis-3-scripts", "postgresql-18-postgis-3-dbgsym", "postgresql-18-pgvector", "postgresql-18-pgvector-dbgsym",
		"postgresql-18-cron", "postgresql-18-pg-stat-kcache", "postgresql-18-pgrouting", "postgresql-18-pgrouting-scripts", "postgresql-18-hll", "postgresql-18-old-1", "postgresql-18-old-2"}
	for extension, want := range map[string]string{
		"postgis": "postgresql-18-postgis-3", "postgis_raster": "postgresql-18-postgis-3", "vector": "postgresql-18-pgvector", "pg_cron": "postgresql-18-cron",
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
		family Family
		names  []string
		want   string
	}{
		{Debian, []string{"postgresql-19-pgvector"}, "apt-get install postgresql-19-pgvector"},
		{Debian, []string{"postgresql-18-postgis-3", "postgresql-18-postgis-3-scripts"}, "apt-get install postgresql-18-postgis-3 postgresql-18-postgis-3-scripts"},
		{RHEL, []string{"postgis37_19"}, "dnf install postgis37_19"},
		{RHEL, []string{"h3-pg_17"}, "dnf install h3-pg_17"},
		{Debian, nil, ""},
		{RHEL, []string{}, ""},
		// One name that is none takes the whole command away.
		{Debian, []string{"postgresql-18-pgvector", ""}, ""},
		{Debian, []string{"postgresql-18-pgvector", "-y"}, ""},
		{RHEL, []string{"pgvector_18; reboot"}, ""},
		{RHEL, []string{"pgvector_18", "a b"}, ""},
		{Debian, []string{"Postgresql-18-pgvector"}, ""},
		{Debian, []string{"../../etc/passwd"}, ""},
	} {
		if got := tc.family.InstallPackages(tc.names...); got != tc.want {
			t.Errorf("%s installs %q with %q, not with %q", tc.family, tc.names, got, tc.want)
		}
	}
}

func TestAForeignNameIsNoPackage(t *testing.T) {
	for _, extension := range []string{"", "-y", "a b", "../../etc/passwd", "a;reboot", "Post", "*"} {
		for _, family := range []Family{Debian, RHEL} {
			if got := family.InstallExtension(t.Context(), extension, "18"); got != "" {
				t.Errorf("%q gives %q", extension, got)
			}
		}
	}
	if got := Debian.InstallExtension(t.Context(), "postgis", "18; reboot"); got != "" {
		t.Errorf("a foreign version gives %q", got)
	}
}
