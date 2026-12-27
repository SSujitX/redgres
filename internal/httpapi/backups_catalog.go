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
	// brokenLife is after how long one that could not be read is tried again: a disk
	// can fail once.
	brokenLife = time.Minute
)

var partOfFile = map[string]string{redisDataFile: backup.PartRedis, redisUsersFile: backup.PartRedis, recordsFile: backup.PartRecords}

// storedBackup is what the page and a download need to know of a backup.
type storedBackup struct {
	id     string
	by     backupwork.By
	madeAt time.Time
	until  time.Time // when one from a file goes
	server string
	// postgres is the server_version_num of the PostgreSQL that it comes from, and 0
	// without an inventory.
	postgres int
	test     string // failed also when only one of its databases did
	good     bool   // the restore test ended well, which is what the job goes by
	bytes    int64

	databases []storedDatabase
	missing   []backupwork.Forgotten
	outside   []backupwork.Outside
	redis     *backupwork.RedisData // nil when it has none, or nobody knows what it holds
	redisFile string                // empty without one
	// without and untested are what the backup says about itself (ADR-034).
	without, untested []backup.Gap
	// rule is what the rule about old backups looks at. One from a file has none.
	rule backupwork.StoredSet

	// shut are the files that still belong to root. The console cannot send them, and
	// the restore job does not take them.
	shut []string

	// contents is what a download holds, in its order and without the files that are
	// made for it. It is empty when there can be none.
	contents []backupwork.File
	// inventoryBytes is the size of the inventory. Without one, from before 1.4.0,
	// there is no download and a deleted database cannot come back.
	inventoryBytes int64
	fileBytes      int64 // of the download with a vault key of keyBytes
	keyBytes       int64
}

type storedDatabase struct {
	name  string
	file  string
	bytes *int64 // on the disk; nil when nobody knows
	test  string
}

func (b *storedBackup) fromFile() bool { return b.by == backupwork.ByFile }

func (b *storedBackup) described() bool { return b.inventoryBytes > 0 }

func (b *storedBackup) isWithout(part string) bool {
	return slices.ContainsFunc(b.without, func(g backup.Gap) bool { return g.Part == part })
}

// untried reports whether there was no room for the restore test of a database.
func (b *storedBackup) untried(database string) bool {
	return slices.ContainsFunc(b.untested, func(g backup.Gap) bool { return g.Part == backup.PartDatabase && g.Name == database })
}

func (b *storedBackup) isShut(file string) bool { return slices.Contains(b.shut, file) }

// add takes a database in. One that did not pass its test says something about the
// whole backup, but nothing about the others.
func (b *storedBackup) add(db storedDatabase) {
	b.databases = append(b.databases, db)
	if db.test == testFailed {
		b.test = testFailed
	}
}

func (b *storedBackup) database(name string) *storedDatabase {
	for i := range b.databases {
		if b.databases[i].name == name {
			return &b.databases[i]
		}
	}
	return nil
}

// knownBackups remembers what was read, and for a while that it could not be.
type knownBackups struct {
	mu     sync.Mutex
	folder map[string]*knownFolder
}

type knownFolder struct {
	head, inventory fs.FileInfo // nil for a file that is not there
	at              time.Time   // when it was read
	backup          *storedBackup
	// shut are the files that could not be opened. The job hands a backup over one
	// file after the other, and that changes nothing in the ones above.
	shut   []string
	failed string // what the log says about it
}

// holds reports whether what is known of the folder is still true.
func (k *knownFolder) holds(dir string, head, inventory fs.FileInfo, now time.Time) bool {
	return k != nil && sameVersion(k.head, head) && sameVersion(k.inventory, inventory) &&
		(k.backup != nil || careAge(now, k.at) < brokenLife) &&
		!slices.ContainsFunc(k.shut, func(name string) bool { return opens(filepath.Join(dir, name)) })
}

func opens(path string) bool {
	file, err := securefile.OpenRegular(path, os.O_RDONLY, 0)
	if err != nil {
		return false
	}
	_ = file.Close()
	return true
}

func sameVersion(a, b fs.FileInfo) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return os.SameFile(a, b) && a.Size() == b.Size() && a.ModTime().Equal(b.ModTime())
}

// storedBackups returns the backups on this server, newest first. A date in the future
// comes from a wrong clock or from a file, and must not make a backup the newest for ever:
// those are the last. One that cannot be read is left out. The set that a run is testing
// still belongs to root; run names it, so it is there without what is in it.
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
		out = s.readFolders(sets, filepath.Join(s.cfg.BackupCatalogDir, setsFolder), setManifest, readStoredSet, testing, now, seen)
		_ = sets.Close()
	} else if !errors.Is(err, fs.ErrNotExist) {
		s.noteBackupFailure("catalog", err)
	}
	if opened, err := securefile.OpenDir(b.host.opened); err == nil {
		for _, one := range s.readFolders(opened, b.host.opened, backupwork.ContentsName, readOpenedBackup, "", now, seen) {
			if one.until.After(now) {
				// Both are only there when the one of this server is damaged: compareHere.
				out = slices.DeleteFunc(out, func(own *storedBackup) bool { return own.id == one.id })
				out = append(out, one)
			}
		}
		_ = opened.Close()
	} else if !errors.Is(err, fs.ErrNotExist) {
		s.noteBackupFailure("catalog", err)
	}
	b.sets.folder = seen
	slices.SortStableFunc(out, func(a, b *storedBackup) int {
		return cmp.Or(cmp.Compare(rank(a.madeAt.After(now)), rank(b.madeAt.After(now))), b.madeAt.Compare(a.madeAt), strings.Compare(a.id, b.id))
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
func (s *Server) readFolders(parent *os.Root, path, head string, read func(dir, id string) (*storedBackup, error), testing string, at time.Time, seen map[string]*knownFolder) []*storedBackup {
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
		now := &knownFolder{at: at}
		folder, err := securefile.OpenDirIn(parent, id)
		if err == nil {
			now.head, now.inventory = fileIn(folder, head), fileIn(folder, backupwork.InventoryName)
			_ = folder.Close()
		}
		if before := s.backups.sets.folder[dir]; before.holds(dir, now.head, now.inventory, at) {
			now = before
		} else {
			if err == nil && now.head == nil {
				err = fs.ErrNotExist
			}
			for _, file := range []struct {
				name string
				info fs.FileInfo
			}{{backupwork.InventoryName, now.inventory}, {head, now.head}} {
				if file.info != nil && !opens(filepath.Join(dir, file.name)) {
					now.shut, err = append(now.shut, file.name), fmt.Errorf("%s cannot be opened", file.name)
				}
			}
			if err == nil {
				now.backup, err = read(dir, id)
			}
			if err == nil {
				now.shut = now.backup.shut
			} else if id != testing {
				if now.failed = err.Error(); before == nil || before.failed != now.failed {
					s.log.Error("backup left out of the list", "backup", id, "error", now.failed)
				}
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
	if !backupwork.ValidTime(manifest.CompletedAt) {
		return nil, errors.New("the manifest has an impossible date")
	}
	out := &storedBackup{id: id, madeAt: manifest.CompletedAt.UTC(), test: testNone}
	if manifest.Restore.BackupSetID == id {
		switch manifest.Restore.Outcome {
		case backup.RestoreOutcomeSucceeded:
			out.test, out.good = testPassed, true
		case backup.RestoreOutcomeFailed:
			out.test = testFailed
		}
	}
	testOf := func(dump backup.Artifact) string {
		switch {
		case out.untried(dump.Name):
			return testNone
		case dump.Kind == backup.ArtifactKindPostgresUnverified:
			return testFailed
		case out.good:
			return testPassed
		}
		return testNone // also when the test ended before it came to this one
	}
	dumps, others := map[string]backup.Artifact{}, map[string]backup.Artifact{}
	out.rule = backupwork.StoredSet{ID: id, At: manifest.CompletedAt, Tested: manifest.Restore.Outcome == backup.RestoreOutcomeSucceeded}
	for _, artifact := range manifest.Artifacts {
		out.bytes += artifact.SizeBytes
		switch artifact.Kind {
		case backup.ArtifactKindPostgresDatabase, backup.ArtifactKindPostgresUnverified:
			dumps[artifact.Path] = artifact
			out.rule.Dumped = append(out.rule.Dumped, artifact.Name)
			if artifact.Kind == backup.ArtifactKindPostgresDatabase {
				out.rule.Verified = append(out.rule.Verified, artifact.Name)
			}
		case backup.ArtifactKindRedisRDB:
			others[redisDataFile], out.redisFile = artifact, artifact.Path
		case backup.ArtifactKindRedisACL:
			others[redisUsersFile] = artifact
		case backup.ArtifactKindRedgresSQLite:
			others[recordsFile] = artifact
		}
	}
	_, out.rule.Redis = others[redisDataFile]
	_, out.rule.Records = others[recordsFile]
	out.rule.Bytes = out.bytes
	inventory, size, err := readInventoryIn(dir)
	if errors.Is(err, fs.ErrNotExist) {
		for _, artifact := range manifest.Artifacts {
			if dump, ok := dumps[artifact.Path]; ok && backupwork.ValidName(dump.Name) && out.database(dump.Name) == nil {
				out.add(storedDatabase{name: dump.Name, file: dump.Path, test: testOf(dump)})
			}
		}
		out.findShut(dir)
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
	out.rule.By = out.by
	// Not all dumps: the others belong to the server.
	for _, db := range inventory.Databases {
		dump, ok := dumps[db.File]
		if !ok || dump.Name != db.Name {
			return nil, errors.New("a database has no dump in the manifest")
		}
		test := testOf(dump)
		out.add(storedDatabase{name: db.Name, file: db.File, bytes: sizeOf(db), test: test})
		out.contents = append(out.contents, backupwork.File{Name: db.File, Bytes: dump.SizeBytes, SHA256: dump.SHA256, Database: db.Name, Verified: test == testPassed})
	}
	for _, name := range []string{redisDataFile, redisUsersFile, recordsFile} {
		if out.isWithout(partOfFile[name]) {
			continue
		}
		artifact, ok := others[name]
		if !ok || artifact.Path != name {
			return nil, fmt.Errorf("%s is not in the manifest", name)
		}
		out.contents = append(out.contents, backupwork.File{Name: name, Bytes: artifact.SizeBytes, SHA256: artifact.SHA256})
	}
	out.findShut(dir)
	return out, nil
}

// findShut tries all files that a restore or a download would read.
func (b *storedBackup) findShut(dir string) {
	var files []string
	for _, db := range b.databases {
		files = append(files, db.file)
	}
	for _, f := range b.contents {
		files = append(files, f.Name)
	}
	if b.redisFile != "" {
		files = append(files, b.redisFile)
	}
	slices.Sort(files)
	for _, name := range slices.Compact(files) {
		if !opens(filepath.Join(dir, filepath.FromSlash(name))) {
			b.shut = append(b.shut, name)
		}
	}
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
		if f.Name == redisDataFile {
			out.redisFile = f.Name
		}
	}
	out.describe(inventory, size)
	for _, db := range inventory.Databases {
		dump, ok := dumps[db.File]
		if !ok || dump.Database != db.Name {
			return nil, errors.New("a database has no dump in the file")
		}
		test := testFailed
		switch {
		case out.test == testNone || out.untried(db.Name):
			test = testNone
		case dump.Verified:
			test = testPassed
		}
		out.add(storedDatabase{name: db.Name, file: db.File, bytes: sizeOf(db), test: test})
	}
	return out, nil
}

// sizeOf is a number of its own. A pointer into db would keep all that the inventory says
// about the database for as long as the backup is remembered.
func sizeOf(db backupwork.Database) *int64 {
	size := db.Bytes
	return &size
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
	b.server, b.postgres = plainText(in.Server, 253), max(0, in.PostgreSQL)
	for _, one := range in.Without {
		if one.IsWithout() && !b.isWithout(one.Part) {
			b.without = append(b.without, one)
		}
	}
	for _, one := range in.Untested {
		if one.IsUntested() && (one.Name == "" || backupwork.ValidName(one.Name)) && len(b.untested) < maxNamed {
			b.untested = append(b.untested, one)
		}
	}
	if b.redis = nil; !b.isWithout(backup.PartRedis) {
		b.redis = &backupwork.RedisData{Keys: max(0, in.RedisData.Keys), Users: max(0, in.RedisData.Users)}
	}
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

// copiesOf goes by the rules of the job that removes old backups: the newest dump of
// a database that passed its test counts, or the newest of any kind when none did. The
// list is in the order of storedBackups.
func copiesOf(list []*storedBackup) keptCopies {
	own := slices.DeleteFunc(slices.Clone(list), func(b *storedBackup) bool { return b.fromFile() || b.test == testRunning })
	copies := keptCopies{last: map[string]*storedBackup{}, back: map[string]*storedBackup{}}
	for _, one := range own {
		if copies.newestGood == nil && one.good {
			copies.newestGood = one
		}
	}
	for _, good := range []bool{true, false} {
		for _, one := range own {
			for _, db := range one.databases {
				if (db.test == testPassed) != good {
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
