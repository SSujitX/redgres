package backupfile

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	backupset "github.com/SSujitX/redgres/internal/backup"
	"github.com/SSujitX/redgres/internal/backupwork"
	"github.com/SSujitX/redgres/internal/securefile"
)

const (
	setManifest = "manifest.json"

	testedPassed = "passed"
	testedFailed = "failed"
	testedNone   = "not_tested"
)

// ErrNoFile is for a backup of before 1.4.0. Its files alone bring nothing back.
var ErrNoFile = errors.New("this backup has no inventory, so no file can be made of it")

// Set is a backup in the catalog of this server, opened to be locked into one file. It
// can be sent to its end also when the backup is deleted meanwhile.
type Set struct {
	Source
	// Size is that of the locked file.
	Size   int64
	ID     string
	MadeAt time.Time
	By     backupwork.By
	Server string
	// Passed says that the restore test of the whole backup ended well.
	Passed bool

	files []*os.File
}

// Close lets the files go.
func (s *Set) Close() {
	for _, file := range s.files {
		_ = file.Close()
	}
}

// ReadManifest reads what the job wrote about the backup id in its folder.
func ReadManifest(dir, id string) (backupset.Manifest, error) {
	manifest, err := backupset.ParseManifest(dir, setManifest)
	switch {
	case err != nil:
		return manifest, err
	case manifest.BackupSetID != id:
		return manifest, errors.New("the manifest belongs to another backup")
	case !backupwork.ValidTime(manifest.CompletedAt):
		return manifest, errors.New("the manifest has an impossible date")
	}
	return manifest, nil
}

// OpenSet opens a backup of this server. It makes the same file as a download in the
// console: every project database, what there is of Redis and of the records of Redgres,
// and the key of the vault, which is empty on an installation without one. allowed
// looks at each file after it was opened.
func OpenSet(dir, id string, vaultKey []byte, allowed func(fs.FileInfo) error) (_ *Set, err error) {
	manifest, err := ReadManifest(dir, id)
	if err != nil {
		return nil, err
	}
	s := &Set{ID: id, MadeAt: manifest.CompletedAt.UTC()}
	defer func() {
		if err != nil {
			s.Close()
		}
	}()
	open := map[string]io.ReadSeeker{}
	add := func(name string) (*os.File, fs.FileInfo, error) {
		file, err := securefile.OpenRegular(filepath.Join(dir, name), os.O_RDONLY, 0)
		if err != nil {
			return nil, nil, err
		}
		s.files, open[name] = append(s.files, file), file
		info, err := file.Stat()
		if err == nil {
			err = allowed(info)
		}
		return file, info, err
	}

	file, _, err := add(backupwork.InventoryName)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, ErrNoFile
	}
	if err != nil {
		return nil, fmt.Errorf("the inventory: %w", err)
	}
	raw, err := io.ReadAll(file)
	if err != nil {
		return nil, err
	}
	inventory, err := backupwork.ReadInventory(bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	if inventory.VaultKey != "" && len(vaultKey) == 0 {
		return nil, errors.New("the key of the vault is missing, so nobody could read the saved passwords in it")
	}
	s.By, s.Server = inventory.By, inventory.Server

	contents := backupwork.Contents{Kind: backupwork.ContentsKind, Version: 1, Backup: id, MadeAt: s.MadeAt, Tested: testedNone,
		Files: []backupwork.File{described(backupwork.InventoryName, raw)}}
	good := false // of the databases that were restored as a test
	if manifest.Restore.BackupSetID == id {
		switch manifest.Restore.Outcome {
		case backupset.RestoreOutcomeSucceeded:
			contents.Tested, good = testedPassed, true
		case backupset.RestoreOutcomeFailed:
			contents.Tested = testedFailed
		}
	}
	dumps, others := map[string]backupset.Artifact{}, map[string]backupset.Artifact{}
	for _, artifact := range manifest.Artifacts {
		switch artifact.Kind {
		case backupset.ArtifactKindPostgresDatabase, backupset.ArtifactKindPostgresUnverified:
			dumps[artifact.Path] = artifact
		case backupset.ArtifactKindRedisRDB, backupset.ArtifactKindRedisACL, backupset.ArtifactKindRedgresSQLite:
			others[artifact.Path] = artifact
		}
	}
	without, untested := inventory.Gaps()
	for _, db := range inventory.Databases {
		dump, ok := dumps[db.File]
		if !ok || dump.Name != db.Name {
			return nil, errors.New("a database has no dump in the manifest")
		}
		// There was no room to try this one. That says nothing against it.
		untried := slices.ContainsFunc(untested, func(g backupset.Gap) bool { return g.Part == backupset.PartDatabase && g.Name == db.Name })
		if dump.Kind == backupset.ArtifactKindPostgresUnverified && !untried {
			contents.Tested = testedFailed // one database is enough for that
		}
		contents.Files = append(contents.Files, backupwork.File{Name: db.File, Bytes: dump.SizeBytes, SHA256: dump.SHA256, Database: db.Name,
			Verified: good && !untried && dump.Kind == backupset.ArtifactKindPostgresDatabase})
	}
	s.Passed = contents.Tested == testedPassed
	// A backup can be without Redis or without the records (ADR-034). What it lacks
	// stands in its inventory.
	for _, name := range []string{"redis.rdb", "redis-users.acl", "redgres.sqlite"} {
		if one, ok := others[name]; ok {
			contents.Files = append(contents.Files, backupwork.File{Name: name, Bytes: one.SizeBytes, SHA256: one.SHA256})
		}
	}
	for _, f := range contents.Files[1:] {
		_, info, err := add(f.Name)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", f.Name, err)
		}
		if info.Size() != f.Bytes {
			return nil, fmt.Errorf("%s: %w", f.Name, ErrDamaged)
		}
	}
	made := func(name string, content []byte) {
		contents.Files, open[name] = append(contents.Files, described(name, content)), bytes.NewReader(content)
	}
	if len(vaultKey) > 0 {
		made(backupwork.VaultKeyName, vaultKey)
	}
	made(backupwork.ReadmeName, []byte(Readme(contents, s.Server, without, untested)))

	s.Source = Source{Contents: contents, Open: func(name string) (io.ReadCloser, error) {
		one, ok := open[name]
		if !ok {
			return nil, errors.New("it is not in the backup")
		}
		_, err := one.Seek(0, io.SeekStart)
		return io.NopCloser(one), err
	}}
	s.Size, err = Size(contents)
	return s, err
}

func described(name string, content []byte) backupwork.File {
	sum := sha256.Sum256(content)
	return backupwork.File{Name: name, Bytes: int64(len(content)), SHA256: hex.EncodeToString(sum[:])}
}

var notInName = regexp.MustCompile(`[^a-z0-9-]+`)

// ServerInName is the name of a server as a part of the name of a file. It is foreign.
func ServerInName(server string) string {
	server, _, _ = strings.Cut(strings.ToLower(server), ".")
	server = strings.Trim(notInName.ReplaceAllString(server, "-"), "-")
	if len(server) > 40 {
		server = strings.Trim(server[:40], "-")
	}
	if server == "" {
		server = "server"
	}
	return server
}
