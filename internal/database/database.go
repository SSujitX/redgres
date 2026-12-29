package database

import (
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"os"
	pathpkg "path"
	"path/filepath"
	"strings"

	"github.com/SSujitX/redgres/internal/securefile"
	_ "modernc.org/sqlite"
)

const productionStateDirectory = "/var/lib/redgres"

var stateSidecarSuffixes = [...]string{"-journal", "-wal", "-shm"}

func Open(path string) (*sql.DB, error) {
	if err := validatePath(path); err != nil {
		return nil, err
	}
	stateFile, err := prepareStatePath(path)
	if err != nil {
		return nil, err
	}
	// From here on this process must not open the database or the files beside it
	// again, not even to look at them. Closing any descriptor of a file takes away
	// every POSIX lock that the process has on it, those of SQLite too. The next
	// `redgres` command then believes that it is alone and deletes the write-ahead
	// log that the service still writes to.
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, fmt.Errorf("open sqlite: %w", err)
	}
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(`PRAGMA foreign_keys = ON`); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("enable foreign keys: %w", err)
	}
	if _, err := db.Exec(`PRAGMA busy_timeout = 5000`); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("set busy timeout: %w", err)
	}
	if _, err := db.Exec(`PRAGMA journal_mode = WAL`); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("Redgres cannot write its own records, most often because the disk of the server is full: enable wal: %w", err)
	}
	if err := securefile.VerifySameRegular(path, stateFile); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("verify sqlite file: %w", err)
	}
	if err := restrictStateFiles(path); err != nil {
		_ = db.Close()
		return nil, err
	}
	return db, nil
}

func validatePath(path string) error {
	if path == "" {
		return fmt.Errorf("sqlite path is required")
	}
	if strings.ContainsAny(path, "?#%") || strings.ContainsRune(path, 0) {
		return fmt.Errorf("sqlite path must not contain URI reserved characters")
	}
	return nil
}

// prepareStatePath makes the file of the database, private to this account, and says
// which file it is. It is closed again, because SQLite opens it next.
func prepareStatePath(path string) (os.FileInfo, error) {
	dir := filepath.Dir(path)
	var f *os.File
	var err error
	if isProductionStatePath(path) {
		f, err = securefile.OpenRegularUnder(filepath.FromSlash(productionStateDirectory), path, os.O_CREATE|os.O_RDWR, 0o600)
	} else {
		if dir != "." && dir != "" {
			if err := securefile.EnsureRealDir(dir, 0o700); err != nil {
				return nil, fmt.Errorf("create sqlite directory: %w", err)
			}
		}
		f, err = securefile.OpenRegular(path, os.O_CREATE|os.O_RDWR, 0o600)
	}
	if err != nil {
		return nil, fmt.Errorf("create sqlite file: %w", err)
	}
	defer f.Close()
	if dir != "." && dir != "" {
		if err := restrictStateDirectory(dir); err != nil {
			return nil, err
		}
	}
	if err := f.Chmod(0o600); err != nil && !ignorePermission(err) {
		return nil, fmt.Errorf("restrict sqlite file: %w", err)
	}
	for _, suffix := range stateSidecarSuffixes {
		if err := restrictIfExist(path + suffix); err != nil {
			return nil, err
		}
	}
	info, err := f.Stat()
	if err != nil {
		return nil, fmt.Errorf("inspect sqlite file: %w", err)
	}
	return info, nil
}

func isProductionStatePath(path string) bool {
	cleaned := pathpkg.Clean(strings.ReplaceAll(path, `\`, "/"))
	prefix := productionStateDirectory + "/"
	if !strings.HasPrefix(cleaned, prefix) {
		return false
	}
	rel := strings.TrimPrefix(cleaned, prefix)
	return rel != "" && filepath.IsLocal(filepath.FromSlash(rel))
}

func restrictStateDirectory(path string) error {
	before, err := os.Lstat(path)
	if err != nil {
		return fmt.Errorf("inspect sqlite directory: %w", err)
	}
	if !before.IsDir() || before.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("sqlite directory must be a directory")
	}
	dir, err := os.Open(path)
	if err != nil {
		return fmt.Errorf("open sqlite directory: %w", err)
	}
	defer dir.Close()
	opened, err := dir.Stat()
	if err != nil || !opened.IsDir() || !os.SameFile(before, opened) {
		return fmt.Errorf("sqlite directory changed while opening")
	}
	err = dir.Chmod(0o700)
	if errors.Is(err, fs.ErrPermission) {
		// Next to the containers it belongs to root, so that nobody can exchange
		// their folders. deploy/lib/app_install.sh looks for this text in a release.
		if opened.Mode().Perm()&0o007 != 0 {
			return errors.New("sqlite directory of root must be closed to others")
		}
		err = nil
	}
	if err != nil && !ignorePermission(err) {
		return fmt.Errorf("restrict sqlite directory: %w", err)
	}
	after, err := os.Lstat(path)
	if err != nil || !after.IsDir() || !os.SameFile(opened, after) {
		return fmt.Errorf("sqlite directory changed while restricting")
	}
	return nil
}

func restrictStateFiles(path string) error {
	if err := restrictIfExist(path); err != nil {
		return err
	}
	for _, suffix := range stateSidecarSuffixes {
		if err := restrictIfExist(path + suffix); err != nil {
			return err
		}
	}
	return nil
}

func restrictIfExist(path string) error {
	err := securefile.ChmodRegular(path, 0o600)
	if err != nil && !errors.Is(err, fs.ErrNotExist) && !ignorePermission(err) {
		return fmt.Errorf("restrict %s: %w", filepath.Base(path), err)
	}
	return nil
}

func ignorePermission(err error) bool {
	return err != nil && strings.Contains(strings.ToLower(err.Error()), "not supported")
}
