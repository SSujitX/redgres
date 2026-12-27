package notify

import (
	"context"
	"net"
	"net/netip"
	"syscall"
)

// Where a request may go. The owner enters the address, and the owner password is
// asked for it, but a name can lead anywhere, today here and tomorrow there. So the
// address is looked at when the connection is made, after the name was resolved, and
// what is looked at is what is connected to.

var (
	// metadata are the addresses on which hosting companies tell a server its own
	// secrets, where they are not link-local.
	metadata = []netip.Addr{
		netip.MustParseAddr("fd00:ec2::254"),   // Amazon
		netip.MustParseAddr("fd20:ce::254"),    // Google
		netip.MustParseAddr("100.100.100.200"), // Alibaba
		netip.MustParseAddr("192.0.0.192"),     // Oracle
		netip.MustParseAddr("168.63.129.16"),   // Azure
	}
	// never are networks that lead to this server or to nobody.
	never = []netip.Prefix{
		netip.MustParsePrefix("0.0.0.0/8"),
		netip.MustParsePrefix("240.0.0.0/4"),
		netip.MustParsePrefix("::/96"),
	}
	// carriers hold an IPv4 address in their last or their middle bytes.
	nat64   = netip.MustParsePrefix("64:ff9b::/96")
	sixTo4  = netip.MustParsePrefix("2002::/16")
	tunnels = netip.MustParsePrefix("100.64.0.0/10") // private networks such as Tailscale
)

// allowed refuses this server, link-local and metadata addresses. With onlyPrivate it
// refuses everything outside the own network as well.
func allowed(ip netip.Addr, onlyPrivate bool) error {
	ip = ip.Unmap().WithZone("")
	switch b := ip.As16(); {
	case ip.Is6() && nat64.Contains(ip):
		ip = netip.AddrFrom4([4]byte(b[12:16]))
	case ip.Is6() && sixTo4.Contains(ip):
		ip = netip.AddrFrom4([4]byte(b[2:6]))
	}
	if !ip.IsValid() || ip.IsUnspecified() || ip.IsLoopback() || ip.IsMulticast() || ip.IsLinkLocalUnicast() {
		return AddressRefused
	}
	for _, one := range metadata {
		if ip == one {
			return AddressRefused
		}
	}
	for _, network := range never {
		if network.Contains(ip) {
			return AddressRefused
		}
	}
	if onlyPrivate && !ip.IsPrivate() && !tunnels.Contains(ip) {
		return AddressRefused
	}
	return nil
}

// dial connects to where a name leads, if messages may go there.
func (s *Sender) dial(ctx context.Context, address string, onlyPrivate bool) (net.Conn, error) {
	if s.Connect != nil {
		return s.Connect(ctx, address, onlyPrivate)
	}
	dialer := net.Dialer{
		Timeout: connectTime,
		Control: func(_, address string, _ syscall.RawConn) error {
			to, err := netip.ParseAddrPort(address)
			if err != nil {
				return AddressRefused
			}
			return allowed(to.Addr(), onlyPrivate)
		},
	}
	conn, err := dialer.DialContext(ctx, "tcp", address)
	if err != nil {
		return nil, why(err)
	}
	return conn, nil
}
