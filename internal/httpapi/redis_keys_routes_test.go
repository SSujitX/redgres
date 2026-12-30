package httpapi

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/SSujitX/redgres/internal/redisadmin"
)

const (
	keyCanaryName  = "shop:session:canary-token-1"
	keyCanaryValue = "canary-value"
)

func keyID(name string) string { return base64.RawURLEncoding.EncodeToString([]byte(name)) }

func keyServer(t *testing.T, edit, del bool) (*Server, *redisadmin.MemoryClient) {
	t.Helper()
	ttl := int64(60_000)
	mem := &redisadmin.MemoryClient{Size: 4, MemoryKeys: redisadmin.MemoryKeys{Keys: map[string]*redisadmin.MemoryKey{
		keyCanaryName: {Type: redisadmin.TypeString, Text: keyCanaryValue, TTLMS: &ttl, Size: 80},
		"shop:cart":   {Type: redisadmin.TypeHash, Hash: map[string]string{"a": "1", "b": "\x00"}},
		"\xff\x00":    {Type: redisadmin.TypeString, Text: "\xff"},
		"module":      {Type: "ReJSON-RL"},
	}}}
	srv := testServerWithRedis(t, redisadmin.NewService(mem))
	srv.cfg.FeatureRedisKeyEdit = edit
	srv.cfg.FeatureRedisKeyDelete = del
	seedOwner(t, srv)
	return srv, mem
}

func callKeys(t *testing.T, h http.Handler, method, path, cookie, csrf, body string) (int, map[string]any) {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, authed(method, "/api/v1/redis/keys"+path, cookie, csrf, body))
	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		t.Fatalf("%s %s: Cache-Control = %q", method, path, got)
	}
	var out map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("%s %s: %v: %s", method, path, err, rec.Body.String())
	}
	return rec.Code, out
}

func keyError(body map[string]any) (code, message string) {
	e, _ := body["error"].(map[string]any)
	code, _ = e["code"].(string)
	message, _ = e["message"].(string)
	return code, message
}

type keyAudit struct{ target, outcome, metadata string }

func lastKeyAudit(t *testing.T, srv *Server, action string) keyAudit {
	t.Helper()
	var got keyAudit
	if err := srv.db.QueryRow(`SELECT target, outcome, metadata FROM audit_events WHERE action = ? ORDER BY id DESC LIMIT 1`, action).Scan(&got.target, &got.outcome, &got.metadata); err != nil {
		t.Fatal(err)
	}
	return got
}

func assertNoKeyDataKept(t *testing.T, srv *Server, logs string) {
	t.Helper()
	rows, err := srv.db.Query(`SELECT coalesce(target, '') || ' ' || metadata FROM audit_events`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	kept := logs
	for rows.Next() {
		var line string
		if err := rows.Scan(&line); err != nil {
			t.Fatal(err)
		}
		kept += "\n" + line
	}
	for _, secret := range []string{"canary", keyID(keyCanaryName), ownerPassword} {
		if strings.Contains(kept, secret) {
			t.Fatalf("%q was kept: %s", secret, kept)
		}
	}
}

func TestRedisKeyReads(t *testing.T) {
	srv, _ := keyServer(t, false, false)
	h := srv.Handler()
	cookie, _ := login(t, h)

	status, body := callKeys(t, h, http.MethodGet, "/groups", cookie, "", "")
	groups, _ := body["groups"].([]any)
	if status != http.StatusOK || len(groups) != 1 || body["single"] != 2.0 || body["db_size"] != 4.0 || body["scanned"] != 4.0 || body["complete"] != true || body["prefix"] != "" {
		t.Fatalf("groups: %d %v", status, body)
	}
	if g := groups[0].(map[string]any); g["prefix"] != "shop:" || g["count"] != 2.0 || g["deeper"] != true || g["printable"] != true {
		t.Fatalf("group = %v", g)
	}

	status, body = callKeys(t, h, http.MethodGet, "?limit=200", cookie, "", "")
	keys, _ := body["keys"].([]any)
	if status != http.StatusOK || len(keys) != 4 || body["cursor"] != "" {
		t.Fatalf("keys: %d %v", status, body)
	}
	byID := map[string]map[string]any{}
	for _, item := range keys {
		key := item.(map[string]any)
		byID[key["id"].(string)] = key
	}
	if k := byID[keyID(keyCanaryName)]; k["name"] != keyCanaryName || k["ttl_ms"] != 60000.0 || k["size_bytes"] != 80.0 || k["length"] != 12.0 || k["preview"] != keyCanaryValue {
		t.Fatalf("string key = %v", k)
	}
	if k := byID[keyID("\xff\x00")]; k["printable"] != false || k["name"] != `"\xff\x00"` || k["preview"] != `"\xff"` || k["ttl_ms"] != nil {
		t.Fatalf("binary key = %v", k)
	}
	if k := byID[keyID("module")]; k["type"] != "ReJSON-RL" || k["preview"] != nil {
		t.Fatalf("module key = %v", k)
	}

	status, body = callKeys(t, h, http.MethodGet, "/value?id="+keyID(keyCanaryName), cookie, "", "")
	if status != http.StatusOK || body["text"] != keyCanaryValue || body["cut"] != false || body["printable"] != true || body["cursor"] != "" || len(body["entries"].([]any)) != 0 {
		t.Fatalf("string: %d %v", status, body)
	}
	status, body = callKeys(t, h, http.MethodGet, "/value?id="+keyID("shop:cart"), cookie, "", "")
	entries := body["entries"].([]any)
	if status != http.StatusOK || body["text"] != nil || len(entries) != 2 {
		t.Fatalf("hash: %d %v", status, body)
	}
	if e := entries[1].(map[string]any); e["field"] != "b" || e["value"] != `"\x00"` || e["printable"] != false || e["cut"] != false {
		t.Fatalf("binary entry = %v", e)
	}
	assertNoKeyDataKept(t, srv, "")
}

func TestRedisKeyReadRefusals(t *testing.T) {
	srv, mem := keyServer(t, false, false)
	h := srv.Handler()
	cookie, _ := login(t, h)
	for path, want := range map[string]int{
		"?limit=0":                           http.StatusBadRequest,
		"?limit=201":                         http.StatusBadRequest,
		"?limit=x":                           http.StatusBadRequest,
		"?type=module":                       http.StatusBadRequest,
		"?cursor=17":                         http.StatusBadRequest,
		"?q=" + strings.Repeat("a", 1025):    http.StatusBadRequest,
		"?q=%zz":                             http.StatusBadRequest,
		"/value":                             http.StatusBadRequest,
		"/value?id=a*b":                      http.StatusBadRequest,
		"/value?id=YQ==":                     http.StatusBadRequest,
		"/value?id=YR":                       http.StatusBadRequest,
		"/value?id=YQ%0A":                    http.StatusBadRequest,
		"/value?id=" + keyID("absent"):       http.StatusNotFound,
		"/value?cursor=x&id=" + keyID("mod"): http.StatusNotFound,
		"/value?cursor=x&id=" + keyID("shop:cart"): http.StatusBadRequest,
	} {
		if status, body := callKeys(t, h, http.MethodGet, path, cookie, "", ""); status != want {
			t.Errorf("%s: %d %v, want %d", path, status, body, want)
		}
	}
	for text, want := range map[string]string{
		"NOPERM User worker has no permissions to run the 'scan' command": redisKeyDeniedMessage,
		"dial tcp 10.9.8.7:6379: refused":                                 redisUnavailableMessage,
	} {
		mem.Err = errors.New(text)
		for _, path := range []string{"", "/value?id=" + keyID("module")} {
			if _, body := callKeys(t, h, http.MethodGet, path, cookie, "", ""); !strings.Contains(fmt.Sprint(body), want) || strings.Contains(fmt.Sprint(body), text) {
				t.Errorf("%q on %q: %v", text, path, body)
			}
		}
	}
	mem.Err = redisadmin.ErrTooLarge
	if status, body := callKeys(t, h, http.MethodGet, "/value?id="+keyID("module"), cookie, "", ""); status != http.StatusConflict ||
		!strings.Contains(fmt.Sprint(body), "over 16 MB, or about 200,000 fields. Redgres does not load it.") {
		t.Errorf("too large: %d %v", status, body)
	}
	mem.Err, mem.ReplyLimit = nil, 5
	for _, path := range []string{"", "/groups"} {
		status, body := callKeys(t, h, http.MethodGet, path, cookie, "", "")
		if _, message := keyError(body); status != http.StatusConflict || message != redisKeyNamesMessage {
			t.Errorf("long names on %q: %d %v", path, status, body)
		}
	}
	srv.redis = nil
	if status, _ := callKeys(t, h, http.MethodGet, "/groups", cookie, "", ""); status != http.StatusServiceUnavailable {
		t.Errorf("not configured: %d", status)
	}
	if status, _ := callKeys(t, h, http.MethodGet, "", "", "", ""); status != http.StatusUnauthorized {
		t.Errorf("no session: %d", status)
	}
}

func editBody(name, password, changes string) string {
	return `{"id":"` + keyID(name) + `","type":"` + map[bool]string{true: "hash", false: "string"}[name == "shop:cart"] + `","owner_password":"` + password + `","changes":[` + changes + `]}`
}

func TestRedisKeySwitchesAreCheckedBeforeTheBody(t *testing.T) {
	srv, mem := keyServer(t, false, false)
	h := srv.Handler()
	cookie, csrf := login(t, h)
	before := countAuditEvents(t, srv)
	for _, tc := range []struct{ method, path, message string }{
		{http.MethodPatch, "/value", redisKeyEditOffMessage},
		{http.MethodPatch, "/expiry", redisKeyEditOffMessage},
		{http.MethodDelete, "", redisKeyDeleteOffMessage},
	} {
		status, body := callKeys(t, h, tc.method, tc.path, cookie, csrf, `{"not json`)
		code, message := keyError(body)
		if status != http.StatusForbidden || code != CodeForbidden || message != tc.message {
			t.Errorf("%s %s: %d %v", tc.method, tc.path, status, body)
		}
		if status, body := callKeys(t, h, tc.method, tc.path, cookie, "", `{}`); status != http.StatusForbidden || !strings.Contains(fmt.Sprint(body), CodeCSRFInvalid) {
			t.Errorf("%s %s without CSRF: %d %v", tc.method, tc.path, status, body)
		}
	}
	if len(mem.Writes) != 0 || countAuditEvents(t, srv) != before+3 {
		t.Fatal("a switched-off change was made, or not written down")
	}
	// One switch does not allow the other.
	srv.cfg.FeatureRedisKeyEdit = true
	if status, _ := callKeys(t, h, http.MethodDelete, "", cookie, csrf, `{}`); status != http.StatusForbidden {
		t.Errorf("delete with only edit on: %d", status)
	}
}

func TestRedisKeyEdit(t *testing.T) {
	srv, mem := keyServer(t, true, false)
	var logs bytes.Buffer
	srv.log = slog.New(slog.NewTextHandler(&logs, nil))
	h := srv.Handler()
	cookie, csrf := login(t, h)
	good := `{"op":"set","value":"canary-new","expected":"` + keyCanaryValue + `"}`

	status, body := callKeys(t, h, http.MethodPatch, "/value", cookie, csrf, editBody(keyCanaryName, "wrong-canary", good))
	if code, _ := keyError(body); status != http.StatusForbidden || code != CodeReauthRequired || len(mem.Writes) != 0 {
		t.Fatalf("wrong password: %d %v", status, body)
	}
	if got := lastKeyAudit(t, srv, "redis.keys.update"); got != (keyAudit{"shop:*", "failure", "{}"}) {
		t.Fatalf("audit = %+v", got)
	}

	status, body = callKeys(t, h, http.MethodPatch, "/value", cookie, csrf, editBody(keyCanaryName, ownerPassword, good))
	if status != http.StatusOK || body["changed"] != 1.0 || body["exists"] != true || mem.Keys[keyCanaryName].Text != "canary-new" || mem.Keys[keyCanaryName].TTLMS == nil {
		t.Fatalf("edit: %d %v", status, body)
	}
	if got := lastKeyAudit(t, srv, "redis.keys.update"); got != (keyAudit{"shop:*", "success", `{"removed":0,"set":1,"type":"string"}`}) {
		t.Fatalf("audit = %+v", got)
	}

	// The same request again: the value is no longer the one that was read.
	status, body = callKeys(t, h, http.MethodPatch, "/value", cookie, csrf, editBody(keyCanaryName, ownerPassword, good))
	if code, message := keyError(body); status != http.StatusConflict || code != CodeConflict || message != redisKeyConflictMessage {
		t.Fatalf("conflict: %d %v", status, body)
	}
	if got := lastKeyAudit(t, srv, "redis.keys.update"); got != (keyAudit{"shop:*", "failure", `{"type":"string"}`}) {
		t.Fatalf("audit = %+v", got)
	}

	status, body = callKeys(t, h, http.MethodPatch, "/value", cookie, csrf, editBody("shop:cart", ownerPassword, `{"op":"remove","field":"a","expected":"1"},{"op":"remove","field":"b"}`))
	if status != http.StatusOK || body["exists"] != false || body["changed"] != 2.0 {
		t.Fatalf("remove all: %d %v", status, body)
	}
	assertNoKeyDataKept(t, srv, logs.String())
}

func TestRedisKeyEditBadRequests(t *testing.T) {
	srv, mem := keyServer(t, true, true)
	h := srv.Handler()
	cookie, csrf := login(t, h)
	before := countAuditEvents(t, srv)
	many := strings.TrimSuffix(strings.Repeat(`{"op":"remove","field":"a"},`, 101), ",")
	ids := strings.TrimSuffix(strings.Repeat(`"YQ",`, 501), ",")
	cases := map[string]struct{ method, path, body, message string }{
		"no changes":     {http.MethodPatch, "/value", editBody("k", ownerPassword, ""), "Invalid change"},
		"101 changes":    {http.MethodPatch, "/value", editBody("k", ownerPassword, many), "Invalid change"},
		"no id":          {http.MethodPatch, "/value", `{"owner_password":"x","changes":[]}`, "Invalid key"},
		"no type":        {http.MethodPatch, "/value", `{"id":"YQ","owner_password":"x","changes":[{"op":"remove","field":"a"}]}`, "Send the type of the key as you loaded it"},
		"bad id":         {http.MethodPatch, "/value", `{"id":"a b","changes":[]}`, "Invalid key"},
		"unknown field":  {http.MethodPatch, "/value", `{"id":"YQ","force":true}`, "Unknown field"},
		"too large":      {http.MethodPatch, "/value", editBody("k", ownerPassword, `{"op":"set","expected":"","value":"`+strings.Repeat("x", 64<<10)+`"}`), "Request body is too large"},
		"no expiry":      {http.MethodPatch, "/expiry", `{"id":"YQ","owner_password":"x"}`, "Invalid expiry"},
		"expiry 0":       {http.MethodPatch, "/expiry", `{"id":"YQ","ttl_seconds":0}`, "Invalid expiry"},
		"expiry 1.5":     {http.MethodPatch, "/expiry", `{"id":"YQ","ttl_seconds":1.5}`, "Invalid expiry"},
		"expiry text":    {http.MethodPatch, "/expiry", `{"id":"YQ","ttl_seconds":"60"}`, "Invalid expiry"},
		"expiry forever": {http.MethodPatch, "/expiry", `{"id":"YQ","ttl_seconds":99999999999}`, "Invalid expiry"},
		"no ids":         {http.MethodDelete, "", `{"ids":[]}`, "Select between 1 and 500 keys"},
		"501 ids":        {http.MethodDelete, "", `{"ids":[` + ids + `]}`, "Select between 1 and 500 keys"},
		"one bad id":     {http.MethodDelete, "", `{"ids":["YQ","*"]}`, "Invalid key"},
	}
	for name, tc := range cases {
		status, body := callKeys(t, h, tc.method, tc.path, cookie, csrf, tc.body)
		if code, message := keyError(body); status != http.StatusBadRequest || code != CodeValidationError || message != tc.message {
			t.Errorf("%s: %d %v", name, status, body)
		}
	}
	if len(mem.Writes) != 0 || countAuditEvents(t, srv) != before+len(cases) {
		t.Fatal("a bad request changed something, or was not written down")
	}
}

func TestRedisKeyChangeFailuresAreNamed(t *testing.T) {
	srv, mem := keyServer(t, true, true)
	h := srv.Handler()
	cookie, csrf := login(t, h)
	for _, tc := range []struct {
		err     error
		status  int
		message string
	}{
		{redisadmin.ErrPermissionDenied, http.StatusForbidden, redisKeyDeniedMessage},
		{redisadmin.ErrRefused, http.StatusServiceUnavailable, redisKeyRefusedMessage},
		{redisadmin.ErrTooLarge, http.StatusConflict, "This key holds a value too large for Redgres to load: over 16 MB, or about 200,000 fields. Nothing was saved."},
		{redisadmin.ErrOutcomeUnknown, http.StatusServiceUnavailable, redisKeyUnknownMessage},
		{errors.New("read tcp 10.9.8.7: reset"), http.StatusServiceUnavailable, redisUnavailableMessage},
	} {
		mem.WriteErr = tc.err
		for _, call := range []struct{ method, path, body string }{
			{http.MethodPatch, "/value", editBody("shop:cart", ownerPassword, `{"op":"set","field":"a","value":"2","expected":"1"}`)},
			{http.MethodPatch, "/expiry", `{"id":"` + keyID("shop:cart") + `","owner_password":"` + ownerPassword + `","ttl_seconds":60}`},
			{http.MethodDelete, "", `{"ids":["` + keyID("shop:cart") + `"],"owner_password":"` + ownerPassword + `"}`},
		} {
			status, body := callKeys(t, h, call.method, call.path, cookie, csrf, call.body)
			if _, message := keyError(body); status != tc.status || message != tc.message {
				t.Errorf("%v on %s %s: %d %v", tc.err, call.method, call.path, status, body)
			}
		}
	}
}

func TestRedisKeyExpiry(t *testing.T) {
	srv, mem := keyServer(t, true, false)
	h := srv.Handler()
	cookie, csrf := login(t, h)
	send := func(name, ttl string) (int, map[string]any) {
		return callKeys(t, h, http.MethodPatch, "/expiry", cookie, csrf, `{"id":"`+keyID(name)+`","owner_password":"`+ownerPassword+`","ttl_seconds":`+ttl+`}`)
	}
	if status, body := send("shop:cart", "3600"); status != http.StatusOK || body["ttl_ms"] != 3600000.0 || *mem.Keys["shop:cart"].TTLMS != 3600000 {
		t.Fatalf("set: %d %v", status, body)
	}
	if got := lastKeyAudit(t, srv, "redis.keys.expire"); got != (keyAudit{"shop:*", "success", `{"type":"hash"}`}) {
		t.Fatalf("audit = %+v", got)
	}
	if status, body := send(keyCanaryName, "null"); status != http.StatusOK || body["ttl_ms"] != nil || mem.Keys[keyCanaryName].TTLMS != nil {
		t.Fatalf("clear: %d %v", status, body)
	}
	if status, body := send("absent", "60"); status != http.StatusConflict {
		t.Fatalf("absent: %d %v", status, body)
	}
	assertNoKeyDataKept(t, srv, "")
}

func TestRedisKeysDelete(t *testing.T) {
	srv, mem := keyServer(t, false, true)
	h := srv.Handler()
	cookie, csrf := login(t, h)
	send := func(password string, names ...string) (int, map[string]any) {
		ids := make([]string, 0, len(names))
		for _, name := range names {
			ids = append(ids, keyID(name))
		}
		raw, _ := json.Marshal(map[string]any{"ids": ids, "owner_password": password})
		return callKeys(t, h, http.MethodDelete, "", cookie, csrf, string(raw))
	}
	if status, _ := send("wrong-canary", keyCanaryName); status != http.StatusForbidden || len(mem.Keys) != 4 {
		t.Fatalf("wrong password: %d", status)
	}
	if got := lastKeyAudit(t, srv, "redis.keys.delete"); got != (keyAudit{"shop:*", "failure", `{"requested":1}`}) {
		t.Fatalf("audit = %+v", got)
	}
	if status, body := send(ownerPassword, keyCanaryName, "\xff\x00", "gone"); status != http.StatusOK || body["deleted"] != 2.0 || len(mem.Keys) != 2 {
		t.Fatalf("delete: %d %v", status, body)
	}
	if got := lastKeyAudit(t, srv, "redis.keys.delete"); got != (keyAudit{"*", "success", `{"deleted":2,"requested":3}`}) {
		t.Fatalf("audit = %+v", got)
	}
	if status, body := send(ownerPassword, "shop:cart"); status != http.StatusOK || body["deleted"] != 1.0 {
		t.Fatalf("delete one: %d %v", status, body)
	}
	if got := lastKeyAudit(t, srv, "redis.keys.delete"); got.target != "shop:*" {
		t.Fatalf("audit = %+v", got)
	}
	assertNoKeyDataKept(t, srv, "")
}

func TestRedisKeyFilterReachesRedis(t *testing.T) {
	srv, _ := keyServer(t, false, false)
	h := srv.Handler()
	cookie, _ := login(t, h)
	query := url.Values{"prefix": {"shop:"}, "q": {"token"}, "type": {"string"}}
	status, body := callKeys(t, h, http.MethodGet, "?"+query.Encode(), cookie, "", "")
	if keys, _ := body["keys"].([]any); status != http.StatusOK || len(keys) != 1 {
		t.Fatalf("filtered: %d %v", status, body)
	}
}
