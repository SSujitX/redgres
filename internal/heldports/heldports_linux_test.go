package heldports

import (
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// The console gets copies of what systemd goes on holding.
func TestWhatIsPassedIsAListenerOfItsOwn(t *testing.T) {
	root := open(t, "127.0.0.1:0")
	passed, err := root.(*net.TCPListener).File()
	if err != nil {
		t.Fatal(err)
	}
	other, err := net.Listen("unix", filepath.Join(t.TempDir(), "socket"))
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	unix, err := other.(*net.UnixListener).File()
	if err != nil {
		t.Fatal(err)
	}
	text, err := os.Create(filepath.Join(t.TempDir(), "file"))
	if err != nil {
		t.Fatal(err)
	}
	set := from([]*os.File{text, unix, passed})
	if len(set.held) != 1 {
		t.Fatalf("%d sockets are taken, not the one of TCP", len(set.held))
	}
	for _, file := range []*os.File{text, unix, passed} {
		if file.Close() == nil {
			t.Error("a file that was passed is still open, and every program that the console starts gets it")
		}
	}
	console, err := set.Listen("tcp", root.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	if err := console.Close(); err != nil {
		t.Fatal(err)
	}
	// The console stopped. The port is still taken, and a request waits.
	if thief, err := net.Listen("tcp", root.Addr().String()); err == nil {
		_ = thief.Close()
		t.Fatal("the port is free after the console closed its copy")
	}
	client, err := net.DialTimeout("tcp", root.Addr().String(), time.Second)
	if err != nil {
		t.Fatal(err)
	}
	_ = client.Close()
}
