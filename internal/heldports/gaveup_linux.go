package heldports

import (
	"net"

	"golang.org/x/sys/unix"
)

// waitedMillis is how long a closed connection has said nothing before nobody waits for its
// answer. A client that sends its request and closes its side at once still gets one.
const waitedMillis = 1000

func gaveUp(conn net.Conn) bool {
	tcp, ok := conn.(*net.TCPConn)
	if !ok {
		return false
	}
	raw, err := tcp.SyscallConn()
	if err != nil {
		return false
	}
	gone := false
	_ = raw.Control(func(fd uintptr) {
		info, err := unix.GetsockoptTCPInfo(int(fd), unix.IPPROTO_TCP, unix.TCP_INFO)
		gone = err == nil && info.State != unix.BPF_TCP_ESTABLISHED && info.Last_data_recv >= waitedMillis
	})
	return gone
}
