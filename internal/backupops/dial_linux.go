package backupops

import (
	"context"
	"fmt"
	"net"
	"runtime"
	"syscall"
)

// dialAs connects to a socket file as an account of this server. PostgreSQL and
// PgBouncer ask the kernel who is there, and it answers with the account of the
// thread that connects. That thread ends afterwards, so nothing else ever runs as
// this account.
func dialAs(ctx context.Context, as *account, path string) (net.Conn, error) {
	type answer struct {
		conn net.Conn
		err  error
	}
	done := make(chan answer, 1)
	go func() {
		runtime.LockOSThread() // never unlocked: Go then throws the thread away
		keep := ^uintptr(0)
		if _, _, errno := syscall.RawSyscall(syscall.SYS_SETRESUID, keep, uintptr(as.uid), keep); errno != 0 {
			done <- answer{err: fmt.Errorf("become the account of the service: %w", errno)}
			return
		}
		conn, err := new(net.Dialer).DialContext(ctx, "unix", path)
		done <- answer{conn, err}
	}()
	a := <-done
	return a.conn, a.err
}
