package backupops

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"testing"

	"golang.org/x/sys/unix"
)

// Root types some commands that start programs with the rights of others. Such a program
// can be in the hands of whoever made the file that it reads, and must not find the
// terminal of root.
func TestAProgramOfAnotherAccountFindsNoTerminal(t *testing.T) {
	const inside = "REDGRES_TEST_IN_A_TERMINAL"
	if os.Getenv(inside) == "" {
		self, err := os.Executable()
		if err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command(self, "-test.v", "-test.run=^"+t.Name()+"$")
		cmd.Env = append(os.Environ(), inside+"=1")
		cmd.Stdin = newTerminal(t)
		cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true}
		if out, err := cmd.CombinedOutput(); err != nil || !strings.Contains(string(out), "--- PASS") {
			t.Fatalf("%v\n%s", err, out)
		}
		return
	}
	const look = `exec 2>/dev/null; (: </dev/tty) && echo found; echo looked`
	if out, _ := exec.Command("/bin/sh", "-c", look).Output(); string(out) != "found\nlooked\n" {
		t.Fatalf("there is no terminal that could be found: %q", out)
	}
	as := &account{uid: os.Geteuid(), gid: os.Getegid()}
	if os.Geteuid() == 0 {
		as = &account{uid: 23458, gid: 23458}
	}
	var out bytes.Buffer
	if err := (tool{as: as, path: "/bin/sh", args: []string{"-c", look}, stdout: &out}).run(t.Context()); err != nil || out.String() != "looked\n" {
		t.Errorf("a program of another account: %q, %v", out.String(), err)
	}
}

func newTerminal(t *testing.T) *os.File {
	t.Helper()
	master, err := os.OpenFile("/dev/ptmx", os.O_RDWR|unix.O_NOCTTY, 0)
	if err != nil {
		t.Skip("no terminal can be made here:", err)
	}
	t.Cleanup(func() { _ = master.Close() })
	number, err := unix.IoctlGetUint32(int(master.Fd()), unix.TIOCGPTN)
	if err = errors.Join(err, unix.IoctlSetPointerInt(int(master.Fd()), unix.TIOCSPTLCK, 0)); err != nil {
		t.Fatal(err)
	}
	line, err := os.OpenFile("/dev/pts/"+strconv.FormatUint(uint64(number), 10), os.O_RDWR|unix.O_NOCTTY, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = line.Close() })
	return line
}
