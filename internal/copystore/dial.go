package copystore

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/netip"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"time"
)

const (
	dialTimeout = 15 * time.Second
	// standsStill is how long nothing may move on a connection. A line that is only
	// slow gets all the time it needs, and a storage that puts a large file together
	// some minutes.
	standsStill = 5 * time.Minute
)

// Everything that is no address of the internet. The metadata of a cloud answers at one
// of these to every program of the server, and with it the keys of the server.
var inside = prefixes(
	"0.0.0.0/8", "10.0.0.0/8", "100.64.0.0/10", "127.0.0.0/8", "169.254.0.0/16", "172.16.0.0/12",
	"192.0.0.0/24", "192.168.0.0/16", "198.18.0.0/15", "224.0.0.0/3",
	"168.63.129.16/32", // the platform of Azure
	"::/127", "fc00::/7", "fe80::/10", "ff00::/8",
)

// Addresses of IPv6 that lead to one of IPv4: the four bytes at the end, or after 2002.
var (
	nat64 = netip.MustParsePrefix("64:ff9b::/96")
	sixTo = netip.MustParsePrefix("2002::/16")
)

func prefixes(texts ...string) (out []netip.Prefix) {
	for _, text := range texts {
		out = append(out, netip.MustParsePrefix(text))
	}
	return out
}

func within(list []netip.Prefix, ip netip.Addr) bool {
	for _, prefix := range list {
		if prefix.Contains(ip) {
			return true
		}
	}
	return false
}

// mayConnect looks at the address that a name has led to, right before the connection:
// a name can lead elsewhere a moment later.
func (o Options) mayConnect(ip netip.Addr) bool {
	ip = ip.WithZone("").Unmap()
	if within(o.Allowed, ip) {
		return true
	}
	raw := ip.As16()
	switch {
	case nat64.Contains(ip):
		return !within(inside, netip.AddrFrom4([4]byte(raw[12:16])))
	case sixTo.Contains(ip):
		return !within(inside, netip.AddrFrom4([4]byte(raw[2:6])))
	}
	return ip.IsValid() && !within(inside, ip)
}

var errInside = errors.New("this address is inside this server or its network")

func (o Options) dial(ctx context.Context, network, address string) (net.Conn, error) {
	dialer := net.Dialer{Timeout: dialTimeout, KeepAlive: 30 * time.Second, Control: func(_, to string, _ syscall.RawConn) error {
		at, err := netip.ParseAddrPort(to)
		if err != nil || !o.mayConnect(at.Addr()) {
			return errInside
		}
		return nil
	}}
	conn, err := dialer.DialContext(ctx, network, address)
	if err != nil {
		return nil, err
	}
	return o.outside(conn)
}

// outside is a connection to another server, ready for use. One that leadsHere is closed.
func (o Options) outside(conn net.Conn) (net.Conn, error) {
	if o.leadsHere(conn) {
		return nil, errors.Join(errInside, conn.Close())
	}
	return moving(conn, standsStill), nil
}

// leadsHere reports whether a connection ends on this server: then both ends have the same
// address. A copy there would be lost with the server. mayConnect cannot see it, because
// the address can be a public one.
func (o Options) leadsHere(conn net.Conn) bool {
	here, err := netip.ParseAddrPort(conn.LocalAddr().String())
	there, thereErr := netip.ParseAddrPort(conn.RemoteAddr().String())
	if err != nil || thereErr != nil {
		return false
	}
	at := there.Addr().WithZone("").Unmap()
	return here.Addr().WithZone("").Unmap() == at && !within(o.Allowed, at)
}

// movingConn ends when nothing has moved for a while. Without that, a line that is gone
// without a word would hold a copy for hours.
type movingConn struct {
	net.Conn
	still time.Duration
	moved atomic.Int64 // when, as time.Duration since start
}

var start = time.Now()

func moving(conn net.Conn, still time.Duration) *movingConn {
	c := &movingConn{Conn: conn, still: still}
	c.moved.Store(int64(time.Since(start)))
	return c
}

// Read waits for an answer as long as something still goes out: whoever sends a large
// part over a slow line hears nothing meanwhile.
func (c *movingConn) Read(p []byte) (int, error) {
	for {
		left := c.still - (time.Since(start) - time.Duration(c.moved.Load()))
		if err := c.SetReadDeadline(time.Now().Add(left)); err != nil {
			return 0, err
		}
		n, err := c.Conn.Read(p)
		if n > 0 {
			c.moved.Store(int64(time.Since(start)))
		}
		if n > 0 || !errors.Is(err, os.ErrDeadlineExceeded) || time.Since(start)-time.Duration(c.moved.Load()) >= c.still {
			return n, err
		}
	}
}

// Write cuts what goes out into small pieces, so that each one is seen to move.
func (c *movingConn) Write(p []byte) (done int, err error) {
	const most = 64 << 10
	for len(p) > 0 && err == nil {
		if err = c.SetWriteDeadline(time.Now().Add(c.still)); err != nil {
			break
		}
		var n int
		n, err = c.Conn.Write(p[:min(len(p), most)])
		c.moved.Store(int64(time.Since(start)))
		done, p = done+n, p[n:]
	}
	return done, err
}

// connectionError says what stood in the way before the place itself had a say.
func connectionError(err error) *Error {
	var known *Error
	var name *net.DNSError
	var authority x509.UnknownAuthorityError
	var host x509.HostnameError
	var invalid x509.CertificateInvalidError
	var record tls.RecordHeaderError
	switch {
	case errors.As(err, &known):
		return known
	case errors.Is(err, errInside):
		return &Error{Code: AddressRefused, err: err}
	case errors.As(err, &name):
		return &Error{Code: AddressUnknown, Soon: true, err: err}
	case errors.As(err, &invalid) && invalid.Reason == x509.Expired:
		return &Error{Code: CertificateDate, err: err}
	case errors.As(err, &authority), errors.As(err, &host), errors.As(err, &invalid):
		return &Error{Code: Certificate, err: err}
	case errors.As(err, &record):
		return &Error{Code: NotAStorage, err: err}
	}
	return &Error{Code: NoConnection, Soon: true, err: err}
}

// splitAddress takes a host and maybe a port. An IPv6 address stands in brackets.
func splitAddress(address, usual string) (host, port string, err error) {
	host, port = address, usual
	if strings.HasPrefix(address, "[") && strings.HasSuffix(address, "]") {
		host = address[1 : len(address)-1]
	} else if strings.Contains(address, ":") {
		if host, port, err = net.SplitHostPort(address); err != nil {
			return "", "", err
		}
	}
	if n, err := strconv.Atoi(port); err != nil || n < 1 || n > 65535 {
		return "", "", errors.New("the port is not one")
	}
	if ip, err := netip.ParseAddr(host); err == nil && ip.Zone() == "" {
		return host, port, nil
	}
	if len(host) > 253 || !hostText.MatchString(host) {
		return "", "", errors.New("the name of the host is not one")
	}
	return host, port, nil
}

// ReadAllowed reads the addresses and networks that root allows, one in a line. The
// folder belongs to root alone, so whoever wrote the file was root.
func ReadAllowed(path string) (out []netip.Prefix, err error) {
	raw, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	for i, line := range strings.Split(string(raw), "\n") {
		line, _, _ = strings.Cut(line, "#")
		if line = strings.TrimSpace(line); line == "" {
			continue
		}
		prefix, err := netip.ParsePrefix(line)
		if err != nil {
			ip, ipErr := netip.ParseAddr(line)
			if ipErr != nil {
				return nil, fmt.Errorf("line %d is no address and no network", i+1)
			}
			prefix = netip.PrefixFrom(ip.Unmap(), ip.Unmap().BitLen())
		}
		out = append(out, prefix.Masked())
	}
	return out, nil
}
