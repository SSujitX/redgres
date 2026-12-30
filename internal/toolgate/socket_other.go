//go:build !linux

package toolgate

import (
	"context"
	"net"
)

// Redgres runs on Linux. This is for the tests on the computer of a developer.
func dialSocket(ctx context.Context, path string) (net.Conn, error) {
	return (&net.Dialer{Timeout: socketTimeout}).DialContext(ctx, "unix", path)
}
