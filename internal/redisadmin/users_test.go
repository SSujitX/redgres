package redisadmin

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
)

func manyUsers(n int) *MemoryClient {
	lines := make([]string, n)
	for i := range lines {
		// Redis lists them in no order that a person would expect.
		lines[n-1-i] = fmt.Sprintf("user shop-%04d on ~shop-%04d:* resetchannels -@all +ping", i, i)
	}
	return &MemoryClient{ACLLines: lines}
}

func TestListUsersHasAPageForEveryone(t *testing.T) {
	ctx := context.Background()
	svc := NewService(manyUsers(5000))
	first, err := svc.ListUsers(ctx, UserQuery{})
	if err != nil || len(first.Users) != MaxUserPage || !first.Truncated || first.Total != 5000 || first.Users[0].Username != "shop-0000" {
		t.Fatalf("%d of %d, %v, %v", len(first.Users), first.Total, first.Truncated, err)
	}
	seen := []string{}
	for query := (UserQuery{Limit: 300}); ; {
		page, err := svc.ListUsers(ctx, query)
		if err != nil {
			t.Fatal(err)
		}
		if page.Total != 5000 || page.Truncated != (page.Next != "") {
			t.Fatalf("after %q: total %d, truncated %v, next %q", query.After, page.Total, page.Truncated, page.Next)
		}
		for _, user := range page.Users {
			seen = append(seen, user.Username)
		}
		if !page.Truncated {
			break
		}
		query.After = page.Next
	}
	if len(seen) != 5000 || !slices.IsSorted(seen) || len(slices.Compact(seen)) != 5000 {
		t.Fatalf("%d users on all pages", len(seen))
	}
	found, err := svc.ListUsers(ctx, UserQuery{Q: "SHOP-49", Limit: 10})
	if err != nil || found.Total != 100 || len(found.Users) != 10 || found.Users[0].Username != "shop-4900" || !found.Truncated {
		t.Fatalf("%+v, %v", found, err)
	}
	// Whoever is deleted between two pages moves neither of them.
	if _, err := svc.DeleteUser(ctx, found.Next); err != nil {
		t.Fatal(err)
	}
	next, err := svc.ListUsers(ctx, UserQuery{Q: "shop-49", Limit: 10, After: found.Next})
	if err != nil || next.Users[0].Username != "shop-4910" || next.Total != 99 {
		t.Fatalf("%+v, %v", next, err)
	}
	if none, err := svc.ListUsers(ctx, UserQuery{Q: "none"}); err != nil || none.Users == nil || len(none.Users) != 0 || none.Total != 0 || none.Truncated {
		t.Fatalf("%+v, %v", none, err)
	}
}

// Only the keys of a user need the rules of all others.
func TestOneUserDoesNotAskForAll(t *testing.T) {
	ctx := context.Background()
	mem := manyUsers(3)
	mem.ACLListErr = errors.New("a look at everybody")
	svc := NewService(onlyTheOne{mem})
	for name, do := range map[string]func() error{
		"get":      func() error { _, err := svc.GetUser(ctx, "shop-0001"); return err },
		"search":   func() error { _, err := svc.Search(ctx, "shop", 5); return err },
		"password": func() error { _, err := svc.HasPassword(ctx, "shop-0001", "x"); return err },
		"refused":  func() error { _, err := svc.Refused(ctx, "shop-0001"); return err },
		"rotate":   func() error { _, err := svc.RotateUser(ctx, "shop-0001", false); return err },
		"disable":  func() error { _, err := svc.SetEnabled(ctx, "shop-0001", false); return err },
		"rules": func() error {
			_, err := svc.UpdatePermissions(ctx, "shop-0001", "shop", PresetApp, "", nil, nil)
			return err
		},
		"create": func() error { _, err := svc.CreateUser(ctx, "news", "news", PresetApp, "", nil); return err },
		"clear":  func() error { _, err := svc.ClearUserKeys(ctx, "shop-0002", "shop-0002"); return err },
		"delete": func() error { _, err := svc.DeleteUser(ctx, "shop-0000"); return err },
	} {
		if err := do(); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := svc.UserKeys(ctx, "shop-0002"); err == nil {
		t.Error("the keys of a user say nothing about the others")
	}
}

// Redis blocks while it writes out everybody, so a small page of many users is read one by one.
func TestAPageAsksRedisTheCheaperWay(t *testing.T) {
	ctx := context.Background()
	mem := manyUsers(5000)
	svc := NewService(mem)
	for limit, lists := range map[int]int{100: 0, 500: 1} {
		// The pretend ACL USERS and ACL GETUSER read the same lines.
		only := &countLists{MemoryClient: mem}
		svc.client = only
		if page, err := svc.ListUsers(ctx, UserQuery{Limit: limit, After: "shop-0099"}); err != nil || len(page.Users) != limit || page.Users[0].Username != "shop-0100" || only.lists != lists {
			t.Errorf("a page of %d asked for everybody %d times: %v", limit, only.lists, err)
		}
	}
	// So many that one answer cannot hold them.
	svc.client = &countLists{MemoryClient: mem, err: ErrTooLarge}
	if page, err := svc.ListUsers(ctx, UserQuery{}); err != nil || len(page.Users) != 500 {
		t.Errorf("%d users, %v", len(page.Users), err)
	}
}

type countLists struct {
	*MemoryClient
	lists int
	err   error
}

func (c *countLists) ACLList(ctx context.Context) ([]string, error) {
	if c.lists++; c.err != nil {
		return nil, c.err
	}
	return c.MemoryClient.ACLList(ctx)
}

// onlyTheOne answers questions about single users, and fails ACL LIST.
type onlyTheOne struct{ *MemoryClient }

func (c onlyTheOne) answering() *MemoryClient {
	c.ACLListErr = nil
	return c.MemoryClient
}

func (c onlyTheOne) ACLUsernames(ctx context.Context) ([]string, error) {
	defer func(err error) { c.ACLListErr = err }(c.ACLListErr)
	return c.answering().ACLUsernames(ctx)
}

func (c onlyTheOne) ACLUserLines(ctx context.Context, usernames ...string) ([]string, error) {
	defer func(err error) { c.ACLListErr = err }(c.ACLListErr)
	return c.answering().ACLUserLines(ctx, usernames...)
}

func TestUserKeysNamesEveryoneWithTheSameKeys(t *testing.T) {
	svc := NewService(&MemoryClient{ACLLines: []string{
		"user default on nopass ~* &* +@all",
		"user shop on #00 ~shop:* resetchannels -@all +get",
		"user part on ~shop:cart:* resetchannels -@all +get",
		"user second on ~news:* ~shop:x resetchannels -@all +get",
		"user reads on ~news:* %R~shop:* resetchannels -@all +get",
		"user chosen on ~news:* resetchannels -@all +get (~shop:* resetchannels -@all +set)",
		"user all on ~* &* -@all +get",
		"user shopping on ~shopping:* resetchannels &shop:* -@all +get",
		"user none on resetchannels -@all",
	}})
	found, err := svc.UserKeys(context.Background(), "shop")
	if err != nil || strings.Join(found.Others, " ") != "all chosen part reads second" {
		t.Fatalf("%v, %v", found.Others, err)
	}
}

func TestACLLineReadsBothFormsOfAnAnswer(t *testing.T) {
	const want = "user shop on sanitize-payload #aa #bb ~shop:* %R~all:* resetchannels &shop:* -@all +get (~x:* resetchannels -@all +set) (&* +@all)"
	selectors := []any{
		[]any{"commands", "-@all +set", "keys", "~x:*", "channels", ""},
		map[any]any{"commands": "+@all", "keys": "", "channels": "&*"},
	}
	pairs := []any{"flags", []any{"on", "sanitize-payload"}, "passwords", []any{"aa", "bb"}, "commands", "-@all +get",
		"keys", "~shop:* %R~all:*", "channels", "&shop:*", "selectors", selectors}
	fields := map[any]any{}
	for pair := range slices.Chunk(pairs, 2) {
		fields[pair[0]] = pair[1]
	}
	for _, answer := range []any{pairs, fields} {
		if got := aclLine("shop", answer); got != want {
			t.Errorf("%s\nwant\n%s", got, want)
		}
	}
	if got := aclLine("new", []any{"flags", []any{"off"}, "passwords", []any{}, "commands", "-@all", "keys", "", "channels", "", "selectors", []any{}}); got != "user new off resetchannels -@all" {
		t.Errorf("a new user: %s", got)
	}
}
