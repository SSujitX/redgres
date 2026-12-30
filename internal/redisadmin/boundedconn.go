package redisadmin

import (
	"bytes"
	"context"
	"fmt"
	"net"
	"strings"
	"syscall"

	"github.com/redis/go-redis/v9"
)

// maxReplyBytes is the most Redgres takes in for one request. A single hash
// field, list item or member can be 512 MB, and Redis has no command that
// returns the entries of a page with only the start of each.
const maxReplyBytes = 16 << 20

// MaxUsersBytes is the most for the rules of all users in a backup, and when they come back
// from one. 5,000 users of the preset app are 11 to 14 MB, and an owner who has more still
// needs a backup.
const MaxUsersBytes = 128 << 20

// maxReplyItems is the most items Redgres takes in for one request. The client
// sets memory aside for all items of a list as soon as Redis announces their
// number, and needs far more for each than Redis does to send it. An entry of a
// stream can have millions of fields.
const maxReplyItems = 400_000

// fullReply is what Redis says to a new connection above its limit before it closes it. The
// client would then try to sign in another way and report no more than a closed connection.
var fullReply = []byte("-ERR max number of clients")

// boundReplies makes every connection of a client stop at a reply that is too
// large. The rest of such a reply would be taken for the answer to the next
// request, so the connection is of no further use.
func boundReplies(opts *redis.Options, most int) {
	dial := opts.Dialer
	if dial == nil {
		dial = redis.NewDialer(opts)
	}
	opts.Dialer = func(ctx context.Context, network, addr string) (net.Conn, error) {
		conn, err := dial(ctx, network, addr)
		if err != nil {
			return nil, err
		}
		bounded := &boundedConn{Conn: conn, most: most}
		// The client uses this to notice a connection that Redis has closed.
		if raw, ok := conn.(syscall.Conn); ok {
			return &boundedSocket{boundedConn: bounded, Conn: raw}, nil
		}
		return bounded, nil
	}
}

type boundedConn struct {
	net.Conn
	most     int // bytes for one request
	read     int
	answered bool
	refused  error // the client asks more than once
	stopped  bool
	replies  replyFollower
}

func (c *boundedConn) Write(p []byte) (int, error) {
	if c.stopped {
		return 0, ErrTooLarge
	}
	c.read, c.replies.items = 0, 0
	return c.Conn.Write(p)
}

func (c *boundedConn) Read(p []byte) (int, error) {
	if c.refused != nil {
		return 0, c.refused
	}
	left := c.most - c.read
	if c.stopped || (left == 0 && len(p) > 0) {
		c.stopped = true
		return 0, ErrTooLarge
	}
	// One read can return megabytes at once.
	n, err := c.Conn.Read(p[:min(len(p), left)])
	if !c.answered && bytes.HasPrefix(p[:n], fullReply) {
		c.refused = fmt.Errorf("a new connection: %w", ErrFull) // the client passes on only what is inside
		return 0, c.refused
	}
	c.answered = c.answered || n > 0
	if fits := c.replies.follow(p[:n], left); fits < n {
		c.stopped = true
		return fits, ErrTooLarge
	}
	c.read += n
	return n, err
}

// replyFollower reads along with the client. Redis announces the length of a
// string or a list before it sends it, and the client sets aside that much memory
// at once: the length has to be stopped, not only what follows.
type replyFollower struct {
	payload int // bytes still to come of an announced string and its line end
	items   int // announced since the last request
	inLine  bool
	kind    byte // of a line that announces a length, else 0
	length  int
}

// follow returns how much of p the client may see: all of it, or everything
// before the end of a line that announces more than what is left of the limits.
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
			f.kind = 0
			if strings.IndexByte("$=!*~>%|", char) >= 0 {
				f.kind = char
			}
		case char == '\n':
			f.inLine = false
			switch f.kind {
			case 0:
			case '$', '=', '!':
				f.payload = f.length + len("\r\n")
				if f.payload > left-at {
					return at - 1
				}
			default:
				f.items += f.length
				if f.kind == '%' || f.kind == '|' { // pairs
					f.items += f.length
				}
				if f.items > maxReplyItems {
					return at - 1
				}
			}
		case char == '-':
			f.kind = 0 // what does not exist has the length -1
		case char >= '0' && char <= '9' && f.length <= MaxUsersBytes:
			f.length = f.length*10 + int(char-'0')
		}
	}
	return len(p)
}

type boundedSocket struct {
	*boundedConn
	syscall.Conn
}
