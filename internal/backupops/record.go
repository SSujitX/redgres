package backupops

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
)

const maxRecord = 8 << 20

// writeRecord replaces a file that everybody may read and only root writes, such as
// backupwork.BackupRunFile. Its folder is made as for the lock.
func writeRecord(path string, value any) error {
	dir, err := os.OpenRoot(filepath.Dir(path))
	if err != nil {
		return err
	}
	defer dir.Close()
	return writeJSON(dir, filepath.Base(path), value, nil, func(temp string) error { return dir.Chmod(temp, 0o644) })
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
	raw, err := io.ReadAll(io.LimitReader(file, maxRecord+1))
	if err != nil {
		return err
	}
	if len(raw) > maxRecord {
		return errors.New(filepath.Base(path) + " is too large")
	}
	return json.Unmarshal(raw, value)
}
