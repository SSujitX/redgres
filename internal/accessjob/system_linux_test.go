package accessjob

import (
	"context"
	"errors"
	"io/fs"
	"net"
	"net/netip"
	"os"
	"os/user"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestReadTakesOnlyASmallRegularFile(t *testing.T) {
	dir := t.TempDir()
	real := filepath.Join(dir, "request")
	if err := os.WriteFile(real, []byte("12345"), 0o600); err != nil {
		t.Fatal(err)
	}
	if body, err := (Host{}).Read(real, 5); err != nil || string(body) != "12345" {
		t.Fatalf("got %q, %v", body, err)
	}
	if body, err := (Host{}).Read(real, 4); err == nil {
		t.Errorf("a larger file gave %q", body)
	}
	link := filepath.Join(dir, "link")
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	pipe := filepath.Join(dir, "pipe")
	if err := syscall.Mkfifo(pipe, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{link, pipe, dir} {
		if body, err := (Host{}).Read(path, 100); err == nil {
			t.Errorf("%s gave %q", path, body)
		}
	}
	if _, err := (Host{}).Read(filepath.Join(dir, "none"), 100); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("a missing file gave %v", err)
	}
}

func TestWriteKeepsOwnerAndMode(t *testing.T) {
	dir := t.TempDir()
	hba := filepath.Join(dir, "pg_hba.conf")
	if err := os.WriteFile(hba, []byte("old"), 0o640); err != nil {
		t.Fatal(err)
	}
	owner := uint32(os.Getuid())
	if owner == 0 {
		owner = 12345
		if err := os.Chown(hba, 12345, 54321); err != nil {
			t.Fatal(err)
		}
	}
	// Left by a run that was cut short.
	if err := os.WriteFile(filepath.Join(dir, ".pg_hba.conf.redgres"), []byte("half"), 0o600); err != nil {
		t.Fatal(err)
	}
	like, alone := filepath.Join(dir, "like"), filepath.Join(dir, "alone")
	if err := errors.Join(Host{}.Write(hba, []byte("new"), ""), Host{}.Write(like, []byte("new"), hba), Host{}.Write(alone, []byte("new"), "")); err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]struct {
		owner uint32
		mode  fs.FileMode
	}{hba: {owner, 0o640}, like: {owner, 0o640}, alone: {uint32(os.Getuid()), 0o600}} {
		info, err := os.Lstat(path)
		if err != nil {
			t.Fatal(err)
		}
		if got := info.Sys().(*syscall.Stat_t).Uid; got != want.owner || info.Mode() != want.mode {
			t.Errorf("%s: owner %d, mode %v", path, got, info.Mode())
		}
		if body, _ := os.ReadFile(path); string(body) != "new" {
			t.Errorf("%s holds %q", path, body)
		}
	}
	if left, _ := filepath.Glob(filepath.Join(dir, ".*")); left != nil {
		t.Errorf("left behind: %v", left)
	}
}

// The directories of PostgreSQL belong to the account postgres.
func TestWriteFollowsNoLink(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "target")
	if err := os.WriteFile(target, []byte("safe"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "real"), 0o700); err != nil {
		t.Fatal(err)
	}
	link, linkedDir := filepath.Join(dir, "link"), filepath.Join(dir, "linked")
	if err := errors.Join(os.Symlink(target, link), os.Symlink("real", linkedDir)); err != nil {
		t.Fatal(err)
	}
	if err := (Host{}).Write(link, []byte("new"), ""); err == nil {
		t.Error("wrote through a link")
	}
	if err := (Host{}).Write(filepath.Join(linkedDir, "file"), []byte("new"), ""); err == nil {
		t.Error("wrote into a linked directory")
	}
	if body, _ := os.ReadFile(target); string(body) != "safe" {
		t.Errorf("the target holds %q", body)
	}
}

// Whatever somebody puts in place of a file goes, and what a link names stays.
func TestRemove(t *testing.T) {
	dir := t.TempDir()
	path, kept := filepath.Join(dir, "file"), filepath.Join(dir, "kept")
	if err := os.WriteFile(kept, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for name, put := range map[string]func() error{
		"file":      func() error { return os.WriteFile(path, nil, 0o600) },
		"loop":      func() error { return os.Symlink("file", path) },
		"link":      func() error { return os.Symlink(kept, path) },
		"pipe":      func() error { return syscall.Mkfifo(path, 0o600) },
		"directory": func() error { return os.Mkdir(path, 0o700) },
	} {
		if err := put(); err != nil {
			t.Fatal(err)
		}
		for range 2 {
			if err := (Host{}).Remove(path); err != nil {
				t.Errorf("%s: %v", name, err)
			}
		}
		if _, err := os.Lstat(path); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("%s: got %v", name, err)
		}
	}
	if _, err := os.Lstat(kept); err != nil {
		t.Error(err)
	}
}

func TestDiscardedRequest(t *testing.T) {
	path := filepath.Join(t.TempDir(), "x.request")
	if err := os.MkdirAll(filepath.Join(path, "x"), 0o700); err != nil {
		t.Fatal(err)
	}
	kept, err := Host{}.Discard(path)
	if _, gone := os.Lstat(path); err != nil || !errors.Is(gone, fs.ErrNotExist) {
		t.Errorf("full directory: %v, %v", err, gone)
	}
	if _, err := os.Lstat(filepath.Join(kept, "x")); err != nil {
		t.Error(err)
	}
	if err := os.Symlink(path, path); err != nil {
		t.Fatal(err)
	}
	if kept, err := (Host{}).Discard(path); kept != "" || err != nil {
		t.Errorf("link to itself: %q, %v", kept, err)
	}
	if _, err := (Host{}).Discard(path); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("nothing there: %v", err)
	}
}

// A program of postgres in the session of root could type into the terminal of root.
func TestRunHasItsOwnSession(t *testing.T) {
	out, err := Host{}.Run(context.Background(), "", "/bin/sh", "-c", "ps -o sid= -p $$; echo $$")
	if f := strings.Fields(out); err != nil || len(f) != 2 || f[0] != f[1] {
		t.Errorf("session and process %q, %v", f, err)
	}
}

func TestRunReportsWhatAProgramSaid(t *testing.T) {
	out, err := Host{}.Run(context.Background(), "", "/bin/sh", "-c", "echo $HOME; exit 0")
	if err != nil || out != "/nonexistent\n" {
		t.Errorf("got %q, %v", out, err)
	}
	if _, err := (Host{}).Run(context.Background(), "", "/bin/sh", "-c", "echo why >&2; exit 3"); err == nil || !strings.Contains(err.Error(), "why") {
		t.Errorf("got %v", err)
	}
	if _, err := (Host{}).Run(context.Background(), "", "/no/such/program"); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("got %v", err)
	}
	ctx, stop := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer stop()
	if _, err := (Host{}).Run(ctx, "", "/bin/sleep", "20"); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("got %v", err)
	}
}

func TestReadSockets(t *testing.T) {
	const table = `  sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode
   0: 0100007F:1538 00000000:0000 0A 00000000:00000000 00:00000000 00000000   112        0 24601 1 0000000000000000 100 0 0 10 0
   1: 096433C6:1538 077100CB:C350 01 00000000:00000000 00:00000000 00000000     0        0 24603 1 0000000000000000 100 0 0 10 0
   2: 00000000000000000000000001000000:1920 00000000000000000000000000000000:0000 0A 00000000:00000000 00:00000000 00000000   112        0 24605 1 0000000000000000 100 0 0 10 0
   3: B80D0120000000000000000009000000:1538 0000000000000000FFFF0000077100CB:C351 08 00000000:00000000 00:00000000 00000000   112        0 24606 1 0000000000000000 100 0 0 10 0
   4: damaged:1538 00000000:0000 0A 00000000:00000000 00:00000000 00000000   112        0 24601 1
   5: 0100007F:1538
`
	at := netip.MustParseAddrPort
	want := []socket{
		{at("127.0.0.1:5432"), at("0.0.0.0:0"), tcpListen, 112},
		{at("198.51.100.9:5432"), at("203.0.113.7:50000"), tcpEstablished, 0},
		{at("[::1]:6432"), at("[::]:0"), tcpListen, 112},
		{at("[2001:db8::9]:5432"), at("203.0.113.7:50001"), tcpCloseWait, 112},
	}
	if got := readSockets(table); !slices.Equal(got, want) {
		t.Errorf("got %v\nwant %v", got, want)
	}
}

func TestSocketsThatCannotBeSeen(t *testing.T) {
	const table = "  sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid\n   0: 0100007F:1538 00000000:0000 0A 0:0 00:0 0 112\n"
	for name, tc := range map[string]struct {
		files map[string]string
		found int // or -1 for an error
	}{
		"both":                {map[string]string{"tcp": table, "tcp6": table}, 2},
		"without IPv6":        {map[string]string{"tcp": table}, 1},
		"nothing":             {nil, -1},
		"only IPv6":           {map[string]string{"tcp6": table}, -1},
		"an empty file above": {map[string]string{"tcp": "", "tcp6": table}, -1},
		"the same for IPv6":   {map[string]string{"tcp": table, "tcp6": ""}, -1},
	} {
		dir := t.TempDir()
		for file, body := range tc.files {
			if err := os.WriteFile(filepath.Join(dir, file), []byte(body), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		if found, err := socketsIn(dir); (err != nil) != (tc.found < 0) || err == nil && len(found) != tc.found {
			t.Errorf("%s: %v, %v", name, found, err)
		}
	}
	// A directory hides the table, too, and root can read everything else.
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "tcp"), 0o700); err != nil {
		t.Fatal(err)
	}
	if found, err := socketsIn(dir); err == nil {
		t.Errorf("a directory: %v", found)
	}
}

func TestSocketsOfThisComputer(t *testing.T) {
	server, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	client, err := net.Dial("tcp4", server.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	account, err := user.Current()
	if err != nil {
		t.Fatal(err)
	}
	port := server.Addr().(*net.TCPAddr).Port
	at, err := Host{}.Listening(account.Username, port)
	if want := []netip.Addr{netip.MustParseAddr("127.0.0.1")}; err != nil || !slices.Equal(at, want) {
		t.Errorf("listening on %v, %v", at, err)
	}
	if all, err := (Host{}).Listening("", port); err != nil || !slices.Equal(all, at) {
		t.Errorf("all programs listen on %v, %v", all, err)
	}
	if none, err := (Host{}).Listening("daemon", port); err != nil || none != nil {
		t.Errorf("another account listens on %v, %v", none, err)
	}
	connected, err := Host{}.Connected(port)
	if want := []netip.AddrPort{client.LocalAddr().(*net.TCPAddr).AddrPort()}; err != nil || !slices.Equal(connected, want) {
		t.Errorf("connected %v, %v, want %v", connected, err, want)
	}
}
