package carejob

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/SSujitX/redgres/internal/hostsystem"
	"github.com/SSujitX/redgres/internal/pgextensions"
	"github.com/SSujitX/redgres/internal/servercare"
)

const (
	// What apt 2.8 prints for "apt-get -s install postgresql-18-pgvector".
	offerText = "Reading package lists...\nBuilding dependency tree...\nReading state information...\n" +
		"The following additional packages will be installed:\n  libvec1\nThe following NEW packages will be installed:\n  libvec1 postgresql-18-pgvector\n" +
		"0 upgraded, 2 newly installed, 0 to remove and 3 not upgraded.\n" +
		"Inst libvec1 (2.0-1 Ubuntu:24.04/noble [amd64])\nInst postgresql-18-pgvector (0.8.1-1.pgdg24.04+1 PostgreSQL:noble-pgdg [amd64])\n" +
		"Conf libvec1 (2.0-1 Ubuntu:24.04/noble [amd64])\nConf postgresql-18-pgvector (0.8.1-1.pgdg24.04+1 PostgreSQL:noble-pgdg [amd64])\n"
	offerSizes = "Package: libvec1\nVersion: 2.0-1\nSize: 1000\nInstalled-Size: 20\n\nPackage: postgresql-18-pgvector\nVersion: 0.8.1-1.pgdg24.04+1\nSize: 271000\n\n"
	// One list of a package server, as apt keeps it.
	someList = aptLists + "/apt.postgresql.org_pub_repos_apt_dists_noble-pgdg_main_binary-amd64_Packages.lz4"
)

func TestAptOffer(t *testing.T) {
	a, sys, seen := newApt(t, answer{part: "-s --no-remove install", text: offerText}, answer{part: "apt-cache show", text: offerSizes})
	all, bytes, err := a.Offer(t.Context(), []string{vectorPackage})
	if err != nil {
		t.Fatal(err)
	}
	want := []servercare.Package{{Name: "libvec1", To: "2.0-1"}, {Name: vectorPackage, To: "0.8.1-1.pgdg24.04+1"}}
	if fmt.Sprint(all) != fmt.Sprint(want) || bytes != 272000 {
		t.Errorf("%+v, %d bytes", all, bytes)
	}
	// By the name alone, so that apt takes the newest version, and only as a question.
	// The sizes are those of exactly these versions.
	ends := []string{" -s --no-remove install " + vectorPackage, "apt-cache show --no-all-versions libvec1=2.0-1 " + vectorPackage + "=0.8.1-1.pgdg24.04+1"}
	if len(sys.ran) != len(ends) {
		t.Fatalf("%q", sys.ran)
	}
	for i, end := range ends {
		if !strings.HasSuffix(sys.ran[i], end) {
			t.Error(sys.ran[i])
		}
	}
	if !strings.Contains(sys.ran[0], "Install-Recommends=false") || sys.held != 0 || seen.Len() > 0 {
		t.Errorf("%s, %d locks, shown %q", sys.ran[0], sys.held, seen)
	}
}

// A size that apt does not tell is no reason to hide the offer.
func TestAptOfferWithoutSizes(t *testing.T) {
	a, _, _ := newApt(t, answer{part: "-s --no-remove install", text: offerText}, answer{part: "apt-cache show", text: "E: No packages found\n", err: errors.New("exit status 100")})
	if all, bytes, err := a.Offer(t.Context(), []string{vectorPackage}); err != nil || len(all) != 2 || bytes != 0 {
		t.Errorf("%+v, %d bytes, %v", all, bytes, err)
	}
}

// What changes a package that is here, or takes a service down, comes back marked:
// the job offers no such installation.
func TestAptOfferSaysWhatElseWouldHappen(t *testing.T) {
	text := "Inst libpq5 [18.6-1] (18.7-1 PostgreSQL:noble-pgdg [amd64])\nInst postgresql-18 [18.6-1] (18.7-1 PostgreSQL:noble-pgdg [amd64])\n" +
		"Inst postgresql-18-h3 (4.2.3-1 PostgreSQL:noble-pgdg [amd64])\n"
	a, _, _ := newApt(t, answer{part: "-s --no-remove install", text: text}, answer{part: "apt-cache show"})
	all, _, err := a.Offer(t.Context(), []string{"postgresql-18-h3"})
	if err != nil || len(all) != 3 || !disturbs(all) {
		t.Fatalf("%+v %v", all, err)
	}
	if server := find(t, all, "postgresql-18"); server.From != "18.6-1" || fmt.Sprint(server.Restarts) != "[postgresql]" {
		t.Errorf("%+v", server)
	}
	if h3 := find(t, all, "postgresql-18-h3"); h3.From != "" || len(h3.Restarts) != 0 || disturbs([]servercare.Package{h3}) {
		t.Errorf("%+v", h3)
	}
	a, _, _ = newApt(t, answer{part: "-s --no-remove install", text: "Remv libold [1]\nInst postgresql-18-h3 (4.2.3-1 X:1/y [amd64])\n"})
	if _, _, err := a.Offer(t.Context(), []string{"postgresql-18-h3"}); reasonOf(err) != servercare.FailedPackages {
		t.Error(err)
	}
}

func TestAptOfferTellsWhyThereIsNone(t *testing.T) {
	exit := errors.New("exit status 100")
	for text, c := range map[string]struct {
		lists  bool
		failed string // empty: the sources do not offer it
		shown  bool
	}{
		"E: Unable to locate package postgresql-18-pgvector\n":                                                   {true, "", false},
		"Error: Unable to locate package postgresql-18-pgvector\n":                                               {true, "", false}, // apt 3
		"E: Package 'postgresql-18-pgvector' has no installation candidate\n":                                    {true, "", false},
		"Some packages could not be installed.\nE: Unable to correct problems, you have held broken packages.\n": {true, "", false},
		"Error: Unable to satisfy dependencies. Reached two conflicting decisions:\n":                            {true, "", false},
		"E: Packages need to be removed but remove is disabled.\n":                                               {true, "", false},
		"E: Unable to locate package postgresql-18-pgvector \n":                                                  {false, servercare.FailedOffline, false}, // no lists: apt knows no package at all
		"E: Could not get lock /var/lib/dpkg/lock-frontend. It is held by process 7 (apt-get)\n":                 {true, servercare.FailedBusy, true},
		"E: dpkg was interrupted, you must manually run 'dpkg --configure -a'\n":                                 {true, servercare.FailedPackages, true},
		"W: Unable to locate package is what somebody wrote into a warning\nE: Something else\n":                 {true, servercare.FailedPackages, true},
	} {
		a, sys, seen := newApt(t, answer{part: "-s --no-remove install", text: text, err: exit})
		if c.lists {
			sys.files[someList] = "lists"
		}
		sys.files[aptLists+"/lock"] = ""
		all, bytes, err := a.Offer(t.Context(), []string{vectorPackage})
		if len(all) > 0 || bytes != 0 || errors.Is(err, errNotOffered) != (c.failed == "") || c.failed != "" && reasonOf(err) != c.failed {
			t.Errorf("%q: %v", text, err)
		}
		if shown := seen.Len() > 0; shown != c.shown {
			t.Errorf("%q: the owner reads %q", text, seen)
		}
	}
}

// What the owner asked for stays noted as chosen by hand. What comes along with it
// is noted as that, so that a clean-up finds it when nothing needs it any more. An
// update, which chooses nothing, notes every new package that way, as before.
func TestAptMarksOnlyWhatCameAlong(t *testing.T) {
	want := []servercare.Package{{Name: "libvec1", To: "2.0-1"}, {Name: vectorPackage, To: "0.8.1-1.pgdg24.04+1"}}
	const named = " --no-remove install libvec1=2.0-1 " + vectorPackage + "=0.8.1-1.pgdg24.04+1"
	for mark, chosen := range map[string][]string{
		"apt-mark auto libvec1":                  {vectorPackage},
		"apt-mark auto libvec1 " + vectorPackage: nil,
	} {
		a, sys, _ := newApt(t, answer{part: "-s --no-remove install", text: offerText}, answer{part: "install", text: "Setting up libvec1 (2.0-1) ...\n"}, answer{part: "apt-mark"})
		if err := errors.Join(a.Download(t.Context(), want, chosen...), a.Install(t.Context(), want, chosen...)); err != nil {
			t.Fatal(err)
		}
		ends := []string{" -y --download-only" + named, " -s" + named, " -y --no-download" + named, mark}
		if len(sys.ran) != len(ends) {
			t.Fatalf("%q", sys.ran)
		}
		for i, end := range ends {
			if !strings.HasSuffix(sys.ran[i], end) {
				t.Errorf("%s: %s", mark, sys.ran[i])
			}
		}
	}
}

// A clean-up never offers the package of an extension that the console offers,
// whoever installed it and however apt has it noted.
func TestAptKeepsThePackagesOfExtensions(t *testing.T) {
	base := []answer{{part: "print-architecture", text: "amd64\n"}, {part: "-W", text: installedText}}
	for _, entry := range pgextensions.All() {
		for _, major := range []int{17, 18, 19} {
			for _, name := range entry.Packages(hostsystem.Debian, major) {
				a, sys, _ := newApt(t, append(base, answer{part: "autoremove", text: "Remv " + name + " [1]\nRemv nano [7.1]\n"})...)
				sys.files[autoMarks] = "Package: " + name + "\nArchitecture: amd64\nAuto-Installed: 1\n\n"
				if !a.keeps(name, nil) || !a.keeps(name+":amd64", nil) {
					t.Errorf("%s is not kept", name)
				}
				if list, err := a.Unused(t.Context()); reasonOf(err) != servercare.FailedPackages {
					t.Errorf("%s would be removed: %v %v", name, list, err)
				}
				// Asked again as if the owner had chosen it, apt leaves it and what it needs.
				if strings.Contains(sys.files[marksFile], name) {
					t.Errorf("%s still counts as one that came along: %s", name, sys.files[marksFile])
				}
			}
		}
	}
	a, _, _ := newApt(t)
	if a.keeps("nano", nil) || a.keeps("libvec1", nil) {
		t.Error("everything is kept")
	}
}

func TestAptCountsWhatItPrints(t *testing.T) {
	fetched, setUp := (&apt{}).Counted()
	for line, counts := range map[string]bool{
		"Get:1 http://apt.postgresql.org/pub/repos/apt noble-pgdg/main amd64 postgresql-18-pgvector amd64 0.8.1-1.pgdg24.04+1 [271 kB]": true,
		"Get:12 http://archive.ubuntu.com/ubuntu noble/main amd64 libvec1 amd64 2.0-1 [1 kB]":                                           true,
		"Hit:1 http://archive.ubuntu.com/ubuntu noble InRelease":                                                                        false,
		"Fetched 272 kB in 1s (300 kB/s)": false,
		"Get: nothing":                    false,
	} {
		if fetched.MatchString(line) != counts {
			t.Errorf("fetched: %q", line)
		}
	}
	for line, counts := range map[string]bool{
		"Setting up postgresql-18-pgvector (0.8.1-1.pgdg24.04+1) ...": true,
		"Setting up libvec1:amd64 (2.0-1) ...":                        true,
		"Unpacking libvec1:amd64 (2.0-1) ...":                         false,
		"Preparing to unpack .../libvec1_2.0-1_amd64.deb ...":         false,
		"Processing triggers for postgresql-common (262) ...":         false,
		"Selecting previously unselected package libvec1:amd64.":      false,
	} {
		if setUp.MatchString(line) != counts {
			t.Errorf("set up: %q", line)
		}
	}
}
