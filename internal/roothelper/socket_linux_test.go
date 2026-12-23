package roothelper

import (
	"net"
	"os"
	"os/user"
	"path/filepath"
	"testing"
)

func TestListenerIsPrivateAndCallerIsChecked(t *testing.T) {
	path := filepath.Join(t.TempDir(), "helper.sock")
	listener, err := Listener(path)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm()&0o077 != 0 {
		t.Fatalf("mode = %v, want no access for others", info.Mode().Perm())
	}
	client, err := net.Dial("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	server, err := listener.AcceptUnix()
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()

	allowed := os.Getuid() == 0
	if me, err := user.Current(); err == nil && me.Username == serviceUser {
		allowed = true
	}
	if err := CheckCaller(server); (err == nil) != allowed {
		t.Fatalf("caller uid %d: err = %v, want allowed %v", os.Getuid(), err, allowed)
	}
}

func TestListenerWithoutSystemd(t *testing.T) {
	t.Setenv("LISTEN_PID", "1")
	t.Setenv("LISTEN_FDS", "1")
	if _, err := Listener(""); err == nil {
		t.Fatal("a socket meant for another process was taken")
	}
}
