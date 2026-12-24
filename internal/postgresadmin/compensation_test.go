package postgresadmin

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/SSujitX/redgres/internal/config"
	"github.com/SSujitX/redgres/internal/operations"
)

// A lost reply after the server applied the statement used to leave the role or
// database behind, because the created flag stayed false.
func TestCreateCompensatesLostReplies(t *testing.T) {
	for name, tc := range map[string]struct {
		cat     MemoryCatalog
		dropped []string
	}{
		"role":     {cat: MemoryCatalog{CreateRoleLost: true}},
		"database": {cat: MemoryCatalog{CreateDatabaseLost: true}, dropped: []string{"project_a"}},
	} {
		t.Run(name, func(t *testing.T) {
			cat := tc.cat
			svc := createService(t, &cat, config.Config{}, createVaultKey(t))
			if _, err := svc.Create(context.Background(), "project_a", "app_project_a"); !errors.Is(err, ErrUnavailable) {
				t.Fatalf("err = %v", err)
			}
			if !reflect.DeepEqual(cat.DroppedDatabases, tc.dropped) {
				t.Fatalf("dropped databases = %v", cat.DroppedDatabases)
			}
			if !reflect.DeepEqual(cat.DroppedRoles, []string{"app_project_a"}) {
				t.Fatalf("dropped roles = %v", cat.DroppedRoles)
			}
		})
	}
}

func TestWorkerCompensatesLostReplies(t *testing.T) {
	for name, cat := range map[string]*MemoryCatalog{
		"role":     {CreateRoleLost: true},
		"database": {CreateDatabaseLost: true},
	} {
		t.Run(name, func(t *testing.T) {
			cat.Rows = []CatalogRow{eligibleDuplicateRow("project_a", "app_project_a")}
			store := newDuplicateStore(t)
			svc := duplicateService(t, cat, createVaultKey(t))
			op := insertQueuedDuplicateOp(t, store, "project_a", "project_a_copy", "app_project_a_copy")
			if err := RunQueuedDuplicates(context.Background(), store, svc, nil); err != nil {
				t.Fatal(err)
			}
			got, err := store.Get(context.Background(), op.ID)
			if err != nil || got.Status != operations.StatusFailed {
				t.Fatalf("operation = %+v %v", got, err)
			}
			if exists, _ := cat.RoleExists(context.Background(), "app_project_a_copy"); exists {
				t.Fatal("role leaked")
			}
			if exists, _ := cat.DatabaseExists(context.Background(), "project_a_copy"); exists && cat.DropDatabaseCalls == 0 {
				t.Fatal("database leaked")
			}
		})
	}
}

// Somebody else's database with the requested name appears while the operation
// runs. Neither create nor duplicate may drop it.
func TestCompensationKeepsForeignDatabase(t *testing.T) {
	cat := &MemoryCatalog{CreateDatabaseErr: Conflict{Field: conflictFieldDatabase}}
	svc := createService(t, cat, config.Config{}, createVaultKey(t))
	cat.Rows = []CatalogRow{projectRow("elsewhere", "somebody")}
	if _, err := svc.Create(context.Background(), "project_a", "app_project_a"); !errors.Is(err, ErrConflict) {
		t.Fatalf("err = %v", err)
	}
	if len(cat.DroppedDatabases) != 0 || !reflect.DeepEqual(cat.DroppedRoles, []string{"app_project_a"}) {
		t.Fatalf("dropped = %v %v", cat.DroppedDatabases, cat.DroppedRoles)
	}

	cat = &MemoryCatalog{
		Rows:         []CatalogRow{projectRow("project_a", "somebody")},
		CreatedRoles: []string{"app_project_a"},
		RoleMarkers:  map[string]string{"app_project_a": "redgres create 1"},
	}
	svc = createService(t, cat, config.Config{}, createVaultKey(t))
	if err := svc.removeCreated(context.Background(), "project_a", "app_project_a", "redgres create 1", true); err != nil {
		t.Fatal(err)
	}
	if len(cat.DroppedDatabases) != 0 {
		t.Fatalf("dropped a database of another owner: %v", cat.DroppedDatabases)
	}
}

func TestCompensationGetsItsOwnTime(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	cctx, stop := detached(ctx, createCompensateTimeout)
	defer stop()
	deadline, ok := cctx.Deadline()
	if !ok || time.Until(deadline) < createCompensateTimeout-time.Second {
		t.Fatalf("compensation inherited the nearly expired request deadline: %v", time.Until(deadline))
	}
	cancel()
	if cctx.Err() != nil {
		t.Fatal("compensation must survive cancellation")
	}
}

func TestDuplicatePhasesPrecedeTheirWork(t *testing.T) {
	cat := &MemoryCatalog{Rows: []CatalogRow{eligibleDuplicateRow("project_a", "app_project_a")}}
	svc := duplicateService(t, cat, createVaultKey(t))
	var seen []operations.Phase
	_, err := svc.cloneDatabase(context.Background(), "project_a", "project_a_copy", "app_project_a_copy", "redgres duplicate 1", func(_ context.Context, phase operations.Phase) error {
		seen = append(seen, phase)
		switch phase {
		case operations.PhaseTransferringOwnership:
			if cat.CreateDatabaseTemplateCalls != 1 || cat.TransferCalls != 0 {
				t.Fatal("transferring_ownership must start after the clone and before the transfer")
			}
		case operations.PhaseVaulting:
			if cat.TransferCalls != 1 || cat.SnapshotCalls != 3 || cat.InsertCalls != 0 {
				t.Fatal("vaulting must start after the final source check and before the vault row")
			}
		}
		return nil
	})
	if err != nil || !reflect.DeepEqual(seen, []operations.Phase{operations.PhaseTransferringOwnership, operations.PhaseVaulting}) {
		t.Fatalf("phases = %v %v", seen, err)
	}
}

func TestDuplicateStopsWhenPhaseCannotBeStored(t *testing.T) {
	cat := &MemoryCatalog{Rows: []CatalogRow{eligibleDuplicateRow("project_a", "app_project_a")}}
	svc := duplicateService(t, cat, createVaultKey(t))
	_, err := svc.cloneDatabase(context.Background(), "project_a", "project_a_copy", "app_project_a_copy", "redgres duplicate 1", func(context.Context, operations.Phase) error {
		return errors.New("sqlite down")
	})
	if !errors.Is(err, ErrUnavailable) || cat.TransferCalls != 0 || cat.InsertCalls != 0 {
		t.Fatalf("err = %v transfer=%d insert=%d", err, cat.TransferCalls, cat.InsertCalls)
	}
}

// A process death between DROP DATABASE and the role or vault cleanup leaves one
// of these states. Creating the same name again clears it.
func TestCreateClearsLeftoversOfInterruptedDrop(t *testing.T) {
	for name, tc := range map[string]struct {
		cat      MemoryCatalog
		wantRole bool
	}{
		"role and vault row":  {MemoryCatalog{ExistingRoles: []string{"app_project_a"}, SavedRoles: []string{"app_project_a"}}, true},
		"vault row":           {MemoryCatalog{SavedRoles: []string{"app_project_a"}}, false},
		"role made by us":     {MemoryCatalog{ExistingRoles: []string{"app_project_a"}, RoleMarkers: map[string]string{"app_project_a": "redgres create 1"}}, true},
		"no leftover to drop": {MemoryCatalog{}, false},
	} {
		t.Run(name, func(t *testing.T) {
			cat := tc.cat
			svc := createService(t, &cat, config.Config{}, createVaultKey(t))
			if _, err := svc.Create(context.Background(), "project_a", "app_project_a"); err != nil {
				t.Fatal(err)
			}
			if (cat.DropRoleCalls == 1) != tc.wantRole || cat.CreateRoleCalls != 1 || cat.InsertCalls != 1 {
				t.Fatalf("drop role=%d create=%d insert=%d", cat.DropRoleCalls, cat.CreateRoleCalls, cat.InsertCalls)
			}
		})
	}
}

func TestCreateKeepsRolesItCannotProve(t *testing.T) {
	for name, cat := range map[string]*MemoryCatalog{
		"unknown role":       {ExistingRoles: []string{"app_project_a"}},
		"role in use":        {ExistingRoles: []string{"app_project_a"}, SavedRoles: []string{"app_project_a"}, RoleInUse: true},
		"role owns database": {Rows: []CatalogRow{projectRow("other", "app_project_a")}, SavedRoles: []string{"app_project_a"}},
	} {
		t.Run(name, func(t *testing.T) {
			svc := createService(t, cat, config.Config{}, createVaultKey(t))
			_, err := svc.Create(context.Background(), "project_a", "app_project_a")
			var conflict Conflict
			if !errors.As(err, &conflict) || conflict.Field != conflictFieldOwner {
				t.Fatalf("err = %v", err)
			}
			if cat.DropRoleCalls != 0 || cat.DeleteCredentialCalls != 0 || cat.CreateRoleCalls != 0 {
				t.Fatal("changed a role it cannot prove")
			}
		})
	}
}

// contextCatalog cancels the request at a chosen point and records the state of
// the context each later step receives.
type contextCatalog struct {
	*MemoryCatalog
	cancel context.CancelFunc
	errs   map[string]error
}

func (c *contextCatalog) AlterRolePassword(ctx context.Context, owner, password string) error {
	defer c.cancel()
	return c.MemoryCatalog.AlterRolePassword(ctx, owner, password)
}

func (c *contextCatalog) UpsertCredential(ctx context.Context, role, encrypted string) error {
	c.errs["vault"] = ctx.Err()
	return c.MemoryCatalog.UpsertCredential(ctx, role, encrypted)
}

func (c *contextCatalog) DropDatabase(ctx context.Context, database string) error {
	defer c.cancel()
	c.errs["drop"] = ctx.Err()
	return c.MemoryCatalog.DropDatabase(ctx, database)
}

func (c *contextCatalog) DropRole(ctx context.Context, owner string) error {
	c.errs["role"] = ctx.Err()
	return c.MemoryCatalog.DropRole(ctx, owner)
}

func TestCanceledRequestDoesNotSplitRotateOrDrop(t *testing.T) {
	policy := NewPolicy(config.Config{PostgresDatabase: "postgres", PostgresUser: "redgres_console"})
	ctx, cancel := context.WithCancel(context.Background())
	cat := &contextCatalog{&MemoryCatalog{Rows: []CatalogRow{eligibleRotateRow("project_a", "app_project_a")}}, cancel, map[string]error{}}
	svc := NewServiceWithVaultKey(cat, policy, createVaultKey(t))
	if _, err := svc.Rotate(ctx, "project_a"); err != nil || cat.errs["vault"] != nil {
		t.Fatalf("rotate = %v vault context = %v", err, cat.errs["vault"])
	}

	ctx, cancel = context.WithCancel(context.Background())
	cat.cancel = cancel
	result, err := svc.Drop(ctx, "project_a")
	if err != nil || result.DroppedRole != "app_project_a" || cat.errs["drop"] != nil || cat.errs["role"] != nil {
		t.Fatalf("drop = %+v %v contexts = %v", result, err, cat.errs)
	}
}

func TestExpiredPreconditionLeavesDatabaseUntouched(t *testing.T) {
	cat := dropCatalog()
	svc := NewService(cat, NewPolicy(config.Config{}))
	ctx, cancel := context.WithCancel(context.Background())
	_, err := svc.DropAfterValidation(ctx, "project_a", func(context.Context) error {
		cancel()
		return nil
	})
	if !errors.Is(err, ErrUnavailable) || cat.DropCalls != 0 {
		t.Fatalf("err = %v drops = %d", err, cat.DropCalls)
	}
}

func TestTruncateSkipsExtensionTables(t *testing.T) {
	cat := truncateCatalog()
	cat.Tables["project_a"] = append(cat.Tables["project_a"], TableItem{Schema: "public", Name: "spatial_ref_sys", Extension: true})
	svc := signedIn(cat, NewPolicy(config.Config{}))
	got, err := svc.Truncate(context.Background(), "project_a")
	if err != nil || got.Truncated != 2 || got.TotalTables != 2 {
		t.Fatalf("got = %+v %v", got, err)
	}
	for _, item := range cat.LastTruncateTables {
		if item.Extension {
			t.Fatalf("truncated %+v", item)
		}
	}
	tables, err := svc.Tables(context.Background(), "project_a")
	if err != nil || len(tables.Tables) != 3 {
		t.Fatalf("extension tables must stay visible: %+v %v", tables, err)
	}
}

func TestReadsAreBounded(t *testing.T) {
	cat := &deadlineCatalog{MemoryCatalog: itemsCatalog()}
	svc := NewServiceWithVaultKey(cat, NewPolicy(config.Config{}), cat.SaveLogins())
	if _, err := svc.Rows(context.Background(), "project_a", "public", "items", RowQuery{Limit: 10}); err != nil {
		t.Fatal(err)
	}
	if cat.left <= connectTimeout || cat.left > readTimeout {
		t.Fatalf("row browse bound = %v", cat.left)
	}
}

type deadlineCatalog struct {
	*MemoryCatalog
	left time.Duration
}

func (c *deadlineCatalog) ListRows(ctx context.Context, login ProjectLogin, schema, table string, query RowQuery) (RowPage, error) {
	if deadline, ok := ctx.Deadline(); ok {
		c.left = time.Until(deadline)
	}
	return c.MemoryCatalog.ListRows(ctx, login, schema, table, query)
}
