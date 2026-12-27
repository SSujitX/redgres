// Package copystoretest has the real places that scripts/copies-check.sh starts, for the
// tests of everything that sends or fetches a copy. Without them those tests are skipped.
package copystoretest

import (
	"io"
	"net"
	"os"
	"sync"
	"testing"
)

// LineName leads to this computer in the check, and stands in the certificate of the storage.
const LineName = "line.test"

// S3 is a storage with S3, with the empty buckets client-check and helper-check. Writer
// may do everything in them but delete.
type S3 struct{ Address, Region, KeyID, Secret, WriterID, WriterSecret string }

// SFTP is a server with SFTP. A public key in the file Keys may sign in as User. In the
// folder ReadOnly nobody can write.
type SFTP struct{ Address, User, Password, Keys, ReadOnly string }

func env(t testing.TB, name string) string {
	t.Helper()
	value := os.Getenv(name)
	if value == "" {
		t.Skip(name + " is not set: scripts/copies-check.sh does it")
	}
	return value
}

// RealS3 is the storage of the check.
func RealS3(t testing.TB) S3 {
	t.Helper()
	return S3{env(t, "REDGRES_TEST_S3_ADDRESS"), env(t, "REDGRES_TEST_S3_REGION"), env(t, "REDGRES_TEST_S3_KEY_ID"), env(t, "REDGRES_TEST_S3_SECRET"),
		env(t, "REDGRES_TEST_S3_WRITER_ID"), env(t, "REDGRES_TEST_S3_WRITER_SECRET")}
}

// RealSFTP is the server of the check.
func RealSFTP(t testing.TB) SFTP {
	t.Helper()
	return SFTP{env(t, "REDGRES_TEST_SFTP_ADDRESS"), env(t, "REDGRES_TEST_SFTP_USER"), env(t, "REDGRES_TEST_SFTP_PASSWORD"), env(t, "REDGRES_TEST_SFTP_KEYS"), "readonly"}
}

// Line stands between a test and a place, and breaks when the test wants it.
type Line struct {
	// Address is what to use in place of the address of the place.
	Address string

	to     string
	mu     sync.Mutex
	open   map[net.Conn]bool
	left   int64 // bytes in both ways before it breaks; below 0 it does not break
	stay   bool  // broken until Mend
	down   bool
	breaks int
}

// NewLine leads to an address until the test is over.
func NewLine(t testing.TB, to string) *Line {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	_, port, _ := net.SplitHostPort(listener.Addr().String())
	line := &Line{Address: net.JoinHostPort(LineName, port), to: to, open: map[net.Conn]bool{}, left: -1}
	t.Cleanup(func() {
		_ = listener.Close()
		line.BreakAfter(0, true)
		line.count(1)
	})
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			go line.lead(conn)
		}
	}()
	return line
}

// BreakAfter breaks every connection when so many bytes more have passed. With stay no new
// one comes about until Mend.
func (l *Line) BreakAfter(bytes int64, stay bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.left, l.stay = bytes, stay
}

// Mend lets new connections come about.
func (l *Line) Mend() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.down, l.left = false, -1
}

// Breaks says how often it broke.
func (l *Line) Breaks() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.breaks
}

func (l *Line) count(passed int) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.left < 0 {
		return
	}
	if l.left -= int64(passed); l.left >= 0 {
		return
	}
	l.left, l.down = -1, l.stay
	l.breaks++
	for conn := range l.open {
		_ = conn.Close()
	}
	clear(l.open)
}

// add keeps a connection, so that it can break.
func (l *Line) add(conn net.Conn) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if !l.down {
		l.open[conn] = true
	}
	return !l.down
}

func (l *Line) lead(from net.Conn) {
	defer from.Close()
	if !l.add(from) {
		return
	}
	to, err := net.Dial("tcp", l.to)
	if err != nil {
		return
	}
	defer to.Close()
	if !l.add(to) {
		return
	}
	go func() {
		defer from.Close()
		l.pass(from, to)
	}()
	l.pass(to, from)
}

func (l *Line) pass(to io.Writer, from io.Reader) {
	buffer := make([]byte, 32<<10)
	for {
		n, err := from.Read(buffer)
		if n > 0 {
			l.count(n)
			if _, err := to.Write(buffer[:n]); err != nil {
				return
			}
		}
		if err != nil {
			return
		}
	}
}
