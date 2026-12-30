//go:build !linux

package heldports

import "net"

// gaveUp is for the sockets of systemd, which only Linux has.
func gaveUp(net.Conn) bool { return false }
