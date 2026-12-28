package copystore

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"encoding/xml"
	"fmt"
	"io"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeS3 answers as an S3 storage does, over TLS. no is asked first: a code there is what
// the storage says instead.
type fakeS3 struct {
	t *testing.T
	sync.Mutex
	files   map[string][]byte
	uploads map[string]map[int][]byte
	names   map[string]string // of the uploads
	asked   []string
	no      func(r *http.Request, nth int) (status int, code string)
	page    int
}

func newFakeS3(t *testing.T) (*fakeS3, Place, Options) {
	t.Helper()
	fake := &fakeS3{t: t, files: map[string][]byte{}, uploads: map[string]map[int][]byte{}, names: map[string]string{}, page: 1000}
	server := httptest.NewUnstartedServer(fake)
	server.TLS = &tls.Config{MinVersion: tls.VersionTLS12}
	server.StartTLS()
	t.Cleanup(server.Close)
	place := Place{Kind: KindS3, Address: server.Listener.Addr().String(), Bucket: "shop-backups", Folder: "redgres", KeyID: "AKIA1", Secret: "topsecret"}
	return fake, place, Options{
		Allowed: []netip.Prefix{netip.MustParsePrefix("127.0.0.0/8")}, PartBytes: 1000,
		roots: server.Client().Transport.(*http.Transport).TLSClientConfig.RootCAs,
		pause: func(ctx context.Context, _ int) error { return ctx.Err() }, now: time.Now,
	}
}

func (f *fakeS3) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.Lock()
	defer f.Unlock()
	f.asked = append(f.asked, r.Method+" "+r.URL.RequestURI())
	body, err := io.ReadAll(r.Body)
	if err != nil {
		return
	}
	say := func(status int, code string) {
		w.WriteHeader(status)
		_, _ = fmt.Fprintf(w, `<?xml version="1.0" encoding="UTF-8"?><Error><Code>%s</Code><Message>of the provider</Message><Region>eu-central-1</Region></Error>`, code)
	}
	if f.no != nil {
		if status, code := f.no(r, len(f.asked)); status != 0 {
			if code == "" {
				w.WriteHeader(status)
				return
			}
			say(status, code)
			return
		}
	}
	sum := sha256.Sum256(body)
	if r.Header.Get("X-Amz-Content-Sha256") != hex.EncodeToString(sum[:]) || !strings.HasPrefix(r.Header.Get("Authorization"), "AWS4-HMAC-SHA256 Credential=AKIA1/") {
		say(403, "SignatureDoesNotMatch")
		return
	}
	at, _ := time.Parse("20060102T150405Z", r.Header.Get("X-Amz-Date"))
	if gap := time.Since(at); gap > 15*time.Minute || gap < -15*time.Minute {
		say(403, "RequestTimeTooSkewed")
		return
	}
	key, inBucket := strings.CutPrefix(r.URL.Path, "/shop-backups")
	key = strings.TrimPrefix(key, "/")
	query := r.URL.Query()
	switch {
	case !inBucket:
		say(404, "NoSuchBucket")
	case r.Method == "GET" && query.Has("uploads"):
		_, _ = fmt.Fprint(w, `<ListMultipartUploadsResult xmlns="http://s3.amazonaws.com/doc/2006-03-01/">`)
		for id, name := range f.names {
			_, _ = fmt.Fprintf(w, "<Upload><Key>%s</Key><UploadId>%s</UploadId></Upload>", name, id)
		}
		_, _ = fmt.Fprint(w, "</ListMultipartUploadsResult>")
	case r.Method == "GET" && key == "":
		var names []string
		for name := range f.files {
			if strings.HasPrefix(name, query.Get("prefix")) && name > query.Get("continuation-token") {
				names = append(names, name)
			}
		}
		slices.Sort(names)
		more := len(names) > f.page
		if more {
			names = names[:f.page]
		}
		_, _ = fmt.Fprintf(w, `<ListBucketResult xmlns="http://s3.amazonaws.com/doc/2006-03-01/"><IsTruncated>%t</IsTruncated>`, more)
		for _, name := range names {
			_, _ = fmt.Fprintf(w, "<Contents><Key>%s</Key><Size>%d</Size><LastModified>2026-12-28T02:41:00.000Z</LastModified></Contents>", name, len(f.files[name]))
		}
		if more {
			_, _ = fmt.Fprintf(w, "<NextContinuationToken>%s</NextContinuationToken>", names[len(names)-1])
		}
		_, _ = fmt.Fprint(w, "</ListBucketResult>")
	case r.Method == "POST" && query.Has("uploads"):
		id := "up+load/" + strconv.Itoa(len(f.names)+1)
		f.uploads[id], f.names[id] = map[int][]byte{}, key
		_, _ = fmt.Fprintf(w, "<InitiateMultipartUploadResult><UploadId>%s</UploadId></InitiateMultipartUploadResult>", id)
	case r.Method == "PUT" && query.Has("partNumber"):
		parts, ok := f.uploads[query.Get("uploadId")]
		if !ok {
			say(404, "NoSuchUpload")
			return
		}
		number, _ := strconv.Atoi(query.Get("partNumber"))
		parts[number] = body
		w.Header().Set("ETag", `"`+hex.EncodeToString(sum[:4])+`"`)
	case r.Method == "POST":
		parts, ok := f.uploads[query.Get("uploadId")]
		if !ok {
			say(404, "NoSuchUpload")
			return
		}
		var list struct {
			XMLName xml.Name       `xml:"CompleteMultipartUpload"`
			Parts   []finishedPart `xml:"Part"`
		}
		if err := xml.Unmarshal(body, &list); err != nil || len(list.Parts) != len(parts) {
			say(400, "InvalidPart")
			return
		}
		var whole []byte
		for i, part := range list.Parts {
			sum := sha256.Sum256(parts[i+1])
			if part.Number != i+1 || part.ETag != `"`+hex.EncodeToString(sum[:4])+`"` {
				say(400, "InvalidPart")
				return
			}
			whole = append(whole, parts[i+1]...)
		}
		f.files[key] = whole
		delete(f.uploads, query.Get("uploadId"))
		delete(f.names, query.Get("uploadId"))
		_, _ = fmt.Fprint(w, "<CompleteMultipartUploadResult></CompleteMultipartUploadResult>")
	case r.Method == "PUT":
		f.files[key] = body
	case r.Method == "DELETE" && query.Has("uploadId"):
		delete(f.uploads, query.Get("uploadId"))
		delete(f.names, query.Get("uploadId"))
		w.WriteHeader(204)
	case r.Method == "DELETE":
		delete(f.files, key)
		w.WriteHeader(204)
	default:
		data, ok := f.files[key]
		if !ok {
			say(404, "NoSuchKey")
			return
		}
		http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(data))
	}
}

func openPlace(t *testing.T, place Place, options Options) Store {
	t.Helper()
	store, err := Open(context.Background(), place.Tidy(), options)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	return store
}

func anything(size int) []byte {
	out := make([]byte, size)
	for i := range out {
		out[i] = byte(rand.IntN(256))
	}
	return out
}

func isAge(name string) bool { return strings.HasSuffix(name, ".age") }

// everyStore is what each kind of place has to do.
func everyStore(t *testing.T, store Store, part int) {
	t.Helper()
	ctx := context.Background()
	for name, size := range map[string]int{"empty.age": 0, "small.age": 17, "one part.age": part, "many.age": 3*part + 5} {
		name = strings.ReplaceAll(name, " ", "-")
		data := anything(size)
		if err := store.Put(ctx, name, int64(size), bytes.NewReader(data)); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		for _, from := range []int{0, size / 2} {
			file, err := store.Open(ctx, name, int64(from))
			if err != nil {
				t.Fatalf("%s from %d: %v", name, from, err)
			}
			got, err := io.ReadAll(file)
			if err = firstOf(err, file.Close()); err != nil || !bytes.Equal(got, data[from:]) {
				t.Fatalf("%s from %d: %d bytes, %v", name, from, len(got), err)
			}
		}
	}
	files, err := store.List(ctx, isAge)
	if err != nil || len(files) != 4 {
		t.Fatalf("%v, %v", files, err)
	}
	for _, file := range files {
		if file.Name == "many.age" && file.Size != int64(3*part+5) || file.At.IsZero() {
			t.Fatalf("%+v", file)
		}
	}
	// The same name once more takes the place of the first.
	if err := store.Put(ctx, "small.age", 3, strings.NewReader("new")); err != nil {
		t.Fatal(err)
	}
	if files, err = store.List(ctx, func(name string) bool { return name == "small.age" }); err != nil || len(files) != 1 || files[0].Size != 3 {
		t.Fatalf("%v, %v", files, err)
	}
	for range 2 { // what is gone already is no failure
		if err := store.Delete(ctx, "small.age"); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := store.Open(ctx, "small.age", 0); CodeOf(err) != NotThere {
		t.Fatalf("a deleted file: %v", err)
	}
	// A source that breaks off leaves nothing under the name.
	if err := store.Put(ctx, "broken.age", int64(2*part), bytes.NewReader(make([]byte, part+1))); err == nil || CodeOf(err) != "" {
		t.Fatalf("a source that is too short: %v", err)
	}
	if err := store.Clean(ctx, isAge); err != nil {
		t.Fatal(err)
	}
	if files, err = store.List(ctx, func(string) bool { return true }); err != nil || len(files) != 3 {
		t.Fatalf("%v, %v", files, err)
	}
}

func firstOf(errs ...error) error {
	for _, err := range errs {
		if err != nil {
			return err
		}
	}
	return nil
}

func TestS3(t *testing.T) {
	t.Parallel()
	fake, place, options := newFakeS3(t)
	fake.page = 2 // so that a list has several pages
	everyStore(t, openPlace(t, place, options), 1000)
	if len(fake.uploads) != 0 {
		t.Fatalf("parts were left behind: %v", fake.names)
	}
	for name := range fake.files {
		if !strings.HasPrefix(name, "redgres/") {
			t.Fatalf("%s is not in the folder", name)
		}
	}
}

func TestAPartIsSentAgain(t *testing.T) {
	t.Parallel()
	fake, place, options := newFakeS3(t)
	failed := map[string]int{}
	fake.no = func(r *http.Request, _ int) (int, string) {
		if failed[r.URL.String()]++; failed[r.URL.String()] < 3 {
			return []int{503, 500}[failed[r.URL.String()]-1], []string{"SlowDown", ""}[failed[r.URL.String()]-1]
		}
		return 0, ""
	}
	data := anything(2500)
	if err := openPlace(t, place, options).Put(context.Background(), "a.age", 2500, bytes.NewReader(data)); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(fake.files["redgres/a.age"], data) || len(fake.asked) != 5*3 {
		t.Fatalf("%d bytes after %d requests", len(fake.files["redgres/a.age"]), len(fake.asked))
	}
}

func TestNothingStaysOfAnUploadThatFailed(t *testing.T) {
	t.Parallel()
	fake, place, options := newFakeS3(t)
	fake.no = func(r *http.Request, _ int) (int, string) {
		if r.URL.Query().Get("partNumber") == "2" {
			return 500, "InternalError"
		}
		return 0, ""
	}
	store := openPlace(t, place, options)
	err := store.Put(context.Background(), "a.age", 2500, bytes.NewReader(make([]byte, 2500)))
	if CodeOf(err) != StorageFailed || len(fake.uploads) != 0 || len(fake.files) != 0 {
		t.Fatalf("%v, %v, %v", err, fake.uploads, fake.files)
	}
	if strings.Contains(err.Error(), "of the provider") || strings.Contains(err.Error(), "topsecret") {
		t.Fatalf("the error repeats what the storage wrote: %v", err)
	}
	// Broken off by us, for example when the server goes down: the parts go, too.
	fake.no = nil
	ctx, cancel := context.WithCancel(context.Background())
	if err := store.Put(ctx, "b.age", 2500, io.MultiReader(bytes.NewReader(make([]byte, 1500)), readFunc(func([]byte) (int, error) { cancel(); return 0, ctx.Err() }))); err == nil || len(fake.uploads) != 0 {
		t.Fatalf("%v, %v", err, fake.uploads)
	}
	// The same while the line is down: the program is stopped, and does not wait long.
	fake.no = func(r *http.Request, _ int) (int, string) {
		if r.Method == http.MethodDelete {
			return 503, "SlowDown"
		}
		return 0, ""
	}
	var waits time.Duration
	options.pause = func(ctx context.Context, _ int) error {
		until, _ := ctx.Deadline()
		waits = time.Until(until)
		return context.DeadlineExceeded
	}
	ctx, cancel = context.WithCancel(context.Background())
	if err := openPlace(t, place, options).Put(ctx, "d.age", 2500, readFunc(func([]byte) (int, error) { cancel(); return 0, ctx.Err() })); err == nil || waits <= 0 || waits > 10*time.Second {
		t.Fatalf("%v, it waits %s", err, waits)
	}
	fake.no = nil
	clear(fake.names)
	clear(fake.uploads)
	// What a power cut has left is found the next time, and only ours.
	fake.names["x"], fake.uploads["x"] = "redgres/c.age", map[int][]byte{1: nil}
	fake.names["y"], fake.uploads["y"] = "redgres/holiday.mov", map[int][]byte{1: nil}
	if err := store.Clean(context.Background(), isAge); err != nil || len(fake.uploads) != 1 || fake.uploads["y"] == nil {
		t.Fatalf("%v, %v", err, fake.uploads)
	}
}

type readFunc func([]byte) (int, error)

func (f readFunc) Read(p []byte) (int, error) { return f(p) }

// The answer to the last request can be lost although the file is complete.
func TestALostAnswerAtTheEnd(t *testing.T) {
	t.Parallel()
	fake, place, options := newFakeS3(t)
	data, lost := anything(2500), false
	fake.no = func(r *http.Request, _ int) (int, string) {
		if r.Method == "POST" && r.URL.Query().Has("uploadId") && !lost {
			lost = true
			fake.files["redgres/a.age"] = data
			clear(fake.uploads)
			clear(fake.names)
			return 504, ""
		}
		return 0, ""
	}
	if err := openPlace(t, place, options).Put(context.Background(), "a.age", 2500, bytes.NewReader(data)); err != nil {
		t.Fatal(err)
	}
}

func TestWhatS3Refuses(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		status       int
		code         string
		want, detail string
	}{
		"clock":                      {403, "RequestTimeTooSkewed", ClockWrong, ""},
		"unknown key":                {403, "InvalidAccessKeyId", KeyRefused, ""},
		"wrong secret":               {403, "SignatureDoesNotMatch", KeyRefused, ""},
		"no bucket":                  {404, "NoSuchBucket", BucketMissing, ""},
		"another region":             {400, "AuthorizationHeaderMalformed", WrongRegion, "eu-central-1"},
		"another region, redirected": {301, "PermanentRedirect", WrongRegion, "eu-central-1"},
		"no right":                   {403, "AccessDenied", WriteRefused, ""},
		"no right, without a word":   {403, "", WriteRefused, ""},
		"full":                       {507, "", NoRoom, ""},
		"a page of a website":        {405, "", NotAStorage, ""},
		"sent elsewhere":             {302, "", NotAStorage, ""},
		"busy":                       {503, "SlowDown", StorageFailed, ""},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			fake, place, options := newFakeS3(t)
			options.Quick = true
			fake.no = func(*http.Request, int) (int, string) { return test.status, test.code }
			err := openPlace(t, place, options).Put(context.Background(), "a.age", 3, strings.NewReader("abc"))
			var known *Error
			if known, _ = err.(*Error); known == nil || known.Code != test.want || known.Detail != test.detail || len(fake.asked) != 1 {
				t.Fatalf("got %#v after %d requests", err, len(fake.asked))
			}
		})
	}
	t.Run("the right to delete, to list and to read", func(t *testing.T) {
		t.Parallel()
		fake, place, options := newFakeS3(t)
		fake.no = func(*http.Request, int) (int, string) { return 403, "AccessDenied" }
		store := openPlace(t, place, options)
		if err := store.Delete(context.Background(), "a.age"); CodeOf(err) != DeleteRefused {
			t.Error(err)
		}
		if _, err := store.List(context.Background(), isAge); CodeOf(err) != ListRefused {
			t.Error(err)
		}
		if _, err := store.Open(context.Background(), "a.age", 0); CodeOf(err) != ReadRefused {
			t.Error(err)
		}
	})
	t.Run("a clock that is wrong here", func(t *testing.T) {
		t.Parallel()
		_, place, options := newFakeS3(t)
		options.now = func() time.Time { return time.Now().Add(-time.Hour) }
		if err := openPlace(t, place, options).Put(context.Background(), "a.age", 3, strings.NewReader("abc")); CodeOf(err) != ClockWrong {
			t.Fatal(err)
		}
	})
	t.Run("a certificate from nobody", func(t *testing.T) {
		t.Parallel()
		fake, place, options := newFakeS3(t)
		options.roots = nil
		if err := openPlace(t, place, options).Put(context.Background(), "a.age", 3, strings.NewReader("abc")); CodeOf(err) != Certificate || len(fake.asked) != 0 {
			t.Fatal(err)
		}
	})
	t.Run("a storage inside this server", func(t *testing.T) {
		t.Parallel()
		fake, place, options := newFakeS3(t)
		options.Allowed = nil
		if err := openPlace(t, place, options).Put(context.Background(), "a.age", 3, strings.NewReader("abc")); CodeOf(err) != AddressRefused || len(fake.asked) != 0 {
			t.Fatal(err)
		}
	})
	t.Run("nobody there", func(t *testing.T) {
		t.Parallel()
		_, place, options := newFakeS3(t)
		place.Address = "127.0.0.1:1"
		options.Quick = true
		if err := openPlace(t, place, options).Put(context.Background(), "a.age", 3, strings.NewReader("abc")); CodeOf(err) != NoConnection {
			t.Fatal(err)
		}
	})
}

func TestWhereTheBucketStands(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct{ address, bucket, host, base string }{
		"AWS":                      {"s3.eu-central-1.amazonaws.com", "shop", "shop.s3.eu-central-1.amazonaws.com", "/"},
		"AWS, a dot in the bucket": {"s3.eu-central-1.amazonaws.com", "shop.example", "s3.eu-central-1.amazonaws.com", "/shop.example/"},
		"typed with the bucket":    {"shop.fsn1.your-objectstorage.com", "shop", "shop.fsn1.your-objectstorage.com", "/"},
		"everybody else":           {"minio.example.com:9000", "shop", "minio.example.com:9000", "/shop/"},
		"the usual port":           {"s3.example.com:443", "shop", "s3.example.com", "/shop/"},
	} {
		s, err := newS3(Place{Kind: KindS3, Address: test.address, Bucket: test.bucket, KeyID: "a", Secret: "b"}, Options{})
		if err != nil || s.host != test.host || s.base != test.base {
			t.Errorf("%s: %v, %+v", name, err, s)
		}
	}
}
