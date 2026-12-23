package hostsystem

import (
	"os"
	"path/filepath"
	"testing"
)

func TestRead(t *testing.T) {
	for name, tc := range map[string]struct {
		file, release string
		want          Family
	}{
		"AlmaLinux 9":  {"etc", "NAME=\"AlmaLinux\"\nVERSION=\"9.7 (Moss Jungle Cat)\"\nID=\"almalinux\"\nID_LIKE=\"rhel centos fedora\"\nVERSION_ID=\"9.7\"\n", RHEL},
		"AlmaLinux 10": {"usr/lib", "NAME=\"AlmaLinux\"\nID=\"almalinux\"\nVERSION_ID=\"10.1\"\n", RHEL},
		"Ubuntu":       {"etc", "NAME=\"Ubuntu\"\nID=ubuntu\nID_LIKE=debian\nVERSION_ID=\"24.04\"\n", Debian},
		"Debian":       {"etc", "ID=debian\n", Debian},
		"only alike":   {"etc", "ID=\"rocky\"\nID_LIKE=\"rhel centos fedora almalinux\"\n", Debian},
		"another key":  {"etc", "VARIANT_ID=\"almalinux\"\n", Debian},
		"nothing":      {"etc", "", Debian},
	} {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			dir := filepath.Join(root, tc.file)
			if err := os.MkdirAll(dir, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, "os-release"), []byte(tc.release), 0o644); err != nil {
				t.Fatal(err)
			}
			if got := Read(root); got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
	if got := Read(t.TempDir()); got != Debian {
		t.Fatalf("without the file: %q", got)
	}
}

func TestPostgresPaths(t *testing.T) {
	for got, want := range map[string]string{
		Debian.PostgresUnit("18", "main"): "postgresql@18-main.service",
		RHEL.PostgresUnit("18", "main"):   "postgresql-18.service",
		Debian.PostgresData("18", "main"): "/var/lib/postgresql/18/main",
		RHEL.PostgresData("18", "main"):   "/var/lib/pgsql/18/data",
		Debian.PostgresBin("18"):          "/usr/lib/postgresql/18/bin",
		RHEL.PostgresBin("18"):            "/usr/pgsql-18/bin",
	} {
		if got != want {
			t.Fatalf("got %q, want %q", got, want)
		}
	}
}
