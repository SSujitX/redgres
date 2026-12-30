package heldports

import (
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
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

// The console was away for a while. Whoever closed the page in that time does not get anything
// done any more, and who still waits is answered.
func TestARequestOfSomebodyWhoGaveUpIsNotCarriedOut(t *testing.T) {
	root := open(t, "127.0.0.1:0")
	passed, err := root.(*net.TCPListener).File()
	if err != nil {
		t.Fatal(err)
	}
	set := from([]*os.File{passed})
	ask := func(path string) net.Conn {
		client, err := net.DialTimeout("tcp", root.Addr().String(), time.Second)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(client, "POST "+path+" HTTP/1.1\r\nHost: x\r\nContent-Length: 0\r\nConnection: close\r\n\r\n"); err != nil {
			t.Fatal(err)
		}
		return client
	}
	_ = ask("/gave-up").Close()
	waits := ask("/waits")
	defer waits.Close()
	time.Sleep((waitedMillis + 200) * time.Millisecond)
	// This one closes its side at once, and still wants the answer.
	halves := ask("/closes-its-side")
	defer halves.Close()
	if err := halves.(*net.TCPConn).CloseWrite(); err != nil {
		t.Fatal(err)
	}

	console, err := set.Listen("tcp", root.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	carriedOut := make(chan string, 9)
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		carriedOut <- r.URL.Path
		_, _ = io.WriteString(w, "done")
	})}
	go func() { _ = server.Serve(console) }()
	defer server.Close()
	for _, client := range []net.Conn{waits, halves} {
		_ = client.SetReadDeadline(time.Now().Add(5 * time.Second))
		if answer, _ := io.ReadAll(client); !strings.HasSuffix(string(answer), "done") {
			t.Errorf("no answer, but %q", answer)
		}
	}
	close(carriedOut)
	for path := range carriedOut {
		if path == "/gave-up" {
			t.Error("a request is carried out, and nobody waits for it any more")
		}
	}
}
