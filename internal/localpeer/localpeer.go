// Package localpeer says which account of this server the other end of a TCP connection
// belongs to, when that end is on this server too. The kernel knows it and tells everybody;
// what the program itself says, in a header for example, does not matter.
package localpeer

import (
	"bufio"
	"bytes"
	"encoding/hex"
	"fmt"
	"io"
	"net/netip"
	"os"
	"strconv"
	"strings"
)

const (
	// ConnectorAccount is the account that systemd makes for cloudflared-redgres.service
	// (DynamicUser). Its number can change from start to start, and while the unit runs systemd
	// gives it to nobody else.
	ConnectorAccount = "cloudflared-redgres"

	dynamicAccounts = "/run/systemd/dynamic-uid/direct:"
)

// tables are where the kernel lists the sockets. A program that listens for IPv4 and IPv6 at
// once has its connections in the second one.
var tables = []string{"/proc/net/tcp", "/proc/net/tcp6"}

// Account returns the number of the account whose program holds the other end, at peer, of a
// connection to here. ok is false when that end is not on this server, or nobody can tell.
func Account(peer, here netip.AddrPort) (uid uint32, ok bool) {
	if !peer.Addr().Unmap().IsLoopback() && peer.Addr().Unmap() != here.Addr().Unmap() {
		return 0, false
	}
	return search(peer, here)
}

// Listener returns the number of the account whose program takes the connections to this
// address of this server, also when it takes those to every address. ok is false when there
// is none, or when nobody can tell.
func Listener(at netip.AddrPort) (uid uint32, ok bool) {
	for _, own := range []netip.Addr{at.Addr().Unmap(), netip.IPv4Unspecified(), netip.IPv6Unspecified()} {
		nobody := netip.IPv4Unspecified()
		if !own.Is4() {
			nobody = netip.IPv6Unspecified()
		}
		if uid, ok = search(netip.AddrPortFrom(own, at.Port()), netip.AddrPortFrom(nobody, 0)); ok {
			return uid, true
		}
	}
	return 0, false
}

func search(peer, here netip.AddrPort) (uid uint32, ok bool) {
	for _, table := range tables {
		file, err := os.Open(table)
		if err != nil {
			continue
		}
		uid, ok = find(file, peer, here)
		_ = file.Close()
		if ok {
			return uid, true
		}
	}
	return 0, false
}

// Connector returns the account of the tunnel that Redgres set up, while it runs.
func Connector() (uint32, bool) {
	text, err := os.Readlink(dynamicAccounts + ConnectorAccount)
	if err != nil {
		return 0, false
	}
	uid, err := strconv.ParseUint(text, 10, 32)
	return uint32(uid), err == nil && uid != 0
}

// find looks for the socket that the program at peer holds: its own address is peer, and
// the far one is here. The line with both the other way round is the socket of Redgres.
// A socket that waits for connections has nothing but zeros as its far address.
func find(table io.Reader, peer, here netip.AddrPort) (uid uint32, ok bool) {
	peer, here = plain(peer), plain(here)
	_ = each(table, peer.Port(), func(s socket) bool {
		if s.local != peer || s.far != here {
			return true
		}
		// It closed the connection already. The kernel then says 0, which is no answer: a website
		// that sends a request and closes at once would be root.
		uid, ok = s.uid, s.held
		return false
	})
	if !ok {
		return 0, false
	}
	return uid, true
}

// socket is one line of a table.
type socket struct {
	local, far netip.AddrPort
	uid        uint32
	// held says that a program has it. A connection that nobody has taken yet belongs to
	// nobody, and so does a closed one: the kernel says 0 for the account of both.
	held bool
	// open is one that data can still come through, also before a program has taken it.
	open bool
	// waits is one that takes new connections.
	waits bool
}

// each calls see for every socket with this port at one of its ends, until it returns false.
// The kernel lists those that wait for connections before all others. The other lines are not
// taken apart, because a busy server has thousands of them.
func each(table io.Reader, port uint16, see func(socket) bool) error {
	want := fmt.Appendf(nil, ":%04X ", port)
	lines := bufio.NewScanner(table)
	lines.Buffer(make([]byte, 0, 16<<10), 16<<10)
	for lines.Scan() {
		if !bytes.Contains(lines.Bytes(), want) {
			continue
		}
		//   sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode
		fields := strings.Fields(lines.Text())
		if len(fields) < 10 {
			continue
		}
		local, ok := address(fields[1])
		far, ok2 := address(fields[2])
		uid, err := strconv.ParseUint(fields[7], 10, 32)
		if !ok || !ok2 || err != nil {
			continue
		}
		state := fields[3]
		if !see(socket{
			local: local, far: far, uid: uint32(uid), held: fields[9] != "0",
			open: state == "01" || state == "03", waits: state == "0A",
		}) {
			break
		}
	}
	return lines.Err()
}

func plain(at netip.AddrPort) netip.AddrPort {
	return netip.AddrPortFrom(at.Addr().Unmap().WithZone(""), at.Port())
}

// address reads "0100007F:2256": the address in words of 32 bits as the processor keeps
// them, which on every processor Redgres runs on is the lowest byte first, then the port.
func address(text string) (netip.AddrPort, bool) {
	host, port, found := strings.Cut(text, ":")
	raw, err := hex.DecodeString(host)
	number, err2 := strconv.ParseUint(port, 16, 16)
	if !found || err != nil || err2 != nil || len(raw)%4 != 0 {
		return netip.AddrPort{}, false
	}
	for i := 0; i < len(raw); i += 4 {
		raw[i], raw[i+1], raw[i+2], raw[i+3] = raw[i+3], raw[i+2], raw[i+1], raw[i]
	}
	ip, ok := netip.AddrFromSlice(raw)
	return netip.AddrPortFrom(ip.Unmap(), uint16(number)), ok
}
