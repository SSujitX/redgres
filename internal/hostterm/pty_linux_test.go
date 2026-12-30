package hostterm

import (
	"bytes"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"testing"
	"time"
)

// realShell runs the login shell of root and collects what it prints.
type realShell struct {
	Shell
	*testing.T
	out *syncBuffer
	eof chan struct{}
}

func startReal(t *testing.T) *realShell {
	t.Helper()
	if os.Geteuid() != 0 {
		t.Skip("needs root")
	}
	// A shell takes over what this program ignores, and after nohup that is the hang-up. systemd starts
	// the helper without it. A signal that somebody waits for counts again, in the shell too.
	if signal.Ignored(syscall.SIGHUP) {
		signal.Notify(make(chan os.Signal, 1), syscall.SIGHUP)
	}
	sh, err := startShell(120, 32)
	if err != nil {
		t.Fatal(err)
	}
	r := &realShell{Shell: sh, T: t, out: &syncBuffer{}, eof: make(chan struct{})}
	go func() {
		defer close(r.eof)
		buffer := make([]byte, 4096)
		for {
			n, err := sh.Read(buffer)
			_, _ = r.out.Write(buffer[:n])
			if err != nil {
				return
			}
		}
	}()
	t.Cleanup(sh.Hangup)
	return r
}

func (r *realShell) typeLine(line string) {
	r.Helper()
	if _, err := r.Write([]byte(line + "\r")); err != nil {
		r.Fatal(err)
	}
}

func (r *realShell) want(pattern string) []string {
	r.Helper()
	expression := regexp.MustCompile(pattern)
	for end := time.Now().Add(15 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		if found := expression.FindStringSubmatch(r.out.String()); found != nil {
			return found
		}
	}
	r.Fatalf("no %s in:\n%s", pattern, r.out.String())
	return nil
}

func TestLoginShellOfRoot(t *testing.T) {
	// Not the language of this machine: it can be any.
	before := envFiles
	t.Cleanup(func() { envFiles = before })
	envFiles = []string{filepath.Join(t.TempDir(), "locale")}
	if err := os.WriteFile(envFiles[0], []byte("LANG=\"C.utf8\"\nLC_TIME=C.utf8\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	r := startReal(t)
	r.typeLine(`shopt -q login_shell && echo "login=$?" "me=$(id -un)" "home=$HOME" "in=$PWD" "term=$TERM" "size=$(stty size)" "web=$REDGRES_TERMINAL"`)
	r.want(`login=0 me=root home=/root in=/root term=xterm-256color size=32 120 web=1`)
	// The tty of Ubuntu 26.04 ends without a new line.
	r.typeLine(`echo "tty=$(tty)"; echo "lang=$LANG ü"; echo "$PATH"`)
	// The machine can have another language, and folders of its own in front of the usual ones.
	r.want(`tty=/dev/pts/\d+\r\nlang=\S+(?i:utf-?8) ü\r\n(?:\S+:)?/usr/local/sbin:`)
	// SIGPIPE has to end a writer quietly, as in any other shell.
	r.typeLine(`yes | head -1; echo "pipe=${PIPESTATUS[0]}"`)
	r.want(`pipe=141`)
	r.typeLine(`env | cut -d= -f1 | sort | tr '\n' ' '; echo listed`)
	if names := r.want(`(?s)echo listed\r\n(.*)listed\r\n`)[1]; strings.Contains(names, "REDGRES_") && strings.Count(names, "REDGRES_") != 1 {
		t.Fatalf("the shell got settings of the helper: %s", names)
	}
	if err := r.Resize(90, 20); err != nil {
		t.Fatal(err)
	}
	r.typeLine(`echo "now=$(stty size)" "times=$LC_TIME"`)
	r.want(`now=20 90 times=C\.utf8`)
	r.typeLine("exit 7")
	if code := r.Wait(); code != 7 {
		t.Fatalf("exit code = %d", code)
	}
	select {
	case <-r.eof:
	case <-time.After(5 * time.Second):
		t.Fatal("the terminal stays open after the shell")
	}
}

// sleeps reports whether a job runs its program by now. Before that it is a second bash, or
// nohup, and takes a signal in another way.
func sleeps(job string) bool {
	name, _ := os.ReadFile("/proc/" + job + "/comm")
	return string(name) == "sleep\n"
}

func TestBusyMeansACommandRuns(t *testing.T) {
	r := startReal(t)
	r.typeLine("echo ready-$((1+1))")
	r.want("ready-2")
	idle := func() bool { return !r.Busy() }
	eventually(t, "an idle prompt", idle)
	r.typeLine("sleep 100 & echo job=$!; fg")
	eventually(t, "a running command", r.Busy)
	eventually(t, "sleep", func() bool { return sleeps(r.want(`job=(\d+)\r\n`)[1]) })
	if _, err := r.Write([]byte{3}); err != nil { // Ctrl+C
		t.Fatal(err)
	}
	eventually(t, "the end of the command", idle)
	r.typeLine("sleep 100 &")
	r.typeLine("echo back-$((1+1))")
	r.want("back-2")
	eventually(t, "idle with a job in the background", idle)
}

func TestHangupEndsShellAndCommand(t *testing.T) {
	r := startReal(t)
	r.typeLine("sleep 4242 & echo job=$!")
	r.want(`job=\d+`)
	job := r.want(`job=(\d+)\r\n`)[1]
	r.typeLine("nohup sleep 4243 >/dev/null 2>&1 & echo kept=$!")
	kept := r.want(`kept=(\d+)\r\n`)[1]
	t.Cleanup(func() { _ = exec.Command("kill", job, kept).Run() })
	r.typeLine("sleep 4244")
	eventually(t, "a running command", r.Busy)
	eventually(t, "both jobs", func() bool { return sleeps(job) && sleeps(kept) })
	r.Hangup()
	// One that had to be killed has another code.
	if code := r.Wait(); code != 128+int(syscall.SIGHUP) {
		t.Fatalf("code = %d", code)
	}
	gone := func(pid string) bool {
		status, err := os.ReadFile("/proc/" + pid + "/stat")
		return err != nil || bytes.Contains(status, []byte(") Z "))
	}
	eventually(t, "the end of the job", func() bool { return gone(job) })
	if gone(kept) {
		t.Fatal("nohup did not keep its command")
	}
}

func TestShellThatIgnoresTheHangupIsKilled(t *testing.T) {
	r := startReal(t)
	r.typeLine(`trap "" HUP; echo deaf-$((1+1))`)
	r.want("deaf-2")
	r.typeLine(`while :; do sleep 1; done`)
	eventually(t, "a running command", r.Busy)
	begin := time.Now()
	r.Hangup()
	done := make(chan int, 1)
	go func() { done <- r.Wait() }()
	select {
	case code := <-done:
		t.Logf("code %d after %v", code, time.Since(begin))
	case <-time.After(killAfter + time.Minute):
		t.Fatal("the shell goes on without its terminal")
	}
}

func TestLargeOutputArrivesWhole(t *testing.T) {
	r := startReal(t)
	r.typeLine(`stty -opost -echo; echo begin; head -c 3000000 /dev/zero | tr '\0' z; echo; echo end-$((1+1))`)
	r.want(`end-2`)
	out := r.out.String()
	if got := strings.Count(out, "z"); got < 3000000 || got > 3000010 {
		t.Fatalf("%d of 3000000 bytes", got)
	}
}

func TestReadEnv(t *testing.T) {
	values := map[string]string{"LANG": "C.UTF-8"}
	readEnv([]byte("# LANG=no\nLANG=\"de_DE.UTF-8\"\nexport http_proxy=http://proxy:3128\nbad name=1\nEMPTY=\n=x\nword\nQ='a b'\n"), values)
	want := map[string]string{"LANG": "de_DE.UTF-8", "http_proxy": "http://proxy:3128", "EMPTY": "", "Q": "a b"}
	if len(values) != len(want) {
		t.Fatalf("values = %v", values)
	}
	for name, value := range want {
		if got, ok := values[name]; !ok || got != value {
			t.Fatalf("%s = %q, want %q", name, got, value)
		}
	}
}
