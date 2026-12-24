// Package hostsystem says what differs between the systems Redgres installs on
// (ADR-021). Nothing else in Go looks at the name of a system.
package hostsystem

import (
	"os"
	"path/filepath"
	"strings"
)

// Family is a group of systems that keep PostgreSQL, packages, the firewall and
// logs in the same places.
type Family string

const (
	Debian Family = "debian" // Ubuntu and Debian
	RHEL   Family = "rhel"   // AlmaLinux
)

// Read asks /etc/os-release below root, which is "" outside of tests. The
// installer refuses systems of neither family, so an unknown one counts as Debian.
func Read(root string) Family {
	body, err := os.ReadFile(filepath.Join(root, "/etc/os-release"))
	if err != nil {
		// Below a root for tests the link of the system would lead out of it.
		body, _ = os.ReadFile(filepath.Join(root, "/usr/lib/os-release"))
	}
	return parse(string(body))
}

func parse(release string) Family {
	for line := range strings.Lines(release) {
		if id, ok := strings.CutPrefix(strings.TrimSpace(line), "ID="); ok && strings.Trim(id, `"'`) == "almalinux" {
			return RHEL
		}
	}
	return Debian
}

// PostgresUnit is the service of a cluster, such as 18 and main. The packages for
// AlmaLinux know one cluster for each version.
func (f Family) PostgresUnit(version, cluster string) string {
	if f == RHEL {
		return "postgresql-" + version + ".service"
	}
	return "postgresql@" + version + "-" + cluster + ".service"
}

// PostgresData is the directory with the databases of a cluster.
func (f Family) PostgresData(version, cluster string) string {
	if f == RHEL {
		return "/var/lib/pgsql/" + version + "/data"
	}
	return "/var/lib/postgresql/" + version + "/" + cluster
}

// PostgresBin is the directory with the programs of one version.
func (f Family) PostgresBin(version string) string {
	if f == RHEL {
		return "/usr/pgsql-" + version + "/bin"
	}
	return "/usr/lib/postgresql/" + version + "/bin"
}
