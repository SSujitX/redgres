package httpapi

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/SSujitX/redgres/internal/redisadmin"
)

const shopACLLine = "user shop on sanitize-payload #9f86d081884c7d659a2feaa0c55ad015a3bf4f1b2b0b822cd15d6c15b0f00a08 ~shop:* resetchannels -@all +get"

func callUser(t *testing.T, h http.Handler, method, path, cookie, csrf, body string) (int, map[string]any) {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, authed(method, "/api/v1/redis/users/"+path, cookie, csrf, body))
	if got := rec.Header().Get("Cache-Control"); !strings.HasPrefix(got, "no-store") {
		t.Fatalf("%s %s: Cache-Control = %q", method, path, got)
	}
	var out map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("%s %s: %v: %s", method, path, err, rec.Body.String())
	}
	return rec.Code, out
}

func TestRedisUserKeysAndClear(t *testing.T) {
	srv, mem := keyServer(t, false, false)
	mem.ACLLines = []string{"user default on nopass ~* &* +@all", shopACLLine, strings.Replace(shopACLLine, "user shop on sanitize-payload", "user wide on", 1)}
	mem.ACLLines[2] = strings.Replace(mem.ACLLines[2], "~shop:*", "~*", 1)
	mem.OtherDatabases = map[int]*redisadmin.MemoryKeys{3: {Keys: map[string]*redisadmin.MemoryKey{"shop:cache": {Type: redisadmin.TypeString, Size: 20}}}}
	h := srv.Handler()
	for _, path := range []string{"shop/keys", "shop/refused"} {
		if status, _ := callUser(t, h, http.MethodGet, path, "", "", ""); status != http.StatusUnauthorized {
			t.Fatalf("%s without a session: %d", path, status)
		}
	}
	cookie, csrf := login(t, h)

	status, body := callUser(t, h, http.MethodGet, "shop/keys", cookie, "", "")
	if status != http.StatusOK || body["prefix"] != "shop:" || body["keys"] != 3.0 || body["complete"] != true || len(body["databases"].([]any)) != 2 || len(body["others"].([]any)) != 1 {
		t.Fatalf("keys: %d %v", status, body)
	}
	for path, want := range map[string]int{"wide/keys": http.StatusConflict, "default/keys": http.StatusForbidden, "nobody/keys": http.StatusNotFound, "a%20b/keys": http.StatusBadRequest} {
		if status, body := callUser(t, h, http.MethodGet, path, cookie, "", ""); status != want {
			t.Errorf("%s: %d %v", path, status, body)
		}
	}

	clear := func(user, prefix, password string) (int, map[string]any) {
		t.Helper()
		send, _ := json.Marshal(map[string]string{"prefix_confirmation": prefix, "owner_password": password})
		return callUser(t, h, http.MethodPost, user+"/keys/clear", cookie, csrf, string(send))
	}
	if status, body := clear("shop", "shop:", ownerPassword); status != http.StatusForbidden || len(mem.Keys) != 4 {
		t.Fatalf("switched off: %d %v", status, body)
	}
	srv.cfg.FeatureRedisKeyDelete = true
	if status, _ := callUser(t, h, http.MethodPost, "shop/keys/clear", cookie, "", `{"prefix_confirmation":"shop:","owner_password":"`+ownerPassword+`"}`); status != http.StatusForbidden {
		t.Fatalf("without the CSRF token: %d", status)
	}
	if status, body := clear("shop", "shop:", "wrong"); status != http.StatusForbidden || len(mem.Keys) != 4 {
		t.Fatalf("wrong password: %d %v", status, body)
	}
	if got := lastKeyAudit(t, srv, "redis.keys.clear"); got.outcome != "failure" || got.target != "shop" {
		t.Fatalf("audit of a wrong password: %+v", got)
	}
	if status, body := clear("shop", "shopping", ownerPassword); status != http.StatusConflict || len(mem.Keys) != 4 {
		t.Fatalf("wrong prefix: %d %v", status, body)
	}
	if status, body := clear("wide", "", ownerPassword); status != http.StatusConflict || len(mem.Keys) != 4 {
		t.Fatalf("no prefix: %d %v", status, body)
	}
	status, body = clear("shop", "shop:", ownerPassword)
	if status != http.StatusOK || body["deleted"] != 3.0 || body["complete"] != true || len(mem.Keys) != 2 || len(mem.OtherDatabases[3].Keys) != 0 {
		t.Fatalf("clear: %d %v, %d keys left", status, body, len(mem.Keys))
	}
	if got := lastKeyAudit(t, srv, "redis.keys.clear"); got.outcome != "success" || !strings.Contains(got.metadata, `"deleted":3`) || !strings.Contains(got.metadata, `"key_pattern":"shop:*"`) {
		t.Fatalf("audit: %+v", got)
	}
	assertNoKeyDataKept(t, srv, "")
	var begun int
	if err := srv.audit.DB.QueryRow(`SELECT count(*) FROM audit_events AS a WHERE action = 'redis.keys.clear' AND outcome = 'started' AND target = 'shop'
		AND id < (SELECT id FROM audit_events WHERE request_id = a.request_id AND outcome = 'success')`).Scan(&begun); err != nil || begun != 1 {
		t.Fatalf("written down before the first key goes: %d, %v", begun, err)
	}

	mem.Keys["shop:again"] = &redisadmin.MemoryKey{Type: redisadmin.TypeString}
	mem.WriteErr = errors.New("connection reset")
	if status, body := clear("shop", "shop:", ownerPassword); status != http.StatusServiceUnavailable {
		t.Fatalf("Redis is gone: %d %v", status, body)
	}
}

func TestRedisUserRefusedRoute(t *testing.T) {
	at := time.Date(2026, 12, 28, 9, 0, 0, 0, time.UTC)
	mem := &redisadmin.MemoryClient{ACLLines: []string{shopACLLine}, Log: []redisadmin.ACLLogEntry{
		{Count: 214, Reason: redisadmin.RefusedCommand, Object: "eval", Username: "shop", Command: "eval", First: at, Last: at.Add(time.Hour)},
		{Count: 2, Reason: redisadmin.RefusedKey, Object: "cart:4711:secret-name", Username: "shop", Command: "get", First: at, Last: at},
	}}
	srv := testServerWithRedis(t, redisadmin.NewService(mem))
	seedOwner(t, srv)
	h := srv.Handler()
	cookie, _ := login(t, h)
	status, body := callUser(t, h, http.MethodGet, "shop/refused", cookie, "", "")
	found, _ := body["refused"].([]any)
	if status != http.StatusOK || len(found) != 2 {
		t.Fatalf("%d %v", status, body)
	}
	first, second := found[0].(map[string]any), found[1].(map[string]any)
	if first["command"] != "eval" || first["count"] != 214.0 || first["can_allow"] != true || first["last_at"] != "2026-12-28T10:00:00Z" || second["name_start"] != "cart:…" {
		t.Fatalf("%v", found)
	}
	if status, _ := callUser(t, h, http.MethodGet, "nobody/refused", cookie, "", ""); status != http.StatusNotFound {
		t.Fatalf("nobody: %d", status)
	}
	mem.LogErr = errors.New("NOPERM User redis-admin has no permissions to run the 'acl|log' command")
	status, body = callUser(t, h, http.MethodGet, "shop/refused", cookie, "", "")
	if _, message := keyError(body); status != http.StatusForbidden || !strings.Contains(message, "+acl|log") {
		t.Fatalf("no right: %d %v", status, body)
	}
	mem.LogErr = redisadmin.ErrTooLarge
	status, body = callUser(t, h, http.MethodGet, "shop/refused", cookie, "", "")
	if _, message := keyError(body); status != http.StatusConflict || !strings.Contains(message, "ACL LOG RESET") {
		t.Fatalf("a name of many megabytes: %d %v", status, body)
	}
}

func TestRedisUserEndsConnections(t *testing.T) {
	mem := &redisadmin.MemoryClient{ACLLines: []string{shopACLLine}, Connections: map[string]int64{"shop": 4}}
	srv := testServerWithRedis(t, redisadmin.NewService(mem))
	seedOwner(t, srv)
	h := srv.Handler()
	cookie, csrf := login(t, h)
	if status, body := callUser(t, h, http.MethodPost, "shop/credentials/rotate", cookie, csrf, ""); status != http.StatusOK || body["connections_ended"] != nil || len(mem.KillCalls) != 0 {
		t.Fatalf("rotate without a body: %d %v", status, body)
	}
	if status, body := callUser(t, h, http.MethodPost, "shop/credentials/rotate", cookie, csrf, `{"end_connections":true}`); status != http.StatusOK || body["connections_ended"] != 4.0 {
		t.Fatalf("rotate and end: %d %v", status, body)
	}
	if status, body := callUser(t, h, http.MethodPost, "shop/disable", cookie, csrf, ""); status != http.StatusOK || body["connections_ended"] != 0.0 {
		t.Fatalf("disable: %d %v", status, body)
	}
	if got := lastKeyAudit(t, srv, "redis.user.disable"); !strings.Contains(got.metadata, `"connections_ended":0`) {
		t.Fatalf("audit: %+v", got)
	}
}

func TestRedisUserPatchNamesRulesByHand(t *testing.T) {
	mem := &redisadmin.MemoryClient{ACLLines: []string{shopACLLine + " +flushdb +config|get"}}
	srv := testServerWithRedis(t, redisadmin.NewService(mem))
	seedOwner(t, srv)
	h := srv.Handler()
	cookie, csrf := login(t, h)
	status, body := callUser(t, h, http.MethodGet, "shop", cookie, "", "")
	if user := body["user"].(map[string]any); status != http.StatusOK || len(user["by_hand"].([]any)) != 2 {
		t.Fatalf("detail: %d %v", status, body)
	}
	status, body = callUser(t, h, http.MethodPatch, "shop", cookie, csrf, `{"key_pattern":"shop","preset":"app"}`)
	if _, message := keyError(body); status != http.StatusConflict || !strings.Contains(message, "+config|get +flushdb") && !strings.Contains(message, "+flushdb +config|get") || len(mem.ACLSetUserCalls) != 0 {
		t.Fatalf("not agreed: %d %v", status, body)
	}
	status, body = callUser(t, h, http.MethodPatch, "shop", cookie, csrf, `{"key_pattern":"shop","preset":"app","drop_rules":["+flushdb","+config|get"]}`)
	if user, _ := body["user"].(map[string]any); status != http.StatusOK || user["preset"] != "app" || len(user["by_hand"].([]any)) != 0 || len(user["channels"].([]any)) == 0 {
		t.Fatalf("agreed: %d %v", status, body)
	}
}
