package copystore

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"errors"
	"io"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

// sftpServer is a server of the test with a folder of its own. It takes the password
// "topsecret" and the public keys in keys.
type sftpServer struct {
	folder string
	keys   []string
	config *ssh.ServerConfig
	files  func(channel io.ReadWriteCloser) // instead of the usual files
	mu     sync.Mutex                       // for a test that changes one of these while it answers
}

func (s *sftpServer) change(change func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	change()
}

func newSFTPServer(t *testing.T) (*sftpServer, Place, Options) {
	t.Helper()
	server := &sftpServer{folder: t.TempDir()}
	server.config = &ssh.ServerConfig{
		PasswordCallback: func(who ssh.ConnMetadata, password []byte) (*ssh.Permissions, error) {
			if who.User() == "backup" && string(password) == "topsecret" {
				return nil, nil
			}
			return nil, errors.New("no")
		},
		PublicKeyCallback: func(who ssh.ConnMetadata, key ssh.PublicKey) (*ssh.Permissions, error) {
			server.mu.Lock()
			defer server.mu.Unlock()
			for _, one := range server.keys {
				if known, err := parseHostKey(one); err == nil && who.User() == "backup" && bytes.Equal(known.Marshal(), key.Marshal()) {
					return nil, nil
				}
			}
			return nil, errors.New("no")
		},
	}
	// Two keys, as a server has them: the pinned one has to be asked for.
	private, public, err := NewKey("host")
	if err != nil {
		t.Fatal(err)
	}
	first, err := ssh.ParsePrivateKey(private)
	if err != nil {
		t.Fatal(err)
	}
	other, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	second, err := ssh.NewSignerFromKey(other)
	if err != nil {
		t.Fatal(err)
	}
	server.config.AddHostKey(second)
	server.config.AddHostKey(first)

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			go server.serve(conn)
		}
	}()
	place := Place{Kind: KindSFTP, Address: listener.Addr().String(), User: "backup", SignIn: SignInPassword, Secret: "topsecret", HostKey: strings.TrimSuffix(public, " host")}
	return server, place, Options{Allowed: []netip.Prefix{netip.MustParsePrefix("127.0.0.0/8")}, Quick: true}
}

func (s *sftpServer) serve(raw net.Conn) {
	defer raw.Close()
	s.mu.Lock()
	config, instead := *s.config, s.files
	s.mu.Unlock()
	conn, channels, requests, err := ssh.NewServerConn(raw, &config)
	if err != nil {
		return
	}
	defer conn.Close()
	go ssh.DiscardRequests(requests)
	for one := range channels {
		if one.ChannelType() != "session" {
			_ = one.Reject(ssh.UnknownChannelType, "no")
			continue
		}
		channel, asked, err := one.Accept()
		if err != nil {
			return
		}
		go func() {
			for request := range asked {
				_ = request.Reply(request.Type == "subsystem" && strings.HasSuffix(string(request.Payload), "sftp"), nil)
			}
		}()
		if instead != nil {
			instead(channel)
			continue
		}
		files, err := sftp.NewServer(channel, sftp.WithServerWorkingDirectory(s.folder))
		if err != nil {
			return
		}
		_ = files.Serve()
		_ = channel.Close()
	}
}

func TestSFTP(t *testing.T) {
	t.Parallel()
	server, place, options := newSFTPServer(t)
	place.Folder = "copies/of the shop"
	place.Folder = strings.ReplaceAll(place.Folder, " ", "-")
	everyStore(t, openPlace(t, place, options), 200_000)
	entries, err := os.ReadDir(filepath.Join(server.folder, "copies", "of-the-shop"))
	if err != nil || len(entries) != 3 {
		t.Fatalf("%v, %v", entries, err)
	}
}

func TestSFTPWithAKey(t *testing.T) {
	t.Parallel()
	server, place, options := newSFTPServer(t)
	private, public, err := NewKey("redgres")
	if err != nil {
		t.Fatal(err)
	}
	place.SignIn, place.Secret, place.PrivateKey = SignInKey, "", private
	if _, err := Open(context.Background(), place, options); CodeOf(err) != KeyRefused {
		t.Fatalf("a key that the server does not know: %v", err)
	}
	if !strings.HasPrefix(public, "ssh-ed25519 ") || !strings.HasSuffix(public, " redgres") || strings.Contains(public, "\n") {
		t.Fatalf("%q", public)
	}
	if again, err := PublicKey(private, "redgres"); err != nil || again != public {
		t.Fatalf("%q, %v", again, err)
	}
	server.change(func() { server.keys = []string{public} })
	if err := openPlace(t, place, options).Put(context.Background(), "a.age", 3, strings.NewReader("abc")); err != nil {
		t.Fatal(err)
	}
}

// Nothing secret goes to a server before somebody has said that it is the right one.
func TestTheKeyOfTheServer(t *testing.T) {
	t.Parallel()
	server, place, options := newSFTPServer(t)
	var signedIn atomic.Bool
	server.change(func() {
		server.config.PasswordCallback = func(ssh.ConnMetadata, []byte) (*ssh.Permissions, error) { signedIn.Store(true); return nil, nil }
	})
	right := place.HostKey

	place.HostKey = ""
	_, err := Open(context.Background(), place, options)
	var known *Error
	if !errors.As(err, &known) || known.Code != HostKeyNew || known.Detail != right || !strings.HasPrefix(Fingerprint(known.Detail), "SHA256:") {
		t.Fatalf("got %v", err)
	}
	place.HostKey = testHostKey(t)
	if _, err = Open(context.Background(), place, options); !errors.As(err, &known) || known.Code != HostKeyChanged || known.Detail != right {
		t.Fatalf("got %v", err)
	}
	if signedIn.Load() {
		t.Fatal("the password went to a server that nobody has accepted")
	}
	place.HostKey = right
	if store := openPlace(t, place, options); store == nil || !signedIn.Load() {
		t.Fatal("the right one was not taken")
	}
}

func TestWhatSFTPRefuses(t *testing.T) {
	t.Parallel()
	t.Run("a wrong password", func(t *testing.T) {
		t.Parallel()
		_, place, options := newSFTPServer(t)
		place.Secret = "wrong"
		if _, err := Open(context.Background(), place, options); CodeOf(err) != KeyRefused || strings.Contains(err.Error(), "wrong") {
			t.Fatal(err)
		}
	})
	t.Run("no files behind it", func(t *testing.T) {
		t.Parallel()
		server, place, options := newSFTPServer(t)
		server.change(func() { server.files = func(channel io.ReadWriteCloser) { _ = channel.Close() } })
		if _, err := Open(context.Background(), place, options); CodeOf(err) != NotAStorage {
			t.Fatal(err)
		}
	})
	t.Run("a server that is no SSH", func(t *testing.T) {
		t.Parallel()
		_, place, options := newSFTPServer(t)
		listener, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		defer listener.Close()
		go func() {
			if conn, err := listener.Accept(); err == nil {
				_, _ = io.WriteString(conn, strings.Repeat("HTTP/1.1 400 Bad Request ", 40)+"\r\n\r\n")
				_ = conn.Close()
			}
		}()
		place.Address = listener.Addr().String()
		if _, err := Open(context.Background(), place, options); CodeOf(err) != NotAStorage && CodeOf(err) != HungUp {
			t.Fatal(err)
		}
	})
	t.Run("a server that has seen too many wrong tries", func(t *testing.T) {
		t.Parallel()
		_, place, options := newSFTPServer(t)
		listener, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		defer listener.Close()
		go func() {
			for conn, err := listener.Accept(); err == nil; conn, err = listener.Accept() {
				_, _ = io.WriteString(conn, "Not allowed at this time\r\n")
				_ = conn.Close()
			}
		}()
		place.Address = listener.Addr().String()
		_, err = Open(context.Background(), place, options)
		var known *Error
		if !errors.As(err, &known) || known.Code != HungUp || !known.Soon {
			t.Fatal(err)
		}
	})
	t.Run("a file where the folder should be", func(t *testing.T) {
		t.Parallel()
		server, place, options := newSFTPServer(t)
		if err := os.WriteFile(filepath.Join(server.folder, "copies"), nil, 0o600); err != nil {
			t.Fatal(err)
		}
		place.Folder = "copies"
		if err := openPlace(t, place, options).Put(context.Background(), "a.age", 1, strings.NewReader("a")); CodeOf(err) != FolderMissing {
			t.Fatal(err)
		}
	})
	t.Run("a server inside this network", func(t *testing.T) {
		t.Parallel()
		_, place, options := newSFTPServer(t)
		options.Allowed = nil
		if _, err := Open(context.Background(), place, options); CodeOf(err) != AddressRefused {
			t.Fatal(err)
		}
	})
}

// The library knows no context, so the end of one has to close the connection.
func TestSFTPEndsWhenItIsToldTo(t *testing.T) {
	t.Parallel()
	server, place, options := newSFTPServer(t)
	store := openPlace(t, place, options)
	if err := store.Put(context.Background(), "a.age", 3, strings.NewReader("abc")); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	other, err := Open(ctx, place, options)
	if err != nil {
		t.Fatal(err)
	}
	ended := make(chan error, 1)
	reader, writer := io.Pipe()
	go func() { ended <- other.Put(ctx, "b.age", 1<<30, reader) }()
	if _, err := writer.Write(make([]byte, 100_000)); err != nil {
		t.Fatal(err)
	}
	cancel()
	_ = writer.CloseWithError(context.Canceled)
	select {
	case err := <-ended:
		if err == nil {
			t.Fatal("it says that all of it arrived")
		}
	case <-time.After(30 * time.Second):
		t.Fatal("it goes on")
	}
	_ = other.Close()
	// Nobody may come to this place again to clean up, so it has done that itself.
	if entries, err := os.ReadDir(server.folder); err != nil || len(entries) != 1 || entries[0].Name() != "a.age" {
		t.Fatalf("%v, %v", entries, err)
	}
	if err := store.Clean(context.Background(), isAge); err != nil {
		t.Fatal(err)
	}
}

// stuck is a server that takes some bytes and then reads no more.
type stuck struct {
	io.ReadWriteCloser
	left  int
	until <-chan struct{}
}

func (s *stuck) Read(p []byte) (int, error) {
	if s.left <= 0 {
		<-s.until
		return 0, io.EOF
	}
	n, err := s.ReadWriteCloser.Read(p[:min(len(p), s.left)])
	s.left -= n
	return n, err
}

// Taking away what is half there needs an answer, and a server that gives none may not keep
// the helper from ending.
func TestSFTPEndsWithoutAnAnswer(t *testing.T) {
	t.Parallel()
	server, place, options := newSFTPServer(t)
	until := make(chan struct{})
	defer close(until)
	server.change(func() {
		server.files = func(channel io.ReadWriteCloser) {
			if files, err := sftp.NewServer(&stuck{channel, 200_000, until}, sftp.WithServerWorkingDirectory(server.folder)); err == nil {
				_ = files.Serve()
			}
		}
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	store, err := Open(ctx, place, options)
	if err != nil {
		t.Fatal(err)
	}
	ended := make(chan error, 1)
	reader, writer := io.Pipe()
	defer reader.Close()
	go func() { ended <- store.Put(ctx, "b.age", 1<<30, reader) }()
	if _, err := writer.Write(make([]byte, 300_000)); err != nil {
		t.Fatal(err)
	}
	cancel()
	_ = writer.CloseWithError(context.Canceled)
	select {
	case err := <-ended:
		if err == nil {
			t.Fatal("it says that all of it arrived")
		}
	case <-time.After(2 * stopTime):
		t.Fatal("it goes on")
	}
	_ = store.Close()
}
