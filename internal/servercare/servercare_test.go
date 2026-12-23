package servercare

import (
	"testing"
	"time"
)

func TestValidate(t *testing.T) {
	const id = "0123456789abcdef0123456789abcdef"
	at := time.Unix(1, 0)
	good := []Request{
		{Action: Check},
		{Action: Reboot},
		{Action: Update, Plan: id, Scope: SecurityOnly},
		{Action: Update, Plan: id, Scope: AllUpdates, Databases: true},
		{Action: Clean, Plan: id, Parts: []Part{PartPackages, PartDownloads}},
		{Action: Restart, Service: ServiceRedis},
		{Action: Upgrade, Version: "1.10.0"},
	}
	for _, r := range good {
		r.ID, r.At = id, at
		if err := r.Validate(); err != nil {
			t.Errorf("%+v: %v", r, err)
		}
	}
	bad := []Request{
		{},
		{Action: "purge"},
		{Action: Check, Plan: id},
		{Action: Check, Databases: true},
		{Action: Check, Parts: []Part{}},
		{Action: Reboot, Service: ServiceRedis},
		{Action: Update, Plan: id},
		{Action: Update, Scope: AllUpdates},
		{Action: Update, Plan: id, Scope: "everything"},
		{Action: Update, Plan: id, Scope: AllUpdates, Version: "1.0.0"},
		{Action: Clean, Plan: id},
		{Action: Clean, Parts: []Part{PartPackages}},
		{Action: Clean, Plan: id, Parts: []Part{"logs"}},
		{Action: Clean, Plan: id, Parts: []Part{PartPackages, PartPackages}},
		{Action: Restart},
		{Action: Restart, Service: "ssh"},
		{Action: Restart, Service: "redis; reboot"},
		{Action: Upgrade},
		{Action: Upgrade, Version: "1.2.3-dev"},
		{Action: Upgrade, Version: "v1.2.3"},
		{Action: Upgrade, Version: "1.2.3\n"},
	}
	for _, r := range bad {
		r.ID, r.At = id, at
		if r.Validate() == nil {
			t.Errorf("%+v was let through", r)
		}
	}
	for _, r := range []Request{{Action: Check, At: at}, {Action: Check, ID: id}, {Action: Check, ID: "../" + id[3:], At: at}} {
		if r.Validate() == nil {
			t.Errorf("%+v was let through", r)
		}
	}
}
