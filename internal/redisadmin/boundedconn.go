package redisadmin

import (
	"context"
	"net"
	"syscall"

	"github.com/redis/go-redis/v9"
)

// maxReplyBytes is the most Redgres takes in for one request. A single hash
// field, list item or member can be 512 MB, and Redis has no command that
// returns the entries of a page with only the start of each.
const maxReplyBytes = 16 << 20

// boundReplies makes every connection of a client stop at a reply that is too
// large. The rest of such a reply would be taken for the answer to the next
// request, so the connection is of no further use.
func boundReplies(opts *redis.Options) {
	dial := redis.NewDialer(opts)
	opts.Dialer = func(ctx context.Context, network, addr string) (net.Conn, error) {
		conn, err := dial(ctx, network, addr)
		if err != nil {
			return nil, err
		}
		bounded := &boundedConn{Conn: conn}
		// The client uses this to notice a connection that Redis has closed.
		if raw, ok := conn.(syscall.Conn); ok {
			return &boundedSocket{boundedConn: bounded, Conn: raw}, nil
		}
		return bounded, nil
	}
}

type boundedConn struct {
	net.Conn
	read    int
	stopped bool
}

func (c *boundedConn) Write(p []byte) (int, error) {
	if c.stopped {
		return 0, ErrTooLarge
	}
	c.read = 0
	return c.Conn.Write(p)
}

func (c *boundedConn) Read(p []byte) (int, error) {
	left := maxReplyBytes - c.read
	if c.stopped || (left == 0 && len(p) > 0) {
		c.stopped = true
		return 0, ErrTooLarge
	}
	// One read can return megabytes at once.
	n, err := c.Conn.Read(p[:min(len(p), left)])
	c.read += n
	return n, err
}

type boundedSocket struct {
	*boundedConn
	syscall.Conn
}
