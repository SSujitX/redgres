package backupops

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"os"
	"strings"
	"sync"
	"time"
)

const (
	doorTimeout = 10 * time.Second
	// maxDoor is far more than pg_restore opens. What runs in the sandbox is foreign
	// and could otherwise use up the files of the job.
	maxDoor = 16
)

// door is the only way out of the sandbox: a socket file that lets one login into one
// database. Everybody may sign in to the database postgres, and a dump could leave
// things there.
type door struct {
	listener       net.Listener
	to             string
	user, database string

	mu   sync.Mutex
	open map[net.Conn]bool // nil when the door is closed
	all  sync.WaitGroup
}

func openDoor(path, to, user, database string) (*door, error) {
	listener, err := net.Listen("unix", path)
	if err != nil {
		return nil, err
	}
	// The account of the sandbox has to write to it. Nobody else gets into its folder.
	if err := os.Chmod(path, 0o666); err != nil {
		_ = listener.Close()
		return nil, err
	}
	d := &door{listener: listener, to: to, user: user, database: database, open: map[net.Conn]bool{}}
	d.all.Go(func() {
		for {
			in, err := listener.Accept()
			if errors.Is(err, net.ErrClosed) {
				return
			}
			if err != nil {
				time.Sleep(100 * time.Millisecond) // too many open files, perhaps
				continue
			}
			if d.hold(in) {
				d.all.Go(func() { d.pass(in) })
			}
		}
	})
	return d, nil
}

// close ends all connections and returns when nothing passes any more.
func (d *door) close() {
	_ = d.listener.Close()
	d.mu.Lock()
	for conn := range d.open {
		_ = conn.Close()
	}
	d.open = nil
	d.mu.Unlock()
	d.all.Wait()
}

// hold remembers a connection, or closes it when there is no room for it.
func (d *door) hold(conn net.Conn) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.open == nil || len(d.open) >= maxDoor {
		_ = conn.Close()
		return false
	}
	d.open[conn] = true
	return true
}

func (d *door) drop(conn net.Conn) {
	d.mu.Lock()
	defer d.mu.Unlock()
	delete(d.open, conn)
	_ = conn.Close()
}

func (d *door) pass(in net.Conn) {
	defer d.drop(in)
	_ = in.SetReadDeadline(time.Now().Add(doorTimeout))
	first, err := d.startup(in)
	if err != nil {
		return
	}
	_ = in.SetReadDeadline(time.Time{})
	ctx, cancel := context.WithTimeout(context.Background(), doorTimeout)
	defer cancel()
	out, err := dialPostgres(ctx, "tcp", d.to)
	if err != nil || !d.hold(out) {
		return
	}
	defer d.drop(out)
	if _, err := out.Write(first); err != nil {
		return
	}
	var both sync.WaitGroup
	both.Go(func() { copyHalf(out, in) })
	both.Go(func() { copyHalf(in, out) })
	both.Wait()
}

func copyHalf(to, from net.Conn) {
	_, _ = io.Copy(to, from)
	if half, ok := to.(interface{ CloseWrite() error }); ok {
		_ = half.CloseWrite()
	}
}

var errNotLetIn = errors.New("not the login of this restore")

// startup reads the first message of a connection and returns it when it asks for
// this login and this database. It also refuses a request to cancel, a replication
// and TLS, which nobody asks for over a socket file.
func (d *door) startup(in io.Reader) ([]byte, error) {
	message := make([]byte, 8)
	if _, err := io.ReadFull(in, message); err != nil {
		return nil, err
	}
	size, version := binary.BigEndian.Uint32(message), binary.BigEndian.Uint32(message[4:])
	if size < 9 || size > 10000 || version>>16 != 3 {
		return nil, errNotLetIn
	}
	message = append(message, make([]byte, size-8)...)
	if _, err := io.ReadFull(in, message[8:]); err != nil {
		return nil, err
	}
	parts := strings.Split(string(message[8:]), "\x00")
	found := map[string]string{}
	for i := 0; i+1 < len(parts) && parts[i] != ""; i += 2 {
		if _, twice := found[parts[i]]; twice {
			return nil, errNotLetIn
		}
		found[parts[i]] = parts[i+1]
	}
	if found["user"] != d.user || found["database"] != d.database || found["replication"] != "" {
		return nil, errNotLetIn
	}
	return message, nil
}
