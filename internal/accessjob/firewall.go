package accessjob

import (
	"context"
	"encoding/hex"
	"errors"
	"io/fs"
	"net/netip"
	"slices"
	"strings"
)

const (
	ufw = "/usr/sbin/ufw"
	// ruleComment marks the rules of this job; the uninstaller looks for it too.
	ruleComment = "redgres-database"
)

// UFW keeps its rules in these files. What it prints does not tell "any IPv4
// address" from "any IPv6 address".
var ruleFiles = []struct{ path, any string }{
	{"/etc/ufw/user.rules", "0.0.0.0/0"},
	{"/etc/ufw/user6.rules", "::/0"},
}

// rule lets one network reach the ports, written like 5432,6432.
type rule struct {
	Ports  string `json:"ports"`
	Source string `json:"source"`
}

// firewallRules returns the rules of this job, and those of others that say the
// same. Without UFW there are none.
func (j *Job) firewallRules() (own, others []rule, err error) {
	for _, file := range ruleFiles {
		body, err := j.System.Read(file.path, maxConfigBytes)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, nil, err
		}
		for line := range strings.Lines(string(body)) {
			found, mine, ok := readRule(line, file.any)
			switch {
			case ok && mine:
				own = append(own, found)
			case ok:
				others = append(others, found)
			}
		}
	}
	return own, others, nil
}

// readRule reads a line such as
//
//	### tuple ### allow tcp 5432,6432 0.0.0.0/0 any 203.0.113.7 in comment=7265...
//
// and skips every rule that this job could not have made.
func readRule(line, any string) (found rule, own, ok bool) {
	rest, ok := strings.CutPrefix(line, "### tuple ### ")
	f := strings.Fields(rest)
	if !ok || len(f) < 7 || len(f) > 8 || f[0] != "allow" || f[1] != "tcp" || f[3] != any || f[4] != "any" || f[6] != "in" {
		return rule{}, false, false
	}
	source := f[5]
	if addr, err := netip.ParseAddr(source); err == nil {
		source = netip.PrefixFrom(addr, addr.BitLen()).String()
	}
	own = len(f) == 8 && f[7] == "comment="+hex.EncodeToString([]byte(ruleComment))
	return rule{Ports: f[2], Source: source}, own, true
}

// wantedRules is empty where UFW is not active: this job never turns a firewall
// on. A rule that the owner made already is not made again, because UFW would
// put the comment of this job on it, and closing would then remove it.
func (j *Job) wantedRules(ctx context.Context, ports string, sources []string) ([]rule, error) {
	_, others, err := j.firewallRules()
	if err != nil {
		return nil, err
	}
	status, err := j.System.Run(ctx, "", ufw, "status")
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !strings.Contains(status, "Status: active") {
		return nil, nil
	}
	settings, err := j.System.Read("/etc/default/ufw", maxConfigBytes)
	if err != nil {
		return nil, err
	}
	ipv6 := true
	for line := range strings.Lines(string(settings)) {
		if value, ok := strings.CutPrefix(line, "IPV6="); ok {
			ipv6 = strings.EqualFold(strings.Trim(value, "\"' \t\r\n"), "yes")
		}
	}
	var want []rule
	for _, source := range sources {
		found := rule{Ports: ports, Source: source}
		switch {
		case !ipv6 && strings.Contains(source, ":"):
			j.Log.Warn("UFW leaves IPv6 alone on this server, so it needs no rule", "source", source)
		case !slices.Contains(others, found):
			want = append(want, found)
		}
	}
	return want, nil
}

// removeRules removes the rules of this job that are not in keep.
func (j *Job) removeRules(ctx context.Context, keep []rule) error {
	own, _, err := j.firewallRules()
	if err != nil {
		return err
	}
	for _, r := range own {
		if slices.Contains(keep, r) {
			continue
		}
		if _, err := j.System.Run(ctx, "", ufw, "delete", "allow", "from", r.Source, "to", "any", "port", r.Ports, "proto", "tcp"); err != nil {
			return err
		}
	}
	return nil
}

func (j *Job) addRules(ctx context.Context, want []rule) error {
	own, _, err := j.firewallRules()
	if err != nil {
		return err
	}
	for _, r := range want {
		if slices.Contains(own, r) {
			continue
		}
		if _, err := j.System.Run(ctx, "", ufw, "allow", "from", r.Source, "to", "any", "port", r.Ports, "proto", "tcp", "comment", ruleComment); err != nil {
			return err
		}
	}
	return nil
}
