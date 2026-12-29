package httpapi

import (
	"bytes"
	"compress/gzip"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/fstest"
)

var longText = strings.Repeat("a line of the page that comes again and again\n", 200)

func staticAnswer(t *testing.T, handler http.Handler, method, path string, headers ...string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, nil)
	for i := 0; i < len(headers); i += 2 {
		req.Header.Add(headers[i], headers[i+1])
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}

func unpacked(t *testing.T, rec *httptest.ResponseRecorder) string {
	t.Helper()
	zip, err := gzip.NewReader(rec.Body)
	if err != nil {
		t.Fatal(err)
	}
	plain, err := io.ReadAll(zip)
	if err != nil {
		t.Fatal(err)
	}
	return string(plain)
}

func TestStaticFilesGoOutCompressed(t *testing.T) {
	assets := fstest.MapFS{"index.html": {Data: []byte("<!doctype html>" + longText)}}
	paths := map[string]string{"/": "no-store", "/redis/users": "no-store"}
	for _, name := range []string{"app.js", "app.css", "logo.svg", "data.json", "app.webmanifest", "licences.txt"} {
		assets["assets/"+name] = &fstest.MapFile{Data: []byte(longText)}
		paths["/assets/"+name] = "public, max-age=31536000, immutable"
	}
	srv, _ := testServer(t, assets)
	handler := srv.Handler()
	for path, cache := range paths {
		plain := staticAnswer(t, handler, http.MethodGet, path)
		if plain.Code != http.StatusOK || plain.Header().Get("Content-Encoding") != "" || plain.Header().Get("Vary") != "Accept-Encoding" || !strings.HasSuffix(plain.Body.String(), longText) {
			t.Fatalf("%s without gzip: %d %v", path, plain.Code, plain.Header())
		}
		packed := staticAnswer(t, handler, http.MethodGet, path, "Accept-Encoding", "gzip, deflate, br, zstd")
		head := packed.Header()
		if packed.Code != http.StatusOK || head.Get("Content-Encoding") != "gzip" || head.Get("Vary") != "Accept-Encoding" || head.Get("Cache-Control") != cache {
			t.Fatalf("%s: %d %v", path, packed.Code, head)
		}
		if head.Get("Content-Type") != plain.Header().Get("Content-Type") || head.Get("Content-Type") == "" {
			t.Fatalf("%s: type %q, plain %q", path, head.Get("Content-Type"), plain.Header().Get("Content-Type"))
		}
		if head.Get("Content-Length") != strconv.Itoa(packed.Body.Len()) || packed.Body.Len() >= plain.Body.Len()/2 {
			t.Fatalf("%s: Content-Length %s for %d bytes, plain %d", path, head.Get("Content-Length"), packed.Body.Len(), plain.Body.Len())
		}
		if head.Get("Content-Security-Policy") != wantCSP || head.Get("X-Content-Type-Options") != "nosniff" {
			t.Fatalf("%s lost a security header: %v", path, head)
		}
		only := staticAnswer(t, handler, http.MethodHead, path, "Accept-Encoding", "gzip")
		if only.Code != http.StatusOK || only.Body.Len() != 0 || only.Header().Get("Content-Length") != head.Get("Content-Length") || only.Header().Get("Content-Encoding") != "gzip" {
			t.Fatalf("HEAD %s: %d %v", path, only.Code, only.Header())
		}
		if unpacked(t, packed) != plain.Body.String() {
			t.Fatalf("%s is another file after unpacking", path)
		}
	}
}

func TestStaticFilesThatStayAsTheyAre(t *testing.T) {
	assets := fstest.MapFS{"index.html": {Data: []byte("<html></html>")}}
	for _, name := range []string{"font.woff2", "logo.png", "logo.webp", "logo.ico"} {
		assets["assets/"+name] = &fstest.MapFile{Data: []byte(longText)}
	}
	srv, _ := testServer(t, assets)
	handler := srv.Handler()
	for name := range assets {
		rec := staticAnswer(t, handler, http.MethodGet, "/"+name, "Accept-Encoding", "gzip")
		vary := ""
		if name == "index.html" { // too small to get smaller, but it could
			vary = "Accept-Encoding"
		}
		if rec.Code != http.StatusOK || rec.Header().Get("Content-Encoding") != "" || rec.Header().Get("Vary") != vary || rec.Body.String() != string(assets[name].Data) {
			t.Fatalf("%s: %d %v", name, rec.Code, rec.Header())
		}
	}
}

func TestStaticRangesAndConditionsGetThePlainFile(t *testing.T) {
	srv, _ := testServer(t, fstest.MapFS{"index.html": {Data: []byte(longText)}, "assets/app.js": {Data: []byte(longText)}})
	handler := srv.Handler()
	staticAnswer(t, handler, http.MethodGet, "/assets/app.js", "Accept-Encoding", "gzip")
	for _, test := range []struct {
		name, value string
		code        int
		body        string
	}{
		{"Range", "bytes=2-5", http.StatusPartialContent, longText[2:6]},
		{"Range", "bytes=999999-", http.StatusRequestedRangeNotSatisfiable, "invalid range: failed to overlap\n"},
		{"If-None-Match", `"x"`, http.StatusOK, longText},
		{"If-None-Match", "*", http.StatusNotModified, ""},
		{"If-Match", `"x"`, http.StatusPreconditionFailed, ""},
		{"If-Modified-Since", "Mon, 28 Dec 2026 00:00:00 GMT", http.StatusOK, longText},
	} {
		rec := staticAnswer(t, handler, http.MethodGet, "/assets/app.js", "Accept-Encoding", "gzip", test.name, test.value)
		if rec.Code != test.code || rec.Header().Get("Content-Encoding") != "" || rec.Header().Get("Vary") != "Accept-Encoding" || rec.Body.String() != test.body {
			t.Errorf("%s %s: %d %v", test.name, test.value, rec.Code, rec.Header())
		}
	}
}

func TestTakesGzip(t *testing.T) {
	for _, test := range []struct {
		lines []string
		want  bool
	}{
		{nil, false},
		{[]string{""}, false},
		{[]string{"gzip"}, true},
		{[]string{"GZip"}, true},
		{[]string{"x-gzip"}, true},
		{[]string{"gzip, deflate, br, zstd"}, true},
		{[]string{"br", "gzip"}, true},
		{[]string{"br"}, false},
		{[]string{"gzipped"}, false},
		{[]string{"identity"}, false},
		{[]string{"gzip;q=0"}, false},
		{[]string{"gzip; q=0.000"}, false},
		{[]string{"gzip ; Q = 0.5"}, true},
		{[]string{"gzip;q=0.001"}, true},
		{[]string{"*"}, true},
		{[]string{"br, *;q=0.1"}, true},
		{[]string{"*;q=0"}, false},
		{[]string{"gzip;q=0, *"}, false},
		{[]string{"*;q=0, gzip"}, true},
		{[]string{"identity;q=0.5, gzip"}, true},
		{[]string{"identity, gzip;q=0.5"}, false},
		{[]string{"identity;q=0, *"}, true},
		{[]string{"gzip;q=x"}, false},
		{[]string{"gzip;q=NaN"}, false},
		{[]string{"gzip;q=7"}, false},
		{[]string{"gzip;q=-1"}, false},
		{[]string{"gzip;level=1"}, false},
		{[]string{",, ;q=1, gzip,"}, true},
	} {
		if got := takesGzip(http.Header{"Accept-Encoding": test.lines}); got != test.want {
			t.Errorf("%q: %v", test.lines, got)
		}
	}
}

// Compressing a secret beside text that somebody else chose gives it away by its size.
func TestAnswersOfTheAPIAreNeverCompressed(t *testing.T) {
	srv, _ := testServer(t, fstest.MapFS{"index.html": {Data: []byte(longText)}})
	handler := srv.Handler()
	for _, path := range []string{"/api/v1/healthz", "/api/v1/session", "/api/v1/openapi.json", "/api/v1/nope", "/api/v1/app.js", "/.well-known/data.json", "/assets/missing.js", mcpPath} {
		rec := staticAnswer(t, handler, http.MethodGet, path, "Accept-Encoding", "gzip")
		if rec.Header().Get("Content-Encoding") != "" || bytes.HasPrefix(rec.Body.Bytes(), []byte{0x1f, 0x8b}) || !strings.Contains(rec.Header().Get("Content-Type"), "json") {
			t.Errorf("%s: %d %v", path, rec.Code, rec.Header())
		}
	}
}

// countingFS counts how many opened files were read, and not only looked at.
type countingFS struct {
	fs.FS
	read atomic.Int32
}

type countingFile struct {
	fs.File
	once sync.Once
	read *atomic.Int32
}

func (c *countingFS) Open(name string) (fs.File, error) {
	file, err := c.FS.Open(name)
	if err != nil {
		return nil, err
	}
	return &countingFile{File: file, read: &c.read}, nil
}

func (c *countingFile) Read(p []byte) (int, error) {
	c.once.Do(func() { c.read.Add(1) })
	return c.File.Read(p)
}

func (c *countingFile) Seek(offset int64, whence int) (int64, error) {
	return c.File.(io.Seeker).Seek(offset, whence)
}

func TestStaticFilesAreCompressedOnce(t *testing.T) {
	assets := &countingFS{FS: fstest.MapFS{"index.html": {Data: []byte("<!doctype html>" + longText)}, "assets/app.js": {Data: []byte(longText)}}}
	srv, _ := testServerFS(t, assets)
	handler := srv.Handler()
	var all sync.WaitGroup
	for i := range 64 {
		path, want := "/assets/app.js", longText
		if i%2 == 1 {
			path, want = "/some/page/"+strconv.Itoa(i), "<!doctype html>"+longText
		}
		all.Go(func() {
			req := httptest.NewRequest(http.MethodGet, path, nil)
			req.Header.Set("Accept-Encoding", "gzip")
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			zip, err := gzip.NewReader(rec.Body)
			if err != nil {
				t.Errorf("%s: %v", path, err)
				return
			}
			if got, err := io.ReadAll(zip); err != nil || string(got) != want {
				t.Errorf("%s: another file, %v", path, err)
			}
		})
	}
	all.Wait()
	if n := assets.read.Load(); n != 2 {
		t.Fatalf("%d files were read for two", n)
	}
	if n := len(srv.packed.files); n != 2 {
		t.Fatalf("%d files are kept", n)
	}
}

func TestDevelopmentDirectoryIsNotKept(t *testing.T) {
	dir := t.TempDir()
	srv, _ := testServerFS(t, os.DirFS(dir))
	srv.cfg.DevAssetDir = dir
	for _, text := range []string{longText, "changed " + longText} {
		if err := os.WriteFile(filepath.Join(dir, "index.html"), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		rec := staticAnswer(t, srv.Handler(), http.MethodGet, "/", "Accept-Encoding", "gzip")
		if rec.Header().Get("Content-Encoding") != "" || rec.Body.String() != text {
			t.Fatalf("%v, %d bytes", rec.Header(), rec.Body.Len())
		}
	}
}
