package carejob

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/SSujitX/redgres/internal/hoststats"
	"github.com/SSujitX/redgres/internal/hostsystem"
	"github.com/SSujitX/redgres/internal/securefile"
	"github.com/SSujitX/redgres/internal/servercare"
)

const (
	lockFile    = "/run/redgres-care/lock"
	maxRequest  = 4 << 10
	maxDocument = 8 << 20 // thirty releases, each with as many commits as GitHub takes in one text
	maxFile     = 32 << 20
	// maxListed bounds a directory that every account can fill.
	maxListed = 10000
	// clockTicks is how /proc counts on every architecture that Redgres is built for.
	clockTicks = 100
)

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

// Boot goes by the first process. The kernel of a container started long before
// the container did.
func (Host) Boot() (Boot, error) {
	id, err1 := os.ReadFile("/proc/sys/kernel/random/boot_id")
	stat, err2 := os.ReadFile("/proc/1/stat")
	uptime, err3 := os.ReadFile("/proc/uptime")
	if err := errors.Join(err1, err2, err3); err != nil {
		return Boot{}, err
	}
	ticks, up, err := startOf(string(stat), string(uptime))
	if err != nil {
		return Boot{}, err
	}
	name := strings.TrimSpace(string(id))
	return Boot{
		ID:    name,
		Since: time.Now().Add(time.Duration(ticks)*time.Second/clockTicks - up),
		Mark:  name + "/" + strconv.FormatInt(ticks, 10),
	}, nil
}

func startOf(stat, uptime string) (ticks int64, up time.Duration, err error) {
	// The name of the program stands in brackets and may hold anything.
	fields := strings.Fields(stat[strings.LastIndexByte(stat, ')')+1:])
	seconds, _, _ := strings.Cut(uptime, " ")
	if len(fields) < 20 {
		return 0, 0, errors.New("/proc/1/stat is not what it was")
	}
	ticks, err1 := strconv.ParseInt(fields[19], 10, 64)
	up, err2 := time.ParseDuration(strings.TrimSpace(seconds) + "s")
	return ticks, up, errors.Join(err1, err2)
}

func (Host) Request() ([]byte, error) {
	console := 0 // without its account only root can ask
	if account, err := user.Lookup("redgres"); err == nil {
		if uid, err := strconv.Atoi(account.Uid); err == nil {
			console = uid
		}
	}
	return readRequest(servercare.RequestFile, console)
}

// readRequest reads a file in a directory where another account can put anything.
// The directory itself may belong to root, so it does not tell which account that
// is.
func readRequest(path string, console int) ([]byte, error) {
	// A link could point at any file of root. A pipe would hold the job.
	file, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return nil, err
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	switch {
	case !info.Mode().IsRegular():
		return nil, errors.New("the request is not a regular file")
	case !ok || int(stat.Uid) != console && stat.Uid != 0:
		return nil, errors.New("the request belongs to another account")
	case stat.Nlink != 1:
		return nil, errors.New("the request has another name too")
	case info.Size() > maxRequest:
		return nil, errors.New("the request is too large")
	}
	return readAll(file, maxRequest)
}

func readAll(from io.Reader, limit int64) ([]byte, error) {
	body, err := io.ReadAll(io.LimitReader(from, limit+1))
	if err == nil && int64(len(body)) > limit {
		err = fmt.Errorf("larger than %d bytes", limit)
	}
	return body, err
}

func (Host) DropRequest() (string, error) { return securefile.Discard(servercare.RequestFile) }

func (Host) Read(path string) ([]byte, error) {
	file, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return nil, err
	}
	if stat, ok := info.Sys().(*syscall.Stat_t); !ok || !info.Mode().IsRegular() || int(stat.Uid) != os.Geteuid() || info.Mode().Perm()&0o022 != 0 {
		return nil, fmt.Errorf("%s must be a regular file that only root can write", path)
	}
	return readAll(file, maxFile)
}

func (Host) Write(path string, body []byte, mode fs.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	temp := filepath.Join(dir, "."+filepath.Base(path)+".new")
	// A run that was cut short can have left one.
	if err := ignoreMissing(os.Remove(temp)); err != nil {
		return err
	}
	file, err := os.OpenFile(temp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, err = file.Write(body)
	if err = errors.Join(err, file.Chmod(mode), file.Sync(), file.Close()); err == nil {
		err = os.Rename(temp, path)
	}
	if err != nil {
		return errors.Join(err, ignoreMissing(os.Remove(temp)))
	}
	parent, err := os.Open(dir)
	if err != nil {
		return err
	}
	return errors.Join(parent.Sync(), parent.Close())
}

func (Host) Remove(path string) error { return ignoreMissing(os.Remove(path)) }

func (Host) Exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func (Host) Output() (OutputFile, error) {
	if err := os.MkdirAll(servercare.Dir, 0o755); err != nil {
		return nil, err
	}
	file, err := os.OpenFile(servercare.OutputFile, os.O_CREATE|os.O_WRONLY|os.O_TRUNC|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return nil, err
	}
	mode := fs.FileMode(0o600)
	if group, e := user.LookupGroup("redgres"); e == nil {
		if gid, e := strconv.Atoi(group.Gid); e == nil && file.Chown(0, gid) == nil {
			mode = 0o640
		}
	}
	if err := file.Chmod(mode); err != nil {
		file.Close()
		return nil, err
	}
	return file, nil
}

func entries(path string) ([]fs.DirEntry, error) {
	dir, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_DIRECTORY, 0)
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	list, err := dir.ReadDir(maxListed)
	if errors.Is(err, io.EOF) {
		err = nil
	}
	return list, err
}

func (Host) Folders(path string) ([]string, error) {
	list, err := entries(path)
	var names []string
	for _, entry := range list {
		if entry.IsDir() {
			names = append(names, entry.Name())
		}
	}
	slices.Sort(names)
	return names, err
}

func (Host) Files(path string) ([]File, error) {
	entries, err := entries(path)
	if err != nil {
		return nil, err
	}
	var files []File
	for _, entry := range entries {
		// It says what a link is, not where it points.
		info, err := entry.Info()
		if err == nil && info.Mode().IsRegular() {
			files = append(files, File{Name: entry.Name(), Bytes: info.Size(), Changed: info.ModTime().UTC()})
		}
	}
	slices.SortFunc(files, func(a, b File) int { return cmp.Compare(a.Name, b.Name) })
	return files, nil
}

func (Host) Delete(path string, file File) error {
	dir, err := os.OpenRoot(path)
	if err != nil {
		return err
	}
	defer dir.Close()
	info, err := dir.Lstat(file.Name)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Size() != file.Bytes || !info.ModTime().Equal(file.Changed) {
		return fmt.Errorf("%s: %s is another file now", path, file.Name)
	}
	return dir.Remove(file.Name)
}

func (Host) Free(path string) (uint64, int64, error) {
	var disk syscall.Statfs_t
	if err := syscall.Statfs(path, &disk); err != nil {
		return 0, 0, &fs.PathError{Op: "statfs", Path: path, Err: err}
	}
	var stat syscall.Stat_t
	if err := syscall.Stat(path, &stat); err != nil {
		return 0, 0, &fs.PathError{Op: "stat", Path: path, Err: err}
	}
	return uint64(stat.Dev), int64(disk.Bavail) * int64(disk.Bsize), nil
}

const dropCaches = "/proc/sys/vm/drop_caches"

func (Host) FileCache() int64 {
	if syscall.Access(dropCaches, 2) != nil { // W_OK; containers have it read-only
		return -1
	}
	return hoststats.FileCache()
}

// DropFileCache writes 1: only the copies of files, and none that differs from the
// disk. Nothing is written back first, because that could keep the disk busy.
func (Host) DropFileCache() error { return os.WriteFile(dropCaches, []byte("1"), 0) }

// TryLock takes the kind of lock that dpkg and apt use. It belongs to the whole
// process and ends when the file is closed.
func (Host) TryLock(path string) (func(), error) {
	file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW, 0o640)
	if err != nil {
		return nil, err
	}
	err = syscall.FcntlFlock(file.Fd(), syscall.F_SETLK, &syscall.Flock_t{Type: syscall.F_WRLCK})
	if err == nil {
		return func() { file.Close() }, nil
	}
	file.Close()
	if errors.Is(err, syscall.EAGAIN) || errors.Is(err, syscall.EACCES) {
		return nil, nil
	}
	return nil, err
}

func (Host) Run(ctx context.Context, out io.Writer, env []string, program string, args ...string) error {
	cmd := exec.CommandContext(ctx, program, args...)
	cmd.Dir = "/"
	cmd.Env = env
	cmd.Stdout, cmd.Stderr = out, out
	// Its own group, so that all of it can be stopped together.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM) }
	cmd.WaitDelay = 30 * time.Second
	err := cmd.Run()
	if ctx.Err() != nil {
		if cmd.Process != nil {
			_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		}
		if err != nil {
			return errors.Join(ctx.Err(), err)
		}
	}
	// It ended well and left something behind that still holds its output.
	if errors.Is(err, exec.ErrWaitDelay) {
		return nil
	}
	return err
}

func (Host) Family() hostsystem.Family { return hostsystem.Read("") }

func (Host) Kernel() string {
	release, _ := os.ReadFile("/proc/sys/kernel/osrelease")
	return strings.TrimSpace(string(release))
}

func (Host) Outdated(cgroup string) bool {
	found := false
	_ = filepath.WalkDir(filepath.Join("/sys/fs/cgroup", filepath.Clean("/"+cgroup)), func(path string, entry fs.DirEntry, err error) error {
		if err != nil || !entry.IsDir() {
			return nil
		}
		pids, _ := os.ReadFile(filepath.Join(path, "cgroup.procs"))
		for _, pid := range strings.Fields(string(pids)) {
			if maps, err := os.ReadFile(filepath.Join("/proc", pid, "maps")); err == nil && runsDeleted(maps) {
				found = true
				return filepath.SkipAll
			}
		}
		return nil
	})
	return found
}

// runsDeleted looks for code in a line such as
//
//	7f1c2a000000-7f1c2a1d5000 r-xp 00028000 08:01 1234   /usr/lib/x86_64-linux-gnu/libc.so.6 (deleted)
func runsDeleted(maps []byte) bool {
	for line := range bytes.Lines(maps) {
		f := bytes.Fields(line)
		if len(f) < 7 || len(f[1]) != 4 || f[1][2] != 'x' || string(f[len(f)-1]) != "(deleted)" {
			continue
		}
		for _, dir := range []string{"/usr/", "/lib", "/bin/", "/sbin/", "/opt/redgres/"} {
			if bytes.HasPrefix(f[5], []byte(dir)) {
				return true
			}
		}
	}
	return false
}

var client = &http.Client{
	Timeout: 20 * time.Second,
	CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) > 3 || req.URL.Scheme != "https" {
			return errors.New("refused to follow the redirect")
		}
		return nil
	},
}

// stays goes nowhere: where a page leads to is its answer.
var stays = &http.Client{
	Timeout:       20 * time.Second,
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

func ask(ctx context.Context, url string) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	// GitHub refuses requests without a name. This one says nothing about the
	// server or its owner.
	req.Header.Set("User-Agent", "redgres")
	return req, nil
}

func (Host) LeadsTo(ctx context.Context, url string) (string, error) {
	req, err := ask(ctx, url)
	if err != nil {
		return "", err
	}
	res, err := stays.Do(req)
	if err != nil {
		return "", err
	}
	defer res.Body.Close()
	to, err := res.Location()
	if err != nil || res.StatusCode/100 != 3 {
		return "", fmt.Errorf("the answer is %s and leads nowhere", res.Status)
	}
	return to.String(), nil
}

func (Host) Get(ctx context.Context, url string) ([]byte, error) {
	req, err := ask(ctx, url)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	res, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("the answer is %s", res.Status)
	}
	return readAll(res.Body, maxDocument)
}
