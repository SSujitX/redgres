//go:build !linux

package roothelper

import (
	"errors"
	"net"
)

var errLinuxOnly = errors.New("root helpers run on Linux only")

func CheckCaller(*net.UnixConn) error { return errLinuxOnly }

func Listener(string) (*net.UnixListener, error) { return nil, errLinuxOnly }

func Accepted() (*net.UnixConn, error) { return nil, errLinuxOnly }
