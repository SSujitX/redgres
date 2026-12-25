package backupwork

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

const id = "0123456789abcdef0123456789abcdef"

func TestRequestTakesOnlyTheFieldsOfItsAction(t *testing.T) {
	at := time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)
	good := []Request{
		{ID: id, At: at, Action: Restore, Backup: id, What: WhatDatabase, Database: "shop", Way: Beside},
		{ID: id, At: at, Action: Restore, Backup: id, What: WhatDatabase, Database: `a "b" ü`, Way: Replace, Opened: true},
		{ID: id, At: at, Action: Restore, Backup: id, What: WhatDatabase, Database: "shop", Way: Back},
		{ID: id, At: at, Action: Restore, Backup: id, What: WhatRedis, Way: Replace},
		{ID: id, At: at, Action: Exchange, Kept: id},
		{ID: id, At: at, Action: Forget, Kept: id},
	}
	for _, r := range good {
		if err := r.Validate(); err != nil {
			t.Errorf("%+v: %v", r, err)
		}
	}
	bad := map[string]Request{
		"no ID":                    {At: at, Action: Exchange, Kept: id},
		"no time":                  {ID: id, Action: Exchange, Kept: id},
		"no action":                {ID: id, At: at},
		"everything":               {ID: id, At: at, Action: Restore, Backup: id, What: WhatEverything},
		"a path as backup":         {ID: id, At: at, Action: Restore, Backup: "../../etc", What: WhatRedis, Way: Replace},
		"Redis beside":             {ID: id, At: at, Action: Restore, Backup: id, What: WhatRedis, Way: Beside},
		"Redis with a database":    {ID: id, At: at, Action: Restore, Backup: id, What: WhatRedis, Way: Replace, Database: "shop"},
		"no way":                   {ID: id, At: at, Action: Restore, Backup: id, What: WhatDatabase, Database: "shop"},
		"no database":              {ID: id, At: at, Action: Restore, Backup: id, What: WhatDatabase, Way: Beside},
		"a name that is too long":  {ID: id, At: at, Action: Restore, Backup: id, What: WhatDatabase, Way: Beside, Database: strings.Repeat("a", 64)},
		"a name with a zero byte":  {ID: id, At: at, Action: Restore, Backup: id, What: WhatDatabase, Way: Beside, Database: "a\x00b"},
		"restore with a kept one":  {ID: id, At: at, Action: Restore, Backup: id, What: WhatRedis, Way: Replace, Kept: id},
		"exchange with a backup":   {ID: id, At: at, Action: Exchange, Kept: id, Backup: id},
		"exchange without a kept":  {ID: id, At: at, Action: Exchange},
		"forget with a database":   {ID: id, At: at, Action: Forget, Kept: id, Database: "shop"},
		"an action nobody knows":   {ID: id, At: at, Action: "drop", Kept: id},
		"forget from an open file": {ID: id, At: at, Action: Forget, Kept: id, Opened: true},
	}
	for what, r := range bad {
		if r.Validate() == nil {
			t.Errorf("%s was accepted", what)
		}
	}
}

func TestFreeNameFitsAndIsFree(t *testing.T) {
	day := time.Date(2026, 12, 25, 23, 30, 0, 0, time.UTC)
	free := func(string) bool { return false }
	if got := FreeName("shop", Copy, day, free); got != "shop_from_20261225" {
		t.Error(got)
	}
	if got := FreeName("shop", Before, day, free); got != "shop_before_20261225" {
		t.Error(got)
	}
	taken := map[string]bool{"shop_before_20261225": true, "shop_before_20261225_2": true}
	if got := FreeName("shop", Before, day, func(n string) bool { return taken[n] }); got != "shop_before_20261225_3" {
		t.Error(got)
	}
	long := strings.Repeat("ü", 31) + "x" // 63 bytes
	first := FreeName(long, Before, day, free)
	second := FreeName(long, Before, day, func(n string) bool { return n == first })
	for _, name := range []string{first, second} {
		if !ValidName(name) {
			t.Errorf("%q does not fit", name)
		}
	}
	if first == second || !strings.HasSuffix(first, "ü_before_20261225") {
		t.Errorf("%q, %q", first, second)
	}
}

func inventory() Inventory {
	return Inventory{
		Kind: InventoryKind, Version: 1, PostgreSQL: 180007,
		Roles: []Role{
			{Name: "app_shop", Login: true, Inherit: true, ConnectionLimit: 20, Verifier: "SCRAM-SHA-256$4096:c2FsdA==$c3RvcmVk:c2VydmVy", MemberOf: []Member{{Role: "readers", Inherit: true, Set: true}}},
			{Name: "readers", ConnectionLimit: -1},
		},
		Databases: []Database{{
			Name: "shop", File: "postgres-0002.dump", Owner: "app_shop", Bytes: 8 << 20, Encoding: "UTF8", Provider: "libc", Collate: "C.UTF-8", Ctype: "C.UTF-8", ConnectionLimit: -1,
			Grants:     []Grant{{Right: "CONNECT"}, {To: "app_shop", Right: "CREATE"}},
			Defaults:   []DefaultGrant{{On: "TABLES", Schema: "public", Grants: []Grant{{To: "readers", Right: "SELECT"}}}},
			Extensions: []Extension{{Name: "pgcrypto", Schema: "public", Version: "1.4", Trusted: true}},
			Tables:     map[string]int64{"public.orders": 12},
		}},
		Vault: []Saved{{Kind: "postgres", Name: "app_shop", Password: "gAAAA"}},
	}
}

func TestInventoryIsReadBack(t *testing.T) {
	raw, err := json.Marshal(inventory())
	if err != nil {
		t.Fatal(err)
	}
	got, err := ReadInventory(strings.NewReader(string(raw)))
	if err != nil {
		t.Fatal(err)
	}
	if got.Databases[0].Tables["public.orders"] != 12 || got.Roles[0].MemberOf[0].Role != "readers" {
		t.Errorf("%+v", got)
	}
}

func TestInventoryRefusesWhatNoBackupHolds(t *testing.T) {
	for what, change := range map[string]func(*Inventory){
		"another kind":                 func(in *Inventory) { in.Kind = "x" },
		"a newer form":                 func(in *Inventory) { in.Version = 2 },
		"a path as dump":               func(in *Inventory) { in.Databases[0].File = "../../../etc/shadow" },
		"an owner without a role":      func(in *Inventory) { in.Databases[0].Owner = "postgres" },
		"a member of a role elsewhere": func(in *Inventory) { in.Roles[0].MemberOf[0].Role = "pg_read_server_files" },
		"a member of itself":           func(in *Inventory) { in.Roles[0].MemberOf[0].Role = "app_shop" },
		"two databases with a name":    func(in *Inventory) { in.Databases = append(in.Databases, in.Databases[0]) },
		"two roles with a name":        func(in *Inventory) { in.Roles = append(in.Roles, in.Roles[0]) },
		"SQL as a right":               func(in *Inventory) { in.Databases[0].Grants[0].Right = "ALL; DROP ROLE x" },
		"SQL as a kind":                func(in *Inventory) { in.Databases[0].Defaults[0].On = "TABLES TO x;" },
		"an MD5 password":              func(in *Inventory) { in.Roles[0].Verifier = "md5" + strings.Repeat("0", 32) },
		"a provider nobody knows":      func(in *Inventory) { in.Databases[0].Provider = "libc'" },
		"settings without end": func(in *Inventory) {
			in.Databases[0].Settings = []Settings{{Values: []string{strings.Repeat("a", 65<<10)}}}
		},
		"a role name that is too long": func(in *Inventory) { in.Roles[1].Name = strings.Repeat("r", 64) },
	} {
		in := inventory()
		change(&in)
		raw, _ := json.Marshal(in)
		if _, err := ReadInventory(strings.NewReader(string(raw))); err == nil {
			t.Errorf("%s was accepted", what)
		}
	}
}

func TestContentsNameEachFileOnce(t *testing.T) {
	sum := strings.Repeat("0", 64)
	good := Contents{Kind: ContentsKind, Version: 1, Backup: id, MadeAt: time.Now(), Files: []File{{Name: InventoryName, Bytes: 5, SHA256: sum}, {Name: "postgres-0001.dump", Bytes: 7, SHA256: sum, Database: "shop"}}}
	read := func(c Contents) error {
		raw, _ := json.Marshal(c)
		_, err := ReadContents(strings.NewReader(string(raw)))
		return err
	}
	if err := read(good); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"", ".", "..", "../x", "/etc/passwd", `a\b`, ContentsName, InventoryName, ".hidden", "a..b"} {
		bad := good
		bad.Files = append([]File{{Name: InventoryName, SHA256: sum}}, File{Name: name, SHA256: sum})
		if read(bad) == nil {
			t.Errorf("the name %q was accepted", name)
		}
	}
	bad := good
	bad.Files = []File{{Name: "a", Bytes: -1, SHA256: sum}}
	if read(bad) == nil {
		t.Error("a negative size was accepted")
	}
}
