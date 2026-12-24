// Package selinux starts programs in the domain that this process runs in.
//
// The policy moves some programs, docker for one, into a domain of their own. For a
// unit with NoNewPrivileges the kernel refuses that, starts the program in the old
// domain all the same, and records a denial each time. Asking for the old domain has
// the same result and records nothing. It needs no rule and allows nothing new.
package selinux

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
)

// Both are other folders in tests.
var (
	system = "/sys/fs/selinux"
	thread = "/proc/thread-self/attr"
)

// Start is cmd.Start. Only for units with NoNewPrivileges: elsewhere the program
// should get the domain that the policy has for it.
func Start(cmd *exec.Cmd) error {
	return keep(cmd.Start)
}

func keep(start func() error) error {
	// AppArmor has files with the same names, and other words in them.
	if _, err := os.Stat(filepath.Join(system, "enforce")); err != nil {
		return start()
	}
	// The request is one of this thread, and holds for the next program it starts.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	next := filepath.Join(thread, "exec")
	own, err := os.ReadFile(filepath.Join(thread, "current"))
	if err != nil || os.WriteFile(next, own, 0) != nil {
		return start() // with a denial in the log, as without this package
	}
	defer func() { _ = os.WriteFile(next, []byte("\n"), 0) }()
	return start()
}
