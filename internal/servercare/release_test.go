package servercare

import (
	"testing"
)

func TestNewer(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want bool
	}{
		{"1.10.0", "1.9.9", true}, {"1.9.9", "1.10.0", false}, {"2.0.0", "1.99.99", true}, {"1.4.0", "1.4.0", false},
		{"1.5.0", "1.4.0-3-gabc", true}, {"", "1.0.0", false}, {"1.0.0", "dev", false}, {"01.0.0", "1.0.0", false},
	} {
		if Newer(c.a, c.b) != c.want {
			t.Errorf("%s newer than %s: %v", c.a, c.b, !c.want)
		}
	}
}

func TestSettle(t *testing.T) {
	notes := func(versions ...string) (list []ReleaseNotes) {
		for _, v := range versions {
			list = append(list, ReleaseNotes{Version: v})
		}
		return list
	}
	for name, c := range map[string]struct {
		before Release
		runs   string
		from   string
		newer  bool
		kept   string
	}{
		"nothing changed":      {Release{Installed: "1.3.0", Latest: "1.5.0", Notes: notes("1.5.0", "1.4.0", "1.3.0", "1.2.3")}, "1.3.0", "", true, "1.5.0 1.4.0 1.3.0"},
		"upgraded":             {Release{Installed: "1.3.0", Latest: "1.5.0", Notes: notes("1.5.0", "1.4.0", "1.3.0")}, "1.5.0", "1.3.0", false, "1.5.0 1.4.0"},
		"part of the way":      {Release{Installed: "1.3.0", Latest: "1.5.0", Notes: notes("1.5.0", "1.4.0", "1.3.0")}, "1.4.0", "1.3.0", true, "1.5.0 1.4.0"},
		"still remembered":     {Release{Installed: "1.5.0", From: "1.3.0", Latest: "1.5.0", Notes: notes("1.5.0", "1.4.0")}, "1.5.0", "1.3.0", false, "1.5.0 1.4.0"},
		"went back":            {Release{Installed: "1.5.0", From: "1.3.0", Latest: "1.5.0", Notes: notes("1.5.0", "1.4.0")}, "1.3.0", "", true, "1.5.0 1.4.0"},
		"newer than the last":  {Release{Installed: "1.3.0", Latest: "1.4.0", Notes: notes("1.4.0", "1.3.0")}, "1.6.0", "1.3.0", false, "1.4.0"},
		"taken back by GitHub": {Release{Installed: "1.4.0", Latest: "1.4.0", Notes: notes("1.5.0", "1.4.0")}, "1.4.0", "", false, "1.4.0"},
		"never seen before":    {Release{}, "1.4.0", "", false, ""},
	} {
		c.before.Settle(c.runs)
		kept := ""
		for i, n := range c.before.Notes {
			if i > 0 {
				kept += " "
			}
			kept += n.Version
		}
		if r := c.before; r.Installed != c.runs || r.From != c.from || r.Newer != c.newer || kept != c.kept {
			t.Errorf("%s: %+v", name, r)
		}
	}
	// Nobody asked for notes yet, and that has to stay visible.
	old := Release{Installed: "1.3.0", Latest: "1.4.0"}
	if old.Settle("1.4.0"); old.Notes != nil {
		t.Errorf("%+v", old)
	}
}
