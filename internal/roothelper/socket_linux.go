package roothelper

import (
	"errors"
	"net"
	"os"
	"os/user"
	"strconv"
	"syscall"

	"golang.org/x/sys/unix"
)

// serviceUser is the account of redgres.service.
const serviceUser = "redgres"

// firstPassedFD is where systemd puts the first socket it passes.
const firstPassedFD = 3

// CheckCaller lets in root and the account of redgres.service. The mode of the
// socket already says the same; this does not depend on how the file came to be.
func CheckCaller(conn *net.UnixConn) error {
	raw, err := conn.SyscallConn()
	if err != nil {
		return err
	}
	var cred *unix.Ucred
	var credErr error
	if err := raw.Control(func(fd uintptr) {
		cred, credErr = unix.GetsockoptUcred(int(fd), unix.SOL_SOCKET, unix.SO_PEERCRED)
	}); err != nil {
		return err
	}
	if credErr != nil {
		return credErr
	}
	if cred.Uid == 0 {
		return nil
	}
	account, err := user.Lookup(serviceUser)
	if err != nil || account.Uid != strconv.FormatUint(uint64(cred.Uid), 10) {
		return ErrCaller
	}
	return nil
}

// Listener returns the listening socket systemd passed (Accept=no), or listens
// on path when one is given, for a host without systemd.
func Listener(path string) (*net.UnixListener, error) {
	if path != "" {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
		old := syscall.Umask(0o177)
		defer syscall.Umask(old)
		return net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	}
	if os.Getenv("LISTEN_PID") != strconv.Itoa(os.Getpid()) || os.Getenv("LISTEN_FDS") != "1" {
		return nil, errors.New("this command is started by systemd")
	}
	for _, name := range []string{"LISTEN_PID", "LISTEN_FDS", "LISTEN_FDNAMES"} {
		_ = os.Unsetenv(name)
	}
	file := os.NewFile(firstPassedFD, "socket")
	defer file.Close()
	listener, err := net.FileListener(file)
	if err != nil {
		return nil, err
	}
	socket, ok := listener.(*net.UnixListener)
	if !ok {
		_ = listener.Close()
		return nil, errors.New("the socket passed by systemd is not a unix socket")
	}
	// The socket file belongs to systemd, which goes on listening on it.
	socket.SetUnlinkOnClose(false)
	return socket, nil
}

// Accepted returns the connection systemd passed as standard input (Accept=yes).
func Accepted() (*net.UnixConn, error) {
	conn, err := net.FileConn(os.Stdin)
	if err != nil {
		return nil, errors.New("this command is started by systemd")
	}
	socket, ok := conn.(*net.UnixConn)
	if !ok {
		_ = conn.Close()
		return nil, errors.New("this command is started by systemd")
	}
	return socket, nil
}
