//go:build linux

package carejob

import (
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/SSujitX/redgres/internal/servercare"
)

// throwaway reports whether a variable allows a test to change this system: "1" in a container,
// or "disposable" where the whole machine is.
func throwaway(variable string) bool {
	value := os.Getenv(variable)
	_, err := os.Stat("/.dockerenv")
	return value == "disposable" || (value == "1" && err == nil)
}

// These run the apt and dpkg of the system on packages made here, without a
// network. They change the system, so they need a container of their own:
//
//	docker run --rm -e REDGRES_REAL_APT=1 …  carejob.test -test.run RealApt
//
// scripts/test-in-container.sh does that, for the job packages of servers.yml.
func realApt(t *testing.T) (*apt, *strings.Builder) {
	t.Helper()
	if !throwaway("REDGRES_REAL_APT") {
		t.Skip("changes the packages of the system")
	}
	shell(t, `mkdir -p /repo /var/lib/redgres-care; rm -rf /etc/apt/sources.list /etc/apt/sources.list.d/*
echo 'deb [trusted=yes] copy:/repo ./' >/etc/apt/sources.list; touch /var/lib/apt/extended_states`)
	out := &strings.Builder{}
	return &apt{sys: Host{}, out: out, step: func(string) {}, patience: time.Minute, poll: 100 * time.Millisecond}, out
}

func shell(t *testing.T, script string) string {
	t.Helper()
	const helpers = `export DEBIAN_FRONTEND=noninteractive LC_ALL=C
# make <name> <version> [line of the control file]
make() { d=$(mktemp -d); mkdir -p "$d/DEBIAN" "$d/usr/share/$1"; echo "$2" >"$d/usr/share/$1/version"
  { printf 'Package: %s\nVersion: %s\nArchitecture: all\nMaintainer: x <x@example.com>\nDescription: x\n' "$1" "$2"; [ -z "$3" ] || echo "$3"; } >"$d/DEBIAN/control"
  dpkg-deb -b "$d" "/repo/$1_$2_all.deb" >/dev/null; }
# offer <file>...: what the package server has from now on
offer() { cd /repo; : >Packages; for f in "$@"; do f="${f}_all.deb"; { dpkg-deb -f "$f"; printf 'Filename: ./%s\nSize: %s\nSHA256: %s\n\n' "$f" "$(stat -c %s "$f")" "$(sha256sum "$f" | cut -d' ' -f1)"; } >>Packages; done; apt-get -qq update; }
set -e
`
	text, err := exec.Command("/bin/bash", "-c", helpers+script).CombinedOutput()
	if err != nil {
		t.Fatalf("%s: %v\n%s", script, err, text)
	}
	return strings.TrimSpace(string(text))
}

// whileWaiting lets another program hold the lock of dpkg until the job waits for
// it. Then that program does something and ends.
func whileWaiting(t *testing.T, a *apt, does string) {
	t.Helper()
	// The lock belongs to a process, so this one cannot hold it against itself.
	other := exec.Command("/usr/bin/perl", "-e", `use Fcntl; open(F,"+<","/var/lib/dpkg/lock-frontend") or die; my $l=pack("s s x4 q q l x4",F_WRLCK,0,0,0,0); fcntl(F,F_SETLKW,$l) or die; $|=1; print "held\n"; <STDIN>;`)
	in, err1 := other.StdinPipe()
	out, err2 := other.StdoutPipe()
	if err1 != nil || err2 != nil || other.Start() != nil {
		t.Fatal(err1, err2)
	}
	if text := make([]byte, 5); func() bool { n, _ := out.Read(text); return string(text[:n]) != "held\n" }() {
		t.Fatal("the lock is not held")
	}
	waited := false
	a.step = func(step string) {
		if step == servercare.StepWaiting && !waited {
			waited = true
			shell(t, "export DPKG_FRONTEND_LOCKED=1; "+does)
			in.Close()
			_ = other.Wait()
		}
	}
	t.Cleanup(func() {
		if !waited {
			t.Error("the job did not wait")
			in.Close()
		}
	})
}

const installedNow = `dpkg-query -W -f '${Package}=${Version} ${db:Status-Status}\n' 'care-*' 'postgresql-99' 2>/dev/null | sed -n 's/ installed$//p' | xargs`

func TestRealAptRemovesOnlyWhatWasAgreed(t *testing.T) {
	a, out := realApt(t)
	// care-a goes before what needs it, by name.
	shell(t, `make care-a 1; make care-b 1 'Depends: care-a'; make care-lib 1; make postgresql-99 1 'Depends: care-lib'
offer care-a_1 care-b_1 care-lib_1 postgresql-99_1; apt-get -y -qq install care-b care-lib; apt-mark auto care-b care-lib`)
	list, err := a.Unused(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(list, func(p unused) bool { return p.Name == "care-lib" }) {
		t.Fatalf("%v", list)
	}
	whileWaiting(t, a, "dpkg -i /repo/postgresql-99_1_all.deb")
	if err := a.Remove(t.Context(), list); reasonOf(err) != servercare.FailedChanged {
		t.Errorf("%v\n%s", err, out)
	}
	if now := shell(t, installedNow); now != "care-a=1 care-b=1 care-lib=1 postgresql-99=1" {
		t.Errorf("left: %s\n%s", now, out)
	}

	// PostgreSQL that nothing needs is not on offer, and what it needs is not either.
	shell(t, "apt-mark auto postgresql-99")
	if list, err = a.Unused(t.Context()); err != nil {
		t.Fatal(err)
	}
	list = slices.DeleteFunc(list, func(p unused) bool { return !strings.HasPrefix(p.Name, "care-") && p.Name != "postgresql-99" })
	if len(list) != 2 {
		t.Fatalf("%v", list)
	}
	whileWaiting(t, a, "true")
	if err := a.Remove(t.Context(), list); err != nil {
		t.Errorf("%v\n%s", err, out)
	}
	if now := shell(t, installedNow); now != "care-lib=1 postgresql-99=1" {
		t.Errorf("left: %s\n%s", now, out)
	}
	if err := a.Remove(t.Context(), []unused{{Name: "postgresql-99", Version: "1"}}); reasonOf(err) != servercare.FailedChanged {
		t.Errorf("PostgreSQL: %v", err)
	}
	shell(t, "dpkg --remove postgresql-99 care-lib")
}

func TestRealAptInstallsOnlyWhatWasAgreed(t *testing.T) {
	a, out := realApt(t)
	ctx := t.Context()
	shell(t, `make care-app 1 'Depends: care-dep'; make care-dep 1; offer care-app_1 care-dep_1; apt-get -y -qq install care-app
make care-app 2 'Depends: care-dep, care-new'; make care-dep 2; make care-new 1; make care-new 2 'Depends: care-more'; make care-more 7
offer care-app_2 care-dep_2 care-new_1`)
	plan := func(want string) []servercare.Package {
		t.Helper()
		found, err := a.Updates(ctx)
		if err != nil {
			t.Fatal(err)
		}
		all, err := a.Resolve(ctx, found.Packages)
		if err != nil || names(all) != want {
			t.Fatalf("%s, %v", names(all), err)
		}
		return all
	}
	all := plan("care-app care-dep care-new")
	whileWaiting(t, a, "offer care-app_2 care-dep_2 care-new_2 care-more_7")
	if err := a.Install(ctx, all); reasonOf(err) != servercare.FailedChanged {
		t.Errorf("%v\n%s", err, out)
	}
	if now := shell(t, installedNow); now != "care-app=1 care-dep=1" {
		t.Errorf("installed: %s\n%s", now, out)
	}

	all = plan("care-app care-dep care-more care-new")
	if err := a.Download(ctx, all); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	whileWaiting(t, a, "true")
	if err := a.Install(ctx, all); err != nil {
		t.Errorf("%v\n%s", err, out)
	}
	a.Tidy()
	if now := shell(t, installedNow); now != "care-app=2 care-dep=2 care-more=7 care-new=2" {
		t.Errorf("installed: %s\n%s", now, out)
	}
	if n, err := a.Done(ctx, all); n != 4 || err != nil {
		t.Errorf("%d of %d, %v", n, len(all), err)
	}
	// What came along goes again when nothing needs it, and only that. The apt of Debian 12
	// forgets it of a package that is updated by its name.
	if auto := shell(t, "apt-mark showauto 'care-*' | sort | xargs"); auto != "care-dep care-more care-new" {
		t.Errorf("automatic: %s", auto)
	}
	if files := shell(t, "ls /var/cache/apt/archives | grep -c 'care-.*_[27]_' || true"); files != "0" {
		t.Errorf("%s files are left", files)
	}
	shell(t, "dpkg --remove care-app care-dep care-new care-more")
}
