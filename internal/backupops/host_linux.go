package backupops

import (
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"syscall"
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

func ownerOf(info fs.FileInfo) int {
	if stat, ok := info.Sys().(*syscall.Stat_t); ok {
		return int(stat.Uid)
	}
	return -1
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

// confine runs cmd as the account in its own process group, so cancellation
// reaches the children of a script as well.
func confine(cmd *exec.Cmd, as *account) {
	attr := &syscall.SysProcAttr{Setpgid: true}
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

// stopPostmaster asks for an immediate shutdown; the cluster is disposable.
func stopPostmaster(cmd *exec.Cmd) { _ = cmd.Process.Signal(syscall.SIGQUIT) }
