package redisadmin

import (
	"context"
	"errors"
	"io"
	"net"
	"strings"
	"syscall"
	"testing"

	"github.com/redis/go-redis/v9"
)

// endless answers every read and remembers what was written.
type endless struct {
	net.Conn
	written strings.Builder
}

func (e *endless) Read(p []byte) (int, error)  { return len(p), nil }
func (e *endless) Write(p []byte) (int, error) { return e.written.Write(p) }

func TestBoundedConnStopsAtALargeReply(t *testing.T) {
	inner := &endless{}
	conn := &boundedConn{Conn: inner}
	buf := make([]byte, 1<<20)
	for range 3 {
		if _, err := conn.Write([]byte("a")); err != nil {
			t.Fatal(err)
		}
		// Each request may take in the whole limit.
		if _, err := io.CopyN(io.Discard, conn, maxReplyBytes); err != nil {
			t.Fatalf("a reply within the limit: %v", err)
		}
	}
	if n, err := conn.Read(buf); n != 0 || !errors.Is(err, ErrTooLarge) {
		t.Fatalf("one byte over the limit: %d %v", n, err)
	}
	// A single read must not pass the limit either.
	whole := &boundedConn{Conn: inner}
	if n, err := io.ReadFull(whole, make([]byte, maxReplyBytes+1)); n != maxReplyBytes || !errors.Is(err, ErrTooLarge) {
		t.Fatalf("one large read: %d %v", n, err)
	}
	// What is left of the reply must never look like the answer to a new request.
	if _, err := conn.Write([]byte("b")); !errors.Is(err, ErrTooLarge) || inner.written.String() != "aaa" {
		t.Fatalf("a stopped connection took another request: %v", err)
	}
	if _, err := conn.Read(buf); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("read after the stop: %v", err)
	}
}

func TestBoundRepliesKeepsTheSocketVisible(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	opts := &redis.Options{Addr: listener.Addr().String()}
	boundReplies(opts)
	conn, err := opts.Dialer(context.Background(), "tcp", opts.Addr)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if _, ok := conn.(syscall.Conn); !ok {
		t.Fatal("the client can no longer tell a closed connection")
	}
	if _, ok := conn.(*boundedSocket); !ok {
		t.Fatalf("connection = %T", conn)
	}
}
