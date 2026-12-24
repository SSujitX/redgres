// Package retention says how much of the logs and records of a server is kept.
// The console stores the choice of the owner. The one for the logs also goes
// into a small file, because the job that shortens them runs as root and does
// not open the state database.
package retention

import (
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
)

const (
	DefaultLogMB     = 1024
	DefaultAuditDays = 365

	// LogLimitFile stands in the state directory.
	LogLimitFile = "log-limit"
)

var (
	// LogChoicesMB start high enough that a lower choice alone leaves the recent
	// past. The job that uses them keeps what the web process writes from pushing
	// out the rest (internal/logtidy).
	LogChoicesMB     = []int{256, 512, 1024, 2048, 5120}
	AuditChoicesDays = []int{30, 90, 180, 365}
)

// WriteLogLimit puts the limit where the root job finds it.
func WriteLogLimit(dir string, mb int) error {
	f, err := os.CreateTemp(dir, "."+LogLimitFile+"-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(f.Name()) }()
	_, err = f.WriteString(strconv.Itoa(mb) + "\n")
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), filepath.Join(dir, LogLimitFile))
}

// ReadLogLimit returns the limit in MB. The web process owns the directory, so
// only a number from the list counts; everything else means the default.
func ReadLogLimit(dir string) int {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return DefaultLogMB
	}
	defer root.Close()
	// Without waiting: the file could be a pipe that nobody writes to.
	f, err := root.OpenFile(LogLimitFile, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return DefaultLogMB
	}
	defer f.Close()
	if info, err := f.Stat(); err != nil || !info.Mode().IsRegular() {
		return DefaultLogMB
	}
	text, err := io.ReadAll(io.LimitReader(f, 16))
	if err != nil {
		return DefaultLogMB
	}
	mb, err := strconv.Atoi(strings.TrimSpace(string(text)))
	if err != nil || !slices.Contains(LogChoicesMB, mb) {
		return DefaultLogMB
	}
	return mb
}
