package postgresadmin

import (
	"context"
	"errors"
	"testing"

	"github.com/SSujitX/redgres/internal/operations"
)

func lockedFixture(t *testing.T) (*MemoryCatalog, *Service, operations.Store) {
	t.Helper()
	cat := &MemoryCatalog{
		Rows:      []CatalogRow{eligibleDuplicateRow("project_a", "app_project_a"), eligibleDuplicateRow("other", "app_other")},
		Tables:    map[string][]TableItem{"project_a": {{Schema: "public", Name: "items"}}},
		TableData: map[string]MemoryTable{"project_a.public.items": {Columns: []string{"id"}, PrimaryKey: []string{"id"}}},
	}
	svc := duplicateService(t, cat, createVaultKey(t))
	store := newDuplicateStore(t)
	svc.UseOperationLocks(store)
	return cat, svc, store
}

func mutationsOnProjectA(svc *Service) map[string]func() error {
	ctx := context.Background()
	return map[string]func() error{
		"drop":     func() error { _, err := svc.Drop(ctx, "project_a"); return err },
		"truncate": func() error { _, err := svc.Truncate(ctx, "project_a"); return err },
		"rows": func() error {
			_, err := svc.DeleteRows(ctx, "project_a", "public", "items", []any{"1"})
			return err
		},
		"rotate":          func() error { _, err := svc.Rotate(ctx, "project_a"); return err },
		"create database": func() error { _, err := svc.Create(ctx, "project_a_copy", "app_new"); return err },
		"create role":     func() error { _, err := svc.Create(ctx, "new_db", "app_project_a_copy"); return err },
	}
}

func TestMutationsRespectDurableOperationLocks(t *testing.T) {
	cat, svc, store := lockedFixture(t)
	op := insertQueuedDuplicateOp(t, store, "project_a", "project_a_copy", "app_project_a_copy")
	check := func(state string) {
		t.Helper()
		for name, run := range mutationsOnProjectA(svc) {
			var inProgress DuplicateInProgress
			if err := run(); !errors.As(err, &inProgress) || !errors.Is(err, ErrOperationInProgress) {
				t.Fatalf("%s while %s: %v", name, state, err)
			}
		}
		if cat.DropCalls+cat.TerminateCalls+cat.TruncateCalls+cat.DeleteRowsCalls+cat.AlterRolePasswordCalls+cat.CreateRoleCalls != 0 {
			t.Fatalf("SQL ran while %s", state)
		}
	}
	check("queued")
	step := func(from, to operations.Status, keep bool) {
		t.Helper()
		if err := store.Transition(context.Background(), op.ID, operations.Transition{From: from, To: to, KeepLocks: keep}); err != nil {
			t.Fatal(err)
		}
	}
	step(operations.StatusQueued, operations.StatusRunning, false)
	check("running")
	step(operations.StatusRunning, operations.StatusCompensating, false)
	check("compensating")
	step(operations.StatusCompensating, operations.StatusIndeterminate, true)
	check("indeterminate")
	if _, err := svc.Rotate(context.Background(), "other"); err != nil {
		t.Fatalf("unrelated database must stay usable: %v", err)
	}
	step(operations.StatusIndeterminate, operations.StatusFailed, false)
	if _, err := svc.Truncate(context.Background(), "project_a"); err != nil {
		t.Fatalf("after release: %v", err)
	}
}

func TestDuplicateWorkerIsNotBlockedByItsOwnLocks(t *testing.T) {
	_, svc, store := lockedFixture(t)
	op := insertQueuedDuplicateOp(t, store, "project_a", "project_a_copy", "app_project_a_copy")
	if err := RunQueuedDuplicates(context.Background(), store, svc, nil); err != nil {
		t.Fatal(err)
	}
	got, err := store.Get(context.Background(), op.ID)
	if err != nil || got.Status != operations.StatusSucceeded {
		t.Fatalf("operation = %+v %v", got, err)
	}
}

func TestMutationsFailClosedWhenLocksCannotBeRead(t *testing.T) {
	cat, svc, _ := lockedFixture(t)
	svc.UseOperationLocks(brokenLocks{})
	for name, run := range mutationsOnProjectA(svc) {
		if err := run(); !errors.Is(err, ErrUnavailable) {
			t.Fatalf("%s: %v", name, err)
		}
	}
	if cat.DropCalls+cat.TruncateCalls+cat.DeleteRowsCalls+cat.AlterRolePasswordCalls+cat.CreateRoleCalls != 0 {
		t.Fatal("SQL ran without a lock check")
	}
}

type brokenLocks struct{}

func (brokenLocks) LockHeld(context.Context, []operations.ResourceLock) (bool, error) {
	return false, errors.New("sqlite down")
}

// The other direction: a running mutation must stop the enqueue, for the source,
// the copy name, and the new role.
func TestEnqueueDuplicateRefusesDuringMutation(t *testing.T) {
	enqueue := func(svc *Service) (bool, error) {
		inserted := false
		err := svc.EnqueueDuplicate(context.Background(), "project_a", "project_a_copy", "app_project_a_copy", func(context.Context) error {
			inserted = true
			return nil
		})
		return inserted, err
	}
	for name, tc := range map[string]struct {
		by   mutation
		held []resource
		want error
	}{
		"drop source":     {mutationDrop, []resource{databaseResource("project_a")}, DropInProgress{}},
		"truncate source": {mutationTruncate, []resource{databaseResource("project_a")}, TruncateInProgress{}},
		"row delete":      {mutationRowDelete, []resource{sharedDatabaseResource("project_a")}, MutationInProgress{}},
		"rotate source":   {mutationRotate, []resource{roleResource("app_project_a"), sharedDatabaseResource("project_a")}, ErrOperationInProgress},
		"create copy":     {mutationCreate, []resource{databaseResource("project_a_copy"), roleResource("x")}, MutationInProgress{}},
		"create role":     {mutationCreate, []resource{databaseResource("x"), roleResource("app_project_a_copy")}, MutationInProgress{}},
	} {
		t.Run(name, func(t *testing.T) {
			_, svc, _ := lockedFixture(t)
			unlock, err := svc.lock(context.Background(), tc.by, tc.held...)
			if err != nil {
				t.Fatal(err)
			}
			if inserted, err := enqueue(svc); inserted || err != tc.want {
				t.Fatalf("enqueue = %v %v", inserted, err)
			}
			unlock()
			if inserted, err := enqueue(svc); !inserted || err != nil {
				t.Fatalf("enqueue after unlock = %v %v", inserted, err)
			}
		})
	}
}

func TestSharedDatabaseLocks(t *testing.T) {
	_, svc, _ := lockedFixture(t)
	ctx := context.Background()
	first, err := svc.lock(ctx, mutationRowDelete, sharedDatabaseResource("project_a"))
	if err != nil {
		t.Fatal(err)
	}
	second, err := svc.lock(ctx, mutationRowDelete, sharedDatabaseResource("project_a"))
	if err != nil {
		t.Fatalf("two row deletes must be allowed: %v", err)
	}
	first()
	if _, err := svc.lock(ctx, mutationDrop, databaseResource("project_a")); !errors.Is(err, ErrOperationInProgress) {
		t.Fatalf("drop during the remaining row delete: %v", err)
	}
	second()
	if _, err := svc.Drop(ctx, "project_a"); err != nil {
		t.Fatalf("drop after both: %v", err)
	}
}

// A rotation on another database of the same owner must not revive the vault
// row of a role that the drop removes.
func TestDropHoldsOwnerRole(t *testing.T) {
	_, svc, _ := lockedFixture(t)
	unlock, err := svc.lock(context.Background(), mutationRotate, roleResource("app_project_a"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Drop(context.Background(), "project_a"); !errors.Is(err, ErrOperationInProgress) {
		t.Fatalf("drop during owner rotation: %v", err)
	}
	unlock()
	if _, err := svc.Drop(context.Background(), "project_a"); err != nil {
		t.Fatalf("a refused drop must release the database: %v", err)
	}
}
