package integration

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"math/rand/v2"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/SSujitX/redgres/internal/auth"
	"github.com/SSujitX/redgres/internal/database"
	"github.com/SSujitX/redgres/migrations"
	"github.com/jackc/pgx/v5"
	"github.com/redis/go-redis/v9"
)

// killer stands between the console and its servers. It counts what the console sends,
// and at the chosen message it kills the console: before the message goes on, or when
// the answer to it is there and was not delivered.
type killer struct {
	mu       sync.Mutex
	left     int
	answered bool
	killed   bool
	kill     func()
}

func (k *killer) arm(message int, answered bool) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.left, k.answered, k.killed = message, answered, false
}

// disarm says whether the chosen message came at all, and whether the console is dead.
func (k *killer) disarm() (came, killed bool) {
	k.mu.Lock()
	defer k.mu.Unlock()
	came, k.left = k.left == 0, 0
	return came, k.killed
}

func (k *killer) dead() bool {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.killed
}

func (k *killer) now() {
	k.mu.Lock()
	defer k.mu.Unlock()
	if !k.killed {
		k.killed = true
		k.kill()
	}
}

func (k *killer) next() (reached, answered bool) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.left == 0 {
		return false, false
	}
	k.left--
	return k.left == 0, k.answered
}

// front returns the address that leads to target through the killer.
func (k *killer) front(t *testing.T, target string) string {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	go func() {
		for {
			client, err := listener.Accept()
			if err != nil {
				return
			}
			go k.handle(client, target)
		}
	}()
	return listener.Addr().String()
}

func (k *killer) handle(client net.Conn, target string) {
	defer client.Close()
	server, err := net.Dial("tcp", target)
	if err != nil {
		return
	}
	defer server.Close()
	var atAnswer atomic.Bool
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer client.Close()
		buffer := make([]byte, 64*1024)
		for {
			n, err := server.Read(buffer)
			if err != nil {
				return
			}
			if atAnswer.Load() {
				k.now()
				return
			}
			if _, err := client.Write(buffer[:n]); err != nil {
				return
			}
		}
	}()
	buffer := make([]byte, 64*1024)
	for {
		n, err := client.Read(buffer)
		if err != nil {
			break
		}
		if reached, answered := k.next(); reached && !answered {
			k.now()
			break
		} else if reached {
			atAnswer.Store(true)
		}
		if _, err := server.Write(buffer[:n]); err != nil {
			break
		}
	}
	_ = server.Close()
	<-done
}

// mortalConsole is the real program in a process of its own, which dies and starts again
// on the same files.
type mortalConsole struct {
	killer
	t            *testing.T
	bin          string
	env          []string
	base         string
	sqlite       string
	control      *sql.DB
	log          lockedBuffer
	process      *exec.Cmd
	cookie, csrf string
	kills        int
	whenDead     func()
	passwords    map[string]bool
}

type lockedBuffer struct {
	mu     sync.Mutex
	buffer bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buffer.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buffer.String()
}

func newMortalConsole(t *testing.T, live livePG) *mortalConsole {
	t.Helper()
	dir := t.TempDir()
	c := &mortalConsole{t: t, bin: filepath.Join(dir, "redgres"), sqlite: filepath.Join(dir, "redgres.db"), passwords: map[string]bool{}}
	c.killer.kill = func() { _ = c.process.Process.Kill() }

	db, err := database.Open(c.sqlite)
	if err != nil {
		t.Fatal(err)
	}
	if err := database.Migrate(db, migrations.FS); err != nil {
		t.Fatal(err)
	}
	if _, err := auth.CreateOrReplaceOwner(db, "admin", serveOwnerPassword, false); err != nil {
		t.Fatal(err)
	}
	c.control = db
	t.Cleanup(func() { _ = db.Close() })
	if out, err := exec.Command("go", "build", "-o", c.bin, "github.com/SSujitX/redgres/cmd/redgres").CombinedOutput(); err != nil {
		t.Fatalf("go build: %v: %s", err, out)
	}

	files := map[string]string{"password": live.pass, "secret": testVaultSecret, "redis": "redis://" + c.front(t, redisAddr(t))}
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	pgHost, pgPort, _ := net.SplitHostPort(c.front(t, net.JoinHostPort(live.host, live.port)))
	free, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := free.Addr().String()
	_ = free.Close()
	c.base = "http://" + address
	// Of two lines with one name the last one counts.
	c.env = append(serveEnv(t, pgHost, pgPort, filepath.Join(dir, "password"), filepath.Join(dir, "redis"), c.sqlite, filepath.Join(dir, "secret")),
		"REDGRES_ADDRESS="+address, "REDGRES_BASE_URL="+c.base, "REDGRES_POSTGRES_USER="+live.admin, "REDGRES_LOG_LEVEL=debug")
	c.start()
	t.Cleanup(func() {
		_ = c.process.Process.Kill()
		_ = c.process.Wait()
	})

	body, err := json.Marshal(map[string]string{"username": "admin", "password": serveOwnerPassword})
	if err != nil {
		t.Fatal(err)
	}
	response, raw, err := c.send(http.MethodPost, "/api/v1/auth/login", string(body))
	if err != nil || response.StatusCode != http.StatusOK {
		t.Fatalf("login: %v", err)
	}
	var session struct {
		CSRF string `json:"csrf_token"`
	}
	if err := json.Unmarshal(raw, &session); err != nil {
		t.Fatal(err)
	}
	c.csrf = session.CSRF
	for _, cookie := range response.Cookies() {
		if cookie.Name == "redgres_session" {
			c.cookie = cookie.Value
		}
	}
	return c
}

func (c *mortalConsole) start() {
	c.t.Helper()
	c.process = exec.Command(c.bin, "serve")
	c.process.Env = c.env
	c.process.Stdout, c.process.Stderr = &c.log, &c.log
	if err := c.process.Start(); err != nil {
		c.t.Fatal(err)
	}
	for deadline := time.Now().Add(time.Minute); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		response, err := http.Get(c.base + "/api/v1/healthz")
		if err != nil {
			continue
		}
		_ = response.Body.Close()
		if response.StatusCode == http.StatusOK {
			return
		}
	}
	c.t.Fatal("the console does not start")
}

func (c *mortalConsole) send(method, path, body string) (*http.Response, []byte, error) {
	request, err := http.NewRequest(method, c.base+path, strings.NewReader(body))
	if err != nil {
		return nil, nil, err
	}
	request.AddCookie(&http.Cookie{Name: "redgres_session", Value: c.cookie})
	request.Header.Set("X-CSRF-Token", c.csrf)
	request.Header.Set("Origin", c.base)
	request.Header.Set("Content-Type", "application/json")
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		return nil, nil, err
	}
	defer response.Body.Close()
	raw, err := io.ReadAll(response.Body)
	return response, raw, err
}

// ask is send for a console that has to answer.
func (c *mortalConsole) ask(method, path, body string) (int, string) {
	c.t.Helper()
	response, raw, err := c.send(method, path, body)
	if err != nil {
		c.t.Fatalf("%s %s: %v", method, path, err)
	}
	return response.StatusCode, string(raw)
}

// shown asks for a password like the owner does. It is empty when the console says that
// it has none that works.
func (c *mortalConsole) shown(path string) string {
	c.t.Helper()
	status, raw := c.ask(http.MethodPost, path+"/connection/reveal", "{}")
	if status == http.StatusNotFound && strings.Contains(raw, "Redgres has no password for this user that works") ||
		status == http.StatusConflict && strings.Contains(raw, "is no longer the one that PostgreSQL has") {
		return ""
	}
	password := c.password(status, raw)
	if strings.Contains(raw, "unchecked") {
		c.t.Fatal("nobody looked whether the password works")
	}
	return password
}

func (c *mortalConsole) password(status int, raw string) string {
	c.t.Helper()
	var body struct {
		Credential struct {
			Password string `json:"password"`
		} `json:"credential"`
	}
	if status >= 300 {
		c.t.Fatalf("no password: %d %s", status, raw)
	}
	if err := json.Unmarshal([]byte(raw), &body); err != nil || body.Credential.Password == "" {
		c.t.Fatalf("no password: %d", status)
	}
	c.passwords[body.Credential.Password] = true
	return body.Credential.Password
}

// killedDuring kills the console at one message of the request, or after a while, and
// starts it again. It is false when the request ended before that.
func (c *mortalConsole) killedDuring(message int, answered bool, method, path, body string) bool {
	c.t.Helper()
	c.arm(message, answered)
	_, _, _ = c.send(method, path, body)
	came, killed := c.disarm()
	if killed {
		c.again()
	}
	return came
}

func (c *mortalConsole) killedAfter(wait time.Duration, method, path, body string) {
	c.t.Helper()
	c.arm(0, false)
	done := make(chan struct{})
	time.AfterFunc(wait, func() {
		c.now()
		close(done)
	})
	_, _, _ = c.send(method, path, body)
	<-done
	c.again()
}

func (c *mortalConsole) again() {
	c.t.Helper()
	_ = c.process.Wait()
	c.kills++
	if c.whenDead != nil {
		c.whenDead()
	}
	c.start()
}

// everyMessage repeats a request and kills the console at its first message, at its
// second, and so on until the request gets through, before and after each of them.
func (c *mortalConsole) everyMessage(method, path, body string, check func()) {
	c.t.Helper()
	for _, answered := range []bool{false, true} {
		for message := 1; c.killedDuring(message, answered, method, path, body); message++ {
			check()
			if message == 200 {
				c.t.Fatal("the request never ends")
			}
		}
		check()
	}
}

func signsIn(t *testing.T, live livePG, database, role, password string) bool {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	conn, err := pgx.Connect(ctx, livePGDSN(live.host, live.port, database, role, password))
	if err != nil {
		return false
	}
	_ = conn.Close(ctx)
	return true
}

func signsInToRedis(t *testing.T, username, password string) bool {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	client := redis.NewClient(&redis.Options{Addr: redisAddr(t), MaxRetries: -1, Protocol: 2, DisableIdentity: true})
	defer client.Close()
	return client.Do(ctx, "AUTH", username, password).Err() == nil
}

// TestLivePasswordsSurviveKills kills the real program with SIGKILL at every message that
// it sends to PostgreSQL or Redis while it sets a password, and at moments by chance.
// After each of them the password that the console shows signs in, or the console says
// that it has none that works.
func TestLivePasswordsSurviveKills(t *testing.T) {
	if _, ok := liveRedisEnv(t); !ok {
		t.Skip(skipLiveEnv)
	}
	live := openLiveAdmin(t, true)
	vault := livePGConn(t, live.host, live.port, "database_console_vault", "postgres", livePGPassword(t, livePasswordFile(t)))
	mustExec(t, vault, "CREATE TABLE IF NOT EXISTS public.redis_credentials (username text PRIMARY KEY, encrypted_password text NOT NULL, updated_at timestamptz NOT NULL DEFAULT now())")
	mustExec(t, vault, "GRANT SELECT, INSERT, UPDATE, DELETE ON public.redis_credentials TO "+live.admin)
	redisServer := liveRedisClient(t, redisAddr(t), "", "")

	name := "kill_" + liveSuffix(t)
	database, role, user := name, "app_"+name, name+"_redis"
	copied, copiedRole := name+"_copy", "app_"+name+"_copy"
	live.dropLater(t, []string{copied, database}, []string{copiedRole, role})
	forgetUser := func() {
		mustExec(t, vault, "DELETE FROM public.redis_credentials WHERE username = $1", user)
		if err := redisServer.Do(context.Background(), "ACL", "DELUSER", user).Err(); err != nil {
			t.Error(err)
		}
	}
	t.Cleanup(forgetUser)
	c := newMortalConsole(t, live)

	databasePath, userPath := "/api/v1/postgres/databases/"+database, "/api/v1/redis/users/"+user
	createDatabase := `{"database":"` + database + `","owner":"` + role + `"}`
	works := func(password string) {
		t.Helper()
		if !signsIn(t, live, database, role, password) {
			t.Fatalf("after kill %d the console shows a password that PostgreSQL refuses", c.kills)
		}
	}
	// settled waits for a CREATE DATABASE whose sender is dead.
	settled := func() {
		t.Helper()
		for deadline := time.Now().Add(30 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
			if len(queryStrings(t, live.super, "SELECT pid::text FROM pg_stat_activity WHERE usename = $1 AND state = 'active' AND query ILIKE 'CREATE DATABASE%'", live.admin)) == 0 {
				return
			}
		}
		t.Fatal("CREATE DATABASE never ends")
	}

	// Whoever knows a password of another project tries it all the time, and once more when
	// the console is dead and has left a database in the middle.
	stranger := name + "_stranger"
	mustExec(t, live.super, "CREATE ROLE "+stranger+" LOGIN PASSWORD 'stranger-password'")
	t.Cleanup(func() { mustExec(t, live.super, "DROP ROLE "+stranger) })
	var tries, half atomic.Int64
	keptOut := func(database string) {
		tries.Add(1)
		if signsIn(t, live, database, stranger, "stranger-password") {
			t.Errorf("after %d kills another project gets into the new database %s", c.kills, database)
		}
	}
	c.whenDead = func() {
		settled()
		for _, database := range queryStrings(t, live.super, "SELECT datname FROM pg_database WHERE datname IN ($1, $2)", database, copied) {
			keptOut(database)
		}
		half.Add(int64(len(queryStrings(t, live.super, "SELECT datname FROM pg_database WHERE datname IN ($1, $2) AND datconnlimit = 0", database, copied))))
	}
	// whole waits for the console to finish what the last one left in the middle.
	whole := func() {
		t.Helper()
		for deadline := time.Now().Add(time.Minute); len(queryStrings(t, live.super, "SELECT datname FROM pg_database WHERE datname = $1 AND datconnlimit = 0", database)) != 0; time.Sleep(20 * time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatalf("after kill %d the database stays half made", c.kills)
			}
		}
	}
	making, still := context.WithCancel(context.Background())
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		for making.Err() == nil {
			keptOut(database)
		}
	}()
	t.Cleanup(still)

	made := 0
	c.everyMessage(http.MethodPost, "/api/v1/postgres/databases", createDatabase, func() {
		settled()
		if !live.exists(t, "pg_database", "datname", database) {
			// The same name again clears what is left.
			works(c.password(c.ask(http.MethodPost, "/api/v1/postgres/databases", createDatabase)))
			made++
		}
		whole()
		password := c.shown(databasePath)
		if password == "" {
			t.Fatal("a new database has no password that works")
		}
		works(password)
		mustExec(t, live.super, "DROP DATABASE "+database+" WITH (FORCE)")
	})
	still()
	<-stopped
	create, halfMade := c.kills, half.Load()
	if made == 0 || create < 20 || halfMade == 0 {
		t.Fatalf("killed %d times, %d databases had to be made again, and %d were half made", create, made, halfMade)
	}
	t.Logf("%d databases were half made, and another project tried %d times to get in", halfMade, tries.Load())

	c.password(c.ask(http.MethodPost, "/api/v1/postgres/databases", createDatabase))
	before, changed := c.shown(databasePath), 0
	rotated := func() {
		t.Helper()
		password := c.shown(databasePath)
		if password == "" {
			t.Fatalf("after kill %d the console has no password that works", c.kills)
		}
		works(password)
		if password != before {
			changed++
			if signsIn(t, live, database, role, before) {
				t.Fatal("the old password still works")
			}
		}
		before = password
	}
	rotatePath, rotateBody := databasePath+"/credentials/rotate", `{"confirmation":"`+database+`"}`
	c.everyMessage(http.MethodPost, rotatePath, rotateBody, rotated)
	for range 15 {
		c.killedAfter(time.Duration(rand.IntN(40))*time.Millisecond, http.MethodPost, rotatePath, rotateBody)
		rotated()
	}
	rotate := c.kills - create
	if rotate < 30 || changed == 0 || changed >= rotate {
		t.Fatalf("killed %d times, and %d passwords changed", rotate, changed)
	}

	// A copy is made after its answer. When the console starts again, it takes back what
	// was not finished. Each takes more than a second, so this leaves some messages out.
	finished := func() bool {
		t.Helper()
		var open int
		if err := c.control.QueryRow("SELECT count(*) FROM operations WHERE status NOT IN ('succeeded', 'failed')").Scan(&open); err != nil {
			t.Fatal(err)
		}
		return open == 0
	}
	waitFor := func(done func() bool) {
		t.Helper()
		for deadline := time.Now().Add(time.Minute); !done(); time.Sleep(20 * time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatalf("after kill %d a copy never ends", c.kills)
			}
		}
	}
	copies := 0
	for message, came := 1, true; came; message += 1 + rand.IntN(6) {
		c.arm(message, rand.IntN(2) == 0)
		_, _, _ = c.send(http.MethodPost, databasePath+"/duplicate", `{"database":"`+copied+`","owner":"`+copiedRole+`"}`)
		waitFor(func() bool { return c.dead() || finished() })
		var killed bool
		if came, killed = c.disarm(); killed {
			c.again()
			waitFor(finished)
		}
		if live.exists(t, "pg_database", "datname", copied) {
			copies++
			if password := c.shown("/api/v1/postgres/databases/" + copied); password == "" || !signsIn(t, live, copied, copiedRole, password) {
				t.Fatalf("after kill %d a copy has no password that works", c.kills)
			}
			mustExec(t, live.super, "DROP DATABASE "+copied+" WITH (FORCE)")
			mustExec(t, live.super, "DROP ROLE "+copiedRole)
			mustExec(t, vault, "DELETE FROM public.project_credentials WHERE role_name = $1", copiedRole)
		} else if live.exists(t, "pg_roles", "rolname", copiedRole) || len(queryStrings(t, vault, "SELECT role_name FROM public.project_credentials WHERE role_name = $1", copiedRole)) != 0 {
			t.Fatalf("after kill %d the role or the password of a copy stayed", c.kills)
		}
	}
	duplicate := c.kills - create - rotate
	if duplicate < 10 || copies == 0 {
		t.Fatalf("killed %d times, and %d copies were there afterwards", duplicate, copies)
	}
	works(c.shown(databasePath))

	userWorks, lost := func(password string) {
		t.Helper()
		if !signsInToRedis(t, user, password) {
			t.Fatalf("after kill %d the console shows a password that Redis refuses", c.kills)
		}
	}, 0
	userReady := func() {
		t.Helper()
		password := c.shown(userPath)
		if password == "" {
			lost++
			// The way out that the console names.
			password = c.password(c.ask(http.MethodPost, userPath+"/credentials/rotate", "{}"))
		}
		userWorks(password)
	}
	createUser := `{"username":"` + user + `","key_pattern":"` + user + `","preset":"app"}`
	c.everyMessage(http.MethodPost, "/api/v1/redis/users", createUser, func() {
		if err := redisServer.Do(context.Background(), "ACL", "GETUSER", user).Err(); errors.Is(err, redis.Nil) {
			return
		} else if err != nil {
			t.Fatal(err)
		}
		userReady()
		forgetUser()
	})
	c.password(c.ask(http.MethodPost, "/api/v1/redis/users", createUser))
	c.everyMessage(http.MethodPost, userPath+"/credentials/rotate", "{}", userReady)
	for range 15 {
		c.killedAfter(time.Duration(rand.IntN(30))*time.Millisecond, http.MethodPost, userPath+"/credentials/rotate", "{}")
		userReady()
	}
	withRedis := c.kills - create - rotate - duplicate
	if withRedis < 30 || lost == 0 || lost >= withRedis {
		t.Fatalf("killed %d times, and %d times nobody knew the password", withRedis, lost)
	}
	t.Logf("kills: %d while a database was made, %d while its password changed (%d times it had), %d while it was copied, %d with Redis (%d times nobody knew the password)", create, rotate, changed, duplicate, withRedis, lost)

	// None of these passwords may be anywhere but in the vault.
	kept := c.log.String()
	for _, suffix := range []string{"", "-wal"} {
		raw, err := os.ReadFile(c.sqlite + suffix)
		if err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
		kept += string(raw)
	}
	if !strings.Contains(kept, "postgres.credential.rotate") {
		t.Fatal("looked in the wrong place")
	}
	for password := range c.passwords {
		if strings.Contains(kept, password) {
			t.Fatal("a password is in the log or in the records of the console")
		}
	}
}
