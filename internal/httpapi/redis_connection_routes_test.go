package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/SSujitX/redgres/internal/config"
	"github.com/SSujitX/redgres/internal/postgresadmin"
	"github.com/SSujitX/redgres/internal/redisadmin"
	"github.com/SSujitX/redgres/internal/secrets"
)

const (
	redisConnectionPath = "/api/v1/redis/users/project_a/connection"
	redisRevealPath     = redisConnectionPath + "/reveal"
)

type redisConnectionFixture struct {
	t     *testing.T
	srv   *Server
	h     http.Handler
	redis *redisadmin.MemoryClient
	vault *postgresadmin.MemoryCatalog

	cookie string
	csrf   string
}

func newRedisConnectionFixture(t *testing.T) *redisConnectionFixture {
	t.Helper()
	f := &redisConnectionFixture{t: t, redis: &redisadmin.MemoryClient{}, vault: &postgresadmin.MemoryCatalog{}}
	f.srv = testServerWithRedis(t, redisadmin.NewService(f.redis))
	f.srv.postgres = postgresadmin.NewServiceWithVaultKey(f.vault, postgresadmin.NewPolicy(config.Config{}), secrets.DeriveVaultKey("a session secret of the test"))
	f.srv.cfg.RedisPublicHost, f.srv.cfg.RedisPublicPort = "redis.example.com", "6379"
	seedOwner(t, f.srv)
	f.h = f.srv.Handler()
	f.cookie, f.csrf = login(t, f.h)
	return f
}

func (f *redisConnectionFixture) send(method, path, body string, want int) map[string]any {
	f.t.Helper()
	rec := httptest.NewRecorder()
	f.h.ServeHTTP(rec, authed(method, path, f.cookie, f.csrf, body))
	if rec.Code != want {
		f.t.Fatalf("%s %s = %d, want %d: %s", method, path, rec.Code, want, rec.Body)
	}
	header := rec.Header()
	if !strings.HasPrefix(header.Get("Cache-Control"), "no-store") {
		f.t.Fatalf("%s %s: Cache-Control = %q", method, path, header.Get("Cache-Control"))
	}
	if path == redisRevealPath && (header.Get("Cache-Control") != "no-store, max-age=0" || header.Get("Pragma") != "no-cache") {
		f.t.Fatalf("a password with the headers %v", header)
	}
	var got map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		f.t.Fatal(err)
	}
	return got
}

func (f *redisConnectionFixture) credential(method, path, body string, want int) map[string]any {
	f.t.Helper()
	credential, _ := f.send(method, path, body, want)["credential"].(map[string]any)
	if len(credential["password"].(string)) != 32 {
		f.t.Fatalf("credential = %v", credential)
	}
	return credential
}

func (f *redisConnectionFixture) saved() string {
	f.t.Helper()
	status, _ := f.savedAndReason()
	return status
}

func (f *redisConnectionFixture) savedAndReason() (string, string) {
	f.t.Helper()
	got := f.send(http.MethodGet, redisConnectionPath, "", http.StatusOK)
	if got["username"] != "project_a" || got["masked_url"] != "rediss://project_a:********@redis.example.com:6379/0" || got["reach"] != "network" {
		f.t.Fatalf("connection = %v", got)
	}
	saved := got["saved_credential"].(map[string]any)
	return saved["status"].(string), saved["reason"].(string)
}

func TestContainersGetAnAddressOfTheirOwn(t *testing.T) {
	f := newRedisConnectionFixture(t)
	created := f.credential(http.MethodPost, "/api/v1/redis/users", redisCreateBody, http.StatusCreated)
	if urls := created["urls"].(map[string]any); urls["containers"] != nil {
		t.Fatalf("without the network: %v", urls)
	}
	f.srv.cfg.RedisContainerAddress = "redgres-redis:6379"
	if got := f.send(http.MethodGet, redisConnectionPath, "", http.StatusOK); got["masked_containers_url"] != "redis://project_a:********@redgres-redis:6379/0" {
		t.Fatalf("connection = %v", got)
	}
	shown := f.credential(http.MethodPost, redisRevealPath, "", http.StatusOK)
	if urls := shown["urls"].(map[string]any); urls["containers"] != "redis://project_a:"+shown["password"].(string)+"@redgres-redis:6379/0" {
		t.Fatalf("shown = %v", urls)
	}
}

func (f *redisConnectionFixture) reveals() int {
	f.t.Helper()
	var n int
	if err := f.srv.db.QueryRow(`SELECT count(*) FROM audit_events WHERE action = 'redis.user.reveal' AND target = 'project_a' AND outcome = 'success'`).Scan(&n); err != nil {
		f.t.Fatal(err)
	}
	return n
}

func TestTheConnectionURLOfARedisUserCanBeShownAgain(t *testing.T) {
	f := newRedisConnectionFixture(t)
	created := f.credential(http.MethodPost, "/api/v1/redis/users", redisCreateBody, http.StatusCreated)
	if created["one_time"] != false {
		t.Fatalf("saved, and still called one time: %v", created)
	}
	if got := f.saved(); got != "present" {
		t.Fatalf("saved credential = %s", got)
	}
	shown := f.credential(http.MethodPost, redisRevealPath, "", http.StatusOK)
	url := shown["urls"].(map[string]any)
	if shown["password"] != created["password"] || url["primary"] != "rediss://project_a:"+created["password"].(string)+"@redis.example.com:6379/0" {
		t.Fatalf("shown %v, created %v", shown, created)
	}
	if shown["one_time"] != false {
		t.Fatalf("shown %v", shown)
	}
	if n := f.reveals(); n != 1 {
		t.Fatalf("%d records of showing it", n)
	}

	rotated := f.credential(http.MethodPost, "/api/v1/redis/users/project_a/credentials/rotate", "", http.StatusOK)
	if rotated["one_time"] != false || rotated["password"] == created["password"] {
		t.Fatalf("rotated %v", rotated)
	}
	if again := f.credential(http.MethodPost, redisRevealPath, "", http.StatusOK); again["password"] != rotated["password"] {
		t.Fatal("after a rotation the old password is shown")
	}

	f.send(http.MethodDelete, "/api/v1/redis/users/project_a", redisDeleteJSON("project_a", ownerPassword), http.StatusOK)
	if len(f.vault.RedisPasswords) != 0 {
		t.Fatalf("a deleted user is still in the vault: %v", f.vault.RedisPasswords)
	}
	f.send(http.MethodGet, redisConnectionPath, "", http.StatusNotFound)
	f.send(http.MethodPost, redisRevealPath, "", http.StatusNotFound)
	if n := f.reveals(); n != 2 {
		t.Fatalf("%d records of showing it", n)
	}
	rows, err := f.srv.db.Query(`SELECT coalesce(metadata, '') FROM audit_events`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var metadata string
		if err := rows.Scan(&metadata); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(metadata, created["password"].(string)) || strings.Contains(metadata, rotated["password"].(string)) || strings.Contains(metadata, "rediss://") {
			t.Fatalf("a password in the audit: %s", metadata)
		}
	}
}

func TestARedisPasswordThatNoLongerWorksIsNotShown(t *testing.T) {
	f := newRedisConnectionFixture(t)
	created := f.credential(http.MethodPost, "/api/v1/redis/users", redisCreateBody, http.StatusCreated)
	// Somebody gave the user another password with redis-cli.
	for i, line := range f.redis.ACLLines {
		f.redis.ACLLines[i] = strings.Replace(line, created["password"].(string), "another-password", 1)
	}
	got := f.send(http.MethodPost, redisRevealPath, "", http.StatusNotFound)
	if message := got["error"].(map[string]any)["message"]; message != redisPasswordNotSaved {
		t.Fatalf("message = %v", message)
	}
	if n := f.reveals(); n != 0 {
		t.Fatalf("%d records of a password that was not shown", n)
	}
}

// slowVault lets the first password wait until the second is saved, or for a moment.
type slowVault struct {
	postgresadmin.Inventory
	calls   atomic.Int32
	waiting chan struct{}
	second  chan struct{}
}

func (v *slowVault) SaveRedisPassword(ctx context.Context, username, password string) error {
	first := v.calls.Add(1) == 1
	if first {
		close(v.waiting)
		select {
		case <-v.second:
		case <-time.After(300 * time.Millisecond):
		}
	}
	err := v.Inventory.SaveRedisPassword(ctx, username, password)
	if !first {
		close(v.second)
	}
	return err
}

func TestTwoRotationsAtOnceLeaveThePasswordThatWorks(t *testing.T) {
	f := newRedisConnectionFixture(t)
	f.credential(http.MethodPost, "/api/v1/redis/users", redisCreateBody, http.StatusCreated)
	vault := &slowVault{Inventory: f.srv.postgres, waiting: make(chan struct{}), second: make(chan struct{})}
	f.srv.postgres = vault
	const rotate = "/api/v1/redis/users/project_a/credentials/rotate"
	codes := make(chan int, 2)
	send := func() {
		rec := httptest.NewRecorder()
		f.h.ServeHTTP(rec, authed(http.MethodPost, rotate, f.cookie, f.csrf, ""))
		codes <- rec.Code
	}
	go send()
	<-vault.waiting
	go send()
	for range 2 {
		if code := <-codes; code != http.StatusOK {
			t.Fatalf("a rotation = %d", code)
		}
	}
	f.credential(http.MethodPost, redisRevealPath, "", http.StatusOK)
}

func TestARedisUserFromBeforeHasNoSavedPassword(t *testing.T) {
	f := newRedisConnectionFixture(t)
	f.redis.ACLLines = []string{enableUserACLLine}
	if got := f.saved(); got != "missing" {
		t.Fatalf("saved credential = %s", got)
	}
	f.send(http.MethodPost, redisRevealPath, "", http.StatusNotFound)
	f.credential(http.MethodPost, "/api/v1/redis/users/project_a/credentials/rotate", "", http.StatusOK)
	if got := f.saved(); got != "present" {
		t.Fatalf("after a rotation: %s", got)
	}
}

func TestRedisUsersWorkWithoutTheVault(t *testing.T) {
	policy := postgresadmin.NewPolicy(config.Config{})
	for name, test := range map[string]struct {
		away   func(f *redisConnectionFixture)
		reason string
	}{
		"PostgreSQL does not answer": {func(f *redisConnectionFixture) { f.vault.VaultErr = postgresadmin.ErrUnavailable }, "vault_unavailable"},
		"no PostgreSQL":              {func(f *redisConnectionFixture) { f.srv.postgres = nil }, "not_configured"},
		"PostgreSQL not set up":      {func(f *redisConnectionFixture) { f.srv.postgres = postgresadmin.NewService(nil, policy) }, "not_configured"},
		"no key for the vault":       {func(f *redisConnectionFixture) { f.srv.postgres = postgresadmin.NewService(f.vault, policy) }, "not_configured"},
	} {
		t.Run(name, func(t *testing.T) {
			f := newRedisConnectionFixture(t)
			test.away(f)
			if created := f.credential(http.MethodPost, "/api/v1/redis/users", redisCreateBody, http.StatusCreated); created["one_time"] != true {
				t.Fatalf("not saved, and the answer hides it: %v", created)
			}
			if status, reason := f.savedAndReason(); status != "not_available" || reason != test.reason {
				t.Fatalf("saved credential = %s, %s", status, reason)
			}
			f.send(http.MethodPost, redisRevealPath, "", http.StatusServiceUnavailable)
			f.send(http.MethodDelete, "/api/v1/redis/users/project_a", redisDeleteJSON("project_a", ownerPassword), http.StatusOK)
		})
	}
}

func TestRedisRevealGuards(t *testing.T) {
	f := newRedisConnectionFixture(t)
	created := f.credential(http.MethodPost, "/api/v1/redis/users", redisCreateBody, http.StatusCreated)
	password := created["password"].(string)
	f.redis.ACLLines = append(f.redis.ACLLines, "user default on nopass ~* &* +@all")

	for name, request := range map[string]struct {
		req  *http.Request
		want int
	}{
		"nobody signed in":        {httptest.NewRequest(http.MethodPost, redisRevealPath, nil), http.StatusUnauthorized},
		"nobody, connection":      {httptest.NewRequest(http.MethodGet, redisConnectionPath, nil), http.StatusUnauthorized},
		"no CSRF token":           {authed(http.MethodPost, redisRevealPath, f.cookie, "", ""), http.StatusForbidden},
		"by GET":                  {authed(http.MethodGet, redisRevealPath, f.cookie, f.csrf, ""), http.StatusMethodNotAllowed},
		"a protected user":        {authed(http.MethodPost, "/api/v1/redis/users/default/connection/reveal", f.cookie, f.csrf, ""), http.StatusForbidden},
		"protected, connection":   {authed(http.MethodGet, "/api/v1/redis/users/default/connection", f.cookie, f.csrf, ""), http.StatusForbidden},
		"a name that is a path":   {authed(http.MethodPost, "/api/v1/redis/users/a%2Fb/connection/reveal", f.cookie, f.csrf, ""), http.StatusBadRequest},
		"a user that is not here": {authed(http.MethodPost, "/api/v1/redis/users/other/connection/reveal", f.cookie, f.csrf, ""), http.StatusNotFound},
	} {
		rec := httptest.NewRecorder()
		f.h.ServeHTTP(rec, request.req)
		if rec.Code != request.want || strings.Contains(rec.Body.String(), password) {
			t.Errorf("%s: %d, want %d: %s", name, rec.Code, request.want, rec.Body)
		}
	}
	if n := f.reveals(); n != 0 {
		t.Fatalf("%d records of a password that was not shown", n)
	}

	// Without a record there is no password.
	if _, err := f.srv.db.Exec(`CREATE TRIGGER no_reveal BEFORE INSERT ON audit_events WHEN NEW.action = 'redis.user.reveal' BEGIN SELECT RAISE(ABORT, 'full'); END`); err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	f.h.ServeHTTP(rec, authed(http.MethodPost, redisRevealPath, f.cookie, f.csrf, ""))
	if rec.Code != http.StatusServiceUnavailable || strings.Contains(rec.Body.String(), password) {
		t.Fatalf("without a record: %d %s", rec.Code, rec.Body)
	}
}
