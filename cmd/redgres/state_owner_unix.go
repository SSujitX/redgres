//go:build unix

package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"os/user"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const (
	serviceAccount    = "redgres"
	asServiceTimeout  = 30 * time.Second
	asServiceMaxBytes = 16 << 10
)

// runAsService runs this program with the rights of the web process and returns
// what it prints. Other programs of that account can reach into the child, so it
// gets no secret, no environment and, in a session of its own, no way to type
// into the terminal of root.
func runAsService(ctx context.Context, args ...string) ([]byte, error) {
	self, err := os.Executable()
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, asServiceTimeout)
	defer cancel()
	var out, problem limitedBuffer
	cmd := exec.CommandContext(ctx, self, args...)
	cmd.Env, cmd.Dir = []string{}, "/"
	cmd.Stdout, cmd.Stderr, cmd.WaitDelay = &out, &problem, time.Second
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	var unknown user.UnknownUserError
	switch account, err := user.Lookup(serviceAccount); {
	case errors.As(err, &unknown):
		// No service account means no web process with fewer rights than root.
	case err != nil:
		return nil, err
	default:
		uid, err1 := strconv.ParseUint(account.Uid, 10, 32)
		gid, err2 := strconv.ParseUint(account.Gid, 10, 32)
		if err := errors.Join(err1, err2); err != nil {
			return nil, err
		}
		cmd.SysProcAttr.Credential = &syscall.Credential{Uid: uint32(uid), Gid: uint32(gid)}
	}
	if err := cmd.Run(); err != nil {
		if text := strings.TrimSpace(problem.String()); text != "" {
			// Quoted, so that nothing in it can send control codes to the terminal.
			return nil, errors.New(strconv.Quote(text))
		}
		return nil, err
	}
	return out.Bytes(), nil
}

// limitedBuffer refuses more than an honest child writes.
type limitedBuffer struct{ bytes.Buffer }

func (b *limitedBuffer) Write(p []byte) (int, error) {
	if b.Len()+len(p) > asServiceMaxBytes {
		return 0, errors.New("too much output")
	}
	return b.Buffer.Write(p)
}
