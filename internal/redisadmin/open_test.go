package redisadmin

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SSujitX/redgres/internal/config"
)

// standIn is a server that speaks as much of the protocol as a connection needs. It notes
// every command.
type standIn struct {
	addr    string
	mu      sync.Mutex
	answers map[string]string // the whole reply to a command; everything else gets +OK
	waits   map[string]time.Duration
	asked   []string
}

func newStandIn(t *testing.T, version string) *standIn {
	return newStandInAt(t, "127.0.0.1:0", version)
}

func newStandInAt(t *testing.T, at, version string) *standIn {
	t.Helper()
	listener, err := net.Listen("tcp", at)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	info := infoServerVersion(version)
	s := &standIn{addr: listener.Addr().String(), answers: map[string]string{
		"HELLO": "%1\r\n+proto\r\n:3\r\n",
		"PING":  "+PONG\r\n",
		"INFO":  fmt.Sprintf("$%d\r\n%s\r\n", len(info), info),
	}}
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			go s.serve(conn)
		}
	}()
	return s
}

func (s *standIn) set(command, reply string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.answers[command] = reply
}

func (s *standIn) times(command string) (n int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, one := range s.asked {
		if one == command {
			n++
		}
	}
	return n
}

func (s *standIn) serve(conn net.Conn) {
	defer conn.Close()
	read := bufio.NewReader(conn)
	number := func() int {
		line, err := read.ReadString('\n')
		if err != nil || len(line) < 3 {
			return -1
		}
		n, _ := strconv.Atoi(strings.TrimSpace(line[1:]))
		return n
	}
	for {
		var words []string
		for range number() {
			word := make([]byte, number()+2)
			if _, err := io.ReadFull(read, word); err != nil {
				return
			}
			words = append(words, string(word[:len(word)-2]))
		}
		if len(words) == 0 {
			return
		}
		command := strings.ToUpper(words[0])
		s.mu.Lock()
		s.asked = append(s.asked, command)
		reply, ok := s.answers[command]
		wait := s.waits[command]
		s.mu.Unlock()
		time.Sleep(wait)
		if !ok {
			reply = "+OK\r\n"
		}
		if _, err := conn.Write([]byte(reply)); err != nil {
			return
		}
	}
}

func openAt(t *testing.T, addr, expected string) (*Service, config.Config) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "redis-admin-url")
	if err := os.WriteFile(path, []byte("redis://ops_admin:canary-secret@"+addr+"/0\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := config.Config{RedisAdminURLFile: path, RedisExpectedSeries: expected}
	start := time.Now()
	svc, closer, err := Open(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(closer)
	if took := time.Since(start); took > time.Second {
		t.Fatalf("the start waited %s for Redis", took)
	}
	return svc, cfg
}

// With thousands of users Redis takes 2 to 3 seconds for the first ACL SAVE after its start. The
// user is saved then, and must not be called lost.
func TestTheFirstSaveAfterAStartOfRedisTakesLong(t *testing.T) {
	t.Parallel()
	redis := newStandIn(t, "8.2.13")
	redis.mu.Lock()
	redis.waits = map[string]time.Duration{"ACL": 3200 * time.Millisecond}
	redis.mu.Unlock()
	svc, _ := openAt(t, redis.addr, "8.2")
	if !svc.persistACL(t.Context()) {
		t.Fatal("the console did not wait until Redis had saved its users")
	}
}

func TestOpenWorksBeforeRedisDoes(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := listener.Addr().String()
	_ = listener.Close()
	svc, cfg := openAt(t, addr, "8.12")
	for name, err := range map[string]error{
		"Ping":       svc.Ping(t.Context()),
		"ListUsers":  func() error { _, err := svc.ListUsers(t.Context(), UserQuery{}); return err }(),
		"OpenBackup": func() error { _, err := OpenBackup(t.Context(), cfg); return err }(),
	} {
		if !errors.Is(err, ErrUnavailable) || strings.Contains(err.Error(), addr) || strings.Contains(err.Error(), "ops_admin") {
			t.Fatalf("%s = %v", name, err)
		}
	}
}

func TestEveryConnectionChecksTheSeries(t *testing.T) {
	good := newStandIn(t, "8.12.2")
	svc, _ := openAt(t, good.addr, "8.12")
	for range 3 {
		if err := svc.Ping(t.Context()); err != nil {
			t.Fatalf("Ping = %v", err)
		}
	}
	if good.times("PING") != 3 || good.times("INFO") != 1 {
		t.Fatalf("PING %d times, INFO %d times, want 3 and one for the connection", good.times("PING"), good.times("INFO"))
	}

	other := newStandIn(t, "8.8.6")
	svc, cfg := openAt(t, other.addr, "8.12")
	for name, ask := range map[string]func() error{
		"the pool": func() error { return svc.Ping(t.Context()) },
		"another database": func() error {
			keys, done := svc.client.InDatabase(3)
			defer done()
			_, err := keys.KeySizes(t.Context(), []string{"a"})
			return err
		},
		"the backup": func() error { _, err := OpenBackup(t.Context(), cfg); return err },
	} {
		var refused Unavailable
		if err := ask(); !errors.As(err, &refused) || refused.Reason != ReasonWrongVersion || !strings.Contains(refused.Message, "Redis 8.8 runs, but the settings of Redgres expect 8.12") {
			t.Fatalf("%s: %v", name, err)
		}
	}
	if n := other.times("PING") + other.times("MEMORY"); n != 0 {
		t.Fatalf("a Redis that was refused got %d commands", n)
	}
}

func TestWhatRedisAnswersIsTold(t *testing.T) {
	server := newStandIn(t, "8.12.2")
	server.set("PING", "-LOADING Redis is loading the dataset in memory\r\n")
	svc, _ := openAt(t, server.addr, "")
	if err := svc.Ping(t.Context()); err != ErrStarting {
		t.Fatalf("Ping while it loads = %v", err)
	}
	server.set("PING", "-MISCONF Redis is configured to save RDB snapshots\r\n")
	if err := svc.Ping(t.Context()); err != nil {
		t.Fatalf("Ping while it cannot save = %v", err)
	}

	server.set("PING", "-BUSY Redis is busy running a script.\r\n")
	if err := svc.Ping(t.Context()); err != ErrBusy {
		t.Fatalf("Ping while a script runs = %v", err)
	}

	full := newStandIn(t, "8.12.2")
	full.set("HELLO", "-ERR max number of clients reached\r\n")
	svc, cfg := openAt(t, full.addr, "")
	if err := svc.Ping(t.Context()); err != ErrFull {
		t.Fatalf("Ping without a free connection = %v", err)
	}
	if _, err := OpenBackup(t.Context(), cfg); err != ErrFull {
		t.Fatalf("a backup without a free connection = %v", err)
	}

	closed := newStandIn(t, "8.12.2")
	for _, command := range []string{"HELLO", "AUTH"} {
		closed.set(command, "-WRONGPASS invalid username-password pair or user is disabled.\r\n")
	}
	svc, _ = openAt(t, closed.addr, "")
	if err := svc.Ping(t.Context()); err != ErrAuthFailed {
		t.Fatalf("Ping with a wrong password = %v", err)
	}
}

// Redis got the command, and then the line went silent. It may have done it.
func TestALostAnswerIsToldFromARefusal(t *testing.T) {
	server := newStandIn(t, "8.12.2")
	svc, _ := openAt(t, server.addr, "")
	for name, change := range map[string]func(ctx context.Context) error{
		"SETUSER": func(ctx context.Context) error { return svc.client.ACLSetUser(ctx, "worker", "off") },
		"DELUSER": func(ctx context.Context) error {
			_, err := svc.client.ACLDelUser(ctx, "worker")
			return err
		},
	} {
		server.set("ACL", "")
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		if err := change(ctx); !errors.Is(err, ErrOutcomeUnknown) {
			t.Errorf("%s without an answer = %v", name, err)
		}
		cancel()
		server.set("ACL", "-NOPERM User ops_admin has no permissions to run the 'acl' command\r\n")
		if err := change(t.Context()); err == nil || errors.Is(err, ErrOutcomeUnknown) {
			t.Errorf("%s that Redis refused = %v", name, err)
		}
	}
	if n := server.times("ACL"); n != 4 {
		t.Errorf("Redis got %d commands", n)
	}
}

// 5,000 users with long names come near the limit of the console, and there may be more.
func TestABackupTakesInTheRulesOfManyUsers(t *testing.T) {
	server := newStandIn(t, "8.12.2")
	line := "user shop on " + strings.Repeat("+get ", 500)
	server.set("ACL", fmt.Sprintf("*8000\r\n%s", strings.Repeat(fmt.Sprintf("$%d\r\n%s\r\n", len(line), line), 8000)))
	_, cfg := openAt(t, server.addr, "8.12")
	backup, err := OpenBackup(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer backup.Close()
	if lines, err := backup.inner.ACLList(t.Context()).Result(); err != nil || len(lines) != 8000 {
		t.Fatalf("%d users, %v", len(lines), err)
	}
}
