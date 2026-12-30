package main

import (
	"context"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

const servePortsTest = "REDGRES_TEST_SERVE_PORTS"

// consoleOn is this program as the console. It gets the sockets as systemd passes them.
func consoleOn(t *testing.T, env []string, sockets ...*os.File) *exec.Cmd {
	t.Helper()
	start := `exec "$0"`
	if len(sockets) > 0 {
		start = `LISTEN_PID=$$ LISTEN_FDS=` + string(rune('0'+len(sockets))) + ` LISTEN_FDNAMES=any exec "$0"`
	}
	cmd := exec.Command("/bin/sh", "-c", start, os.Args[0])
	cmd.Dir = t.TempDir()
	cmd.Env = append([]string{servePortsTest + "=1", "PATH=/usr/bin:/bin"}, env...)
	cmd.ExtraFiles = sockets
	cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	return cmd
}

func stopConsole(t *testing.T, cmd *exec.Cmd) {
	t.Helper()
	_ = cmd.Process.Signal(syscall.SIGTERM)
	if err := cmd.Wait(); err != nil {
		t.Fatal(err)
	}
}

// ask sends the request at once, and tells later what came back.
func ask(address, path string) <-chan int {
	answer := make(chan int, 1)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		request, _ := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+address+path, nil)
		transport := &http.Transport{DisableKeepAlives: true}
		client := &http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
		response, err := client.Do(request)
		if err != nil {
			answer <- 0
			return
		}
		_, _ = io.Copy(io.Discard, response.Body)
		_ = response.Body.Close()
		answer <- response.StatusCode
	}()
	return answer
}

func TestTheConsoleAnswersOnThePortsThatRootHolds(t *testing.T) {
	if testing.Short() {
		t.Skip("starts the console three times")
	}
	var addresses [5]string
	var sockets []*os.File
	var root []net.Listener
	// The last one is of a setting that is gone.
	for i, listen := range []string{"127.0.0.1:0", "127.0.0.1:0", "127.0.0.1:0", ":0", "127.0.0.1:0"} {
		listener, err := net.Listen("tcp", listen)
		if err != nil {
			t.Fatal(err)
		}
		defer listener.Close()
		file, err := listener.(*net.TCPListener).File()
		if err != nil {
			t.Fatal(err)
		}
		defer file.Close()
		root = append(root, listener)
		addresses[i] = listener.Addr().String()
		// systemd passes them in any order.
		sockets = append([]*os.File{file}, sockets...)
	}
	_, setupPort, _ := net.SplitHostPort(addresses[3])
	setup := "127.0.0.1:" + setupPort
	env := []string{
		"REDGRES_SQLITE_PATH=" + filepath.Join(t.TempDir(), "redgres.sqlite3"),
		"REDGRES_ADDRESS=" + addresses[0],
		"REDGRES_BOOTSTRAP_ADDRESS=0.0.0.0:" + setupPort,
		"REDGRES_TOOL_GATE_PGADMIN_LISTEN=" + addresses[1],
		"REDGRES_TOOL_GATE_PGADMIN_UPSTREAM=http://127.0.0.1:1",
		"REDGRES_TOOL_GATE_REDISINSIGHT_LISTEN=" + addresses[2],
		"REDGRES_TOOL_GATE_REDISINSIGHT_UPSTREAM=http://127.0.0.1:1",
	}
	everything := func(when string) func() {
		console, gate1, gate2, other := ask(addresses[0], "/api/v1/healthz"), ask(addresses[1], "/"), ask(addresses[2], "/"), ask(setup, "/api/v1/healthz")
		return func() {
			t.Helper()
			for name, got := range map[string][2]int{"the console": {<-console, 200}, "pgAdmin": {<-gate1, 303}, "Redis Insight": {<-gate2, 303}, "the setup address": {<-other, 200}} {
				if got[0] != got[1] {
					t.Errorf("%s: %s answered %d, not %d", when, name, got[0], got[1])
				}
			}
		}
	}

	waiting := everything("asked before the start")
	first := consoleOn(t, env, sockets...)
	waiting()
	stopConsole(t, first)
	waiting = everything("asked while the console was stopped")
	second := consoleOn(t, env, sockets...)
	waiting()
	stopConsole(t, second)

	// Without systemd it opens them itself.
	for i := range root {
		_ = root[i].Close()
		_ = sockets[i].Close()
	}
	third := consoleOn(t, env)
	for deadline := time.Now().Add(30 * time.Second); <-ask(addresses[0], "/api/v1/healthz") != 200; time.Sleep(50 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the console does not answer without systemd")
		}
	}
	everything("without systemd")()
	stopConsole(t, third)
}
