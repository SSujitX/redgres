package backupops

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"time"

	"github.com/SSujitX/redgres/internal/backupwork"
)

const (
	maxRecord = 8 << 20
	// tempLife is much longer than it takes to write a record.
	tempLife = time.Hour
)

var tempName = regexp.MustCompile("^" + regexp.QuoteMeta(tempPrefix) + "[0-9a-f]{32}$")

// removeTemps deletes what writeRecord left in a folder when it was killed. Some
// records are written without the lock, so whoever holds it leaves the young ones
// alone. One that cannot be deleted does no harm.
func removeTemps(dir string) {
	entries, _ := os.ReadDir(dir)
	for _, entry := range entries {
		if !tempName.MatchString(entry.Name()) {
			continue
		}
		if info, err := entry.Info(); err == nil && info.Mode().IsRegular() && time.Since(info.ModTime()) > tempLife {
			_ = os.Remove(filepath.Join(dir, entry.Name()))
		}
	}
}

// writeRecord replaces a file that everybody may read and only root writes, such as
// backupwork.BackupRunFile. Its folder is made as for the lock.
func writeRecord(path string, value any) error {
	dir, err := os.OpenRoot(filepath.Dir(path))
	if err != nil {
		return err
	}
	defer dir.Close()
	return writeJSON(dir, filepath.Base(path), value, 0o644, nil, small(dir))
}

// small refuses a record that readRecord would refuse, before it takes the place of the
// last one.
func small(dir *os.Root) func(temp string) error {
	return func(temp string) error {
		info, err := dir.Lstat(temp)
		if err == nil && info.Size() > backupwork.MaxRecord {
			err = fmt.Errorf("a record of %d bytes is too large", info.Size())
		}
		return err
	}
}

// readRecord reads a file that writeRecord wrote. The error is fs.ErrNotExist when
// there is none.
func readRecord(path string, value any) error {
	file, err := os.OpenFile(path, os.O_RDONLY|openNoFollow, 0)
	if err != nil {
		return err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || ownerOf(info) != os.Geteuid() || filepath.Separator == '/' && info.Mode().Perm()&0o022 != 0 {
		return errors.New(filepath.Base(path) + " must be a regular file that only root can write")
	}
	raw, err := io.ReadAll(io.LimitReader(file, backupwork.MaxRecord+1))
	if err != nil {
		return err
	}
	if len(raw) > backupwork.MaxRecord {
		return errors.New(filepath.Base(path) + " is too large")
	}
	return json.Unmarshal(raw, value)
}
