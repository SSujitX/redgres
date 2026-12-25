package backupops

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const (
	sandboxNamespaces = syscall.CLONE_NEWNS | syscall.CLONE_NEWPID | syscall.CLONE_NEWNET | syscall.CLONE_NEWIPC

	prSetNoNewPrivs = 38
	rlimitNProc     = 6
	maxProcesses    = 256
)

// isolate starts cmd in new namespaces. Its process is the first one of the
// PID namespace, so killing it makes the kernel kill everything started below.
func isolate(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Cloneflags: sandboxNamespaces} // Setsid as in confine
	cmd.Cancel = func() error { return cmd.Process.Kill() }
	cmd.WaitDelay = killDelay
}

// RunSandbox is the hidden `redgres backup sandbox` command. Started as root in
// new namespaces by isolate, it hides the host, gives up root for good and
// becomes the tool: args are uid, gid, work directory, tool and its arguments.
func RunSandbox(args []string) error {
	if len(args) < 4 || os.Getpid() != 1 {
		return errors.New("sandbox: only the backup restore test starts this command")
	}
	uid, err1 := strconv.Atoi(args[0])
	gid, err2 := strconv.Atoi(args[1])
	if err := errors.Join(err1, err2); err != nil || uid <= 0 || gid <= 0 {
		return errors.New("sandbox: invalid account")
	}
	// no_new_privs belongs to a thread and must be set on the one that execs.
	runtime.LockOSThread()
	syscall.Umask(0o022) // the account must be able to walk the new root
	if err := enterEmptyRoot(args[2]); err != nil {
		return fmt.Errorf("sandbox: %w", err)
	}
	syscall.Umask(0o077)
	limit := syscall.Rlimit{Cur: maxProcesses, Max: maxProcesses}
	if err := errors.Join(
		syscall.Setrlimit(rlimitNProc, &limit),
		syscall.Setgroups(nil), syscall.Setgid(gid), syscall.Setuid(uid),
	); err != nil {
		return fmt.Errorf("sandbox: drop root: %w", err)
	}
	if _, _, errno := syscall.RawSyscall6(syscall.SYS_PRCTL, prSetNoNewPrivs, 1, 0, 0, 0, 0); errno != 0 {
		return fmt.Errorf("sandbox: no_new_privs: %w", errno)
	}
	return fmt.Errorf("sandbox: start tool: %w", syscall.Exec(args[3], args[3:], os.Environ()))
}

// enterEmptyRoot replaces the root filesystem by an empty one that holds only
// programs, /etc without the Redgres settings, and work as the writable /work.
func enterEmptyRoot(work string) error {
	if err := syscall.Mount("", "/", "", syscall.MS_REC|syscall.MS_PRIVATE, ""); err != nil {
		return fmt.Errorf("make mounts private: %w", err)
	}
	// The work directory belongs to the sandboxed account; its parent is root's.
	root := filepath.Join(filepath.Dir(work), "root")
	// Without the parents: when they are gone, whoever started this was killed, and the
	// next start of the job has cleaned up.
	if err := os.Mkdir(root, 0o700); err != nil && !errors.Is(err, os.ErrExist) {
		return err
	}
	if err := syscall.Mount("tmpfs", root, "tmpfs", syscall.MS_NOSUID|syscall.MS_NODEV, "size=1m,mode=755"); err != nil {
		return fmt.Errorf("mount root: %w", err)
	}
	const readOnly = syscall.MS_RDONLY | syscall.MS_NOSUID | syscall.MS_NODEV
	for _, dir := range []string{"/usr", "/bin", "/sbin", "/lib", "/lib32", "/lib64", "/libx32", "/etc", "/var/cache/postgresql"} {
		info, err := os.Lstat(dir)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err == nil && info.Mode()&os.ModeSymlink != 0 { // merged /usr
			var target string
			if target, err = os.Readlink(dir); err == nil {
				err = os.Symlink(target, root+dir)
			}
		} else if err == nil {
			err = bind(dir, root+dir, readOnly)
		}
		if err != nil {
			return fmt.Errorf("provide %s: %w", dir, err)
		}
	}
	if err := bind(work, root+"/work", syscall.MS_NOSUID|syscall.MS_NODEV); err != nil {
		return fmt.Errorf("provide /work: %w", err)
	}
	for _, dir := range []string{"/etc/redgres", offHostDir} {
		if _, err := os.Lstat(dir); err == nil {
			if err := syscall.Mount("tmpfs", root+dir, "tmpfs", readOnly, "size=4k,mode=000"); err != nil {
				return fmt.Errorf("hide %s: %w", dir, err)
			}
		}
	}
	if err := os.Mkdir(root+"/dev", 0o755); err != nil {
		return err
	}
	for _, device := range []string{"/dev/null", "/dev/zero", "/dev/full", "/dev/random", "/dev/urandom"} {
		if err := os.WriteFile(root+device, nil, 0o600); err != nil {
			return err
		}
		if err := syscall.Mount(device, root+device, "", syscall.MS_BIND, ""); err != nil {
			return fmt.Errorf("provide %s: %w", device, err)
		}
	}
	if err := errors.Join(os.Symlink("/work", root+"/tmp"), os.Mkdir(root+"/proc", 0o555), os.Mkdir(root+"/old", 0o700)); err != nil {
		return err
	}
	if err := syscall.Mount("proc", root+"/proc", "proc", readOnly|syscall.MS_NOEXEC, ""); err != nil {
		return fmt.Errorf("mount /proc: %w", err)
	}
	if err := syscall.PivotRoot(root, root+"/old"); err != nil {
		return fmt.Errorf("change root: %w", err)
	}
	if err := errors.Join(os.Chdir("/"), syscall.Unmount("/old", syscall.MNT_DETACH), os.Remove("/old")); err != nil {
		return fmt.Errorf("leave the old root: %w", err)
	}
	return syscall.Mount("", "/", "", syscall.MS_REMOUNT|syscall.MS_BIND|readOnly, "")
}

func bind(from, to string, flags uintptr) error {
	if err := os.MkdirAll(to, 0o755); err != nil {
		return err
	}
	if err := syscall.Mount(from, to, "", syscall.MS_BIND, ""); err != nil {
		return err
	}
	return syscall.Mount("", to, "", syscall.MS_REMOUNT|syscall.MS_BIND|flags, "")
}

// killAccount ends every process of uid and reports whether none is left. The
// PID namespace already does this for the sandbox; this also covers processes
// left by a run that was killed.
func killAccount(uid int) error {
	for range 50 {
		left := false
		entries, err := os.ReadDir("/proc")
		if err != nil {
			return err
		}
		for _, entry := range entries {
			pid, err := strconv.Atoi(entry.Name())
			if err != nil {
				continue
			}
			status, err := os.ReadFile(filepath.Join("/proc", entry.Name(), "status"))
			if err != nil {
				continue // the process ended
			}
			_, rest, _ := strings.Cut(string(status), "\nUid:")
			ids, _, _ := strings.Cut(rest, "\n")
			for _, id := range strings.Fields(ids) {
				if id == strconv.Itoa(uid) {
					left = true
					_ = syscall.Kill(pid, syscall.SIGKILL)
					break
				}
			}
		}
		if !left {
			return nil
		}
		time.Sleep(100 * time.Millisecond)
	}
	return errors.New("processes of the restore account did not end")
}
