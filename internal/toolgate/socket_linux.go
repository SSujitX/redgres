package toolgate

import (
	"context"
	"fmt"
	"net"

	"golang.org/x/sys/unix"
)

// dialSocket follows no link. The tool can write in the folder of its socket, and a link there would
// lead the browser of the owner into any other socket that only the console may open.
func dialSocket(ctx context.Context, path string) (net.Conn, error) {
	fd, err := unix.Open(path, unix.O_PATH|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	defer unix.Close(fd)
	return (&net.Dialer{Timeout: socketTimeout}).DialContext(ctx, "unix", fmt.Sprintf("/proc/self/fd/%d", fd))
}
