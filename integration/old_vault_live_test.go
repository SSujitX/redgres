package integration

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/SSujitX/redgres/internal/postgresadmin"
)

// oldCipher asks the cipher of the older console, in Python.
func oldCipher(t *testing.T, python string, encrypt, decrypt []string) (encrypted, decrypted []string) {
	t.Helper()
	request, err := json.Marshal(map[string]any{"secret": testVaultSecret, "encrypt": encrypt, "decrypt": decrypt})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	command := exec.CommandContext(ctx, python, filepath.Join("testdata", "old-vault", "fernet.py"))
	command.Stdin = bytes.NewReader(request)
	command.Stderr = os.Stderr
	raw, err := command.Output()
	if err != nil {
		t.Fatalf("python: %v", err)
	}
	var answer struct{ Encrypted, Decrypted []string }
	if err := json.Unmarshal(raw, &answer); err != nil {
		t.Fatal(err)
	}
	return answer.Encrypted, answer.Decrypted
}

// TestLiveOldVault gives Redgres a vault that the older console made and filled. Every
// password in it is shown and signs in, and looking at them changes nothing. Then each of
// the two reads what the other one writes.
func TestLiveOldVault(t *testing.T) {
	var old struct {
		SessionSecret string            `json:"session_secret"`
		Passwords     map[string]string `json:"passwords"`
	}
	raw, err := os.ReadFile(filepath.Join("testdata", "old-vault", "expected.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &old); err != nil {
		t.Fatal(err)
	}
	table, err := os.ReadFile(filepath.Join("testdata", "old-vault", "vault.sql"))
	if err != nil {
		t.Fatal(err)
	}
	if old.SessionSecret != testVaultSecret || len(old.Passwords) != 6 {
		t.Fatal("the old vault is not the one that this test knows")
	}

	live := openLiveAdmin(t, false)
	vault := live.vault(t)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	// The other tests get their vault back.
	mustExec(t, vault, "CREATE SCHEMA kept")
	mustExec(t, vault, "ALTER TABLE public.project_credentials SET SCHEMA kept")
	t.Cleanup(func() {
		mustExec(t, vault, "DROP TABLE IF EXISTS public.project_credentials")
		mustExec(t, vault, "ALTER TABLE kept.project_credentials SET SCHEMA public")
		mustExec(t, vault, "DROP SCHEMA kept")
	})
	if err := vault.PgConn().Exec(ctx, string(table)).Close(); err != nil {
		t.Fatal(err)
	}

	// app_gone has a row and no role.
	databases := map[string]string{"app_shop": "old_shop", "App_Blog": "old_blog", "app_foreign_letters": "old_letters", "a": "old_short", "app_with_the_longest_name_that_postgresql_takes_for_a_role_63_c": "old_long"}
	for role, database := range databases {
		t.Cleanup(func() {
			mustExec(t, live.super, "DROP DATABASE IF EXISTS "+database+" WITH (FORCE)")
			mustExec(t, live.super, `DROP ROLE IF EXISTS "`+role+`"`)
		})
		for _, sql := range queryStrings(t, live.super, "SELECT format('CREATE ROLE %I LOGIN PASSWORD %L', $1::text, $2::text) UNION ALL SELECT format('CREATE DATABASE %I OWNER %I', $3::text, $1::text)", role, old.Passwords[role], database) {
			mustExec(t, live.super, sql)
		}
	}

	// ctid and xmin change with every write, also with one that writes the same again.
	checksum := func(except string) string {
		t.Helper()
		return queryStrings(t, vault, `SELECT md5(string_agg(concat_ws('|', ctid, xmin, role_name, encrypted_password, extract(epoch FROM updated_at)), E'\n' ORDER BY role_name)) || ' ' || count(*)
			|| ' ' || (SELECT string_agg(relname, ',' ORDER BY relname) FROM pg_class WHERE relnamespace = 'public'::regnamespace)
			FROM public.project_credentials WHERE role_name <> $1`, except)[0]
	}
	before, others := checksum(""), checksum("app_shop")
	reveal := func(database, role, want string) {
		t.Helper()
		got, err := live.svc.Reveal(ctx, database)
		if err != nil || got.Unchecked || got.Owner != role || got.Password != want {
			t.Fatalf("%s: another password, err = %v, unchecked = %v", role, err, got.Unchecked)
		}
	}
	if _, err := live.svc.List(ctx); err != nil {
		t.Fatal(err)
	}
	for role, database := range databases {
		details, err := live.svc.Details(ctx, database)
		if err != nil || details.SavedCredential.Status != "present" {
			t.Fatalf("%s: %+v, %v", role, details.SavedCredential, err)
		}
		reveal(database, role, old.Passwords[role])
	}
	if after := checksum(""); after != before {
		t.Fatalf("reading changed the vault: %s, before %s", after, before)
	}

	// A role that somebody makes again under the name of an old row has another password.
	mustExec(t, live.super, "CREATE ROLE app_gone LOGIN PASSWORD 'another'")
	mustExec(t, live.super, "CREATE DATABASE old_gone OWNER app_gone")
	t.Cleanup(func() {
		mustExec(t, live.super, "DROP DATABASE IF EXISTS old_gone WITH (FORCE)")
		mustExec(t, live.super, "DROP ROLE IF EXISTS app_gone")
	})
	var refused postgresadmin.LoginRefused
	if _, err := live.svc.Reveal(ctx, "old_gone"); !errors.As(err, &refused) {
		t.Fatalf("Reveal = %v", err)
	}

	rotated, err := live.svc.Rotate(ctx, "old_shop")
	if err != nil {
		t.Fatal(err)
	}
	reveal("old_shop", "app_shop", rotated.Password)
	if checksum("app_shop") != others {
		t.Fatal("a rotation changed the rows of others")
	}

	t.Run("python", func(t *testing.T) {
		python := os.Getenv("REDGRES_TEST_PYTHON")
		if python == "" {
			t.Skip("set REDGRES_TEST_PYTHON to a Python with the cryptography of testdata/old-vault/requirements.txt")
		}
		written := "written by Python: ключ 🔑"
		tokens := queryStrings(t, vault, "SELECT encrypted_password FROM public.project_credentials WHERE role_name = 'app_shop'")
		encrypted, decrypted := oldCipher(t, python, []string{written}, tokens)
		if len(decrypted) != 1 || decrypted[0] != rotated.Password {
			t.Fatal("Python reads another password than Redgres wrote")
		}
		// The older console after a rollback to it: the role first, then the same upsert.
		mustExec(t, live.super, queryStrings(t, live.super, "SELECT format('ALTER ROLE app_shop PASSWORD %L', $1::text)", written)[0])
		mustExec(t, vault, "INSERT INTO public.project_credentials (role_name, encrypted_password, updated_at) VALUES ('app_shop', $1, now()) ON CONFLICT (role_name) DO UPDATE SET encrypted_password = EXCLUDED.encrypted_password, updated_at = now()", encrypted[0])
		reveal("old_shop", "app_shop", written)
	})
}
