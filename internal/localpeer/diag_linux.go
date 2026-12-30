package localpeer

import (
	"encoding/binary"
	"errors"
	"net/netip"
	"syscall"
)

// askKernel asks for the sockets of one connection by their addresses, as the program ss can.
// That takes microseconds. The tables take milliseconds, because reading them goes through
// every place for a connection that the kernel keeps, and more with thousands of them.
func askKernel(there, here netip.AddrPort) (view, error) {
	fd, err := syscall.Socket(syscall.AF_NETLINK, syscall.SOCK_RAW|syscall.SOCK_CLOEXEC, netlinkSockDiag)
	if err != nil {
		return view{}, err
	}
	defer syscall.Close(fd)
	_ = syscall.SetsockoptTimeval(fd, syscall.SOL_SOCKET, syscall.SO_RCVTIMEO, &syscall.Timeval{Sec: 1})

	seen := view{}
	switch end, err := socketOf(fd, there, here); {
	case err == nil && end.waits:
		// The kernel looks for the connection first, and then for who would take what comes.
		seen.waiter = &end
	case err == nil:
		seen.end = &end
		if !end.held {
			if waiter, err := socketOf(fd, there, netip.AddrPortFrom(unspecified(there.Addr()), 0)); err == nil && waiter.waits {
				seen.waiter = &waiter
			}
		}
	case !errors.Is(err, syscall.ENOENT):
		return view{}, err
	}
	// A kernel without this part gives the same answer as for a connection that is not there. The
	// end of this process tells both apart.
	if mine, err := socketOf(fd, here, there); err != nil || !mine.held || mine.waits {
		return view{}, errUnknown
	}
	seen.mine = true
	return seen, nil
}

const (
	netlinkSockDiag  = 4  // NETLINK_SOCK_DIAG
	sockDiagByFamily = 20 // SOCK_DIAG_BY_FAMILY
	stateListen      = 10
)

// socketOf is the socket with this address of its own and that far one. The layout is that of
// linux/inet_diag.h: struct inet_diag_req_v2 and struct inet_diag_msg.
func socketOf(fd int, local, far netip.AddrPort) (socket, error) {
	family := byte(syscall.AF_INET)
	if local.Addr().Is6() {
		family = syscall.AF_INET6
	}
	request := make([]byte, 0, syscall.NLMSG_HDRLEN+56)
	request = binary.NativeEndian.AppendUint32(request, uint32(cap(request)))
	request = binary.NativeEndian.AppendUint16(request, sockDiagByFamily)
	request = binary.NativeEndian.AppendUint16(request, syscall.NLM_F_REQUEST)
	request = append(request, 1, 0, 0, 0, 0, 0, 0, 0) // the number of the request
	request = append(request, family, syscall.IPPROTO_TCP, 0, 0, 0xff, 0xff, 0xff, 0xff)
	request = binary.BigEndian.AppendUint16(request, local.Port())
	request = binary.BigEndian.AppendUint16(request, far.Port())
	for _, address := range []netip.Addr{local.Addr(), far.Addr()} {
		var field [16]byte
		copy(field[:], address.AsSlice())
		request = append(request, field[:]...)
	}
	request = append(request, 0, 0, 0, 0, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff) // any device, no cookie

	if err := syscall.Sendto(fd, request, 0, &syscall.SockaddrNetlink{Family: syscall.AF_NETLINK}); err != nil {
		return socket{}, err
	}
	answer := make([]byte, 8<<10)
	n, from, err := syscall.Recvfrom(fd, answer, 0)
	if err != nil {
		return socket{}, err
	}
	if kernel, ok := from.(*syscall.SockaddrNetlink); !ok || kernel.Pid != 0 {
		return socket{}, errUnknown
	}
	messages, err := syscall.ParseNetlinkMessage(answer[:n])
	if err != nil || len(messages) == 0 {
		return socket{}, errUnknown
	}
	data := messages[0].Data
	switch kind := messages[0].Header.Type; {
	case kind == syscall.NLMSG_ERROR && len(data) >= 4:
		if code := int32(binary.NativeEndian.Uint32(data)); code < 0 {
			return socket{}, syscall.Errno(-code)
		}
		return socket{}, errUnknown
	case kind != sockDiagByFamily || len(data) < 72:
		return socket{}, errUnknown
	}
	state := data[1]
	return socket{
		local: local, far: far,
		uid:   binary.NativeEndian.Uint32(data[64:]),
		held:  binary.NativeEndian.Uint32(data[68:]) != 0,
		open:  state == 1 || state == 3,
		waits: state == stateListen,
	}, nil
}

func unspecified(like netip.Addr) netip.Addr {
	if like.Is6() {
		return netip.IPv6Unspecified()
	}
	return netip.IPv4Unspecified()
}
