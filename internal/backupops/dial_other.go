//go:build !linux

package backupops

import (
	"context"
	"errors"
	"net"
)

func dialAs(context.Context, *account, string) (net.Conn, error) {
	return nil, errors.New("only available on Linux")
}
