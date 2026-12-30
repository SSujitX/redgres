package redisadmin

import (
	"context"
	"errors"
	"io"
	"net"
	"runtime"
	"strconv"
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
	conn := &boundedConn{Conn: inner, most: maxReplyBytes}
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
	whole := &boundedConn{Conn: inner, most: maxReplyBytes}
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

// list answers every read with the start of a list.
type list struct{ endless }

func (list) Read(p []byte) (int, error) { return copy(p, "*300000\r\n"), nil }

func TestBoundedConnCountsItemsForEachRequest(t *testing.T) {
	conn := &boundedConn{Conn: &list{}, most: maxReplyBytes}
	buf := make([]byte, 64)
	for request := range 3 {
		if _, err := conn.Write([]byte("a")); err != nil {
			t.Fatal(err)
		}
		if _, err := conn.Read(buf); err != nil {
			t.Fatalf("request %d of 300,000 items: %v", request+1, err)
		}
	}
	if _, err := conn.Read(buf); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("600,000 items for one request: %v", err)
	}
}

func TestBoundRepliesKeepsTheSocketVisible(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	opts := &redis.Options{Addr: listener.Addr().String()}
	boundReplies(opts, maxReplyBytes)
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

func TestReplyFollowerStopsAtTheAnnouncedLength(t *testing.T) {
	huge := strconv.Itoa(maxReplyBytes)
	items, more, half := strconv.Itoa(maxReplyItems), strconv.Itoa(maxReplyItems+1), strconv.Itoa(maxReplyItems/2+1)
	for reply, visible := range map[string]string{
		"$5\r\nhello\r\n:12\r\n":               "",
		"*2\r\n$-1\r\n$0\r\n\r\n+OK\r\n":       "",
		"%1\r\n=6\r\ntxt:$9\r\n_\r\n#t\r\n":    "",
		"-ERR $" + huge + "\r\n:1\r\n":         "",
		"$" + huge + "\r\nxx":                  "$" + huge + "\r",
		"*2\r\n$1\r\na\r\n$" + huge + "0\r\nx": "*2\r\n$1\r\na\r\n$" + huge + "0\r",
		"!" + huge + huge + huge + "\r\nx":     "!" + huge + huge + huge + "\r",
		// A value that does not exist has no payload: the next line is a header.
		"$-1\r\n$" + huge + "\r\nx":  "$-1\r\n$" + huge + "\r",
		"*-1\r\n$" + huge + "\r\nx":  "*-1\r\n$" + huge + "\r",
		"*" + items + "\r\n:1\r\n":   "",
		"*" + more + "\r\n:1\r\n":    "*" + more + "\r",
		"~" + more + "\r\n:1\r\n":    "~" + more + "\r",
		">" + more + "\r\n:1\r\n":    ">" + more + "\r",
		"%" + half + "\r\n:1\r\n":    "%" + half + "\r",
		"|" + half + "\r\n:1\r\n":    "|" + half + "\r",
		"*" + huge + huge + "\r\n:1": "*" + huge + huge + "\r",
		// Lists inside lists count together.
		"*2\r\n*" + items + "\r\n:1\r\n": "*2\r\n*" + items + "\r",
	} {
		if visible == "" {
			visible = reply
		}
		// The network may split a reply anywhere.
		for size := 1; size <= len(reply); size++ {
			var f replyFollower
			got, left := "", maxReplyBytes
			for at := 0; at < len(reply); at += size {
				part := reply[at:min(at+size, len(reply))]
				n := f.follow([]byte(part), left)
				got += part[:n]
				left -= n
				if n < len(part) {
					break
				}
			}
			if got != visible {
				t.Fatalf("%q in parts of %d: the client saw %q", reply, size, got)
			}
		}
	}
	// What was read before counts, also across the strings of one reply.
	var f replyFollower
	if n := f.follow([]byte("$10\r\n"), 17); n != 5 {
		t.Fatalf("a string that just fits: %d", n)
	}
	f = replyFollower{}
	if n := f.follow([]byte("$10\r\n"), 16); n != 4 {
		t.Fatalf("a string that just does not fit: %d", n)
	}
}

// The client reserves the memory for a string or a list as soon as it knows its
// length.
func TestLargeRepliesAreNotAllocated(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			go func() {
				defer conn.Close()
				buf := make([]byte, 4096)
				for {
					n, err := conn.Read(buf)
					if err != nil {
						return
					}
					answer := "-ERR unknown command\r\n"
					switch request := string(buf[:n]); {
					case strings.Contains(request, "huge"):
						answer = "$400000000\r\nxxxx"
					case strings.Contains(request, "many"):
						answer = "*100000000\r\n:1\r\n"
					}
					if _, err := io.WriteString(conn, answer); err != nil {
						return
					}
				}
			}()
		}
	}()
	opts := &redis.Options{Addr: listener.Addr().String(), Protocol: 2, DisableIdentity: true}
	boundReplies(opts, maxReplyBytes)
	client := redis.NewClient(opts)
	defer client.Close()
	for _, args := range [][]any{{"GET", "huge"}, {"LRANGE", "many", 0, -1}} {
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		err = client.Do(context.Background(), args...).Err()
		runtime.ReadMemStats(&after)
		if !errors.Is(err, ErrTooLarge) {
			t.Fatalf("%v: err = %v", args, err)
		}
		if got := after.TotalAlloc - before.TotalAlloc; got > 8<<20 {
			t.Fatalf("%v: %d bytes were allocated", args, got)
		}
	}
}
