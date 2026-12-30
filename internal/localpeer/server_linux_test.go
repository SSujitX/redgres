package localpeer

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"strconv"
	"testing"
	"time"

	"github.com/SSujitX/redgres/internal/localpeer/localpeertest"
)

func dial(t *testing.T, to net.Listener) net.Conn {
	t.Helper()
	_, port, _ := net.SplitHostPort(to.Addr().String())
	conn, err := net.Dial("tcp4", "127.0.0.1:"+port)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	return conn
}

func listen(t *testing.T, network, address string) net.Listener {
	t.Helper()
	listener, err := net.Listen(network, address)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })
	return listener
}

// bothWays runs a test with the quick way and with the tables.
func bothWays(t *testing.T, test func(t *testing.T)) {
	t.Run("asked", func(t *testing.T) {
		before := askFirst
		t.Cleanup(func() { askFirst = before })
		askFirst = func(there, here netip.AddrPort) (view, error) {
			seen, err := before(there, here)
			if err != nil && !errors.Is(err, errUnknown) {
				t.Skipf("this kernel does not answer: %v", err)
			}
			return seen, err
		}
		test(t)
	})
	t.Run("read", func(t *testing.T) {
		before := askFirst
		t.Cleanup(func() { askFirst = before })
		askFirst = func(_, _ netip.AddrPort) (view, error) { return view{}, errUnknown }
		test(t)
	})
}

func TestTheServerIsOfThisAccount(t *testing.T) { bothWays(t, theServerIsOfThisAccount) }

func theServerIsOfThisAccount(t *testing.T) {
	listener := listen(t, "tcp4", "127.0.0.1:0")
	conn := dial(t, listener)
	go func() {
		time.Sleep(50 * time.Millisecond) // as a busy one does
		_, _ = listener.Accept()
	}()
	if err := CheckServer(context.Background(), conn); err != nil {
		t.Fatal(err)
	}

	defer func(before time.Duration) { takeTime = before }(takeTime)
	takeTime = 100 * time.Millisecond
	conn = dial(t, listener)
	if err := CheckServer(context.Background(), conn); !errors.Is(err, errNotTaken) {
		t.Fatalf("nobody took the connection: %v", err)
	}
	in, err := listener.Accept() // the one before
	if err != nil {
		t.Fatal(err)
	}
	in.Close()
	if err := CheckServer(context.Background(), conn); !errors.Is(err, errClosed) {
		t.Fatalf("the server closed the connection: %v", err)
	}
}

// Another account takes the port, in each way that a program can do it.
func TestTheServerIsOfAnotherAccount(t *testing.T) { bothWays(t, theServerIsOfAnotherAccount) }

func theServerIsOfAnotherAccount(t *testing.T) {
	refused := func(t *testing.T, conn net.Conn) {
		t.Helper()
		begun := time.Now()
		var other OtherAccount
		if err := CheckServer(context.Background(), conn); !errors.As(err, &other) || other.Name != localpeertest.Account {
			t.Fatalf("got %v", err)
		}
		if spent := time.Since(begun); spent > time.Second {
			t.Errorf("it took %s", spent)
		}
	}
	for network, address := range map[string]string{"tcp4": "0.0.0.0:0", "tcp": "[::]:0", "tcp4 ": "127.0.0.1:0"} {
		t.Run(address, func(t *testing.T) {
			var thief net.Listener
			localpeertest.As(t, func() { thief = listen(t, network[:min(4, len(network))], address) })
			waiting := dial(t, thief)
			refused(t, waiting)
			localpeertest.As(t, func() { _, _ = thief.Accept() })
			refused(t, waiting)
			if err := CheckServer(context.Background(), waiting, localpeertest.Account); err != nil {
				t.Errorf("a service that runs as this account: %v", err)
			}
		})
	}
	t.Run("it makes room for the service", func(t *testing.T) {
		var thief net.Listener
		localpeertest.As(t, func() { thief = listen(t, "tcp4", "127.0.0.1:0") })
		conn, late := dial(t, thief), dial(t, thief)
		var held net.Conn
		localpeertest.As(t, func() { held, _ = thief.Accept() })
		defer held.Close()
		thief.Close()
		listen(t, "tcp4", thief.Addr().String())
		refused(t, conn)
		if err := CheckServer(context.Background(), late); !errors.Is(err, errClosed) {
			t.Fatalf("the connection that it had not taken: %v", err)
		}
	})
}

// A page can open a connection of its own to Redis or PostgreSQL, so the check may not cost
// much on a server with thousands of them.
func BenchmarkCheckServer(b *testing.B) {
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		b.Fatal(err)
	}
	defer listener.Close()
	for _, others := range []int{0, 5000} {
		for range others {
			conn, err := net.Dial("tcp4", listener.Addr().String())
			if err != nil {
				b.Fatal(err)
			}
			defer conn.Close()
			in, err := listener.Accept()
			if err != nil {
				b.Fatal(err)
			}
			defer in.Close()
		}
		conn, err := net.Dial("tcp4", listener.Addr().String())
		if err != nil {
			b.Fatal(err)
		}
		defer conn.Close()
		in, err := listener.Accept()
		if err != nil {
			b.Fatal(err)
		}
		defer in.Close()
		for name, way := range map[string]func(_, _ netip.AddrPort) (view, error){"asked": askKernel, "read": look} {
			b.Run(name+" with "+strconv.Itoa(others), func(b *testing.B) {
				before := askFirst
				defer func() { askFirst = before }()
				askFirst = way
				for b.Loop() {
					if err := CheckServer(context.Background(), conn); err != nil {
						b.Fatal(err)
					}
				}
			})
		}
	}
}
