//go:build unix

package hostterm

import (
	"errors"
	"io/fs"
	"os"
	"syscall"
)

// private refuses a file that somebody other than this user could have written.
func private(info fs.FileInfo) error {
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || int(stat.Uid) != os.Geteuid() || info.Mode().Perm()&0o077 != 0 {
		return errors.New("the terminal password file must belong to root alone")
	}
	return nil
}
