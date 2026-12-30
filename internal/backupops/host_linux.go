package backupops

import (
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"
)

const (
	openNoFollow = syscall.O_NOFOLLOW | syscall.O_NONBLOCK
)

var errLocked = errors.New("lock is held")

func lockFile(file *os.File) error {
	err := syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
	if errors.Is(err, syscall.EWOULDBLOCK) {
		return errLocked
	}
	return err
}

// imagesToDisk waits until the images are on the disk, in the folder of Docker or in that of
// containerd. It is another function in tests.
var imagesToDisk = func(ofDocker string) {
	for _, path := range []string{ofDocker, "/var/lib/containerd"} {
		if folder, err := os.Open(path); err == nil {
			_ = unix.Syncfs(int(folder.Fd()))
			_ = folder.Close()
		}
	}
}

func ownerOf(info fs.FileInfo) int {
	if stat, ok := info.Sys().(*syscall.Stat_t); ok {
		return int(stat.Uid)
	}
	return -1
}

func linksOf(info fs.FileInfo) uint64 {
	if stat, ok := info.Sys().(*syscall.Stat_t); ok {
		return uint64(stat.Nlink)
	}
	return 0
}

const labelName = "security.selinux"

// ownLike gives a new file the SELinux label and the owner of the one at path, in this
// order: the label of a file of somebody else needs a right that the job does not have.
func ownLike(file *os.File, is fs.FileInfo, path string) error {
	label := make([]byte, 256)
	n, err := unix.Lgetxattr(path, labelName, label)
	if err == nil {
		err = unix.Fsetxattr(int(file.Fd()), labelName, label[:n], 0)
	}
	if err != nil && !errors.Is(err, unix.ENODATA) && !errors.Is(err, unix.ENOTSUP) {
		return err
	}
	if stat, ok := is.Sys().(*syscall.Stat_t); ok {
		return file.Chown(int(stat.Uid), int(stat.Gid))
	}
	return nil
}

// diskFree returns the space available to unprivileged writers and an
// identifier that is equal for paths on the same filesystem.
func diskFree(path string) (int64, uint64, error) {
	var stat syscall.Statfs_t
	if err := syscall.Statfs(path, &stat); err != nil {
		return 0, 0, err
	}
	info, err := os.Stat(path)
	if err != nil {
		return 0, 0, err
	}
	var device uint64
	if s, ok := info.Sys().(*syscall.Stat_t); ok {
		device = s.Dev
	}
	return int64(stat.Bavail) * stat.Bsize, device, nil
}

// availableMemory is what new processes can use without swapping, in bytes.
func availableMemory() (int64, error) {
	raw, err := os.ReadFile("/proc/meminfo")
	if err != nil {
		return 0, err
	}
	_, rest, _ := strings.Cut(string(raw), "MemAvailable:")
	value, _, _ := strings.Cut(rest, " kB")
	kib, err := strconv.ParseInt(strings.TrimSpace(value), 10, 64)
	if err != nil {
		return 0, errors.New("the kernel does not report available memory")
	}
	return kib << 10, nil
}

// confine runs cmd as the account in a session of its own. So cancellation reaches the
// children of a script as well, and a program that somebody took over, with the rights of
// another account, cannot ask or type anything in the terminal in which root runs this.
func confine(cmd *exec.Cmd, as *account) {
	attr := &syscall.SysProcAttr{Setsid: true}
	if as != nil && os.Geteuid() == 0 {
		attr.Credential = &syscall.Credential{Uid: uint32(as.uid), Gid: uint32(as.gid)}
	}
	cmd.SysProcAttr = attr
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM) }
	cmd.WaitDelay = killDelay
}

func killGroup(cmd *exec.Cmd) {
	if cmd.Process != nil {
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}
}
