package backupwork

import (
	"encoding/json"
	"fmt"
	"runtime"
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

// A file from somebody else must not end the service, or PostgreSQL beside it.
func TestASmallInventoryDoesNotTakeAllMemory(t *testing.T) {
	list := func(element string, n int) string {
		return "[" + strings.TrimSuffix(strings.Repeat(element+",", n), ",") + "]"
	}
	many := 1 << 19
	for what, read := range map[string]func() error{
		"empty databases":       func() error { return readText(`{"databases":` + list("{}", many) + `}`) },
		"numbers for databases": func() error { return readText(`{"databases":` + list("0", many) + `}`) },
		"rights in many lists": func() error {
			return readText(`{"databases":[{"extensions":` + list(`{"grants":`+list("{}", maxList)+`}`, 200) + `}]}`)
		},
		"files": func() error {
			_, err := ReadContents(strings.NewReader(`{"files":` + list("{}", many) + `}`))
			return err
		},
	} {
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		err := read()
		runtime.ReadMemStats(&after)
		if took := (after.TotalAlloc - before.TotalAlloc) >> 20; err == nil || took > 64 {
			t.Errorf("%s: %v, and %d MiB were used", what, err, took)
		}
	}

	// As much as a big server has.
	in := inventory()
	shop := in.Databases[0]
	in.Databases, shop.Tables = nil, map[string]int64{}
	for i := range 200 {
		shop.Tables[fmt.Sprintf("public.table_%d", i)] = int64(i)
	}
	for i := range 1000 {
		shop.Name = fmt.Sprintf("shop_%d", i)
		in.Databases = append(in.Databases, shop)
	}
	raw, _ := json.Marshal(in)
	if err := readText(string(raw)); err != nil {
		t.Errorf("1000 databases with 200 tables each, %d bytes: %v", len(raw), err)
	}
}

func readText(text string) error {
	_, err := ReadInventory(strings.NewReader(text))
	return err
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
	for _, at := range []string{"9999-12-31T23:59:59-23:59", "0000-01-01T00:00:00Z", "1969-12-31T23:59:59Z", "3000-01-01T00:00:00Z"} {
		bad := good
		if bad.MadeAt, _ = time.Parse(time.RFC3339, at); read(bad) == nil {
			t.Errorf("the date %s was accepted", at)
		}
	}
	bad := good
	bad.Files = []File{{Name: "a", Bytes: -1, SHA256: sum}}
	if read(bad) == nil {
		t.Error("a negative size was accepted")
	}
}
