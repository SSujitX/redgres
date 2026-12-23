package accessjob

import (
	"context"
	"net/netip"

	"github.com/SSujitX/redgres/internal/pgaccess"
)

// System is all that the job reads and changes on the server.
type System interface {
	// Lock waits until nothing else changes the same files: another run, or a
	// script that brings a new certificate.
	Lock(ctx context.Context) (unlock func(), err error)

	// Read refuses anything but a regular file of at most limit bytes. It never
	// follows a link.
	Read(path string, limit int64) ([]byte, error)
	// Write replaces a file in one step that also survives a power cut. The file
	// keeps its owner and mode; a new one gets those of the file like, or belongs
	// to root alone when like is empty.
	Write(path string, body []byte, like string) error
	// Remove is no error when the file is gone already.
	Remove(path string) error
	// Discard takes away whatever another account put at path. What it cannot
	// remove in one step gets a new name, which it returns.
	Discard(path string) (kept string, err error)

	Result() (pgaccess.Result, error)
	Publish(pgaccess.Result) error

	// Run starts a program as an account of this server, or as root when account
	// is empty, and returns what it printed.
	Run(ctx context.Context, account, program string, args ...string) (string, error)
	// Listening returns the addresses on which programs of the account listen, or
	// all programs when account is empty.
	Listening(account string, port int) ([]netip.Addr, error)
	// Connected returns the other ends of the connections to a port of this server.
	Connected(port int) ([]netip.AddrPort, error)
	// Addresses returns the addresses of this server except loopback.
	Addresses() ([]netip.Addr, error)
}
