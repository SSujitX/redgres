package pgaccess

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"
)

const testID = "0123456789abcdef0123456789abcdef"

func TestNormalizeSources(t *testing.T) {
	got, err := NormalizeSources([]string{" 203.0.113.7 ", "10.1.2.3/8", "", "2001:db8::1", "203.0.113.7/32", "::ffff:198.51.100.4", "0.0.0.0/0"})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"0.0.0.0/0", "10.0.0.0/8", "198.51.100.4/32", "203.0.113.7/32", "2001:db8::1/128"}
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

func TestSourcesThatLetInTheMostComeFirst(t *testing.T) {
	got, err := NormalizeSources([]string{"2001:db8:1111::6", "203.0.113.7", "2001:db8:1::/48", "10.2.0.0/16", "128.0.0.0/1", "10.1.0.0/16", "::/0"})
	want := []string{"::/0", "128.0.0.0/1", "10.1.0.0/16", "10.2.0.0/16", "2001:db8:1::/48", "203.0.113.7/32", "2001:db8:1111::6/128"}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, %v, want %v", got, err, want)
	}
}

func TestEveryAddress(t *testing.T) {
	for list, want := range map[string]bool{
		"0.0.0.0/0":                  true,
		"::/0":                       true,
		"203.0.113.7/32 128.0.0.0/1": true,
		"8.0.0.0/7":                  true,
		"2000::/3":                   true,
		"2a00::/15":                  true,
		"10.0.0.0/8 2001::/16 203.0.113.7/32 ::/16": false,
		"": false,
	} {
		if got := EveryAddress(strings.Fields(list)); got != want {
			t.Errorf("%s: %v", list, got)
		}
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
	for _, bad := range []string{"", "localhost", "127.0.0.1", "::1", "0.0.0.0", "fe80::1%eth0", "db_1.example.com", "db.example.com/x", "user@db.example.com", "db.example.com:5432", "300.1.1.1", "1.2.3", "-a.example.com", strings.Repeat("a", 64) + ".com",
		"255.255.255.255", "169.254.169.254", "fe80::1", "[2001:db8::1", "2001:db8::1]", "[[2001:db8::1]]", "[db.example.com]", "localhost.localdomain", "db.localhost."} {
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
	for name, body := range map[string]string{
		"cut":         "{",
		"empty":       "",
		"text":        "SECRET of another file",
		"wrong type":  `{"open":"SECRET"}`,
		"more behind": `{"open":true}` + "SECRET",
		"too long":    `{"open":true,"host":"` + strings.Repeat("SECRET", maxFileBytes/6) + `"}`,
	} {
		if err := os.WriteFile(result, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		if res, err := ReadResult(result); !errors.Is(err, ErrUnreadable) || strings.Contains(err.Error(), "SECRET") || res.Open {
			t.Errorf("%s: %+v, %v", name, res, err)
		}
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
	if raw, err := os.ReadFile(request); err != nil || !strings.HasPrefix(string(raw), `{"id":"`+testID+`","open":false,"at":"`) {
		t.Fatalf("closing request: %s, %v", raw, err)
	}
	if req, err := ReadRequest(request); err != nil || !req.Waits(time.Minute) {
		t.Fatalf("a new request does not wait: %+v, %v", req, err)
	}
	if left, _ := filepath.Glob(filepath.Join(dir, ".*")); len(left) != 0 {
		t.Fatalf("left behind: %v", left)
	}
}

func TestRequestWaitsOnlyForItsTime(t *testing.T) {
	for age, want := range map[time.Duration]bool{
		0:                         true,
		RequestLife - time.Minute: true,
		RequestLife + time.Second: false,
		-4 * time.Second:          true, // the clock was corrected
		-time.Hour:                false,
	} {
		if got := (Request{At: time.Now().Add(-age)}).Waits(RequestLife); got != want {
			t.Errorf("asked %v ago: %v", age, got)
		}
	}
	if (Request{}).Waits(RequestLife) {
		t.Error("a request without a time waits")
	}
}
