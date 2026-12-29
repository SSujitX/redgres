package httpapi

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"encoding/hex"
	"io"
	"math/rand/v2"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"testing/fstest"
	"testing/synctest"
	"time"
)

func TestLongRequestOutlivesServerWriteTimeout(t *testing.T) {
	slow := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		time.Sleep(250 * time.Millisecond)
		_, _ = io.WriteString(w, "done")
	})
	get := func(t *testing.T, handler http.Handler) (string, error) {
		t.Helper()
		srv := httptest.NewUnstartedServer(handler)
		srv.Config.WriteTimeout = 50 * time.Millisecond
		srv.Start()
		defer srv.Close()
		resp, err := srv.Client().Get(srv.URL)
		if err != nil {
			return "", err
		}
		defer resp.Body.Close()
		body, err := io.ReadAll(resp.Body)
		return string(body), err
	}

	if body, err := get(t, slow); err == nil && body == "done" {
		t.Fatal("control: WriteTimeout did not cut the slow handler off")
	}
	s := &Server{}
	body, err := get(t, s.longRequest(slow))
	if err != nil || body != "done" {
		t.Fatalf("longRequest response = %q, %v", body, err)
	}
}

func TestLongRequestLimitStaysBelowCloudflareProxyTimeout(t *testing.T) {
	if longRequestWriteLimit >= 100*time.Second || longRequestWriteLimit <= 90*time.Second {
		t.Fatalf("longRequestWriteLimit = %s", longRequestWriteLimit)
	}
}

// oneLine is a listener for one connection that holds nothing back: a byte is sent when
// the visitor takes it.
type oneLine chan net.Conn

func (l oneLine) Accept() (net.Conn, error) {
	if conn, ok := <-l; ok {
		return conn, nil
	}
	return nil, net.ErrClosed
}

func (l oneLine) Close() error   { close(l); return nil }
func (l oneLine) Addr() net.Addr { return &net.TCPAddr{} }

// bigFile is still longer than WriteTimeout on the way at 7 KB/s when it is compressed.
var bigFile = func() string {
	raw := make([]byte, 300<<10)
	_, _ = rand.NewChaCha8([32]byte{}).Read(raw)
	return hex.EncodeToString(raw)
}()

// overOneLine gives visit a connection to the page, with the limits of the real servers and
// a clock that does not make the test wait. ended says when the server closed the connection.
func overOneLine(t *testing.T, visit func(t *testing.T, ask func(path, encoding string) *http.Response, ended <-chan time.Time)) {
	t.Helper()
	srv, _ := testServer(t, fstest.MapFS{
		"index.html": {Data: []byte(longText)}, "assets/app.js": {Data: []byte(bigFile)}, "assets/font.woff2": {Data: []byte(bigFile)},
	})
	handler := srv.Handler()
	synctest.Test(t, func(t *testing.T) {
		line, ended := make(oneLine, 1), make(chan time.Time, 1)
		server := &http.Server{Handler: handler, ReadTimeout: 15 * time.Second, WriteTimeout: 30 * time.Second, IdleTimeout: 60 * time.Second,
			ConnState: func(_ net.Conn, state http.ConnState) {
				if state == http.StateClosed {
					ended <- time.Now()
				}
			}}
		go func() { _ = server.Serve(line) }()
		defer server.Close()
		here, there := net.Pipe()
		defer here.Close()
		line <- there
		answers := bufio.NewReaderSize(here, 16) // or it takes a part of the body with the headers
		visit(t, func(path, encoding string) *http.Response {
			t.Helper()
			if _, err := io.WriteString(here, "GET "+path+" HTTP/1.1\r\nHost: 203.0.113.10:8989\r\nAccept-Encoding: "+encoding+"\r\n\r\n"); err != nil {
				t.Fatal(err)
			}
			res, err := http.ReadResponse(answers, nil)
			if err != nil {
				t.Fatal(err)
			}
			return res
		}, ended)
	})
}

// atPace takes so many bytes of the body in each second.
func atPace(body io.Reader, bytesPerSecond int64) ([]byte, error) {
	var got bytes.Buffer
	for {
		time.Sleep(time.Second)
		if _, err := io.CopyN(&got, body, bytesPerSecond); err == io.EOF {
			return got.Bytes(), nil
		} else if err != nil {
			return got.Bytes(), err
		}
	}
}

func TestASlowLineGetsTheWholePage(t *testing.T) {
	overOneLine(t, func(t *testing.T, ask func(path, encoding string) *http.Response, _ <-chan time.Time) {
		for _, file := range []struct{ path, encoding, sentAs string }{
			{"/assets/app.js", "gzip", "gzip"},
			{"/assets/app.js", "identity", ""},
			{"/assets/font.woff2", "gzip", ""},
			{"/assets/app.js", "gzip", "gzip"},
		} {
			start := time.Now()
			res := ask(file.path, file.encoding)
			got, err := atPace(res.Body, 7<<10)
			if err != nil || int64(len(got)) != res.ContentLength {
				t.Fatalf("%s: %d of %d bytes after %s, %v", file.path, len(got), res.ContentLength, time.Since(start), err)
			}
			if took := time.Since(start); took <= 30*time.Second {
				t.Fatalf("%s is too small for this test: %s", file.path, took)
			}
			if res.Header.Get("Content-Encoding") != file.sentAs {
				t.Fatalf("%s: %v", file.path, res.Header)
			}
			if file.sentAs == "gzip" {
				zip, err := gzip.NewReader(bytes.NewReader(got))
				if err != nil {
					t.Fatal(err)
				}
				if got, err = io.ReadAll(zip); err != nil {
					t.Fatal(err)
				}
			}
			if string(got) != bigFile {
				t.Fatalf("%s came as another file", file.path)
			}
		}
	})
}

func TestAVisitorCannotHoldAFileForEver(t *testing.T) {
	for name, test := range map[string]struct {
		path           string
		bytesPerSecond int64
		want           time.Duration
	}{
		"takes nothing":             {"/assets/app.js", 0, filePause},
		"takes a little at a time":  {"/assets/app.js", 200, fileLimit},
		"an answer that is no file": {"/api/v1/nope", 0, 30 * time.Second},
	} {
		t.Run(name, func(t *testing.T) {
			overOneLine(t, func(t *testing.T, ask func(path, encoding string) *http.Response, ended <-chan time.Time) {
				start := time.Now()
				res := ask(test.path, "gzip")
				if test.bytesPerSecond > 0 {
					if got, err := atPace(res.Body, test.bytesPerSecond); err == nil || int64(len(got)) >= res.ContentLength {
						t.Errorf("all of the %d bytes came", len(got))
					}
				}
				if took := (<-ended).Sub(start); took != test.want {
					t.Errorf("it ended after %s", took)
				}
			})
		})
	}
}
