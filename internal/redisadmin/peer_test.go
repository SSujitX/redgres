package redisadmin

import (
	"context"
	"errors"
	"io"
	"net"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/SSujitX/redgres/internal/config"
	"github.com/SSujitX/redgres/internal/localpeer"
)

// thief is a program that has the port of Redis. It counts what it is sent.
type thief struct {
	net.Listener
	bytes, callers atomic.Int64
}

func (l *thief) serve() {
	for {
		conn, err := l.Accept()
		if err != nil {
			return
		}
		l.callers.Add(1)
		go func() {
			defer conn.Close()
			_ = conn.SetReadDeadline(time.Now().Add(time.Second))
			n, _ := io.Copy(io.Discard, conn)
			l.bytes.Add(n)
		}()
	}
}

func portOf(t *testing.T, addr string) {
	t.Helper()
	before := installedPort
	t.Cleanup(func() { installedPort = before })
	_, installedPort, _ = net.SplitHostPort(addr)
}

// everyWayIn are the ways in which the console and its commands open a connection.
func everyWayIn(t *testing.T, svc *Service, cfg config.Config) map[string]error {
	t.Helper()
	other, closeOther := svc.client.(goRedisClient).InDatabase(3)
	defer closeOther()
	_, list := svc.ListUsers(t.Context(), UserQuery{})
	_, backup := OpenBackup(t.Context(), cfg)
	return map[string]error{
		"Ping": svc.Ping(t.Context()), "ListUsers": list, "OpenBackup": backup,
		"another database": classifyRedisError(other.(goRedisClient).Ping(t.Context())),
	}
}

func TestAnotherProgramGetsNothing(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	other := &thief{Listener: listener}
	go other.serve()
	portOf(t, listener.Addr().String())
	defer func(before func(context.Context, net.Conn, ...string) error) { checkServer = before }(checkServer)
	checkServer = func(context.Context, net.Conn, ...string) error {
		return localpeer.OtherAccount{Name: "www-data", Port: 6380}
	}
	svc, cfg := openAt(t, listener.Addr().String(), "8.12")
	for name, err := range everyWayIn(t, svc, cfg) {
		var refused Unavailable
		if !errors.As(err, &refused) || !errors.Is(err, ErrUnavailable) || refused.StatusReason() != ReasonOtherProgram ||
			refused.HeldBy() != "www-data" || !strings.Contains(err.Error(), "the account www-data") || strings.Contains(err.Error(), "canary-secret") {
			t.Errorf("%s: %v", name, err)
		}
	}
	time.Sleep(50 * time.Millisecond)
	if n := other.bytes.Load(); n != 0 {
		t.Fatalf("it got %d bytes", n)
	}

	// One that the owner set up somewhere else is used as always.
	installedPort = "6380"
	redis := newStandIn(t, "8.12.0")
	svc, _ = openAt(t, redis.addr, "8.12")
	if err := svc.Ping(t.Context()); err != nil {
		t.Fatal(err)
	}
}
