package backupops

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/SSujitX/redgres/internal/backup"
	"github.com/SSujitX/redgres/internal/backupwork"
	"github.com/SSujitX/redgres/internal/securefile"
)

// chosen is the backup that something comes back from. Its folder belongs to the
// console, so everything in it is foreign, also the checksums: they only tell whether
// a file is whole.
type chosen struct {
	dir       *os.Root
	app       *account
	madeAt    time.Time
	inventory *backupwork.Inventory // nil before 1.4.0
	files     []chosenFile
}

type chosenFile struct {
	backupwork.File
	redis bool // the dump of Redis
}

const redisDumpName = "redis.rdb"

// openChosen opens a backup of the catalog, or one that came from a file.
func openChosen(catalog, id string, opened bool, app *account) (_ *chosen, err error) {
	path := filepath.Join(catalog, setsName)
	if opened {
		path = backupwork.OpenedDir
	}
	all, err := securefile.OpenDir(path)
	if err != nil {
		return nil, failed(backupwork.FailedMissing, err)
	}
	defer all.Close()
	c := &chosen{app: app}
	if c.dir, err = securefile.OpenDirIn(all, id); err != nil {
		return nil, failed(backupwork.FailedMissing, err)
	}
	defer func() {
		if err != nil {
			c.close()
		}
	}()
	if opened {
		var contents *backupwork.Contents
		if contents, err = c.readContents(); err == nil && contents.Backup != id {
			err = errors.New("the contents belong to another backup")
		}
	} else {
		err = c.readManifest(filepath.Join(path, id), id)
	}
	if err != nil {
		return nil, failed(backupwork.FailedDamaged, err)
	}
	if err = c.readInventory(); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	return c, nil
}

func (c *chosen) readInventory() error {
	file, err := c.read(backupwork.InventoryName)
	if err != nil {
		return err
	}
	defer file.Close()
	if c.inventory, err = backupwork.ReadInventory(file); err != nil {
		return failed(backupwork.FailedDamaged, err)
	}
	return nil
}

func (c *chosen) close() { _ = c.dir.Close() }

func (c *chosen) readManifest(path, id string) error {
	manifest, err := backup.ParseManifest(path, manifestName)
	if err != nil {
		return err
	}
	if manifest.BackupSetID != id {
		return errors.New("the manifest belongs to another backup")
	}
	c.madeAt = manifest.CompletedAt
	for _, a := range manifest.Artifacts {
		file := chosenFile{File: backupwork.File{Name: a.Path, Bytes: a.SizeBytes, SHA256: a.SHA256}}
		switch a.Kind {
		case backup.ArtifactKindPostgresDatabase, backup.ArtifactKindPostgresUnverified:
			file.Database = a.Name
		case backup.ArtifactKindRedisRDB:
			file.redis = true
		default:
			continue
		}
		c.files = append(c.files, file)
	}
	return nil
}

func (c *chosen) readContents() (*backupwork.Contents, error) {
	file, err := c.read(backupwork.ContentsName)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	contents, err := backupwork.ReadContents(file)
	if err != nil {
		return nil, err
	}
	c.madeAt = contents.MadeAt
	for _, f := range contents.Files {
		c.files = append(c.files, chosenFile{File: f, redis: f.Name == redisDumpName})
	}
	return contents, nil
}

// read opens a file of the backup. Only what belongs to the console is taken: what it
// cannot read itself, such as the dump of a database that somebody made by hand, it
// must not get through a restore either.
func (c *chosen) read(name string) (*os.File, error) {
	// A link could point anywhere in the folder. A pipe would hold the job.
	file, err := c.dir.OpenFile(name, os.O_RDONLY|openNoFollow, 0)
	if err != nil {
		return nil, err
	}
	info, err := file.Stat()
	switch {
	case err != nil:
	case !info.Mode().IsRegular():
		err = failedf(backupwork.FailedDamaged, "%q is not a regular file", name)
	case c.app != nil && ownerOf(info) != c.app.uid:
		err = failedf(backupwork.FailedNotAllowed, "%q belongs to the server and not to the console", name)
	default:
		return file, nil
	}
	return nil, errors.Join(err, file.Close())
}

// take opens a dump and checks that it is whole. The same open file is used from then
// on, so another one in its place changes nothing.
func (c *chosen) take(ctx context.Context, f chosenFile) (*os.File, error) {
	file, err := c.read(f.Name)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, failed(backupwork.FailedMissing, err)
	}
	if err != nil {
		return nil, err
	}
	size, sum, err := hashFile(ctx, file)
	if err == nil && (size != f.Bytes || sum != f.SHA256) {
		err = failedf(backupwork.FailedDamaged, "%q does not match its checksum", f.Name)
	}
	if err != nil {
		return nil, errors.Join(err, file.Close())
	}
	return file, nil
}

// dumpOf finds the dump of a database. The inventory names all databases that belong to
// Redgres. One that is in the backup and not in there belongs to the server.
func (c *chosen) dumpOf(database string) (chosenFile, *backupwork.Database, error) {
	i := slices.IndexFunc(c.files, func(f chosenFile) bool { return f.Database == database && !f.redis })
	if i < 0 {
		return chosenFile{}, nil, failedf(backupwork.FailedMissing, "%q is not in this backup", database)
	}
	if c.inventory == nil {
		return c.files[i], nil, nil
	}
	for n := range c.inventory.Databases {
		if d := &c.inventory.Databases[n]; d.Name == database {
			return c.files[i], d, nil
		}
	}
	return chosenFile{}, nil, failedf(backupwork.FailedNotAllowed, "%q was not made with Redgres", database)
}

// lacks reports whether the backup says itself that a part is not in it (ADR-034). A file
// that is only gone is damage.
func (c *chosen) lacks(part string) bool {
	return c.inventory != nil && slices.ContainsFunc(c.inventory.Without, func(g backup.Gap) bool { return g.IsWithout() && g.Part == part })
}

// untried reports whether there was no room for the restore test of a database.
func (c *chosen) untried(database string) bool {
	return c.inventory != nil && slices.ContainsFunc(c.inventory.Untested, func(g backup.Gap) bool {
		return g.IsUntested() && g.Part == backup.PartDatabase && g.Name == database
	})
}

func (c *chosen) redisDump() (chosenFile, error) {
	i := slices.IndexFunc(c.files, func(f chosenFile) bool { return f.redis })
	if i < 0 {
		return chosenFile{}, failedf(backupwork.FailedMissing, "Redis is not in this backup")
	}
	return c.files[i], nil
}
