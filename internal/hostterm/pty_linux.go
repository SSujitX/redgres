package hostterm

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

const (
	loginPath  = "/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin:/snap/bin"
	killAfter  = 5 * time.Second
	passwdFile = "/etc/passwd"
)

// envFiles are what an SSH login on Ubuntu reads as well (pam_env).
var envFiles = []string{"/etc/environment", "/etc/default/locale"}

// ptyShell is the login shell of root on a pseudo-terminal.
type ptyShell struct {
	master *os.File
	cmd    *exec.Cmd
	exited chan struct{}
	hangup sync.Once
}

func startShell(cols, rows int) (Shell, error) {
	home, path := rootAccount()
	env := loginEnv(home, path)

	master, err := os.OpenFile("/dev/ptmx", os.O_RDWR|unix.O_NOCTTY|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	p := &ptyShell{master: master, exited: make(chan struct{})}
	var number uint32
	err = p.control(func(fd int) (err error) {
		if err = unix.IoctlSetPointerInt(fd, unix.TIOCSPTLCK, 0); err != nil {
			return err
		}
		number, err = unix.IoctlGetUint32(fd, unix.TIOCGPTN)
		return err
	})
	if err == nil {
		err = p.Resize(cols, rows)
	}
	if err != nil {
		_ = master.Close()
		return nil, fmt.Errorf("pseudo-terminal: %w", err)
	}
	line, err := os.OpenFile("/dev/pts/"+strconv.FormatUint(uint64(number), 10), os.O_RDWR|unix.O_NOCTTY|unix.O_CLOEXEC, 0)
	if err != nil {
		_ = master.Close()
		return nil, err
	}
	defer line.Close()

	p.cmd = &exec.Cmd{
		Path: path,
		// A leading "-" is how a login shell is asked for.
		Args: []string{"-" + filepath.Base(path)},
		Env:  env, Dir: home,
		Stdin: line, Stdout: line, Stderr: line,
		SysProcAttr: &syscall.SysProcAttr{Setsid: true, Setctty: true, Ctty: 0},
	}
	if err := p.cmd.Start(); err != nil {
		_ = master.Close()
		return nil, err
	}
	return p, nil
}

// control runs an ioctl without taking the file out of the poller, as Fd would.
func (p *ptyShell) control(call func(fd int) error) error {
	raw, err := p.master.SyscallConn()
	if err != nil {
		return err
	}
	var failed error
	if err := raw.Control(func(fd uintptr) { failed = call(int(fd)) }); err != nil {
		return err
	}
	return failed
}

func (p *ptyShell) Read(b []byte) (int, error)  { return p.master.Read(b) }
func (p *ptyShell) Write(b []byte) (int, error) { return p.master.Write(b) }

func (p *ptyShell) Resize(cols, rows int) error {
	return p.control(func(fd int) error {
		return unix.IoctlSetWinsize(fd, unix.TIOCSWINSZ, &unix.Winsize{Col: uint16(cols), Row: uint16(rows)})
	})
}

func (p *ptyShell) Busy() bool {
	group := 0
	err := p.control(func(fd int) (err error) {
		group, err = unix.IoctlGetInt(fd, unix.TIOCGPGRP)
		return err
	})
	return err == nil && group > 0 && group != p.cmd.Process.Pid
}

// Hangup closes the line. Shell and foreground command get SIGHUP from the
// kernel. A shell that ignores it is killed.
func (p *ptyShell) Hangup() {
	p.hangup.Do(func() {
		_ = p.master.Close()
		go func() {
			select {
			case <-p.exited:
			case <-time.After(killAfter):
				_ = p.cmd.Process.Kill()
			}
		}()
	})
}

func (p *ptyShell) Wait() int {
	defer close(p.exited)
	err := p.cmd.Wait()
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		if status, ok := exit.Sys().(syscall.WaitStatus); ok && status.Signaled() {
			return 128 + int(status.Signal())
		}
		return exit.ExitCode()
	}
	if err != nil {
		return 1
	}
	return 0
}

// rootAccount reads home and shell of root. The static binary has no NSS, and
// root is a local account everywhere.
func rootAccount() (home, shell string) {
	home, shell = "/root", "/bin/bash"
	content, err := os.ReadFile(passwdFile)
	if err != nil {
		return home, shell
	}
	for line := range strings.Lines(string(content)) {
		fields := strings.Split(strings.TrimSpace(line), ":")
		if len(fields) != 7 || fields[0] != accountName {
			continue
		}
		if fields[5] != "" {
			home = fields[5]
		}
		if fields[6] != "" {
			shell = fields[6]
		}
	}
	return home, shell
}

func loginEnv(home, shell string) []string {
	values := map[string]string{"PATH": loginPath, "LANG": "C.UTF-8"}
	for _, name := range envFiles {
		if content, err := os.ReadFile(name); err == nil {
			readEnv(content, values)
		}
	}
	for name, value := range map[string]string{
		"HOME": home, "USER": accountName, "LOGNAME": accountName, "SHELL": shell,
		"TERM": "xterm-256color", "COLORTERM": "truecolor", "REDGRES_TERMINAL": "1",
	} {
		values[name] = value
	}
	env := make([]string, 0, len(values))
	for name, value := range values {
		env = append(env, name+"="+value)
	}
	return env
}

// readEnv understands NAME=value and NAME="value", one a line.
func readEnv(content []byte, values map[string]string) {
	lines := bufio.NewScanner(bytes.NewReader(content))
	for lines.Scan() {
		line := strings.TrimPrefix(strings.TrimSpace(lines.Text()), "export ")
		name, value, ok := strings.Cut(line, "=")
		if !ok || name == "" || strings.ContainsAny(name, "# \t\"'") {
			continue
		}
		if n := len(value); n >= 2 && (value[0] == '"' || value[0] == '\'') && value[n-1] == value[0] {
			value = value[1 : n-1]
		}
		if !strings.ContainsRune(value, 0) {
			values[name] = value
		}
	}
}
