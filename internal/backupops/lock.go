package backupops

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/SSujitX/redgres/internal/backupwork"
)

const lockPoll = 500 * time.Millisecond

// busyError says that another job holds the lock. Its holder is the name of a
// command of redgres and its process, or empty when it left none.
type busyError struct{ holder string }

func (e *busyError) Error() string {
	if e.holder == "" {
		return "another job for backups is running"
	}
	return "another job for backups is running: " + e.holder
}

// by reports whether the lock is held by this command of redgres.
func (e *busyError) by(command string) bool { return strings.HasPrefix(e.holder, command+" (") }

// lockJobs takes the lock that lets only one job make, restore or remove backups
// (ADR-025, point 25). dir is backupwork.PrivateDir, or another folder in tests.
// It is made when it is missing, together with the one above it. While somebody
// else holds the lock it waits, at most for wait, and then returns a *busyError.
// The lock ends with the process, also when that is killed.
func lockJobs(ctx context.Context, dir string, wait time.Duration) (release func(), err error) {
	return lockAs(ctx, dir, command(), wait)
}

func lockAs(ctx context.Context, dir, who string, wait time.Duration) (release func(), err error) {
	if err := ensurePrivateDir(dir); err != nil {
		return nil, fmt.Errorf("folder of the lock: %w", err)
	}
	path := filepath.Join(dir, filepath.Base(backupwork.LockFile))
	file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR|openNoFollow, 0o600)
	if err != nil {
		return nil, err
	}
	for deadline := time.Now().Add(wait); ; {
		err := lockFile(file)
		if err == nil {
			break
		}
		if !errors.Is(err, errLocked) {
			return nil, errors.Join(err, file.Close())
		}
		left := time.Until(deadline)
		if left <= 0 {
			return nil, errors.Join(&busyError{holderOf(file)}, file.Close())
		}
		select {
		case <-ctx.Done():
			return nil, errors.Join(ctx.Err(), file.Close())
		case <-time.After(min(left, lockPoll)):
		}
	}
	removeTemps(filepath.Dir(dir))
	removeTemps(dir)
	// Who holds it is only for messages. A disk that is full must not stop the
	// restore that makes room.
	if file.Truncate(0) == nil {
		_, _ = file.WriteAt(fmt.Appendf(nil, "%s (process %d)\n", who, os.Getpid()), 0)
	}
	return func() {
		_ = file.Truncate(0)
		_ = file.Close()
	}, nil
}

var plainWord = regexp.MustCompile(`^[a-z][a-z-]{0,19}$`)

// command is what follows the name of the program: restore, or backup run. It ends
// before the first option or path.
func command() string {
	words := []string{"redgres"}
	for i := 1; i < len(os.Args) && i < 3 && plainWord.MatchString(os.Args[i]); i++ {
		words = append(words, os.Args[i])
	}
	return strings.Join(words[min(1, len(words)-1):], " ")
}

func holderOf(file *os.File) string {
	raw, err := io.ReadAll(io.NewSectionReader(file, 0, 100))
	if err != nil {
		return ""
	}
	return strings.ToValidUTF8(strings.TrimSpace(string(raw)), "")
}

// ensurePrivateDir makes a folder that only root can open, below one that everybody
// may read. The umask of a unit would make both narrower.
func ensurePrivateDir(dir string) error {
	for _, folder := range []struct {
		path string
		mode fs.FileMode
	}{{filepath.Dir(dir), 0o755}, {dir, 0o700}} {
		err := os.Mkdir(folder.path, folder.mode)
		if err == nil {
			err = os.Chmod(folder.path, folder.mode)
		}
		if err != nil && !errors.Is(err, fs.ErrExist) {
			return err
		}
		if err := ownFolder(folder.path); err != nil {
			return err
		}
	}
	return nil
}

// ownFolder refuses a folder in which somebody else could change what a root job
// goes by.
func ownFolder(path string) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !info.IsDir() || ownerOf(info) != os.Geteuid() || filepath.Separator == '/' && info.Mode().Perm()&0o022 != 0 {
		return fmt.Errorf("%s must be a folder that only root can write", path)
	}
	return nil
}
