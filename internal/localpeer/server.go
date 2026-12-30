package localpeer

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"os/user"
	"runtime"
	"strconv"
	"time"
)

// takeTime is how long a program has to take a connection. One that runs needs a millisecond.
var takeTime = 2 * time.Second

var (
	errNotTaken = errors.New("no program took the connection in time")
	errClosed   = errors.New("the connection was closed again at once")
	errUnknown  = errors.New("the kernel does not say")
)

// askFirst is the quick way. Some kernels are built without it, and then the tables say it.
var askFirst = askKernel

// OtherAccount says that a program of an account that has no business there holds the port of
// a service of this server.
type OtherAccount struct {
	Name string // or its number, when it has no name
	Port uint16
}

func (e OtherAccount) Error() string {
	return fmt.Sprintf("a program of the account %s holds port %d", e.Name, e.Port)
}

// CheckServer makes sure who has the other end of a connection that Redgres opened, before
// anything is sent through it: root, the account of Redgres itself, or one of these accounts.
// While a service does not run, every account of the server can listen on its port, and would
// be told the password.
//
// It asks after the connection stands, because until then somebody else can take the port,
// and about this very connection, because whoever took it may have made room for the service
// again. One to another computer is not checked, nor on a system without these tables.
func CheckServer(ctx context.Context, conn net.Conn, accounts ...string) error {
	there, ok := addrPort(conn.RemoteAddr())
	here, ok2 := addrPort(conn.LocalAddr())
	if runtime.GOOS != "linux" || !ok || !ok2 || !there.Addr().IsLoopback() {
		return nil
	}
	allowed := func(uid uint32) bool {
		return uid == 0 || uid == uint32(os.Geteuid()) || hasNumber(accounts, uid)
	}
	ctx, cancel := context.WithTimeout(ctx, takeTime)
	defer cancel()
	for wait, before := 200*time.Microsecond, unknown; ; wait = min(2*wait, 50*time.Millisecond) {
		seen, err := askFirst(there, here)
		if err != nil {
			seen, err = look(there, here)
		}
		if err != nil {
			return fmt.Errorf("who holds port %d: %w", there.Port(), err)
		}
		now, err := seen.judge(allowed)
		if err != nil {
			return err
		}
		// The same has to be there twice. While a program takes the connection, one answer can
		// have the account 0 of before with the number of after. And a list that changes while it
		// is read can lack a line.
		if now != unknown && now == before {
			return nil
		}
		if before = now; now == taken {
			continue // what was taken stays so
		}
		select {
		case <-ctx.Done():
			return errNotTaken
		case <-time.After(wait):
		}
	}
}

// view is what the kernel says about one connection of this process.
type view struct {
	mine   bool    // the end of this process is there
	end    *socket // the other end, if it is on this server
	waiter *socket // who takes new connections to that address
}

// place is where the other end of a connection is.
type place int

const (
	unknown   place = iota // nobody can tell yet
	taken                  // a program that may have it has it
	elsewhere              // the firewall leads there
)

// judge says whether a password may go through the connection. An error is a no.
func (v view) judge(allowed func(uid uint32) bool) (place, error) {
	switch {
	case v.end != nil && v.end.held:
		if !allowed(v.end.uid) {
			return unknown, otherAccount(v.end)
		}
		return taken, nil
	// Not taken yet, or not even listed: the kernel does so when more connections come at
	// once than the program takes, and lists it with the first byte. Both go to who waits there.
	case v.waiter != nil && !allowed(v.waiter.uid):
		return unknown, otherAccount(v.waiter)
	case !v.mine || v.end != nil && !v.end.open:
		return unknown, errClosed
	// Without anybody who listens nothing says who gets what is sent: the port is free for all.
	case v.end != nil || v.waiter == nil:
		return unknown, nil
	}
	// No program of this server has the other end. The firewall leads the connection elsewhere,
	// as Docker does it without its proxy. Docker then keeps the port for itself.
	return elsewhere, nil
}

// look reads the tables.
func look(there, here netip.AddrPort) (view, error) {
	var seen view
	best := 3
	for _, name := range tables {
		file, err := os.Open(name)
		if errors.Is(err, os.ErrNotExist) && name != tables[0] {
			continue // no IPv6
		}
		if err != nil {
			return view{}, err
		}
		err = each(file, there.Port(), func(s socket) bool {
			switch {
			case s.waits:
				if order := closeness(s.local, there); order < best {
					best, seen.waiter = order, &s
				}
			case s.local == there && s.far == here:
				seen.end = &s
			case s.local == here && s.far == there:
				seen.mine = true
			}
			return true
		})
		_ = file.Close()
		if err != nil {
			return view{}, err
		}
	}
	return seen, nil
}

// closeness is the place in which the kernel asks who listens: at this address first, then at
// every one. 3 is somebody who does not get the connection.
func closeness(waiter, at netip.AddrPort) int {
	switch {
	case waiter.Port() != at.Port():
	case waiter.Addr() == at.Addr():
		return 0
	case waiter.Addr() == netip.IPv4Unspecified() && at.Addr().Is4():
		return 1
	case waiter.Addr() == netip.IPv6Unspecified():
		return 2
	}
	return 3
}

func otherAccount(s *socket) error {
	name := strconv.FormatUint(uint64(s.uid), 10)
	if account, err := user.LookupId(name); err == nil {
		name = account.Username
	}
	return OtherAccount{Name: name, Port: s.local.Port()}
}

func hasNumber(accounts []string, uid uint32) bool {
	for _, name := range accounts {
		if account, err := user.Lookup(name); err == nil && account.Uid == strconv.FormatUint(uint64(uid), 10) {
			return true
		}
	}
	return false
}

func addrPort(address net.Addr) (netip.AddrPort, bool) {
	tcp, ok := address.(*net.TCPAddr)
	if !ok {
		return netip.AddrPort{}, false
	}
	at := plain(tcp.AddrPort())
	return at, at.IsValid()
}
