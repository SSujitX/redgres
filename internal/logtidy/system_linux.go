package logtidy

import (
	"errors"
	"io/fs"
	"os"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

// openSafely neither follows a link nor waits for the other end of a pipe.
const openSafely = unix.O_NOFOLLOW | unix.O_NONBLOCK

func links(info fs.FileInfo) uint64 {
	if s, ok := info.Sys().(*syscall.Stat_t); ok {
		return uint64(s.Nlink)
	}
	return 0
}

// allocated is the space a file takes on the disk, which a hole in it does not.
func allocated(info fs.FileInfo) int64 {
	if s, ok := info.Sys().(*syscall.Stat_t); ok {
		return s.Blocks * 512
	}
	return info.Size()
}

// changed is when a file was last written, renamed or given to somebody.
func changed(info fs.FileInfo) time.Time {
	if s, ok := info.Sys().(*syscall.Stat_t); ok {
		return time.Unix(s.Ctim.Unix())
	}
	return time.Time{}
}

// tryLock takes a lock that lasts until the file is closed, if nobody has it.
func tryLock(f *os.File) (bool, error) {
	err := unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB)
	if errors.Is(err, unix.EWOULDBLOCK) {
		return false, nil
	}
	return err == nil, err
}

// dress gives a new file the time, mode, owner and group of another. The owner
// comes last: after it root would need one more right for the rest.
func dress(f *os.File, like fs.FileInfo, changed time.Time) error {
	at := unix.NsecToTimeval(changed.UnixNano())
	if err := unix.Futimes(int(f.Fd()), []unix.Timeval{at, at}); err != nil {
		return err
	}
	if err := f.Chmod(like.Mode().Perm()); err != nil {
		return err
	}
	s := like.Sys().(*syscall.Stat_t)
	return f.Chown(int(s.Uid), int(s.Gid))
}

// release gives the space of a range back and keeps the size of the file.
func release(f *os.File, from, to int64) error {
	return unix.Fallocate(int(f.Fd()), unix.FALLOC_FL_PUNCH_HOLE|unix.FALLOC_FL_KEEP_SIZE, from, to-from)
}

func setAttribute(f *os.File, name string, value []byte) error {
	return unix.Fsetxattr(int(f.Fd()), name, value, 0)
}

func attribute(f *os.File, name string, value []byte) (int, error) {
	return unix.Fgetxattr(int(f.Fd()), name, value)
}
