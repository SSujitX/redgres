// Package backupfiletest makes backups for tests.
package backupfiletest

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/SSujitX/redgres/internal/backup"
	"github.com/SSujitX/redgres/internal/backupwork"
)

// MakeSet writes a small backup of the server Shop-1.example.com into a catalog, as the
// backup job does. drop names files that it does not have.
func MakeSet(t *testing.T, catalog, id string, at time.Time, by backupwork.By, passed bool, drop ...string) {
	t.Helper()
	dir := filepath.Join(catalog, "sets", id)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	write := func(name string, content []byte) backup.Artifact {
		if err := os.WriteFile(filepath.Join(dir, name), content, 0o600); err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256(content)
		return backup.Artifact{Name: name, Path: name, SizeBytes: int64(len(content)), SHA256: hex.EncodeToString(sum[:])}
	}
	inventory, err := json.Marshal(backupwork.Inventory{Kind: backupwork.InventoryKind, Version: 1, MadeAt: at, By: by, Server: "Shop-1.example.com",
		Roles:     []backupwork.Role{{Name: "shop"}},
		Databases: []backupwork.Database{{Name: "shop", Owner: "shop", File: "postgres-0001.dump", Provider: "libc", ConnectionLimit: -1}}})
	if err != nil {
		t.Fatal(err)
	}
	write(backupwork.InventoryName, inventory)
	manifest := backup.Manifest{SchemaVersion: 1, BackupSetID: id, CompletedAt: at, Cluster: backup.ClusterIdentity{SystemIdentifier: "7"},
		Restore: backup.RestoreEvidence{Isolated: true, BackupSetID: id, CompletedAt: at, Outcome: backup.RestoreOutcomeFailed}}
	if passed {
		manifest.Restore.Outcome = backup.RestoreOutcomeSucceeded
	}
	for _, one := range []struct{ kind, name, file string }{
		{backup.ArtifactKindPostgresDatabase, "shop", "postgres-0001.dump"},
		{backup.ArtifactKindPostgresGlobals, "globals", "globals.sql"},
		{backup.ArtifactKindRedisRDB, "redis", "redis.rdb"},
		{backup.ArtifactKindRedisACL, "acl", "redis-users.acl"},
		{backup.ArtifactKindRedgresSQLite, "redgres", "redgres.sqlite"},
	} {
		if slices.Contains(drop, one.file) {
			continue
		}
		artifact := write(one.file, bytes.Repeat([]byte(one.file+id), 5000))
		artifact.Kind, artifact.Name = one.kind, one.name
		manifest.Artifacts = append(manifest.Artifacts, artifact)
	}
	raw, err := json.Marshal(manifest)
	if err != nil {
		t.Fatal(err)
	}
	write("manifest.json", raw)
}

// Grow gives a backup of MakeSet a database of so many bytes that no packing makes smaller.
func Grow(t *testing.T, catalog, id string, size int) {
	t.Helper()
	const dump = "postgres-0001.dump"
	dir := filepath.Join(catalog, "sets", id)
	content := make([]byte, size)
	_, _ = rand.NewChaCha8([32]byte{1}).Read(content)
	raw, err := os.ReadFile(filepath.Join(dir, "manifest.json"))
	if err != nil {
		t.Fatal(err)
	}
	var manifest backup.Manifest
	if err := json.Unmarshal(raw, &manifest); err != nil {
		t.Fatal(err)
	}
	for i := range manifest.Artifacts {
		if one := &manifest.Artifacts[i]; one.Name == "shop" {
			sum := sha256.Sum256(content)
			one.SizeBytes, one.SHA256 = int64(size), hex.EncodeToString(sum[:])
		}
	}
	if raw, err = json.Marshal(manifest); err == nil {
		err = errors.Join(os.WriteFile(filepath.Join(dir, dump), content, 0o600), os.WriteFile(filepath.Join(dir, "manifest.json"), raw, 0o600))
	}
	if err != nil {
		t.Fatal(err)
	}
}
