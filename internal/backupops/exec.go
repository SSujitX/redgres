package backupops

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"path/filepath"
	"strconv"
	"syscall"
	"time"

	"github.com/SSujitX/redgres/internal/selinux"
)

// killDelay is how long a cancelled tool may take to clean up after SIGTERM.
const killDelay = 15 * time.Second

// account is the OS identity a tool runs as or a file is handed to.
type account struct{ uid, gid int }

type tool struct {
	as     *account
	box    *sandbox
	path   string
	args   []string
	env    []string
	stdin  io.Reader
	stdout io.Writer
	// clean marks a tool that never sees data, so its stderr is safe to show.
	clean bool
	// both gives stdout what the tool says on stderr as well.
	both bool
}

// sandbox runs a tool as an account that owns nothing on this host, without
// network and with a root filesystem holding only programs and work, seen there
// as sandboxWork. Restoring a dump runs code that project roles stored in it.
type sandbox struct {
	as         *account
	executable string
	work       string
}

const sandboxWork = "/work"

// command builds a tool process with a fixed environment, so nothing from the
// service environment file reaches it.
func (t tool) command(ctx context.Context) *exec.Cmd {
	path, args := t.path, t.args
	if t.box != nil {
		path, args = t.box.executable, append([]string{"backup", "sandbox",
			strconv.Itoa(t.box.as.uid), strconv.Itoa(t.box.as.gid), t.box.work, t.path}, t.args...)
	}
	cmd := exec.CommandContext(ctx, path, args...)
	cmd.Dir = "/"
	cmd.Env = append([]string{"PATH=/usr/sbin:/usr/bin:/sbin:/bin", "LC_ALL=C.UTF-8", "HOME=/nonexistent"}, t.env...)
	cmd.Stdin, cmd.Stdout = t.stdin, t.stdout
	if t.box != nil {
		isolate(cmd)
	} else {
		confine(cmd, t.as)
	}
	return cmd
}

// run reports only the tool name and exit status: stderr can quote role
// password hashes and row data, so it is inspected here and never returned.
func (t tool) run(ctx context.Context) error {
	var stderr tailBuffer
	cmd := t.command(ctx)
	cmd.Stderr = &stderr
	if t.both {
		cmd.Stderr = cmd.Stdout
	}
	err := selinux.Start(cmd)
	if err == nil {
		err = cmd.Wait()
	}
	return t.result(ctx, cmd, err, &stderr)
}

func (t tool) result(ctx context.Context, cmd *exec.Cmd, err error, stderr *tailBuffer) error {
	if ctx.Err() != nil {
		killGroup(cmd)
		return ctx.Err()
	}
	if err == nil {
		return nil
	}
	name := filepath.Base(t.path)
	if bytes.Contains(bytes.ToLower(stderr.data), []byte("no space left on device")) { // Docker writes it small
		return fmt.Errorf("%s: %w", name, syscall.ENOSPC)
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		if t.clean { // quoted, so that nothing in it can send control codes to a terminal
			return fmt.Errorf("%s failed with exit status %d: %q", name, exit.ExitCode(), bytes.TrimSpace(stderr.data))
		}
		return fmt.Errorf("%s failed with exit status %d", name, exit.ExitCode())
	}
	return fmt.Errorf("%s could not run: %w", name, err)
}

// tailBuffer keeps the last part of a tool's stderr.
type tailBuffer struct{ data []byte }

func (b *tailBuffer) Write(p []byte) (int, error) {
	const keep = 16 * 1024
	b.data = append(b.data, p...)
	if len(b.data) > keep {
		b.data = append([]byte(nil), b.data[len(b.data)-keep:]...)
	}
	return len(p), nil
}
