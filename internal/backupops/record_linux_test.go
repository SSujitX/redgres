package backupops

import (
	"errors"
	"path/filepath"
	"runtime"
	"testing"
	"unsafe"

	"golang.org/x/sys/unix"

	"github.com/SSujitX/redgres/internal/backupwork"
)

// The unit allows @system-service. systemd 252, as on AlmaLinux 9, does not count
// fchmodat2 to it, and answers with EPERM instead of ENOSYS, for which Go would know
// another way.
func TestARecordIsWrittenWhereTheUnitForbidsNewSystemCalls(t *testing.T) {
	path := filepath.Join(t.TempDir(), "backup.json")
	result := make(chan error)
	go func() {
		runtime.LockOSThread() // for good: the filter belongs to this thread, which ends with it
		if err := forbid(unix.SYS_FCHMODAT2); err != nil {
			t.Logf("the filter cannot be set: %v", err)
		}
		if err := unix.Fchmodat(unix.AT_FDCWD, path, 0o644, unix.AT_SYMLINK_NOFOLLOW); !errors.Is(err, unix.EPERM) {
			t.Errorf("the call is not forbidden: %v", err)
		}
		result <- writeRecord(path, backupwork.BackupRun{ID: "a"})
	}()
	if err := <-result; err != nil {
		t.Fatal(err)
	}
	var got backupwork.BackupRun
	if err := readRecord(path, &got); err != nil || got.ID != "a" {
		t.Fatalf("record = %+v, %v", got, err)
	}
}

// forbid lets one system call of this thread fail with EPERM.
func forbid(call uint32) error {
	filter := []unix.SockFilter{
		{Code: unix.BPF_LD | unix.BPF_W | unix.BPF_ABS, K: 0}, // the number of the call
		{Code: unix.BPF_JMP | unix.BPF_JEQ | unix.BPF_K, K: call, Jf: 1},
		{Code: unix.BPF_RET | unix.BPF_K, K: unix.SECCOMP_RET_ERRNO | uint32(unix.EPERM)},
		{Code: unix.BPF_RET | unix.BPF_K, K: unix.SECCOMP_RET_ALLOW},
	}
	program := unix.SockFprog{Len: uint16(len(filter)), Filter: &filter[0]}
	if err := unix.Prctl(unix.PR_SET_NO_NEW_PRIVS, 1, 0, 0, 0); err != nil {
		return err
	}
	return unix.Prctl(unix.PR_SET_SECCOMP, unix.SECCOMP_MODE_FILTER, uintptr(unsafe.Pointer(&program)), 0, 0)
}
