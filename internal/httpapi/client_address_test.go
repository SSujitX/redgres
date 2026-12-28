package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/SSujitX/redgres/internal/auth"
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
		"a visitor with IPv6":               {uid: 33, proxy: "33", headers: []string{"2001:db8:1:2::9"}, ip: "2001:db8:1:2::9", counted: "2001:db8:1:2::/64"},
		"another one than the proxy":        {uid: 34, proxy: "33", headers: []string{visitor}, ip: "127.0.0.1", counted: "127.0.0.1 account 34"},
		"an account that is not there":      {uid: 0, proxy: "no-such-account", headers: []string{visitor}, ip: "127.0.0.1", counted: "127.0.0.1 account 0"},
		"root, and a domain by hand":        {uid: 0, provider: "manual", headers: []string{visitor}, ip: visitor, counted: visitor},
		"root, and the tunnel of Redgres":   {uid: 0, provider: "cloudflare", headers: []string{visitor}, ip: "127.0.0.1", counted: "127.0.0.1 account 0"},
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

// The owner who comes through SSH, and not as root, does not wait for a crowd on the internet.
// Programs here that guess under many accounts are a crowd of their own.
func TestACrowdOutsideDoesNotHoldSSH(t *testing.T) {
	f := newSignInFixture(t)
	f.srv.forwards = f.srv.forwardsOthers
	f.crowd()
	for n := range maxWaiting {
		if _, ok := f.srv.signIns.takePlace(strconv.Itoa(n)); !ok {
			t.Fatalf("no place for number %d", n+1)
		}
	}
	try := func(uid uint32) int {
		req := httptest.NewRequest("POST", "/api/v1/auth/login", strings.NewReader(`{"username":"admin","password":"`+ownerPassword+`"}`))
		req.RemoteAddr, req.Host = "127.0.0.1:12345", "127.0.0.1:8790"
		req.Header.Set("Origin", "http://127.0.0.1:8790")
		req.Header.Set("Content-Type", "application/json")
		req = req.WithContext(context.WithValue(req.Context(), ctxPeer{}, peerAccount(func() (uint32, bool) { return uid, true })))
		rec := httptest.NewRecorder()
		f.h.ServeHTTP(rec, req)
		return rec.Code
	}
	if got := try(1000); got != http.StatusOK {
		t.Fatalf("the owner through SSH: %d", got)
	}
	for n := range auth.ManyFailures {
		if err := (auth.AttemptStore{DB: f.srv.db}).ReserveFailure("admin", fmt.Sprintf("127.0.0.1 account %d", 5000+n), time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	if got := try(1001); got != http.StatusTooManyRequests {
		t.Fatalf("one more account of this server: %d", got)
	}
}

// All of 127.0.0.0/8 is this server, and a program may call from any of it. One account is
// one, from wherever it calls.
func TestAProgramHereIsOneWhateverAddressItTakes(t *testing.T) {
	for _, uid := range []uint32{33, 0} {
		f := newSignInFixture(t)
		f.srv.forwards = f.srv.forwardsOthers
		try := func(from string) int {
			req := httptest.NewRequest("POST", "/api/v1/auth/login", strings.NewReader(`{"username":"admin","password":"a wrong password"}`))
			req.RemoteAddr, req.Host = from+":12345", "127.0.0.1:8790"
			req.Header.Set("Origin", "http://127.0.0.1:8790")
			req.Header.Set("Content-Type", "application/json")
			req = req.WithContext(context.WithValue(req.Context(), ctxPeer{}, peerAccount(func() (uint32, bool) { return uid, true })))
			rec := httptest.NewRecorder()
			f.h.ServeHTTP(rec, req)
			return rec.Code
		}
		for n := range 5 {
			if got := try("127.0.7." + strconv.Itoa(n+2)); got != http.StatusUnauthorized {
				t.Fatalf("account %d, try %d: %d", uid, n+1, got)
			}
		}
		if got := try("127.99.0.1"); got != http.StatusTooManyRequests {
			t.Fatalf("account %d goes on from another address: %d", uid, got)
		}
	}

	// The same where the password is changed, and for API keys that do not exist.
	f := newKeyFixture(t)
	cookie, csrf := login(t, f.h)
	for n := range 6 {
		req := authed("POST", "/api/v1/auth/password", cookie, csrf, `{"current_password":"a wrong password","new_password":"another-owner-secret"}`)
		req.RemoteAddr = "127.0.7." + strconv.Itoa(n+2) + ":12345"
		if rec := f.send(req); (rec.Code == http.StatusTooManyRequests) != (n == 5) {
			t.Fatalf("change the password, try %d: %d %s", n+1, rec.Code, rec.Body)
		}
	}
	for n := range keyFailLimit + 1 {
		req := keyRequest("GET", "/api/v1/status", "rgk_"+strings.Repeat("A", 43), "")
		req.RemoteAddr = "127.0.7." + strconv.Itoa(n+2) + ":12345"
		if rec := f.send(req); (rec.Code == http.StatusTooManyRequests) != (n == keyFailLimit) {
			t.Fatalf("wrong key, try %d: %d %s", n+1, rec.Code, rec.Body)
		}
	}
}

// A tunnel that the owner set up runs as root, and whether it may name visitors stands in the
// control state. That has one connection, and these two ask for the address while they write.
func TestATunnelByHandDoesNotWaitForItself(t *testing.T) {
	through := func(req *http.Request) *http.Request {
		req.Host, req.RemoteAddr = "console.example.com", "127.0.0.1:12345"
		req.Header.Set("CF-Connecting-IP", "203.0.113.9")
		ctx, cancel := context.WithTimeout(req.Context(), 5*time.Second)
		t.Cleanup(cancel)
		return req.WithContext(context.WithValue(ctx, ctxPeer{}, peerAccount(func() (uint32, bool) { return 0, true })))
	}
	byHand := deployment{DNSProvider: "manual", Hostname: "console.example.com", ConsoleHostname: "console.example.com"}

	f := newBackupsFixture(t)
	f.add(testSet{id: setA, at: daysAgo(1), databases: map[string]string{"storefront": "rows"}})
	f.srv.forwards = f.srv.forwardsOthers
	if err := (domainStore{f.srv.db}).Save(t.Context(), byHand); err != nil {
		t.Fatal(err)
	}
	ticket := f.ticket(setA)
	rec := httptest.NewRecorder()
	f.h.ServeHTTP(rec, through(f.request(http.MethodGet, backupsPath+"/download/"+ticket.Ticket, "")))
	if rec.Code != http.StatusOK || int64(rec.Body.Len()) != ticket.SizeBytes {
		t.Fatalf("the download: %d, %d bytes of %d", rec.Code, rec.Body.Len(), ticket.SizeBytes)
	}

	srv, _ := testServer(t, nil)
	srv.forwards = srv.forwardsOthers
	seedOwner(t, srv)
	if err := (domainStore{srv.db}).Save(t.Context(), byHand); err != nil {
		t.Fatal(err)
	}
	h := srv.Handler()
	cookie, csrf := login(t, h)
	req := authed("POST", "/api/v1/api-keys", cookie, csrf, `{"name":"laptop","capabilities":["postgres.read"],"expires_in_days":90,"owner_password":"`+ownerPassword+`"}`)
	req.Host, req.RemoteAddr = "127.0.0.1:8790", "127.0.0.1:12345"
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	var made apiKeyCreatedBody
	if err := json.Unmarshal(rec.Body.Bytes(), &made); err != nil || rec.Code != http.StatusCreated {
		t.Fatalf("the key: %d %s", rec.Code, rec.Body)
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, through(authed("DELETE", "/api/v1/api-keys/"+made.Key.ID, cookie, csrf, "")))
	if rec.Code != http.StatusOK {
		t.Fatalf("deleting the key: %d %s", rec.Code, rec.Body)
	}
}
