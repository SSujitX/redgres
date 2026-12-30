package main

import (
	"bytes"
	"errors"
	"log/slog"
	"path/filepath"
	"testing"
	"time"

	"github.com/SSujitX/redgres/internal/audit"
	"github.com/SSujitX/redgres/internal/config"
	"github.com/SSujitX/redgres/internal/database"
	"github.com/SSujitX/redgres/internal/operations"
	"github.com/SSujitX/redgres/internal/postgresadmin"
	"github.com/SSujitX/redgres/migrations"
)

// A copy that the last console left in the middle is settled as soon as PostgreSQL answers,
// before a new one starts, and an outage neither gives it up nor fills the log. A database
// that was half made is finished then.
func TestCopiesWaitForPostgres(t *testing.T) {
	db := openState(t, filepath.Join(t.TempDir(), "state.db"))
	if err := database.Migrate(db, migrations.FS); err != nil {
		t.Fatal(err)
	}
	store := operations.NewStore(db)
	half, next := "11111111111111111111111111111111", "22222222222222222222222222222222"
	for id, target := range map[string]string{half: "half", next: "next"} {
		if err := store.InsertQueued(t.Context(), operations.Operation{
			ID: id, Action: operations.ActionDuplicate, Actor: "owner", AcceptedRequestID: id, Target: target,
			Result: &operations.DuplicateResult{Database: target, Owner: target + "_role", Source: "shop"},
		}, []operations.ResourceLock{{Kind: operations.ResourceDatabase, Name: target}}); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.Transition(t.Context(), half, operations.Transition{From: operations.StatusQueued, To: operations.StatusRunning, Phase: operations.PhaseCloning}); err != nil {
		t.Fatal(err)
	}
	status := func(id string) operations.Status {
		t.Helper()
		op, err := store.Get(t.Context(), id)
		if err != nil {
			t.Fatal(err)
		}
		return op.Status
	}
	held := func(name string) bool {
		t.Helper()
		held, err := store.LockHeld(t.Context(), []operations.ResourceLock{{Kind: operations.ResourceDatabase, Name: name}})
		if err != nil {
			t.Fatal(err)
		}
		return held
	}

	catalog := &postgresadmin.MemoryCatalog{
		PingErr:  errors.New("connection refused"),
		HalfMade: []postgresadmin.ProjectDatabase{{Database: "blog", Owner: "app_blog"}},
	}
	var log bytes.Buffer
	worker := &duplicateWorker{store: store, audit: audit.Store{DB: db}, pg: postgresadmin.NewService(catalog, postgresadmin.NewPolicy(config.Config{})),
		log: slog.New(slog.NewTextHandler(&log, nil))}
	now := time.Now()
	for range 50 {
		worker.tick(t.Context(), now)
		now = now.Add(time.Hour)
	}
	if status(half) != operations.StatusRunning || status(next) != operations.StatusQueued || !held("half") || len(catalog.HalfMade) != 1 || log.Len() != 0 {
		t.Fatalf("while PostgreSQL is away: %s, %s, held %v, log %q", status(half), status(next), held("half"), log.String())
	}

	catalog.PingErr = nil
	worker.tick(t.Context(), now.Add(answerInterval))
	if status(half) != operations.StatusFailed || held("half") {
		t.Fatalf("the old copy is %s, held %v", status(half), held("half"))
	}
	if status(next) == operations.StatusQueued {
		t.Fatal("the next copy did not start")
	}
	var made int
	if err := db.QueryRow("SELECT count(*) FROM audit_events WHERE action = 'postgres.database.create' AND target = 'blog' AND outcome = 'success'").Scan(&made); err != nil || made != 1 || len(catalog.HalfMade) != 0 {
		t.Fatalf("the database that was half made: %v, %d events, %v", catalog.HalfMade, made, err)
	}
}
