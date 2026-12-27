package backupops

import (
	"cmp"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/SSujitX/redgres/internal/backup"
	"github.com/SSujitX/redgres/internal/backupwork"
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
	if c.lock, err = openRunLock(c.root); err != nil {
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

// openRunLock opens the lock that a job of version 1.3 takes, which does not know the
// one of lockJobs. During an update or a rollback both versions can be started. A file
// of the application user in its place could be held for ever, so it goes.
func openRunLock(root *os.Root) (*os.File, error) {
	for range 2 {
		file, err := root.OpenFile(lockName, os.O_CREATE|os.O_RDWR|openNoFollow, 0o600)
		if err == nil {
			if info, err := file.Stat(); err == nil && info.Mode().IsRegular() && ownerOf(info) == os.Geteuid() {
				return file, nil
			}
			_ = file.Close()
		}
		if err := root.Remove(lockName); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return nil, err
		}
	}
	return nil, errors.New("something else is in its place")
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

// tempPrefix begins the name under which writeJSON writes. See removeTemps.
const tempPrefix = ".tmp-"

// writeJSON atomically replaces name in root. check, when set, sees the
// complete temporary file before it takes effect.
//
// The mode is set on the open file, whose umask may be narrower. root.Chmod would use
// a system call that the unit forbids on AlmaLinux 9.
func writeJSON(root *os.Root, name string, value any, mode fs.FileMode, owner *account, check func(temp string) error) error {
	raw, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	return replaceIn(root, name, append(raw, '\n'), mode, owner, check)
}

func replaceIn(root *os.Root, name string, raw []byte, mode fs.FileMode, owner *account, check func(temp string) error) (err error) {
	temp := tempPrefix + randomID()
	file, err := root.OpenFile(temp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = root.Remove(temp)
		}
	}()
	if _, err = file.Write(raw); err == nil {
		err = file.Chmod(mode)
	}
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

// finishSets hands over every set that is complete and still root's. The run that made
// it was cut off before the end of its restore test, so it counts as not tested, and
// without this nobody but root could see or delete it.
func (c *catalog) finishSets() error {
	entries, err := fs.ReadDir(c.sets.FS(), ".")
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if setName.MatchString(entry.Name()) && entry.IsDir() {
			err = errors.Join(err, c.finishSet(entry.Name()))
		}
	}
	return err
}

func (c *catalog) finishSet(id string) error {
	root, err := securefile.OpenDirIn(c.sets, id)
	if err != nil {
		return nil // deleted or exchanged meanwhile
	}
	defer root.Close()
	if rootsAlone(root) != nil {
		return nil // it was handed over
	}
	// Everything is read through the pinned folder. The path to it can lead to another
	// one by now, which would name the files that change hands.
	set := &backupSet{id: id, catalog: c, root: root, placed: true}
	raw, err := fs.ReadFile(root.FS(), manifestName)
	if err != nil || json.Unmarshal(raw, &set.manifest) != nil || set.manifest.BackupSetID != id {
		return nil // not a set that this command completed
	}
	if file, err := root.Open(backupwork.InventoryName); err == nil {
		inventory, err := backupwork.ReadInventory(file)
		_ = file.Close()
		if err == nil {
			set.shared = append(set.shared, backupwork.InventoryName)
			for _, database := range inventory.Databases {
				set.shared = append(set.shared, database.File)
			}
		}
	}
	return set.handOver()
}

// rootsAlone refuses a folder that others can write. The application user owns the one
// above it, and can put another folder in its place.
func rootsAlone(dir *os.Root) error {
	info, err := dir.Stat(".")
	if err == nil && (ownerOf(info) != os.Geteuid() || filepath.Separator == '/' && info.Mode().Perm() != 0o700) {
		err = errors.New("another folder is in place of the one for the new backup")
	}
	return err
}

func (c *catalog) saveStatus(status backup.Status) error {
	return writeJSON(c.root, backup.StatusName, status, 0o600, c.owner, nil)
}

// opensGate reports whether the backup that the DROP gate reads now can still open it
// for a database of the same cluster, and is there.
func (c *catalog) opensGate(systemIdentifier string, now time.Time) bool {
	current, err := backup.LoadCurrent(c.dir)
	if err != nil || current.Restore.Outcome != backup.RestoreOutcomeSucceeded || current.Cluster.SystemIdentifier != systemIdentifier ||
		current.CompletedAt.After(now) || now.Sub(current.CompletedAt) > backup.BackupMaxAge {
		return false
	}
	info, err := c.sets.Lstat(current.BackupSetID)
	return err == nil && info.IsDir()
}

// publish makes set the manifest the DROP gate reads.
func (c *catalog) publish(s *backupSet) error {
	manifest := s.manifest
	manifest.Artifacts = make([]backup.Artifact, len(s.manifest.Artifacts))
	for i, artifact := range s.manifest.Artifacts {
		artifact.Path = setsName + "/" + s.id + "/" + artifact.Path
		manifest.Artifacts[i] = artifact
	}
	return writeJSON(c.root, currentName, manifest, 0o600, c.owner, func(temp string) error {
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
	shared   []string // dumps and the inventory, when the application user may read them
	progress *progress
	failed   []failedDatabase
	without  []backup.Gap // parts beside the databases that are not in it
	untested []backup.Gap // what the restore test left out
	partErrs []error      // what went wrong with Redis and the records
	// inventory is what describe wrote, or nil.
	inventory *backupwork.Inventory
	manifest  backup.Manifest // artifact paths are relative to the set
}

// failedDatabase has no verified dump in the set. One database must not keep the
// others from having theirs, so it is recorded and the run goes on.
type failedDatabase struct {
	name, reason string
	err          error
}

func (s *backupSet) fail(name, reason string, err error) {
	s.failed = append(s.failed, failedDatabase{name, reason, err})
}

// reject records that the dump of a database did not restore. The dump stays in
// the set, but not as proof of a backup. The one of a project is still handed over:
// the file that the owner downloads holds every database that the inventory names.
func (s *backupSet) reject(name string, err error) {
	s.unverify(name)
	s.fail(name, backup.ReasonRestoreFailed, err)
}

func (s *backupSet) unverify(name string) {
	for i := range s.manifest.Artifacts {
		artifact := &s.manifest.Artifacts[i]
		if artifact.Kind == backup.ArtifactKindPostgresDatabase && artifact.Name == name {
			artifact.Kind = backup.ArtifactKindPostgresUnverified
		}
	}
}

// leaveUntested records that there was no room for the restore test of a database. That
// is no failure, but the manifest must not call its dump verified, for others were tested.
func (s *backupSet) leaveUntested(name string) {
	s.unverify(name)
	s.untested = append(s.untested, backup.Gap{Part: backup.PartDatabase, Name: name, Reason: backup.UntestedNoRoom})
}

// leaveAllUntested records why the restore test did not look at any database.
func (s *backupSet) leaveAllUntested(reason string) {
	s.untested = append(s.untested, backup.Gap{Part: backup.PartDatabases, Reason: reason})
}

// noneTested says why nothing proves that the databases in the set restore, or is empty.
func (s *backupSet) noneTested() string {
	for _, gap := range s.untested {
		if gap.Part == backup.PartDatabases {
			return gap.Reason
		}
	}
	return ""
}

// leaveOut records that a part beside the databases is not in the set, and takes out what
// it has of that part: everything that came after the first artifacts of others.
func (s *backupSet) leaveOut(part, reason string, others int, cause error) {
	for _, artifact := range s.manifest.Artifacts[others:] {
		_ = s.root.Remove(artifact.Path)
	}
	s.manifest.Artifacts = s.manifest.Artifacts[:others]
	s.without = append(s.without, backup.Gap{Part: part, Reason: reason})
	// Its text only: a time limit or a full disk of this part is not one of the run.
	s.partErrs = append(s.partErrs, failuref(reason, "this backup is without %s: %v", partNames[part], cause))
}

var partNames = map[string]string{backup.PartRedis: "Redis", backup.PartRecords: "the records of Redgres"}

func (s *backupSet) isWithout(part string) bool {
	return slices.ContainsFunc(s.without, func(gap backup.Gap) bool { return gap.Part == part })
}

// failedErr names every database without a verified dump and every part that is missing
// or did not pass its test, or is nil.
func (s *backupSet) failedErr() error {
	return errors.Join(append([]error{s.databasesErr()}, s.partErrs...)...)
}

func (s *backupSet) databasesErr() error {
	if len(s.failed) == 0 {
		return nil
	}
	code := backup.FailureRestoreTest
	var err error
	for _, database := range s.failed {
		if database.reason != backup.ReasonRestoreFailed {
			code = backup.FailurePostgresBackup
		}
		this := fmt.Errorf("%q: %w", database.name, database.err)
		if err != nil {
			this = fmt.Errorf("%w; %w", err, this)
		}
		err = this
	}
	return failuref(code, "no verified dump in this set of %w", err)
}

func (c *catalog) newSet() (*backupSet, error) {
	id := randomID()
	if err := c.sets.Mkdir(partialPrefix+id, 0o700); err != nil {
		return nil, err
	}
	root, err := c.openNew(id)
	if err != nil {
		return nil, err
	}
	return &backupSet{id: id, catalog: c, root: root, manifest: backup.Manifest{
		SchemaVersion: backup.SchemaVersion, BackupSetID: id,
	}}, nil
}

// openNew pins the folder that was just made. From then on it does not matter where its
// name leads.
func (c *catalog) openNew(id string) (*os.Root, error) {
	root, err := securefile.OpenDirIn(c.sets, partialPrefix+id)
	if err != nil {
		return nil, err
	}
	if err := rootsAlone(root); err != nil {
		return nil, errors.Join(err, root.Close())
	}
	return root, nil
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
func (s *backupSet) add(ctx context.Context, kind, name, fileName string, write func(*os.File) error) (_ backup.Artifact, err error) {
	file, err := s.root.OpenFile(fileName, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0o600)
	if err != nil {
		return backup.Artifact{}, failure(backup.FailureStorage, err)
	}
	defer func() {
		_ = file.Close()
		if err != nil { // the set may go on without it
			_ = s.root.Remove(fileName)
		}
	}()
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

// describe writes the inventory beside the manifest. It is not an artifact in there:
// with as many databases as a manifest can hold, one more would make it unreadable.
func (s *backupSet) describe(inventory *backupwork.Inventory) error {
	raw, err := json.Marshal(inventory)
	if err != nil {
		return err
	}
	if err := replaceIn(s.root, backupwork.InventoryName, raw, 0o600, nil, nil); err != nil {
		return err
	}
	if s.inventory == nil {
		s.shared = append(s.shared, backupwork.InventoryName)
	}
	s.inventory = inventory
	return nil
}

// describeTest adds to the inventory what the restore test left out. The file from before
// the test stays when that does not work.
func (s *backupSet) describeTest() error {
	if s.inventory == nil || len(s.untested) == 0 {
		return nil
	}
	described := *s.inventory
	described.Untested = s.untested
	return s.describe(&described)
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
	return writeJSON(s.root, manifestName, s.manifest, 0o600, nil, nil)
}

// place renames the complete directory to its final name.
func (s *backupSet) place() error {
	if err := s.catalog.sets.Rename(partialPrefix+s.id, s.id); err != nil {
		return err
	}
	s.placed = true
	return syncDir(s.catalog.sets)
}

// handOver gives the application user what it can read from the running services as
// well: it makes the file that the owner downloads, and it checks a dump before a DROP.
// The roles of the whole cluster and databases made without Redgres stay with root.
//
// The folder comes last. Until then nobody else can open it, so nobody can put another
// file of root in place of one that is about to change hands.
func (s *backupSet) handOver() error {
	names := append([]string{manifestName}, s.shared...)
	for _, artifact := range s.manifest.Artifacts {
		switch artifact.Kind {
		case backup.ArtifactKindRedisRDB, backup.ArtifactKindRedisACL, backup.ArtifactKindRedgresSQLite:
			names = append(names, artifact.Path)
		}
	}
	for _, name := range append(names, ".") {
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

// retention says which placed sets stay (ADR-025, point 6, and ADR-034). These do:
//
// Every set of the last two days. The two newest of all, and one for each of the last keep
// days that have any: the newest that the timer made, or without one the newest that the
// owner made. So one by hand never takes the place of the one of the night. A day without a
// backup does not count: a server that was off, or a timer that runs once a week, must not
// lose what it has.
//
// The published set, the newest set with a successful restore test, the newest with Redis
// and the newest with the records of Redgres. For each database the newest set with a
// verified dump of it: a database can fail for longer than all of that. When it has none,
// the newest dump of any kind counts. For a database that does not exist any more this ends
// when it is gone for backupwork.DeletedLife. since says from when each of names is missing.
//
// Sets dated in the future, written while the clock was wrong, count as older than all
// others, or they would hold their place for good.
//
// Without a new set nobody knows which databases exist, so all count as if they did.
type retention struct {
	old []string // these go
	// spare are the sets that stay only because they are of the last two days, the oldest
	// first. They go when there is no room for a new one.
	spare []spareSet
	// lastGood is when each database of the new set was last in a verified one.
	lastGood map[string]time.Time
}

type spareSet struct {
	id    string
	bytes int64
}

func (c *catalog) retention(keep int, set *backupSet, since func(names []string) map[string]time.Time, now time.Time) (retention, error) {
	entries, err := fs.ReadDir(c.sets.FS(), ".")
	if err != nil {
		return retention{}, err
	}
	completed, bytes := map[string]time.Time{}, map[string]int64{}
	newest := func(kept, id string) string {
		if kept == "" || completed[id].After(completed[kept]) {
			return id
		}
		return kept
	}
	var verified string
	parts := map[string]string{}                             // kind of artifact to set
	good, dumped := map[string]string{}, map[string]string{} // database to set
	for _, entry := range entries {
		id := entry.Name()
		if !setName.MatchString(id) || !entry.IsDir() {
			continue
		}
		manifest, err := backup.ParseManifest(filepath.Join(c.dir, setsName, id), manifestName)
		if err != nil || manifest.BackupSetID != id {
			continue // not provably a set this command wrote, or deleted meanwhile
		}
		completed[id] = manifest.CompletedAt
		if manifest.CompletedAt.After(now) {
			completed[id] = manifest.CompletedAt.AddDate(-10000, 0, 0) // keeps their order
		}
		tested := manifest.Restore.Outcome == backup.RestoreOutcomeSucceeded
		if tested {
			verified = newest(verified, id)
		}
		for _, artifact := range manifest.Artifacts {
			bytes[id] += artifact.SizeBytes
			switch artifact.Kind {
			case backup.ArtifactKindPostgresDatabase:
				if tested {
					good[artifact.Name] = newest(good[artifact.Name], id)
				}
				fallthrough
			case backup.ArtifactKindPostgresUnverified:
				dumped[artifact.Name] = newest(dumped[artifact.Name], id)
			case backup.ArtifactKindRedisRDB, backup.ArtifactKindRedgresSQLite:
				parts[artifact.Kind] = newest(parts[artifact.Kind], id)
			}
		}
	}

	ids := slices.SortedFunc(maps.Keys(completed), func(a, b string) int {
		return cmp.Or(completed[b].Compare(completed[a]), strings.Compare(a, b))
	})
	kept := map[string]bool{verified: true}
	if current, err := backup.LoadCurrent(c.dir); err == nil {
		kept[current.BackupSetID] = true
	}
	for _, id := range parts {
		kept[id] = true
	}
	ofDay, byTimer := map[string]string{}, map[string]bool{}
	for i, id := range ids {
		kept[id] = kept[id] || i < 2
		day := completed[id].Local().Format(time.DateOnly)
		first := ofDay[day]
		if first == "" && len(ofDay) >= keep {
			continue
		}
		if first == "" || !byTimer[day] && c.madeBy(id) != backupwork.ByOwner {
			ofDay[day] = id
			byTimer[day] = c.madeBy(id) != backupwork.ByOwner
		}
	}
	for _, id := range ofDay {
		kept[id] = true
	}
	plan := retention{lastGood: map[string]time.Time{}}
	var gone map[string]time.Time
	if set != nil {
		kept[set.id] = true
		missing := maps.Clone(dumped)
		for _, name := range set.databases() {
			delete(missing, name)
			if at := completed[good[name]]; at.After(time.Time{}) { // else there is none, or its date is wrong
				plan.lastGood[name] = at
			}
		}
		gone = since(slices.Collect(maps.Keys(missing)))
	}
	for name, id := range dumped {
		if good[name] != "" {
			id = good[name]
		}
		if at, deleted := gone[name]; !deleted || now.Sub(at) < backupwork.DeletedLife {
			kept[id] = true
		}
	}
	for _, id := range slices.Backward(ids) {
		switch {
		case kept[id]:
		case now.Sub(completed[id]) < backupwork.RecentLife:
			plan.spare = append(plan.spare, spareSet{id, bytes[id]})
		default:
			plan.old = append(plan.old, id)
		}
	}
	return plan, nil
}

// madeBy says who asked for a set. One without an inventory was made before 1.4, when
// there was only the timer.
func (c *catalog) madeBy(id string) backupwork.By {
	file, err := securefile.OpenRegular(filepath.Join(c.dir, setsName, id, backupwork.InventoryName), os.O_RDONLY, 0)
	if err != nil {
		return backupwork.ByUnknown
	}
	defer file.Close()
	return backupwork.MadeBy(file)
}

// prune removes what the rule of retention does not keep.
func (c *catalog) prune(ctx context.Context, keep int, set *backupSet, since func(names []string) map[string]time.Time) (removed []string, lastGood map[string]time.Time, err error) {
	plan, err := c.retention(keep, set, since, time.Now())
	if err != nil {
		return nil, nil, err
	}
	removed, err = removeDirs(ctx, c.sets, nil, plan.old)
	return removed, plan.lastGood, err
}

// databases names every database this run knows of, with a dump or without.
func (s *backupSet) databases() []string {
	var names []string
	for _, artifact := range s.artifacts(backup.ArtifactKindPostgresDatabase) {
		names = append(names, artifact.Name)
	}
	for _, database := range s.failed {
		names = append(names, database.name)
	}
	return names
}
