package apikeys

import (
	"bytes"
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/SSujitX/redgres/internal/database"
	"github.com/SSujitX/redgres/migrations"
)

var start = time.Date(2026, 12, 23, 10, 0, 0, 0, time.UTC)

func newStore(t *testing.T) Store {
	t.Helper()
	db, err := database.Open(filepath.Join(t.TempDir(), "redgres.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := database.Migrate(db, migrations.FS); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO owners (id, username, password_hash, created_at) VALUES (1, 'admin', X'01', '')`); err != nil {
		t.Fatal(err)
	}
	store := Store{DB: db}
	for range 2 { // every start does it
		if err := store.Ensure(); err != nil {
			t.Fatal(err)
		}
	}
	return store
}

func (s Store) inTx(t *testing.T, do func(*sql.Tx) error) error {
	t.Helper()
	tx, err := s.DB.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	if err := do(tx); err != nil {
		return err
	}
	return tx.Commit()
}

func (s Store) create(t *testing.T, name string, days int, now time.Time, capabilities ...string) (key Key, token string, err error) {
	t.Helper()
	err = s.inTx(t, func(tx *sql.Tx) (err error) {
		key, token, err = CreateTx(tx, name, capabilities, days, now)
		return err
	})
	return key, token, err
}

func (s Store) mustCreate(t *testing.T, name string, days int, now time.Time, capabilities ...string) (Key, string) {
	t.Helper()
	key, token, err := s.create(t, name, days, now, capabilities...)
	if err != nil {
		t.Fatal(err)
	}
	return key, token
}

func names(keys []Key) string {
	var out []string
	for _, key := range keys {
		out = append(out, key.Name)
	}
	return strings.Join(out, ",")
}

func TestKeyFromMakingToDeleting(t *testing.T) {
	store := newStore(t)
	key, token := store.mustCreate(t, "claude laptop", 90, start.Add(500*time.Millisecond), "postgres.read")
	other, otherToken := store.mustCreate(t, "backup script", 1, start.Add(time.Second))
	if !tokenShape.MatchString(token) || token == otherToken || key.ID == other.ID || !strings.HasPrefix(token, key.Prefix) || len(key.Prefix) != 12 {
		t.Fatalf("key = %+v, token of %d characters", key, len(token))
	}
	got, err := store.Lookup(token, start)
	if err != nil || got.ID != key.ID || !slices.Equal(got.Capabilities, []string{Always, "postgres.read"}) || !got.CreatedAt.Equal(start) || !got.ExpiresAt.Equal(start.AddDate(0, 0, 90)) || !got.LastUsedAt.IsZero() {
		t.Fatalf("lookup = %+v, %v", got, err)
	}
	if !got.Can("postgres.read") || got.Can("postgres.destructive") || got.Actor() != "key claude laptop" {
		t.Fatalf("lookup = %+v", got)
	}
	if other, err := store.Lookup(otherToken, start); err != nil || !slices.Equal(other.Capabilities, []string{Always}) {
		t.Fatalf("lookup = %+v, %v", other, err)
	}
	list, err := store.List(start)
	if err != nil || names(list) != "backup script,claude laptop" {
		t.Fatalf("list = %v, %v", list, err)
	}
	swapped := []byte(token)
	swapped[20] ^= 0x01
	for _, wrong := range []string{"", token[:len(token)-1], token + "A", strings.ToUpper(token), string(swapped), "rgk_", key.ID, "' OR 1=1 --"} {
		if _, err := store.Lookup(wrong, start); !errors.Is(err, ErrUnknown) {
			t.Fatalf("lookup of %q: %v", wrong, err)
		}
	}

	var name string
	remove := func(tx *sql.Tx) (err error) { name, err = DeleteTx(tx, key.ID); return err }
	if err := store.inTx(t, remove); err != nil || name != "claude laptop" {
		t.Fatalf("delete = %q, %v", name, err)
	}
	if err := store.inTx(t, remove); !errors.Is(err, ErrUnknown) {
		t.Fatalf("second delete: %v", err)
	}
	if _, err := store.Lookup(token, start); !errors.Is(err, ErrUnknown) {
		t.Fatalf("a deleted key: %v", err)
	}
}

func TestSecretIsStoredNowhere(t *testing.T) {
	store := newStore(t)
	_, token := store.mustCreate(t, "a", 1, start)
	var dump string
	if err := store.DB.QueryRow(`SELECT id || name || hex(token_hash) || token_hash || prefix || capabilities || owner_mark FROM api_keys`).Scan(&dump); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(dump, token[len(token)-20:]) || !strings.Contains(dump, token[:12]) {
		t.Fatal("the row holds the secret, or not even its beginning")
	}
	var content []byte
	if err := store.DB.QueryRow(`SELECT token_hash FROM api_keys`).Scan(&content); err != nil || len(content) != 32 || bytes.Contains(content, []byte(token[4:20])) {
		t.Fatalf("hash of %d bytes, %v", len(content), err)
	}
}

func TestExpiry(t *testing.T) {
	store := newStore(t)
	_, token := store.mustCreate(t, "week", 7, start)
	end := start.AddDate(0, 0, 7)
	if _, err := store.Lookup(token, end.Add(-time.Second)); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Lookup(token, end); !errors.Is(err, ErrUnknown) {
		t.Fatalf("at its end: %v", err)
	}
	if list, err := store.List(end.Add(29 * 24 * time.Hour)); err != nil || len(list) != 1 || !list[0].Expired(end) {
		t.Fatalf("29 days later: %v, %v", list, err)
	}
	if list, err := store.List(end.Add(30 * 24 * time.Hour)); err != nil || len(list) != 0 {
		t.Fatalf("30 days later: %v, %v", list, err)
	}
	if _, _, err := store.create(t, "WEEK", 7, end.Add(-time.Second)); !errors.Is(err, ErrNameUsed) {
		t.Fatalf("a name in use: %v", err)
	}
	store.mustCreate(t, "Week", 7, end)
	if list, _ := store.List(end); names(list) != "Week" {
		t.Fatalf("list = %v", list)
	}
}

func TestLimitCountsWorkingKeys(t *testing.T) {
	store := newStore(t)
	store.mustCreate(t, "short", 1, start)
	for i := range MaxKeys - 1 {
		store.mustCreate(t, fmt.Sprint("key ", i), 30, start)
	}
	if _, _, err := store.create(t, "one more", 1, start); !errors.Is(err, ErrTooMany) {
		t.Fatalf("over the limit: %v", err)
	}
	store.mustCreate(t, "one more", 1, start.AddDate(0, 0, 1))
}

// Whoever takes the console back by a new password must also end the keys, on
// every way the password can change.
func TestKeyDiesWithTheOwnerPassword(t *testing.T) {
	store := newStore(t)
	_, token := store.mustCreate(t, "a", 1, start)
	if _, err := store.DB.Exec(`UPDATE owners SET password_hash = X'02'`); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Lookup(token, start); !errors.Is(err, ErrUnknown) {
		t.Fatalf("lookup: %v", err)
	}
	if list, err := store.List(start); err != nil || len(list) != 0 {
		t.Fatalf("list = %v, %v", list, err)
	}
	if err := store.inTx(t, DeleteAllTx); err != nil {
		t.Fatal(err)
	}
	if _, err := store.DB.Exec(`DROP TABLE api_keys`); err != nil {
		t.Fatal(err)
	}
	if err := store.inTx(t, DeleteAllTx); err != nil {
		t.Fatalf("on a state file without keys: %v", err)
	}
}

func TestNoOwnerNoKey(t *testing.T) {
	store := newStore(t)
	_, token := store.mustCreate(t, "a", 1, start)
	if _, err := store.DB.Exec(`DELETE FROM owners`); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Lookup(token, start); !errors.Is(err, ErrUnknown) {
		t.Fatalf("lookup: %v", err)
	}
	if _, _, err := store.create(t, "b", 1, start); err == nil {
		t.Fatal("a key without an owner")
	}
}

func TestWhatAKeyCannotHave(t *testing.T) {
	store := newStore(t)
	for _, name := range []string{"platform.keys", "platform.settings", "platform.terminal", "platform.network", "owner", "*", "", "postgres.read,redis.read", "Postgres.read"} {
		if _, ok := Normalize([]string{"postgres.read", name}); ok {
			t.Errorf("a key can have %q", name)
		}
		if _, _, err := store.create(t, "a", 1, start, name); err == nil {
			t.Errorf("a key was made with %q", name)
		}
	}
	if got, ok := Normalize([]string{"redis.read", "audit.read", "redis.read"}); !ok || strings.Join(got, " ") != "platform.read audit.read redis.read" {
		t.Fatalf("normalized = %v", got)
	}
	// A newer release may have stored more than this one gives.
	_, token := store.mustCreate(t, "a", 1, start, "postgres.read")
	if _, err := store.DB.Exec(`UPDATE api_keys SET capabilities = 'platform.read,platform.terminal,postgres.read,platform.keys'`); err != nil {
		t.Fatal(err)
	}
	if key, err := store.Lookup(token, start); err != nil || strings.Join(key.Capabilities, " ") != "platform.read postgres.read" {
		t.Fatalf("lookup = %v, %v", key, err)
	}
}

func TestNamesAndDays(t *testing.T) {
	for _, name := range []string{"a", "claude laptop", "CI-1_x.y", strings.Repeat("a", 60)} {
		if !NameOK(name) {
			t.Errorf("%q is refused", name)
		}
	}
	for _, name := range []string{"", " a", "a ", "-a", "a.", strings.Repeat("a", 61), "a\nb", "é", "a/b", "a\u200bb", "<b>", "a\x00"} {
		if NameOK(name) {
			t.Errorf("%q is accepted", name)
		}
	}
	for days, want := range map[int]bool{-1: false, 0: false, 1: true, 365: true, 366: false} {
		if DaysOK(days) != want {
			t.Errorf("%d days: %v", days, !want)
		}
	}
}

func TestTouchOnceAMinute(t *testing.T) {
	store := newStore(t)
	_, token := store.mustCreate(t, "a", 1, start)
	use := func(now time.Time, from string) Key {
		t.Helper()
		key, err := store.Lookup(token, now)
		if err == nil {
			err = store.Touch(key, from, now)
		}
		if err != nil {
			t.Fatal(err)
		}
		key, _ = store.Lookup(token, now)
		return key
	}
	if key := use(start, "203.0.113.7"); !key.LastUsedAt.Equal(start) || key.LastUsedFrom != "203.0.113.7" {
		t.Fatalf("first use: %+v", key)
	}
	if key := use(start.Add(59*time.Second), "203.0.113.8"); !key.LastUsedAt.Equal(start) {
		t.Fatalf("within the minute: %+v", key)
	}
	if key := use(start.Add(time.Minute), "203.0.113.8"); key.LastUsedFrom != "203.0.113.8" {
		t.Fatalf("a minute later: %+v", key)
	}
}
