package platform

import (
	"context"
	"errors"
	"sync"
	"time"
)

// ErrNotConfigured is returned by a PingFunc when the probe target is absent.
// Collect maps it to state not_configured rather than unavailable.
var ErrNotConfigured = errors.New("not configured")

// ErrNotAsked is returned by a PingFunc for something that is set up and that this
// server cannot ask. Collect maps it to set_up, because nobody knows more.
var ErrNotAsked = errors.New("set up, but it cannot be asked from here")

// pingTime bounds one question.
const pingTime = 2 * time.Second

type Component struct {
	ID     string `json:"id"`
	State  string `json:"state"`
	Reason string `json:"reason,omitempty"`
}

type PingFunc func(ctx context.Context) error

// Refusal is an error of something that runs and has answered, but let nobody in. Its
// reason goes to the page and to the alerts instead of "unreachable".
type Refusal interface {
	error
	StatusReason() string
}

func reasonOf(err error) string {
	var refusal Refusal
	if errors.As(err, &refusal) {
		return refusal.StatusReason()
	}
	return "unreachable"
}

// Collect asks everything at the same time, so that a page waits for the slowest answer
// and not for the sum of them.
func Collect(ctx context.Context, statePing, postgresPing, pgbouncerPing, redisPing, toolsPing PingFunc) []Component {
	components := []Component{
		{ID: "redgres_state"}, {ID: "postgres_direct"}, {ID: "pgbouncer"}, {ID: "redis"}, {ID: "tool_links"},
	}
	var wait sync.WaitGroup
	for i, ping := range []PingFunc{statePing, postgresPing, pgbouncerPing, redisPing, toolsPing} {
		wait.Go(func() { components[i].State, components[i].Reason = stateOf(ctx, ping) })
	}
	wait.Wait()
	return components
}

func stateOf(ctx context.Context, ping PingFunc) (state, reason string) {
	if ping == nil {
		return "not_configured", ""
	}
	ctx, cancel := context.WithTimeout(ctx, pingTime)
	defer cancel()
	switch err := ping(ctx); {
	case err == nil:
		return "ok", ""
	case errors.Is(err, ErrNotConfigured):
		return "not_configured", ""
	case errors.Is(err, ErrNotAsked):
		return "set_up", ""
	}
	return "unavailable", reasonOf(err)
}
