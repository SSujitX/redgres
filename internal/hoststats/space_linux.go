package hoststats

import (
	"fmt"
	"os"
	"syscall"

	"golang.org/x/sys/unix"
)

// spaceOf asks a file system how full it is. It skips single files, which
// containers have mounted.
func spaceOf(mount string) (space, bool) {
	info, err := os.Stat(mount)
	if err != nil || !info.IsDir() {
		return space{}, false
	}
	var s syscall.Statfs_t
	if err := syscall.Statfs(mount, &s); err != nil {
		return space{}, false
	}
	block := s.Frsize
	if block <= 0 {
		block = s.Bsize
	}
	device := uint64(info.Sys().(*syscall.Stat_t).Dev)
	return space{
		device: fmt.Sprintf("%d:%d", unix.Major(device), unix.Minor(device)),
		block:  uint64(block), total: s.Blocks, free: s.Bfree, available: s.Bavail, files: s.Files, freeFiles: s.Ffree,
	}, true
}
