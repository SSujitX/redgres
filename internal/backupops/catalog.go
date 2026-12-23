package backupops

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"time"

	"github.com/SSujitX/redgres/internal/backup"
	"github.com/SSujitX/redgres/internal/securefile"
)

const (
	setsName      = "sets"
	partialPrefix = ".partial-"
	manifestName  = "manifest.json"
	currentName   = "current.json"
	lockName      = "run.lock"
)

var (
	setName     = regexp.MustCompile(`^[0-9a-f]{32}$`)
	partialName = regexp.MustCompile(`^\.partial-[0-9a-f]{32}$`)

	ErrAlreadyRunning = errors.New("another backup run is in progress")
)

// catalog is the backup jail. The application user owns it and its parent, so
// every access goes through pinned directory handles and new files are created
// exclusively; nothing here follows a path the application user can swap.
type catalog struct {
	dir   string
	root  *os.Root
	sets  *os.Root
	owner *account
	lock  *os.File
}

func openCatalog(dir string, owner *account) (_ *catalog, err error) {
	dir = filepath.Clean(dir)
	if !filepath.IsAbs(dir) {
		return nil, errors.New("backup catalog must be an absolute path")
	}
	parent, err := securefile.OpenDir(filepath.Dir(dir))
	if err != nil {
		return nil, errors.New("backup catalog parent is not a trusted directory")
	}
	defer parent.Close()
	c := &catalog{dir: dir, owner: owner}
	defer func() {
		if err != nil {
			c.close()
		}
	}()
	if c.root, err = ensureDir(parent, filepath.Base(dir), owner); err != nil {
		return nil, fmt.Errorf("backup catalog: %w", err)
	}
	if c.lock, err = c.root.OpenFile(lockName, os.O_CREATE|os.O_RDWR|openNoFollow, 0o600); err != nil {
		return nil, fmt.Errorf("backup lock: %w", err)
	}
	if err := lockFile(c.lock); err != nil {
		if errors.Is(err, errLocked) {
			return nil, ErrAlreadyRunning
		}
		return nil, fmt.Errorf("backup lock: %w", err)
	}
	if c.sets, err = ensureDir(c.root, setsName, owner); err != nil {
		return nil, fmt.Errorf("backup sets directory: %w", err)
	}
	return c, nil
}

func (c *catalog) close() {
	_ = c.lock.Close()
	for _, dir := range []*os.Root{c.sets, c.root} {
		if dir != nil {
			_ = dir.Close()
		}
	}
}

// ensureDir pins name below parent, creating it privately for owner. An
// existing directory is never repaired: a chown or chmod here could be aimed at
// some other directory the application user renamed into place.
func ensureDir(parent *os.Root, name string, owner *account) (*os.Root, error) {
	mkErr := parent.Mkdir(name, 0o700)
	if mkErr != nil && !errors.Is(mkErr, fs.ErrExist) {
		return nil, mkErr
	}
	dir, err := securefile.OpenDirIn(parent, name)
	if err != nil {
		return nil, err
	}
	if owner == nil {
		return dir, nil
	}
	info, err := dir.Stat(".")
	if err == nil && mkErr == nil && ownerOf(info) == os.Geteuid() && info.Mode().Perm() == 0o700 {
		if err = chownIn(dir, ".", owner); err == nil {
			return dir, nil
		}
	}
	if err == nil && (ownerOf(info) != owner.uid || info.Mode().Perm() != 0o700) {
		err = errors.New("must be owned by the application user with mode 0700")
	}
	if err != nil {
		_ = dir.Close()
		return nil, err
	}
	return dir, nil
}

func chownIn(root *os.Root, name string, owner *account) error {
	if owner == nil {
		return nil
	}
	file, err := root.OpenFile(name, os.O_RDONLY|openNoFollow, 0)
	if err != nil {
		return err
	}
	defer file.Close()
	return file.Chown(owner.uid, owner.gid)
}

func syncDir(root *os.Root) error {
	dir, err := root.Open(".")
	if err != nil {
		return err
	}
	defer dir.Close()
	if err := dir.Sync(); err != nil && !ignoreDirSync(err) {
		return err
	}
	return nil
}

// Windows cannot sync a directory handle; production is Linux.
func ignoreDirSync(err error) bool {
	return filepath.Separator == '\\' && errors.Is(err, fs.ErrPermission)
}

func randomID() string {
	var raw [16]byte
	_, _ = rand.Read(raw[:])
	return hex.EncodeToString(raw[:])
}

// writeJSON atomically replaces name in root. check, when set, sees the
// complete temporary file before it takes effect.
func writeJSON(root *os.Root, name string, value any, owner *account, check func(temp string) error) (err error) {
	raw, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	temp := ".tmp-" + randomID()
	file, err := root.OpenFile(temp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = root.Remove(temp)
		}
	}()
	_, err = file.Write(append(raw, '\n'))
	if err == nil && owner != nil {
		err = file.Chown(owner.uid, owner.gid)
	}
	if err == nil {
		err = file.Sync()
	}
	if err = errors.Join(err, file.Close()); err != nil {
		return err
	}
	if check != nil {
		if err = check(temp); err != nil {
			return err
		}
	}
	if err = root.Rename(temp, name); err != nil {
		return err
	}
	return syncDir(root)
}

// removeLeftovers deletes what a run cut off by a crash left behind.
func (c *catalog) removeLeftovers() error {
	entries, err := fs.ReadDir(c.sets.FS(), ".")
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if partialName.MatchString(entry.Name()) && entry.IsDir() {
			if err := c.sets.RemoveAll(entry.Name()); err != nil {
				return err
			}
		}
	}
	return nil
}

func (c *catalog) saveStatus(status backup.Status) error {
	return writeJSON(c.root, backup.StatusName, status, c.owner, nil)
}

// publish makes set the manifest the DROP gate reads.
func (c *catalog) publish(s *backupSet) error {
	manifest := s.manifest
	manifest.Artifacts = make([]backup.Artifact, len(s.manifest.Artifacts))
	for i, artifact := range s.manifest.Artifacts {
		artifact.Path = setsName + "/" + s.id + "/" + artifact.Path
		manifest.Artifacts[i] = artifact
	}
	return writeJSON(c.root, currentName, manifest, c.owner, func(temp string) error {
		_, err := backup.ParseManifest(c.dir, temp)
		return err
	})
}

// backupSet is one set directory, pinned from creation. It stays private to the
// running user until handOver, so its contents cannot change under the checks.
type backupSet struct {
	id       string
	catalog  *catalog
	root     *os.Root
	placed   bool
	shared   []string        // artifacts the application user may read
	missing  []string        // databases that could not be read
	manifest backup.Manifest // artifact paths are relative to the set
}

func (c *catalog) newSet() (*backupSet, error) {
	id := randomID()
	if err := c.sets.Mkdir(partialPrefix+id, 0o700); err != nil {
		return nil, err
	}
	root, err := securefile.OpenDirIn(c.sets, partialPrefix+id)
	if err != nil {
		return nil, err
	}
	return &backupSet{id: id, catalog: c, root: root, manifest: backup.Manifest{
		SchemaVersion: backup.SchemaVersion, BackupSetID: id,
	}}, nil
}

func (s *backupSet) path() string { return filepath.Join(s.catalog.dir, setsName, s.id) }

// close removes the directory unless it was placed as a complete set.
func (s *backupSet) close() error {
	err := s.root.Close()
	if !s.placed {
		err = errors.Join(err, s.catalog.sets.RemoveAll(partialPrefix+s.id))
	}
	return err
}

// add creates one artifact, lets write fill it, then syncs and checksums the
// same open file.
func (s *backupSet) add(ctx context.Context, kind, name, fileName string, write func(*os.File) error) (backup.Artifact, error) {
	file, err := s.root.OpenFile(fileName, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0o600)
	if err != nil {
		return backup.Artifact{}, failure(backup.FailureStorage, err)
	}
	defer file.Close()
	if err := write(file); err != nil {
		return backup.Artifact{}, err
	}
	if err := file.Sync(); err != nil {
		return backup.Artifact{}, failure(backup.FailureStorage, err)
	}
	size, sum, err := hashFile(ctx, file)
	if err != nil {
		return backup.Artifact{}, failure(backup.FailureStorage, err)
	}
	artifact := backup.Artifact{Kind: kind, Name: name, SHA256: sum, SizeBytes: size, Path: fileName}
	s.manifest.Artifacts = append(s.manifest.Artifacts, artifact)
	return artifact, nil
}

// open returns an artifact for reading after checking it still matches its
// recorded checksum.
func (s *backupSet) open(ctx context.Context, artifact backup.Artifact) (*os.File, error) {
	file, err := s.root.Open(artifact.Path)
	if err != nil {
		return nil, err
	}
	size, sum, err := hashFile(ctx, file)
	if err == nil && (size != artifact.SizeBytes || sum != artifact.SHA256) {
		err = errors.New("artifact does not match its checksum")
	}
	if err == nil {
		_, err = file.Seek(0, io.SeekStart)
	}
	if err != nil {
		_ = file.Close()
		return nil, err
	}
	return file, nil
}

func (s *backupSet) artifacts(kind string) []backup.Artifact {
	var out []backup.Artifact
	for _, artifact := range s.manifest.Artifacts {
		if artifact.Kind == kind {
			out = append(out, artifact)
		}
	}
	return out
}

func (s *backupSet) sizeBytes() (total int64) {
	for _, artifact := range s.manifest.Artifacts {
		total += artifact.SizeBytes
	}
	return total
}

func (s *backupSet) writeManifest() error {
	return writeJSON(s.root, manifestName, s.manifest, nil, nil)
}

// place renames the complete directory to its final name.
func (s *backupSet) place() error {
	if err := s.catalog.sets.Rename(partialPrefix+s.id, s.id); err != nil {
		return err
	}
	s.placed = true
	return syncDir(s.catalog.sets)
}

// handOver gives the application user the manifest and the dumps whose checksum
// it verifies before a DROP. Password hashes and everything else stay with root.
func (s *backupSet) handOver() error {
	for _, name := range append([]string{manifestName, "."}, s.shared...) {
		if err := chownIn(s.root, name, s.catalog.owner); err != nil {
			return err
		}
	}
	return nil
}

// inPlace reports whether the set's path still leads to the pinned directory.
func (s *backupSet) inPlace() bool {
	pinned, err := s.root.Stat(".")
	if err != nil {
		return false
	}
	current, err := os.Lstat(s.path())
	return err == nil && os.SameFile(pinned, current)
}

func hashFile(ctx context.Context, file *os.File) (int64, string, error) {
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return 0, "", err
	}
	hash := sha256.New()
	size, err := io.Copy(hash, contextReader{ctx, file})
	return size, hex.EncodeToString(hash.Sum(nil)), err
}

type contextReader struct {
	ctx context.Context
	r   io.Reader
}

func (r contextReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.r.Read(p)
}

// prune applies retention to placed sets, newest completion time first. The
// published set and the newest set with a successful restore test are kept
// whatever their age. Sets dated in the future, written while the clock was
// wrong, count as older than all others, or they would hold their place for good.
func (c *catalog) prune(ctx context.Context, keep int, protect ...string) ([]string, error) {
	protected := map[string]bool{}
	for _, name := range protect {
		protected[name] = true
	}
	if current, err := backup.LoadCurrent(c.dir); err == nil {
		protected[current.BackupSetID] = true
	}
	entries, err := fs.ReadDir(c.sets.FS(), ".")
	if err != nil {
		return nil, err
	}
	now := time.Now()
	completed := map[string]time.Time{}
	var verified string
	for _, entry := range entries {
		id := entry.Name()
		if !setName.MatchString(id) || !entry.IsDir() {
			continue
		}
		manifest, err := backup.ParseManifest(filepath.Join(c.dir, setsName, id), manifestName)
		if err != nil || manifest.BackupSetID != id {
			continue // not provably a set this command wrote
		}
		completed[id] = manifest.CompletedAt
		if manifest.CompletedAt.After(now) {
			completed[id] = manifest.CompletedAt.AddDate(-10000, 0, 0) // keeps their order
		}
		if manifest.Restore.Outcome == backup.RestoreOutcomeSucceeded && (verified == "" || completed[id].After(completed[verified])) {
			verified = id
		}
	}
	protected[verified] = true
	return pruneIn(ctx, c.sets, nil, keep, protected, func(name string, _ fs.FileInfo) (time.Time, bool) {
		at, ok := completed[name]
		return at, ok
	})
}
