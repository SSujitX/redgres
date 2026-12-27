package carejob

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/SSujitX/redgres/internal/accessjob"
	"github.com/SSujitX/redgres/internal/securefile"
)

const (
	postgresAccount = "postgres"
	// maxSetting is far more than the one line that the job writes into its file.
	maxSetting = 64 << 10
)

var _ postgresHost = Host{}

// AsPostgres gives up the rights of root for the program: PostgreSQL lets the
// account postgres in over its socket, and psql needs nothing more.
func (Host) AsPostgres(ctx context.Context, input, program string, args ...string) (string, string, int, error) {
	account, err := user.Lookup(postgresAccount)
	if err != nil {
		return "", "", -1, err
	}
	uid, err1 := strconv.ParseUint(account.Uid, 10, 32)
	gid, err2 := strconv.ParseUint(account.Gid, 10, 32)
	if err := errors.Join(err1, err2); err != nil {
		return "", "", -1, err
	}
	cmd := exec.CommandContext(ctx, program, args...)
	cmd.Dir = "/"
	cmd.Env = []string{"PATH=/usr/sbin:/usr/bin:/sbin:/bin", "LC_ALL=C.UTF-8", "HOME=/nonexistent"}
	cmd.Stdin = strings.NewReader(input)
	// Its own session, as in the job for access from other computers: a program of
	// another account cannot type into the terminal of root.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Credential: &syscall.Credential{Uid: uint32(uid), Gid: uint32(gid)}}
	// Interrupted, psql asks PostgreSQL to stop the statement and ends, and PostgreSQL
	// takes back what was begun. Killed at once, it would leave PostgreSQL at work on a
	// statement that nobody waits for.
	cmd.Cancel = func() error { return cmd.Process.Signal(syscall.SIGINT) }
	cmd.WaitDelay = 10 * time.Second
	printed, complained := &said{}, &said{}
	cmd.Stdout, cmd.Stderr = printed, complained
	err = cmd.Run()
	var exit *exec.ExitError
	switch {
	case err == nil:
		return printed.String(), complained.String(), 0, nil
	case errors.As(err, &exit) && exit.Exited():
		return printed.String(), complained.String(), exit.ExitCode(), nil
	}
	return printed.String(), complained.String(), -1, err
}

// ReadSetting works inside the opened folder, as WriteSetting does: it belongs to
// postgres, which could put a link or a pipe in the place of the file.
func (Host) ReadSetting(path string) ([]byte, error) {
	dir, err := securefile.OpenDir(filepath.Dir(path))
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	name := filepath.Base(path)
	before, err := dir.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !before.Mode().IsRegular() {
		return nil, fmt.Errorf("%s: %w", path, securefile.ErrNotRegular)
	}
	file, err := dir.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	// Between the look and the opening it can have become something else.
	if opened, err := file.Stat(); err != nil || !opened.Mode().IsRegular() || !os.SameFile(before, opened) {
		return nil, errors.Join(err, fmt.Errorf("%s: %w", path, securefile.ErrNotRegular))
	}
	return readAll(file, maxSetting)
}

// WriteSetting is the writer of the job for access from other computers, which
// writes into the same folder: inside the opened folder, into a file whose name
// begins with a dot, which PostgreSQL does not read, and then over the old one.
func (Host) WriteSetting(path string, body []byte, like string) error {
	return accessjob.Host{}.Write(path, body, like)
}

func (Host) RemoveSetting(path string) error { return accessjob.Host{}.Remove(path) }

func (h Host) Restart(ctx context.Context, unit string) (string, error) {
	text := &said{}
	// Taking a change back can be the second start within seconds, after one that
	// failed; systemd would refuse it.
	_ = h.Run(ctx, text, aptEnv, systemctl, "reset-failed", unit)
	err := h.Run(ctx, text, aptEnv, systemctl, "restart", unit)
	return text.String(), err
}
