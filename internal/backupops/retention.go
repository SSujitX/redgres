package backupops

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"time"
)

// snapshotOperationName matches exactly the producer namespace used by
// database.CaptureSQLiteSnapshot: "redgres-sqlite-" followed by 48 lowercase
// hex characters (24 random bytes hex-encoded).
var snapshotOperationName = regexp.MustCompile(`^redgres-sqlite-[0-9a-f]{48}$`)

// ApplyRetention prunes producer-owned snapshot operation directories under
// stagingRoot, keeping the keep most recent and never deleting the most
// recent directory. protectName is a producer operation directory name that is
// additionally never removed (the caller passes the just-captured snapshot so
// clock skew or a future-mtime sibling cannot prune it in the same run); an
// empty protectName disables that protection. It returns the relative names it
// removed (for operator logging) and an error.
//
// The staging root is validated, pinned with os.OpenRoot, and re-verified by
// identity before every destructive step, so a root path swapped for a symlink
// after pinning can never redirect a removal outside the root. Removal is
// performed only through the pinned handle (never a lexically re-resolved
// path), and only real directories exactly matching the producer namespace are
// ever touched.
func ApplyRetention(ctx context.Context, stagingRoot string, keep int, protectName string) (removed []string, err error) {
	if stagingRoot == "" || !filepath.IsAbs(stagingRoot) {
		return nil, errors.New("apply retention: staging root must be an absolute path")
	}
	if keep < 1 {
		return nil, errors.New("apply retention: keep must be at least 1")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	root, identity, err := openRetentionRoot(stagingRoot)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	dir, err := root.Open(".")
	if err != nil {
		return nil, fmt.Errorf("apply retention: open staging root: %w", err)
	}
	entries, readErr := dir.ReadDir(-1)
	closeErr := dir.Close()
	if readErr != nil || closeErr != nil {
		return nil, fmt.Errorf("apply retention: read staging root: %w", errors.Join(readErr, closeErr))
	}

	modified := map[string]time.Time{}
	var names []string
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		name := entry.Name()
		if !snapshotOperationName.MatchString(name) {
			continue
		}
		info, err := root.Lstat(name)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("apply retention: inspect %q: %w", name, err)
		}
		if info.IsDir() { // never a link
			modified[name] = info.ModTime()
			names = append(names, name)
		}
	}
	if len(names) <= keep {
		return nil, nil
	}
	slices.SortFunc(names, func(a, b string) int { // newest first
		return cmp.Or(modified[b].Compare(modified[a]), strings.Compare(a, b))
	})
	old := slices.DeleteFunc(names[keep:], func(name string) bool { return name == protectName })
	verify := func() error { return verifyRetentionRootIdentity(stagingRoot, identity, root) }
	return removeDirs(ctx, root, verify, old)
}

// removeDirs removes real directories below a pinned one. verify, when set, runs before
// every removal. One that is gone already is not a failure: somebody else deleted it.
func removeDirs(ctx context.Context, root *os.Root, verify func() error, names []string) (removed []string, err error) {
	for _, name := range names {
		if err := ctx.Err(); err != nil {
			return removed, err
		}
		if verify != nil {
			if err := verify(); err != nil {
				return removed, err
			}
		}
		info, err := root.Lstat(name)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return removed, fmt.Errorf("apply retention: inspect %q: %w", name, err)
		}
		if !info.IsDir() { // also a link in its place
			return removed, fmt.Errorf("apply retention: %q is not a real directory", name)
		}
		if err := root.RemoveAll(name); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return removed, fmt.Errorf("apply retention: remove %q: %w", name, err)
		}
		removed = append(removed, name)
	}
	return removed, nil
}

// openRetentionRoot validates and pins the staging root, returning the pinned
// handle and its Lstat identity captured before pinning.
func openRetentionRoot(path string) (*os.Root, fs.FileInfo, error) {
	if err := verifyRetentionRootPath(path); err != nil {
		return nil, nil, err
	}
	identity, err := os.Lstat(path)
	if err != nil {
		return nil, nil, fmt.Errorf("apply retention: staging root: %w", err)
	}
	if identity.Mode()&os.ModeSymlink != 0 || !identity.IsDir() {
		return nil, nil, errors.New("apply retention: staging root must be a real directory")
	}
	root, err := os.OpenRoot(path)
	if err != nil {
		return nil, nil, fmt.Errorf("apply retention: open staging root: %w", err)
	}
	return root, identity, nil
}

// verifyRetentionRootPath requires the staging root and every ancestor to be a
// real directory (no symlinks), and on non-Windows requires the root itself to
// grant no group/other permissions (mirroring the producer's root policy).
func verifyRetentionRootPath(path string) error {
	for current := filepath.Clean(path); ; current = filepath.Dir(current) {
		info, err := os.Lstat(current)
		if err != nil {
			return fmt.Errorf("apply retention: staging root ancestry: %w", err)
		}
		if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
			return errors.New("apply retention: staging root ancestry must contain only real directories")
		}
		if current == filepath.Clean(path) && runtime.GOOS != "windows" && info.Mode().Perm()&0o077 != 0 {
			return errors.New("apply retention: staging root must not grant group or other permissions")
		}
		parent := filepath.Dir(current)
		if parent == current {
			return nil
		}
	}
}

// verifyRetentionRootIdentity re-checks that the lexical root path still
// resolves to the same directory that was pinned, using both the path Lstat
// and the pinned handle, before a destructive step.
func verifyRetentionRootIdentity(path string, identity fs.FileInfo, root *os.Root) error {
	current, err := os.Lstat(path)
	if err != nil {
		return fmt.Errorf("apply retention: staging root changed: %w", err)
	}
	opened, err := root.Stat(".")
	if err != nil {
		return fmt.Errorf("apply retention: staging root changed: %w", err)
	}
	if current.Mode()&os.ModeSymlink != 0 || !current.IsDir() || !opened.IsDir() ||
		!os.SameFile(identity, current) || !os.SameFile(identity, opened) {
		return errors.New("apply retention: staging root changed during retention")
	}
	return nil
}
