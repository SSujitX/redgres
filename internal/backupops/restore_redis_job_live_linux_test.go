package backupops

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SSujitX/redgres/internal/backup"
	"github.com/SSujitX/redgres/internal/backupwork"
)

// liveRedisJob is a server with a Redis of its own and without PostgreSQL. It needs what
// the tests of the restore job and those of Redis need, see docs/TESTING.md.
func liveRedisJob(t *testing.T) (*liveHost, *liveRedis) {
	t.Helper()
	requireDocker(t)
	requireRestoreHost(t)
	tuneLive()
	live := newLiveRedis(t, redis812)
	h := &liveHost{t: t, cfg: live.cfg, redis: live.container}
	h.cfg.BackupCatalogDir = liveCatalog
	var err error
	if h.app, err = lookupAccount(appOSUser); err != nil {
		t.Fatal(err)
	}
	h.empty()
	return h, live
}

// redisBackup saves what Redis holds, as the job for backups does.
func (h *liveHost) redisBackup(live *liveRedis) string {
	h.t.Helper()
	must := func(err error) {
		h.t.Helper()
		if err != nil {
			h.t.Fatal(err)
		}
	}
	dump := live.dumpTo(filepath.Join(h.t.TempDir(), "dump"))
	catalog, err := openCatalog(liveCatalog, h.app)
	must(err)
	defer catalog.close()
	set, err := catalog.newSet()
	must(err)
	defer set.close()
	artifact, err := set.add(h.t.Context(), backup.ArtifactKindRedisRDB, "redis", redisDumpName, func(_ context.Context, to *os.File) error {
		_, err := to.ReadFrom(dump)
		return err
	})
	must(err)
	set.shared = append(set.shared, artifact.Path)
	set.manifest.CompletedAt = backupAt
	set.manifest.Cluster = backup.ClusterIdentity{SystemIdentifier: "1"}
	must(set.writeManifest())
	must(set.place())
	must(set.handOver())
	return set.id
}

func redisOf(backup string) backupwork.Request {
	return request(backupwork.Restore, func(r *backupwork.Request) {
		r.Backup, r.What, r.Way = backup, backupwork.WhatRedis, backupwork.Replace
	})
}

func keptRequest(action backupwork.Action, id string) backupwork.Request {
	return request(action, func(r *backupwork.Request) { r.Kept = id })
}

func TestLiveRestoreJobOfRedis(t *testing.T) {
	h, live := liveRedisJob(t)
	live.do("SET v backup", "SET more 1")
	id := h.redisBackup(live)
	live.do("FLUSHALL", "SET v live")

	run := h.do(redisOf(id))
	wantRun(t, run, "")
	k := h.kept()
	if live.do("GET v") != "backup" || run.Keys != 2 || run.Kept != keptRedis || !run.BackupAt.Equal(backupAt) ||
		len(k) != 1 || k[0].State != backupwork.Before || k[0].Keys != 1 || k[0].Bytes == 0 || !k[0].PresentAt.Equal(backupAt) {
		t.Fatalf("the run says %+v, kept %+v", run, k)
	}

	run = h.do(keptRequest(backupwork.Exchange, k[0].ID))
	wantRun(t, run, "")
	old := k[0].ID
	k = h.kept()
	if live.do("GET v") != "live" || run.Keys != 1 || len(k) != 1 || k[0].ID == old || k[0].State != backupwork.Copy || k[0].Keys != 2 || !k[0].StateAt.Equal(backupAt) || !k[0].PresentAt.IsZero() {
		t.Fatalf("the run says %+v, kept %+v", run, k)
	}
	wantRun(t, h.do(keptRequest(backupwork.Exchange, old)), backupwork.FailedKept)

	wantRun(t, h.do(keptRequest(backupwork.Forget, k[0].ID)), "")
	if live.do("GET v") != "live" || len(h.kept()) != 0 || strings.Contains(live.files(), old) {
		t.Fatalf("kept %+v, files %s", h.kept(), live.files())
	}

	for range backupwork.MaxKept {
		wantRun(t, h.do(redisOf(id)), "")
	}
	wantRun(t, h.do(redisOf(id)), backupwork.FailedTooMany)

	// Somebody deletes the kept data by hand.
	k = h.kept()
	live.docker(nil, "exec", live.container, "rm", "-rf", "/data/"+k[1].ID)
	wantRun(t, h.do(keptRequest(backupwork.Exchange, k[1].ID)), backupwork.FailedKept)
	if len(h.kept()) != backupwork.MaxKept-1 {
		t.Errorf("kept %+v", h.kept())
	}
	// Redis cannot read its own files any more, and then comes back from the backup. An
	// exchange with what was there leaves the present data alone.
	wantRun(t, h.do(keptRequest(backupwork.Forget, h.kept()[0].ID)), "")
	live.docker(nil, "exec", live.container, "sh", "-c", "printf broken >/data/appendonlydir/"+redisBase)
	live.docker(nil, "restart", live.container)
	run = h.do(redisOf(id))
	wantRun(t, run, "")
	k = h.kept()
	broken := k[len(k)-1]
	if live.do("GET v") != "backup" || run.Keys != 2 || len(k) != backupwork.MaxKept-1 || broken.Keys != 0 || broken.Bytes == 0 {
		t.Fatalf("the run says %+v, kept %+v", run, k)
	}
	wantRun(t, h.do(keptRequest(backupwork.Exchange, broken.ID)), backupwork.FailedRedis)
	if live.do("GET v") != "backup" || len(h.kept()) != backupwork.MaxKept-1 {
		t.Fatalf("kept %+v", h.kept())
	}

	path := filepath.Join(liveCatalog, setsName, id, redisDumpName)
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, raw[:len(raw)-1], 0o600); err != nil {
		t.Fatal(err)
	}
	wantRun(t, h.do(redisOf(id)), backupwork.FailedDamaged)
}

// TestLiveRestoreJobOfRedisCutOffAnywhere kills the job after each of its steps. What
// Redis does within one of them is cut off in TestLiveRedisSurvivesAKill.
func TestLiveRestoreJobOfRedisCutOffAnywhere(t *testing.T) {
	h, live := liveRedisJob(t)
	live.do("SET v backup")
	id := h.redisBackup(live)
	empty := func() {
		for _, k := range h.kept() {
			wantRun(t, h.do(keptRequest(backupwork.Forget, k.ID)), "")
		}
		live.do("SET v live")
	}
	for _, tc := range []struct {
		name                                 string
		prepare                              func() backupwork.Request
		undone, done, keptUndone, keptFinish string
	}{
		{"replace", func() backupwork.Request { empty(); return redisOf(id) }, "live", "backup", "", "before"},
		{"undo", func() backupwork.Request {
			empty()
			wantRun(t, h.do(redisOf(id)), "")
			return keptRequest(backupwork.Exchange, h.kept()[0].ID)
		}, "backup", "live", "before", "copy"},
		{"forget", func() backupwork.Request {
			empty()
			wantRun(t, h.do(redisOf(id)), "")
			return keptRequest(backupwork.Forget, h.kept()[0].ID)
		}, "backup", "backup", "before", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h.eachCut(tc.prepare, func(cut string, finished bool, out string) {
				want, wantKept := tc.undone, tc.keptUndone
				if finished {
					want, wantKept = tc.done, tc.keptFinish
				}
				kept, folders := "", 0
				for _, k := range h.kept() {
					kept = string(k.State)
				}
				for _, name := range strings.Fields(live.files()) {
					if backupwork.ValidID(name) {
						folders++
					}
				}
				if sees := live.do("GET v"); sees != want || kept != wantKept || folders != len(h.kept()) {
					t.Fatalf("%s: Redis holds %q, kept is %q, %d folders\n%s", cut, sees, kept, folders, out)
				}
			})
		})
	}
}
