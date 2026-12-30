package integration

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SSujitX/redgres/internal/config"
	"github.com/SSujitX/redgres/internal/postgresadmin"
	"github.com/SSujitX/redgres/internal/redisadmin"
	"github.com/SSujitX/redgres/internal/secrets"
	"github.com/jackc/pgx/v5"
	"github.com/redis/go-redis/v9"
)

// NFR-002 and NFR-003 of docs/PRD.md: this many project databases and ACL users, and an answer
// within half a second for 95 of 100 questions.
const (
	capacityDatabases = 500
	capacityUsers     = 5000
	promisedP95       = 500 * time.Millisecond

	capacityAdmin         = "redgres_admin"
	capacityAdminPassword = "disposable-of-the-test"
)

// The computers of GitHub are shared, and now and then one of them does nothing for a moment.
// There the test allows twice the promised time.
func allowedP95() time.Duration {
	if os.Getenv("GITHUB_ACTIONS") == "true" {
		return 2 * promisedP95
	}
	return promisedP95
}

func capacityDatabase(i int) string { return fmt.Sprintf("capacity_%03d", i) }
func capacityUser(i int) string     { return fmt.Sprintf("shop-%04d", i) }

// seedDatabases makes what Redgres makes for a project, without waiting for one after the other.
func seedDatabases(t *testing.T, host, port, superPassword string) {
	t.Helper()
	token, err := secrets.Encrypt(secrets.DeriveVaultKey(testVaultSecret), []byte("a-password-of-a-project"))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	next := make(chan int)
	var workers sync.WaitGroup
	for range 8 {
		workers.Go(func() {
			conn, err := pgx.Connect(ctx, livePGDSN(host, port, "postgres", capacityAdmin, capacityAdminPassword))
			if err != nil {
				t.Error(err)
				for range next {
				}
				return
			}
			defer conn.Close(ctx)
			for i := range next {
				name := capacityDatabase(i)
				for _, sql := range []string{
					"CREATE ROLE " + name + " LOGIN CONNECTION LIMIT 40 PASSWORD 'a-password-of-a-project'",
					"GRANT " + name + " TO " + capacityAdmin + " WITH INHERIT TRUE, SET TRUE",
					"CREATE DATABASE " + name + " OWNER " + name,
					"REVOKE CONNECT ON DATABASE " + name + " FROM PUBLIC",
					"GRANT CONNECT ON DATABASE " + name + " TO " + name,
				} {
					if _, err := conn.Exec(ctx, sql); err != nil {
						t.Errorf("%s: %v", sql, err)
						break
					}
				}
			}
		})
	}
	for i := range capacityDatabases {
		next <- i
	}
	close(next)
	workers.Wait()
	if t.Failed() {
		t.FailNow()
	}
	vault := livePGConn(t, host, port, "database_console_vault", "postgres", superPassword)
	mustExec(t, vault, "INSERT INTO public.project_credentials (role_name, encrypted_password, updated_at) SELECT format('capacity_%s', lpad(i::text, 3, '0')), $1, now() FROM generate_series(0, $2::int - 1) i", token, capacityDatabases)
}

// seedUsers copies the rules that Redgres gives to one user, for all of them.
func seedUsers(t *testing.T, svc *redisadmin.Service, addr string) {
	t.Helper()
	admin := liveRedisClient(t, addr, "", "")
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	if _, err := svc.CreateUser(ctx, "capacity-model", "capacity-model", redisadmin.PresetApp, "", nil); err != nil {
		t.Fatal(err)
	}
	var model []string
	for _, line := range admin.ACLList(ctx).Val() {
		if fields := strings.Fields(line); fields[1] == "capacity-model" {
			model = fields[2:]
		}
	}
	if err := admin.Do(ctx, "ACL", "DELUSER", "capacity-model").Err(); err != nil || len(model) == 0 {
		t.Fatal(err, model)
	}
	for some := range slices.Chunk(numbers(capacityUsers), 250) {
		pipe := admin.Pipeline()
		for _, i := range some {
			args := []any{"ACL", "SETUSER", capacityUser(i)}
			for _, rule := range model {
				args = append(args, strings.ReplaceAll(rule, "capacity-model:", capacityUser(i)+":"))
			}
			pipe.Do(ctx, args...)
		}
		if _, err := pipe.Exec(ctx); err != nil {
			t.Fatal(err)
		}
	}
}

func numbers(n int) []int {
	out := make([]int, n)
	for i := range out {
		out[i] = i
	}
	return out
}

// seedCapacity needs a PostgreSQL and a Redis that nobody else uses, and leaves them full: a
// second run finds everything there.
func seedCapacity(t *testing.T) {
	t.Helper()
	svc, addr := openLiveRedis(t)
	host, port, passwordFile, ok := livePostgresEnv(t)
	if !ok {
		t.Skip(skipLiveEnv)
	}
	superPassword := livePGPassword(t, passwordFile)
	super := livePGConn(t, host, port, "postgres", "postgres", superPassword)
	var there int
	if err := super.QueryRow(t.Context(), "SELECT count(*) FROM pg_database WHERE datname LIKE 'capacity%'").Scan(&there); err != nil {
		t.Fatal(err)
	}
	began := time.Now()
	if there != capacityDatabases {
		// The administrator and the vault as the installer makes them.
		provisionVault(t, host, port, passwordFile)
		mustExec(t, super, "CREATE ROLE "+capacityAdmin+" LOGIN CREATEDB CREATEROLE PASSWORD '"+capacityAdminPassword+"'")
		mustExec(t, super, "GRANT pg_read_all_stats TO "+capacityAdmin)
		mustExec(t, super, "ALTER DATABASE database_console_vault OWNER TO "+capacityAdmin)
		vault := livePGConn(t, host, port, "database_console_vault", "postgres", superPassword)
		mustExec(t, vault, postgresadmin.CreateRedisPasswordsSQL)
		mustExec(t, vault, "ALTER TABLE public.project_credentials OWNER TO "+capacityAdmin)
		mustExec(t, vault, "ALTER TABLE public.redis_credentials OWNER TO "+capacityAdmin)
		seedDatabases(t, host, port, superPassword)
	}
	databases := time.Since(began)
	began = time.Now()
	names, err := liveRedisClient(t, addr, "", "").Do(t.Context(), "ACL", "USERS").StringSlice()
	if err != nil {
		t.Fatal(err)
	}
	if len(names) < capacityUsers {
		seedUsers(t, svc, addr)
	}
	t.Logf("%d databases in %s, %d users in %s", capacityDatabases, databases.Round(time.Millisecond), capacityUsers, time.Since(began).Round(time.Millisecond))
}

type capacityQuestion struct {
	method, path, body string // # stands for the number of the round
	want               int
	contains           string
	// slow says why this one may take longer. It is measured and never fails for its time.
	slow string
}

// TestLiveCapacity fails when the console is too slow with as much as Redgres promises to
// manage. It runs in a job of its own (docs/TESTING.md).
func TestLiveCapacity(t *testing.T) {
	if os.Getenv("REDGRES_TEST_CAPACITY") != "1" {
		t.Skip("REDGRES_TEST_CAPACITY not set")
	}
	seedCapacity(t)
	file := filepath.Join(t.TempDir(), "admin")
	if err := os.WriteFile(file, []byte(capacityAdminPassword), 0o600); err != nil {
		t.Fatal(err)
	}
	h, cookie, csrf, _, _, _ := buildLiveHTTPServer(t, func(c *config.Config) {
		c.PostgresUser, c.PostgresPasswordFile = capacityAdmin, file
	})
	user, database := "/api/v1/redis/users/"+capacityUser(2500), "/api/v1/postgres/databases/"+capacityDatabase(250)
	made := "/api/v1/redis/users/capacity-new-#"
	const rounds = 20

	// After a start Redis has to write out the rules of everybody once, and does nothing else for
	// seconds. ACL LOAD leaves it as a start does. No answer may be a failure then.
	_, addr := openLiveRedis(t)
	redisOfTest := redis.NewClient(&redis.Options{Addr: addr, ReadTimeout: time.Minute})
	defer redisOfTest.Close()
	forget := func() {
		names := []any{"ACL", "DELUSER", "capacity-first"}
		for i := range rounds {
			names = append(names, "capacity-new-"+strconv.Itoa(i))
		}
		redisOfTest.Do(context.Background(), names...)
	}
	forget()
	defer forget()
	host, port, passwordFile, _ := livePostgresEnv(t)
	extra := make([]string, rounds)
	for i := range extra {
		extra[i] = "extra_" + strconv.Itoa(i)
	}
	dropLiveDatabases(t, host, port, passwordFile, extra)
	defer dropLiveDatabases(t, host, port, passwordFile, extra)
	for _, first := range []struct{ method, path, body, contains string }{
		{"GET", "/api/v1/redis/users", "", `"next_cursor":`},
		{"POST", "/api/v1/redis/users", `{"username":"capacity-first","key_pattern":"capacity-first","preset":"app"}`, `"acl_persisted":true`},
	} {
		for _, command := range []string{"SAVE", "LOAD"} {
			if err := redisOfTest.Do(t.Context(), "ACL", command).Err(); err != nil {
				t.Fatal(err)
			}
		}
		began := time.Now()
		rec := liveAuthed(t, h, first.method, first.path, cookie, csrf, first.body)
		t.Logf("%-6s %s after a start of Redis: %s", first.method, first.path, time.Since(began).Round(time.Millisecond))
		if !strings.Contains(rec.Body.String(), first.contains) {
			t.Errorf("%s %s after a start of Redis: %d %.300s", first.method, first.path, rec.Code, rec.Body)
		}
	}
	for _, q := range []capacityQuestion{
		{"GET", "/api/v1/redis/users", "", 200, `"next_cursor":`, ""},
		{"GET", "/api/v1/redis/users?limit=100", "", 200, `"next_cursor":`, ""},
		{"GET", "/api/v1/redis/users?limit=100&q=49", "", 200, `"username":"shop-0049"`, ""},
		{"GET", "/api/v1/redis/users?q=shop-4999", "", 200, `"total":1,`, ""},
		{"GET", user, "", 200, `"preset":"app"`, ""},
		{"GET", user + "/connection", "", 200, "", ""},
		{"GET", user + "/refused", "", 200, "", ""},
		{"GET", user + "/keys", "", 200, `"others":[]`, ""},
		{"POST", "/api/v1/redis/users", `{"username":"capacity-new-#","key_pattern":"capacity-new-#","preset":"app"}`, 201, `"acl_persisted":true`, ""},
		{"PATCH", made, `{"key_pattern":"capacity-new-#","preset":"cache-read-write"}`, 200, `"acl_persisted":true`, ""},
		{"POST", made + "/disable", "", 200, `"enabled":false`, ""},
		{"POST", made + "/enable", "", 200, `"enabled":true`, ""},
		{"POST", made + "/credentials/rotate", "", 200, `"one_time":false`, ""},
		{"POST", made + "/connection/reveal", "", 200, `"password":`, ""},
		{"DELETE", made, `{"username_confirmation":"capacity-new-#","owner_password":"` + liveOwnerPassword + `"}`, 200, `"acl_persisted":true`, "it checks the owner password, which is made to be slow"},
		{"GET", "/api/v1/redis/status", "", 200, "", ""},
		{"GET", "/api/v1/status", "", 200, "", ""},
		{"GET", "/api/v1/search?q=shop-4999", "", 200, `"label":"shop-4999"`, ""},
		{"GET", "/api/v1/search?q=capacity_499", "", 200, `"label":"capacity_499"`, ""},
		{"GET", "/api/v1/postgres/databases", "", 200, `"name":"capacity_499"`, ""},
		{"GET", "/api/v1/postgres/databases?wait=true", "", 200, `"name":"capacity_499"`, "it waits until PostgreSQL has looked at every file of 500 databases"},
		{"GET", database, "", 200, `"size_bytes":`, ""},
		{"GET", database + "/connection", "", 200, `"status":"present"`, ""},
		{"GET", database + "/tables", "", 200, `"tables":[]`, ""},
		{"POST", "/api/v1/postgres/databases", `{"database":"extra_#","owner":"app_extra_#"}`, 201, `"password":`, ""},
		{"POST", database + "/credentials/rotate", `{"confirmation":"` + capacityDatabase(250) + `"}`, 200, `"password":`, ""},
		{"GET", "/api/v1/postgres/security", "", 200, "", ""},
		{"GET", "/api/v1/postgres/activity", "", 200, "", ""},
		{"GET", "/api/v1/postgres/extensions", "", 200, "", ""},
		{"GET", "/api/v1/postgres/extensions?wait=true", "", 200, `"name":"capacity_499"`, "it waits until 500 databases have answered"},
		{"GET", "/api/v1/postgres/activity/tables", "", 200, "", "it measures the tables of the largest databases"},
	} {
		took := make([]time.Duration, 0, rounds)
		size := 0
		for round := range rounds {
			fill := strings.NewReplacer("#", strconv.Itoa(round))
			began := time.Now()
			rec := liveAuthed(t, h, q.method, fill.Replace(q.path), cookie, csrf, fill.Replace(q.body))
			took = append(took, time.Since(began))
			if size = rec.Body.Len(); rec.Code != q.want || !strings.Contains(rec.Body.String(), q.contains) {
				t.Fatalf("%s %s: %d %.300s", q.method, q.path, rec.Code, rec.Body)
			}
			if q.slow != "" && round == 2 {
				break
			}
		}
		slices.Sort(took)
		p95 := took[(len(took)*95+99)/100-1]
		line := fmt.Sprintf("%-6s %-55s %7d bytes  p50 %6s  p95 %6s", q.method, q.path, size, took[len(took)/2].Round(time.Millisecond), p95.Round(time.Millisecond))
		switch {
		case q.slow != "":
			t.Logf("%s  (%s)", line, q.slow)
		case p95 > allowedP95():
			t.Errorf("%s, and at most %s are allowed", line, allowedP95())
		default:
			t.Log(line)
		}
	}

	// All pages together have every user once.
	seen, next := map[string]bool{}, ""
	for {
		var page struct {
			Users []struct {
				Username string `json:"username"`
			} `json:"users"`
			NextCursor string `json:"next_cursor"`
		}
		decodeBody(t, liveAuthed(t, h, "GET", "/api/v1/redis/users?limit=500&cursor="+next, cookie, "", ""), &page)
		for _, user := range page.Users {
			seen[user.Username] = true
		}
		if next = page.NextCursor; next == "" {
			break
		}
	}
	if !seen[capacityUser(0)] || !seen[capacityUser(capacityUsers-1)] || len(seen) < capacityUsers {
		t.Errorf("the pages have %d users", len(seen))
	}

	runtime.GC()
	var memory runtime.MemStats
	runtime.ReadMemStats(&memory)
	t.Logf("the console holds %d MB, and took %d MB from the system at most", memory.HeapAlloc>>20, memory.Sys>>20)
	if memory.HeapAlloc > 64<<20 {
		t.Errorf("the console holds %d MB when nobody asks for anything", memory.HeapAlloc>>20)
	}
}
