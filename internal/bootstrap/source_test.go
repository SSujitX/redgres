package bootstrap

import (
	"errors"
	"net"
	"net/netip"
	"testing"
	"time"
)

type peerConn struct {
	net.Conn
	remote net.Addr
	closed *bool
}

func (c peerConn) RemoteAddr() net.Addr { return c.remote }
func (c peerConn) Close() error         { *c.closed = true; return nil }

type peerListener struct {
	net.Listener
	conns []net.Conn
}

func (l *peerListener) Accept() (net.Conn, error) {
	if len(l.conns) == 0 {
		return nil, errors.New("done")
	}
	conn := l.conns[0]
	l.conns = l.conns[1:]
	return conn, nil
}

func TestRestrictedListenerDropsOtherSources(t *testing.T) {
	allowed := []netip.Prefix{netip.MustParsePrefix("203.0.113.7/32"), netip.MustParsePrefix("2001:db8:1::/48")}
	for _, tc := range []struct {
		ip   string
		want bool
	}{
		{"203.0.113.7", true},
		{"::ffff:203.0.113.7", true},
		{"203.0.113.8", false},
		{"2001:db8:1::5", true},
		{"2001:db8:2::5", false},
		{"127.0.0.1", true},
		{"::1", true},
		{"10.0.0.1", false},
	} {
		closed := false
		conn := peerConn{remote: &net.TCPAddr{IP: net.ParseIP(tc.ip), Port: 40000}, closed: &closed}
		got, err := sourceFilter{Listener: &peerListener{conns: []net.Conn{conn}}, allowed: allowed}.Accept()
		if (err == nil && got != nil) != tc.want || closed == tc.want {
			t.Errorf("%s: accepted=%v closed=%v want accepted=%v", tc.ip, err == nil, closed, tc.want)
		}
	}
}

func TestRestrictedListenerStillServesLoopback(t *testing.T) {
	l := New(okHandler(), "127.0.0.1:0", time.Minute)
	l.Restrict([]netip.Prefix{netip.MustParsePrefix("203.0.113.7/32")})
	if err := l.Start(); err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	dial(t, l.Addr())
}
