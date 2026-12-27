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
	body, err := os.ReadFile(filepath.Join(root, "/etc/os-release"))
	if err != nil {
		body, _ = os.ReadFile(filepath.Join(root, "/usr/lib/os-release"))
	}
	name, version := "", ""
	for line := range strings.Lines(string(body)) {
		key, value, _ := strings.Cut(strings.TrimSpace(line), "=")
		switch value = strings.Trim(value, `"'`); key {
		case "ID":
			name = value
		case "VERSION_ID":
			version = value
		}
	}
	if known, ok := map[string]string{"ubuntu": "Ubuntu", "debian": "Debian", "almalinux": "AlmaLinux"}[name]; ok {
		name = known
	}
	return strings.TrimSpace(name + " " + version)
}

// packageTime bounds the question. On AlmaLinux it can need a download first.
const packageTime = 40 * time.Second

var (
	plainExtension = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,62}$`)
	plainPackage   = regexp.MustCompile(`^[a-z][a-z0-9.+_-]{0,99}$`)
	behindName     = regexp.MustCompile(`-[0-9.]+$`)
)

// InstallExtension is the command that installs an extension for a major version of
// PostgreSQL from the package lists of this server. It is empty when they do not say
// without doubt which package that is.
func (f Family) InstallExtension(ctx context.Context, extension, major string) string {
	if !plainExtension.MatchString(extension) {
		return ""
	}
	if _, err := strconv.Atoi(major); err != nil {
		return ""
	}
	ctx, cancel := context.WithTimeout(ctx, packageTime)
	defer cancel()
	program, args := "/usr/bin/apt-cache", []string{"pkgnames", "postgresql-" + major + "-"}
	if f == RHEL {
		program = "/usr/bin/dnf"
		args = []string{"-q", "repoquery", "--qf", "%{name}\n", "--whatprovides", "/usr/pgsql-" + major + "/share/extension/" + extension + ".control"}
	}
	cmd := exec.CommandContext(ctx, program, args...)
	cmd.Env = []string{"PATH=/usr/sbin:/usr/bin:/sbin:/bin", "LC_ALL=C", "HOME=/root"}
	cmd.WaitDelay = time.Second
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	names := slices.DeleteFunc(strings.Fields(string(out)), func(name string) bool { return !plainPackage.MatchString(name) })
	if f == RHEL {
		if len(names) == 0 {
			return ""
		}
		return f.InstallPackages(newestOf(names))
	}
	return f.InstallPackages(debianPackage(names, "postgresql-"+major+"-", extension))
}

// InstallPackages is the command that installs packages by their names, for whoever
// knows them without asking the lists of this server. It is empty when there is none,
// or when one of them is no name of a package.
func (f Family) InstallPackages(names ...string) string {
	if len(names) == 0 || slices.ContainsFunc(names, func(name string) bool { return !plainPackage.MatchString(name) }) {
		return ""
	}
	program := "apt-get"
	if f == RHEL {
		program = "dnf"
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
	if part, _, found := strings.Cut(extension, "_"); found && part == "postgis" {
		wanted = append(wanted, part) // postgis_raster and the others are in the same one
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
