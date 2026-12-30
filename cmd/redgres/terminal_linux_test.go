package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net"
	"os"
	"os/user"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"

	"github.com/SSujitX/redgres/internal/auth"
	"github.com/SSujitX/redgres/internal/database"
	"github.com/SSujitX/redgres/internal/hostterm"
	"github.com/SSujitX/redgres/migrations"
)

// The command starts itself again as the service, and here it is this test.
func TestMain(m *testing.M) {
	if dir := os.Getenv(restoreTestDir); dir != "" {
		os.Exit(restoreInTest(dir, os.Args[1:]))
	}
	if os.Getenv(servePortsTest) != "" {
		if err := run(nil); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		os.Exit(0)
	}
	if len(os.Args) > 2 && os.Args[1] == "create-owner" && os.Args[2] == storeOwnerCommand {
		if err := createOwner(os.Args[2:]); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		os.Exit(0)
	}
	if len(os.Args) > 2 && os.Args[1] == "setup-link" && os.Args[2] == storeSetupLinkCommand {
		if err := setupLink(os.Args[2:]); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		os.Exit(0)
	}
	if len(os.Args) > 2 && os.Args[1] == "terminal" && os.Args[2] == readOwnerCommand {
		if err := runTerminal(os.Args[2:]); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		os.Exit(0)
	}
	if len(os.Args) > 2 && os.Args[1] == "two-step" && os.Args[2] == twoStepDoCommand {
		if err := runTwoStep(os.Args[2:]); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

// serviceStarts lets the service start this program, as it can start the installed one. "go test"
// builds it in a folder that only its own user may enter. Without a start every refusal below
// would look like a good one.
var serviceStarts = sync.OnceValue(func() error {
	self, err := os.Executable()
	if err != nil {
		return err
	}
	for path := self; strings.Contains(path, "/go-build"); path = filepath.Dir(path) {
		if err := os.Chmod(path, 0o755); err != nil {
			return err
		}
	}
	if _, err := runAsService(context.Background(), nil, "-test.run=^$"); err != nil {
		return fmt.Errorf("the user %s cannot start %s, so put it into a folder that everybody may enter: %w", serviceAccount, self, err)
	}
	return nil
})

// serviceState is a state directory as the installer leaves it, with an owner.
func serviceState(t *testing.T) (path string, uid, gid int) {
	t.Helper()
	if os.Geteuid() != 0 {
		t.Skip("needs root")
	}
	// An account without rights that every Linux has, so nothing of this stays on the machine.
	installed := serviceAccount
	serviceAccount = "nobody"
	t.Cleanup(func() { serviceAccount = installed })
	account, err := user.Lookup(serviceAccount)
	if err != nil {
		t.Fatal(err)
	}
	uid, _ = strconv.Atoi(account.Uid)
	gid, _ = strconv.Atoi(account.Gid)
	if err := serviceStarts(); err != nil {
		t.Fatal(err)
	}
	dir, err := os.MkdirTemp("", "state")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	path = filepath.Join(dir, "redgres.db")
	db, err := database.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := database.Migrate(db, migrations.FS); err != nil {
		t.Fatal(err)
	}
	if _, err := auth.CreateOrReplaceOwner(db, "admin", consolePassword, false); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{dir, path} {
		if err := os.Chown(name, uid, gid); err != nil {
			t.Fatal(err)
		}
	}
	return path, uid, gid
}

func nothingOfRoot(t *testing.T, path string, uid int, except ...string) {
	t.Helper()
	entries, err := os.ReadDir(filepath.Dir(path))
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if slices.Contains(except, filepath.Join(filepath.Dir(path), entry.Name())) {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			t.Fatal(err)
		}
		if got := int(info.Sys().(*syscall.Stat_t).Uid); got != uid {
			t.Fatalf("%s belongs to %d, and the service cannot use it", entry.Name(), got)
		}
	}
}

func TestInstalledOwnerIsReadAsTheService(t *testing.T) {
	path, uid, _ := serviceState(t)
	read := func() {
		t.Helper()
		hash, err := installedOwnerHash(context.Background(), path)
		if err != nil {
			t.Fatal(err)
		}
		if err := auth.Verify(hash, consolePassword); err != nil {
			t.Fatal(err)
		}
		nothingOfRoot(t, path, uid)
	}
	read()
	// As it is while the service runs.
	db, err := database.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`DELETE FROM login_attempts`); err != nil {
		t.Fatal(err)
	}
	read()

	if _, err := installedOwnerHash(context.Background(), filepath.Join(filepath.Dir(path), "none.db")); !errors.Is(err, errNoOwner) {
		t.Fatalf("without a database: %v", err)
	}
	// What only root can read stays unread, whatever path the environment file names.
	secret := filepath.Join(t.TempDir(), "secret.db")
	if err := os.WriteFile(secret, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := installedOwnerHash(context.Background(), secret); err == nil {
		t.Fatal("the child has the rights of root")
	}
}

func TestRootTurnsTheSecondStepOffAsTheService(t *testing.T) {
	path, uid, _ := serviceState(t)
	turnedOn(t, path)
	for _, step := range []struct{ what, want string }{
		{"status", twoStepOnText}, {"off", twoStepEndedText}, {"off", twoStepWasOffText}, {"status", twoStepOffText},
	} {
		if said, err := twoStepOf(context.Background(), path, step.what); err != nil || said != step.want {
			t.Fatalf("%s says %q, %v", step.what, said, err)
		}
	}
	nothingOfRoot(t, path, uid)
}

// A journal that points at a file of root is what the service would leave for
// root to open.
func TestInstalledOwnerFollowsNoJournalOfTheService(t *testing.T) {
	path, uid, _ := serviceState(t)
	victim := filepath.Join(t.TempDir(), "shadow")
	if err := os.WriteFile(victim, []byte("root"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(victim, path+"-wal"); err != nil {
		t.Fatal(err)
	}
	_, _ = installedOwnerHash(context.Background(), path)
	content, err := os.ReadFile(victim)
	info, statErr := os.Stat(victim)
	if err != nil || statErr != nil || string(content) != "root" || info.Mode().Perm() != fs.FileMode(0o600) || int(info.Sys().(*syscall.Stat_t).Uid) == uid {
		t.Fatalf("the file of root was touched: %q, %v, %v", content, err, info)
	}
}

// The whole way as root: turned on with the owner password, opened through the
// socket, and changed with create-owner.
func TestTerminalOnAndCreateOwnerWithTheRealHelper(t *testing.T) {
	path, uid, _ := serviceState(t)
	dir := t.TempDir()
	command, _ := testTerminal(t, consolePassword)
	command.database = path
	command.ownerHash = func(ctx context.Context) (string, error) { return installedOwnerHash(ctx, path) }
	command.client = hostterm.Client{Path: filepath.Join(dir, "s")}
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: command.client.Path, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	ctx, stop := context.WithCancel(context.Background())
	served := make(chan error, 1)
	helper := hostterm.NewServer(command.passwords, slog.New(slog.DiscardHandler))
	go func() { served <- helper.Serve(ctx, listener) }()
	t.Cleanup(func() { stop(); <-served })

	if err := command.on(ctx); err != nil {
		t.Fatal(err)
	}
	caller := hostterm.Caller{Actor: "admin", Client: "198.51.100.7"}
	opens := func(password string) error {
		_, err := command.client.Open(ctx, caller, "owner", password, 80, 24)
		return err
	}
	if err := opens(consolePassword); err != nil {
		t.Fatal(err)
	}

	// Without root nothing can be changed, only said.
	var said bytes.Buffer
	asService := command
	asService.out = &said
	if err := asService.follow(ctx, false, path, "a password from create-owner"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(said.String(), "still asks for the password of before") || !strings.Contains(said.String(), turnTerminalOn) {
		t.Fatalf("said %q", said.String())
	}
	if err := opens(consolePassword); err != nil {
		t.Fatal(err)
	}

	before, replaced := terminalFollows, "a password from create-owner"
	terminalFollows = func(database, password string) error { return command.follow(ctx, true, database, password) }
	readPasswordPair = func() (string, string, error) { return replaced, replaced, nil }
	t.Cleanup(func() { terminalFollows, readPasswordPair = before, defaultReadPasswordPair })
	if err := createOwner([]string{"-username", "admin", "-replace", "-sqlite-path", path}); err != nil {
		t.Fatal(err)
	}
	nothingOfRoot(t, path, uid)
	if err := opens(consolePassword); err == nil || !strings.Contains(err.Error(), "not the one the terminal knows") {
		t.Fatalf("the old password: %v", err)
	}
	if err := opens(replaced); err != nil {
		t.Fatal(err)
	}
	if _, err := command.client.End(ctx, caller); err != nil {
		t.Fatal(err)
	}
}
