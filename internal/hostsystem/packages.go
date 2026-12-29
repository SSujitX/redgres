package hostsystem

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Title is how people call this system, such as "Ubuntu 24.04".
func Title(root string) string {
	name, version := identity(root)
	if known, ok := map[string]string{"ubuntu": "Ubuntu", "debian": "Debian", "almalinux": "AlmaLinux"}[name]; ok {
		name = known
	}
	return strings.TrimSpace(name + " " + version)
}

// Release is the major version of this system, such as 9 for AlmaLinux 9.7.
func Release(root string) string {
	_, version := identity(root)
	major, _, _ := strings.Cut(version, ".")
	return major
}

func identity(root string) (id, version string) {
	body, err := os.ReadFile(filepath.Join(root, "/etc/os-release"))
	if err != nil {
		body, _ = os.ReadFile(filepath.Join(root, "/usr/lib/os-release"))
	}
	for line := range strings.Lines(string(body)) {
		key, value, _ := strings.Cut(strings.TrimSpace(line), "=")
		switch value = strings.Trim(value, `"'`); key {
		case "ID":
			id = value
		case "VERSION_ID":
			version = value
		}
	}
	return id, version
}

// packageTime bounds one question. On AlmaLinux the first can need a download. After one that
// failed no other is asked, so nobody waits for this time twice.
const packageTime = 40 * time.Second

var (
	plainExtension = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,62}$`)
	plainPackage   = regexp.MustCompile(`^[a-z][a-z0-9.+_-]{0,99}$`)
	behindName     = regexp.MustCompile(`-[0-9.]+$`)
	insideName     = regexp.MustCompile(`[0-9]+_`)
	// fromCRB are the packages that need something from the repository CRB: a library of
	// GDAL (docs/COMPATIBILITY.md). PostGIS uses GDAL, and ogr_fdw is made of it.
	// One that is built on PostGIS, such as pgrouting, has postgis missing beside it.
	fromCRB = regexp.MustCompile(`^(postgis[0-9]+|ogr_fdw)_[0-9]+$`)
	// companions come in the package of another extension. Only for these does its name say
	// so: address_book of a project has nothing to do with PostGIS.
	companions = map[string]string{
		"address_standardizer":         "postgis",
		"address_standardizer_data_us": "postgis",
		"postgis_raster":               "postgis",
		"postgis_sfcgal":               "postgis",
		"postgis_tiger_geocoder":       "postgis",
		"postgis_topology":             "postgis",
		"h3_postgis":                   "h3",
	}
)

// ExtensionPackages adds to packages those that hold extensions for a major version of
// PostgreSQL, from the package lists of this server. An extension that comes with a
// package that is there already adds none. unknown are those for which the lists do not
// say without doubt which package that is. unanswered are those for which they said nothing
// at all, because the question failed or took too long: such a package can still exist.
func (f Family) ExtensionPackages(ctx context.Context, extensions []string, major string, packages []string) (all, unknown, unanswered []string) {
	return f.packagesOf(extensions, major, packages, func(program string, args ...string) ([]string, error) {
		ctx, cancel := context.WithTimeout(ctx, packageTime)
		defer cancel()
		cmd := exec.CommandContext(ctx, program, args...)
		cmd.Env = []string{"PATH=/usr/sbin:/usr/bin:/sbin:/bin", "LC_ALL=C", "HOME=/root"}
		cmd.WaitDelay = time.Second
		out, err := cmd.Output()
		return strings.Fields(string(out)), err
	})
}

func (f Family) packagesOf(extensions []string, major string, packages []string, ask func(program string, args ...string) ([]string, error)) (all, unknown, unanswered []string) {
	all = slices.Clone(packages)
	if _, err := strconv.Atoi(major); err != nil {
		return all, extensions, nil
	}
	var failed error
	lists := func(program string, args ...string) (names []string) {
		if failed == nil {
			names, failed = ask(program, args...)
		}
		if failed != nil {
			return nil
		}
		return slices.DeleteFunc(names, func(name string) bool { return !plainPackage.MatchString(name) })
	}
	before := "postgresql-" + major + "-"
	var names []string // of all packages for this version, on Ubuntu and Debian
	for _, extension := range extensions {
		if !plainExtension.MatchString(extension) {
			unknown = append(unknown, extension)
			continue
		}
		found := ""
		if f == RHEL {
			found = holderOf(lists("/usr/bin/dnf", "-q", "repoquery", "--qf", "%{name}\n", "--whatprovides", "/usr/pgsql-"+major+"/share/extension/"+extension+".control"), all)
		} else {
			if names == nil {
				names = lists("/usr/bin/apt-cache", "pkgnames", before)
			}
			found = debianPackage(names, before, extension)
		}
		switch {
		case failed != nil:
			unanswered = append(unanswered, extension)
		case found == "":
			unknown = append(unknown, extension)
		case !slices.Contains(all, found):
			all = append(all, found)
		}
	}
	return all, unknown, unanswered
}

// holderOf chooses among the packages that have an extension. Each release of PostGIS is
// one that has postgis_topology. The one that is there already is the right one, and two
// cannot be installed together: when only another release has the extension, none fits.
func holderOf(holders, there []string) string {
	if i := slices.IndexFunc(holders, func(name string) bool { return slices.Contains(there, name) }); i >= 0 {
		return holders[i]
	}
	if len(holders) == 0 {
		return ""
	}
	newest := newestOf(holders)
	kind := func(name string) string { return insideName.ReplaceAllString(name, "_") }
	if slices.ContainsFunc(there, func(name string) bool { return kind(name) == kind(newest) }) {
		return ""
	}
	return newest
}

// InstallPackages is the command that installs packages by their names on this release of
// the system. It is empty when there is none, or when one of them is no name of a package.
func (f Family) InstallPackages(release string, names ...string) string {
	if len(names) == 0 || slices.ContainsFunc(names, func(name string) bool { return !plainPackage.MatchString(name) }) {
		return ""
	}
	program := "apt-get"
	if f == RHEL {
		program = "dnf"
		// AlmaLinux 9 has CRB turned off, and 10 has it on. The option is for this one
		// command: Redgres turns no repository on.
		if release == "9" && slices.ContainsFunc(names, fromCRB.MatchString) {
			program += " --enablerepo=crb"
		}
	}
	return program + " install " + strings.Join(names, " ")
}

// newestOf is for several packages that all have the extension: postgis35_18 and
// postgis36_18.
func newestOf(names []string) string {
	return slices.MaxFunc(names, func(a, b string) int {
		if len(a) != len(b) {
			return len(a) - len(b)
		}
		return strings.Compare(a, b)
	})
}

// debianPackage goes by the names, because the lists do not say what is in a package:
// postgis is in postgis-3, vector in pgvector, and pg_cron in cron.
func debianPackage(names []string, before, extension string) string {
	bare := func(name string) string {
		return strings.TrimPrefix(strings.TrimPrefix(strings.ReplaceAll(name, "_", "-"), "pg-"), "pg")
	}
	wanted := []string{bare(extension)}
	if other, ok := companions[extension]; ok {
		wanted = append(wanted, other)
	}
	var found []string
	for _, name := range names {
		rest, ok := strings.CutPrefix(name, before)
		if ok && slices.Contains(wanted, bare(behindName.ReplaceAllString(rest, ""))) {
			found = append(found, name)
		}
	}
	slices.Sort(found)
	if found = slices.Compact(found); len(found) != 1 {
		return ""
	}
	return found[0]
}
