package httpapi

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/SSujitX/redgres/internal/redisadmin"
)

func TestRedisMutationsReportACLPersistence(t *testing.T) {
	for _, tc := range []struct {
		name    string
		saveErr error
		want    bool
	}{
		{"saved", nil, true},
		{"memory only", errors.New("ERR not configured to use an ACL file canary-secret"), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mem := &redisadmin.MemoryClient{ACLLines: []string{"user other_app on ~other:* -@all +ping"}, ACLSaveErr: tc.saveErr}
			srv := testServerWithRedis(t, redisadmin.NewService(mem))
			seedOwner(t, srv)
			h := srv.Handler()
			cookie, csrf := login(t, h)
			for _, step := range []struct {
				action, method, path, body string
				status                     int
			}{
				{"redis.user.create", http.MethodPost, "/api/v1/redis/users", redisCreateBody, http.StatusCreated},
				{"redis.user.disable", http.MethodPost, "/api/v1/redis/users/project_a/disable", "", http.StatusOK},
				{"redis.user.enable", http.MethodPost, "/api/v1/redis/users/project_a/enable", "", http.StatusOK},
				{"redis.user.update", http.MethodPatch, "/api/v1/redis/users/project_a", `{"key_pattern":"project_a","preset":"read-only"}`, http.StatusOK},
				{"redis.user.rotate", http.MethodPost, "/api/v1/redis/users/project_a/credentials/rotate", "", http.StatusOK},
				{"redis.user.delete", http.MethodDelete, redisDeletePath, redisDeleteConfirmBody, http.StatusOK},
			} {
				rec := httptest.NewRecorder()
				h.ServeHTTP(rec, authed(step.method, step.path, cookie, csrf, step.body))
				if rec.Code != step.status {
					t.Fatalf("%s: status = %d body = %s", step.action, rec.Code, rec.Body.Bytes())
				}
				var body map[string]any
				if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
					t.Fatal(err)
				}
				if got, ok := body["acl_persisted"].(bool); !ok || got != tc.want {
					t.Fatalf("%s: acl_persisted = %#v want %v", step.action, body["acl_persisted"], tc.want)
				}
				if strings.Contains(rec.Body.String(), "canary-secret") {
					t.Fatalf("%s leaked the dependency error", step.action)
				}
				var meta string
				if err := srv.db.QueryRow(`SELECT metadata FROM audit_events WHERE action = ? ORDER BY id DESC LIMIT 1`, step.action).Scan(&meta); err != nil {
					t.Fatalf("%s audit: %v", step.action, err)
				}
				want := `"persisted":false`
				if tc.want {
					want = `"persisted":true`
				}
				if !strings.Contains(meta, want) {
					t.Fatalf("%s audit metadata = %s", step.action, meta)
				}
			}
		})
	}
}

func TestRedisStatusReportsACLPersistence(t *testing.T) {
	for path, want := range map[string]string{"/data/users.acl": "file", "": "memory"} {
		srv := testServerWithRedis(t, redisadmin.NewService(&redisadmin.MemoryClient{InfoText: sampleRedisInfo, ACLFilePath: path}))
		seedOwner(t, srv)
		h := srv.Handler()
		cookie, csrf := login(t, h)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, authed(http.MethodGet, "/api/v1/redis/status", cookie, csrf, ""))
		var body map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		if rec.Code != http.StatusOK || body["acl_persistence"] != want {
			t.Fatalf("aclfile %q: status = %d body = %s", path, rec.Code, rec.Body.Bytes())
		}
		if path != "" && strings.Contains(rec.Body.String(), path) {
			t.Fatal("status leaked the server file path")
		}
	}
}
