package integration

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/SSujitX/redgres/internal/backup"
	"github.com/SSujitX/redgres/internal/config"
)

const (
	bkDB         = "backup_live"
	bkOwner      = "app_backup_live"
	bkTargetName = "redgres-bk-target"
	bkSetID      = "feedface0123456789abcdef01234567"
)

func pgImageDigest(t *testing.T) string {
	t.Helper()
	switch livePostgresExpectedMajor(t) {
	case 18:
		return "postgres:18.6@sha256:1957b2ff3137e4ef7f3bc813e74fff50b1e1ffddc85c8b9d6f14ade972be8687"
	case 17:
		return "postgres:17.11@sha256:0b657ff48d7f76a1e907f381b1693eb4f2bf54c1d2df4feb6743d7dc601768dd"
	default:
		t.Fatalf("unsupported expected major %d", livePostgresExpectedMajor(t))
		return ""
	}
}

func dockerRun(t *testing.T, args ...string) string {
	t.Helper()
	out, err := exec.Command("docker", args...).CombinedOutput()
	if err != nil {
		t.Fatalf("docker %v: %v: %s", args, err, out)
	}
	return string(out)
}

func waitPGReady(t *testing.T, name string) {
	t.Helper()
	deadline := time.Now().Add(90 * time.Second)
	for time.Now().Before(deadline) {
		// Over TCP: while the image sets itself up, its server listens on the socket only.
		out, err := exec.Command("docker", "exec", name, "pg_isready", "-h", "127.0.0.1", "-U", "postgres").CombinedOutput()
		if err == nil && strings.Contains(string(out), "accepting connections") {
			return
		}
		time.Sleep(time.Second)
	}
	t.Fatalf("container %s not ready", name)
}

func restoreContainerArgs(image, dumpMount string) []string {
	return []string{
		"run", "--rm",
		"--network", "container:" + bkTargetName,
		"-e", "PGPASSWORD=redgres-ci",
		"-v", dumpMount,
		image,
		"pg_restore", "-h", "127.0.0.1", "-p", "5432", "-U", "postgres",
		"-d", "postgres", "-C", "/dump/backup.dump",
	}
}

func TestRestoreContainerArgsUsesIsolatedTargetNetwork(t *testing.T) {
	want := []string{
		"run", "--rm",
		"--network", "container:" + bkTargetName,
		"-e", "PGPASSWORD=redgres-ci",
		"-v", "dump:/dump",
		"postgres:test",
		"pg_restore", "-h", "127.0.0.1", "-p", "5432", "-U", "postgres",
		"-d", "postgres", "-C", "/dump/backup.dump",
	}
	if got := restoreContainerArgs("postgres:test", "dump:/dump"); !slices.Equal(got, want) {
		t.Fatalf("restore args = %q, want %q", got, want)
	}
}

// TestLiveBackupRestoreDropGate performs a real PostgreSQL logical backup of
// a seeded project database (pg_dump via a throwaway pinned container),
// restores it into an isolated fresh PostgreSQL container (pg_restore -C),
// verifies schema + data, then builds the OPS-004/PG-011 DROP backup-gate
// manifest from the REAL artifact checksum/size and the REAL isolated-restore
// evidence so DELETE /api/v1/postgres/databases/{db} succeeds end-to-end.
func TestLiveBackupRestoreDropGate(t *testing.T) {
	clearInheritedRedgresEnv(t)
	pgHost, pgPort, pgPassFile, pgOK := livePostgresEnv(t)
	_, redisOK := liveRedisEnv(t)
	if !pgOK || !redisOK {
		t.Skip(skipLiveEnv)
	}
	provisionVault(t, pgHost, pgPort, pgPassFile)
	seedClean(t, pgHost, pgPort, pgPassFile)

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()

	// Source database with schema + data via the real service.
	svc, host, port := openLivePostgresService(t)
	created, err := svc.Create(ctx, bkDB, bkOwner)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	srcConn := livePGConn(t, host, port, bkDB, bkOwner, created.Password)
	if _, err := srcConn.Exec(ctx, "CREATE TABLE public.items (id integer PRIMARY KEY, name text NOT NULL)"); err != nil {
		t.Fatalf("create table: %v", err)
	}
	if _, err := srcConn.Exec(ctx, "INSERT INTO public.items (id, name) VALUES (1,'a'),(2,'b'),(3,'c')"); err != nil {
		t.Fatalf("insert rows: %v", err)
	}

	image := pgImageDigest(t)
	dumpDir := t.TempDir()
	dumpMount := dumpDir + ":/dump"

	// Isolated restore target (fresh container, same pinned image).
	dockerRun(t, "rm", "-f", bkTargetName)
	dockerRun(t, "run", "-d", "--name", bkTargetName, "-e", "POSTGRES_PASSWORD=redgres-ci",
		"-p", "127.0.0.1::5432", image) // Docker takes a free port; a fixed one may be in use
	t.Cleanup(func() { _ = exec.Command("docker", "rm", "-f", bkTargetName).Run() })
	waitPGReady(t, bkTargetName)
	_, targetPort, err := net.SplitHostPort(strings.TrimSpace(dockerRun(t, "port", bkTargetName, "5432/tcp")))
	if err != nil {
		t.Fatalf("port of the restore target: %v", err)
	}

	// Logical dump of the source via a throwaway pinned container.
	dockerRun(t, "run", "--rm", "--add-host", "host.docker.internal:host-gateway",
		"-e", "PGPASSWORD=redgres-ci", "-v", dumpMount, image,
		"pg_dump", "-h", "host.docker.internal", "-p", port, "-U", "postgres", "-Fc",
		"-f", "/dump/backup.dump", bkDB)
	dumpBytes, err := os.ReadFile(filepath.Join(dumpDir, "backup.dump"))
	if err != nil {
		t.Fatal(err)
	}
	if len(dumpBytes) == 0 {
		t.Fatal("empty dump")
	}
	sum := sha256.Sum256(dumpBytes)

	// Restore into the isolated target and verify schema + data. The owner
	// role must exist on the isolated host first (a real DR operator creates
	// project roles before restore).
	dockerRun(t, "exec", bkTargetName, "psql", "-U", "postgres", "-c", "CREATE ROLE "+bkOwner+" LOGIN")
	// Share only the isolated target's network namespace. This reaches its
	// loopback PostgreSQL listener without exposing the target on a bridge
	// address or relying on host-gateway routing.
	dockerRun(t, restoreContainerArgs(image, dumpMount)...)
	targetConn := livePGConn(t, "127.0.0.1", targetPort, bkDB, "postgres", livePGPassword(t, pgPassFile))
	var cnt int
	if err := targetConn.QueryRow(ctx, "SELECT count(*)::int FROM public.items").Scan(&cnt); err != nil {
		t.Fatalf("restored row count: %v", err)
	}
	if cnt != 3 {
		t.Fatalf("restored rows = %d want 3", cnt)
	}
	var col string
	if err := targetConn.QueryRow(ctx, "SELECT column_name FROM information_schema.columns WHERE table_schema='public' AND table_name='items' ORDER BY ordinal_position LIMIT 1").Scan(&col); err != nil || col != "id" {
		t.Fatalf("restored schema column = %q err %v", col, err)
	}

	// Copy the real artifact into the backup catalog jail.
	catalogDir := t.TempDir()
	artifactPath := filepath.Join(catalogDir, "backup.dump")
	if err := os.WriteFile(artifactPath, dumpBytes, 0o600); err != nil {
		t.Fatal(err)
	}

	// Live cluster identity for the gate.
	superConn := livePGConn(t, host, port, "postgres", "postgres", livePGPassword(t, pgPassFile))
	var sysID string
	if err := superConn.QueryRow(ctx, "SELECT system_identifier::text FROM pg_control_system()").Scan(&sysID); err != nil {
		t.Fatalf("system_identifier: %v", err)
	}

	// Manifest with the REAL artifact checksum/size and REAL restore evidence.
	now := time.Now().UTC()
	m := backup.Manifest{
		SchemaVersion: backup.SchemaVersion,
		BackupSetID:   bkSetID,
		CompletedAt:   now.Add(-time.Minute),
		Cluster:       backup.ClusterIdentity{SystemIdentifier: sysID},
		Artifacts: []backup.Artifact{{
			Kind:      backup.ArtifactKindPostgresDatabase,
			Name:      bkDB,
			SHA256:    hex.EncodeToString(sum[:]),
			SizeBytes: int64(len(dumpBytes)),
			Path:      "backup.dump",
		}},
		OffHost: backup.OffHost{Completed: true, CopiedAt: now},
		Restore: backup.RestoreEvidence{
			Isolated:    true,
			Outcome:     backup.RestoreOutcomeSucceeded,
			BackupSetID: bkSetID,
			CompletedAt: now.Add(-time.Minute),
		},
		Redgres: backup.RedgresIdentity{Version: "0.0.0-live-test", CompatibilityPolicyRevision: "1"},
	}
	manifestBytes, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(catalogDir, "current.json"), manifestBytes, 0o600); err != nil {
		t.Fatal(err)
	}

	// Tampering with the real dump after the manifest is written must fail
	// closed before PostgreSQL or the vault is mutated.
	h, cookie, csrf, _, _, _ := buildLiveHTTPServer(t, func(c *config.Config) {
		c.BackupCatalogDir = catalogDir
	})
	vconn := livePGConn(t, host, port, "database_console_vault", "postgres", livePGPassword(t, pgPassFile))
	var originalVaultToken string
	if err := vconn.QueryRow(ctx, "SELECT encrypted_password FROM public.project_credentials WHERE role_name = $1", bkOwner).Scan(&originalVaultToken); err != nil {
		t.Fatalf("vault row before tamper: %v", err)
	}
	tamperedBytes := append([]byte(nil), dumpBytes...)
	tamperedBytes[len(tamperedBytes)/2] ^= 0xff
	if err := os.WriteFile(artifactPath, tamperedBytes, 0o600); err != nil {
		t.Fatal(err)
	}

	rec := liveAuthed(t, h, http.MethodDelete, "/api/v1/postgres/databases/"+bkDB, cookie, csrf,
		`{"database_confirmation":"`+bkDB+`","owner_password":"`+liveOwnerPassword+`"}`)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("tampered backup drop status %d: %s", rec.Code, rec.Body.String())
	}
	var databaseExists bool
	if err := superConn.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM pg_database WHERE datname = $1)", bkDB).Scan(&databaseExists); err != nil {
		t.Fatalf("database check after denied drop: %v", err)
	}
	if !databaseExists {
		t.Fatal("database was dropped despite tampered backup")
	}
	var vaultTokenAfterDenial string
	if err := vconn.QueryRow(ctx, "SELECT encrypted_password FROM public.project_credentials WHERE role_name = $1", bkOwner).Scan(&vaultTokenAfterDenial); err != nil {
		t.Fatalf("vault row after denied drop: %v", err)
	}
	if vaultTokenAfterDenial != originalVaultToken {
		t.Fatal("vault credential changed despite denied drop")
	}

	// Restoring the exact bytes referenced by the manifest makes the same
	// checksummed backup eligible and allows the DROP to complete.
	if err := os.WriteFile(artifactPath, dumpBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	rec = liveAuthed(t, h, http.MethodDelete, "/api/v1/postgres/databases/"+bkDB, cookie, csrf,
		`{"database_confirmation":"`+bkDB+`","owner_password":"`+liveOwnerPassword+`"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("drop status %d: %s", rec.Code, rec.Body.String())
	}

	// Database gone and vault row removed.
	rec = liveAuthed(t, h, http.MethodGet, "/api/v1/postgres/databases", cookie, csrf, "")
	if strings.Contains(rec.Body.String(), bkDB) {
		t.Fatal("dropped database still listed")
	}
	var vaultCount int
	if err := vconn.QueryRow(ctx, "SELECT count(*)::int FROM public.project_credentials WHERE role_name = $1", bkOwner).Scan(&vaultCount); err != nil {
		t.Fatalf("vault check: %v", err)
	}
	if vaultCount != 0 {
		t.Fatalf("vault row count = %d want 0", vaultCount)
	}
}
