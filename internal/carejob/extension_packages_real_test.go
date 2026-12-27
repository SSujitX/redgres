//go:build linux

package carejob

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/SSujitX/redgres/internal/hostsystem"
	"github.com/SSujitX/redgres/internal/pgextensions"
	"github.com/SSujitX/redgres/internal/release"
	"github.com/SSujitX/redgres/internal/servercare"
)

// makeVector makes the package of an extension under a name of the fixed list, with
// the file that PostgreSQL reads, and a package that comes along with it.
const makeVector = `d=$(mktemp -d); mkdir -p "$d/DEBIAN" "$d/usr/share/postgresql/99/extension"
echo "comment = 'made for a test'" >"$d/usr/share/postgresql/99/extension/vector.control"
printf 'Package: postgresql-99-pgvector\nVersion: 1\nArchitecture: all\nMaintainer: x <x@example.com>\nDescription: x\nDepends: care-vec\n' >"$d/DEBIAN/control"
dpkg-deb -b "$d" /repo/postgresql-99-pgvector_1_all.deb >/dev/null
make care-vec 1; offer postgresql-99-pgvector_1 care-vec_1`

func installedOf(names ...string) string {
	return `dpkg-query -W -f '${Package}=${Version} ${db:Status-Status}\n' ` + strings.Join(names, " ") + ` 2>/dev/null | sed -n 's/ installed$//p' | xargs`
}

// Like the other RealApt tests: the apt and dpkg of the system, packages made here,
// no network, in the container that apt_real_test.go describes.
func TestRealAptInstallsAnExtension(t *testing.T) {
	a, out := realApt(t)
	ctx := t.Context()
	const name, control = "postgresql-99-pgvector", "/usr/share/postgresql/99/extension/vector.control"
	shell(t, makeVector)

	// The lists do not have this one, and apt says so in its own words.
	if _, _, err := a.Offer(ctx, []string{"postgresql-99-h3"}); !errors.Is(err, errNotOffered) {
		t.Errorf("%v\n%s", err, out)
	}
	all, bytes, err := a.Offer(ctx, []string{name})
	if err != nil || names(all) != "care-vec "+name || bytes <= 0 || disturbs(all) {
		t.Fatalf("%+v, %d bytes, %v\n%s", all, bytes, err, out)
	}
	if now := shell(t, installedOf("care-vec", name)); now != "" || out.Len() > 0 {
		t.Fatalf("a question installed %q and said %q", now, out)
	}

	// As the job has it: the count reads what apt says before the output does.
	var counted progress
	a.out = io.MultiWriter(&counted, out)
	fetched, setUp := a.Counted()
	if err := a.Fits(ctx, all, name); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	counted.begin(fetched, 0, len(all))
	err = a.Download(ctx, all, name)
	if got := counted.end(); err != nil || got != 2 {
		t.Fatalf("%d packages counted as fetched, %v\n%s", got, err, out)
	}
	if now, err := a.Resolve(ctx, all, name); err != nil || !slices.EqualFunc(now, all, same) {
		t.Fatalf("%+v, %v\n%s", now, err, out)
	}
	counted.begin(setUp, len(all), len(all))
	err = a.Install(ctx, all, name)
	if got := counted.end(); err != nil || got != 4 {
		t.Fatalf("%d counted in all, %v\n%s", got, err, out)
	}
	a.Tidy()
	if now := shell(t, installedOf("care-vec", name)); now != "care-vec=1 "+name+"=1" {
		t.Errorf("installed: %s\n%s", now, out)
	}
	if _, err := os.Stat(control); err != nil {
		t.Errorf("PostgreSQL would not find the extension: %v", err)
	}
	// What the owner asked for is noted as chosen by hand, and what came along as that.
	if auto := shell(t, "apt-mark showauto care-vec "+name+" | xargs"); auto != "care-vec" {
		t.Errorf("automatic: %s", auto)
	}
	if manual := shell(t, "apt-mark showmanual care-vec "+name+" | xargs"); manual != name {
		t.Errorf("chosen by hand: %s", manual)
	}

	// However apt has it noted, a clean-up offers neither the package of an extension
	// nor what it needs.
	shell(t, "apt-mark auto "+name)
	list, err := a.Unused(ctx)
	if err != nil || slices.ContainsFunc(list, func(p unused) bool { return p.Name == name || p.Name == "care-vec" }) {
		t.Errorf("%v, %v\n%s", list, err, out)
	}
	// Installed, there is nothing left to bring.
	if all, _, err := a.Offer(ctx, []string{name}); err != nil || len(all) != 0 {
		t.Errorf("%+v, %v", all, err)
	}
	shell(t, "dpkg --remove "+name+" care-vec")

	// Without lists apt knows no package at all. That is not what "the sources do not
	// have it" means.
	shell(t, "rm -f /var/lib/apt/lists/*_Packages*")
	if _, _, err := a.Offer(ctx, []string{name}); reasonOf(err) != servercare.FailedOffline {
		t.Errorf("without lists: %v", err)
	}
}

// TestRealPgdgExtension asks the package server of the PostgreSQL project for a small
// extension of the fixed list and installs it beside the PostgreSQL of the container.
// It is not one of the RealApt tests, which replace the sources of their container. It
// needs one that has apt.postgresql.org among its sources, with the lists fetched, and
// the server of a PostgreSQL that Redgres installs:
//
//	docker run --rm -e REDGRES_REAL_APT=1 …  carejob.test -test.run RealPgdg
func TestRealPgdgExtension(t *testing.T) {
	if _, err := os.Stat("/.dockerenv"); err != nil || os.Getenv("REDGRES_REAL_APT") != "1" {
		t.Skip("changes the packages of the system")
	}
	if policy, _ := exec.CommandContext(t.Context(), aptCache, "policy").CombinedOutput(); !strings.Contains(string(policy), "apt.postgresql.org") {
		t.Skip("this container has no lists of apt.postgresql.org: add that package server, run apt-get update and install the server of PostgreSQL 17, 18 or 19")
	}
	major := 0
	for _, m := range release.PostgreSQLMajors {
		if _, err := os.Stat(fmt.Sprintf("/usr/lib/postgresql/%d/bin/postgres", m)); err == nil {
			major = m
		}
	}
	if major == 0 {
		t.Skip("this container has no PostgreSQL 17, 18 or 19: install its server from apt.postgresql.org")
	}
	entry, _ := pgextensions.Find("hypopg")
	asked, control := entry.Packages(hostsystem.Debian, major), entry.Control(hostsystem.Debian, major)
	if _, err := os.Stat(control); err == nil {
		t.Skip("hypopg is installed in this container already")
	}
	server := installedOf(fmt.Sprintf("postgresql-%d", major))
	before := shell(t, server)

	out := &strings.Builder{}
	var counted progress
	a := &apt{sys: Host{}, out: io.MultiWriter(&counted, out), step: func(string) {}, patience: time.Minute, poll: 100 * time.Millisecond}
	ctx := t.Context()
	all, bytes, err := a.Offer(ctx, asked)
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if disturbs(all) {
		t.Skipf("the installation would change packages that are here (%s): bring the container up to date first", names(all))
	}
	if !slices.ContainsFunc(all, func(p servercare.Package) bool { return p.Name == asked[0] }) || bytes <= 0 {
		t.Fatalf("%+v, %d bytes", all, bytes)
	}
	fetched, setUp := a.Counted()
	if err := a.Fits(ctx, all, asked...); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	counted.begin(fetched, 0, len(all))
	err = a.Download(ctx, all, asked...)
	if got := counted.end(); err != nil || got != len(all) {
		t.Fatalf("%d of %d packages counted as fetched, %v\n%s", got, len(all), err, out)
	}
	if now, err := a.Resolve(ctx, all, asked...); err != nil || !slices.EqualFunc(now, all, same) {
		t.Fatalf("%+v, %v\n%s", now, err, out)
	}
	counted.begin(setUp, len(all), len(all))
	err = a.Install(ctx, all, asked...)
	if got := counted.end(); err != nil || got != 2*len(all) {
		t.Fatalf("%d of %d counted in all, %v\n%s", got, 2*len(all), err, out)
	}
	a.Tidy()
	if n, err := a.Done(ctx, all); n != len(all) || err != nil {
		t.Errorf("%d of %d, %v", n, len(all), err)
	}
	if _, err := os.Stat(control); err != nil {
		t.Errorf("PostgreSQL would not find the extension: %v", err)
	}
	if manual := shell(t, "apt-mark showmanual "+asked[0]+" | xargs"); manual != asked[0] {
		t.Errorf("chosen by hand: %q", manual)
	}
	// PostgreSQL itself is as it was.
	if after := shell(t, server); after != before || before == "" {
		t.Errorf("PostgreSQL was %q and is %q", before, after)
	}
	// However apt has it noted, a clean-up does not offer it.
	shell(t, "apt-mark auto "+asked[0])
	list, err := a.Unused(ctx)
	if err != nil || slices.ContainsFunc(list, func(p unused) bool { return p.Name == asked[0] }) {
		t.Errorf("%v, %v\n%s", list, err, out)
	}
	shell(t, "apt-mark manual "+asked[0])
}
