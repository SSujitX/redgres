package httpapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
)

// from is a request of a program of this server, as ConnContext and withVisitor hand it on.
func (f *signInFixture) from(uid uint32, headers ...string) *http.Request {
	req := httptest.NewRequest("GET", "/api/v1/session", nil)
	req.RemoteAddr = "127.0.0.1:12345"
	for _, value := range headers {
		req.Header.Add("CF-Connecting-IP", value)
	}
	ctx := context.WithValue(req.Context(), ctxPeer{}, peerAccount(func() (uint32, bool) { return uid, true }))
	return req.WithContext(context.WithValue(ctx, ctxVisitor{}, f.srv.visitorOf(req.WithContext(ctx))))
}

func TestWhoMayNameAVisitor(t *testing.T) {
	const visitor = "203.0.113.9"
	for name, tc := range map[string]struct {
		uid      uint32
		proxy    string
		provider string
		headers  []string
		ip       string
		counted  string
		root     bool
	}{
		"a website of this server":          {uid: 33, headers: []string{visitor}, ip: "127.0.0.1", counted: "127.0.0.1 account 33"},
		"a website, and a domain by hand":   {uid: 33, provider: "manual", headers: []string{visitor}, ip: "127.0.0.1", counted: "127.0.0.1 account 33"},
		"the proxy of the settings":         {uid: 33, proxy: "33", headers: []string{visitor}, ip: visitor, counted: visitor},
		"the proxy without the header":      {uid: 33, proxy: "33", ip: "127.0.0.1", counted: "127.0.0.1 account 33"},
		"the proxy with two headers":        {uid: 33, proxy: "33", headers: []string{visitor, "198.51.100.1"}, ip: "127.0.0.1", counted: "127.0.0.1 account 33"},
		"the proxy with something else":     {uid: 33, proxy: "33", headers: []string{"no address"}, ip: "127.0.0.1", counted: "127.0.0.1 account 33"},
		"another one than the proxy":        {uid: 34, proxy: "33", headers: []string{visitor}, ip: "127.0.0.1", counted: "127.0.0.1 account 34"},
		"an account that is not there":      {uid: 0, proxy: "no-such-account", headers: []string{visitor}, ip: "127.0.0.1", counted: "127.0.0.1 account 0", root: true},
		"root, and a domain by hand":        {uid: 0, provider: "manual", headers: []string{visitor}, ip: visitor, counted: visitor},
		"root, and the tunnel of Redgres":   {uid: 0, provider: "cloudflare", headers: []string{visitor}, ip: "127.0.0.1", counted: "127.0.0.1 account 0", root: true},
		"root through SSH":                  {uid: 0, ip: "127.0.0.1", counted: "127.0.0.1 account 0", root: true},
		"root by hand, and SSH beside that": {uid: 0, provider: "manual", ip: "127.0.0.1", counted: "127.0.0.1 account 0", root: true},
	} {
		t.Run(name, func(t *testing.T) {
			f := newSignInFixture(t)
			f.srv.forwards = f.srv.forwardsOthers
			f.srv.cfg.ProxyAccount = tc.proxy
			if tc.provider != "" {
				if err := (domainStore{f.srv.db}).Save(t.Context(), deployment{DNSProvider: tc.provider, Hostname: "console.example.com"}); err != nil {
					t.Fatal(err)
				}
			}
			got := visitorFrom(f.from(tc.uid, tc.headers...))
			if got.ip() != tc.ip || got.counted() != tc.counted || got.root() != tc.root {
				t.Fatalf("got %q, counted as %q, root %v", got.ip(), got.counted(), got.root())
			}
		})
	}
}

// What another computer says about itself does not count, whoever may name visitors here.
func TestAnotherComputerNamesNobody(t *testing.T) {
	f := newSignInFixture(t)
	req := httptest.NewRequest("GET", "/api/v1/session", nil)
	req.RemoteAddr = "198.51.100.7:4711"
	req.Header.Set("CF-Connecting-IP", "127.0.0.1")
	if got := f.srv.visitorOf(req); got.ip() != "198.51.100.7" || got.counted() != "198.51.100.7" || got.root() {
		t.Fatalf("got %q, counted as %q, root %v", got.ip(), got.counted(), got.root())
	}
}

// A website on this server that guesses is one account. The owner who comes through SSH is
// another one, and both come from 127.0.0.1.
func TestAWebsiteDoesNotLockOutTheOwnerBehindSSH(t *testing.T) {
	f := newSignInFixture(t)
	f.srv.forwards = f.srv.forwardsOthers
	try := func(uid uint32, password string) int {
		body := `{"username":"admin","password":` + strconv.Quote(password) + `}`
		req := httptest.NewRequest("POST", "/api/v1/auth/login", strings.NewReader(body))
		req.RemoteAddr, req.Host = "127.0.0.1:12345", "127.0.0.1:8790"
		req.Header.Set("Origin", "http://127.0.0.1:8790")
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("CF-Connecting-IP", "203.0.113.9")
		req = req.WithContext(context.WithValue(req.Context(), ctxPeer{}, peerAccount(func() (uint32, bool) { return uid, true })))
		rec := httptest.NewRecorder()
		f.h.ServeHTTP(rec, req)
		return rec.Code
	}
	for range 5 {
		if got := try(33, "a wrong password"); got != http.StatusUnauthorized {
			t.Fatalf("a wrong password: %d", got)
		}
	}
	if got := try(33, ownerPassword); got != http.StatusTooManyRequests {
		t.Fatalf("the website may go on: %d", got)
	}
	if got := try(1000, ownerPassword); got != http.StatusOK {
		t.Fatalf("the owner: %d", got)
	}
	var address string
	if err := f.srv.db.QueryRow(`SELECT client_ip FROM audit_events WHERE action = 'owner.login' AND outcome = 'failure' LIMIT 1`).Scan(&address); err != nil || address != "127.0.0.1" {
		t.Fatalf("the audit log says %q, %v", address, err)
	}
}
