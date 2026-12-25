package httpapi

import (
	"cmp"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/SSujitX/redgres/internal/backup"
	"github.com/SSujitX/redgres/internal/backupwork"
	"github.com/SSujitX/redgres/internal/postgresadmin"
	"github.com/SSujitX/redgres/internal/securefile"
)

// The backups on this server: the ones that the job made, and the ones that came
// from a file. All that is read here is foreign, like everything in a folder of
// this account. It is asked for every two seconds, so what was read is remembered
// until the files are others.

const (
	setsFolder     = "sets"
	setManifest    = "manifest.json"
	halfOpened     = ".opening-" // a folder with this name is not a backup yet, or not any more
	leftByRun      = ".partial-" // the next run of the job removes these
	redisDataFile  = "redis.rdb"
	redisUsersFile = "redis-users.acl"
	recordsFile    = "redgres.sqlite"

	testPassed  = "passed"
	testFailed  = "failed"
	testNone    = "not_tested"
	testRunning = "running"

	// maxNamed bounds the lists of names in one backup.
	maxNamed = 1024
)

// storedBackup is what the page and a download need to know of a backup.
type storedBackup struct {
	id     string
	by     backupwork.By
	madeAt time.Time
	until  time.Time // when one from a file goes
	server string
	test   string
	bytes  int64

	databases []storedDatabase
	missing   []backupwork.Forgotten
	outside   []backupwork.Outside
	redis     *backupwork.RedisData // nil when nobody knows what it holds
	hasRedis  bool

	// contents is what a download holds, in its order and without the files that are
	// made for it. It is empty when there can be none.
	contents []backupwork.File
	// inventoryBytes is the size of the inventory. Without one, from before 1.5.0,
	// there is no download and a deleted database cannot come back.
	inventoryBytes int64
	fileBytes      int64 // of the download with a vault key of keyBytes
	keyBytes       int64
}

type storedDatabase struct {
	name     string
	bytes    *int64 // on the disk; nil when nobody knows
	verified bool
}

func (b *storedBackup) fromFile() bool { return b.by == backupwork.ByFile }

func (b *storedBackup) described() bool { return b.inventoryBytes > 0 }

func (b *storedBackup) database(name string) *storedDatabase {
	for i := range b.databases {
		if b.databases[i].name == name {
			return &b.databases[i]
		}
	}
	return nil
}

// knownBackups remembers what was read, also that it could not be.
type knownBackups struct {
	mu     sync.Mutex
	folder map[string]*knownFolder
}

type knownFolder struct {
	head, inventory fs.FileInfo // nil for a file that is not there
	backup          *storedBackup
}

func (k *knownFolder) same(head, inventory fs.FileInfo) bool {
	return k != nil && sameVersion(k.head, head) && sameVersion(k.inventory, inventory)
}

func sameVersion(a, b fs.FileInfo) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return os.SameFile(a, b) && a.Size() == b.Size() && a.ModTime().Equal(b.ModTime())
}

// storedBackups returns the backups on this server, newest first. One that cannot
// be read is left out. The set that a run is testing still belongs to root; run
// names it, so it is there without what is in it.
func (s *Server) storedBackups(run *backupwork.BackupRun, running bool, now time.Time) []*storedBackup {
	b := s.backups
	b.sets.mu.Lock()
	defer b.sets.mu.Unlock()
	seen := map[string]*knownFolder{}
	var out []*storedBackup
	testing := ""
	if running && run != nil && backupwork.ValidID(run.Backup) {
		testing = run.Backup
	}
	if sets, err := openSets(s.cfg.BackupCatalogDir); err == nil {
		out = s.readFolders(sets, filepath.Join(s.cfg.BackupCatalogDir, setsFolder), setManifest, readStoredSet, testing, seen)
		_ = sets.Close()
	} else if !errors.Is(err, fs.ErrNotExist) {
		s.noteBackupFailure("catalog", err)
	}
	if opened, err := securefile.OpenDir(b.host.opened); err == nil {
		for _, one := range s.readFolders(opened, b.host.opened, backupwork.ContentsName, readOpenedBackup, "", seen) {
			twice := slices.ContainsFunc(out, func(own *storedBackup) bool { return own.id == one.id })
			if !twice && one.until.After(now) {
				out = append(out, one)
			}
		}
		_ = opened.Close()
	} else if !errors.Is(err, fs.ErrNotExist) {
		s.noteBackupFailure("catalog", err)
	}
	b.sets.folder = seen
	slices.SortStableFunc(out, func(a, b *storedBackup) int {
		return cmp.Or(b.madeAt.Compare(a.madeAt), strings.Compare(a.id, b.id))
	})
	return out
}

func openSets(catalog string) (*os.Root, error) {
	dir, err := securefile.OpenDir(catalog)
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	return securefile.OpenDirIn(dir, setsFolder)
}

// readFolders reads each folder in parent, which path leads to, that is named by
// the ID of a backup. head is the file that makes it one.
func (s *Server) readFolders(parent *os.Root, path, head string, read func(dir, id string) (*storedBackup, error), testing string, seen map[string]*knownFolder) []*storedBackup {
	entries, err := fs.ReadDir(parent.FS(), ".")
	if err != nil {
		s.noteBackupFailure("catalog", err)
		return nil
	}
	var out []*storedBackup
	for _, entry := range entries {
		id := entry.Name()
		if !entry.IsDir() || !backupwork.ValidID(id) {
			continue
		}
		dir := filepath.Join(path, id)
		now := &knownFolder{}
		folder, err := securefile.OpenDirIn(parent, id)
		if err == nil {
			now.head, now.inventory = fileIn(folder, head), fileIn(folder, backupwork.InventoryName)
			_ = folder.Close()
		}
		if before := s.backups.sets.folder[dir]; before.same(now.head, now.inventory) {
			now = before
		} else {
			if err == nil && now.head == nil {
				err = fs.ErrNotExist
			}
			if err == nil {
				now.backup, err = read(dir, id)
			}
			if err != nil && id != testing {
				s.log.Error("backup left out of the list", "backup", id, "error", err.Error())
			}
		}
		seen[dir] = now
		switch {
		case now.backup != nil:
			out = append(out, now.backup)
		case id == testing:
			if info, err := entry.Info(); err == nil {
				out = append(out, &storedBackup{id: id, by: backupwork.ByUnknown, madeAt: info.ModTime().UTC(), test: testRunning})
			}
		}
	}
	return out
}

func fileIn(dir *os.Root, name string) fs.FileInfo {
	info, err := dir.Lstat(name)
	if err != nil || !info.Mode().IsRegular() {
		return nil
	}
	return info
}

// readStoredSet reads one that the job made. dir is the jail for the paths in the
// manifest, and it is there: ParseManifest would make it.
func readStoredSet(dir, id string) (*storedBackup, error) {
	manifest, err := backup.ParseManifest(dir, setManifest)
	if err != nil {
		return nil, err
	}
	if manifest.BackupSetID != id {
		return nil, errors.New("the manifest belongs to another backup")
	}
	out := &storedBackup{id: id, madeAt: manifest.CompletedAt.UTC(), test: testNone}
	if manifest.Restore.BackupSetID == id {
		switch manifest.Restore.Outcome {
		case backup.RestoreOutcomeSucceeded:
			out.test = testPassed
		case backup.RestoreOutcomeFailed:
			out.test = testFailed
		}
	}
	dumps, others := map[string]backup.Artifact{}, map[string]backup.Artifact{}
	for _, artifact := range manifest.Artifacts {
		out.bytes += artifact.SizeBytes
		switch artifact.Kind {
		case backup.ArtifactKindPostgresDatabase, backup.ArtifactKindPostgresUnverified:
			dumps[artifact.Path] = artifact
			if backupwork.ValidName(artifact.Name) && out.database(artifact.Name) == nil {
				out.databases = append(out.databases, storedDatabase{name: artifact.Name, verified: artifact.Kind == backup.ArtifactKindPostgresDatabase})
			}
		case backup.ArtifactKindRedisRDB:
			others[redisDataFile], out.hasRedis = artifact, true
		case backup.ArtifactKindRedisACL:
			others[redisUsersFile] = artifact
		case backup.ArtifactKindRedgresSQLite:
			others[recordsFile] = artifact
		}
	}
	inventory, size, err := readInventoryIn(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return out, nil
	}
	if err != nil {
		return nil, err
	}
	out.describe(inventory, size)
	out.by = inventory.By
	if !slices.Contains([]backupwork.By{backupwork.ByTimer, backupwork.ByOwner}, out.by) {
		out.by = backupwork.ByUnknown
	}
	out.databases = nil // the dumps also hold what belongs to the server
	for _, db := range inventory.Databases {
		dump, ok := dumps[db.File]
		if !ok || dump.Name != db.Name {
			return nil, errors.New("a database has no dump in the manifest")
		}
		verified := dump.Kind == backup.ArtifactKindPostgresDatabase
		out.databases = append(out.databases, storedDatabase{name: db.Name, bytes: &db.Bytes, verified: verified})
		out.contents = append(out.contents, backupwork.File{Name: db.File, Bytes: dump.SizeBytes, SHA256: dump.SHA256, Database: db.Name, Verified: verified})
	}
	for _, name := range []string{redisDataFile, redisUsersFile, recordsFile} {
		artifact, ok := others[name]
		if !ok || artifact.Path != name {
			return nil, fmt.Errorf("%s is not in the manifest", name)
		}
		out.contents = append(out.contents, backupwork.File{Name: name, Bytes: artifact.SizeBytes, SHA256: artifact.SHA256})
	}
	return out, nil
}

// readOpenedBackup reads one that came from a file.
func readOpenedBackup(dir, id string) (*storedBackup, error) {
	file, err := securefile.OpenRegular(filepath.Join(dir, backupwork.ContentsName), os.O_RDONLY, 0)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return nil, err
	}
	contents, err := backupwork.ReadContents(file)
	if err != nil {
		return nil, err
	}
	if contents.Backup != id {
		return nil, errors.New("the contents belong to another backup")
	}
	inventory, size, err := readInventoryIn(dir)
	if err != nil {
		return nil, err
	}
	out := &storedBackup{id: id, by: backupwork.ByFile, madeAt: contents.MadeAt.UTC(), until: info.ModTime().Add(backupwork.OpenedLife).UTC(), test: testNone}
	if contents.Tested == testPassed || contents.Tested == testFailed {
		out.test = contents.Tested
	}
	dumps := map[string]backupwork.File{}
	for _, f := range contents.Files {
		out.bytes += f.Bytes
		dumps[f.Name] = f
		out.hasRedis = out.hasRedis || f.Name == redisDataFile
	}
	out.describe(inventory, size)
	for _, db := range inventory.Databases {
		dump, ok := dumps[db.File]
		if !ok || dump.Database != db.Name {
			return nil, errors.New("a database has no dump in the file")
		}
		out.databases = append(out.databases, storedDatabase{name: db.Name, bytes: &db.Bytes, verified: dump.Verified})
	}
	return out, nil
}

func readInventoryIn(dir string) (*backupwork.Inventory, int64, error) {
	file, err := openInventory(dir)
	if err != nil {
		return nil, 0, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return nil, 0, err
	}
	inventory, err := backupwork.ReadInventory(file)
	return inventory, info.Size(), err
}

func openInventory(dir string) (*os.File, error) {
	file, err := securefile.OpenRegular(filepath.Join(dir, backupwork.InventoryName), os.O_RDONLY, 0)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		err = errors.New("the inventory cannot be opened")
	}
	return file, err
}

// describe takes over what the inventory names. ReadInventory does not look at all
// of it, because no job goes by these.
func (b *storedBackup) describe(in *backupwork.Inventory, size int64) {
	b.inventoryBytes = size
	b.server = plainText(in.Server, 253)
	b.redis = &backupwork.RedisData{Keys: max(0, in.RedisData.Keys), Users: max(0, in.RedisData.Users)}
	for _, one := range in.Missing {
		switch one.Reason {
		case backup.ReasonNoConnections, backup.ReasonInterruptedDrop, backup.ReasonDumpFailed, backup.ReasonRestoreFailed:
			if backupwork.ValidName(one.Name) && len(b.missing) < maxNamed {
				b.missing = append(b.missing, one)
			}
		}
	}
	for _, one := range in.Outside {
		if (one.Kind == "database" || one.Kind == "role") && backupwork.ValidName(one.Name) && len(b.outside) < maxNamed {
			b.outside = append(b.outside, one)
		}
	}
}

// plainText is a foreign text as one line of at most limit bytes, or empty.
func plainText(text string, limit int) string {
	if len(text) > limit || !utf8.ValidString(text) || strings.ContainsFunc(text, unicode.IsControl) {
		return ""
	}
	return text
}

// keptCopies says which backup is worth keeping for what. It looks at the ones that
// were made here, because a file goes after a week.
type keptCopies struct {
	newestGood *storedBackup            // passed its test
	last       map[string]*storedBackup // the newest good one of each database
	back       map[string]*storedBackup // the same, of those from which a deleted one can come back
}

// copiesOf goes by the rules of the job that removes old backups: the newest good
// dump of a database counts, or the newest of any kind when none is good.
func copiesOf(list []*storedBackup, now time.Time) keptCopies {
	own := slices.DeleteFunc(slices.Clone(list), func(b *storedBackup) bool { return b.fromFile() || b.test == testRunning })
	// A clock that was wrong must not make an old backup the newest for ever.
	slices.SortStableFunc(own, func(a, b *storedBackup) int {
		return cmp.Compare(rank(a.madeAt.After(now)), rank(b.madeAt.After(now)))
	})
	copies := keptCopies{last: map[string]*storedBackup{}, back: map[string]*storedBackup{}}
	for _, one := range own {
		if copies.newestGood == nil && one.test == testPassed && !one.madeAt.After(now) {
			copies.newestGood = one
		}
	}
	for _, verified := range []bool{true, false} {
		for _, one := range own {
			for _, db := range one.databases {
				if db.verified != verified {
					continue
				}
				if copies.last[db.name] == nil {
					copies.last[db.name] = one
				}
				if copies.back[db.name] == nil && one.described() {
					copies.back[db.name] = one
				}
			}
		}
	}
	return copies
}

func rank(late bool) int {
	if late {
		return 1
	}
	return 0
}

// lastOf names the databases that are gone and of which this is the last copy.
func (c keptCopies) lastOf(b *storedBackup, live postgresadmin.Projects, policy postgresadmin.Policy) []string {
	names := []string{}
	for name, last := range c.last {
		if _, there := live.Databases[name]; last.id == b.id && !there && !policy.DatabaseDenied(name) {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	return names
}
