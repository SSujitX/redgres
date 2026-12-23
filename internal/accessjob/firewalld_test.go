package accessjob

import (
	"context"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/SSujitX/redgres/internal/hostsystem"
	"github.com/SSujitX/redgres/internal/pgaccess"
)

// allowed returns the lines of the fake for a zone, for both ports.
func allowed(zone string, sources ...string) (lines []string) {
	for _, source := range sources {
		for _, port := range []string{"5432", "6432"} {
			lines = append(lines, zone+" "+richText(rule{Ports: port, Source: source})+"\n")
		}
	}
	return lines
}

func (f *fakeServer) wantRules(list string, want ...string) {
	f.t.Helper()
	got := slices.Sorted(strings.Lines(f.files[list]))
	if want = slices.Sorted(slices.Values(append(want, ownersRule))); !slices.Equal(got, want) {
		f.t.Errorf("%s:\n%swant:\n%s", list, strings.Join(got, ""), strings.Join(want, ""))
	}
}

func TestOpenAndCloseWithFirewalld(t *testing.T) {
	f := newFakeOn(t, hostsystem.RHEL)
	fresh := f.config()
	f.ask(true, home, six)
	f.mustApply()
	f.wantOpen(true)
	for _, list := range []string{liveRules, permanentRules} {
		f.wantRules(list, allowed("public", home, six)...)
	}
	if !slices.Contains(f.ran, "systemctl restart postgresql-18.service") {
		t.Errorf("ran %q", f.ran)
	}

	f.ask(true, office)
	f.mustApply()
	for _, list := range []string{liveRules, permanentRules} {
		f.wantRules(list, allowed("public", office)...)
	}

	f.ask(false)
	f.mustApply()
	f.wantOpen(false)
	if f.result.Failed != "" || !maps.Equal(f.config(), fresh) {
		t.Errorf("result %+v, left behind: %q", f.result, f.config())
	}
}

// The firewall opens last and closes first.
func TestFirewalldOpensLast(t *testing.T) {
	f := newFakeOn(t, hostsystem.RHEL)
	f.after = func(change string) {
		if strings.Contains(change, "-rich-rule") && (!f.postgres.open || !f.bouncer.open) {
			t.Errorf("%q while a server does not listen", change)
		}
	}
	f.ask(true, home)
	f.mustApply()
	f.ask(false)
	f.mustApply()
	f.wantRules(liveRules)
}

func TestFirewalldThatDoesNotRun(t *testing.T) {
	t.Run("stopped", func(t *testing.T) {
		f := newFakeOn(t, hostsystem.RHEL)
		f.firewalld = "not running"
		f.ask(true, home)
		f.mustApply()
		if f.result.Failed != "" {
			t.Errorf("result %+v", f.result)
		}
		f.wantRules(permanentRules)
	})
	t.Run("stopped after opening", func(t *testing.T) {
		f := newFakeOn(t, hostsystem.RHEL)
		f.ask(true, home)
		f.mustApply()
		f.firewalld = "not running"
		f.ask(false)
		f.mustApply()
		if f.result.Failed != "" {
			t.Errorf("result %+v", f.result)
		}
		f.wantRules(permanentRules)
	})
	t.Run("not installed", func(t *testing.T) {
		f := newFakeOn(t, hostsystem.RHEL)
		f.firewalld = ""
		f.ask(true, home)
		f.mustApply()
		if f.result.Failed != "" || !f.result.Open {
			t.Errorf("result %+v", f.result)
		}
	})
}

func TestZonesOfFirewalld(t *testing.T) {
	const card, senders, nothing = "  interfaces: eth1\n  sources: \n", "  interfaces: \n  sources: 10.0.0.0/8\n", "  interfaces: \n  sources: \n"
	f := newFakeOn(t, hostsystem.RHEL)
	f.zones["internal (active)"] = "  target: default\n" + card
	f.zones["office (active)"] = "  target: default\n" + senders
	f.zones["closed (active)"] = "  target: DROP\n" + card
	f.zones["work"] = "  target: default\n" + nothing
	f.zones["trusted (active)"] = "  target: ACCEPT\n" + card
	f.zones["block (active)"] = "  target: %%REJECT%%\n" + senders
	f.zones["shut (active)"] = "  target: DROP\n" + senders
	delete(f.zones, "trusted")
	f.ask(true, home)
	f.mustApply()
	want := slices.Concat(allowed("public", home), allowed("internal", home), allowed("office", home), allowed("closed", home))
	f.wantRules(liveRules, want...)
	f.wantRules(permanentRules, want...)
}

// firewall-cmd ends without an error when only some of the rules failed.
func TestFirewalldTakesOnlySomeRules(t *testing.T) {
	f := newFakeOn(t, hostsystem.RHEL)
	before := f.config()
	f.refuse = permanentRules + " --add-rich-rule public " + richText(rule{Ports: "6432", Source: home})
	f.ask(true, home)
	f.mustApply()
	f.wantOpen(false)
	if f.result.Failed != pgaccess.ReasonFirewall || !maps.Equal(f.config(), before) {
		t.Errorf("result %+v, files %q", f.result, f.config())
	}
}

// A reload of firewalld brings back the permanent list, and a rule that somebody
// removed from one of them is put back by the next run.
func TestRuleMissingInOneList(t *testing.T) {
	for _, list := range []string{liveRules, permanentRules} {
		f := newFakeOn(t, hostsystem.RHEL)
		f.ask(true, home)
		f.mustApply()
		f.files[list] = ownersRule
		f.ask(true, home, office)
		f.mustApply()
		f.wantRules(liveRules, allowed("public", home, office)...)
		f.wantRules(permanentRules, allowed("public", home, office)...)
		f.files[list] = ownersRule
		f.ask(false)
		f.mustApply()
		f.wantRules(liveRules)
		f.wantRules(permanentRules)
	}
}

func TestReadZones(t *testing.T) {
	for _, bad := range []string{"  target: default\n", "public zone\n", "a;b\n"} {
		if zones, err := readZones(bad); err == nil {
			t.Errorf("%q gives %+v", bad, zones)
		}
	}
	// Only what this job writes itself is its own.
	for _, line := range []string{
		`rule priority="15432" family="ipv4" source address="203.0.113.7/32" port port="5432" protocol="tcp" log accept`,
		`rule priority="15432" family="ipv4" source address="203.0.113.7/32" port port="5432" protocol="tcp" drop`,
		`rule priority="1543" family="ipv4" source address="203.0.113.7/32" port port="5432" protocol="tcp" accept`,
		`rule family="ipv4" source address="203.0.113.7/32" port port="5432" protocol="tcp" accept`,
	} {
		zones, err := readZones("public\n  target: default\n  rich rules: \n\t" + line + "\n")
		if err != nil || len(zones) != 1 || len(zones[0].rules) != 0 {
			t.Errorf("%s: %+v, %v", line, zones, err)
		}
	}
}

func TestFirewalldIsNeverTurnedOn(t *testing.T) {
	f := newFakeOn(t, hostsystem.RHEL)
	f.firewalld = "not running"
	f.ask(true, home)
	if err := f.job().Apply(context.Background()); err != nil {
		t.Fatal(err)
	}
	if f.firewalld != "not running" || slices.ContainsFunc(f.ran, func(what string) bool { return strings.Contains(what, "firewalld") }) {
		t.Errorf("ran %q", f.ran)
	}
}
