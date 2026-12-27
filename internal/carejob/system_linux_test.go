package carejob

import (
	"bytes"
	"context"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/SSujitX/redgres/internal/servercare"
)

func TestReadRequestOnHostileFiles(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "request")
	write := func(name, body string) error { return os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600) }
	for name, c := range map[string]struct {
		put func() error
		ok  bool
	}{
		"file":      {func() error { return write("request", "{}") }, true},
		"full size": {func() error { return write("request", strings.Repeat("x", servercare.MaxRequest)) }, true},
		"large":     {func() error { return write("request", strings.Repeat("x", servercare.MaxRequest+1)) }, false},
		"huge":      {func() error { return errors.Join(write("request", ""), os.Truncate(path, 1<<40)) }, false},
		"pipe":      {func() error { return syscall.Mkfifo(path, 0o600) }, false},
		"directory": {func() error { return os.Mkdir(path, 0o700) }, false},
		"link":      {func() error { return errors.Join(write("other", "{}"), os.Symlink(filepath.Join(dir, "other"), path)) }, false},
		"hard link": {func() error { return errors.Join(write("other", "{}"), os.Link(filepath.Join(dir, "other"), path)) }, false},
		"device":    {func() error { return os.Symlink("/dev/zero", path) }, false},
	} {
		if err := errors.Join(os.RemoveAll(path), os.RemoveAll(filepath.Join(dir, "other")), c.put()); err != nil {
			t.Fatal(name, err)
		}
		done := make(chan error, 1)
		go func() { _, err := readRequest(path, os.Geteuid()); done <- err }()
		select {
		case err := <-done:
			if (err == nil) != c.ok {
				t.Errorf("%s: %v", name, err)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("%s holds the job", name)
		}
	}
	_ = os.RemoveAll(path)
	if _, err := readRequest(path, os.Geteuid()); !errors.Is(err, fs.ErrNotExist) {
		t.Error(err)
	}

	if os.Geteuid() != 0 {
		t.Skip("the rest needs root")
	}
	if err := errors.Join(write("request", "{}"), os.Chown(path, 4711, 4711)); err != nil {
		t.Fatal(err)
	}
	if _, err := readRequest(path, 0); err == nil {
		t.Error("a file of a third account was read")
	}
	// The installer gives the directory to root, and the file stays the console's.
	for _, owner := range []int{0, 4711} {
		if err := os.Chown(dir, owner, 4711); err != nil {
			t.Fatal(err)
		}
		if _, err := readRequest(path, 4711); err != nil {
			t.Errorf("the console's own file in a directory of %d: %v", owner, err)
		}
	}
}

func TestReadRefusesWhatOthersCanWrite(t *testing.T) {
	path := filepath.Join(t.TempDir(), "file")
	for mode, ok := range map[fs.FileMode]bool{0o600: true, 0o644: true, 0o664: false, 0o646: false} {
		if err := errors.Join(os.WriteFile(path, []byte("x"), 0o600), os.Chmod(path, mode)); err != nil {
			t.Fatal(err)
		}
		if _, err := (Host{}).Read(path); (err == nil) != ok {
			t.Errorf("%o: %v", mode, err)
		}
	}
	if err := os.Symlink(path, path+"-link"); err != nil {
		t.Fatal(err)
	}
	if _, err := (Host{}).Read(path + "-link"); err == nil {
		t.Error("a link was followed")
	}
}

func TestWriteReplaces(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "new")
	path := filepath.Join(dir, "state.json")
	for _, body := range []string{"one", "two"} {
		// One that a killed run left behind.
		_ = os.WriteFile(filepath.Join(dir, ".state.json.new"), []byte("junk"), 0o600)
		if err := (Host{}).Write(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		got, err := os.ReadFile(path)
		info, _ := os.Stat(path)
		if err != nil || string(got) != body || info.Mode().Perm() != 0o644 {
			t.Errorf("%q %v %v", got, info.Mode(), err)
		}
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 1 {
		t.Errorf("%v", entries)
	}
}

func TestFilesAndDelete(t *testing.T) {
	dir := t.TempDir()
	name := filepath.Join(dir, "a.crash")
	if err := errors.Join(os.WriteFile(name, []byte("123"), 0o600), os.Mkdir(filepath.Join(dir, "sub.crash"), 0o700),
		os.Symlink("/etc/passwd", filepath.Join(dir, "link.crash")), syscall.Mkfifo(filepath.Join(dir, "pipe.crash"), 0o600)); err != nil {
		t.Fatal(err)
	}
	files, err := Host{}.Files(dir)
	if err != nil || len(files) != 1 || files[0].Name != "a.crash" || files[0].Bytes != 3 {
		t.Fatalf("%v %v", files, err)
	}
	if err := errors.Join(os.Remove(name), os.WriteFile(name, []byte("1234"), 0o600)); err != nil {
		t.Fatal(err)
	}
	if err := (Host{}).Delete(dir, files[0]); err == nil {
		t.Error("another file was removed")
	}
	files, _ = Host{}.Files(dir)
	if err := (Host{}).Delete(dir, files[0]); err != nil {
		t.Error(err)
	}
	if err := (Host{}).Delete(dir, File{Name: "../" + filepath.Base(dir)}); err == nil {
		t.Error("left the directory")
	}
	if _, err := (Host{}).Files(filepath.Join(dir, "none")); !errors.Is(err, fs.ErrNotExist) {
		t.Error(err)
	}
	if names, err := (Host{}).Folders(dir); err != nil || len(names) != 1 || names[0] != "sub.crash" {
		t.Errorf("%q %v", names, err)
	}
	// dnf keeps what it downloads one directory deeper.
	if err := os.WriteFile(filepath.Join(dir, "sub.crash", "a.rpm"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	files, err = Host{}.Files(filepath.Join(dir, "sub.crash"))
	if err != nil || len(files) != 1 {
		t.Fatalf("%v %v", files, err)
	}
	files[0].Name = "sub.crash/" + files[0].Name
	if err := (Host{}).Delete(dir, files[0]); err != nil {
		t.Error(err)
	}
	if err := errors.Join(os.Mkdir(filepath.Join(dir, "other"), 0o700), os.Symlink("/etc", filepath.Join(dir, "other", "packages"))); err != nil {
		t.Fatal(err)
	}
	if err := (Host{}).Delete(dir, File{Name: "other/packages/passwd"}); err == nil {
		t.Error("left the directory through a link")
	}
}

func TestExitCodesOfDnf(t *testing.T) {
	for code, want := range map[string]string{"75": servercare.FailedBusy, "69": servercare.FailedOffline, "65": servercare.FailedChanged, "28": servercare.FailedNoSpace, "1": servercare.FailedPackages} {
		if err := whyDnf((Host{}).Run(t.Context(), io.Discard, dnfEnv, "/bin/sh", "-c", "exit "+code)); reasonOf(err) != want {
			t.Errorf("%s: %v", code, err)
		}
	}
}

// The lock must be the kind that dpkg takes, so another process has to see it.
func TestTryLockAgainstAnotherProcess(t *testing.T) {
	if path := os.Getenv("CAREJOB_LOCK"); path != "" {
		unlock, err := Host{}.TryLock(path)
		switch {
		case err != nil:
			t.Fatal(err)
		case unlock == nil:
			os.Exit(7)
		}
		return
	}
	path := filepath.Join(t.TempDir(), "lock")
	taken := func() bool {
		cmd := exec.Command(os.Args[0], "-test.run=^TestTryLockAgainstAnotherProcess$")
		cmd.Env = append(os.Environ(), "CAREJOB_LOCK="+path)
		err := cmd.Run()
		var exit *exec.ExitError
		if errors.As(err, &exit) && exit.ExitCode() == 7 {
			return true
		}
		if err != nil {
			t.Fatal(err)
		}
		return false
	}
	unlock, err := Host{}.TryLock(path)
	if err != nil || unlock == nil {
		t.Fatal(err)
	}
	if !taken() {
		t.Error("the other process got the lock as well")
	}
	unlock()
	if taken() {
		t.Error("the lock is still there")
	}
}

func TestRunStopsTheWholeGroup(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
	defer cancel()
	var out bytes.Buffer
	start := time.Now()
	err := Host{}.Run(ctx, &out, []string{"PATH=/usr/bin:/bin"}, "/bin/sh", "-c", "sleep 60 & echo $!; wait")
	if !errors.Is(err, context.DeadlineExceeded) || time.Since(start) > 10*time.Second {
		t.Errorf("%v after %s", err, time.Since(start))
	}
	pid := strings.TrimSpace(out.String())
	for range 50 {
		// A zombie is gone too: nobody collects it in a container.
		if stat, err := os.ReadFile("/proc/" + pid + "/stat"); err != nil || strings.Contains(string(stat), ") Z ") {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Error("a child is still there")
}

func TestRunGivesNothingAway(t *testing.T) {
	t.Setenv("REDGRES_SECRET", "hunter2")
	var out bytes.Buffer
	if err := (Host{}).Run(t.Context(), &out, []string{"A=b"}, "/usr/bin/env"); err != nil || strings.TrimSpace(out.String()) != "A=b" {
		t.Errorf("%q %v", out.String(), err)
	}
	if err := (Host{}).Run(t.Context(), &out, nil, "/bin/false"); err == nil {
		t.Error("a failure was lost")
	}
}

// Only in a container: the databases of a real server would be slow afterwards.
func TestDropFileCache(t *testing.T) {
	_, err1 := os.Stat("/.dockerenv")
	_, err2 := os.Stat("/run/.containerenv")
	if err1 != nil && err2 != nil {
		t.Skip("not in a container")
	}
	host := Host{}
	if _, err := os.Stat(dropCaches); err != nil {
		t.Skip("this kernel cannot do it")
	}
	if host.FileCache() < 0 {
		if err := host.DropFileCache(); err == nil {
			t.Error("the kernel took what the job calls impossible")
		}
		return
	}
	name := filepath.Join(t.TempDir(), "file")
	body := bytes.Repeat([]byte("redgres\n"), 4<<20)
	file, err := os.Create(name)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	if _, err := file.Write(body); err != nil {
		t.Fatal(err)
	}
	if err := file.Sync(); err != nil {
		t.Fatal(err)
	}
	before := host.FileCache()
	if err := host.DropFileCache(); err != nil {
		t.Fatal(err)
	}
	if after := host.FileCache(); after >= before {
		t.Errorf("%d before, %d after", before, after)
	}
	if got, err := os.ReadFile(name); err != nil || !bytes.Equal(got, body) {
		t.Errorf("the file is another one now: %v", err)
	}
}

func TestStartOf(t *testing.T) {
	stat := "1 (a) b (sd) S 0 1 1 0 -1 4194560 1 2 3 4 5 6 7 8 20 0 1 0 12345 999 1"
	ticks, up, err := startOf(stat, "500.25 100.0\n")
	if err != nil || ticks != 12345 || up != 500250*time.Millisecond {
		t.Error(ticks, up, err)
	}
	for _, bad := range []string{"", "1 (x)", "1 (x) S 1 2"} {
		if _, _, err := startOf(bad, "1 1"); err == nil {
			t.Errorf("%q went through", bad)
		}
	}
	boot, err := Host{}.Boot()
	if err != nil || boot.ID == "" || time.Since(boot.Since) < 0 || !strings.HasPrefix(boot.Mark, boot.ID+"/") {
		t.Errorf("%+v %v", boot, err)
	}
}

func TestRunsDeleted(t *testing.T) {
	for line, want := range map[string]bool{
		"7f1c-7f1d r-xp 00028000 08:01 1234   /usr/lib/x86_64-linux-gnu/libc.so.6 (deleted)": true,
		"7f1c-7f1d r-xp 00028000 08:01 1234   /opt/redgres/releases/1/redgres (deleted)":     true,
		"7f1c-7f1d r-xp 00028000 08:01 1234   /usr/lib/x86_64-linux-gnu/libc.so.6":           false,
		"7f1c-7f1d r--p 00028000 08:01 1234   /usr/lib/x86_64-linux-gnu/libc.so.6 (deleted)": false,
		"7f1c-7f1d rw-s 00000000 00:01 5      /dev/zero (deleted)":                           false,
		"7f1c-7f1d r-xp 00000000 00:01 5      /memfd:jit (deleted)":                          false,
		"": false,
	} {
		if runsDeleted([]byte(line+"\n")) != want {
			t.Errorf("%q: %v", line, !want)
		}
	}
}

func TestWhereAPageLeadsTo(t *testing.T) {
	answer := func(status int, to string) *httptest.Server {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/latest" {
				t.Errorf("it went to %s", r.URL.Path)
			}
			if to != "" {
				w.Header().Set("Location", to)
			}
			w.WriteHeader(status)
		}))
		t.Cleanup(server.Close)
		return server
	}
	server := answer(http.StatusFound, "/tag/v1.5.0")
	if to, err := (Host{}).LeadsTo(t.Context(), server.URL+"/latest"); err != nil || to != server.URL+"/tag/v1.5.0" {
		t.Errorf("%q %v", to, err)
	}
	for _, server := range []*httptest.Server{answer(http.StatusOK, ""), answer(http.StatusOK, "/tag/v1.5.0"), answer(http.StatusFound, ""), answer(http.StatusForbidden, "")} {
		if to, err := (Host{}).LeadsTo(t.Context(), server.URL+"/latest"); err == nil {
			t.Errorf("%q", to)
		}
	}
}
