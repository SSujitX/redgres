package postgresadmin

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/SSujitX/redgres/internal/config"
	"github.com/jackc/pgx/v5/pgconn"
)

func TestRedisPasswordsGoIntoTheVaultAndBack(t *testing.T) {
	ctx, catalog := context.Background(), &MemoryCatalog{Ciphertexts: map[string]string{"worker": "of a role"}}
	service := NewServiceWithVaultKey(catalog, NewPolicy(config.Config{}), "cw_0x689RpI-jtRR7oE8h_eQsKImvJapLeSbXpwF4e4=")
	if got := service.RedisPasswordSaved(ctx, "worker"); got.Status != "missing" {
		t.Fatalf("a role of the same name counts: %+v", got)
	}
	if _, err := service.RedisPassword(ctx, "worker"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("nothing is saved: %v", err)
	}
	for _, password := range []string{"first-password", "second-password"} {
		if err := service.SaveRedisPassword(ctx, "worker", password); err != nil {
			t.Fatal(err)
		}
		if saved := catalog.RedisPasswords["worker"]; saved == "" || strings.Contains(saved, password) {
			t.Fatalf("the vault holds %q", saved)
		}
		if got, err := service.RedisPassword(ctx, "worker"); err != nil || got != password {
			t.Fatalf("got %q %v", got, err)
		}
	}
	if got := service.RedisPasswordSaved(ctx, "worker"); got.Status != "present" {
		t.Fatalf("saved, but %+v", got)
	}
	if err := service.ForgetRedisPassword(ctx, "worker"); err != nil || len(catalog.RedisPasswords) != 0 {
		t.Fatalf("still there: %v %v", catalog.RedisPasswords, err)
	}
	if catalog.Ciphertexts["worker"] != "of a role" {
		t.Error("the password of the role changed")
	}
}

func TestRedisPasswordsWithoutAVault(t *testing.T) {
	ctx, key := context.Background(), "cw_0x689RpI-jtRR7oE8h_eQsKImvJapLeSbXpwF4e4="
	for name, service := range map[string]*Service{
		"none":       nil,
		"no key":     NewServiceWithVaultKey(&MemoryCatalog{}, NewPolicy(config.Config{}), ""),
		"no catalog": NewServiceWithVaultKey(nil, NewPolicy(config.Config{}), key),
		"away":       NewServiceWithVaultKey(&MemoryCatalog{VaultErr: ErrUnavailable}, NewPolicy(config.Config{}), key),
	} {
		if err := service.SaveRedisPassword(ctx, "worker", "password"); !errors.Is(err, ErrUnavailable) {
			t.Errorf("%s: save %v", name, err)
		}
		if _, err := service.RedisPassword(ctx, "worker"); !errors.Is(err, ErrUnavailable) {
			t.Errorf("%s: read %v", name, err)
		}
		want := NoVault()
		if name == "away" {
			want = vaultUnavailable()
		}
		if got := service.RedisPasswordSaved(ctx, "worker"); got != want {
			t.Errorf("%s: %+v", name, got)
		}
	}
	other := NewServiceWithVaultKey(&MemoryCatalog{RedisPasswords: map[string]string{"worker": "not a token"}}, NewPolicy(config.Config{}), key)
	if got, err := other.RedisPassword(ctx, "worker"); got != "" || !errors.Is(err, ErrUnavailable) {
		t.Errorf("a token that the key does not open: %q %v", got, err)
	}
}

// A vault from before 1.4 has no table for these passwords. That is "none", not a fault.
func TestTableMissing(t *testing.T) {
	if !tableMissing(&pgconn.PgError{Code: "42P01"}) || tableMissing(&pgconn.PgError{Code: "42501"}) || tableMissing(nil) || tableMissing(errors.New("42P01")) {
		t.Error("only undefined_table is a missing table")
	}
}
