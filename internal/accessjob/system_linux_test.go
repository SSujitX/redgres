package accessjob

import (
	"context"
	"errors"
	"io/fs"
	"net/netip"
	"os"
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

func TestRemove(t *testing.T) {
	path := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := (Host{}).Remove(path); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := os.Lstat(path); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("got %v", err)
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

func TestListeners(t *testing.T) {
	const v4 = `  sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode
   0: 0100007F:1538 00000000:0000 0A 00000000:00000000 00:00000000 00000000   112        0 24601 1 0000000000000000 100 0 0 10 0
   1: 00000000:1538 00000000:0000 0A 00000000:00000000 00:00000000 00000000     0        0 24602 1 0000000000000000 100 0 0 10 0
   2: 0964C6C6:1538 00000000:0000 01 00000000:00000000 00:00000000 00000000   112        0 24603 1 0000000000000000 100 0 0 10 0
   3: 00000000:1920 00000000:0000 0A 00000000:00000000 00:00000000 00000000   112        0 24604 1 0000000000000000 100 0 0 10 0
`
	const v6 = `  sl  local_address                         remote_address                        st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode
   0: 00000000000000000000000001000000:1538 00000000000000000000000000000000:0000 0A 00000000:00000000 00:00000000 00000000   112        0 24605 1 0000000000000000 100 0 0 10 0
   1: B80D0120000000000000000009000000:1538 00000000000000000000000000000000:0000 0A 00000000:00000000 00:00000000 00000000   112        0 24606 1 0000000000000000 100 0 0 10 0
`
	addr := netip.MustParseAddr
	for _, tc := range []struct {
		table string
		port  int
		want  []netip.Addr
	}{
		{v4, 5432, []netip.Addr{addr("127.0.0.1")}},
		{v4, 6432, []netip.Addr{addr("0.0.0.0")}},
		{v6, 5432, []netip.Addr{addr("::1"), addr("2001:db8::9")}},
		{v4, 22, nil},
	} {
		if got := listeners(tc.table, 112, tc.port); !slices.Equal(got, tc.want) {
			t.Errorf("port %d: got %v, want %v", tc.port, got, tc.want)
		}
	}
}
