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
	replies replyFollower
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
	if fits := c.replies.follow(p[:n], left); fits < n {
		c.stopped = true
		return fits, ErrTooLarge
	}
	c.read += n
	return n, err
}

// replyFollower reads along with the client. Redis announces the length of a
// string before it sends it, and the client sets aside that much memory at once:
// the length has to be stopped, not only the string.
type replyFollower struct {
	payload int // bytes still to come of an announced string and its line end
	inLine  bool
	sized   bool // the line announces the length of a string
	length  int
}

// follow returns how much of p the client may see: all of it, or everything
// before the end of a line that announces more than what is left of the limit.
func (f *replyFollower) follow(p []byte, left int) int {
	for at := 0; at < len(p); {
		if f.payload > 0 {
			n := min(f.payload, len(p)-at)
			f.payload -= n
			at += n
			continue
		}
		char := p[at]
		at++
		switch {
		case !f.inLine:
			f.inLine, f.length = true, 0
			f.sized = char == '$' || char == '=' || char == '!'
		case char == '\n':
			f.inLine = false
			if !f.sized {
				continue
			}
			f.payload = f.length + len("\r\n")
			if f.payload > left-at {
				return at - 1
			}
		case char == '-':
			f.sized = false // a string that does not exist has the length -1
		case char >= '0' && char <= '9' && f.length <= maxReplyBytes:
			f.length = f.length*10 + int(char-'0')
		}
	}
	return len(p)
}

type boundedSocket struct {
	*boundedConn
	syscall.Conn
}
