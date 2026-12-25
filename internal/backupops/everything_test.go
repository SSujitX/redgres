package backupops

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/SSujitX/redgres/internal/backupwork"
	"github.com/SSujitX/redgres/internal/secrets"
)

func TestAFileFromANewerRedgresIsKnown(t *testing.T) {
	for _, tc := range []struct {
		here, file string
		older      bool
	}{
		{"1.5.0", "1.5.0", false},
		{"1.5.0", "1.4.9", false},
		{"1.5.0", "1.5.1", true},
		{"1.9.0", "1.10.0", true},
		{"v1.5.0", "2.0.0", true},
		{"1.5.0-rc.1", "1.5.0", true},
		{"1.5.0", "1.5.0-rc.1", false},
		{"dev", "99.0.0", false},
		{"1.5.0", "a newer one", false},
	} {
		if got := olderVersion(tc.here, tc.file); got != tc.older {
			t.Errorf("%s here and %s in the file: %t", tc.here, tc.file, got)
		}
	}
}

func TestTheSameLocaleIsWrittenInTwoWays(t *testing.T) {
	if localeName("en_US.UTF-8") != localeName("en_US.utf8") || localeName("de_DE.UTF-8") == localeName("de_AT.UTF-8") {
		t.Error("the names of locales are not compared")
	}
}

func TestOnlyPasswordsOfUsersThatAreBackAreSaved(t *testing.T) {
	key := secrets.DeriveVaultKey("one")
	row := func(kind, name, key string) backupwork.Saved {
		token, err := secrets.Encrypt(key, []byte("p"))
		if err != nil {
			t.Fatal(err)
		}
		return backupwork.Saved{Kind: kind, Name: name, Password: token}
	}
	in := &backupwork.Inventory{Vault: []backupwork.Saved{row(savedRedis, "shop", key), row(savedRedis, "gone", key), row(savedPostgres, "shop", key), row(savedRedis, "other", secrets.DeriveVaultKey("two"))}}
	got := redisPasswords(in, []string{"shop", "other"}, key)
	if !slices.Equal(got, in.Vault[:1]) {
		t.Errorf("saved: %+v", got)
	}
}

func TestAFileOfRootIsReplacedInOneStep(t *testing.T) {
	path := filepath.Join(t.TempDir(), "key")
	if err := os.WriteFile(path, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	before, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := replaceFile(path, []byte("new")); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	after, err2 := os.Stat(path)
	if err != nil || err2 != nil || string(raw) != "new" || after.Mode() != before.Mode() {
		t.Errorf("%q, %v, %v %v", raw, after, err, err2)
	}
	if left, _ := filepath.Glob(filepath.Join(filepath.Dir(path), "*")); len(left) != 1 {
		t.Errorf("left behind: %v", left)
	}
}

// What stands in the record has to be the same after it was read again: the next start
// of the job knows nothing else.
func TestTheRecordOfARestoreOfEverythingComesBackWhole(t *testing.T) {
	e := everything{Order: backupwork.Order{ID: "a", Owner: &backupwork.Owner{Name: "sujit", Hash: "h"}}, Whole: true, Stage: 4, Tries: 2, Series: true, Restart: true,
		Before: &vaultBefore{Key: []byte("key\n"), Rows: []backupwork.Saved{{Kind: savedPostgres, Name: "shop", Password: "g"}}},
		Redis:  &redisChange{Folder: "f", Inode: "7"}, NewPasswords: map[string]bool{"shop": true}, GivenUp: &givenUp{Failed: "no_space", Need: 2, Free: 1},
		All: []backupwork.Outcome{{Name: "shop", Failed: "damaged"}}}
	raw, err := json.Marshal(e)
	if err != nil {
		t.Fatal(err)
	}
	var again everything
	if err := json.Unmarshal(raw, &again); err != nil {
		t.Fatal(err)
	}
	if second, _ := json.Marshal(again); string(second) != string(raw) || string(again.Before.Key) != "key\n" || again.Redis.Inode != "7" {
		t.Errorf("%s\ninstead of\n%s", second, raw)
	}
}
