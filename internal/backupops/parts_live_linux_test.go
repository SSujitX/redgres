package backupops

import (
	"cmp"
	"context"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/SSujitX/redgres/internal/backup"
	"github.com/SSujitX/redgres/internal/backupwork"
	"github.com/SSujitX/redgres/internal/config"
	"github.com/SSujitX/redgres/internal/release"
)

// What one failure costs a backup (ADR-034), with a real PostgreSQL, a real Redis and a
// real disk that is too small. See docs/TESTING.md for the machine.

// partsHost has a small and a large database of a project. The second result makes one
// backup, with new sources as in the job: they collect what they see.
func partsHost(t *testing.T, redis ...redisSource) (*runner, func() error) {
	t.Helper()
	r, sql, out := liveBackup(t)
	fresh := *r.sources[0].(*postgresSource)
	r.offHost = copyNothing
	t.Cleanup(func() { t.Logf("%s", out) })
	drop := func() {
		sql("postgres", `DROP DATABASE IF EXISTS parts_small; DROP DATABASE IF EXISTS parts_large; DROP ROLE IF EXISTS parts;`)
	}
	drop()
	t.Cleanup(drop)
	sql("postgres", `
DO $$ BEGIN CREATE ROLE redgres_admin; EXCEPTION WHEN duplicate_object THEN END $$;
CREATE ROLE parts LOGIN; GRANT parts TO redgres_admin;
CREATE DATABASE parts_small OWNER parts; CREATE DATABASE parts_large OWNER parts;`)
	sql("parts_small", `SET ROLE parts; CREATE TABLE t AS SELECT generate_series(1, 100) AS id;`)
	sql("parts_large", `SET ROLE parts; CREATE TABLE t AS SELECT i AS id, repeat(md5(i::text), 30) AS v FROM generate_series(1, 100000) i;`)
	return r, func() error {
		postgres := fresh
		r.sources = []source{&postgres}
		for _, source := range redis {
			r.sources = append(r.sources, &source)
		}
		return r.run(t.Context())
	}
}

// opens says why the newest tested backup does not open the deletion of a database.
func opens(t *testing.T, r *runner, database string) string {
	t.Helper()
	manifest := loadCurrent(t, r)
	got := backup.EvaluateDropGate(backup.DropGateInput{Database: database, SystemIdentifier: manifest.Cluster.SystemIdentifier, Now: time.Now().UTC(), Manifest: manifest})
	if !got.Allowed {
		return got.Reason
	}
	if err := backup.VerifyPostgresDatabaseArtifact(t.Context(), r.catalogDir, manifest, database); err != nil {
		return err.Error()
	}
	return ""
}

func TestLiveSmallDiskForTheTest(t *testing.T) {
	r, run := partsHost(t)
	roomy := r.scratchRoot
	// 512 MiB for a new cluster and 256 MiB that stay free, beside twice the database.
	disk := func(size string) {
		t.Helper()
		dir, err := os.MkdirTemp("/var/tmp", "redgres-small-disk-")
		noError(t, err)
		noError(t, syscall.Mount("tmpfs", dir, "tmpfs", 0, "mode=0711,size="+size))
		t.Cleanup(func() { noError(t, errors.Join(syscall.Unmount(dir, 0), os.Remove(dir))) })
		r.scratchRoot = dir
	}

	disk("850m")
	noError(t, run())
	want := []backup.Gap{{Part: backup.PartDatabase, Name: "parts_large", Reason: backup.UntestedNoRoom}}
	status := loadStatus(t, r)
	if !slices.Equal(status.LastBackup.Untested, want) || len(status.LastBackup.FailedDatabases) != 0 || status.LastRestoreTest.Outcome != backup.OutcomeSucceeded {
		t.Errorf("the status says %s and %s", asText(status.LastBackup), asText(status.LastRestoreTest))
	}
	first := loadCurrent(t, r)
	if in := readInventory(t, r, first.BackupSetID); !slices.Equal(in.Untested, want) || len(in.Without) != 0 {
		t.Errorf("the inventory says %s, %s", asText(in.Untested), asText(in.Without))
	}
	if reason := opens(t, r, "parts_small"); reason != "" {
		t.Errorf("the small one was tested, but: %s", reason)
	}
	if reason := opens(t, r, "parts_large"); reason != "Backup has no matching PostgreSQL artifact." {
		t.Errorf("nobody tested the large one, but: %q", reason)
	}

	var deleted backupwork.DeletedList
	if err := readRecord(r.deletedFile, &deleted); err != nil || len(deleted.Since) != 0 {
		t.Errorf("both exist, but these count as deleted: %s, %v", asText(deleted.Since), err)
	}

	// No room for any of them: all is saved, and the one that was tested stays the evidence.
	disk("300m")
	noError(t, run())
	status = loadStatus(t, r)
	if want := []backup.Gap{{Part: backup.PartDatabases, Reason: backup.UntestedNoRoom}}; !slices.Equal(status.LastBackup.Untested, want) || status.LastRun.Outcome != backup.OutcomeSucceeded {
		t.Errorf("the status says %s and %s", asText(status.LastBackup), asText(status.LastRun))
	}
	if sets := setNames(t, r); len(sets) != 2 || loadCurrent(t, r).BackupSetID != first.BackupSetID || opens(t, r, "parts_small") != "" {
		t.Errorf("%d backups, and the evidence is %s", len(sets), loadCurrent(t, r).BackupSetID)
	}

	r.scratchRoot = roomy
	noError(t, run())
	if reason := opens(t, r, "parts_large"); reason != "" || len(loadStatus(t, r).LastBackup.Untested) != 0 {
		t.Errorf("with room again: %s", reason)
	}
}

// partsRedis is the Redis of the full installation as far as a backup looks at it. It
// listens on this machine, or, when these tests run in a container themselves, in the
// network that REDGRES_TEST_REDIS_NETWORK names.
func partsRedis(t *testing.T) (config.Config, func(args ...string) string) {
	t.Helper()
	requireDocker(t)
	const port = "6380"
	run := func(args ...string) string {
		t.Helper()
		out, err := docker(context.WithoutCancel(t.Context()), nil, args...)
		if err != nil {
			t.Fatalf("docker %s: %v", args[0], err)
		}
		return strings.TrimSpace(out)
	}
	if out := run("ps", "-a", "-q", "--filter=name=^/"+redisContainer+"$"); out != "" {
		t.Fatalf("there is a container %s already", redisContainer)
	}
	t.Cleanup(func() { run("rm", "-f", "-v", redisContainer) })
	// Without the start script of the image, which gives Redis an account of its own: nobody but root may listen here.
	run("run", "-d", "--entrypoint=redis-server", "--name="+redisContainer, "--network="+cmp.Or(os.Getenv("REDGRES_TEST_REDIS_NETWORK"), "host"), cmp.Or(os.Getenv("REDGRES_TEST_NEW_REDIS"), release.RedisImage(release.NewestRedis)),
		"--bind", "127.0.0.1", "--port", port, "--dir", "/data", "--save", "")
	address := filepath.Join(t.TempDir(), "redis.url")
	noError(t, os.WriteFile(address, []byte("redis://127.0.0.1:"+port+"\n"), 0o600))
	cli := func(args ...string) string {
		t.Helper()
		return run(append([]string{"exec", redisContainer, "redis-cli", "-e", "-p", port}, args...)...)
	}
	return config.Config{RedisAdminURLFile: address}, cli
}

func TestLiveBackupOutlastsRedis(t *testing.T) {
	cfg, cli := partsRedis(t)
	r, run := partsHost(t, redisSource{cfg: cfg})
	control := func(args ...string) {
		t.Helper()
		if out, err := exec.Command(dockerBinary, append(args, redisContainer)...).CombinedOutput(); err != nil {
			t.Fatalf("docker %s: %v %s", args[0], err, out)
		}
	}
	answers := func() {
		t.Helper()
		for range 100 {
			if exec.Command(dockerBinary, "exec", redisContainer, "redis-cli", "-p", "6380", "ping").Run() == nil {
				return
			}
			time.Sleep(100 * time.Millisecond)
		}
		t.Fatal("Redis does not answer")
	}
	complete := func(when string) {
		t.Helper()
		answers()
		noError(t, run())
		set := loadCurrent(t, r).BackupSetID
		if in := readInventory(t, r, set); len(in.Without) != 0 || len(in.Untested) != 0 || in.RedisData.Keys != 300 {
			t.Fatalf("%s: %d keys, without %s, not tested %s", when, in.RedisData.Keys, asText(in.Without), asText(in.Untested))
		}
	}
	var saved int // databases, in one that has everything
	// without makes a backup that Redis cannot be in, and looks at everything that says so.
	without := func(when, code string) {
		t.Helper()
		before := loadCurrent(t, r).BackupSetID
		started := time.Now()
		err := run()
		t.Logf("%s: %v, after %s", when, err, time.Since(started).Round(time.Second))
		wantFailure(t, r, err, code)
		manifest, want := loadCurrent(t, r), []backup.Gap{{Part: backup.PartRedis, Reason: code}}
		if manifest.BackupSetID == before {
			t.Fatalf("%s: the databases are not in the newest backup", when)
		}
		status := loadStatus(t, r)
		if !slices.Equal(status.LastBackup.Without, want) || status.LastBackup.DatabaseCount != saved || status.LastRestoreTest.Outcome != backup.OutcomeSucceeded || !status.OffHost.Completed {
			t.Errorf("%s: the status says %s, %s", when, asText(status.LastBackup), asText(status.LastRestoreTest))
		}
		if in := readInventory(t, r, manifest.BackupSetID); !slices.Equal(in.Without, want) || len(in.Databases) != 2 {
			t.Errorf("%s: the inventory is without %s", when, asText(in.Without))
		}
		for _, name := range []string{"redis.rdb", "redis-users.acl"} {
			if _, err := os.Lstat(filepath.Join(r.catalogDir, setsName, manifest.BackupSetID, name)); !errors.Is(err, fs.ErrNotExist) {
				t.Errorf("%s: %s is there: %v", when, name, err)
			}
		}
		for _, name := range []string{"parts_small", "parts_large"} {
			if reason := opens(t, r, name); reason != "" {
				t.Errorf("%s: %s is saved and tested, but: %s", when, name, reason)
			}
		}
	}

	answers()
	cli("EVAL", "for i = 1, 300 do redis.call('SET', 'k' .. i, string.rep('x', 1000)) end", "0")
	cli("BGSAVE")
	complete("Redis runs")
	saved = loadStatus(t, r).LastBackup.DatabaseCount

	control("stop")
	without("Redis is stopped", backup.FailureRedisUnavailable)
	control("start")
	complete("it runs again")

	control("pause")
	without("Redis does not answer", backup.FailureRedisUnavailable)
	control("unpause")

	// It takes 15 seconds to write its file, and is killed while it does.
	cli("CONFIG", "SET", "rdb-key-save-delay", "50000")
	killed := make(chan error, 1)
	go func() {
		for range 600 {
			out, err := exec.Command(dockerBinary, "exec", redisContainer, "redis-cli", "-p", "6380", "INFO", "persistence").Output()
			if err == nil && strings.Contains(string(out), "rdb_bgsave_in_progress:1") {
				killed <- exec.Command(dockerBinary, "kill", redisContainer).Run()
				return
			}
			time.Sleep(100 * time.Millisecond)
		}
		killed <- errors.New("it never began to save")
	}()
	without("Redis is killed while it saves", backup.FailureRedisBackup)
	noError(t, <-killed)
	control("start")
	complete("after the kill")
}
