package integration

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/SSujitX/redgres/internal/postgresadmin"
	"github.com/jackc/pgx/v5"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type liveCredential struct {
	Credential struct {
		Password  string `json:"password"`
		OneTime   bool   `json:"one_time"`
		Unchecked bool   `json:"unchecked"`
	} `json:"credential"`
	Error struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

func (l livePG) vault(t *testing.T) *pgx.Conn {
	t.Helper()
	return livePGConn(t, l.host, l.port, "database_console_vault", "postgres", livePGPassword(t, livePasswordFile(t)))
}

// refuseVault makes the vault refuse to save a password for one name, until allow is called.
func refuseVault(t *testing.T, vault *pgx.Conn, table, column, name string) (allow func()) {
	t.Helper()
	mustExec(t, vault, "CREATE OR REPLACE FUNCTION public.refuse() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'refused'; END $$")
	mustExec(t, vault, "CREATE TRIGGER refuse BEFORE INSERT OR UPDATE ON public."+table+" FOR EACH ROW WHEN (NEW."+column+" = '"+name+"') EXECUTE FUNCTION public.refuse()")
	allow = func() { mustExec(t, vault, "DROP FUNCTION IF EXISTS public.refuse() CASCADE") }
	t.Cleanup(allow)
	return allow
}

func forgetLiveRedisUser(t *testing.T, vault *pgx.Conn, username string) {
	t.Helper()
	mustExec(t, vault, postgresadmin.CreateRedisPasswordsSQL)
	t.Cleanup(func() {
		mustExec(t, vault, "DELETE FROM public.redis_credentials WHERE username = $1", username)
		if err := liveRedisClient(t, redisAddr(t), "", "").Do(context.Background(), "ACL", "DELUSER", username).Err(); err != nil {
			t.Error(err)
		}
	})
}

// TestLiveVaultRefusesARolePassword: a rotation that cannot be saved has not happened.
func TestLiveVaultRefusesARolePassword(t *testing.T) {
	live := openLiveAdmin(t, true)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	database := "refused_" + liveSuffix(t)
	role := "app_" + database
	live.dropLater(t, []string{database, database + "_2"}, []string{role, role + "_2"})
	first, err := live.svc.Create(ctx, database, role)
	if err != nil {
		t.Fatal(err)
	}
	vault := live.vault(t)
	allow := refuseVault(t, vault, "project_credentials", "role_name", role)
	revealed := func(want string) {
		t.Helper()
		got, err := live.svc.Reveal(ctx, database)
		if err != nil || got.Unchecked || got.Password != want {
			t.Fatalf("Reveal shows another password, err = %v, unchecked = %v", err, got.Unchecked)
		}
		if !signsIn(t, live, database, role, got.Password) {
			t.Fatal("Reveal shows a password that PostgreSQL refuses")
		}
	}
	for range 3 {
		_, err := live.svc.Rotate(ctx, database)
		var failed postgresadmin.Unavailable
		if !errors.As(err, &failed) || !strings.Contains(failed.Message, "nothing was changed") {
			t.Fatalf("Rotate = %v", err)
		}
		revealed(first.Password)
	}
	allow()
	second, err := live.svc.Rotate(ctx, database)
	if err != nil {
		t.Fatal(err)
	}
	revealed(second.Password)
	if signsIn(t, live, database, role, first.Password) {
		t.Fatal("the first password still works")
	}

	allow = refuseVault(t, vault, "project_credentials", "role_name", role+"_2")
	if _, err := live.svc.Create(ctx, database+"_2", role+"_2"); err == nil {
		t.Fatal("a database was made whose password is not saved")
	}
	if live.exists(t, "pg_roles", "rolname", role+"_2") || live.exists(t, "pg_database", "datname", database+"_2") {
		t.Fatal("a role or a database stayed")
	}
	allow()
	if _, err := live.svc.Create(ctx, database+"_2", role+"_2"); err != nil {
		t.Fatal(err)
	}
}

// TestLiveVaultRefusesARedisPassword: Redis has the new password first, so it is shown
// this once, and the one in the vault is never shown again.
func TestLiveVaultRefusesARedisPassword(t *testing.T) {
	h, cookie, csrf, pgHost, pgPort, _ := buildLiveHTTPServer(t, nil)
	vault := livePG{host: pgHost, port: pgPort}.vault(t)
	username := "refused_" + liveSuffix(t)
	forgetLiveRedisUser(t, vault, username)
	path := "/api/v1/redis/users/" + username
	post := func(path, body string, status int) liveCredential {
		t.Helper()
		var out liveCredential
		rec := liveAuthed(t, h, http.MethodPost, path, cookie, csrf, body)
		decodeBody(t, rec, &out)
		if rec.Code != status {
			t.Fatalf("%s = %d %+v", path, rec.Code, out.Error)
		}
		if out.Credential.Password != "" && !signsInToRedis(t, username, out.Credential.Password) {
			t.Fatalf("%s shows a password that Redis refuses", path)
		}
		return out
	}
	lost := func() {
		t.Helper()
		if got := post(path+"/connection/reveal", "{}", http.StatusNotFound); !strings.Contains(got.Error.Message, "no password for this user that works") {
			t.Fatalf("reveal = %+v", got.Error)
		}
	}

	allow := refuseVault(t, vault, "redis_credentials", "username", username)
	if got := post("/api/v1/redis/users", `{"username":"`+username+`","key_pattern":"`+username+`","preset":"app"}`, http.StatusCreated); !got.Credential.OneTime {
		t.Fatal("the answer promises that the password can be shown again")
	}
	lost()
	allow()
	saved := post(path+"/credentials/rotate", "{}", http.StatusOK)
	if saved.Credential.OneTime || post(path+"/connection/reveal", "{}", http.StatusOK).Credential.Password != saved.Credential.Password {
		t.Fatal("the password was not saved")
	}
	allow = refuseVault(t, vault, "redis_credentials", "username", username)
	if got := post(path+"/credentials/rotate", "{}", http.StatusOK); !got.Credential.OneTime {
		t.Fatal("the answer promises that the password can be shown again")
	}
	lost()
	allow()
	if post(path+"/credentials/rotate", "{}", http.StatusOK).Credential.OneTime {
		t.Fatal("the password was not saved")
	}
	post(path+"/connection/reveal", "{}", http.StatusOK)
}

// silentAfter leads to target and keeps every answer back once a request has word in it.
func silentAfter(t *testing.T, target, word string) string {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	forward := func(from, to net.Conn, wanted func([]byte) bool) {
		defer from.Close()
		defer to.Close()
		buffer := make([]byte, 64*1024)
		for {
			n, err := from.Read(buffer)
			if err != nil {
				return
			}
			if !wanted(buffer[:n]) {
				continue
			}
			if _, err := to.Write(buffer[:n]); err != nil {
				return
			}
		}
	}
	go func() {
		for {
			client, err := listener.Accept()
			if err != nil {
				return
			}
			server, err := net.Dial("tcp", target)
			if err != nil {
				_ = client.Close()
				continue
			}
			var silent atomic.Bool
			go forward(server, client, func([]byte) bool { return !silent.Load() })
			go forward(client, server, func(request []byte) bool {
				if bytes.Contains(request, []byte(word)) {
					silent.Store(true)
				}
				return true
			})
		}
	}()
	return listener.Addr().String()
}

// TestLiveRedisLosesTheAnswer: Redis took the new password and nobody heard it. The old
// one is gone then, so the new one may not be thrown away.
func TestLiveRedisLosesTheAnswer(t *testing.T) {
	if _, ok := liveRedisEnv(t); !ok {
		t.Skip(skipLiveEnv)
	}
	urlFile := filepath.Join(t.TempDir(), "redis-url")
	if err := os.WriteFile(urlFile, []byte("redis://"+silentAfter(t, redisAddr(t), "resetpass")), 0o600); err != nil {
		t.Fatal(err)
	}
	h, cookie, csrf, pgHost, pgPort, _ := buildLivePostgresHTTPServer(t, urlFile, nil)
	username := "unheard_" + liveSuffix(t)
	forgetLiveRedisUser(t, livePG{host: pgHost, port: pgPort}.vault(t), username)
	path := "/api/v1/redis/users/" + username
	if rec := liveAuthed(t, h, http.MethodPost, "/api/v1/redis/users", cookie, csrf, `{"username":"`+username+`","key_pattern":"`+username+`","preset":"app"}`); rec.Code != http.StatusCreated {
		t.Fatalf("create = %d", rec.Code)
	}
	var rotated, shown liveCredential
	rec := liveAuthed(t, h, http.MethodPost, path+"/credentials/rotate", cookie, csrf, "{}")
	if decodeBody(t, rec, &rotated); rec.Code != http.StatusOK || !signsInToRedis(t, username, rotated.Credential.Password) {
		t.Fatalf("rotate = %d %+v", rec.Code, rotated.Error)
	}
	rec = liveAuthed(t, h, http.MethodPost, path+"/connection/reveal", cookie, csrf, "{}")
	if decodeBody(t, rec, &shown); rec.Code != http.StatusOK || shown.Credential.Password != rotated.Credential.Password {
		t.Fatalf("reveal = %d %+v", rec.Code, shown.Error)
	}
}

// TestLiveTwoPasswordChangesAtOnce: two consoles on one server do not see each other's
// locks, and within one console two requests can meet.
func TestLiveTwoPasswordChangesAtOnce(t *testing.T) {
	h, cookie, csrf, pgHost, pgPort, _ := buildLiveHTTPServer(t, nil)
	live, other := openLiveAdmin(t, false), openLiveAdmin(t, false)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	name := "twice_" + liveSuffix(t)
	role := "app_" + name
	live.dropLater(t, []string{name}, []string{role})
	if _, err := live.svc.Create(ctx, name, role); err != nil {
		t.Fatal(err)
	}
	for round := range 25 {
		var changes sync.WaitGroup
		for _, svc := range []*postgresadmin.Service{live.svc, other.svc} {
			changes.Go(func() {
				if _, err := svc.Rotate(ctx, name); err != nil {
					t.Errorf("Rotate: %v", err)
				}
			})
		}
		// A look in the middle of it gets a password that works or worked a moment ago.
		if got, err := live.svc.Reveal(ctx, name); err != nil || got.Unchecked {
			t.Errorf("Reveal during a change: %v, unchecked = %v", err, got.Unchecked)
		}
		changes.Wait()
		got, err := live.svc.Reveal(ctx, name)
		if err != nil || !signsIn(t, live, name, role, got.Password) {
			t.Fatalf("round %d: Reveal shows a password that PostgreSQL refuses, err = %v", round, err)
		}
	}

	username := name + "_redis"
	forgetLiveRedisUser(t, live.vault(t), username)
	userPath, databasePath := "/api/v1/redis/users/"+username, "/api/v1/postgres/databases/"+name
	if rec := liveAuthed(t, h, http.MethodPost, "/api/v1/redis/users", cookie, csrf, `{"username":"`+username+`","key_pattern":"`+username+`","preset":"app"}`); rec.Code != http.StatusCreated {
		t.Fatalf("create = %d", rec.Code)
	}
	server := livePG{host: pgHost, port: pgPort}
	for _, target := range []struct {
		path, body string
		works      func(string) bool
	}{
		{databasePath, `{"confirmation":"` + name + `"}`, func(password string) bool { return signsIn(t, server, name, role, password) }},
		{userPath, "{}", func(password string) bool { return signsInToRedis(t, username, password) }},
	} {
		answers := make([]*httptest.ResponseRecorder, 8)
		var changes sync.WaitGroup
		for i := range answers {
			changes.Go(func() {
				answers[i] = liveAuthed(t, h, http.MethodPost, target.path+"/credentials/rotate", cookie, csrf, target.body)
			})
		}
		changes.Wait()
		changed := 0
		for _, answer := range answers {
			switch answer.Code {
			case http.StatusOK:
				changed++
			case http.StatusConflict:
			default:
				t.Fatalf("%s = %d", target.path, answer.Code)
			}
		}
		var shown liveCredential
		decodeBody(t, liveAuthed(t, h, http.MethodPost, target.path+"/connection/reveal", cookie, csrf, "{}"), &shown)
		if changed == 0 || !target.works(shown.Credential.Password) {
			t.Fatalf("%s: %d changes, and the password that is shown is refused", target.path, changed)
		}
	}
}

type bearer struct{ token string }

func (b bearer) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+b.token)
	return http.DefaultTransport.RoundTrip(r)
}

// TestLivePasswordChangedByHand: the console, an API key and an assistant say the same
// about a password that somebody changed in psql, and none of them shows the old one.
func TestLivePasswordChangedByHand(t *testing.T) {
	h, cookie, csrf, pgHost, pgPort, _ := buildLiveHTTPServer(t, nil)
	live := livePG{host: pgHost, port: pgPort}
	live.super = livePGConn(t, pgHost, pgPort, "postgres", "postgres", livePGPassword(t, livePasswordFile(t)))
	name := "by_hand_" + liveSuffix(t)
	role := "app_" + name
	live.dropLater(t, []string{name}, []string{role})
	path := "/api/v1/postgres/databases/" + name

	var created liveCredential
	rec := liveAuthed(t, h, http.MethodPost, "/api/v1/postgres/databases", cookie, csrf, `{"database":"`+name+`","owner":"`+role+`"}`)
	if decodeBody(t, rec, &created); rec.Code != http.StatusCreated {
		t.Fatalf("create = %d %+v", rec.Code, created.Error)
	}
	var key struct {
		Secret string `json:"secret"`
	}
	// Keys are made on the server itself or over HTTPS only.
	request := httptest.NewRequest(http.MethodPost, "/api/v1/api-keys", strings.NewReader(`{"name":"by hand","capabilities":["postgres.credentials"],"expires_in_days":1,"owner_password":"`+liveOwnerPassword+`"}`))
	request.Host, request.RemoteAddr = "127.0.0.1:8790", "127.0.0.1:12345"
	request.AddCookie(&http.Cookie{Name: "redgres_session", Value: cookie})
	request.Header.Set("X-CSRF-Token", csrf)
	request.Header.Set("Origin", "http://127.0.0.1:8790")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, request)
	if decodeBody(t, rec, &key); rec.Code != http.StatusCreated {
		t.Fatalf("key = %d", rec.Code)
	}
	listener := httptest.NewServer(h)
	t.Cleanup(listener.Close)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	client := &http.Client{Transport: bearer{key.Secret}}
	session, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil).Connect(ctx, &mcp.StreamableClientTransport{Endpoint: listener.URL + "/mcp", HTTPClient: client}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()

	reveals := map[string]func() (status int, raw string){
		"console": func() (int, string) {
			rec := liveAuthed(t, h, http.MethodPost, path+"/connection/reveal", cookie, csrf, "{}")
			return rec.Code, rec.Body.String()
		},
		"key": func() (int, string) {
			response, err := client.Post(listener.URL+path+"/connection/reveal", "application/json", strings.NewReader("{}"))
			if err != nil {
				t.Fatal(err)
			}
			defer response.Body.Close()
			raw, err := io.ReadAll(response.Body)
			if err != nil {
				t.Fatal(err)
			}
			return response.StatusCode, string(raw)
		},
		"assistant": func() (int, string) {
			result, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "redgres_reveal_database_password", Arguments: map[string]any{"db": name}})
			if err != nil {
				t.Fatal(err)
			}
			if result.IsError {
				return http.StatusConflict, result.Content[0].(*mcp.TextContent).Text
			}
			return http.StatusOK, result.Content[0].(*mcp.TextContent).Text
		},
	}
	shows := func(when string) {
		t.Helper()
		for who, reveal := range reveals {
			status, raw := reveal()
			var got liveCredential
			if err := json.Unmarshal([]byte(raw), &got); err != nil || status != http.StatusOK || got.Credential.Unchecked {
				t.Fatalf("%s, %s: %d, unchecked = %v, %v", when, who, status, got.Credential.Unchecked, err)
			}
			if got.Credential.Password != created.Credential.Password {
				t.Fatalf("%s, %s: another password", when, who)
			}
		}
	}

	shows("new")
	mustExec(t, live.super, "ALTER ROLE "+role+" PASSWORD 'changed-by-hand'")
	for who, reveal := range reveals {
		status, raw := reveal()
		if status != http.StatusConflict || !strings.Contains(raw, "is no longer the one that PostgreSQL has") || !strings.Contains(raw, "Rotate the password") {
			t.Fatalf("%s: %d", who, status)
		}
		if strings.Contains(raw, created.Credential.Password) {
			t.Fatalf("%s shows the old password", who)
		}
	}
	rec = liveAuthed(t, h, http.MethodPost, path+"/credentials/rotate", cookie, csrf, `{"confirmation":"`+name+`"}`)
	if decodeBody(t, rec, &created); rec.Code != http.StatusOK || !signsIn(t, live, name, role, created.Credential.Password) {
		t.Fatalf("rotate = %d %+v", rec.Code, created.Error)
	}
	shows("rotated")

	// A new password would not help here, so nobody is told to make one.
	mustExec(t, live.super, "ALTER ROLE "+role+" VALID UNTIL '2020-01-01'")
	for who, reveal := range reveals {
		if status, raw := reveal(); status != http.StatusConflict || !strings.Contains(raw, "VALID UNTIL") || strings.Contains(raw, "Rotate") {
			t.Fatalf("%s: %d", who, status)
		}
	}
	rec = liveAuthed(t, h, http.MethodPost, path+"/credentials/rotate", cookie, csrf, `{"confirmation":"`+name+`"}`)
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "VALID UNTIL") {
		t.Fatalf("a new password that PostgreSQL refuses: %d", rec.Code)
	}
	mustExec(t, live.super, "ALTER ROLE "+role+" VALID UNTIL 'infinity'")
	shows("without an end")

	// None of these says anything against the password.
	for _, change := range []struct{ do, undo string }{
		{"ALTER ROLE " + role + " NOLOGIN", "ALTER ROLE " + role + " LOGIN"},
		{"ALTER ROLE " + role + " CONNECTION LIMIT 0", "ALTER ROLE " + role + " CONNECTION LIMIT 20"},
		{"ALTER DATABASE " + name + " CONNECTION LIMIT 0", "ALTER DATABASE " + name + " CONNECTION LIMIT -1"},
	} {
		mustExec(t, live.super, change.do)
		shows(change.do)
		mustExec(t, live.super, change.undo)
	}
}
