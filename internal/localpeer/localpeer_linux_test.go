package localpeer

import (
	"net"
	"net/netip"
	"os"
	"testing"
)

// The kernel says that both ends of a connection of this test belong to its own account.
func TestAccountOfThisProcess(t *testing.T) {
	for _, address := range []string{"127.0.0.1:0", "[::1]:0"} {
		listener, err := net.Listen("tcp", address)
		if err != nil {
			t.Logf("%s: %v", address, err) // a container without IPv6
			continue
		}
		defer listener.Close()
		out, err := net.Dial("tcp", listener.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		defer out.Close()
		in, err := listener.Accept()
		if err != nil {
			t.Fatal(err)
		}
		defer in.Close()
		peer, here := netip.MustParseAddrPort(in.RemoteAddr().String()), netip.MustParseAddrPort(in.LocalAddr().String())
		if uid, ok := Account(peer, here); !ok || int(uid) != os.Geteuid() {
			t.Errorf("%s: got %d %v, want %d", address, uid, ok, os.Geteuid())
		}
	}
}

// Who listens at an address, also with all others, and nobody where nothing does.
func TestListenerOfThisProcess(t *testing.T) {
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	at := netip.MustParseAddrPort(listener.Addr().String())
	if uid, ok := Listener(at); !ok || int(uid) != os.Geteuid() {
		t.Errorf("got %d %v, want %d", uid, ok, os.Geteuid())
	}
	listener.Close()
	if uid, ok := Listener(at); ok {
		t.Errorf("a closed port belongs to %d", uid)
	}
	// As a container does whose port Docker opens for everybody.
	for network, address := range map[string]string{"tcp4": "0.0.0.0:0", "tcp": "[::]:0"} {
		every, err := net.Listen(network, address)
		if err != nil {
			t.Logf("%s: %v", address, err) // a system without IPv6
			continue
		}
		port := netip.MustParseAddrPort(every.Addr().String()).Port()
		if uid, ok := Listener(netip.AddrPortFrom(netip.MustParseAddr("127.0.0.1"), port)); !ok || int(uid) != os.Geteuid() {
			t.Errorf("%s: got %d %v, want %d", address, uid, ok, os.Geteuid())
		}
		every.Close()
	}
}

// A program can send its request and close at once. The kernel still has the connection then, and says that it is of
// root, because nobody holds it any more. A website on this server must not become root that way.
func TestAProgramThatClosedIsNobody(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	out, err := net.Dial("tcp", listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	in, err := listener.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	if _, err := out.Write([]byte("GET")); err != nil {
		t.Fatal(err)
	}
	out.Close()
	if _, err := in.Read(make([]byte, 3)); err != nil {
		t.Fatal(err)
	}
	peer, here := netip.MustParseAddrPort(in.RemoteAddr().String()), netip.MustParseAddrPort(in.LocalAddr().String())
	if uid, ok := Account(peer, here); ok {
		t.Fatalf("the closed connection belongs to %d", uid)
	}
}
