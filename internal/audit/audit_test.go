package audit

import (
	"encoding/json"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/SSujitX/redgres/internal/database"
	"github.com/SSujitX/redgres/migrations"
)

func TestAuditRejectsNestedSecrets(t *testing.T) {
	path := filepath.Join(t.TempDir(), "redgres.db")
	db, err := database.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := database.Migrate(db, migrations.FS); err != nil {
		t.Fatal(err)
	}

	store := Store{DB: db}
	err = store.Record("admin", "owner.login", "admin", "success", "aabbccddeeff00112233445566778899", "127.0.0.1", map[string]any{
		"username": "admin",
		"context": map[string]any{
			"password": "canary-password-value",
		},
	})
	if !errors.Is(err, ErrUnsafeMetadata) {
		t.Fatalf("got %v, want ErrUnsafeMetadata", err)
	}
	var count int
	if err := db.QueryRow(`SELECT COUNT(*) FROM audit_events`).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 0 {
		t.Fatalf("unsafe audit event inserted: %d", count)
	}
}

func TestAuditRejectsNestedSecretUnderAllowedKey(t *testing.T) {
	path := filepath.Join(t.TempDir(), "redgres.db")
	db, err := database.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := database.Migrate(db, migrations.FS); err != nil {
		t.Fatal(err)
	}
	store := Store{DB: db}
	for name, metadata := range map[string]map[string]any{
		"nested_map": {"username": map[string]any{"password": "canary-password-value"}},
		"nested_array": {"username": []any{
			map[string]any{"secret": "canary-secret-value"},
		}},
	} {
		t.Run(name, func(t *testing.T) {
			err := store.Record("admin", "owner.login", "admin", "success", "aabbccddeeff00112233445566778899", "127.0.0.1", metadata)
			if !errors.Is(err, ErrUnsafeMetadata) {
				t.Fatalf("got %v, want ErrUnsafeMetadata", err)
			}
			var count int
			if err := db.QueryRow(`SELECT COUNT(*) FROM audit_events`).Scan(&count); err != nil {
				t.Fatal(err)
			}
			if count != 0 {
				t.Fatalf("unsafe audit event inserted: %d", count)
			}
		})
	}
}

func TestAuditRejectsActionSpecificUnknownKeyAndURLValue(t *testing.T) {
	path := filepath.Join(t.TempDir(), "redgres.db")
	db, err := database.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := database.Migrate(db, migrations.FS); err != nil {
		t.Fatal(err)
	}
	store := Store{DB: db}
	for name, metadata := range map[string]map[string]any{
		"unknown_key": {"username": "admin", "session": "safe-looking"},
		"url_value":   {"username": "postgresql://owner:canary@127.0.0.1/db"},
	} {
		t.Run(name, func(t *testing.T) {
			err := store.Record("admin", "owner.login", "admin", "success", "aabbccddeeff00112233445566778899", "127.0.0.1", metadata)
			if !errors.Is(err, ErrUnsafeMetadata) {
				t.Fatalf("got %v, want ErrUnsafeMetadata", err)
			}
		})
	}
}

func TestShowsIsTheRuleOfMetadata(t *testing.T) {
	store := listTestStore(t)
	for text, want := range map[string]bool{
		"storefront": true, "http://shop": true, strings.Repeat("x", 1024): true,
		"redis://shop": false, "REDISS://shop": false, "a postgres://b": false, "postgresql://": false, strings.Repeat("x", 1025): false,
	} {
		err := store.Record("admin", "backup.exchange", text, "started", "aabbccddeeff00112233445566778899", "127.0.0.1", map[string]any{"of": text})
		if Shows(text) != want || (err == nil) != want {
			t.Errorf("%.30q: %t, %v", text, Shows(text), err)
		}
	}
}

func TestAuditStoresOnlyAllowedMetadata(t *testing.T) {
	path := filepath.Join(t.TempDir(), "redgres.db")
	db, err := database.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := database.Migrate(db, migrations.FS); err != nil {
		t.Fatal(err)
	}
	store := Store{DB: db}
	if err := store.Record("admin", "owner.login", "admin", "success", "aabbccddeeff00112233445566778899", "127.0.0.1", map[string]any{
		"username": "admin",
	}); err != nil {
		t.Fatal(err)
	}

	var raw string
	if err := db.QueryRow(`SELECT metadata FROM audit_events`).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	if ContainsSecret(raw) {
		t.Fatalf("secret material stored: %s", raw)
	}
	if strings.Contains(raw, "canary") {
		t.Fatalf("canary leaked: %s", raw)
	}
	var meta map[string]any
	if err := json.Unmarshal([]byte(raw), &meta); err != nil {
		t.Fatal(err)
	}
	if meta["username"] != "admin" {
		t.Fatalf("username = %#v", meta["username"])
	}
	if len(meta) != 1 {
		t.Fatalf("metadata = %#v", meta)
	}
}

func TestDuplicateAuditAllowsOperationID(t *testing.T) {
	path := filepath.Join(t.TempDir(), "redgres.db")
	db, err := database.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := database.Migrate(db, migrations.FS); err != nil {
		t.Fatal(err)
	}
	store := Store{DB: db}
	err = store.Record("admin", "postgres.database.duplicate", "project_a_copy", "success", "aabbccddeeff00112233445566778899", "127.0.0.1", map[string]any{
		"database":     "project_a_copy",
		"owner":        "app_project_a_copy",
		"source":       "project_a",
		"operation_id": "0123456789abcdef0123456789abcdef",
	})
	if err != nil {
		t.Fatal(err)
	}
	err = store.Record("admin", "postgres.database.duplicate", "project_a_copy", "success", "aabbccddeeff00112233445566778899", "127.0.0.1", map[string]any{
		"database": "project_a_copy",
		"owner":    "app_project_a_copy",
		"source":   "project_a",
		"password": "canary-secret",
	})
	if !errors.Is(err, ErrUnsafeMetadata) {
		t.Fatalf("got %v, want ErrUnsafeMetadata", err)
	}
}

func TestToolAuditAllowsToolOnly(t *testing.T) {
	path := filepath.Join(t.TempDir(), "redgres.db")
	db, err := database.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := database.Migrate(db, migrations.FS); err != nil {
		t.Fatal(err)
	}
	store := Store{DB: db}
	if err := store.Record("admin", "tools.launch", "pgadmin", "success", "aabbccddeeff00112233445566778899", "127.0.0.1", map[string]any{"tool": "pgadmin"}); err != nil {
		t.Fatal(err)
	}
	if err := store.Record("admin", "tools.pgadmin.reveal", "pgadmin", "success", "aabbccddeeff00112233445566778899", "127.0.0.1", map[string]any{"tool": "pgadmin"}); err != nil {
		t.Fatal(err)
	}
	err = store.Record("admin", "tools.launch", "pgadmin", "success", "aabbccddeeff00112233445566778899", "127.0.0.1", map[string]any{"tool": "pgadmin", "ticket": "canary-ticket"})
	if !errors.Is(err, ErrUnsafeMetadata) {
		t.Fatalf("got %v, want ErrUnsafeMetadata", err)
	}
	err = store.Record("admin", "tools.pgadmin.reveal", "pgadmin", "success", "aabbccddeeff00112233445566778899", "127.0.0.1", map[string]any{"tool": "pgadmin", "password": "canary-secret"})
	if !errors.Is(err, ErrUnsafeMetadata) {
		t.Fatalf("got %v, want ErrUnsafeMetadata", err)
	}
}

// The four actions on extensions of PostgreSQL (ADR-028) name the extension, and
// the database only where one is changed.
func TestExtensionAuditNamesExtensionAndDatabase(t *testing.T) {
	store := listTestStore(t)
	const id = "aabbccddeeff00112233445566778899"
	for action, meta := range map[string]map[string]any{
		"postgres.extension.install": {"extension": "vector", "failed": "offline"},
		"postgres.extension.on":      {"extension": "vector", "database": "shop", "failed": "own_functions"},
		"postgres.extension.off":     {"extension": "vector", "database": "shop", "failed": "in_use"},
		"postgres.extension.load":    {"extension": "pg_stat_statements", "failed": "preload_failed"},
	} {
		if err := store.Record("admin", action, "vector", "failure", id, "127.0.0.1", meta); err != nil {
			t.Errorf("%s: %v", action, err)
		}
		for key, value := range map[string]any{"package": "postgresql-19-pgvector", "plan": id, "output": "ERROR", "extension": []string{"vector"}} {
			more := map[string]any{key: value}
			if err := store.Record("admin", action, "vector", "failure", id, "127.0.0.1", more); !errors.Is(err, ErrUnsafeMetadata) {
				t.Errorf("%s with %s: %v", action, key, err)
			}
		}
	}
	for _, action := range []string{"postgres.extension.install", "postgres.extension.load"} {
		if err := store.Record("admin", action, "vector", "started", id, "127.0.0.1", map[string]any{"extension": "vector", "database": "shop"}); !errors.Is(err, ErrUnsafeMetadata) {
			t.Errorf("%s names a database: %v", action, err)
		}
	}
	if err := store.Record("admin", "postgres.extension.remove", "vector", "started", id, "127.0.0.1", nil); !errors.Is(err, ErrUnsafeMetadata) {
		t.Errorf("an action that does not exist: %v", err)
	}
}

func TestWorkHasOneEnd(t *testing.T) {
	store := listTestStore(t)
	const action = "postgres.access"
	record := func(id, outcome string) {
		t.Helper()
		if err := store.Record("admin", action, "open to "+id, outcome, id, "192.0.2.1", map[string]any{"address": id}); err != nil {
			t.Fatal(err)
		}
	}
	try := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	record("refused", "failure") // a wrong password; it never started
	for _, id := range []string{"late", "lost", "waiting", "quick"} {
		record(id, "started")
	}
	for range 2 {
		try(store.End(action, "quick", "success"))
		try(store.End(action, "quick", "failure"))
		try(store.EndUnanswered(action, "waiting"))
	}
	for range 2 {
		try(store.End(action, "late", "failure"))
		try(store.End(action, "unknown", "success"))
		try(store.End("settings.storage", "waiting", "success"))
		try(store.EndUnanswered(action, "waiting"))
	}
	rows, err := store.DB.Query(`SELECT request_id || ' ' || outcome || ' ' || actor || ' ' || target || ' ' || client_ip || ' ' || metadata FROM audit_events ORDER BY id`)
	try(err)
	defer rows.Close()
	var got []string
	for rows.Next() {
		var row string
		try(rows.Scan(&row))
		got = append(got, row)
	}
	var want []string
	for _, row := range []string{"refused failure", "late started", "lost started", "waiting started", "quick started", "quick success", "late no_answer", "lost no_answer", "late failure"} {
		id, _, _ := strings.Cut(row, " ")
		want = append(want, row+" admin open to "+id+` 192.0.2.1 {"address":"`+id+`"}`)
	}
	if !slices.Equal(got, want) {
		t.Fatalf("got  %q\nwant %q", got, want)
	}
}
