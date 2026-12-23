package httpapi

import "syscall"

// diskOf returns the size of the file system that holds dir and what ordinary
// programs can still write to it, or nil when it cannot be told.
func diskOf(dir string) *storageDisk {
	var stat syscall.Statfs_t
	if err := syscall.Statfs(dir, &stat); err != nil {
		return nil
	}
	return &storageDisk{TotalBytes: int64(stat.Blocks) * int64(stat.Bsize), FreeBytes: int64(stat.Bavail) * int64(stat.Bsize)}
}
