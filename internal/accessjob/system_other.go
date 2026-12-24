//go:build !linux

package accessjob

import (
	"context"
	"errors"
	"net/netip"

	"github.com/SSujitX/redgres/internal/pgaccess"
)

var errLinux = errors.New("access to PostgreSQL is managed only on Linux")

// Host exists on other systems so that the command builds there.
type Host struct{}

func (Host) Lock(context.Context) (func(), error)        { return nil, errLinux }
func (Host) Read(string, int64) ([]byte, error)          { return nil, errLinux }
func (Host) Write(string, []byte, string) error          { return errLinux }
func (Host) Remove(string) error                         { return errLinux }
func (Host) Discard(string) (string, error)              { return "", errLinux }
func (Host) Result() (pgaccess.Result, error)            { return pgaccess.Result{}, errLinux }
func (Host) Publish(pgaccess.Result) error               { return errLinux }
func (Host) Listening(string, int) ([]netip.Addr, error) { return nil, errLinux }
func (Host) Connected(int) ([]netip.AddrPort, error)     { return nil, errLinux }
func (Host) Addresses() ([]netip.Addr, error)            { return nil, errLinux }
func (Host) Run(context.Context, string, string, ...string) (string, error) {
	return "", errLinux
}
