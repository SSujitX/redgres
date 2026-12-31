package lastanswer

import (
	"bufio"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"runtime"
	"testing"
	"time"
)

const headerTime = 2 * time.Second

type stopper interface {
	Serve(net.Listener) error
	Shutdown(context.Context) error
}

func plain(handler http.HandlerFunc) *http.Server {
	return &http.Server{Handler: handler, ReadHeaderTimeout: headerTime}
}

func done(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "done") }

// start serves, and gives the address and what Serve returned.
func start(t *testing.T, server stopper) (string, <-chan error) {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	served := make(chan error, 1)
	go func() { served <- server.Serve(listener) }()
	return listener.Addr().String(), served
}

// answers skips on Windows: it can reset a connection that a Go server closes behind its
// answer, at any time and not only at the end, and then the client loses the answer.
func answers(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("Windows loses answers by itself")
	}
}

func dial(t *testing.T, address string) net.Conn {
	t.Helper()
	conn, err := net.Dial("tcp", address)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	_ = conn.SetDeadline(time.Now().Add(10 * time.Second))
	return conn
}

// taken waits until the server has accepted everything: it answers a later connection.
func taken(t *testing.T, address string) {
	t.Helper()
	conn := dial(t, address)
	if _, err := ask(conn); err != nil {
		t.Fatal(err)
	}
	_ = conn.Close()
}

func ask(conn net.Conn) (*http.Response, error) {
	if _, err := io.WriteString(conn, "GET / HTTP/1.1\r\nHost: test\r\n\r\n"); err != nil {
		return nil, err
	}
	response, err := http.ReadResponse(bufio.NewReader(conn), nil)
	if err != nil {
		return nil, err
	}
	_, err = io.Copy(io.Discard, response.Body)
	return response, err
}

func end(server stopper, limit time.Duration) <-chan error {
	ended := make(chan error, 1)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), limit)
		defer cancel()
		ended <- server.Shutdown(ctx)
	}()
	return ended
}

// asksLate connects, lets the end begin, and sends its request only then.
func asksLate(t *testing.T, server stopper) (*http.Response, error) {
	t.Helper()
	address, served := start(t, server)
	conn := dial(t, address)
	taken(t, address)
	ended := end(server, 10*time.Second)
	if err := <-served; !errors.Is(err, http.ErrServerClosed) {
		t.Errorf("Serve returned %v", err)
	}
	time.Sleep(100 * time.Millisecond)
	response, problem := ask(conn)
	if err := <-ended; err != nil {
		t.Errorf("the end failed: %v", err)
	}
	return response, problem
}

func TestARequestThatComesAfterTheEndBeganIsAnswered(t *testing.T) {
	answers(t)
	response, err := asksLate(t, New(plain(done)))
	if err != nil {
		t.Fatalf("closed without an answer: %v", err)
	}
	if response.StatusCode != http.StatusOK || !response.Close {
		t.Errorf("answered %d, and says that it closes: %v", response.StatusCode, response.Close)
	}
}

// When this fails, Go has repaired it and this package can go.
func TestGoItselfStillDropsIt(t *testing.T) {
	if _, err := asksLate(t, plain(done)); err == nil {
		t.Error("http.Server.Shutdown answered the request")
	}
}

func TestARequestInWorkIsFinished(t *testing.T) {
	answers(t)
	begun, finish := make(chan struct{}), make(chan struct{})
	server := New(plain(func(w http.ResponseWriter, r *http.Request) { close(begun); <-finish; done(w, r) }))
	address, _ := start(t, server)
	conn := dial(t, address)
	answer := make(chan error, 1)
	go func() { _, err := ask(conn); answer <- err }()
	<-begun
	ended := end(server, 10*time.Second)
	select {
	case <-ended:
		t.Fatal("it did not wait for the request")
	case <-time.After(200 * time.Millisecond):
	}
	close(finish)
	if err := <-answer; err != nil {
		t.Errorf("no answer: %v", err)
	}
	if err := <-ended; err != nil {
		t.Error(err)
	}
}

func TestAConnectionBetweenTwoRequestsHoldsNothingUp(t *testing.T) {
	server := New(plain(done))
	address, _ := start(t, server)
	if _, err := ask(dial(t, address)); err != nil {
		t.Fatal(err)
	}
	begin := time.Now()
	if err := <-end(server, 10*time.Second); err != nil {
		t.Fatal(err)
	}
	if took := time.Since(begin); took > headerTime/2 {
		t.Errorf("the end took %s", took)
	}
}

func TestASilentConnectionHoldsItUpNoLongerThanTheHeaderTime(t *testing.T) {
	server := New(plain(done))
	address, _ := start(t, server)
	dial(t, address)
	taken(t, address)
	begin := time.Now()
	if err := <-end(server, 10*time.Second); err != nil {
		t.Fatal(err)
	}
	if took := time.Since(begin); took > headerTime+time.Second {
		t.Errorf("the end took %s", took)
	}
}

func TestTheLimitCounts(t *testing.T) {
	begun, finish := make(chan struct{}), make(chan struct{})
	server := New(plain(func(http.ResponseWriter, *http.Request) { close(begun); <-finish }))
	defer close(finish)
	address, _ := start(t, server)
	conn := dial(t, address)
	go func() { _, _ = ask(conn) }()
	<-begun
	if err := <-end(server, 100*time.Millisecond); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("the end returned %v", err)
	}
}

func TestTheEndBeforeTheBeginning(t *testing.T) {
	server := New(plain(done))
	if err := <-end(server, time.Second); err != nil {
		t.Fatal(err)
	}
	_, served := start(t, server)
	if err := <-served; !errors.Is(err, http.ErrServerClosed) {
		t.Errorf("Serve returned %v", err)
	}
}

func TestCloseEndsServeToo(t *testing.T) {
	server := New(plain(done))
	address, served := start(t, server)
	taken(t, address)
	_ = server.Close()
	if err := <-served; !errors.Is(err, http.ErrServerClosed) {
		t.Errorf("Serve returned %v", err)
	}
}
