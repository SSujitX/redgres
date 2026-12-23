package accessjob

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"regexp"
	"slices"
	"strings"

	"github.com/SSujitX/redgres/internal/pgaccess"
)

const (
	firewallCmd        = "/usr/bin/firewall-cmd"
	firewallOfflineCmd = "/usr/bin/firewall-offline-cmd"

	// rulePriority marks the rules of this job, because firewalld keeps no comments;
	// the uninstaller looks for it too. Above zero it also puts them behind the rules
	// of the owner, so what those refuse stays refused.
	rulePriority = "15432"
)

// firewalld has two lists of rules: the one in force, and the permanent one that
// it reads when it starts. Every rule of this job stands in both, so nothing has to
// be loaded again: that would drop what others have only in the first list.
type firewalld struct{ *Job }

// Without firewalld at work there is only the permanent list.
var (
	liveLists    = [][]string{{firewallCmd}, {firewallCmd, "--permanent"}}
	stoppedLists = [][]string{{firewallOfflineCmd}}
)

// lists returns how to reach the lists.
func (f firewalld) lists(ctx context.Context) (lists [][]string, live bool, err error) {
	state, err := f.state(ctx)
	if err != nil {
		return nil, false, err
	}
	if state == pgaccess.FirewallOn {
		return liveLists, true, nil
	}
	return stoppedLists, false, nil
}

// state asks systemd, because firewall-cmd of AlmaLinux 10 waits ten seconds for a
// firewalld that is off.
func (f firewalld) state(ctx context.Context) (string, error) {
	out, err := f.System.Run(ctx, "", systemctl, "show", "--property=LoadState,ActiveState", "firewalld.service")
	if err != nil {
		return "", err
	}
	unit := strings.Fields(out)
	switch {
	case slices.Contains(unit, "ActiveState=active"), slices.Contains(unit, "ActiveState=reloading"):
		return pgaccess.FirewallOn, nil
	case slices.Contains(unit, "LoadState=not-found"):
		return pgaccess.FirewallNone, nil
	}
	return pgaccess.FirewallOff, nil
}

func (f firewalld) run(ctx context.Context, list []string, args ...string) (string, error) {
	return f.System.Run(ctx, "", list[0], append(slices.Clone(list[1:]), args...)...)
}

// zone is one of firewalld: a set of network cards or senders, and what they may do.
type zone struct {
	name                string
	target              string // what happens to the rest
	interfaces, sources bool
	rules               []rule // of this job
}

var (
	zoneName = regexp.MustCompile(`^([A-Za-z0-9_/-]+)(?: \([a-z, ]+\))?$`)
	richRule = regexp.MustCompile(`^rule priority="` + rulePriority + `" family="ipv[46]" source address="([0-9a-f.:/]+)" port port="([0-9]+)" protocol="tcp" accept$`)
)

func richText(r rule) string {
	family := "ipv4"
	if strings.Contains(r.Source, ":") {
		family = "ipv6"
	}
	return fmt.Sprintf(`rule priority="%s" family="%s" source address="%s" port port="%s" protocol="tcp" accept`, rulePriority, family, r.Source, r.Ports)
}

// zones returns none where firewalld is not installed.
func (f firewalld) zones(ctx context.Context, list []string) ([]zone, error) {
	out, err := f.run(ctx, list, "--list-all-zones")
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return readZones(out)
}

// readZones reads what --list-all-zones prints, such as
//
//	public (active)
//	  target: default
//	  interfaces: eth0
//	  sources:
//	  rich rules:
//		rule priority="15432" family="ipv4" source address="203.0.113.7/32" port port="5432" protocol="tcp" accept
func readZones(out string) ([]zone, error) {
	var zones []zone
	for line := range strings.Lines(out) {
		text := strings.TrimSpace(line)
		if text == "" {
			continue
		}
		if line[0] != ' ' && line[0] != '\t' {
			m := zoneName.FindStringSubmatch(text)
			if m == nil {
				return nil, fmt.Errorf("firewalld lists a zone that cannot be read: %.100q", text)
			}
			zones = append(zones, zone{name: m[1]})
			continue
		}
		if len(zones) == 0 {
			return nil, errors.New("firewalld lists settings of no zone")
		}
		z := &zones[len(zones)-1]
		if m := richRule.FindStringSubmatch(text); m != nil {
			z.rules = append(z.rules, rule{Ports: m[2], Source: m[1], Zone: z.name})
			continue
		}
		key, value, _ := strings.Cut(text, ":")
		switch value = strings.TrimSpace(value); key {
		case "target":
			z.target = value
		case "interfaces":
			z.interfaces = value != ""
		case "sources":
			z.sources = value != ""
		}
	}
	return zones, nil
}

func rulesOf(zones []zone) (rules []rule) {
	for _, z := range zones {
		rules = append(rules, z.rules...)
	}
	return rules
}

// rules returns a rule also when it stands in only one of the lists.
func (f firewalld) rules(ctx context.Context) ([]rule, error) {
	lists, _, err := f.lists(ctx)
	if err != nil {
		return nil, err
	}
	var own []rule
	for _, list := range lists {
		zones, err := f.zones(ctx, list)
		if err != nil {
			return nil, err
		}
		own = append(own, without(rulesOf(zones), own)...)
	}
	return own, nil
}

// wanted has a rule for every zone that a computer can come in through. One that
// lets everything in needs none, and one that only holds senders the owner shut out
// must not get any.
func (f firewalld) wanted(ctx context.Context, ports []string, sources []string) ([]rule, error) {
	_, live, err := f.lists(ctx)
	if err != nil || !live {
		return nil, err
	}
	standard, err := f.System.Run(ctx, "", firewallCmd, "--get-default-zone")
	if err != nil {
		return nil, err
	}
	zones, err := f.zones(ctx, liveLists[0])
	if err != nil {
		return nil, err
	}
	var want []rule
	for _, z := range zones {
		if z.target == "ACCEPT" || !z.interfaces && z.name != strings.TrimSpace(standard) && (!z.sources || z.target != "default") {
			continue
		}
		for _, source := range sources {
			for _, port := range ports {
				want = append(want, rule{Ports: port, Source: source, Zone: z.name})
			}
		}
	}
	return want, nil
}

func (f firewalld) remove(ctx context.Context, keep []rule) error {
	return f.change(ctx, "--remove-rich-rule=", func(z zone) []rule { return without(z.rules, keep) })
}

func (f firewalld) add(ctx context.Context, want []rule) error {
	if len(want) == 0 {
		return nil
	}
	return f.change(ctx, "--add-rich-rule=", func(z zone) []rule {
		return slices.DeleteFunc(without(want, z.rules), func(r rule) bool { return r.Zone != z.name })
	})
}

// change does in every list what is still to do there. firewall-cmd takes many rules
// at once, but reports no error when only some of them failed, so it looks again.
func (f firewalld) change(ctx context.Context, option string, todo func(zone) []rule) error {
	lists, _, err := f.lists(ctx)
	if err != nil {
		return err
	}
	for _, list := range lists {
		zones, err := f.zones(ctx, list)
		if err != nil {
			return err
		}
		changed := false
		for _, z := range zones {
			rules := todo(z)
			if len(rules) == 0 {
				continue
			}
			args := []string{"--zone=" + z.name}
			for _, r := range rules {
				args = append(args, option+richText(r))
			}
			if _, err := f.run(ctx, list, args...); err != nil {
				return err
			}
			changed = true
		}
		if !changed {
			continue
		}
		if zones, err = f.zones(ctx, list); err != nil {
			return err
		}
		if slices.ContainsFunc(zones, func(z zone) bool { return len(todo(z)) > 0 }) {
			return errors.New("firewalld did not take all of the rules")
		}
	}
	return nil
}
