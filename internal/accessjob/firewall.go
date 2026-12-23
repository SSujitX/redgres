package accessjob

import (
	"context"
	"slices"

	"github.com/SSujitX/redgres/internal/hostsystem"
)

// firewall is the one of the system. This job never turns it on, and touches only
// the rules it made itself.
type firewall interface {
	// state is one of the Firewall constants of pgaccess.
	state(ctx context.Context) (string, error)
	// rules returns those of this job.
	rules(ctx context.Context) ([]rule, error)
	// wanted returns the rules that let the sources reach the ports. There are none
	// while the firewall is off.
	wanted(ctx context.Context, ports []string, sources []string) ([]rule, error)
	// remove takes away the rules of this job that are not in keep.
	remove(ctx context.Context, keep []rule) error
	add(ctx context.Context, want []rule) error
}

// rule lets one network reach the ports, written like 5432,6432.
type rule struct {
	Ports  string `json:"ports"`
	Source string `json:"source"`
	// Zone is set for firewalld alone.
	Zone string `json:"zone,omitempty"`
}

func (j *Job) firewall() firewall {
	if j.family == hostsystem.RHEL {
		return firewalld{j}
	}
	return ufw{j}
}

func without(rules, others []rule) []rule {
	return slices.DeleteFunc(slices.Clone(rules), func(r rule) bool { return slices.Contains(others, r) })
}
