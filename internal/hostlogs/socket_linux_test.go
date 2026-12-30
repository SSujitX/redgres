package hostlogs

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/SSujitX/redgres/internal/hostsystem"
	"github.com/SSujitX/redgres/internal/roothelper"
)

// TestMain lets a test start this program again as another user.
func TestMain(m *testing.M) {
	if socket := os.Getenv("HOSTLOGS_TEST_CALL"); socket != "" {
		_, err := Client{Socket: socket}.Sources(context.Background())
		fmt.Println("result:", err)
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func needRoot(t *testing.T) {
	t.Helper()
	if os.Getuid() != 0 {
		t.Skip("needs root")
	}
}

func TestHelperOverASocket(t *testing.T) {
	needRoot(t)
	dir, err := os.MkdirTemp("", "hostlogs")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "logs.sock")
	listener, err := roothelper.Listener(path)
	if err != nil {
		t.Fatal(err)
	}
	// Everybody can open the socket here, so only the check of the caller is left.
	if err := errors.Join(os.Chmod(dir, 0o755), os.Chmod(path, 0o666)); err != nil {
		t.Fatal(err)
	}
	// On a new machine the log of the packages can be empty. The last line of a file that somebody
	// may still be writing is left out, so this one is an hour old.
	helper, packages, before := NewHelper(), dir+"/var/log/dpkg.log", time.Now().Add(-time.Hour)
	helper.root, helper.family = dir, hostsystem.Debian
	if err := errors.Join(os.MkdirAll(filepath.Dir(packages), 0o755),
		os.WriteFile(packages, []byte("2026-12-22 16:01:01 status installed libc-bin:amd64 2.39-0ubuntu8.13\n"), 0o644),
		os.Chtimes(packages, before, before)); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	log := make(journal, 9)
	served := make(chan error, 1)
	go func() { served <- helper.Serve(ctx, listener, slog.New(slog.NewTextHandler(log, nil))) }()
	client := Client{Socket: path}

	list, err := client.Sources(ctx)
	if err != nil || len(list) != len(sources) || list[14].ID != "packages" || !list[14].Available {
		t.Fatalf("sources: %+v %v", list, err)
	}
	page, err := client.Read(ctx, Query{Source: "packages", Limit: 500})
	if err != nil || len(page.Entries) == 0 || page.Newest == "" {
		t.Fatalf("packages: %d entries, %v", len(page.Entries), err)
	}
	if next, err := client.Read(ctx, Query{Source: "packages", Limit: 500, After: page.Newest}); err != nil || len(next.Entries) != 0 || next.Newest != page.Newest {
		t.Fatalf("poll: %+v %v", next, err)
	}
	if _, err := client.Read(ctx, Query{Source: "../dpkg.log", Limit: 5}); !errors.Is(err, ErrUnknownSource) {
		t.Fatalf("unknown source: %v", err)
	}
	if _, err := client.Read(ctx, Query{Source: "packages", Limit: 5, After: "j1.2.3.4.5.6"}); !errors.Is(err, ErrBadPosition) {
		t.Fatalf("position of another log: %v", err)
	}

	other := exec.Command("/proc/self/exe")
	other.Env = []string{"HOSTLOGS_TEST_CALL=" + path}
	other.Dir = "/"
	other.SysProcAttr = &syscall.SysProcAttr{Credential: &syscall.Credential{Uid: 65534, Gid: 65534}}
	raw, err := other.CombinedOutput()
	if err != nil || !strings.Contains(string(raw), "result: "+roothelper.ErrUnavailable.Error()) {
		t.Fatalf("another user: %q %v", raw, err)
	}

	// The caller is sent away first, and the line comes then.
	select {
	case line := <-log:
		if !strings.Contains(line, roothelper.ErrCaller.Error()) {
			t.Fatalf("log: %s", line)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("the log does not say that somebody else asked")
	}
	cancel()
	if err := <-served; err != nil {
		t.Fatal(err)
	}
	if len(log) != 0 {
		t.Fatalf("log: %s", <-log)
	}
}

// journal is a log, line by line.
type journal chan string

func (j journal) Write(line []byte) (int, error) { j <- string(line); return len(line), nil }

func running(t *testing.T, mark string) int {
	t.Helper()
	found, _ := filepath.Glob("/proc/[0-9]*/cmdline")
	n := 0
	for _, path := range found {
		if raw, err := os.ReadFile(path); err == nil && strings.Contains(string(raw), mark) {
			n++
		}
	}
	return n
}

// A page that is closed, a time that is up and a page that is full all end the
// child and what it started.
func TestChildrenEndWithTheirReader(t *testing.T) {
	needRoot(t)
	for name, end := range map[string]func(command, context.CancelFunc, net.Conn){
		"full":    func(c command, _ context.CancelFunc, _ net.Conn) { _ = c.finish() },
		"time up": func(_ command, cancel context.CancelFunc, _ net.Conn) { cancel() },
	} {
		ctx, cancel := context.WithCancel(context.Background())
		mark := fmt.Sprintf("31%d", 1000+len(name))
		c, err := startCommand(ctx, false, "/bin/sh", "-c", "echo ready; sleep "+mark+" & sleep "+mark)
		if err != nil {
			t.Fatal(err)
		}
		line := make([]byte, 6)
		if _, err := io.ReadFull(c, line); err != nil {
			t.Fatal(err)
		}
		// The shell says ready before it starts them.
		for wait := time.Now(); running(t, mark) < 2; time.Sleep(5 * time.Millisecond) {
			if time.Since(wait) > 3*time.Second {
				t.Fatalf("%s: %d children", name, running(t, mark))
			}
		}
		end(c, cancel, nil)
		start := time.Now()
		_, _ = io.Copy(io.Discard, c)
		if err := c.finish(); err != nil {
			t.Logf("%s: %v", name, err)
		}
		for running(t, mark) > 0 && time.Since(start) < 3*time.Second {
			time.Sleep(20 * time.Millisecond)
		}
		if n := running(t, mark); n > 0 {
			t.Errorf("%s: %d children are left", name, n)
		}
		cancel()
	}
}

func TestCallerThatLeavesEndsTheChild(t *testing.T) {
	needRoot(t)
	h := NewHelper()
	started := make(chan struct{})
	h.start = func(ctx context.Context, merged bool, _ string, _ ...string) (command, error) {
		defer close(started)
		return startCommand(ctx, merged, "/bin/sleep", "32123")
	}
	near, far := net.Pipe()
	done := make(chan error, 1)
	go func() { done <- h.Handle(context.Background(), far) }()
	if _, err := near.Write([]byte(`{"op":"read","source":"system","limit":5}` + "\n")); err != nil {
		t.Fatal(err)
	}
	<-started
	_ = near.Close()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("the helper goes on for nobody")
	}
	if n := running(t, "32123"); n > 0 {
		t.Fatalf("%d children are left", n)
	}
}

func TestChildSeesNothingOfTheHelper(t *testing.T) {
	needRoot(t)
	t.Setenv("DOCKER_HOST", "tcp://203.0.113.7:2375")
	t.Setenv("SYSTEMD_PAGER", "x")
	c, err := startCommand(context.Background(), false, "/usr/bin/env")
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := io.ReadAll(c)
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
	if got := string(raw); got != "PATH=/usr/sbin:/usr/bin:/sbin:/bin\nLC_ALL=C\nHOME=/nonexistent\n" {
		t.Fatalf("environment:\n%s", got)
	}
}

// The group of PostgreSQL can write in its log directory.
func TestLogFileThatIsNoFile(t *testing.T) {
	dir := t.TempDir()
	h := testHelper(later)
	secret := filepath.Join(dir, "secret")
	link, fifo := filepath.Join(dir, "link"), filepath.Join(dir, "fifo")
	if err := errors.Join(os.WriteFile(secret, []byte("2026-12-22 18:01:02 UTC [1] LOG:  hidden thing\n"), 0o600), os.Symlink(secret, link), syscall.Mkfifo(fifo, 0o600)); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{link, fifo, dir} {
		start := time.Now()
		page, err := h.readFile(context.Background(), path, postgresFormat, Query{Limit: 5})
		if err == nil || len(page.Entries) > 0 || time.Since(start) > time.Second {
			t.Errorf("%s: %+v %v", path, page, err)
		}
	}
	if err := os.Rename(link, secret+".1"); err != nil {
		t.Fatal(err)
	}
	if page, err := h.readFile(context.Background(), secret, postgresFormat, Query{Limit: 5}); err != nil || len(page.Entries) != 1 {
		t.Errorf("an older file that is a link: %+v %v", page, err)
	}
}
