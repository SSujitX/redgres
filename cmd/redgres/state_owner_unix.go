//go:build unix

package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// serviceAccount runs the web process. Only the tests take another one.
var serviceAccount = "redgres"

const (
	asServiceTimeout  = 30 * time.Second
	asServiceMaxBytes = 16 << 10
)

// runAsService runs this program with the rights of the web process and returns
// what it prints. Other programs of that account can reach into the child, so it
// gets nothing that account may not know, no environment and, in a session of its own, no way to type
// into the terminal of root.
func runAsService(ctx context.Context, in io.Reader, args ...string) ([]byte, error) {
	self, err := os.Executable()
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, asServiceTimeout)
	defer cancel()
	var out, problem limitedBuffer
	cmd := exec.CommandContext(ctx, self, args...)
	cmd.Env, cmd.Dir = []string{}, "/"
	cmd.Stdin = in
	cmd.Stdout, cmd.Stderr, cmd.WaitDelay = &out, &problem, time.Second
	service, err := serviceCredential()
	if err != nil {
		return nil, err
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Credential: service}
	if err := cmd.Run(); err != nil {
		if text := strings.TrimSpace(problem.String()); text != "" {
			// Quoted, so that nothing in it can send control codes to the terminal.
			return nil, errors.New(strconv.Quote(text))
		}
		return nil, err
	}
	return out.Bytes(), nil
}

// serviceCredential is nil when there is no service account, and then no web
// process with fewer rights than root either.
func serviceCredential() (*syscall.Credential, error) {
	account, err := user.Lookup(serviceAccount)
	var unknown user.UnknownUserError
	if errors.As(err, &unknown) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	uid, err1 := strconv.ParseUint(account.Uid, 10, 32)
	gid, err2 := strconv.ParseUint(account.Gid, 10, 32)
	if err := errors.Join(err1, err2); err != nil {
		return nil, err
	}
	return &syscall.Credential{Uid: uint32(uid), Gid: uint32(gid)}, nil
}

// serviceControls reports whether this is root and the service can put files next
// to path, or exchange one of the folders above it.
func serviceControls(path string) (bool, error) {
	if os.Geteuid() != 0 {
		return false, nil
	}
	service, err := serviceCredential()
	if service == nil || err != nil {
		return false, err
	}
	nearest := true
	for dir := filepath.Dir(path); ; dir = filepath.Dir(dir) {
		info, err := os.Lstat(dir)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return false, err
		}
		if err == nil {
			owner, mode := info.Sys().(*syscall.Stat_t), info.Mode()
			// In a folder like /tmp anyone can add a name, but not exchange that of another.
			everyone := mode&0o002 != 0 && (nearest || mode&fs.ModeSticky == 0)
			if owner.Uid == service.Uid || owner.Gid == service.Gid && mode&0o020 != 0 || everyone {
				return true, nil
			}
			nearest = false
		}
		if dir == filepath.Dir(dir) {
			return false, nil
		}
	}
}

// limitedBuffer refuses more than an honest child writes.
type limitedBuffer struct{ bytes.Buffer }

func (b *limitedBuffer) Write(p []byte) (int, error) {
	if b.Len()+len(p) > asServiceMaxBytes {
		return 0, errors.New("too much output")
	}
	return b.Buffer.Write(p)
}
