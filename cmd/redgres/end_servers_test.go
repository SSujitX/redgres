package main

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"
)

type ends func(context.Context) error

func (e ends) Shutdown(ctx context.Context) error { return e(ctx) }

func after(wait time.Duration, then *time.Time) ender {
	return ends(func(ctx context.Context) error {
		select {
		case <-time.After(wait):
		case <-ctx.Done():
		}
		*then = time.Now()
		return ctx.Err()
	})
}

func TestTheServersEndInTheirOrderAndTime(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var console, gate, setup time.Time
		begin := time.Now()
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		defer cancel()
		// The gate and the setup address would need an hour, and that is no error of the console.
		if err := endServers(ctx, after(time.Second, &console), []ender{after(time.Hour, &gate)}, after(time.Hour, &setup)); err != nil {
			t.Error(err)
		}
		for name, got := range map[string][2]time.Duration{
			"the console":       {console.Sub(begin), time.Second},
			"the gate":          {gate.Sub(begin), besideTime},
			"the setup address": {setup.Sub(begin), time.Second + besideTime},
			"all":               {time.Since(begin), time.Second + besideTime},
		} {
			if got[0] != got[1] {
				t.Errorf("%s ended after %s, not %s", name, got[0], got[1])
			}
		}
	})
}

func TestTheEndWaitsForAGate(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var console, gate time.Time
		begin := time.Now()
		if err := endServers(t.Context(), after(0, &console), []ender{after(2*time.Second, &gate)}, nil); err != nil {
			t.Error(err)
		}
		if took := time.Since(begin); took != 2*time.Second {
			t.Errorf("it ended after %s", took)
		}
	})
}

func TestTheErrorOfTheConsoleCounts(t *testing.T) {
	broken := errors.New("broken")
	if err := endServers(t.Context(), ends(func(context.Context) error { return broken }), nil, nil); !errors.Is(err, broken) {
		t.Errorf("got %v", err)
	}
}
