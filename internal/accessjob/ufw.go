package accessjob

import (
	"context"
	"encoding/hex"
	"errors"
	"io/fs"
	"net/netip"
	"slices"
	"strings"

	"github.com/SSujitX/redgres/internal/pgaccess"
)

const (
	ufwProgram = "/usr/sbin/ufw"
	// ruleComment marks the rules of this job; the uninstaller looks for it too.
	ruleComment = "redgres-database"
)

type ufw struct{ *Job }

// UFW keeps its rules in these files. What it prints does not tell "any IPv4
// address" from "any IPv6 address".
var ruleFiles = []struct{ path, any string }{
	{"/etc/ufw/user.rules", "0.0.0.0/0"},
	{"/etc/ufw/user6.rules", "::/0"},
}

func (u ufw) rules(context.Context) ([]rule, error) {
	own, _, err := u.read()
	return own, err
}

// read returns the rules of this job, and those of others that say the same.
// Without UFW there are none.
func (u ufw) read() (own, others []rule, err error) {
	for _, file := range ruleFiles {
		body, err := u.System.Read(file.path, maxConfigBytes)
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

func (u ufw) state(ctx context.Context) (string, error) {
	status, err := u.System.Run(ctx, "", ufwProgram, "status")
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return pgaccess.FirewallNone, nil
	case err != nil:
		return "", err
	case strings.Contains(status, "Status: active"):
		return pgaccess.FirewallOn, nil
	}
	return pgaccess.FirewallOff, nil
}

// wanted leaves out a rule that the owner made already: UFW would put the comment
// of this job on it, and closing would then remove it.
func (u ufw) wanted(ctx context.Context, ports []string, sources []string) ([]rule, error) {
	_, others, err := u.read()
	if err != nil {
		return nil, err
	}
	if state, err := u.state(ctx); err != nil || state != pgaccess.FirewallOn {
		return nil, err
	}
	settings, err := u.System.Read("/etc/default/ufw", maxConfigBytes)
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
		if !ipv6 && strings.Contains(source, ":") {
			continue // UFW leaves IPv6 alone
		}
		if found := (rule{Ports: strings.Join(ports, ","), Source: source}); !slices.Contains(others, found) {
			want = append(want, found)
		}
	}
	return want, nil
}

func (u ufw) remove(ctx context.Context, keep []rule) error {
	own, _, err := u.read()
	if err != nil {
		return err
	}
	for _, r := range without(own, keep) {
		if _, err := u.System.Run(ctx, "", ufwProgram, "delete", "allow", "from", r.Source, "to", "any", "port", r.Ports, "proto", "tcp"); err != nil {
			return err
		}
	}
	return nil
}

func (u ufw) add(ctx context.Context, want []rule) error {
	own, _, err := u.read()
	if err != nil {
		return err
	}
	for _, r := range without(want, own) {
		if _, err := u.System.Run(ctx, "", ufwProgram, "allow", "from", r.Source, "to", "any", "port", r.Ports, "proto", "tcp", "comment", ruleComment); err != nil {
			return err
		}
	}
	return nil
}
