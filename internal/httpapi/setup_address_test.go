package httpapi

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SSujitX/redgres/internal/bootstrap"
	"github.com/SSujitX/redgres/internal/config"
)

const (
	setupOrigin  = "http://203.0.113.10:8989"
	domainOrigin = "https://console.example.com"
	setupEnv     = "REDGRES_BOOTSTRAP_ADDRESS=0.0.0.0:8989\nREDGRES_COOKIE_SECURE=false\nREDGRES_BASE_URL=" + setupOrigin + "\n"
	signInClosed = `domain.confirm_reachable|success|{"bootstrap_closed":true,"how":"sign-in"}`
)

// onSetupAddress makes srv a server in production whose owner still uses the setup
// address, and gives it something to close.
func onSetupAddress(t *testing.T, srv *Server) *fakeBootstrap {
	t.Helper()
	srv.cfg.Environment = config.EnvironmentProduction
	srv.cfg.BaseURL, srv.cfg.CookieSecure, srv.cfg.BootstrapAddress = setupOrigin, false, "0.0.0.0:8989"
	srv.cfg.BootstrapUFWRemoveCmd = "/usr/libexec/redgres/bootstrap-ufw-remove.sh"
	srv.cfg.EnvFile = filepath.Join(t.TempDir(), "redgres.env")
	if err := os.WriteFile(srv.cfg.EnvFile, []byte(setupEnv), 0o600); err != nil {
		t.Fatal(err)
	}
	boot := &fakeBootstrap{open: true}
	srv.SetBootstrapCloser(boot)
	return boot
}

// setupAddressServer has a domain that works and a setup address that is still open.
func setupAddressServer(t *testing.T) (*Server, http.Handler, *fakeBootstrap) {
	t.Helper()
	srv, _ := testServer(t, nil)
	seedOwner(t, srv)
	saveDeployment(t, srv, deployment{ZoneName: "example.com", ConsoleHostname: "console.example.com", AccessPolicyID: "pol-1"})
	return srv, srv.Handler(), onSetupAddress(t, srv)
}

func saveDeployment(t *testing.T, srv *Server, dep deployment) {
	t.Helper()
	if err := (domainStore{srv.db}).Save(context.Background(), dep); err != nil {
		t.Fatal(err)
	}
}

// domainSignIn is a sign-in as the tunnel hands it on.
func domainSignIn(password string) *http.Request {
	req := loginRequest(password)
	req.Host = "console.example.com"
	req.Header.Set("Origin", domainOrigin)
	req.Header.Set("CF-Connecting-IP", "198.51.100.7")
	return req
}

func setupSignIn() *http.Request {
	req := loginRequest(ownerPassword)
	req.Host, req.RemoteAddr = "203.0.113.10:8989", "203.0.113.9:40000"
	req.Header.Set("Origin", setupOrigin)
	return req
}

func sessionCookie(t *testing.T, rec *httptest.ResponseRecorder) *http.Cookie {
	t.Helper()
	for _, c := range rec.Result().Cookies() {
		if c.Name == sessionCookieName {
			return c
		}
	}
	t.Fatalf("no session: %d %s", rec.Code, rec.Body.String())
	return nil
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

// expectStillOpen checks that nothing of the closing took effect.
func expectStillOpen(t *testing.T, srv *Server, boot *fakeBootstrap) {
	t.Helper()
	cfg := srv.liveConfig()
	if cfg.BaseURL != setupOrigin || cfg.CookieSecure || cfg.BootstrapAddress == "" {
		t.Errorf("live settings: base %q, secure %v, address %q", cfg.BaseURL, cfg.CookieSecure, cfg.BootstrapAddress)
	}
	if bootstrap.MarkerPresent(srv.cfg.SQLitePath) || !boot.Open() {
		t.Errorf("marker %v, open %v", bootstrap.MarkerPresent(srv.cfg.SQLitePath), boot.Open())
	}
	if n := auditCount(t, srv, "domain.confirm_reachable", "success"); n != 0 {
		t.Errorf("%d events say that it closed", n)
	}
}

func TestSignInOverTheDomainClosesTheSetupAddress(t *testing.T) {
	srv, handler, boot := setupAddressServer(t)
	srv.domainTimeouts.ufwWait = time.Minute // a sign-in must not wait for it
	request := bootstrap.UFWRemoveRequestPath(srv.cfg.SQLitePath)
	if err := os.WriteFile(ufwFailedPath(request), []byte("1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	old := sessionCookie(t, serve(handler, setupSignIn()))
	if old.Secure {
		t.Fatal("a Secure cookie does not work on the setup address")
	}
	expectStillOpen(t, srv, boot)

	begun := time.Now()
	rec := serve(handler, domainSignIn(ownerPassword))
	if waited := time.Since(begun); waited > 20*time.Second {
		t.Fatalf("the sign-in took %s", waited)
	}
	current := sessionCookie(t, rec)
	if rec.Code != http.StatusOK || !current.Secure {
		t.Fatalf("sign-in = %d, Secure = %v", rec.Code, current.Secure)
	}
	if env := readFile(t, srv.cfg.EnvFile); env != "REDGRES_BOOTSTRAP_ADDRESS=\nREDGRES_COOKIE_SECURE=true\nREDGRES_BASE_URL="+domainOrigin+"\n" {
		t.Fatalf("settings = %q", env)
	}
	if cfg := srv.liveConfig(); cfg.BaseURL != domainOrigin || !cfg.CookieSecure || cfg.BootstrapAddress != "" {
		t.Fatalf("live settings: base %q, secure %v, address %q", cfg.BaseURL, cfg.CookieSecure, cfg.BootstrapAddress)
	}
	if srv.ConsoleOrigin().Get() != domainOrigin || !bootstrap.MarkerPresent(srv.cfg.SQLitePath) {
		t.Fatalf("origin %q, marker %v", srv.ConsoleOrigin().Get(), bootstrap.MarkerPresent(srv.cfg.SQLitePath))
	}
	if _, err := os.Stat(ufwFailedPath(request)); !os.IsNotExist(err) {
		t.Fatal("the failure of an earlier attempt is still there")
	}
	// The root helper answers later.
	if err := os.Remove(request); err != nil {
		t.Fatalf("the firewall rule was not asked for: %v", err)
	}
	eventually(t, "the listener to stop", func() bool { return !boot.Open() })

	var event string
	if err := srv.db.QueryRow(`SELECT c.action || '|' || c.outcome || '|' || c.metadata || '|' || c.actor || '|' || c.target || '|' || c.client_ip
		FROM audit_events c JOIN audit_events l ON l.request_id = c.request_id AND l.action = 'owner.login' AND l.outcome = 'success'
		WHERE c.action = 'domain.confirm_reachable'`).Scan(&event); err != nil || event != signInClosed+"|admin|console.example.com|198.51.100.7" {
		t.Fatalf("event = %q, %v", event, err)
	}

	// The newest sign-in is the only one.
	for _, tc := range []struct {
		cookie string
		want   int
	}{{old.Value, http.StatusUnauthorized}, {current.Value, http.StatusOK}} {
		if rec := serve(handler, authed(http.MethodGet, "/api/v1/session", tc.cookie, "", "")); rec.Code != tc.want {
			t.Fatalf("session = %d, want %d", rec.Code, tc.want)
		}
	}

	// Later sign-ins find nothing to do, also while the listener still answers a request.
	boot.mu.Lock()
	boot.open = true
	boot.mu.Unlock()
	if rec := serve(handler, domainSignIn(ownerPassword)); rec.Code != http.StatusOK || !sessionCookie(t, rec).Secure {
		t.Fatalf("second sign-in = %d", rec.Code)
	}
	if _, err := os.Stat(request); !os.IsNotExist(err) || auditCount(t, srv, "domain.confirm_reachable", "success") != 1 {
		t.Fatalf("the second sign-in closed it again: %v", auditRows(t, srv))
	}
}

func TestSignInThatLeavesTheSetupAddressOpen(t *testing.T) {
	works := deployment{ZoneName: "example.com", ConsoleHostname: "console.example.com", AccessPolicyID: "pol-1"}
	noAccess, leaving := works, works
	noAccess.AccessPolicyID, leaving.DisconnectPending = "", true
	for name, tc := range map[string]struct {
		dep     *deployment
		baseURL string // where the origin of the sign-in has to be allowed another way
		change  func(*http.Request)
		want    int
	}{
		"a wrong password": {change: func(r *http.Request) {
			wrong := domainSignIn("not-the-password")
			r.Body, r.ContentLength = wrong.Body, wrong.ContentLength
		}, want: http.StatusUnauthorized},
		"on the setup address": {change: func(r *http.Request) { *r = *setupSignIn() }, want: http.StatusOK},
		"on the setup address with forged headers": {change: func(r *http.Request) {
			r.Host, r.RemoteAddr = "203.0.113.10:8989", "203.0.113.9:40000"
		}, want: http.StatusOK},
		"from this server":        {change: func(r *http.Request) { r.Header.Del("CF-Connecting-IP") }, want: http.StatusOK},
		"two CF-Connecting-IP":    {change: func(r *http.Request) { r.Header.Add("CF-Connecting-IP", "198.51.100.8") }, want: http.StatusOK},
		"through SSH":             {change: throughSSH, want: http.StatusOK},
		"a Referer and no Origin": {change: refererOnly, want: http.StatusOK},
		"another name of the zone": {baseURL: "https://pgadmin.example.com", change: func(r *http.Request) {
			r.Header.Set("Origin", "https://pgadmin.example.com")
		}, want: http.StatusOK},
		"the name without encryption": {baseURL: "http://console.example.com", change: func(r *http.Request) {
			r.Header.Set("Origin", "http://console.example.com")
		}, want: http.StatusOK},
		"a foreign origin": {change: func(r *http.Request) {
			r.Header.Set("Origin", "https://evil.example")
		}, want: http.StatusForbidden},
		"Access lets nobody in":        {dep: &noAccess, want: http.StatusOK},
		"the domain is on its way out": {dep: &leaving, want: http.StatusOK},
		"no domain":                    {dep: &deployment{}, baseURL: domainOrigin, want: http.StatusOK},
	} {
		t.Run(name, func(t *testing.T) {
			srv, handler, boot := setupAddressServer(t)
			switch {
			case tc.dep != nil && tc.dep.ZoneName == "":
				if err := (domainStore{srv.db}).Clear(context.Background()); err != nil {
					t.Fatal(err)
				}
			case tc.dep != nil:
				saveDeployment(t, srv, *tc.dep)
			}
			if tc.baseURL != "" {
				srv.cfg.BaseURL = tc.baseURL
			}
			req := domainSignIn(ownerPassword)
			if tc.change != nil {
				tc.change(req)
			}
			if rec := serve(handler, req); rec.Code != tc.want {
				t.Fatalf("sign-in = %d %s, want %d", rec.Code, rec.Body.String(), tc.want)
			}
			if tc.baseURL != "" {
				srv.cfg.BaseURL = setupOrigin
			}
			expectStillOpen(t, srv, boot)
			if env := readFile(t, srv.cfg.EnvFile); env != setupEnv {
				t.Fatalf("settings = %q", env)
			}
			if auditCount(t, srv, "domain.confirm_reachable", "failure") != 0 {
				t.Fatalf("it was tried: %v", auditRows(t, srv))
			}
		})
	}
}

func throughSSH(r *http.Request) {
	r.Host = "127.0.0.1:8790"
	r.Header.Set("Origin", "http://127.0.0.1:8790")
	r.Header.Del("CF-Connecting-IP")
}

func refererOnly(r *http.Request) {
	r.Header.Del("Origin")
	r.Header.Set("Referer", domainOrigin+"/")
}

// A server whose setup address closed before, by its limit for example.
func TestSignInOverTheDomainAfterItClosed(t *testing.T) {
	srv, handler, boot := setupAddressServer(t)
	_ = boot.Close()
	// The settings still say http, but the browser came with https.
	if rec := serve(handler, domainSignIn(ownerPassword)); rec.Code != http.StatusOK || !sessionCookie(t, rec).Secure {
		t.Fatalf("sign-in = %d %s", rec.Code, rec.Body.String())
	}
	if env := readFile(t, srv.cfg.EnvFile); env != setupEnv || auditCount(t, srv, "domain.confirm_reachable", "success") != 0 {
		t.Fatalf("settings = %q, events = %v", env, auditRows(t, srv))
	}
}

func TestAPIKeyOverTheDomainLeavesTheSetupAddressOpen(t *testing.T) {
	f := newKeyFixture(t)
	boot := onSetupAddress(t, f.srv)
	saveDeployment(t, f.srv, deployment{ZoneName: "example.com", ConsoleHostname: "console.example.com", AccessPolicyID: "pol-1"})
	req := keyRequest(http.MethodGet, "/api/v1/postgres/databases", f.key("reader", "postgres.read"), "")
	req.Host = "console.example.com"
	req.Header.Set("Origin", domainOrigin)
	req.Header.Set("CF-Connecting-IP", "198.51.100.7")
	f.expect(f.send(req), http.StatusOK, "")
	expectStillOpen(t, f.srv, boot)
}

// The sign-in goes on, nothing is half closed, and the button closes it afterwards.
func TestSignInSucceedsWhenTheSetupAddressCannotClose(t *testing.T) {
	for name, tc := range map[string]struct {
		breakIt, repair func(t *testing.T, srv *Server)
		audited         int
	}{
		"the settings cannot be written": {
			func(t *testing.T, srv *Server) { replaceWithFolder(t, srv.cfg.EnvFile) },
			func(t *testing.T, srv *Server) { replaceWithSettings(t, srv.cfg.EnvFile) }, 1},
		"there is no settings file": {
			func(t *testing.T, srv *Server) { _ = os.Remove(srv.cfg.EnvFile) },
			func(t *testing.T, srv *Server) { replaceWithSettings(t, srv.cfg.EnvFile) }, 1},
		"the event cannot be recorded": {
			func(t *testing.T, srv *Server) {
				execSQL(t, srv, `CREATE TRIGGER refuse BEFORE INSERT ON audit_events WHEN NEW.action = 'domain.confirm_reachable' BEGIN SELECT RAISE(ABORT, 'disk'); END`)
			},
			func(t *testing.T, srv *Server) { execSQL(t, srv, `DROP TRIGGER refuse`) }, 0},
	} {
		t.Run(name, func(t *testing.T) {
			srv, handler, boot := setupAddressServer(t)
			srv.domainTimeouts.ufwWait = 50 * time.Millisecond
			var log bytes.Buffer
			srv.log = slog.New(slog.NewJSONHandler(&log, nil))
			tc.breakIt(t, srv)

			rec := serve(handler, domainSignIn(ownerPassword))
			cookie := sessionCookie(t, rec)
			if rec.Code != http.StatusOK || !cookie.Secure {
				t.Fatalf("sign-in = %d, Secure = %v", rec.Code, cookie.Secure)
			}
			expectStillOpen(t, srv, boot)
			if got := auditCount(t, srv, "domain.confirm_reachable", "failure"); got != tc.audited {
				t.Fatalf("%d failures recorded, want %d", got, tc.audited)
			}
			if text := log.String(); !strings.Contains(text, `"level":"ERROR"`) || !strings.Contains(text, "could not be closed") || strings.Contains(text, ownerPassword) {
				t.Fatalf("log = %s", text)
			}

			tc.repair(t, srv)
			// Still the way in, too.
			if rec := serve(handler, setupSignIn()); rec.Code != http.StatusOK {
				t.Fatalf("sign-in on the setup address = %d %s", rec.Code, rec.Body.String())
			}
			session, csrf := login(t, sshForward(handler))
			confirm := authed(http.MethodPost, "/api/v1/domain/confirm-reachable", session, csrf, `{}`)
			confirm.Header.Set("Origin", setupOrigin)
			if rec := serve(handler, confirm); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"bootstrap_closed":true`) {
				t.Fatalf("button = %d %s", rec.Code, rec.Body.String())
			}
			eventually(t, "the listener to stop", func() bool { return !boot.Open() })
			if !strings.Contains(readFile(t, srv.cfg.EnvFile), "REDGRES_BOOTSTRAP_ADDRESS=\n") || !bootstrap.MarkerPresent(srv.cfg.SQLitePath) {
				t.Fatal("the button did not make it last")
			}
		})
	}
}

// sshForward makes the requests of login look like those of a port forward.
func sshForward(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		throughSSH(r)
		h.ServeHTTP(w, r)
	})
}

func replaceWithFolder(t *testing.T, path string) {
	t.Helper()
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatal(err)
	}
}

func replaceWithSettings(t *testing.T, path string) {
	t.Helper()
	_ = os.Remove(path)
	if err := os.WriteFile(path, []byte(setupEnv), 0o600); err != nil {
		t.Fatal(err)
	}
}

func execSQL(t *testing.T, srv *Server, statement string) {
	t.Helper()
	if _, err := srv.db.Exec(statement); err != nil {
		t.Fatal(err)
	}
}

// Without its marker the port stays closed too: the settings have no address any more.
func TestSignInClosesTheSetupAddressWithoutTheMarker(t *testing.T) {
	srv, handler, boot := setupAddressServer(t)
	file := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	srv.cfg.SQLitePath = filepath.Join(file, "redgres.db")
	if rec := serve(handler, domainSignIn(ownerPassword)); !sessionCookie(t, rec).Secure {
		t.Fatal("the cookie is not Secure")
	}
	eventually(t, "the listener to stop", func() bool { return !boot.Open() })
	if !strings.Contains(readFile(t, srv.cfg.EnvFile), "REDGRES_BOOTSTRAP_ADDRESS=\n") {
		t.Fatal("a restart would open it again")
	}
}

func TestTwoSignInsAtOnceCloseTheSetupAddressOnce(t *testing.T) {
	srv, handler, boot := setupAddressServer(t)
	recs := make([]*httptest.ResponseRecorder, 2)
	var wg sync.WaitGroup
	for i := range recs {
		wg.Go(func() { recs[i] = serve(handler, domainSignIn(ownerPassword)) })
	}
	wg.Wait()
	for _, rec := range recs {
		if rec.Code != http.StatusOK || !sessionCookie(t, rec).Secure {
			t.Fatalf("sign-in = %d %s", rec.Code, rec.Body.String())
		}
	}
	eventually(t, "the listener to stop", func() bool { return !boot.Open() })
	if n := auditCount(t, srv, "domain.confirm_reachable", "success"); n != 1 {
		t.Fatalf("it closed %d times", n)
	}
}

func allowOwner(t *testing.T, handler http.Handler, cookie, csrf string) {
	t.Helper()
	if rec := serve(handler, authed(http.MethodPost, "/api/v1/domain/access-policy", cookie, csrf, `{"emails":["owner@example.com"]}`)); rec.Code != http.StatusOK {
		t.Fatalf("access policy = %d %s", rec.Code, rec.Body.String())
	}
}

// Certificates take minutes, and the owner tries the domain meanwhile.
func TestSignInClosesTheSetupAddressDuringATLSIssue(t *testing.T) {
	srv, handler, cookie, csrf, _ := newTLSServer(t)
	allowOwner(t, handler, cookie, csrf)
	startTLSIssue(t, handler, cookie, csrf)
	boot := onSetupAddress(t, srv)

	rec := serve(handler, domainSignIn(ownerPassword))
	session := sessionCookie(t, rec)
	if !session.Secure {
		t.Fatal("the cookie is not Secure")
	}
	eventually(t, "the listener to stop", func() bool { return !boot.Open() })
	if view := getDomain(t, handler, session.Value); view.Activity == nil || view.Activity.Operation != "tls" || !view.Activity.InProgress {
		t.Fatalf("the progress of the certificates is gone: %+v", view.Activity)
	}
	finishTLSHelper(t, srv, issuedResult)
	if _, step := tlsStep(t, handler, session.Value); step.State != domainActivityDone {
		t.Fatalf("step = %+v", step)
	}
}

func TestSignInDuringADisconnectLeavesTheSetupAddressOpen(t *testing.T) {
	srv, handler, cookie, csrf, api := newCFServer(t)
	mustApply(t, handler, cookie, csrf)
	allowOwner(t, handler, cookie, csrf)
	boot := onSetupAddress(t, srv)
	var once sync.Once
	var during *httptest.ResponseRecorder
	api.before = func(r *http.Request) int {
		if r.Method == http.MethodDelete {
			once.Do(func() { during = serve(handler, domainSignIn(ownerPassword)) })
		}
		return 0
	}
	disconnect := authed(http.MethodDelete, "/api/v1/domain", cookie, csrf, "")
	disconnect.Header.Set("Origin", setupOrigin)
	if rec := serve(handler, disconnect); rec.Code != http.StatusOK {
		t.Fatalf("disconnect = %d %s", rec.Code, rec.Body.String())
	}
	if during == nil || during.Code != http.StatusOK {
		t.Fatalf("sign-in during the disconnect = %+v", during)
	}
	expectStillOpen(t, srv, boot)
}

// The whole way with a real port: it answers until the owner signs in over the domain.
func TestThePortStopsAnsweringAfterASignInOverTheDomain(t *testing.T) {
	srv, handler, _ := setupAddressServer(t)
	listener := bootstrap.New(handler, "127.0.0.1:0", 0)
	listener.Restrict([]netip.Prefix{netip.MustParsePrefix("203.0.113.9/32")}) // and loopback
	listener.NoLimit()
	if err := listener.Start(); err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	srv.SetBootstrapCloser(listener)
	private := httptest.NewServer(handler)
	defer private.Close()

	browser := &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{}}
	defer browser.CloseIdleConnections()
	health := func() error {
		res, err := browser.Get("http://" + listener.Addr() + "/api/v1/healthz")
		if err == nil {
			_, _ = io.Copy(io.Discard, res.Body)
			_ = res.Body.Close()
		}
		return err
	}
	signIn := func(change func(*http.Request)) *http.Response {
		t.Helper()
		req, err := http.NewRequest(http.MethodPost, private.URL+"/api/v1/auth/login", strings.NewReader(`{"username":"admin","password":"`+ownerPassword+`"}`))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Origin", domainOrigin)
		req.Header.Set("CF-Connecting-IP", "198.51.100.7")
		change(req)
		res, err := private.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = res.Body.Close()
		if res.StatusCode != http.StatusOK || len(res.Cookies()) != 1 {
			t.Fatalf("sign-in = %d, %d cookies", res.StatusCode, len(res.Cookies()))
		}
		return res
	}

	signIn(func(r *http.Request) { r.Header.Del("CF-Connecting-IP") })
	if err := health(); err != nil || !listener.Open() {
		t.Fatalf("a sign-in on this server closed it: %v", err)
	}
	if res := signIn(func(*http.Request) {}); !res.Cookies()[0].Secure {
		t.Fatal("the cookie is not Secure")
	}
	eventually(t, "the port to stop", func() bool {
		conn, err := net.DialTimeout("tcp", listener.Addr(), 200*time.Millisecond)
		if err == nil {
			_ = conn.Close()
		}
		return err != nil
	})
	if err := health(); err == nil {
		t.Fatal("the port still answers")
	}
	if !bootstrap.MarkerPresent(srv.cfg.SQLitePath) {
		t.Fatal("a restart would open it again")
	}
}

// The settings are changed first. What comes after that is done at the next start.
func TestAClosingThatWasInterruptedIsFinishedAtTheStart(t *testing.T) {
	for name, tc := range map[string]struct {
		change func(*Server)
		want   bool
	}{
		"the settings are changed, the rest is missing": {func(*Server) {}, true},
		"it is still open":                        {func(srv *Server) { srv.cfg.BootstrapAddress = "0.0.0.0:8989" }, false},
		"no helper for the firewall":              {func(srv *Server) { srv.cfg.BootstrapUFWRemoveCmd = "" }, false},
		"the owner's own proxy on that port":      {func(srv *Server) { srv.cfg.BaseURL = domainOrigin + ":8989" }, false},
		"another address than that of the domain": {func(srv *Server) { srv.cfg.BaseURL = "https://other.example.com" }, false},
		"no domain in Redgres":                    {func(srv *Server) { _ = (domainStore{srv.db}).Clear(context.Background()) }, false},
	} {
		t.Run(name, func(t *testing.T) {
			srv, _, _ := setupAddressServer(t)
			srv.cfg.BaseURL, srv.cfg.CookieSecure, srv.cfg.BootstrapAddress = domainOrigin, true, ""
			srv.cfg.BootstrapUFWRemoveCmd = "/usr/libexec/redgres/bootstrap-ufw-remove.sh"
			tc.change(srv)
			request := bootstrap.UFWRemoveRequestPath(srv.cfg.SQLitePath)
			finished, err := srv.FinishSetupClose(context.Background())
			_, asked := os.Stat(request)
			if err != nil || finished != tc.want || bootstrap.MarkerPresent(srv.cfg.SQLitePath) != tc.want || (asked == nil) != tc.want {
				t.Fatalf("finished %v, err %v, firewall request %v", finished, err, asked)
			}
			if !tc.want {
				return
			}
			// The helper took the request. It is not asked again at every start.
			if err := os.Remove(request); err != nil {
				t.Fatal(err)
			}
			if again, err := srv.FinishSetupClose(context.Background()); again || err != nil {
				t.Fatalf("a second time: %v %v", again, err)
			}
		})
	}
}
