package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/SSujitX/redgres/internal/backupops"
	"github.com/SSujitX/redgres/internal/backupwork"
)

// Here `redgres restore` runs as a process of its own, in a terminal of the kernel: what
// it does to its settings, and what ends it, cannot be seen from inside.

const restoreTestDir = "REDGRES_TEST_RESTORE_FOLDER"

// restoreInTest is the command on a server that is only a folder.
func restoreInTest(dir string, args []string) int {
	options, err := parseRestore(args)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 2
	}
	plan := wholePlan()
	return restoreOn(restoreServer{
		title: "Ubuntu 24.04", ready: func() error { return nil }, folder: filepath.Join(dir, "private", "everything"), record: filepath.Join(dir, "restore.json"),
		incoming: func() (*backupops.LockedFile, error) { return nil, fs.ErrNotExist },
		room:     func(*backupops.EverythingFolder) (int64, error) { return 71 << 30, nil },
		plan:     func(context.Context, bool) (*backupwork.Plan, error) { return &plan, nil },
		oldOwner: func(context.Context) (*backupwork.Owner, error) {
			hash, err := oldHash()
			return &backupwork.Owner{Name: "admin", Hash: hash}, err
		},
		end: thisServer().end,
	}, options)
}

// window is a terminal in which a command runs.
type window struct {
	*testing.T
	cmd    *exec.Cmd
	master *os.File
	line   *os.File // the end of the command
	shown  output
	ended  chan error
}

// openWindow makes a terminal of 100 columns for a command that is not started yet.
func openWindow(t *testing.T, dir string, name string, args ...string) *window {
	t.Helper()
	master, err := os.OpenFile("/dev/ptmx", os.O_RDWR|unix.O_NOCTTY|unix.O_CLOEXEC, 0)
	if err != nil {
		t.Skip("no terminal can be made here:", err)
	}
	// Fd would make it a file that cannot be closed while somebody reads from it.
	raw, err := master.SyscallConn()
	if err != nil {
		t.Fatal(err)
	}
	var number uint32
	var failed error
	err = raw.Control(func(fd uintptr) {
		number, failed = unix.IoctlGetUint32(int(fd), unix.TIOCGPTN)
		failed = errors.Join(failed, unix.IoctlSetPointerInt(int(fd), unix.TIOCSPTLCK, 0), unix.IoctlSetWinsize(int(fd), unix.TIOCSWINSZ, &unix.Winsize{Col: 100, Row: 50}))
	})
	if err = errors.Join(err, failed); err != nil {
		t.Fatal(err)
	}
	line, err := os.OpenFile("/dev/pts/"+strconv.FormatUint(uint64(number), 10), os.O_RDWR|unix.O_NOCTTY|unix.O_CLOEXEC, 0)
	if err != nil {
		t.Fatal(err)
	}
	w := &window{T: t, master: master, line: line, ended: make(chan error, 1), cmd: exec.Command(name, args...)}
	w.cmd.Env = append(os.Environ(), "TERM=xterm-256color", "LC_ALL=C.UTF-8", "PS1=PROMPT# ", restoreTestDir+"="+dir)
	w.cmd.Stdin, w.cmd.Stdout, w.cmd.Stderr = line, line, line
	w.cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true}
	return w
}

func (w *window) start() *window {
	w.Helper()
	if err := w.cmd.Start(); err != nil {
		w.Fatal(err)
	}
	go func() { _, _ = io.Copy(&w.shown, w.master) }()
	go func() { w.ended <- w.cmd.Wait() }()
	w.Cleanup(func() {
		_ = w.cmd.Process.Kill()
		_ = w.master.Close()
		_ = w.line.Close()
	})
	return w
}

func (w *window) wait(text string) {
	w.Helper()
	for end := time.Now().Add(20 * time.Second); !strings.Contains(w.shown.String(), text); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			w.Fatalf("%q does not come. The terminal got\n%q", text, w.shown.String())
		}
	}
}

func (w *window) types(text string) {
	w.Helper()
	if _, err := w.master.WriteString(text); err != nil {
		w.Fatal(err)
	}
}

// end waits for the end of the command. Its code is -1 when a signal ended it.
func (w *window) end(codes ...int) {
	w.Helper()
	select {
	case <-w.ended:
		if got := w.cmd.ProcessState.ExitCode(); !slices.Contains(codes, got) {
			w.Errorf("the command ends with %d (%s) instead of %v. The terminal got\n%q", got, w.cmd.ProcessState, codes, w.shown.String())
		}
	case <-time.After(20 * time.Second):
		w.Fatalf("the command does not end. The terminal got\n%q", w.shown.String())
	}
}

func (w *window) settings() unix.Termios {
	w.Helper()
	settings, err := unix.IoctlGetTermios(int(w.line.Fd()), unix.TCGETS)
	if err != nil {
		w.Fatal(err)
	}
	return *settings
}

// newServerFolder has a file that root copied to the server.
func newServerFolder(t *testing.T) (dir, file string) {
	t.Helper()
	body, err := lockedBackup()
	if err != nil {
		t.Fatal(err)
	}
	dir = filepath.Join(t.TempDir(), "state")
	file = filepath.Join(filepath.Dir(dir), "all.age")
	if err := errors.Join(os.Mkdir(dir, 0o755), os.WriteFile(file, body, 0o600)); err != nil {
		t.Fatal(err)
	}
	return dir, file
}

func nothingLeft(t *testing.T, dir string) {
	t.Helper()
	for _, name := range []string{"files", "order.json"} {
		if _, err := os.Lstat(filepath.Join(dir, "private", "everything", name)); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("%s stays behind: %v", name, err)
		}
	}
}

func TestWhateverEndsTheCommandLeavesNothing(t *testing.T) {
	for name, end := range map[string]func(*window) error{
		"Ctrl+C":          func(w *window) error { _, err := w.master.WriteString("\x03"); return err },
		`Ctrl+\`:          func(w *window) error { _, err := w.master.WriteString("\x1c"); return err },
		"a signal":        func(w *window) error { return w.cmd.Process.Signal(syscall.SIGTERM) },
		"a closed window": func(w *window) error { return w.master.Close() },
	} {
		t.Run(name, func(t *testing.T) {
			dir, file := newServerFolder(t)
			w := openWindow(t, dir, os.Args[0], file)
			before := w.settings()
			w.start()
			w.wait("Password of the file")
			if quiet := w.settings(); quiet.Lflag&unix.ECHO != 0 {
				t.Error("what is typed can be seen")
			}
			w.types(filePassword + "\r")
			w.wait("Password of admin")
			if _, err := os.Stat(filepath.Join(dir, "private", "everything", "files", "redis.rdb")); err != nil {
				t.Fatal(err)
			}
			if err := end(w); err != nil {
				t.Fatal(err)
			}
			if name == "a closed window" {
				// Linux can send a second hangup, which comes when all is removed and nobody listens any more.
				w.end(130, -1)
				nothingLeft(t, dir)
				return
			}
			w.end(130)
			nothingLeft(t, dir)
			if after := w.settings(); after != before {
				t.Errorf("the terminal has the settings\n%+v and had\n%+v", after, before)
			}
			w.wait("Nothing was changed.")
			if text := w.shown.String(); strings.LastIndex(text, "\x1b[?25h") < strings.LastIndex(text, "\x1b[?25l") {
				t.Error("the cursor does not come back")
			}
			if strings.Contains(w.shown.String(), filePassword) || strings.Contains(w.shown.String(), "goroutine") {
				t.Errorf("the terminal got\n%q", w.shown.String())
			}
		})
	}
}

// A shell gives the terminal its own settings back when a command stops.
func TestCtrlZDoesNotShowAPassword(t *testing.T) {
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("needs bash")
	}
	dir, file := newServerFolder(t)
	w := openWindow(t, dir, bash, "--norc", "--noprofile", "-i").start()
	w.wait("PROMPT# ")
	w.types("'" + os.Args[0] + "' '" + file + "'\r")
	w.wait("Password of the file")
	w.types("\x1a")
	time.Sleep(300 * time.Millisecond)
	w.types(filePassword + "\r")
	w.wait("Password of admin")
	if strings.Contains(w.shown.String(), filePassword) {
		t.Errorf("the password is on the terminal\n%q", w.shown.String())
	}
	w.types("\x03")
	w.wait("Nothing was changed.")
	// What is typed before the command has ended is thrown away.
	for end := time.Now().Add(20 * time.Second); strings.Count(w.shown.String(), "PROMPT# ") < 2; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("the shell does not come back. The terminal got\n%q", w.shown.String())
		}
	}
	w.types("exit\r")
	w.end(130)
	nothingLeft(t, dir)
}

func TestAPipeThatNobodyReadsLeavesNothing(t *testing.T) {
	dir, file := newServerFolder(t)
	cmd := exec.Command(os.Args[0], "--yes", file)
	cmd.Env = append(os.Environ(), restoreTestDir+"="+dir)
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cmd.Process.Kill() }()
	if _, err := io.WriteString(in, filePassword+"\n"); err != nil {
		t.Fatal(err)
	}
	var text string
	for buffer := make([]byte, 4<<10); !strings.Contains(text, "The password is right"); {
		n, err := out.Read(buffer)
		if text += string(buffer[:n]); err != nil {
			t.Fatalf("%v after\n%s", err, text)
		}
	}
	_ = out.Close()
	// It waits for the second line, and nobody sends one.
	ended := make(chan error, 1)
	go func() { ended <- cmd.Wait() }()
	select {
	case <-ended:
		if code := cmd.ProcessState.ExitCode(); code != 130 {
			t.Errorf("the command ends with %d (%s)", code, cmd.ProcessState)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("the command does not end")
	}
	nothingLeft(t, dir)
}

func TestAQuestionIsAskedInTheTerminalAndNotInALog(t *testing.T) {
	dir, file := newServerFolder(t)
	log, err := os.Create(filepath.Join(t.TempDir(), "log"))
	if err != nil {
		t.Fatal(err)
	}
	defer log.Close()
	w := openWindow(t, dir, os.Args[0], "--yes", file)
	w.cmd.Stdout = log
	w.start()
	w.wait("Password of the file: ")
	w.types("wrong password, wrong\r")
	w.wait("This password does not open the file.\r\n  Password of the file: ")
	w.types(filePassword + "\r")
	w.wait("Password of admin on the old server: ")
	w.types("\x03")
	w.end(130)
	body, err := os.ReadFile(log.Name())
	if err != nil {
		t.Fatal(err)
	}
	if text := string(body); strings.Contains(text, "Password of") || strings.Contains(text, "does not open") || !strings.Contains(text, "The password is right") {
		t.Errorf("the log has\n%s", text)
	}
	if strings.Contains(w.shown.String(), filePassword) {
		t.Error("the password is on the terminal")
	}
	nothingLeft(t, dir)
}

// A connection that broke off leaves a command that waits for ever.
func TestANewWindowTakesThePlaceOfOneThatWaits(t *testing.T) {
	dir, file := newServerFolder(t)
	first := openWindow(t, dir, os.Args[0], file).start()
	first.wait("Password of the file")
	first.types(filePassword + "\r")
	first.wait("Password of admin")

	script := exec.Command(os.Args[0], "--yes", file)
	script.Env = append(os.Environ(), restoreTestDir+"="+dir)
	text, err := script.Output()
	if kill := fmt.Sprintf("sudo kill %d\n", first.cmd.Process.Pid); err == nil || !strings.Contains(string(text), kill) {
		t.Errorf("%v, and a script is not told %q:\n%s", err, kill, text)
	}

	leaves := openWindow(t, dir, os.Args[0], file).start()
	leaves.wait("Go on here")
	leaves.types("2")
	leaves.end(130)
	select {
	case <-first.ended:
		t.Fatal("the first window ended without a yes")
	case <-time.After(200 * time.Millisecond):
	}

	second := openWindow(t, dir, os.Args[0], file).start()
	second.wait("Go on here")
	second.types("\r")
	first.end(130)
	nothingLeft(t, dir)
	second.wait("Password of the file")
	second.types("\x03")
	second.end(130)
}
