//go:build unix

package copies

import (
	"errors"
	"io/fs"
	"os/user"
	"strconv"
	"syscall"
)

// serviceUser is the account of redgres.service. The backup job gives it every backup.
const serviceUser = "redgres"

var errNotOurs = errors.New("this file does not belong to the console alone")

// OfTheConsole accepts what a download in the console could send: a file of its account.
// With a second name somewhere it could be one of somebody else.
func OfTheConsole(info fs.FileInfo) error {
	account, err := user.Lookup(serviceUser)
	if err != nil {
		return err
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || strconv.FormatUint(uint64(stat.Uid), 10) != account.Uid || stat.Nlink != 1 {
		return errNotOurs
	}
	return nil
}
