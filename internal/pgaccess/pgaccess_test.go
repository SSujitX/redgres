package pgaccess

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
)

const testID = "0123456789abcdef0123456789abcdef"

func TestNormalizeSources(t *testing.T) {
	got, err := NormalizeSources([]string{" 203.0.113.7 ", "10.1.2.3/8", "", "2001:db8::1", "203.0.113.7/32", "::ffff:198.51.100.4", "0.0.0.0/0"})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"0.0.0.0/0", "10.0.0.0/8", "198.51.100.4/32", "2001:db8::1/128", "203.0.113.7/32"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	for _, bad := range []string{"203.0.113", "300.1.1.1", "203.0.113.7/33", "fe80::1%eth0", "::ffff:1.2.3.4/120", "db.example.com", "1.2.3.4 trust", "1.2.3.4\nhost all all all trust"} {
		if _, err := NormalizeSources([]string{bad}); !errors.Is(err, ErrInvalidSource) {
			t.Errorf("%q: %v", bad, err)
		}
	}
	if _, err := NormalizeSources([]string{" "}); !errors.Is(err, ErrNoSources) {
		t.Errorf("empty list: %v", err)
	}
	var many []string
	for i := range MaxSources + 1 {
		many = append(many, "10.0.0."+strconv.Itoa(i))
	}
	if _, err := NormalizeSources(many); !errors.Is(err, ErrTooManySources) {
		t.Errorf("long list: %v", err)
	}
}

func TestNormalizeHost(t *testing.T) {
	for in, want := range map[string]string{
		"DB.Example.com.":     "db.example.com",
		"203.0.113.7":         "203.0.113.7",
		"[2001:DB8::1]":       "2001:db8::1",
		"::ffff:203.0.113.7":  "203.0.113.7",
		"10.0.0.5":            "10.0.0.5",
		"xn--bcher-kva.co.uk": "xn--bcher-kva.co.uk",
	} {
		if got, err := NormalizeHost(in); err != nil || got != want {
			t.Errorf("%q: %q, %v", in, got, err)
		}
	}
	for _, bad := range []string{"", "localhost", "127.0.0.1", "::1", "0.0.0.0", "fe80::1%eth0", "db_1.example.com", "db.example.com/x", "user@db.example.com", "db.example.com:5432", "300.1.1.1", "1.2.3", "-a.example.com", strings.Repeat("a", 64) + ".com"} {
		if got, err := NormalizeHost(bad); !errors.Is(err, ErrInvalidHost) {
			t.Errorf("%q: %q, %v", bad, got, err)
		}
	}
}

func TestRequestAndResultFiles(t *testing.T) {
	dir := t.TempDir()
	result := filepath.Join(dir, "result")
	if res, err := ReadResult(result); err != nil || res.Open || res.ID != "" {
		t.Fatalf("no file: %+v, %v", res, err)
	}
	if err := WriteResult(result, Result{ID: testID, Open: true, Host: "db.example.com", Sources: []string{"0.0.0.0/0"}}); err != nil {
		t.Fatal(err)
	}
	if res, err := ReadResult(result); err != nil || !res.Open || res.Host != "db.example.com" {
		t.Fatalf("%+v, %v", res, err)
	}
	if err := os.WriteFile(result, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadResult(result); err == nil {
		t.Fatal("a broken result was taken for closed")
	}

	request := filepath.Join(dir, "request")
	if err := WriteRequest(request, Request{ID: "x", Open: false}); !errors.Is(err, ErrInvalidID) {
		t.Fatalf("invalid ID: %v", err)
	}
	if err := WriteRequest(request, Request{ID: testID, Open: true, Host: "db.example.com"}); !errors.Is(err, ErrNoSources) {
		t.Fatalf("no sources: %v", err)
	}
	if err := WriteRequest(request, Request{ID: testID, Host: "left over", Sources: []string{"nonsense"}}); err != nil {
		t.Fatal(err)
	}
	if raw, err := os.ReadFile(request); err != nil || string(raw) != `{"id":"`+testID+`","open":false}`+"\n" {
		t.Fatalf("closing request: %s, %v", raw, err)
	}
	if left, _ := filepath.Glob(filepath.Join(dir, ".*")); len(left) != 0 {
		t.Fatalf("left behind: %v", left)
	}
}
