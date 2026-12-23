package retention

import (
	"maps"
	"path/filepath"
	"testing"
	"time"

	"github.com/SSujitX/redgres/internal/database"
)

func testStore(t *testing.T) Store {
	t.Helper()
	db, err := database.Open(filepath.Join(t.TempDir(), "redgres.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return Store{DB: db}
}

func set(t *testing.T, store Store, setting Setting, value int) error {
	t.Helper()
	tx, err := store.DB.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	if err := SetTx(tx, setting, value, time.Now()); err != nil {
		return err
	}
	return tx.Commit()
}

func TestSettingsStartAtTheDefaultsAndStay(t *testing.T) {
	store := testStore(t)
	for range 2 { // the second Ensure must keep what is stored
		if err := store.Ensure(); err != nil {
			t.Fatal(err)
		}
		got, err := store.Load()
		if err != nil || got[AuditKeepDays] != DefaultAuditDays {
			t.Fatalf("%v %v", got, err)
		}
		if err := set(t, store, LogLimitMB, 512); err != nil {
			t.Fatal(err)
		}
	}
	for _, setting := range []Setting{LogLimitMB, AuditKeepDays} {
		for _, value := range setting.Choices() {
			if err := set(t, store, setting, value); err != nil {
				t.Fatal(err)
			}
			if got, err := store.Load(); err != nil || got[setting] != value {
				t.Fatalf("%s: stored %d, loaded %v %v", setting, value, got, err)
			}
		}
	}
}

func TestOnlyChoicesAreStored(t *testing.T) {
	store := testStore(t)
	if err := store.Ensure(); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		setting Setting
		value   int
	}{{LogLimitMB, 0}, {LogLimitMB, 255}, {LogLimitMB, 365}, {AuditKeepDays, 0}, {AuditKeepDays, -30}, {AuditKeepDays, 512}, {"other", 512}} {
		if err := set(t, store, tc.setting, tc.value); err == nil {
			t.Errorf("%s takes %d", tc.setting, tc.value)
		}
	}
}

func TestForeignValuesCountAsTheDefault(t *testing.T) {
	store := testStore(t)
	if got, err := store.Load(); err == nil || !maps.Equal(got, defaults()) {
		t.Fatalf("without a table: %v %v", got, err)
	}
	if err := store.Ensure(); err != nil {
		t.Fatal(err)
	}
	if _, err := store.DB.Exec(`INSERT INTO retention_settings (name, value, updated_at) VALUES
('log_limit_mb', 1, ''), ('audit_keep_days', 'thirty', ''), ('from_a_newer_release', 512, '')`); err != nil {
		t.Fatal(err)
	}
	if got, err := store.Load(); err != nil || !maps.Equal(got, defaults()) {
		t.Fatalf("%v %v", got, err)
	}
}
