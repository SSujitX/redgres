package tlsops

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

const testRequestID = "0123456789abcdef0123456789abcdef"

func writeResult(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "renewal.result")
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestReadRenewal(t *testing.T) {
	at := func(raw string) time.Time {
		parsed, err := time.Parse(time.RFC3339, raw)
		if err != nil {
			t.Fatal(err)
		}
		return parsed
	}
	got, ok := ReadRenewal(writeResult(t, "looked_at=2026-12-28T10:00:00Z\nanswer="+testRequestID+
		"\nuntil=2027-04-03T00:00:00Z\ncopy_failed=pgbouncer\nrenewal_at=2026-12-28T09:59:00Z\nrenewal_failed=rate_limited\nrenewal_retry_after=2026-12-29T00:00:00Z\ntrial_at=2026-12-27T00:00:00Z\n"))
	want := Renewal{
		LookedAt: at("2026-12-28T10:00:00Z"), Answer: testRequestID, Until: at("2027-04-03T00:00:00Z"), CopyFailed: CopyFailedPgBouncer,
		Renewed: Try{At: at("2026-12-28T09:59:00Z"), Failed: IssueFailureRateLimited, RetryAfter: at("2026-12-29T00:00:00Z")},
		Trial:   Try{At: at("2026-12-27T00:00:00Z")},
	}
	if !ok || got != want {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}

func TestReadRenewalTakesNothingElse(t *testing.T) {
	got, ok := ReadRenewal(writeResult(t, "looked_at=2026-12-28T10:00:00Z\nanswer=../../x\ncopy_failed=<b>\nuntil=soon\nrenewal_failed=raw certbot output\nother=1\nnoise\n"))
	want := Renewal{LookedAt: time.Date(2026, 12, 28, 10, 0, 0, 0, time.UTC), Renewed: Try{Failed: IssueFailureDependency}}
	if !ok || got != want {
		t.Fatalf("got %+v, want %+v", got, want)
	}
	for _, body := range []string{"", "until=2027-04-03T00:00:00Z\n", "looked_at=now\n"} {
		if got, ok := ReadRenewal(writeResult(t, body)); ok {
			t.Fatalf("%q counts as a look: %+v", body, got)
		}
	}
	if _, ok := ReadRenewal(filepath.Join(t.TempDir(), "none")); ok {
		t.Fatal("a missing file counts as a look")
	}
}

func TestRenewalFiles(t *testing.T) {
	result, running := RenewalFiles(filepath.Join("state", "issue.result"))
	if result != filepath.Join("state", "renewal.result") || running != filepath.Join("state", "renewal.running") {
		t.Fatalf("%q %q", result, running)
	}
	if result, running := RenewalFiles(" "); result != "" || running != "" {
		t.Fatalf("%q %q", result, running)
	}
}

func TestRequestsForTheRootJob(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tls-issue.request")
	read := func() string {
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return string(raw)
	}
	if err := WriteRenewRequest(path, testRequestID, []string{"DB.example.com", "rs.example.com"}); err != nil {
		t.Fatal(err)
	}
	if got := read(); got != "renew\n"+testRequestID+"\ndb.example.com\nrs.example.com\n" {
		t.Fatalf("%q", got)
	}
	if err := WriteNewTokenRequest(path, testRequestID); err != nil {
		t.Fatal(err)
	}
	if got := read(); got != "new_token\n"+testRequestID+"\n" {
		t.Fatalf("%q", got)
	}
	for name, err := range map[string]error{
		"no path":        WriteNewTokenRequest(" ", testRequestID),
		"short id":       WriteNewTokenRequest(path, "0123"),
		"id in capitals": WriteNewTokenRequest(path, "0123456789ABCDEF0123456789ABCDEF"),
		"one host":       WriteRenewRequest(path, testRequestID, []string{"db.example.com"}),
		"no host name":   WriteRenewRequest(path, testRequestID, []string{"db.example.com", "rs\nnew_token"}),
	} {
		if err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if got := read(); got != "new_token\n"+testRequestID+"\n" {
		t.Fatalf("a refused request changed the file: %q", got)
	}
}
