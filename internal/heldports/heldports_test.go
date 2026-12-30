package heldports

import (
	"net"
	"os"
	"slices"
	"strconv"
	"testing"
	"time"
)

func open(t *testing.T, address string) net.Listener {
	t.Helper()
	listener, err := net.Listen("tcp", address)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	return listener
}

func portOf(listener net.Listener) string {
	return strconv.Itoa(listener.Addr().(*net.TCPAddr).Port)
}

func TestASocketIsUsedOnlyForTheConfiguredAddress(t *testing.T) {
	loopback, everywhere := open(t, "127.0.0.1:0"), open(t, "0.0.0.0:0")
	for _, test := range []struct {
		name, address string
		held          net.Listener
		want          bool
	}{
		{"the same address", "127.0.0.1:" + portOf(loopback), loopback, true},
		{"its name", "localhost:" + portOf(loopback), loopback, true},
		{"its long form", "[::ffff:127.0.0.1]:" + portOf(loopback), loopback, true},
		{"another loopback address", "127.0.0.2:" + portOf(loopback), loopback, false},
		{"another port", "127.0.0.1:0", loopback, false},
		{"every address", "0.0.0.0:" + portOf(everywhere), everywhere, true},
		{"every address, as IPv6", "[::]:" + portOf(everywhere), everywhere, true},
		{"no address", ":" + portOf(everywhere), everywhere, true},
		{"one address, but every address is held", "127.0.0.1:" + portOf(everywhere), everywhere, false},
	} {
		set := &Set{held: []net.Listener{test.held}}
		got, err := set.Listen("tcp", test.address)
		if err == nil && got != test.held {
			_ = got.Close()
		}
		if (got == test.held) != test.want {
			t.Errorf("%s: got the held socket %t, error %v", test.name, got == test.held, err)
		}
		// What the console opened itself is what the log warns about.
		if own := err == nil && !test.want; slices.Contains(set.Own(), test.address) != own {
			t.Errorf("%s: opened itself: %v", test.name, set.Own())
		}
	}
	if _, err := (&Set{}).Listen("tcp", "no address"); err == nil {
		t.Error("an address that cannot be read was accepted")
	}
}

func TestCloseLeavesWhatIsInUse(t *testing.T) {
	used, unused := open(t, "127.0.0.1:0"), open(t, "127.0.0.1:0")
	set := &Set{held: []net.Listener{unused, used}}
	got, err := set.Listen("tcp", used.Addr().String())
	if err != nil || got != used {
		t.Fatalf("got %v, error %v", got, err)
	}
	set.Close()
	if conn, err := net.DialTimeout("tcp", used.Addr().String(), time.Second); err != nil {
		t.Error("the socket in use was closed")
	} else {
		_ = conn.Close()
	}
	if err := unused.(*net.TCPListener).SetDeadline(time.Now()); err == nil {
		t.Error("a socket that nobody asked for is still open")
	}
}

func TestWithoutSystemdTheConsoleListensItself(t *testing.T) {
	me := strconv.Itoa(os.Getpid())
	for name, env := range map[string][2]string{
		"nothing passed":             {"", ""},
		"passed to another process":  {"1", "1"},
		"no number":                  {me, "all"},
		"a process id but no socket": {me, "0"},
	} {
		t.Setenv("LISTEN_PID", env[0])
		t.Setenv("LISTEN_FDS", env[1])
		set := Take()
		listener, err := set.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		_ = listener.Close()
		if len(set.Own()) != 1 {
			t.Errorf("%s: %v", name, set.Own())
		}
	}
}
