package httpapi

import (
	"context"
	"errors"
	"net"
	"net/http"
	"testing"
)

// Whether everybody can reach the sign-in page is known only from an answer of Redgres or
// of what stands before it. The error page of a tunnel that is away is none.
func TestNobodyThereIsNoNewsAboutTheDoor(t *testing.T) {
	srv, handler, cookie, csrf, api := newHealthServer(t, days(80))
	if trouble, looked := srv.domainTrouble(); looked || trouble != (domainTrouble{}) {
		t.Fatalf("known before the first look: %+v", trouble)
	}
	away := doorTo(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { http.Error(w, "error code: 1033", 530) }))
	srv.door = away
	getHealth(t, handler, cookie)
	if trouble, looked := srv.domainTrouble(); !looked || trouble.DoorKnown || !trouble.TokenKnown || !trouble.CertificateKnown {
		t.Fatalf("nobody was at the door: %+v", trouble)
	}
	look := func(door *http.Client) domainTrouble {
		t.Helper()
		srv.door = door
		srv.domainWatch.forget()
		getHealth(t, handler, cookie)
		trouble, _ := srv.domainTrouble()
		return trouble
	}
	open := look(doorTo(t, srv.Handler()))
	if open.OpenSince.IsZero() || !open.DoorKnown {
		t.Fatalf("the open door was not found: %+v", open)
	}
	if got := look(away); got != open {
		t.Fatalf("the tunnel is away: %+v, was %+v", got, open)
	}
	if srv.domainWatch.last.complete() {
		t.Fatal("the next look is a day away")
	}

	// A disconnect that Cloudflare refuses leaves the console where it was, and nobody looks
	// at its door meanwhile.
	api.before = func(*http.Request) int { return http.StatusForbidden }
	if rec := serve(handler, authed(http.MethodDelete, "/api/v1/domain", cookie, csrf, "")); rec.Code != http.StatusForbidden {
		t.Fatalf("disconnect: %d %s", rec.Code, rec.Body.String())
	}
	if got := look(srv.door); !got.OpenSince.Equal(open.OpenSince) {
		t.Fatalf("a disconnect waits: %+v", got)
	}
}

func TestJudgeManualRecord(t *testing.T) {
	origin := net.ParseIP("203.0.113.10")
	for title, tc := range map[string]struct {
		addrs []string
		err   error
		want  string
	}{
		"points here":        {addrs: []string{"2001:db8::1", "203.0.113.10"}, want: "ok"},
		"points elsewhere":   {addrs: []string{"203.0.113.11"}, want: "mismatch"},
		"no such name":       {err: &net.DNSError{Err: "no such host", IsNotFound: true}, want: "missing"},
		"no address":         {want: "missing"},
		"no answer":          {err: &net.DNSError{Err: "i/o timeout", IsTimeout: true}, want: "unknown"},
		"server misbehaving": {err: &net.DNSError{Err: "server misbehaving", IsTemporary: true}, want: "unknown"},
		"too late":           {err: context.DeadlineExceeded, want: "unknown"},
		"something else":     {err: errors.New("canary"), want: "unknown"},
	} {
		if got := judgeManualRecord(tc.addrs, tc.err, origin); got != tc.want {
			t.Errorf("%s: %s, want %s", title, got, tc.want)
		}
	}
}
