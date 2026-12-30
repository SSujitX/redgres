package redisadmin

import (
	"errors"
	"testing"
	"time"

	"github.com/SSujitX/redgres/internal/localpeer/localpeertest"
)

// The real thing: another account of the server takes the port while Redis is away, and Redis
// comes back later.
func TestAnotherAccountTakesThePort(t *testing.T) {
	other := localpeertest.Take(t, "+OK\r\n")
	portOf(t, other.Addr)
	svc, cfg := openAt(t, other.Addr, "8.12")
	for name, err := range everyWayIn(t, svc, cfg) {
		var refused Unavailable
		if !errors.As(err, &refused) || refused.Reason != ReasonOtherProgram || refused.Account != localpeertest.Account {
			t.Errorf("%s: %v", name, err)
		}
	}
	if callers, bytes := other.Leave(); callers == 0 || bytes != 0 {
		t.Fatalf("%d connections, and it got %d bytes", callers, bytes)
	}

	redis := newStandInAt(t, other.Addr, "8.12.0")
	deadline := time.Now().Add(10 * time.Second)
	for err := errors.New("not asked"); err != nil; time.Sleep(100 * time.Millisecond) {
		if err = svc.Ping(t.Context()); err != nil && time.Now().After(deadline) {
			t.Fatalf("Redis is back: %v", err)
		}
	}
	if redis.times("PING") == 0 {
		t.Fatal("nobody asked Redis")
	}
}
