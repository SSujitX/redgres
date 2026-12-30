package accessjob

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"net/netip"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/SSujitX/redgres/internal/hostsystem"
	"github.com/SSujitX/redgres/internal/pgaccess"
)

const (
	home   = "203.0.113.7/32"
	office = "192.0.2.0/24"
	six    = "2001:db8:1::/48"
)

func TestOpenAndCloseAgain(t *testing.T) {
	f := newFake(t)
	fresh := f.config()
	id := f.ask(true, "203.0.113.7", six)
	f.mustApply()
	f.wantOpen(true)
	if got := f.result; got.ID != id || !got.Open || got.Host != "db.example.com" || !slices.Equal(got.Sources, []string{six, home}) || got.Failed != "" || got.At.IsZero() {
		t.Fatalf("result %+v", got)
	}
	wantHBA := freshHBA + `# BEGIN redgres-access: written by Redgres, do not change
# host db.example.com
host all "boss" all reject
host all "postgres" all reject
host all "redgres_admin" all reject
host "postgres" all all reject
host "template1" all all reject
host "database_console_vault" all all reject
hostssl all all 2001:db8:1::/48 scram-sha-256
hostssl all all 203.0.113.7/32 scram-sha-256
hostssl all all samehost scram-sha-256
# END redgres-access
`
	if f.files[hbaPath] != wantHBA || f.postgres.hba != wantHBA {
		t.Errorf("pg_hba.conf:\n%s", f.files[hbaPath])
	}
	wantBouncer := `# Written by Redgres while other computers may connect, do not change.
local all,replication all scram-sha-256
host all,replication all 127.0.0.0/8 scram-sha-256
host all,replication all ::1/128 scram-sha-256
host all "boss" all reject
host all "postgres" all reject
host all "redgres_admin" all reject
host "postgres" all all reject
host "template1" all all reject
host "database_console_vault" all all reject
host "pgbouncer" all all reject
host "redgres-lookup" all all reject
hostssl all all 2001:db8:1::/48 scram-sha-256
hostssl all all 203.0.113.7/32 scram-sha-256
hostssl all all 198.51.100.9/32 scram-sha-256
hostssl all all 2001:db8::9/128 scram-sha-256
`
	if f.files[bouncerHBA] != wantBouncer {
		t.Errorf("rules of PgBouncer:\n%s", f.files[bouncerHBA])
	}
	if !strings.Contains(f.files[userRules], "allow tcp 5432,6432 0.0.0.0/0 any 203.0.113.7 in comment=726564677265732d6461746162617365\n") ||
		!strings.Contains(f.files[user6Rules], "allow tcp 5432,6432 ::/0 any 2001:db8:1::/48 in comment=726564677265732d6461746162617365\n") {
		t.Errorf("firewall:\n%s%s", f.files[userRules], f.files[user6Rules])
	}

	// The certificate changed while the server was open.
	f.files[bouncerINI] = strings.Replace(f.files[bouncerINI], "ssl-cert-snakeoil.pem", "new.pem", 1)
	fresh[bouncerINI] = strings.Replace(fresh[bouncerINI], "ssl-cert-snakeoil.pem", "new.pem", 1)
	id = f.ask(false)
	f.mustApply()
	f.wantOpen(false)
	if !maps.Equal(f.config(), fresh) {
		t.Errorf("closing did not bring back what the installer wrote: %q", f.config())
	}
	if got := f.result; got.ID != id || got.Open || got.Host != "" || got.Sources != nil || got.Failed != "" {
		t.Errorf("result %+v", got)
	}
}

func TestSameRequestIsDoneOnce(t *testing.T) {
	f := newFake(t)
	f.ask(true, home)
	f.mustApply()
	f.ran = nil
	f.mustApply()
	if !slices.Equal(f.ran, []string{"publish " + f.result.ID}) {
		t.Errorf("the second run did %q", f.ran)
	}
}

func TestOtherSourcesNeedNoRestart(t *testing.T) {
	f := newFake(t)
	f.ask(true, home, office)
	f.mustApply()
	f.clients = map[string]string{"1": "203.0.113.7", "2": "192.0.2.4", "3": "127.0.0.1", "4": "unix", "5": "198.51.100.9"}
	done := len(f.ran)
	f.ask(true, office)
	f.mustApply()
	f.wantOpen(true)
	for _, what := range f.ran[done:] {
		if strings.Contains(what, "restart") {
			t.Errorf("ran %q", what)
		}
	}
	if strings.Contains(f.postgres.hba, home) || strings.Contains(f.bouncer.hba, home) || strings.Contains(f.files[userRules], "203.0.113.7") {
		t.Error("the removed address is still let in")
	}
	if _, ok := f.clients["1"]; ok || len(f.clients) != 4 || !slices.Contains(f.ran, "end connections") {
		t.Errorf("connections after the change: %v", f.clients)
	}
}

// PostgreSQL lets a connection that was open before the change log in by the old
// rules, and shows it only then.
func TestLoginDuringTheChange(t *testing.T) {
	old, stays := netip.MustParseAddrPort("203.0.113.7:4000"), netip.MustParseAddrPort("192.0.2.4:4000")
	for name, tc := range map[string]struct {
		logins  int
		login   time.Duration
		restart bool
	}{
		"soon":  {3, time.Minute, false},
		"never": {1 << 30, time.Millisecond, true},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFake(t)
			f.ask(true, home, office)
			f.mustApply()
			f.clients = map[string]string{"1": "203.0.113.7"}
			f.after = func(change string) {
				if change == "end connections" && len(f.clients) != 0 {
					t.Error("PgBouncer waits for a login at PostgreSQL")
				}
			}
			f.direct, f.logins, f.login = []netip.AddrPort{old, stays}, tc.logins, tc.login
			done := len(f.ran)
			f.ask(true, office)
			f.mustApply()
			f.wantOpen(true)
			if slices.Contains(f.direct, old) {
				t.Error("the removed address is still connected")
			}
			if slices.Contains(f.ran[done:], "systemctl restart postgresql@18-main.service") != tc.restart {
				t.Errorf("ran %q", f.ran[done:])
			}
		})
	}
}

func TestPgBouncerWithoutTheCommandToEndAClient(t *testing.T) {
	f := newFake(t)
	f.ask(true, home, office)
	f.mustApply()
	f.clients = map[string]string{"1": "203.0.113.7"}
	f.refuse = "KILL_CLIENT"
	f.ask(true, office)
	f.mustApply()
	f.wantOpen(true)
	if len(f.clients) != 0 || !slices.Contains(f.ran, "systemctl restart pgbouncer.service") {
		t.Errorf("connections %v after %q", f.clients, f.ran)
	}
}

// An address that a failed change let in for a moment does not stay connected.
func TestFailedChangeKeepsNoNewConnection(t *testing.T) {
	f := newFake(t)
	f.ask(true, office)
	f.mustApply()
	f.may = map[string]bool{home: true, office: true}
	f.after = func(change string) {
		if change == "reload postgres" && strings.Contains(f.postgres.hba, home) {
			f.direct = []netip.AddrPort{netip.MustParseAddrPort("203.0.113.7:4000")}
		}
	}
	f.refuse = "reload pgbouncer"
	f.ask(true, home, office)
	f.apply()
	if f.result.Failed != pgaccess.ReasonPgBouncer || len(f.direct) != 0 {
		t.Errorf("failed %q, connections %v", f.result.Failed, f.direct)
	}
}

// Every step of every change fails once. The server must be back in the state
// from before, or as far closed as it could be, and the console must hear about it.
func TestEveryStepCanFail(t *testing.T) {
	for _, stays := range []bool{false, true} {
		eachStep(t, func(t *testing.T, f *fakeServer, before map[string]string, id string, n int) {
			f.stays = stays
			failsAt(t, f, before, id, n)
		})
	}
}

func failsAt(t *testing.T, f *fakeServer, before map[string]string, id string, n int) {
	wasOpen := f.postgres.open
	f.breakAt = n
	_, err := f.apply()
	f.breakAt = 0
	if err != nil {
		// The result or the end of the change could not be written.
		f.mustApply()
		if f.result.ID != id {
			t.Fatalf("no answer after the next run: %+v", f.result)
		}
		return
	}
	if f.result.ID != id {
		t.Fatalf("result %+v", f.result)
	}
	if f.closing {
		now := f.openNow()
		if f.result.Open != slices.Contains(now[:], true) || f.result.Open != (f.result.Sources != nil) {
			t.Fatalf("result %+v, open %v", f.result, f.openNow())
		}
		if f.result.Failed == "" && f.broken != "write "+undoFile {
			t.Fatalf("%q was not reported", f.broken)
		}
		f.ask(false)
		f.mustApply()
		f.wantClosed()
		return
	}
	if f.result.Failed == "" {
		// Ending a connection is tried again.
		if f.broken != "KILL_CLIENT 1" || len(f.clients) != 0 {
			t.Fatalf("the failure was not reported: %q", f.ran)
		}
		return
	}
	f.wantOpen(wasOpen)
	if f.result.Open != wasOpen {
		t.Errorf("result %+v", f.result)
	}
	if after := f.config(); !maps.Equal(after, before) {
		t.Errorf("files differ after %q", f.ran)
	}
	if f.postgres.hba != f.files[hbaPath] || f.bouncer.hba != f.files[bouncerHBA] {
		t.Error("a service still uses the rules of the change")
	}
}

// The job ends without a warning at every step, once with a restart of the
// server and once without.
func TestEveryStepCanBeCutShort(t *testing.T) {
	for _, boot := range []bool{false, true} {
		eachStep(t, func(t *testing.T, f *fakeServer, _ map[string]string, id string, n int) {
			f.cutAt = n
			if wasCut, _ := f.apply(); !wasCut {
				t.Fatal("not cut")
			}
			f.cutAt = 0
			if boot {
				f.boot()
				f.guard("start of the server")
			}
			f.mustApply()
			if f.result.ID != id || f.result.Failed != "" {
				t.Fatalf("result %+v", f.result)
			}
			f.wantOpen(f.result.Open)
			if f.postgres.hba != f.files[hbaPath] || f.bouncer.hba != f.files[bouncerHBA] {
				t.Error("a service still uses old rules")
			}
			if _, ok := f.files[undoFile]; ok {
				t.Error("the state from before was not removed")
			}
		})
	}
}

// Without the request nobody can say how an opening should have ended. Closed is
// always a good end.
func TestCutShortAndTheRequestIsGone(t *testing.T) {
	eachStep(t, func(t *testing.T, f *fakeServer, before map[string]string, id string, n int) {
		wasOpen := f.postgres.open
		f.cutAt = n
		_, _ = f.apply()
		f.cutAt = 0
		if f.result.ID == id {
			return // it was done already
		}
		started := f.files[undoFile] != ""
		delete(f.files, pgaccess.RequestFile)
		f.mustApply()
		if f.closing && started {
			f.wantClosed()
			return
		}
		f.wantOpen(wasOpen)
		if after := f.config(); !maps.Equal(after, before) {
			t.Errorf("files differ after %q", f.ran)
		}
	})
}

// The state to go back to is the one from before the first try, not the one that
// the cut left.
func TestCutShortAndThenFails(t *testing.T) {
	eachStep(t, func(t *testing.T, f *fakeServer, before map[string]string, id string, n int) {
		wasOpen := f.postgres.open
		f.cutAt = n
		_, _ = f.apply()
		f.cutAt = 0
		if f.result.ID == id || f.closing {
			return
		}
		f.refuse = "ufw allow from " + office
		if f.family == hostsystem.RHEL {
			f.refuse = permanentRules + " --add-rich-rule public " + richText(rule{Ports: "6432", Source: office})
		}
		f.mustApply()
		if slices.ContainsFunc(f.ran, func(what string) bool { return strings.Contains(what, f.refuse) }) {
			return // it was done before the cut
		}
		if f.result.Failed != pgaccess.ReasonFirewall {
			t.Fatalf("result %+v", f.result)
		}
		f.wantOpen(wasOpen)
		if after := f.config(); !maps.Equal(after, before) {
			t.Errorf("files differ after %q", f.ran)
		}
	})
}

// eachStep runs a check for every step of opening, of changing the sources and
// of closing.
func eachStep(t *testing.T, check func(t *testing.T, f *fakeServer, before map[string]string, id string, n int)) {
	t.Helper()
	changes := map[string]func(f *fakeServer) string{
		"open": func(f *fakeServer) string { return f.ask(true, home, office) },
		"other sources": func(f *fakeServer) string {
			f.ask(true, home, six)
			f.mustApply()
			f.clients = map[string]string{"1": "203.0.113.7"}
			f.may = map[string]bool{home: true, six: true, office: true}
			return f.ask(true, office, six)
		},
		"close": func(f *fakeServer) string {
			f.ask(true, home, office)
			f.mustApply()
			return f.ask(false)
		},
	}
	for _, family := range []hostsystem.Family{hostsystem.Debian, hostsystem.RHEL} {
		for name, prepare := range changes {
			t.Run(string(family)+" "+name, func(t *testing.T) {
				f := newFakeOn(t, family)
				prepare(f)
				f.step = 0
				f.mustApply()
				steps := f.step
				if steps < 8 {
					t.Fatalf("only %d steps", steps)
				}
				for n := 1; n <= steps; n++ {
					f := newFakeOn(t, family)
					f.may = map[string]bool{home: true, office: true, six: true}
					id := prepare(f)
					before := f.config()
					f.step = 0
					check(t, f, before, id, n)
				}
			})
		}
	}
}

func TestPortOfAnotherProgram(t *testing.T) {
	f := newFake(t)
	before := f.config()
	f.portTaken = true
	f.ask(true, home)
	f.mustApply()
	f.wantOpen(false)
	if f.result.Open || f.result.Failed != pgaccess.ReasonPostgres || !maps.Equal(f.config(), before) {
		t.Errorf("result %+v", f.result)
	}
}

// closings runs a check on an open server of each family that the owner closes.
func closings(t *testing.T, check func(t *testing.T, f *fakeServer)) {
	t.Helper()
	for _, family := range []hostsystem.Family{hostsystem.Debian, hostsystem.RHEL} {
		t.Run(string(family), func(t *testing.T) {
			f := newFakeOn(t, family)
			f.ask(true, home)
			f.mustApply()
			check(t, f)
		})
	}
}

// PgBouncer goes on listening to other computers. The rest is closed, the result
// says so, and the rules of PgBouncer hold also after somebody makes it read its
// files again, as the scripts do that bring a new certificate.
func TestCloseWithPgBouncerThatDoesNotRestart(t *testing.T) {
	closings(t, func(t *testing.T, f *fakeServer) {
		f.refuse, f.stays = "restart pgbouncer", true
		id := f.ask(false)
		f.mustApply()
		if f.openNow() != [4]bool{false, true, false, false} {
			t.Errorf("open: %v", f.openNow())
		}
		if strings.Contains(f.files[userRules]+f.files[liveRules]+f.files[permanentRules], "203.0.113.7") && f.family == hostsystem.Debian {
			t.Error("the rule of the firewall is still there")
		}
		if got := f.result; got.ID != id || !got.Open || !got.Closing || got.Failed != pgaccess.ReasonPgBouncer || got.Host != "db.example.com" || !slices.Equal(got.Sources, []string{home}) {
			t.Errorf("result %+v", got)
		}
		f.reloadBouncer()
		f.guard("a new certificate")

		// Later runs do not try again: that would interrupt the programs of the owner.
		f.refuse = ""
		done, result := len(f.ran), f.result
		f.mustApply()
		if len(f.ran) != done || f.result.At != result.At {
			t.Errorf("ran %q", f.ran[done:])
		}
		f.ask(false)
		f.mustApply()
		f.wantClosed()
	})
}

// The server started again after such a closing. What was left behind goes without
// another restart.
func TestLaterRunFinishesAClosing(t *testing.T) {
	for _, refuse := range []string{"restart pgbouncer", "restart postgresql", "ufw delete", "--remove-rich-rule", "reload pgbouncer", "reload postgres"} {
		closings(t, func(t *testing.T, f *fakeServer) {
			f.refuse, f.stays = refuse, true
			f.ask(false)
			f.mustApply()
			f.refuse = ""
			if f.result.Failed == "" {
				t.Skip("not a step on this system")
			}
			f.boot()
			f.guard("start of the server")
			done := len(f.ran)
			f.mustApply()
			f.wantClosed()
			if slices.ContainsFunc(f.ran[done:], func(what string) bool { return strings.Contains(what, "restart") }) {
				t.Errorf("ran %q", f.ran[done:])
			}
		})
	}
}

// Nothing can be written, so nothing closes. The rest is tried all the same, and
// nothing opens.
func TestCloseWithAFullDisk(t *testing.T) {
	closings(t, func(t *testing.T, f *fakeServer) {
		f.refuse = "write "
		f.ask(false)
		f.mustApply()
		if !f.result.Open || f.result.Failed != pgaccess.ReasonPostgres || f.files[userRules] != newFakeOn(t, f.family).files[userRules] {
			t.Errorf("result %+v, rules %s", f.result, f.files[userRules])
		}
		// Later runs still renew the lists, but open nothing.
		f.refuse, f.roles = "", append(f.roles, "newboss")
		f.mustApply()
		if !f.result.Open || !strings.Contains(f.postgres.hba, "newboss") {
			t.Errorf("result %+v, rules %s", f.result, f.postgres.hba)
		}
		// When that is not possible either, closing is tried again.
		few := f.roles
		f.roles = manyRoles()
		f.mustApply()
		f.wantClosed()
		if f.result.Because != pgaccess.ReasonTooManyRoles {
			t.Errorf("result %+v", f.result)
		}
		// Only the record of the change finds no room.
		f.roles = few
		f.ask(true, home)
		f.mustApply()
		f.refuse = "write " + undoFile
		f.ask(false)
		f.mustApply()
		f.wantClosed()
	})
}

// The record of an opening that was cut short must not open the server after the
// owner closed it, also when that is cut short as well and leaves no record.
func TestCloseForgetsAnOpeningThatWasCutShort(t *testing.T) {
	closings(t, func(t *testing.T, f *fakeServer) {
		cutAfter := func(change string) {
			f.after = func(what string) {
				if strings.Contains(what, change) {
					panic(cut{})
				}
			}
			if wasCut, _ := f.apply(); !wasCut {
				t.Fatal("not cut")
			}
			f.after = nil
		}
		f.ask(true, office)
		cutAfter("reload postgres")
		f.ask(false)
		f.refuse = "write " + undoFile
		cutAfter("restart postgresql")
		f.refuse = ""
		delete(f.files, pgaccess.RequestFile)
		f.mustApply()
		if f.postgres.open {
			t.Error("open again")
		}
	})
}

// A rule that stayed in the firewall lets in nobody. What listens does.
func TestResultNamesWhatStillListens(t *testing.T) {
	closings(t, func(t *testing.T, f *fakeServer) {
		f.ask(false)
		f.step, f.breakAt = 0, 2
		f.refuse, f.stays = "restart pgbouncer", true
		f.mustApply()
		if !strings.Contains(f.broken, "delete") && !strings.Contains(f.broken, "--remove") {
			t.Fatalf("broke %q", f.broken)
		}
		if f.result.Failed != pgaccess.ReasonPgBouncer {
			t.Errorf("result %+v", f.result)
		}
	})
}

// The record of a change that was done stayed behind. The state from before the next
// change is the one that this change made.
func TestRecordOfAChangeThatWasDone(t *testing.T) {
	f := newFake(t)
	f.refuse = "remove " + undoFile
	f.ask(true, home)
	if _, err := f.apply(); err == nil || !f.result.Open {
		t.Fatalf("result %+v, %v", f.result, err)
	}
	f.refuse = "reload pgbouncer"
	f.ask(true, office)
	f.apply()
	f.wantOpen(true)
	if !slices.Equal(f.result.Sources, []string{home}) || f.result.Failed != pgaccess.ReasonPgBouncer {
		t.Errorf("result %+v", f.result)
	}
}

// A closing that is stopped, as by a server that shuts down, leaves files that say
// closed. The next run does the rest.
func TestStoppedClosingGoesOn(t *testing.T) {
	closings(t, func(t *testing.T, f *fakeServer) {
		id := f.ask(false)
		ctx, stop := context.WithCancel(context.Background())
		f.after = func(string) { stop() }
		if err := f.job().Apply(ctx); !errors.Is(err, context.Canceled) {
			t.Fatalf("got %v", err)
		}
		f.after = nil
		f.boot()
		f.wantOpen(false)
		f.mustApply()
		f.wantClosed()
		if f.result.ID != id {
			t.Errorf("result %+v", f.result)
		}
	})
}

func TestStoppedJobTakesTheChangeBack(t *testing.T) {
	f := newFake(t)
	before := f.config()
	f.ask(true, home)
	ctx, stop := context.WithCancel(context.Background())
	f.after = func(what string) {
		if strings.Contains(what, "restart pgbouncer") {
			stop()
		}
	}
	if err := f.job().Apply(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v", err)
	}
	f.wantOpen(false)
	if f.result.ID != "" {
		t.Errorf("answered with %+v", f.result)
	}
	after := f.config()
	delete(after, undoFile)
	if !maps.Equal(after, before) {
		t.Error("files differ")
	}
	f.after = nil
	f.mustApply()
	f.wantOpen(true)
}

func TestHostileRequests(t *testing.T) {
	const id = "0123456789abcdef0123456789abcdef"
	for name, tc := range map[string]struct {
		body     string
		answered bool
	}{
		"line in a source":       {`{"id":"` + id + `","open":true,"host":"db.example.com","sources":["10.0.0.1/32 trust\nhost all all 0.0.0.0/0"]}`, true},
		"line in the host":       {`{"id":"` + id + `","open":true,"host":"db.example.com\nhost all all all trust","sources":["10.0.0.1"]}`, true},
		"name as a source":       {`{"id":"` + id + `","open":true,"host":"db.example.com","sources":["all"]}`, true},
		"no source":              {`{"id":"` + id + `","open":true,"host":"db.example.com"}`, true},
		"too many sources":       {`{"id":"` + id + `","open":true,"host":"db.example.com","sources":["` + strings.Join(manyAddresses(33), `","`) + `"]}`, true},
		"wrong ID":               {`{"id":"../../etc/passwd","open":true,"host":"db.example.com","sources":["10.0.0.1"]}`, false},
		"ID with a line":         {`{"id":"` + id + `\n","open":true,"host":"db.example.com","sources":["10.0.0.1"]}`, false},
		"no JSON":                {`open please`, false},
		"JSON with a second one": {`{"id":"` + id + `","open":false}{"id":"` + id + `","open":true}`, false},
		"larger than allowed":    {`{"id":"` + id + `","open":false,"host":"` + strings.Repeat("a", maxRequestBytes) + `"}`, false},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFake(t)
			f.files[pgaccess.RequestFile] = tc.body
			before := f.config()
			f.mustApply()
			f.wantOpen(false)
			if !maps.Equal(f.config(), before) {
				t.Error("files changed")
			}
			want := pgaccess.Result{}
			if tc.answered {
				want = pgaccess.Result{ID: id, Failed: pgaccess.ReasonInvalid}
			}
			if f.result.ID != want.ID || f.result.Failed != want.Failed || f.result.Open || f.result.At.IsZero() {
				t.Errorf("result %+v", f.result)
			}
		})
	}
}

// The console has long told the owner that nobody answered.
func TestOpeningRequestWaitsNotForEver(t *testing.T) {
	for name, at := range map[string]time.Time{
		"old":                   time.Now().Add(-pgaccess.RequestLife - time.Second),
		"after the clock moved": time.Now().Add(time.Hour),
		"without a time":        {},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFake(t)
			req := pgaccess.Request{ID: strings.Repeat("a", 32), Open: true, Host: "db.example.com", Sources: []string{home}, At: at}
			f.write(req)
			f.mustApply()
			f.wantClosed()
			if f.result.ID != req.ID || f.result.Failed != pgaccess.ReasonTooLate || f.result.Closing {
				t.Errorf("result %+v", f.result)
			}

			// Cut short before that time was over.
			f.ask(true, home)
			f.after = func(what string) {
				if strings.Contains(what, "restart pgbouncer") {
					panic(cut{})
				}
			}
			f.apply()
			f.after = nil
			req.ID = strings.Repeat("b", 32)
			f.write(req)
			f.mustApply()
			if f.wantClosed(); f.result.Failed != pgaccess.ReasonTooLate {
				t.Errorf("result %+v", f.result)
			}

			f.ask(true, home)
			f.mustApply()
			f.write(pgaccess.Request{ID: strings.Repeat("c", 32), At: at})
			f.mustApply()
			if f.wantClosed(); f.result.Failed != "" {
				t.Errorf("result %+v", f.result)
			}
		})
	}
}

// Something in place of the request ends the path unit, and that can only start
// again when it is gone.
func TestRemovesWhatIsNoRequest(t *testing.T) {
	f := newFake(t)
	f.ask(true, home)
	f.mustApply()
	delete(f.files, pgaccess.RequestFile)
	f.unreadable = map[string]error{pgaccess.RequestFile: errors.New("too many levels of symbolic links")}
	id, before := f.result.ID, f.config()
	f.mustApply()
	if len(f.unreadable) != 0 {
		t.Error("it is still there")
	}
	f.wantOpen(true)
	if f.result.ID != id || f.result.Failed != "" || !maps.Equal(f.config(), before) {
		t.Errorf("result %+v", f.result)
	}

	f.unreadable = map[string]error{pgaccess.RequestFile: errors.New("a directory with files in it")}
	f.kept = pgaccess.RequestFile + ".aside-abc"
	f.mustApply()
	if len(f.unreadable) != 0 || !strings.Contains(f.log.String(), "kept="+f.kept) {
		t.Errorf("the owner cannot find it: %s", f.log.String())
	}

	f.unreadable = map[string]error{pgaccess.RequestFile: errors.New("a directory with files in it")}
	f.refuse = "remove " + pgaccess.RequestFile
	f.mustApply()
	if f.result.ID != id {
		t.Errorf("result %+v", f.result)
	}
}

// A job that cannot see who listens must not say that nobody does.
func TestBlind(t *testing.T) {
	for name, managed := range map[string]bool{"cluster of Redgres": true, "another cluster": false} {
		f := newFake(t)
		f.ask(true, home)
		f.mustApply()
		if !managed {
			delete(f.files, targetsFile)
		}
		f.blind = true
		f.mustApply()
		if !f.result.Open {
			t.Errorf("%s: result %+v", name, f.result)
		}
	}
}

// The timer starts the job every hour.
func TestHourlyRunIsQuiet(t *testing.T) {
	for name, tc := range map[string]struct {
		family  hostsystem.Family
		prepare func(f *fakeServer)
		asks    int // how many programs it runs, at most
	}{
		"closed, UFW":            {hostsystem.Debian, func(*fakeServer) {}, 1},
		"closed, firewalld":      {hostsystem.RHEL, func(*fakeServer) {}, 1},
		"not managed":            {hostsystem.Debian, func(f *fakeServer) { delete(f.files, targetsFile) }, 1},
		"open, UFW":              {hostsystem.Debian, func(f *fakeServer) { f.ask(true, home, six) }, 5},
		"open, firewalld":        {hostsystem.RHEL, func(f *fakeServer) { f.ask(true, home, six) }, 10},
		"open, UFW without IPv6": {hostsystem.Debian, func(f *fakeServer) { f.files["/etc/default/ufw"] = "IPV6=no\n"; f.ask(true, six) }, 5},
		"open, firewalld that lets everything in": {hostsystem.RHEL, func(f *fakeServer) {
			f.zones = map[string]string{"public (default, active)": "  target: ACCEPT\n  interfaces: eth0\n  sources: \n"}
			f.ask(true, home)
		}, 10},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFakeOn(t, tc.family)
			tc.prepare(f)
			f.mustApply()
			f.log.Reset()
			f.asked, f.ran = nil, nil
			f.result.Renewed = f.result.Renewed.Add(-time.Hour)
			renewed := f.result.Renewed
			f.mustApply()
			// While it is open, the result says when the rules were the newest.
			if f.result.Open && (!slices.Equal(f.ran, []string{"publish " + f.result.ID}) || !f.result.Renewed.After(renewed)) || !f.result.Open && f.ran != nil {
				t.Errorf("ran %q, result %+v", f.ran, f.result)
			}
			if len(f.asked) > tc.asks {
				t.Errorf("asked %d times: %q", len(f.asked), f.asked)
			}
			if f.log.Len() != 0 {
				t.Errorf("logged %s", f.log.String())
			}
		})
	}
}

func manyAddresses(n int) []string {
	list := make([]string, n)
	addr := netip.MustParseAddr("10.0.0.1")
	for i := range list {
		list[i], addr = addr.String(), addr.Next()
	}
	return list
}

func TestOnlySettingsThatRedgresWrote(t *testing.T) {
	for name, spoil := range map[string]func(f *fakeServer){
		"no record":         func(f *fakeServer) { delete(f.files, targetsFile) },
		"no cluster":        func(f *fakeServer) { f.files[targetsFile] = "pgbouncer=0\n" },
		"path as a cluster": func(f *fakeServer) { f.files[targetsFile] = "postgres_cluster=../main\n" },
		"no drop-in":        func(f *fakeServer) { delete(f.files, listenPath) },
		"other drop-in":     func(f *fakeServer) { f.files[listenPath] = "listen_addresses = '10.0.0.5'\n" },
		"ALTER SYSTEM": func(f *fakeServer) {
			f.settings = "5432|" + hbaPath + "|/var/lib/postgresql/18/main/postgresql.auto.conf"
		},
		"other port":             func(f *fakeServer) { f.settings = "5433|" + hbaPath + "|" + listenPath },
		"damaged marks":          func(f *fakeServer) { f.files[hbaPath] += blockBegin + "\n" },
		"other PgBouncer":        func(f *fakeServer) { f.files[bouncerINI] = strings.Replace(freshINI, "scram-sha-256", "md5", 1) },
		"PgBouncer with include": func(f *fakeServer) { f.files[bouncerINI] += "%include /etc/pgbouncer/more.ini\n" },
	} {
		t.Run(name, func(t *testing.T) {
			f := newFake(t)
			spoil(f)
			before := f.config()
			id := f.ask(true, home)
			f.mustApply()
			if f.result.ID != id || f.result.Failed != pgaccess.ReasonNotManaged || f.result.Open {
				t.Errorf("result %+v", f.result)
			}
			if !maps.Equal(f.config(), before) || len(f.ran) != 1 {
				t.Errorf("not left alone: %q", f.ran)
			}
		})
	}
}

func TestWithoutARequest(t *testing.T) {
	f := newFake(t)
	f.mustApply()
	if got := f.result; got.ID != "" || got.Open || got.Failed != "" || got.At.IsZero() {
		t.Errorf("fresh server: %+v", got)
	}
	if len(f.ran) != 1 {
		t.Errorf("ran %q", f.ran)
	}

	f = newFake(t)
	delete(f.files, targetsFile)
	f.mustApply()
	if got := f.result; got.ID != "" || got.Failed != pgaccess.ReasonNotManaged {
		t.Errorf("a cluster of the owner: %+v", got)
	}
	f.files[targetsFile] = "postgres_cluster=18/main\npgbouncer=1\npgbouncer_user=postgres\n"
	f.mustApply()
	if got := f.result; got.Failed != "" {
		t.Errorf("after the installer recorded the cluster: %+v", got)
	}
}

func TestLaterRunsKeepTheAnswer(t *testing.T) {
	f := newFake(t)
	f.refuse = "restart pgbouncer"
	id := f.ask(true, home)
	f.mustApply()
	f.refuse = ""
	f.boot()
	f.mustApply()
	if f.result.ID != id || f.result.Failed != pgaccess.ReasonPgBouncer || f.result.Open {
		t.Errorf("result %+v", f.result)
	}
	delete(f.files, pgaccess.RequestFile)
	f.mustApply()
	if f.result.ID != id || f.result.Failed != pgaccess.ReasonPgBouncer {
		t.Errorf("result %+v", f.result)
	}
}

// The owner closed the server in the files. No run may open it again, and the
// console must not go on saying that it is open.
func TestClosedByHand(t *testing.T) {
	f := newFake(t)
	id := f.ask(true, home)
	f.mustApply()
	f.files[listenPath], f.files[hbaPath], f.files[bouncerINI] = listenClosed, freshHBA, freshINI
	f.boot()
	done := len(f.ran)
	f.mustApply()
	f.wantOpen(false)
	if f.result.ID != id || f.result.Open || f.result.Sources != nil {
		t.Errorf("result %+v", f.result)
	}
	if len(f.ran) != done+1 {
		t.Errorf("ran %q", f.ran[done:])
	}
}

func TestLaterRunsRenewTheLists(t *testing.T) {
	f := newFake(t)
	f.ask(true, home)
	f.mustApply()
	f.roles = append(f.roles, "newboss")
	f.own = f.own[:1]
	done := len(f.ran)
	f.mustApply()
	for _, rules := range []string{f.postgres.hba, f.bouncer.hba} {
		if !strings.Contains(rules, `host all "newboss" all reject`) {
			t.Errorf("a new superuser is let in:\n%s", rules)
		}
	}
	if strings.Contains(f.bouncer.hba, "2001:db8::9") {
		t.Error("an address that the server lost is still let in")
	}
	for _, what := range f.ran[done:] {
		if strings.Contains(what, "restart") {
			t.Errorf("ran %q", what)
		}
	}
}

func TestRequestWrittenWhileTheJobRuns(t *testing.T) {
	f := newFake(t)
	first := f.ask(true, home)
	var second string
	f.after = func(what string) {
		if what == "publish "+first {
			second = f.ask(false)
		}
	}
	f.mustApply()
	if f.result.ID != second || f.result.Open {
		t.Errorf("result %+v", f.result)
	}
	f.wantOpen(false)
}

func TestAgainStartsTheJobOnlyForARequestThatWaits(t *testing.T) {
	f := newFake(t)
	again := func() int {
		t.Helper()
		done := len(f.ran)
		if err := f.job().Again(context.Background()); err != nil {
			t.Fatal(err)
		}
		return len(f.ran) - done
	}
	if again() != 0 {
		t.Error("started without a request")
	}
	f.files[pgaccess.RequestFile] = "{}"
	if again() != 0 {
		t.Error("started for a request that cannot be answered")
	}
	f.ask(true, home)
	if again() != 1 || f.ran[0] != "systemctl start --no-block redgres-access.service" {
		t.Errorf("ran %q", f.ran)
	}
	f.mustApply()
	if again() != 0 {
		t.Error("started for a request that was answered")
	}
}

// Whoever may create roles could otherwise end the renewal with one of them.
func TestEveryRoleCanBeRefused(t *testing.T) {
	for role, postgres := range map[string]string{
		"/x":                         `/^\u002fx$`,
		"/.*":                        `/^\u002f\u002e\u002a$`,
		"a\nhost all all all trust ": `/^a\u000ahost\u0020all\u0020all\u0020all\u0020trust\u0020$`,
		"caf\xe9 1":                  `/^caf\u00e9\u00201$`, // as an old encoding writes it
		`a "b", #\`:                  `"a ""b"", #\"`,
	} {
		f := newFake(t)
		f.roles, f.others = append(f.roles, role), []string{"shop", "all", "odd\nname"}
		f.ask(true, home)
		f.mustApply()
		f.wantOpen(true)
		if line := "\nhost all " + postgres + " all reject\n"; !strings.Contains(f.postgres.hba, line) || strings.Count(f.postgres.hba, " reject\n") != len(f.roles)+len(ownDatabases) {
			t.Errorf("%q: PostgreSQL has %s", role, f.postgres.hba)
		}
		// Where PgBouncer cannot hold the name, it lets in the others by name.
		listed, all := strings.Contains(f.bouncer.hba, `hostssl all "all","shop" `+home+" "), strings.Contains(f.bouncer.hba, "hostssl all all")
		if byName := strings.Contains(f.bouncer.hba, "host all "+quoted(role)+" all reject\n"); listed == all || byName != all {
			t.Errorf("%q: PgBouncer has %s", role, f.bouncer.hba)
		}
	}
}

// Whoever may create roles decides how they are in one another.
func TestMembersOfPowerfulRoles(t *testing.T) {
	var chain []string
	links := [][2]string{{"boss", "c0"}}
	for i := range 20_000 {
		chain = append(chain, fmt.Sprintf("c%d", i))
		if i > 0 {
			links = append(links, [2]string{chain[i-1], chain[i]})
		}
	}
	for name, test := range map[string]struct {
		powerful, others []string
		members          [][2]string
		refused, letIn   []string
	}{
		"nobody":               {nil, []string{"shop"}, nil, nil, []string{"shop"}},
		"a long chain":         {nil, append(chain, "shop"), links, chain, []string{"shop"}},
		"a ring":               {nil, []string{"a", "b", "shop"}, [][2]string{{"a", "b"}, {"b", "a"}, {"boss", "b"}}, []string{"a", "b"}, []string{"shop"}},
		"a ring of others":     {nil, []string{"a", "b"}, [][2]string{{"a", "b"}, {"b", "a"}}, nil, []string{"a", "b"}},
		"in it twice":          {nil, []string{"a", "shop"}, [][2]string{{"boss", "a"}, {"boss", "a"}, {"redgres_admin", "a"}}, []string{"a"}, []string{"shop"}},
		"the other way round":  {nil, []string{"shop"}, [][2]string{{"shop", "redgres_admin"}, {"shop", "boss"}}, nil, []string{"shop"}},
		"a role of PostgreSQL": {[]string{"pg_write_server_files"}, []string{"pg_monitor", "a", "b"}, [][2]string{{"pg_write_server_files", "a"}, {"pg_monitor", "b"}}, []string{"a"}, []string{"b"}},
		"any name":             {[]string{"+1 2"}, []string{"odd\nname", "caf\xe9 = !", " x"}, [][2]string{{"+1 2", "odd\nname"}, {"odd\nname", "caf\xe9 = !"}}, []string{"+1 2", "odd\nname", "caf\xe9 = !"}, []string{" x"}},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFake(t)
			f.roles, f.others, f.members = append(f.roles, test.powerful...), test.others, test.members
			job := f.job()
			c, err := job.cluster()
			if err != nil {
				t.Fatal(err)
			}
			refused, letIn, err := job.roles(context.Background(), c)
			want := append([]string{"boss", "postgres", "redgres_admin"}, test.refused...)
			if err != nil || !slices.Equal(refused, slices.Sorted(slices.Values(want))) || !slices.Equal(letIn, slices.Sorted(slices.Values(test.letIn))) {
				t.Errorf("refused %.300q, let in %.300q, %v", refused, letIn, err)
			}
		})
	}
}

// when fails the questions that contain a text.
func when(text string, err error) func(query string) error {
	return func(query string) error {
		if strings.Contains(query, text) {
			return fmt.Errorf("psql: %w: ", err)
		}
		return nil
	}
}

// manyRoles are more than the rules can name in a file that the job can still read.
func manyRoles() []string {
	roles := []string{"postgres", "redgres_admin", "boss"}
	for i := range maxConfigBytes / 40 {
		roles = append(roles, fmt.Sprintf("another_role_with_a_long_name_%d", i))
	}
	return roles
}

// Whoever may create roles can make the lists too long. The rules from before would
// let in every superuser that comes after them.
func TestTooManyRoles(t *testing.T) {
	const tooLong = "would get larger than"
	for name, test := range map[string]struct {
		create func(f *fakeServer)
		log    string
	}{
		"refused": {func(f *fakeServer) { f.roles = manyRoles() }, tooLong},
		"let in by name": {func(f *fakeServer) {
			f.roles, f.others = append(f.roles, "odd\nname"), manyRoles()[3:]
		}, tooLong},
		"refused as members": {func(f *fakeServer) {
			f.others = manyRoles()[3:]
			for _, name := range f.others {
				f.members = append(f.members, [2]string{"boss", name})
			}
		}, tooLong},
		"more than the job reads": {func(f *fakeServer) {
			for i := range maxRoles {
				f.others = append(f.others, fmt.Sprintf("r%d", i))
			}
		}, "250000 roles"},
		"more memberships than the job reads": {func(f *fakeServer) {
			f.others = []string{"shop"}
			f.members = slices.Repeat([][2]string{{"shop", "boss"}}, maxMembers+1)
		}, "500000 memberships"},
		"PostgreSQL does not get done with them": {func(f *fakeServer) {
			f.noAnswer = when("pg_auth_members", context.DeadlineExceeded)
		}, "deadline exceeded"},
	} {
		t.Run(name, func(t *testing.T) {
			closings(t, func(t *testing.T, f *fakeServer) {
				id, few := f.result.ID, f.roles
				test.create(f)
				f.mustApply()
				f.wantClosed()
				if got := f.result; got.ID != id || !got.Closing || got.Because != pgaccess.ReasonTooManyRoles || got.Failed != "" {
					t.Errorf("result %+v", got)
				}
				if !strings.Contains(f.log.String(), test.log) {
					t.Errorf("log %s", f.log.String())
				}

				done, result := len(f.ran), f.result
				f.mustApply()
				if len(f.ran) != done || f.result.Because != result.Because {
					t.Errorf("ran %q, result %+v", f.ran[done:], f.result)
				}

				f.ask(true, home)
				f.mustApply()
				f.wantClosed()
				if got := f.result; got.Failed != pgaccess.ReasonTooManyRoles || got.Closing || got.Because != "" {
					t.Errorf("opened again: %+v", got)
				}

				f.roles, f.others, f.members, f.noAnswer = few, nil, nil, nil
				f.ask(true, home)
				f.mustApply()
				f.wantOpen(true)
				if got := f.result; got.Failed != "" || got.Because != "" {
					t.Errorf("without the roles: %+v", got)
				}
			})
		})
	}
}

// The next run would find the same, so the server does not stay open.
func TestSettingsChangedByHandWhileOpen(t *testing.T) {
	for name, change := range map[string]func(f *fakeServer){
		"ALTER SYSTEM": func(f *fakeServer) {
			f.settings = "5432|" + hbaPath + "|/var/lib/postgresql/18/main/postgresql.auto.conf"
		},
		"the lines of Redgres": func(f *fakeServer) {
			f.files[hbaPath] = strings.Replace(f.files[hbaPath], blockHost+"db.example.com\n", "", 1)
		},
		"PostgreSQL closed": func(f *fakeServer) {
			f.files[listenPath] = listenClosed
			f.startPostgres()
		},
	} {
		t.Run(name, func(t *testing.T) {
			closings(t, func(t *testing.T, f *fakeServer) {
				change(f)
				f.mustApply()
				f.wantClosed()
				if got := f.result; got.Because != pgaccess.ReasonNotManaged || got.Failed != "" {
					t.Errorf("result %+v", got)
				}
			})
		})
	}
}

// What passes by itself closes nothing. The result keeps the time at which the rules
// were the newest, and is not written again as long as they are not.
func TestRulesThatCannotBeRenewedNow(t *testing.T) {
	for name, trouble := range map[string]func(f *fakeServer) (over func()){
		"PostgreSQL is down": func(f *fakeServer) func() {
			f.postgres.up = false
			return f.startPostgres
		},
		"PostgreSQL answers nothing": func(f *fakeServer) func() {
			f.noAnswer = when("", context.DeadlineExceeded)
			return func() { f.noAnswer = nil }
		},
		"PostgreSQL stops answering at the question about the roles": func(f *fakeServer) func() {
			f.noAnswer = func(query string) error {
				if strings.Contains(query, "current_setting") {
					return nil
				}
				return context.DeadlineExceeded
			}
			return func() { f.noAnswer = nil }
		},
		"PostgreSQL goes down at the question about the roles": func(f *fakeServer) func() {
			f.noAnswer = when("pg_auth_members", errors.New("no server"))
			return func() { f.noAnswer = nil }
		},
		"PgBouncer is down": func(f *fakeServer) func() {
			f.bouncer.up = false
			return f.startBouncer
		},
		"full disk": func(f *fakeServer) func() {
			f.refuse = "write "
			return func() { f.refuse = "" }
		},
		"PostgreSQL does not read its files": func(f *fakeServer) func() {
			f.refuse = "reload postgres"
			return func() { f.refuse = "" }
		},
		"PgBouncer does not read its files": func(f *fakeServer) func() {
			f.refuse = "reload pgbouncer"
			return func() { f.refuse = "" }
		},
		"a line that PostgreSQL does not accept": func(f *fakeServer) func() {
			f.badLines = 1
			return func() { f.badLines = 0 }
		},
		// PostgreSQL would not start again.
		"such a line and too many roles": func(f *fakeServer) func() {
			few := f.roles
			f.badLines, f.roles = 1, manyRoles()
			return func() { f.badLines, f.roles = 0, few }
		},
	} {
		t.Run(name, func(t *testing.T) {
			closings(t, func(t *testing.T, f *fakeServer) {
				f.result.Renewed = f.result.Renewed.Add(-time.Hour)
				opened := f.result
				f.roles = append(f.roles, "newboss")
				over := trouble(f)
				f.ran = nil
				for range 2 {
					f.mustApply()
					if got := f.result; got.Renewed != opened.Renewed || got.At != opened.At || !got.Open || got.Because != "" {
						t.Fatalf("result %+v", got)
					}
				}
				if slices.ContainsFunc(f.ran, func(what string) bool { return strings.Contains(what, "restart") }) {
					t.Errorf("ran %q", f.ran)
				}
				over()
				f.mustApply()
				f.wantOpen(true)
				if !f.result.Renewed.After(opened.Renewed) || !strings.Contains(f.postgres.hba, "newboss") || !strings.Contains(f.bouncer.hba, "newboss") {
					t.Errorf("result %+v, rules %s", f.result, f.postgres.hba)
				}
				if f.files[undoFile] != "" {
					t.Error("the record stayed")
				}
			})
		})
	}
}

// The files alone do not tell whether the services have read them.
func TestRenewalCanBeCutShort(t *testing.T) {
	closings(t, func(t *testing.T, f *fakeServer) {
		f.roles, f.own, f.step = append(f.roles, "newboss"), f.own[:1], 0
		f.mustApply()
		steps := f.step
		if steps < 5 {
			t.Fatalf("only %d steps", steps)
		}
		for n := 1; n <= steps; n++ {
			f := newFakeOn(t, f.family)
			f.ask(true, home)
			f.mustApply()
			f.roles, f.own, f.step, f.cutAt = append(f.roles, "newboss"), f.own[:1], 0, n
			if wasCut, _ := f.apply(); !wasCut {
				t.Fatal("not cut")
			}
			f.cutAt = 0
			f.mustApply()
			f.wantOpen(true)
			if f.postgres.hba != f.files[hbaPath] || f.bouncer.hba != f.files[bouncerHBA] || !strings.Contains(f.postgres.hba, "newboss") {
				t.Errorf("step %d: a service still uses old rules", n)
			}
		}
	})
}

// A closing of the job itself ends like one of the owner, and nobody forgets why.
func TestClosingByItselfCanBeCutShort(t *testing.T) {
	for _, boot := range []bool{false, true} {
		closings(t, func(t *testing.T, f *fakeServer) {
			f.roles, f.step = manyRoles(), 0
			f.mustApply()
			steps := f.step
			if steps < 8 {
				t.Fatalf("only %d steps", steps)
			}
			for n := 1; n <= steps; n++ {
				f := newFakeOn(t, f.family)
				id := f.ask(true, home)
				f.mustApply()
				few := f.roles
				f.roles, f.step, f.cutAt = manyRoles(), 0, n
				if wasCut, _ := f.apply(); !wasCut {
					t.Fatal("not cut")
				}
				f.cutAt = 0
				if strings.Contains(f.files[undoFile], pgaccess.ReasonTooManyRoles) {
					// What made it close does not matter any more.
					f.roles = few
				}
				if boot {
					f.boot()
					f.guard("start of the server")
				}
				f.mustApply()
				f.wantClosed()
				if got := f.result; got.ID != id || got.Because != pgaccess.ReasonTooManyRoles || got.Failed != "" {
					t.Fatalf("step %d: result %+v", n, got)
				}
			}
		})
	}
}

// Like a closing of the owner, it is not tried again every hour.
func TestClosingByItselfThatFails(t *testing.T) {
	for refuse, reason := range map[string]string{"restart postgresql": pgaccess.ReasonPostgres, "restart pgbouncer": pgaccess.ReasonPgBouncer} {
		closings(t, func(t *testing.T, f *fakeServer) {
			f.roles, f.refuse, f.stays = manyRoles(), refuse, true
			f.mustApply()
			want := func() {
				t.Helper()
				if got := f.result; !got.Open || !got.Closing || got.Because != pgaccess.ReasonTooManyRoles || got.Failed != reason {
					t.Errorf("result %+v", got)
				}
			}
			want()
			f.refuse = ""
			f.mustApply()
			done := len(f.ran)
			f.mustApply()
			if len(f.ran) != done {
				t.Errorf("ran %q", f.ran[done:])
			}
			want()
			f.boot()
			f.mustApply()
			f.wantClosed()
			if got := f.result; got.Because != pgaccess.ReasonTooManyRoles || got.Failed != "" {
				t.Errorf("after a start: %+v", got)
			}
		})
	}
}

// The owner asks for something while a closing of the job itself is cut short.
func TestRequestAfterAClosingByItselfWasCutShort(t *testing.T) {
	closings(t, func(t *testing.T, f *fakeServer) {
		few := f.roles
		f.roles, f.stays = manyRoles(), true
		f.after = func(what string) {
			if strings.Contains(what, "restart postgresql") {
				panic(cut{})
			}
		}
		if wasCut, _ := f.apply(); !wasCut {
			t.Fatal("not cut")
		}
		f.after = nil
		id := f.ask(true, office)
		f.mustApply()
		f.wantClosed()
		if got := f.result; got.ID != id || got.Failed != pgaccess.ReasonTooManyRoles {
			t.Errorf("result %+v", got)
		}
		f.roles = few
		f.ask(true, office)
		f.mustApply()
		f.wantOpen(true)
	})
}

// JSON writes some characters as six, and any role may have them in its name.
func TestRecordHoldsEveryName(t *testing.T) {
	f := newFake(t)
	for i := range 10_000 {
		f.roles = append(f.roles, fmt.Sprintf("%s%d", strings.Repeat("&", 55), i))
	}
	f.ask(true, home)
	f.mustApply()
	before := f.config()
	f.after = func(what string) {
		if what == "reload postgres" {
			panic(cut{})
		}
	}
	f.ask(true, office)
	if wasCut, _ := f.apply(); !wasCut {
		t.Fatal("not cut")
	}
	f.after = nil
	delete(f.files, pgaccess.RequestFile)
	f.mustApply()
	if !maps.Equal(f.config(), before) {
		t.Error("the state from before is not back")
	}
}

// The rules are as old as before the change that failed.
func TestFailedChangeRenewsNothing(t *testing.T) {
	closings(t, func(t *testing.T, f *fakeServer) {
		f.result.Renewed = f.result.Renewed.Add(-time.Hour)
		renewed := f.result.Renewed
		f.badLines = 1
		f.ask(true, office)
		f.mustApply()
		if got := f.result; !got.Open || got.Failed != pgaccess.ReasonPostgres || got.Renewed != renewed {
			t.Errorf("result %+v", got)
		}
	})
}

// PgBouncer came to the server after the owner had opened it. It stays closed, and the
// rules of PostgreSQL are renewed.
func TestPgBouncerInstalledLater(t *testing.T) {
	f := newFake(t)
	with := f.files[targetsFile]
	f.files[targetsFile] = strings.Replace(with, "pgbouncer=1", "pgbouncer=0", 1)
	f.ask(true, home)
	f.mustApply()
	f.files[targetsFile], f.roles = with, append(f.roles, "newboss")
	before := f.files[userRules]
	f.mustApply()
	if !strings.Contains(f.postgres.hba, "newboss") || f.bouncer.open || f.files[userRules] != before {
		t.Errorf("rules %s, firewall %s", f.postgres.hba, f.files[userRules])
	}
}

func TestWithoutPgBouncer(t *testing.T) {
	f := newFake(t)
	f.files[targetsFile] = "postgres_cluster=18/main\npgbouncer=0\npgbouncer_user=postgres\n"
	delete(f.files, bouncerINI)
	f.bouncer.up = false
	f.ask(true, home)
	f.mustApply()
	if !f.result.Open || f.result.Failed != "" || !f.postgres.open {
		t.Errorf("result %+v", f.result)
	}
	if !strings.Contains(f.files[userRules], "allow tcp 5432 0.0.0.0/0") {
		t.Errorf("firewall:\n%s", f.files[userRules])
	}
}

// The settings are not the ones of Redgres any more. What listens still counts.
func TestOpenWithoutAClusterOfRedgres(t *testing.T) {
	for _, pooled := range []bool{false, true} {
		closings(t, func(t *testing.T, f *fakeServer) {
			if pooled {
				f.files[listenPath] = listenClosed
				f.startPostgres()
			} else {
				f.files[bouncerINI] = freshINI
				f.startBouncer()
			}
			f.files[targetsFile] = "postgres_cluster=17/other\npgbouncer=1\npgbouncer_user=postgres\n"
			f.mustApply()
			if !f.result.Open || f.result.Failed != pgaccess.ReasonNotManaged || f.result.Sources != nil {
				t.Errorf("result %+v", f.result)
			}
			f.postgres.open, f.bouncer.open = false, false
			f.mustApply()
			if f.result.Open {
				t.Errorf("closed by hand: %+v", f.result)
			}
		})
	}
}

func TestClose(t *testing.T) {
	f := newFake(t)
	f.ask(true, home)
	f.mustApply()
	f.unreadable = map[string]error{pgaccess.RequestFile: errors.New("a directory with files in it")}
	f.refuse = "remove " + pgaccess.RequestFile
	if err := f.job().Close(context.Background(), strings.Repeat("d", 32)); err != nil {
		t.Fatal(err)
	}
	f.wantOpen(false)
	f.refuse, f.unreadable = "", nil
	f.ask(true, home)
	f.mustApply()
	f.ask(true, home, office) // not applied yet
	const id = "ffffffffffffffffffffffffffffffff"
	if err := f.job().Close(context.Background(), id); err != nil {
		t.Fatal(err)
	}
	f.mustApply()
	f.wantOpen(false)
	if f.result.ID != id || f.result.Open {
		t.Errorf("result %+v", f.result)
	}
	delete(f.files, targetsFile)
	if err := f.job().Close(context.Background(), strings.Repeat("e", 32)); err == nil {
		t.Error("closing a cluster of the owner did not fail")
	}
}

func TestResultNamesTheFirewall(t *testing.T) {
	for name, tc := range map[string]struct {
		family hostsystem.Family
		turn   func(f *fakeServer)
		want   string
	}{
		"UFW":              {hostsystem.Debian, func(*fakeServer) {}, pgaccess.FirewallOn},
		"UFW is off":       {hostsystem.Debian, func(f *fakeServer) { f.ufwActive = false }, pgaccess.FirewallOff},
		"no UFW":           {hostsystem.Debian, func(f *fakeServer) { f.unreadable = map[string]error{ufwProgram: fs.ErrNotExist} }, pgaccess.FirewallNone},
		"firewalld":        {hostsystem.RHEL, func(*fakeServer) {}, pgaccess.FirewallOn},
		"firewalld is off": {hostsystem.RHEL, func(f *fakeServer) { f.firewalld = "not running" }, pgaccess.FirewallOff},
		"no firewalld":     {hostsystem.RHEL, func(f *fakeServer) { f.firewalld = "" }, pgaccess.FirewallNone},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFakeOn(t, tc.family)
			tc.turn(f)
			f.mustApply() // before the owner opens it
			if f.result.Firewall != tc.want {
				t.Errorf("closed: %+v", f.result)
			}
			f.ask(true, home)
			f.mustApply()
			if !f.result.Open || f.result.Firewall != tc.want {
				t.Errorf("open: %+v", f.result)
			}
		})
	}
}

// The owner turns the firewall off for a while. The rules wait for it.
func TestLaterRunWithTheFirewallOff(t *testing.T) {
	closings(t, func(t *testing.T, f *fakeServer) {
		before := f.config()
		delete(before, liveRules)
		f.ufwActive, f.firewalld = false, "not running"
		f.roles = append(f.roles, "newboss")
		f.mustApply()
		after := f.config()
		delete(after, liveRules)
		for _, path := range []string{hbaPath, bouncerHBA} {
			if !strings.Contains(after[path], "newboss") {
				t.Errorf("%s was not renewed", path)
			}
			delete(after, path)
			delete(before, path)
		}
		if !maps.Equal(after, before) {
			t.Errorf("rules: %q", after)
		}
		if f.result.Firewall != pgaccess.FirewallOff {
			t.Errorf("result %+v", f.result)
		}
	})
}

func TestFirewall(t *testing.T) {
	t.Run("not active", func(t *testing.T) {
		f := newFake(t)
		f.ufwActive = false
		before := f.files[userRules]
		f.ask(true, home)
		f.mustApply()
		if f.result.Failed != "" || f.files[userRules] != before {
			t.Errorf("result %+v, rules %s", f.result, f.files[userRules])
		}
	})
	t.Run("not installed", func(t *testing.T) {
		f := newFake(t)
		delete(f.files, userRules)
		delete(f.files, user6Rules)
		f.ufwActive = false
		f.ask(true, home)
		f.mustApply()
		if f.result.Failed != "" {
			t.Errorf("result %+v", f.result)
		}
	})
	t.Run("rules of the owner stay", func(t *testing.T) {
		f := newFake(t)
		f.files[userRules] += "### tuple ### allow tcp 5432,6432 0.0.0.0/0 any 203.0.113.7 in comment=6d696e65\n" +
			"### tuple ### allow tcp 5432 0.0.0.0/0 any 0.0.0.0/0 in\n"
		before := f.files[userRules]
		f.ask(true, home, office)
		f.mustApply()
		f.ask(false)
		f.mustApply()
		if f.files[userRules] != before {
			t.Errorf("rules after closing:\n%s", f.files[userRules])
		}
	})
	t.Run("without IPv6", func(t *testing.T) {
		f := newFake(t)
		f.files["/etc/default/ufw"] = "IPV6=\"no\"\n"
		f.ask(true, home, six)
		f.mustApply()
		if strings.Contains(f.files[user6Rules], "tuple") || !strings.Contains(f.files[userRules], "tuple") {
			t.Errorf("rules:\n%s%s", f.files[userRules], f.files[user6Rules])
		}
	})
	t.Run("does not close", func(t *testing.T) {
		f := newFake(t)
		f.ask(true, home)
		f.mustApply()
		f.refuse = "ufw delete"
		f.ask(false)
		f.mustApply()
		f.wantOpen(false)
		if f.result.Open || f.result.Failed != pgaccess.ReasonFirewall || !f.result.Closing {
			t.Errorf("result %+v", f.result)
		}
	})
}
