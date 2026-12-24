package hostlogs

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/SSujitX/redgres/internal/selinux"
)

// command is a running child whose output is read.
type command interface {
	io.Reader
	// finish ends the child if it still runs and returns why it failed by itself.
	finish() error
}

type child struct {
	cmd    *exec.Cmd
	out    *os.File
	cancel context.CancelFunc
	errors tailBuffer
	eof    bool
}

// startCommand runs a program with nothing but fixed settings around it. With
// merged its errors come in the same stream, in the order it wrote them.
func startCommand(ctx context.Context, merged bool, path string, args ...string) (command, error) {
	ctx, cancel := context.WithCancel(ctx)
	r, w, err := os.Pipe()
	if err != nil {
		cancel()
		return nil, err
	}
	defer w.Close()
	c := &child{cmd: exec.CommandContext(ctx, path, args...), out: r, cancel: cancel}
	c.cmd.Dir = "/"
	c.cmd.Env = []string{"PATH=/usr/sbin:/usr/bin:/sbin:/bin", "LC_ALL=C", "HOME=/nonexistent"}
	c.cmd.Stdout, c.cmd.Stderr = w, &c.errors
	if merged {
		c.cmd.Stderr = w
	}
	c.cmd.WaitDelay = time.Second
	confine(c.cmd)
	if err := selinux.Start(c.cmd); err != nil {
		cancel()
		_ = r.Close()
		return nil, fmt.Errorf("start %s: %w", filepath.Base(path), err)
	}
	// Reading must end with the time that is left, also when a grandchild keeps
	// the pipe open.
	context.AfterFunc(ctx, func() { _ = r.SetReadDeadline(time.Now()) })
	return c, nil
}

func (c *child) Read(p []byte) (int, error) {
	n, err := c.out.Read(p)
	c.eof = c.eof || errors.Is(err, io.EOF)
	return n, err
}

func (c *child) finish() error {
	if !c.eof {
		c.cancel()
	}
	err := c.cmd.Wait()
	c.cancel()
	_ = c.out.Close()
	if err == nil || !c.eof {
		return nil
	}
	return fmt.Errorf("%s: %w %s", filepath.Base(c.cmd.Path), err, c.errors.line())
}

// tailBuffer keeps the end of what a child wrote to its standard error.
type tailBuffer struct{ data []byte }

func (b *tailBuffer) Write(p []byte) (int, error) {
	const keep = 4 << 10
	b.data = append(b.data, p...)
	if len(b.data) > keep {
		b.data = append([]byte(nil), b.data[len(b.data)-keep:]...)
	}
	return len(p), nil
}

// line returns the last line, fit for the journal.
func (b *tailBuffer) line() string {
	text := string(bytes.TrimSpace(b.data))
	text, _ = cutText(hideSecrets(clean(text[strings.LastIndexByte(text, '\n')+1:])), 300)
	return text
}
