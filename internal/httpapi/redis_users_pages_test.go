package httpapi

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/SSujitX/redgres/internal/redisadmin"
)

type redisUsersPage struct {
	State string `json:"state"`
	Users []struct {
		Username string `json:"username"`
	} `json:"users"`
	Total      int    `json:"total"`
	Truncated  bool   `json:"truncated"`
	NextCursor string `json:"next_cursor"`
	Error      struct {
		Fields map[string]string `json:"fields"`
	} `json:"error"`
}

func TestTheRedisUsersComeInPages(t *testing.T) {
	client := &redisadmin.MemoryClient{ACLLines: []string{"user default on nopass ~* &* +@all"}}
	for i := range 1200 {
		client.ACLLines = append(client.ACLLines, fmt.Sprintf("user shop-%04d on ~shop-%04d:* resetchannels -@all +ping", i, i))
	}
	srv := testServerWithRedis(t, redisadmin.NewService(client))
	seedOwner(t, srv)
	h := srv.Handler()
	cookie, csrf := login(t, h)
	get := func(query url.Values) (int, redisUsersPage) {
		t.Helper()
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, authed(http.MethodGet, "/api/v1/redis/users?"+query.Encode(), cookie, csrf, ""))
		var page redisUsersPage
		if err := json.Unmarshal(rec.Body.Bytes(), &page); err != nil {
			t.Fatal(err)
		}
		return rec.Code, page
	}

	// A program that knows no pages gets what it always got.
	code, first := get(nil)
	if code != http.StatusOK || len(first.Users) != 500 || !first.Truncated || first.Users[0].Username != "default" {
		t.Fatalf("%d, %d users, truncated %t", code, len(first.Users), first.Truncated)
	}

	seen := map[string]bool{}
	query, pages := url.Values{"limit": {"200"}}, 0
	for {
		_, page := get(query)
		pages++
		if page.Total != 1201 {
			t.Fatalf("total = %d", page.Total)
		}
		for _, user := range page.Users {
			if seen[user.Username] {
				t.Fatalf("%s came twice", user.Username)
			}
			seen[user.Username] = true
		}
		if page.Truncated != (page.NextCursor != "") {
			t.Fatalf("truncated %t with the cursor %q", page.Truncated, page.NextCursor)
		}
		if !page.Truncated {
			break
		}
		query.Set("cursor", page.NextCursor)
	}
	if pages != 7 || len(seen) != 1201 {
		t.Fatalf("%d pages with %d users", pages, len(seen))
	}

	_, found := get(url.Values{"q": {" SHOP-11 "}, "limit": {"60"}})
	if found.Total != 100 || len(found.Users) != 60 || found.Users[0].Username != "shop-1100" || !found.Truncated {
		t.Fatalf("the search found %d, %d on the page", found.Total, len(found.Users))
	}
	if _, none := get(url.Values{"q": {"nobody"}}); none.State != "ok" || none.Users == nil || none.Total != 0 || none.Truncated {
		t.Fatalf("nothing found: %+v", none)
	}

	for field, value := range map[string]string{"q": strings.Repeat("a", 129), "cursor": "a1:5", "limit": "many"} {
		if code, page := get(url.Values{field: {value}}); code != http.StatusBadRequest || page.Error.Fields[field] == "" {
			t.Fatalf("%s=%q: %d %+v", field, value, code, page.Error.Fields)
		}
	}
}
