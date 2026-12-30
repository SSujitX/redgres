package backupops

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/SSujitX/redgres/internal/backup"
	"github.com/SSujitX/redgres/internal/backupwork"
	"github.com/SSujitX/redgres/internal/securefile"
)

const sqliteTimeout = 30 * time.Minute

// sqliteSource runs `redgres backup -staging-root` as the application user:
// SQLite opens journal files by path in a directory that user controls, so root
// must not open the database itself.
type sqliteSource struct {
	as         *account
	executable string
	database   string
}

func (s *sqliteSource) part() string { return backup.PartRecords }

func (s *sqliteSource) prepare(context.Context) (space, error) {
	info, err := os.Lstat(s.database)
	if err != nil || !info.Mode().IsRegular() {
		return space{}, failuref(backup.FailureSQLiteBackup, "the Redgres state database is not a regular file")
	}
	size := info.Size()
	if wal, err := os.Lstat(s.database + "-wal"); err == nil {
		size += wal.Size()
	}
	return space{set: 2 * size}, nil
}

func (s *sqliteSource) capture(ctx context.Context, set *backupSet, scratch string) error {
	set.progress.at(backupwork.StepRecords, 0, 0)
	ctx, cancel := context.WithTimeout(ctx, sqliteTimeout)
	defer cancel()
	staging := filepath.Join(scratch, "sqlite")
	err := os.Mkdir(staging, 0o700)
	if err == nil {
		err = os.Chown(staging, s.as.uid, s.as.gid)
	}
	if err != nil {
		return failure(backup.FailureStorage, err)
	}
	// The command captures online, checks integrity and verifies a restore.
	var out bytes.Buffer
	if err := (tool{as: s.as, path: s.executable, stdout: &out,
		args: []string{"backup", "-sqlite-path", s.database, "-staging-root", staging, "-keep", "1"}}).run(ctx); err != nil {
		return failuref(backup.FailureSQLiteBackup, "capture and verify the Redgres state database: %w", err)
	}
	artifact, err := set.add(ctx, backup.ArtifactKindRedgresSQLite, "state", "redgres.sqlite", func(ctx context.Context, file *os.File) error {
		return copySnapshot(ctx, staging, file)
	})
	if err != nil {
		return failuref(backup.FailureSQLiteBackup, "copy the Redgres state snapshot: %w", err)
	}
	if !bytes.Contains(out.Bytes(), []byte("snapshot sha256: "+artifact.SHA256+"\n")) {
		return failuref(backup.FailureSQLiteBackup, "the copied Redgres state snapshot differs from the verified one")
	}
	return nil
}

func copySnapshot(ctx context.Context, staging string, to *os.File) error {
	root, err := securefile.OpenDir(staging)
	if err != nil {
		return err
	}
	defer root.Close()
	matches, err := fs.Glob(root.FS(), "redgres-sqlite-*/redgres-sqlite-snapshot.db")
	if err != nil || len(matches) != 1 {
		return errors.New("snapshot was not produced")
	}
	from, err := root.OpenFile(matches[0], os.O_RDONLY|openNoFollow, 0)
	if err != nil {
		return err
	}
	defer from.Close()
	if info, err := from.Stat(); err != nil || !info.Mode().IsRegular() {
		return errors.New("snapshot is not a regular file")
	}
	if _, err := io.Copy(to, contextReader{ctx, from}); err != nil {
		return fmt.Errorf("copy: %w", err)
	}
	return nil
}

// restoreTest has nothing left to do: the captured bytes were restored into a
// fresh database before the copy, and the copy has the same checksum.
func (s *sqliteSource) restoreTest(context.Context, *backupSet, string, guard) error { return nil }
