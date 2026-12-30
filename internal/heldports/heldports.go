// Package heldports gives the console the ports that root holds for it (ADR-038).
//
// systemd opens them as root and keeps them open while the console does not run. A port
// that the console opened itself would be free at every restart, and then any account of
// the server could take it and show the owner a sign-in page of its own.
package heldports

import (
	"net"
	"net/netip"
	"os"
	"strconv"
)

// firstPassedFD is where systemd puts the first socket it passes.
const firstPassedFD = 3

// Set is what systemd passed. One goroutine uses it, before anything is served.
type Set struct {
	held []net.Listener
	own  []string
}

// Take takes over the sockets that systemd passed to this process: none for a console that
// something else started, as in development. Call it before any other program is started,
// which would get them as well.
func Take() *Set {
	count, err := strconv.Atoi(os.Getenv("LISTEN_FDS"))
	mine := err == nil && os.Getenv("LISTEN_PID") == strconv.Itoa(os.Getpid())
	for _, name := range []string{"LISTEN_PID", "LISTEN_FDS", "LISTEN_FDNAMES"} {
		_ = os.Unsetenv(name)
	}
	files := []*os.File{}
	for i := 0; mine && i < count; i++ {
		files = append(files, os.NewFile(uintptr(firstPassedFD+i), "socket"))
	}
	return from(files)
}

// from leaves out what is no TCP port. The address is taken then, so Listen says that.
func from(files []*os.File) *Set {
	set := &Set{}
	for _, file := range files {
		listener, err := net.FileListener(file)
		_ = file.Close() // the listener has a copy, which no other program gets
		if err != nil {
			continue
		}
		if _, ok := listener.(*net.TCPListener); !ok {
			_ = listener.Close()
			continue
		}
		set.held = append(set.held, held{listener})
	}
	return set
}

// Listen is net.Listen, but gives the socket that root holds for exactly this address, if
// there is one. It goes by the address and not by the name of the socket: the settings
// decide where the console answers, and a socket that is not in them is not used.
func (s *Set) Listen(network, address string) (net.Listener, error) {
	want, err := net.ResolveTCPAddr(network, address)
	if err != nil {
		return nil, err
	}
	for i, listener := range s.held {
		if port(listener.Addr().(*net.TCPAddr)) == port(want) {
			s.held = append(s.held[:i], s.held[i+1:]...)
			return listener, nil
		}
	}
	listener, err := net.Listen(network, address)
	if err == nil {
		s.own = append(s.own, address)
	}
	return listener, err
}

// held leaves out who gave up while the console did not run. The request still waits in the
// socket, and to delete something minutes after the owner turned away would be a surprise.
type held struct{ net.Listener }

func (l held) Accept() (net.Conn, error) {
	for {
		conn, err := l.Listener.Accept()
		if err != nil || !gaveUp(conn) {
			return conn, err
		}
		_ = conn.Close()
	}
}

// port makes addresses equal that are the same to net.Listen: 0.0.0.0 and :: both listen on
// IPv4 and IPv6.
func port(address *net.TCPAddr) netip.AddrPort {
	at := address.AddrPort()
	ip := at.Addr().Unmap()
	if !ip.IsValid() || ip.IsUnspecified() {
		ip = netip.IPv6Unspecified()
	}
	return netip.AddrPortFrom(ip, at.Port())
}

// Own are the addresses that root did not hold, so that the console opened them itself.
func (s *Set) Own() []string { return s.own }

// Close closes what the console did not ask for. systemd still holds it.
func (s *Set) Close() {
	for _, listener := range s.held {
		_ = listener.Close()
	}
	s.held = nil
}
