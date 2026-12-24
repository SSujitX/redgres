package hostterm

import (
	"bufio"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"net"
	"sync"
	"time"

	"github.com/SSujitX/redgres/internal/roothelper"
)

const (
	callTimeout = 30 * time.Second
	// The helper stops reading only while a program does not take what was
	// typed, so a write that waits this long means the connection is lost.
	pageWrite = 2 * time.Minute
)

var (
	ErrKey    = errors.New("terminal key is not valid any more")
	errFailed = errors.New("terminal helper reported a failure")
)

// Client is the side of the web process. It never sees the stored password,
// and it cannot open a shell without the one the owner typed.
type Client struct{ Path string }

// Caller is written to the journal by the helper.
type Caller struct{ Actor, Client string }

type Status struct {
	State       string
	User, Host  string
	WaitSeconds int
	Session     *RunningNow
}

type Opened struct {
	Key        string
	Resumed    bool
	User, Host string
	StartedAt  time.Time
}

// Status asks whether a terminal can be opened. A server where it is off
// answers StateOff.
func (c Client) Status(ctx context.Context) (Status, error) {
	reply, err := c.call(ctx, request{Op: opStatus})
	if err != nil {
		if errors.Is(err, ErrOff) {
			return Status{State: StateOff}, nil
		}
		return Status{}, err
	}
	return Status{
		State: reply.State, User: reply.User, Host: reply.Host,
		WaitSeconds: reply.WaitSeconds, Session: reply.Session,
	}, nil
}

// Open checks the password and starts or takes over the shell. The key in the
// answer works for this owner session only.
func (c Client) Open(ctx context.Context, caller Caller, owner, password string, cols, rows int) (Opened, error) {
	reply, err := c.call(ctx, request{
		Op: opOpen, Password: password, Owner: owner, Cols: cols, Rows: rows, Actor: caller.Actor, Client: caller.Client,
	})
	if err != nil {
		return Opened{}, err
	}
	return Opened{
		Key: reply.Key, Resumed: reply.Resumed, User: reply.User, Host: reply.Host, StartedAt: reply.StartedAt,
	}, nil
}

// End hangs up the shell. It reports whether there was one.
func (c Client) End(ctx context.Context, caller Caller) (bool, error) {
	reply, err := c.call(ctx, request{Op: opEnd, Actor: caller.Actor, Client: caller.Client})
	return reply.Ended, err
}

// Lock makes every key useless. The shell goes on.
func (c Client) Lock(ctx context.Context, caller Caller) error {
	_, err := c.call(ctx, request{Op: opLock, Actor: caller.Actor, Client: caller.Client})
	return err
}

// ChangePassword gives the terminal a new password. The helper checks the current
// one itself. ErrOff means that there was nothing to change.
func (c Client) ChangePassword(ctx context.Context, caller Caller, current, next string) error {
	_, err := c.call(ctx, request{
		Op: opChange, Password: current, NewPassword: next, Actor: caller.Actor, Client: caller.Client,
	})
	return err
}

func (c Client) call(ctx context.Context, req request) (answer, error) {
	conn, _, reply, err := c.send(ctx, req)
	if err != nil {
		return answer{}, err
	}
	_ = conn.Close()
	return reply, nil
}

func (c Client) send(ctx context.Context, req request) (*net.UnixConn, *bufio.Reader, answer, error) {
	conn, err := roothelper.Dial(ctx, c.Path)
	if err != nil {
		return nil, nil, answer{}, err
	}
	defer context.AfterFunc(ctx, func() { _ = conn.SetDeadline(time.Unix(1, 0)) })()
	_ = conn.SetDeadline(time.Now().Add(callTimeout))
	r := bufio.NewReaderSize(conn, 32<<10)
	reply, err := exchange(conn, r, req)
	if err != nil {
		_ = conn.Close()
		return nil, nil, answer{}, err
	}
	return conn, r, reply, nil
}

func exchange(conn net.Conn, r *bufio.Reader, req request) (answer, error) {
	if err := roothelper.WriteLine(conn, req); err != nil {
		return answer{}, errors.Join(roothelper.ErrUnavailable, err)
	}
	line, err := r.ReadSlice('\n')
	if err != nil {
		return answer{}, errors.Join(roothelper.ErrUnavailable, err)
	}
	var reply answer
	if err := json.Unmarshal(line, &reply); err != nil {
		return answer{}, errors.Join(roothelper.ErrUnavailable, err)
	}
	switch reply.Refused {
	case "":
		return reply, nil
	case refusedOff:
		return answer{}, ErrOff
	case refusedPassword:
		return answer{}, PasswordError{Wait: time.Duration(reply.WaitSeconds) * time.Second}
	case refusedLocked:
		return answer{}, LockedError{Wait: time.Duration(reply.WaitSeconds) * time.Second}
	case refusedKey:
		return answer{}, ErrKey
	default:
		return answer{}, errFailed
	}
}

// Stream is one page joined to the shell.
type Stream struct {
	// Offset is the position of the first byte that comes. Replay bytes of it
	// are earlier output. Reset says that the page missed some before Offset.
	Offset, Replay    int64
	Reset             bool
	StartedAt, EndsAt time.Time

	conn    *net.UnixConn
	r       *bufio.Reader
	writing sync.Mutex
}

// Attach joins the page that has this key. After is how much of the output it
// has already.
func (c Client) Attach(ctx context.Context, caller Caller, owner, key string, cols, rows int, after int64) (*Stream, error) {
	if len(key) == 0 || len(key) > maxKeyText {
		return nil, ErrKey
	}
	conn, r, reply, err := c.send(ctx, request{
		Op: opAttach, Key: key, Owner: owner, Cols: cols, Rows: rows, After: after, Actor: caller.Actor, Client: caller.Client,
	})
	if err != nil {
		return nil, err
	}
	_ = conn.SetDeadline(time.Time{})
	return &Stream{
		Offset: reply.Offset, Replay: reply.Replay, Reset: reply.Reset,
		StartedAt: reply.StartedAt, EndsAt: reply.EndsAt, conn: conn, r: r,
	}, nil
}

// Event is what comes next: output, the new position after a gap, or the end.
type Event struct {
	Output []byte
	Skip   int64
	Closed *Closed
}

// Next waits for the next event. An error means that the connection is lost.
func (s *Stream) Next() (Event, error) {
	kind, content, err := readFrame(s.r)
	if err != nil {
		return Event{}, err
	}
	switch kind {
	case FrameOutput:
		return Event{Output: content}, nil
	case FrameSkip:
		offset, err := parseOffset(content)
		return Event{Skip: offset}, err
	case FrameClosed:
		var closed Closed
		if err := json.Unmarshal(content, &closed); err != nil {
			return Event{}, errFrame
		}
		return Event{Closed: &closed}, nil
	default:
		return Event{}, errFrame
	}
}

func (s *Stream) Input(typed []byte) error { return s.write(frameInput, typed) }

func (s *Stream) Resize(cols, rows int) error {
	if !SizeOK(cols, rows) {
		return errFrame
	}
	return s.write(frameResize, sizeContent(cols, rows))
}

// Drawn says how far the page has drawn the output.
func (s *Stream) Drawn(offset int64) error {
	return s.write(frameAck, binary.BigEndian.AppendUint64(nil, uint64(offset)))
}

// Lock ends the stream so that the page needs the password to come back.
func (s *Stream) Lock() { _ = s.write(frameLock, nil) }

func (s *Stream) Close() { _ = s.conn.Close() }

func (s *Stream) write(kind byte, content []byte) error {
	s.writing.Lock()
	defer s.writing.Unlock()
	_ = s.conn.SetWriteDeadline(time.Now().Add(pageWrite))
	return writeFrame(s.conn, kind, content)
}
