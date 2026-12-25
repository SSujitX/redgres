package httpapi

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SSujitX/redgres/internal/auth"
	"github.com/SSujitX/redgres/internal/bootstrap"
)

const (
	setupPath      = "/api/v1/setup"
	setupCheckPath = "/api/v1/setup/check"
	setupPassword  = "a new password of the owner"
)

type setupFixture struct {
	t   *testing.T
	srv *Server
	h   http.Handler
	log bytes.Buffer
}

func newSetupFixture(t *testing.T) *setupFixture {
	t.Helper()
	srv, _ := testServer(t, nil)
	f := &setupFixture{t: t, srv: srv}
	srv.log = slog.New(slog.NewJSONHandler(&f.log, &slog.HandlerOptions{Level: slog.LevelDebug}))
	f.h = srv.Handler()
	return f
}

func (f *setupFixture) link(now time.Time) string {
	f.t.Helper()
	token, hash, err := auth.NewSetupToken()
	if err != nil {
		f.t.Fatal(err)
	}
	if err := auth.StoreSetupLink(f.srv.db, hash, now); err != nil {
		f.t.Fatal(err)
	}
	return token
}

func setupHTTP(path string, body any) *http.Request {
	text, isText := body.(string)
	if !isText {
		raw, _ := json.Marshal(body)
		text = string(raw)
	}
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(text))
	req.Host = "127.0.0.1:8790"
	req.Header.Set("Origin", "http://"+req.Host)
	req.Header.Set("Content-Type", "application/json")
	req.RemoteAddr = "203.0.113.9:4711"
	return req
}

func (f *setupFixture) send(req *http.Request) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	f.h.ServeHTTP(rec, req)
	return rec
}

func (f *setupFixture) check(token string) *httptest.ResponseRecorder {
	return f.send(setupHTTP(setupCheckPath, setupCheckRequest{token}))
}

func (f *setupFixture) create(token, username, password string) *httptest.ResponseRecorder {
	return f.send(setupHTTP(setupPath, setupRequest{token, username, password}))
}

func (f *setupFixture) expect(what string, rec *httptest.ResponseRecorder, status int, code string) {
	f.t.Helper()
	if rec.Code != status {
		f.t.Errorf("%s: %d %s", what, rec.Code, rec.Body.String())
		return
	}
	if code != "" && errorOf(f.t, rec).Code != code {
		f.t.Errorf("%s: %s", what, rec.Body.String())
	}
	if got := rec.Header().Get("Cache-Control"); got != "no-store, max-age=0" || rec.Header().Get("Pragma") != "no-cache" {
		f.t.Errorf("%s: Cache-Control = %q", what, got)
	}
}

func (f *setupFixture) count(table string) (n int) {
	f.t.Helper()
	if err := f.srv.db.QueryRow(`SELECT COUNT(*) FROM ` + table).Scan(&n); err != nil {
		f.t.Fatal(err)
	}
	return n
}

func TestSetupMakesTheOwnerAndSignsIn(t *testing.T) {
	f := newSetupFixture(t)
	token := f.link(time.Now())
	for range 3 { // a page that is loaded again uses nothing up
		rec := f.check(token)
		f.expect("check", rec, http.StatusNoContent, "")
		if rec.Body.Len() != 0 {
			t.Fatalf("check answers %q", rec.Body.String())
		}
	}
	rec := f.create(token, " Olga ", setupPassword)
	f.expect("create", rec, http.StatusOK, "")
	answer := rec.Body.String()

	// The same answer and the same cookie as a sign-in.
	signIn := f.send(setupHTTP("/api/v1/auth/login", map[string]string{"username": "olga", "password": setupPassword}))
	f.expect("sign in with the new password", signIn, http.StatusOK, "")
	keys := func(rec *httptest.ResponseRecorder) (names string, cookie *http.Cookie) {
		var body map[string]json.RawMessage
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		for _, name := range []string{"owner", "csrf_token", "request_id"} {
			if _, ok := body[name]; ok {
				names += name + " "
			}
		}
		if len(body) != 3 || string(body["owner"]) != `{"username":"olga"}` {
			t.Fatalf("answer %s", rec.Body.String())
		}
		cookies := rec.Result().Cookies()
		if len(cookies) != 1 {
			t.Fatalf("cookies %v", cookies)
		}
		return names, cookies[0]
	}
	names, cookie := keys(rec)
	loginNames, loginCookie := keys(signIn)
	if names != loginNames || cookie.Name != sessionCookieName || cookie.HttpOnly != loginCookie.HttpOnly || !cookie.HttpOnly ||
		cookie.SameSite != http.SameSiteStrictMode || cookie.Secure != loginCookie.Secure || cookie.Path != "/" || len(cookie.Value) != 64 {
		t.Fatalf("%s %+v, a sign-in: %s %+v", names, cookie, loginNames, loginCookie)
	}

	var stored string
	if err := f.srv.db.QueryRow(`SELECT group_concat(COALESCE(actor, '') || '|' || action || '|' || outcome || '|' || COALESCE(client_ip, '') || '|' || metadata, ' ') FROM audit_events`).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(stored, `olga|owner.create|success|203.0.113.9|{"how":"browser","username":"olga"}`) {
		t.Fatalf("audit %s", stored)
	}
	for where, text := range map[string]string{"audit": stored, "log": f.log.String(), "answer": answer} {
		if strings.Contains(text, token) || strings.Contains(text, setupPassword) || strings.Contains(text, "argon2") {
			t.Errorf("the %s holds a secret: %s", where, text)
		}
	}
}

func TestTheSessionOfSetupOpensTheConsole(t *testing.T) {
	f := newSetupFixture(t)
	rec := f.create(f.link(time.Now()), "admin", setupPassword)
	f.expect("create", rec, http.StatusOK, "")
	var body struct {
		CSRF string `json:"csrf_token"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	cookie := rec.Result().Cookies()[0].Value
	if out := f.send(authed(http.MethodPost, "/api/v1/auth/logout", cookie, body.CSRF, "")); out.Code != http.StatusOK {
		t.Fatalf("the token does not sign a change: %d %s", out.Code, out.Body.String())
	}
}

// A stranger learns nothing: whatever is wrong, the answer is the same.
func TestEveryBadSetupLinkGetsTheSameAnswer(t *testing.T) {
	now := time.Now()
	for name, prepare := range map[string]func(*setupFixture) string{
		"no link was made": func(f *setupFixture) string { return "x" },
		"another token":    func(f *setupFixture) string { f.link(now); return strings.Repeat("A", 43) },
		"no token":         func(f *setupFixture) string { f.link(now); return "" },
		"too old":          func(f *setupFixture) string { return f.link(now.Add(-auth.SetupLinkLife)) },
		"replaced":         func(f *setupFixture) string { old := f.link(now); f.link(now); return old },
		"used": func(f *setupFixture) string {
			token := f.link(now)
			f.create(token, "admin", setupPassword)
			return token
		},
		"there is an owner": func(f *setupFixture) string { token := f.link(now); seedOwner(f.t, f.srv); return token },
	} {
		t.Run(name, func(t *testing.T) {
			f := newSetupFixture(t)
			token := prepare(f)
			owners, sessions := f.count("owners"), f.count("sessions")
			for what, send := range map[string]func() *httptest.ResponseRecorder{
				"check":         func() *httptest.ResponseRecorder { return f.check(token) },
				"create":        func() *httptest.ResponseRecorder { return f.create(token, "other", setupPassword) },
				"weak password": func() *httptest.ResponseRecorder { return f.create(token, "", "x") },
			} {
				rec := send()
				f.expect(what, rec, http.StatusForbidden, CodeSetupLinkInvalid)
				if got := errorOf(t, rec); got.Message != setupLinkMessage || got.Fields != nil {
					t.Errorf("%s: %+v", what, got)
				}
				if len(rec.Result().Cookies()) != 0 {
					t.Errorf("%s sets a cookie", what)
				}
			}
			if f.count("owners") != owners || f.count("sessions") != sessions {
				t.Error("something was made")
			}
		})
	}
}

func TestAWeakPasswordDoesNotUseTheSetupLinkUp(t *testing.T) {
	f := newSetupFixture(t)
	token := f.link(time.Now())
	for _, tc := range []struct{ username, password, field, reason string }{
		{"admin", "short", "password", "too_weak"},
		{"admin", strings.Repeat(" ", 20), "password", "too_weak"},
		{"a name of 20 letters", "A Name of 20 Letters", "password", "too_weak"},
		{"admin", strings.Repeat("p", 1025), "password", "too_long"},
		{"  ", setupPassword, "username", "invalid"},
		{"ad\x00min", setupPassword, "username", "invalid"},
		{strings.Repeat("n", 65), setupPassword, "username", "invalid"},
	} {
		rec := f.create(token, tc.username, tc.password)
		f.expect(tc.reason, rec, http.StatusUnprocessableEntity, CodeValidationError)
		if got := errorOf(t, rec).Fields; len(got) != 1 || got[tc.field] != tc.reason {
			t.Errorf("%q %q: %v", tc.username, tc.password, got)
		}
		if f.count("owners") != 0 || f.count("setup_link") != 1 {
			t.Fatal("the link was used up")
		}
	}
	f.expect("a good one", f.create(token, "admin", setupPassword), http.StatusOK, "")
}

func TestWhoMayAskAboutASetupLink(t *testing.T) {
	f := newSetupFixture(t)
	token := f.link(time.Now())
	for path, body := range map[string]any{setupCheckPath: setupCheckRequest{token}, setupPath: setupRequest{token, "admin", setupPassword}} {
		for name, tc := range map[string]struct {
			change func(*http.Request)
			status int
			code   string
		}{
			"another page":     {func(r *http.Request) { r.Header.Set("Origin", "https://evil.example") }, 403, CodeCSRFInvalid},
			"a sandboxed page": {func(r *http.Request) { r.Header.Set("Origin", "null") }, 403, CodeCSRFInvalid},
			"no origin":        {func(r *http.Request) { r.Header.Del("Origin") }, 403, CodeCSRFInvalid},
			"an API key":       {func(r *http.Request) { r.Header.Set("Authorization", "Bearer rgk_"+strings.Repeat("A", 43)) }, 403, CodeConsoleOnly},
			"an empty API key": {func(r *http.Request) { r.Header.Set("Authorization", "Bearer") }, 403, CodeConsoleOnly},
			"a rebound name": {func(r *http.Request) {
				r.Host, r.RemoteAddr = "evil.example:8790", "127.0.0.1:1"
				r.Header.Set("Origin", "http://evil.example:8790")
			}, 403, CodeCSRFInvalid},
			"GET": {func(r *http.Request) { r.Method = http.MethodGet }, 405, CodeMethodNotAllowed},
			"an unknown field": {func(r *http.Request) {
				r.Body = io.NopCloser(strings.NewReader(`{"token":"` + token + `","role":"x"}`))
			}, 400, CodeValidationError},
			"two values": {func(r *http.Request) { r.Body = io.NopCloser(strings.NewReader(`{"token":"` + token + `"}{}`)) }, 400, CodeValidationError},
			"no JSON":    {func(r *http.Request) { r.Body = io.NopCloser(strings.NewReader(`token=` + token)) }, 400, CodeValidationError},
			"a very large request": {func(r *http.Request) {
				r.Body = io.NopCloser(strings.NewReader(`{"token":"` + strings.Repeat("A", maxSetupBytes) + `"}`))
			}, 400, CodeValidationError},
		} {
			req := setupHTTP(path, body)
			tc.change(req)
			rec := f.send(req)
			if rec.Code != tc.status || errorOf(t, rec).Code != tc.code {
				t.Errorf("%s %s: %d %s", path, name, rec.Code, rec.Body.String())
			}
		}
	}
	// The check has a limit of its own, below that of the other route.
	f.expect("a large check", f.send(setupHTTP(setupCheckPath, setupCheckRequest{strings.Repeat("A", maxSetupCheckBytes)})), http.StatusBadRequest, CodeValidationError)
	if f.count("login_attempts") != 0 || f.count("owners") != 0 || f.count("setup_link") != 1 {
		t.Fatal("a refused request did something")
	}
	// The longest password that is allowed fits, however it is written.
	long := `{"token":"` + token + `","username":"admin","password":"` + strings.Repeat(`\u0061`, 1024) + `"}`
	f.expect("the longest password", f.send(setupHTTP(setupPath, long)), http.StatusOK, "")
}

func TestSetupThroughTheOtherWaysIn(t *testing.T) {
	for name, tc := range map[string]struct {
		change func(*http.Request)
		ip     string
	}{
		"a forwarded port": {func(r *http.Request) {
			r.RemoteAddr, r.Host = "127.0.0.1:50000", "localhost:9000"
			r.Header.Set("Origin", "http://localhost:9000")
		}, "127.0.0.1"},
		"the tunnel": {func(r *http.Request) {
			r.RemoteAddr, r.Host = "127.0.0.1:50000", "console.example.com"
			r.Header.Set("Origin", "https://console.example.com")
			r.Header.Set("CF-Connecting-IP", "198.51.100.7")
		}, "198.51.100.7"},
		"the first-run address": {func(r *http.Request) {
			r.Host = "203.0.113.10:8989"
			r.Header.Set("Origin", "http://203.0.113.10:8989")
			r.Header.Set("CF-Connecting-IP", "198.51.100.7") // anybody can write that there
		}, "203.0.113.9"},
	} {
		t.Run(name, func(t *testing.T) {
			f := newSetupFixture(t)
			f.srv.cfg.BaseURL = "http://203.0.113.10:8989"
			if err := (domainStore{f.srv.db}).Save(t.Context(), deployment{ZoneName: "example.com", ConsoleHostname: "console.example.com"}); err != nil {
				t.Fatal(err)
			}
			token := f.link(time.Now())
			req := setupHTTP(setupPath, setupRequest{token, "admin", setupPassword})
			tc.change(req)
			f.expect("create", f.send(req), http.StatusOK, "")
			var ip string
			if err := f.srv.db.QueryRow(`SELECT client_ip FROM audit_events WHERE action = 'owner.create'`).Scan(&ip); err != nil || ip != tc.ip {
				t.Fatalf("address %q, %v", ip, err)
			}
		})
	}
}

// The first-run port serves the same handler, to the allowed address only.
func TestSetupOnTheFirstRunPort(t *testing.T) {
	f := newSetupFixture(t)
	listener := bootstrap.New(f.h, "127.0.0.1:0", time.Minute)
	listener.Restrict([]netip.Prefix{netip.MustParsePrefix("203.0.113.9/32")}) // and loopback
	if err := listener.Start(); err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	base := "http://" + listener.Addr()
	f.srv.cfg.BaseURL = base
	raw, _ := json.Marshal(setupRequest{f.link(time.Now()), "admin", setupPassword})
	req, _ := http.NewRequest(http.MethodPost, base+setupPath, bytes.NewReader(raw))
	req.Header.Set("Origin", base)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK || f.count("owners") != 1 {
		t.Fatalf("status %d, %d owners", res.StatusCode, f.count("owners"))
	}
}

func TestSetupIsLimitedByAddressAndNeverLocksTheSignIn(t *testing.T) {
	f := newSetupFixture(t)
	seedOwner(t, f.srv)
	for range 5 {
		f.expect("attempt", f.check(strings.Repeat("A", 43)), http.StatusForbidden, CodeSetupLinkInvalid)
	}
	for range 10 {
		for _, rec := range []*httptest.ResponseRecorder{f.check("x"), f.create("x", "admin", setupPassword)} {
			f.expect("one too many", rec, http.StatusTooManyRequests, CodeRateLimited)
			if rec.Header().Get("Retry-After") == "" {
				t.Error("no Retry-After")
			}
		}
	}
	var events int
	if err := f.srv.db.QueryRow(`SELECT COUNT(*) FROM audit_events WHERE action = 'owner.create' AND outcome = 'rate_limited' AND actor IS NULL AND client_ip = '203.0.113.9'`).Scan(&events); err != nil || events != 1 {
		t.Fatalf("%d events for one lockout, %v", events, err)
	}
	// The same address, the same moment.
	f.expect("the sign-in of the owner", f.send(setupHTTP("/api/v1/auth/login", map[string]string{"username": "admin", "password": ownerPassword})), http.StatusOK, "")

	other := setupHTTP(setupCheckPath, setupCheckRequest{"x"})
	other.RemoteAddr = "203.0.113.77:1"
	f.expect("another address", f.send(other), http.StatusForbidden, CodeSetupLinkInvalid)
}

func TestSetupStoresNothingWhenTheAuditFails(t *testing.T) {
	f := newSetupFixture(t)
	token := f.link(time.Now())
	if _, err := f.srv.db.Exec(`CREATE TRIGGER refuse BEFORE INSERT ON audit_events BEGIN SELECT RAISE(ABORT, 'refused'); END`); err != nil {
		t.Fatal(err)
	}
	rec := f.create(token, "admin", setupPassword)
	f.expect("create", rec, http.StatusServiceUnavailable, CodeDependencyUnavailable)
	if len(rec.Result().Cookies()) != 0 || f.count("owners") != 0 || f.count("sessions") != 0 || f.count("setup_link") != 1 {
		t.Fatal("something stayed")
	}
	if _, err := f.srv.db.Exec(`DROP TRIGGER refuse`); err != nil {
		t.Fatal(err)
	}
	f.expect("again", f.create(token, "admin", setupPassword), http.StatusOK, "")
}

func TestTwoSetupsAtOnceMakeOneOwner(t *testing.T) {
	f := newSetupFixture(t)
	token := f.link(time.Now())
	recs := make([]*httptest.ResponseRecorder, 4)
	var wait sync.WaitGroup
	for i := range recs {
		wait.Go(func() {
			req := setupHTTP(setupPath, setupRequest{token, "admin" + strings.Repeat("x", i), setupPassword})
			req.RemoteAddr = "203.0.113." + string(rune('1'+i)) + ":1"
			recs[i] = f.send(req)
		})
	}
	wait.Wait()
	made := 0
	for _, rec := range recs {
		if rec.Code == http.StatusOK {
			made++
			continue
		}
		f.expect("the slower one", rec, http.StatusForbidden, CodeSetupLinkInvalid)
	}
	if made != 1 || f.count("owners") != 1 || f.count("sessions") != 1 {
		t.Fatalf("%d answers, %d owners, %d sessions", made, f.count("owners"), f.count("sessions"))
	}
}

func TestSetupWithoutStorage(t *testing.T) {
	f := newSetupFixture(t)
	token := f.link(time.Now())
	_ = f.srv.db.Close()
	for _, rec := range []*httptest.ResponseRecorder{f.check(token), f.create(token, "admin", setupPassword)} {
		f.expect("closed", rec, http.StatusServiceUnavailable, CodeDependencyUnavailable)
	}
}

// The sign-in page of a server without an owner says what it always said.
func TestSignInWithoutAnOwnerTellsNothing(t *testing.T) {
	f := newSetupFixture(t)
	f.link(time.Now())
	rec := f.send(setupHTTP("/api/v1/auth/login", map[string]string{"username": "admin", "password": setupPassword}))
	f.expect("sign in", rec, http.StatusUnauthorized, CodeUnauthorized)
	if got := errorOf(t, rec).Message; got != loginGenericMessage {
		t.Fatalf("message %q", got)
	}
}
