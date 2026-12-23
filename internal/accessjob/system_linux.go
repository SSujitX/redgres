package accessjob

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/SSujitX/redgres/internal/pgaccess"
	"github.com/SSujitX/redgres/internal/securefile"
)

// The scripts that bring a new certificate take the same lock.
const lockFile = "/run/redgres-access/lock"

// Host is the server that the job runs on.
type Host struct{}

func (Host) Lock(ctx context.Context) (func(), error) {
	if err := os.MkdirAll(filepath.Dir(lockFile), 0o700); err != nil {
		return nil, err
	}
	file, err := os.OpenFile(lockFile, os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return nil, err
	}
	for {
		err := syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			return func() { file.Close() }, nil
		}
		if !errors.Is(err, syscall.EWOULDBLOCK) && !errors.Is(err, syscall.EINTR) {
			file.Close()
			return nil, err
		}
		select {
		case <-ctx.Done():
			file.Close()
			return nil, ctx.Err()
		case <-time.After(200 * time.Millisecond):
		}
	}
}

func (Host) Read(path string, limit int64) ([]byte, error) {
	// Without O_NONBLOCK a pipe in place of the file would hold the job.
	file, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%s: %w", path, securefile.ErrNotRegular)
	}
	// What decides over this job must come from root.
	if path == targetsFile || path == undoFile {
		if stat, ok := info.Sys().(*syscall.Stat_t); !ok || stat.Uid != 0 || info.Mode().Perm()&0o022 != 0 {
			return nil, fmt.Errorf("%s: others than root can write it", path)
		}
	}
	body, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err == nil && int64(len(body)) > limit {
		err = fmt.Errorf("%s: larger than %d bytes", path, limit)
	}
	return body, err
}

// Write works inside the opened directory: the ones of PostgreSQL belong to
// postgres, which could put a link in the way.
func (Host) Write(path string, body []byte, like string) error {
	dir, err := securefile.OpenDir(filepath.Dir(path))
	if err != nil {
		return err
	}
	defer dir.Close()
	name := filepath.Base(path)
	from, err := dir.Lstat(name)
	if errors.Is(err, fs.ErrNotExist) {
		from, err = nil, nil
		if like != "" {
			from, err = os.Lstat(like)
		}
	}
	if err != nil {
		return err
	}
	if from != nil && !from.Mode().IsRegular() {
		return fmt.Errorf("%s: %w", path, securefile.ErrNotRegular)
	}
	// The dot keeps PostgreSQL from reading it as a file of conf.d.
	temp := "." + name + ".redgres"
	// A run that was cut short can have left one.
	if err := dir.Remove(temp); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	file, err := dir.OpenFile(temp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer dir.Remove(temp)
	_, err = file.Write(body)
	if from != nil && err == nil {
		stat, ok := from.Sys().(*syscall.Stat_t)
		if !ok {
			err = errors.New("the owner of the file is unknown")
		} else {
			// The other way round, chmod would act on a file of somebody else.
			err = errors.Join(file.Chmod(from.Mode().Perm()), file.Chown(int(stat.Uid), int(stat.Gid)))
		}
	}
	if err := errors.Join(err, file.Sync(), file.Close()); err != nil {
		return err
	}
	if err := dir.Rename(temp, name); err != nil {
		return err
	}
	return syncDir(dir)
}

func (Host) Remove(path string) error {
	dir, err := securefile.OpenDir(filepath.Dir(path))
	if err != nil {
		return err
	}
	defer dir.Close()
	if err := dir.Remove(filepath.Base(path)); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return err
	}
	return syncDir(dir)
}

func (Host) Discard(path string) (string, error) {
	kept, err := securefile.Discard(path)
	if err != nil {
		return "", err
	}
	// After a power cut the request must not be back.
	dir, err := securefile.OpenDir(filepath.Dir(path))
	if err != nil {
		return kept, err
	}
	defer dir.Close()
	return kept, syncDir(dir)
}

func syncDir(root *os.Root) error {
	dir, err := root.Open(".")
	if err != nil {
		return err
	}
	return errors.Join(dir.Sync(), dir.Close())
}

func (Host) Result() (pgaccess.Result, error) { return pgaccess.ReadResult(pgaccess.ResultFile) }

func (Host) Publish(res pgaccess.Result) error {
	return pgaccess.WriteResult(pgaccess.ResultFile, res)
}

func (Host) Run(ctx context.Context, account, program string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, program, args...)
	cmd.Dir = "/"
	cmd.Env = []string{"PATH=/usr/sbin:/usr/bin:/sbin:/bin", "LC_ALL=C.UTF-8", "HOME=/nonexistent"}
	// Its own session: a signal in the terminal reaches only the job, and a program of
	// another account cannot type into the terminal of root.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if account != "" {
		uid, gid, err := lookup(account)
		if err != nil {
			return "", err
		}
		cmd.SysProcAttr.Credential = &syscall.Credential{Uid: uid, Gid: gid}
	}
	cmd.WaitDelay = 5 * time.Second
	var out, said bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &said
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			err = ctx.Err()
		}
		// None of these programs is given a secret, so what they say may be logged.
		text := strings.TrimSpace(said.String())
		return "", fmt.Errorf("%s: %w: %.500s", filepath.Base(program), err, text)
	}
	return out.String(), nil
}

func lookup(account string) (uid, gid uint32, err error) {
	entry, err := user.Lookup(account)
	if err != nil {
		return 0, 0, err
	}
	u, err1 := strconv.ParseUint(entry.Uid, 10, 32)
	g, err2 := strconv.ParseUint(entry.Gid, 10, 32)
	return uint32(u), uint32(g), errors.Join(err1, err2)
}

func (Host) Listening(account string, port int) ([]netip.Addr, error) {
	var uid uint32
	if account != "" {
		var err error
		if uid, _, err = lookup(account); err != nil {
			return nil, err
		}
	}
	all, err := sockets()
	if err != nil {
		return nil, err
	}
	var found []netip.Addr
	for _, one := range all {
		if one.state == tcpListen && (account == "" || one.uid == uid) && int(one.local.Port()) == port {
			found = append(found, one.local.Addr())
		}
	}
	return found, nil
}

func (Host) Connected(port int) ([]netip.AddrPort, error) {
	all, err := sockets()
	if err != nil {
		return nil, err
	}
	var found []netip.AddrPort
	for _, one := range all {
		if (one.state == tcpEstablished || one.state == tcpCloseWait) && int(one.local.Port()) == port {
			found = append(found, one.remote)
		}
	}
	return found, nil
}

// States of a socket as the kernel writes them. In CLOSE_WAIT the other side sends
// no more, but what it sent is still answered.
const (
	tcpEstablished = "01"
	tcpCloseWait   = "08"
	tcpListen      = "0A"
)

type socket struct {
	local, remote netip.AddrPort
	state         string
	uid           uint32
}

func sockets() ([]socket, error) { return socketsIn("/proc/self/net") }

// socketsIn fails when it cannot see everything. No sockets would mean that the
// server is closed.
func socketsIn(dir string) ([]socket, error) {
	var found []socket
	for _, name := range []string{"tcp", "tcp6"} {
		body, err := os.ReadFile(filepath.Join(dir, name))
		if name == "tcp6" && errors.Is(err, fs.ErrNotExist) {
			continue // a server without IPv6
		}
		if err != nil {
			return nil, err
		}
		if !strings.HasPrefix(strings.TrimSpace(string(body)), "sl ") {
			return nil, fmt.Errorf("%s/%s is not the table of the kernel", dir, name)
		}
		found = append(found, readSockets(string(body))...)
	}
	return found, nil
}

// readSockets reads a table such as
//
//	sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid ...
//	0: 0100007F:1538 00000000:0000 0A 00000000:00000000 00:00000000 00000000   112 ...
func readSockets(table string) []socket {
	var found []socket
	for line := range strings.Lines(table) {
		f := strings.Fields(line)
		if len(f) < 8 {
			continue
		}
		local, ok1 := readAddress(f[1])
		remote, ok2 := readAddress(f[2])
		uid, err := strconv.ParseUint(f[7], 10, 32)
		if ok1 && ok2 && err == nil {
			found = append(found, socket{local: local, remote: remote, state: f[3], uid: uint32(uid)})
		}
	}
	return found
}

func readAddress(text string) (netip.AddrPort, bool) {
	host, port, _ := strings.Cut(text, ":")
	n, err := strconv.ParseUint(port, 16, 16)
	raw, err2 := hex.DecodeString(host)
	if err != nil || err2 != nil {
		return netip.AddrPort{}, false
	}
	// The kernel writes each group of four bytes as one number.
	for word := range slices.Chunk(raw, 4) {
		slices.Reverse(word)
	}
	addr, ok := netip.AddrFromSlice(raw)
	return netip.AddrPortFrom(addr.Unmap(), uint16(n)), ok
}

func (Host) Addresses() ([]netip.Addr, error) {
	all, err := net.InterfaceAddrs()
	if err != nil {
		return nil, err
	}
	var own []netip.Addr
	for _, one := range all {
		prefix, err := netip.ParsePrefix(one.String())
		if err != nil {
			continue
		}
		if addr := prefix.Addr().Unmap(); addr.IsGlobalUnicast() {
			own = append(own, addr)
		}
	}
	slices.SortFunc(own, netip.Addr.Compare)
	return slices.Compact(own), nil
}
