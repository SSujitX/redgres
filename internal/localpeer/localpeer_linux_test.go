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
