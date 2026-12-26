package backupops

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestAdaptGlobals(t *testing.T) {
	in := "CREATE ROLE postgres;\nALTER ROLE postgres WITH SUPERUSER;\nCREATE ROLE app;\n" +
		"CREATE TABLESPACE fast OWNER app LOCATION '/srv/fast';\nCREATE ROLE postgres;\nlast"
	want := "ALTER ROLE postgres WITH SUPERUSER;\nCREATE ROLE app;\n" +
		"CREATE TABLESPACE fast OWNER app LOCATION '';\nCREATE ROLE postgres;\nlast"
	var out bytes.Buffer
	if err := adaptGlobals(strings.NewReader(in), &out, "postgres"); err != nil || out.String() != want {
		t.Fatalf("got %q, %v", out.String(), err)
	}
}

func TestConninfoQuotesDatabaseNames(t *testing.T) {
	p := &postgresSource{port: "5432"}
	got := p.conninfo(postgresSocketDir, `x' host='evil\`)
	if want := `host='/var/run/postgresql' port='5432' user='postgres' dbname='x\' host=\'evil\\' options='` + sessionOptions + `'`; got != want {
		t.Fatalf("conninfo = %s", got)
	}
}

func TestClusterRecordDecidesThePort(t *testing.T) {
	const clusters = `17 main  5432 online          postgres /var/lib/postgresql/17/main /var/log/17.log
18 main  5433 online,recovery postgres /var/lib/postgresql/18/main /var/log/18.log
18 other 5434 down            postgres /var/lib/postgresql/18/other /var/log/other.log
`
	for name, want := range map[string]string{"17/main": "5432", "18/main": "5433", "18/other": "", "16/main": ""} {
		if got := clusterPort(clusters, name); got != want {
			t.Errorf("port of %s = %q, want %q", name, got, want)
		}
	}
	pid := filepath.Join(t.TempDir(), "postmaster.pid")
	for text, want := range map[string]string{
		"4711\n/var/lib/pgsql/18/data\n1798024442\n5433\n/run/postgresql\n127.0.0.1\n 1 2\nready   \n": "5433",
		"4711\n/var/lib/pgsql/18/data\n": "",
	} {
		if err := os.WriteFile(pid, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		if got, err := serverPort(pid); err != nil || got != want {
			t.Errorf("port in %q = %q, %v", text, got, err)
		}
	}
	if got, err := serverPort(pid + ".gone"); err != nil || got != "" {
		t.Errorf("a stopped server has port %q, %v", got, err)
	}
	path := filepath.Join(t.TempDir(), "tls-targets")
	if _, err := recordedCluster(path); err == nil {
		t.Fatal("a missing record was accepted")
	}
	if err := os.WriteFile(path, []byte("pgbouncer=1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := recordedCluster(path); err == nil {
		t.Fatal("a record without a cluster was accepted")
	}
	if err := os.WriteFile(path, []byte("pgbouncer=1\npostgres_cluster=18/main\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "linux" {
		return // file owners exist only there
	}
	if name, err := recordedCluster(path); err != nil || name != "18/main" {
		t.Fatalf("cluster = %q, %v", name, err)
	}
	if err := os.Chmod(path, 0o620); err != nil {
		t.Fatal(err)
	}
	if _, err := recordedCluster(path); err == nil {
		t.Fatal("a record that others can write was accepted")
	}
}

func requireLinux(t *testing.T) {
	t.Helper()
	if runtime.GOOS != "linux" {
		t.Skip("needs Linux processes")
	}
}

func script(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "tool")
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+body), 0o700); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestToolErrorsHideStderr(t *testing.T) {
	requireLinux(t)
	err := tool{path: script(t, "echo \"PASSWORD 'SCRAM-SHA-256$secret'\" >&2; exit 3")}.run(context.Background())
	if err == nil || strings.Contains(err.Error(), "secret") || !strings.Contains(err.Error(), "exit status 3") {
		t.Fatalf("error = %v", err)
	}
	for _, words := range []string{"could not write: No space left on device", "write /var/lib/docker/tmp/x: no space left on device"} { // the second is from Docker
		if err = (tool{path: script(t, "echo '"+words+"' >&2; exit 1")}).run(context.Background()); !errors.Is(err, syscall.ENOSPC) {
			t.Fatalf("disk full error = %v", err)
		}
	}
	err = tool{path: script(t, `printf 'no\033[2Jthing' >&2; exit 1`), clean: true}.run(context.Background())
	if err == nil || !strings.HasSuffix(err.Error(), `exit status 1: "no\x1b[2Jthing"`) {
		t.Fatalf("the words of a program = %q", err)
	}
}

func TestToolEnvironmentIsClean(t *testing.T) {
	requireLinux(t)
	t.Setenv("LD_PRELOAD", "")
	t.Setenv("REDGRES_SECRET_PROBE", "leak")
	var out bytes.Buffer
	if err := (tool{path: script(t, "env"), stdout: &out}).run(context.Background()); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out.String(), "REDGRES_") || strings.Contains(out.String(), "LD_PRELOAD") {
		t.Fatalf("service environment reached the tool:\n%s", out.String())
	}
}

func TestCancelStopsScriptChildren(t *testing.T) {
	requireLinux(t)
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	started := time.Now()
	err := tool{path: script(t, "sleep 60 & wait")}.run(ctx)
	if !errors.Is(err, context.DeadlineExceeded) || time.Since(started) > 10*time.Second {
		t.Fatalf("error = %v after %v", err, time.Since(started))
	}
}

func TestOffHostCommandChecks(t *testing.T) {
	requireLinux(t)
	if os.Geteuid() != 0 {
		t.Skip("needs root-owned files")
	}
	if err := os.MkdirAll(offHostDir, 0o700); err != nil {
		t.Fatal(err)
	}
	defer os.Remove(offHostDir) // only when empty
	dir, err := os.MkdirTemp(offHostDir, "test-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	body := []byte("#!/bin/sh\ntest \"$#\" = 1 && test -d \"$1\"\n")
	command := filepath.Join(dir, "copy")
	elsewhere := filepath.Join(t.TempDir(), "copy")
	if err := errors.Join(os.WriteFile(command, body, 0o700), os.WriteFile(elsewhere, body, 0o700)); err != nil {
		t.Fatal(err)
	}
	run := func() error { return runOffHost(context.Background(), command, dir) }
	if err := run(); err != nil {
		t.Fatalf("valid command: %v", err)
	}
	for _, mode := range []os.FileMode{0o755, 0o720, 0o702, 0o600} {
		if err := os.Chmod(command, mode); err != nil {
			t.Fatal(err)
		}
		if run() == nil {
			t.Fatalf("mode %o was accepted", mode)
		}
	}
	_ = os.Chmod(command, 0o700)
	_ = os.Chown(command, 999, 999)
	if run() == nil {
		t.Fatal("a command not owned by root was accepted")
	}
	_ = os.Chown(command, 0, 0)
	_ = os.Chmod(dir, 0o777)
	if run() == nil {
		t.Fatal("a command in a writable directory was accepted")
	}
	link := filepath.Join(filepath.Dir(dir), filepath.Base(dir)+"-link")
	_ = os.Chmod(dir, 0o700)
	if err := os.Symlink(command, link); err != nil {
		t.Fatal(err)
	}
	defer os.Remove(link)
	for _, path := range []string{link, elsewhere, "/bin/sh", offHostDir, offHostDir + "-other/copy"} {
		if checkOffHostCommand(path) == nil {
			t.Fatalf("%s was accepted", path)
		}
	}
}

func TestCatalogOwnership(t *testing.T) {
	requireLinux(t)
	if os.Geteuid() != 0 {
		t.Skip("needs root")
	}
	r := testRunner(t, &fakeSource{})
	r.owner = &account{uid: 12345, gid: 12345}
	r.offHost = func(_ context.Context, dir string) error {
		info, err := os.Stat(dir)
		if err == nil && ownerOf(info) != 0 {
			t.Errorf("the set belongs to %d while root's command reads it", ownerOf(info))
		}
		return err
	}
	mustRun(t, r)
	err := filepath.Walk(r.catalogDir, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		owner := 12345
		if name := filepath.Base(path); name == lockName || name == "postgres-globals.sql" {
			owner = 0
		}
		if ownerOf(info) != owner || info.Mode().Perm()&0o077 != 0 {
			t.Errorf("%s: owner %d mode %v", path, ownerOf(info), info.Mode())
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	// A directory of another owner renamed into place must not be taken over.
	other := testRunner(t, &fakeSource{})
	other.owner = &account{uid: 12345, gid: 12345}
	if err := os.Mkdir(other.catalogDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := other.run(context.Background()); err == nil {
		t.Fatal("run took over a foreign directory")
	}
	if info, _ := os.Stat(other.catalogDir); ownerOf(info) != 0 || info.Mode().Perm() != 0o755 {
		t.Fatalf("foreign directory changed: %d %v", ownerOf(info), info.Mode())
	}
}

// TestMain lets the test binary stand in for the redgres executable.
func TestMain(m *testing.M) {
	if len(os.Args) > 3 && os.Args[1] == "backup" && os.Args[2] == "sandbox" {
		os.Stderr.WriteString(RunSandbox(os.Args[3:]).Error())
		os.Exit(1)
	}
	if len(os.Args) == 3 && os.Args[1] == "backup" && os.Args[2] == "state" {
		if err := RunState(os.Stdin, os.Stdout); err != nil {
			os.Stderr.WriteString(err.Error())
			os.Exit(1)
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func TestSandboxHidesTheHost(t *testing.T) {
	requireLinux(t)
	if os.Geteuid() != 0 {
		t.Skip("needs root")
	}
	const uid = 23456
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	work := filepath.Join(t.TempDir(), "work")
	if err := errors.Join(os.Mkdir(work, 0o700), os.Chown(work, uid, uid)); err != nil {
		t.Fatal(err)
	}
	box := &sandbox{as: &account{uid: uid, gid: uid}, executable: executable, work: work}
	if err := (tool{box: box, path: "/usr/bin/true", clean: true}).run(context.Background()); err != nil {
		if strings.Contains(err.Error(), "operation not permitted") {
			t.Skip("this container does not allow namespaces")
		}
		t.Fatal(err)
	}
	var out bytes.Buffer
	probe := `id -u; id -G; ls /; ls /proc | grep -c '^[0-9]'; grep NoNewPrivs /proc/self/status
tail -n +3 /proc/net/dev | grep -vc 'lo:'
touch /x /etc/x /usr/x /dev/x 2>/dev/null; ls /x /etc/x /usr/x /dev/x 2>/dev/null
ln -s /etc /work/link; mkdir -p /work/deep/dir; chmod 0 /work/deep
(sleep 60 & ) >/dev/null 2>&1`
	if err := (tool{box: box, path: "/bin/sh", args: []string{"-c", probe}, stdout: &out}).run(context.Background()); err != nil {
		t.Fatalf("probe: %v\n%s", err, out.String())
	}
	fields := strings.Fields(out.String())
	if len(fields) < 5 || fields[0] != "23456" || fields[1] != "23456" {
		t.Fatalf("identity:\n%s", out.String())
	}
	for _, name := range []string{"home", "root", "run", "srv", "opt", "old", "/x", "/etc/x", "/usr/x", "/dev/x"} {
		if slices.Contains(fields, name) {
			t.Errorf("%s is reachable:\n%s", name, out.String())
		}
	}
	if tail := fields[len(fields)-3:]; tail[0] != "NoNewPrivs:" || tail[1] != "1" || tail[2] != "0" {
		t.Errorf("no_new_privs or network: %v", tail)
	}
	// The kernel ended the background process together with the first one.
	if out := processesOf(t, uid); out != 0 {
		t.Fatalf("%d processes outlived the sandbox", out)
	}
	if err := os.RemoveAll(work); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat("/etc/passwd"); err != nil {
		t.Fatal("cleanup followed a symlink")
	}
}

func TestKillAccount(t *testing.T) {
	requireLinux(t)
	if os.Geteuid() != 0 {
		t.Skip("needs root")
	}
	const uid = 23457
	for range 2 {
		cmd := tool{as: &account{uid: uid, gid: uid}, path: "/bin/sleep", args: []string{"60"}}.command(context.Background())
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		// Not a shell with a child of its own: that one would go to process 1, which in
		// a container is this test, and stay in the list of processes for good.
		go func() { _ = cmd.Wait() }()
	}
	if err := killAccount(uid); err != nil || processesOf(t, uid) != 0 {
		t.Fatalf("killAccount: %v, %d left", err, processesOf(t, uid))
	}
}

func processesOf(t *testing.T, uid int) int {
	t.Helper()
	matches, err := filepath.Glob("/proc/[0-9]*")
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	for _, path := range matches {
		if info, err := os.Stat(path); err == nil && ownerOf(info) == uid {
			count++
		}
	}
	return count
}

func TestMissingRestoreAccountFailsTheTest(t *testing.T) {
	p := &postgresSource{restoreAs: func() (*account, error) { return nil, errors.New("OS user redgres-restore does not exist") }}
	if err := p.restoreTest(context.Background(), nil, t.TempDir(), nil); err == nil || !strings.Contains(err.Error(), "redgres-restore") {
		t.Fatalf("error = %v", err)
	}
}
