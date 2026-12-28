package httpapi

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/SSujitX/redgres/internal/cloudflare"
	"github.com/SSujitX/redgres/internal/tlsops"
	"github.com/SSujitX/redgres/internal/watch"
)

const oneDay = 24 * time.Hour

func days(n int) time.Time {
	return time.Now().UTC().Truncate(time.Second).Add(time.Duration(n) * oneDay)
}

func TestJudgeCertificate(t *testing.T) {
	now := time.Now().UTC()
	shows := func(service string, from, until int, names ...string) databasePort {
		return databasePort{service: service, served: tlsops.Served{NotBefore: days(from), NotAfter: days(until), Names: names}}
	}
	fails := func(service string, err error) databasePort { return databasePort{service: service, err: err} }
	refused := errors.New("connection refused")
	const name = "db.example.com"
	for title, tc := range map[string]struct {
		ports   []databasePort
		renewal tlsops.Renewal
		state   string
		service string
		until   int
		renewed bool
		soon    bool
	}{
		"both the same":                    {ports: []databasePort{shows("postgres", -5, 85, name), shows("pgbouncer", -5, 85, name)}, state: certificateValid, service: "postgres", until: 85},
		"22 of 90 days left":               {ports: []databasePort{shows("postgres", -68, 22, name)}, state: certificateValid, service: "postgres", until: 22},
		"20 of 90 days left":               {ports: []databasePort{shows("postgres", -70, 20, name)}, state: certificateEnding, service: "postgres", until: 20, soon: true},
		"12 of 45 days left":               {ports: []databasePort{shows("postgres", -33, 12, name)}, state: certificateValid, service: "postgres", until: 12},
		"run out":                          {ports: []databasePort{shows("postgres", -100, -10, name)}, state: certificateExpired, service: "postgres", until: -10, soon: true},
		"one still shows the old one":      {ports: []databasePort{shows("postgres", -1, 89, name), shows("pgbouncer", -65, 25, name)}, renewal: tlsops.Renewal{Until: days(89)}, state: certificateOld, service: "pgbouncer", until: 25, renewed: true},
		"the old one ends soon":            {ports: []databasePort{shows("postgres", -80, 10, name), shows("pgbouncer", -1, 89, name)}, renewal: tlsops.Renewal{Until: days(89)}, state: certificateOld, service: "postgres", until: 10, renewed: true, soon: true},
		"run out, a newer one on the disk": {ports: []databasePort{shows("postgres", -95, -5, name)}, renewal: tlsops.Renewal{Until: days(60)}, state: certificateExpired, service: "postgres", until: -5, renewed: true, soon: true},
		"PgBouncer stopped":                {ports: []databasePort{shows("postgres", -5, 85, name), fails("pgbouncer", refused)}, state: certificateValid, service: "postgres", until: 85},
		"for another name":                 {ports: []databasePort{shows("postgres", -5, 85, "db.example.net")}, renewal: tlsops.Renewal{Until: days(89)}, state: certificateOther, service: "postgres", until: 85},
		"one does not encrypt":             {ports: []databasePort{shows("postgres", -5, 85, name), fails("pgbouncer", tlsops.ErrNoTLS)}, state: certificateNoTLS, service: "pgbouncer"},
		"nobody answers":                   {ports: []databasePort{fails("postgres", refused), fails("pgbouncer", refused)}, state: certificateNoAnswer},
	} {
		t.Run(title, func(t *testing.T) {
			got := judgeCertificate(now, name, tc.ports, tc.renewal)
			if got.State != tc.state || got.Service != tc.service || (got.RenewedUntil != nil) != tc.renewed || got.endsSoon != tc.soon {
				t.Fatalf("got %+v", got)
			}
			if tc.until == 0 {
				if got.NotAfter != nil {
					t.Fatalf("not_after = %v", got.NotAfter)
				}
			} else if got.NotAfter == nil || got.NotAfter.Sub(days(tc.until)).Abs() > 5*time.Second {
				t.Fatalf("not_after = %v, want day %d", got.NotAfter, tc.until)
			}
		})
	}
}

func TestRenewalProblem(t *testing.T) {
	at := days(-1)
	young := []databasePort{{service: "postgres", served: tlsops.Served{NotBefore: days(0), NotAfter: days(90)}}}
	old := []databasePort{{service: "postgres", served: tlsops.Served{NotBefore: days(-70), NotAfter: days(20)}}}
	for title, tc := range map[string]struct {
		ports   []databasePort
		renewal tlsops.Renewal
		want    string
	}{
		"nothing":                      {ports: old},
		"a renewal":                    {ports: old, renewal: tlsops.Renewal{Renewed: tlsops.Try{At: at, Failed: tlsops.IssueFailureCredentials}, CopyFailed: "postgres"}, want: "renewal credentials"},
		"a copy":                       {ports: old, renewal: tlsops.Renewal{LookedAt: at, CopyFailed: "pgbouncer"}, want: "copy pgbouncer"},
		"a trial":                      {ports: old, renewal: tlsops.Renewal{Trial: tlsops.Try{At: at, Failed: tlsops.IssueFailureDNS}}, want: "trial dns"},
		"a trial, then a real renewal": {ports: young, renewal: tlsops.Renewal{Trial: tlsops.Try{At: at, Failed: tlsops.IssueFailureDNS}}},
		"went well":                    {ports: old, renewal: tlsops.Renewal{LookedAt: at, Renewed: tlsops.Try{At: at}, Trial: tlsops.Try{At: at}}},
	} {
		got := ""
		if problem := renewalProblem(tc.ports, tc.renewal); problem != nil {
			got = problem.What + " " + problem.Code
			if problem.At == nil || !problem.At.Equal(at) {
				t.Errorf("%s: at = %v", title, problem.At)
			}
		}
		if got != tc.want {
			t.Errorf("%s: %q, want %q", title, got, tc.want)
		}
	}
}

// showCertificate is a port that speaks TLS as PostgreSQL does, and says where it is.
func showCertificate(t *testing.T, from, until time.Time, names ...string) (port string) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{SerialNumber: big.NewInt(1), NotBefore: from, NotAfter: until, DNSNames: names}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			go func() {
				defer conn.Close()
				if _, err := io.ReadFull(conn, make([]byte, 8)); err != nil {
					return
				}
				conn.Write([]byte("S"))
				tls.Server(conn, &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}}}).Handshake()
			}()
		}
	}()
	_, port, _ = net.SplitHostPort(listener.Addr().String())
	return port
}

// doorTo is a client for which every name leads to this handler, with a certificate that
// it trusts, as the edge of Cloudflare has one.
func doorTo(t *testing.T, handler http.Handler) *http.Client {
	t.Helper()
	srv := httptest.NewUnstartedServer(handler)
	srv.Config.ErrorLog = slog.NewLogLogger(slog.DiscardHandler, slog.LevelError)
	srv.StartTLS()
	t.Cleanup(srv.Close)
	client := newDoorClient()
	transport := client.Transport.(*http.Transport)
	transport.DialContext = func(ctx context.Context, network, _ string) (net.Conn, error) {
		return new(net.Dialer).DialContext(ctx, network, srv.Listener.Addr().String())
	}
	roots := x509.NewCertPool()
	roots.AddCert(srv.Certificate())
	transport.TLSClientConfig = &tls.Config{RootCAs: roots, ServerName: "example.com"}
	return client
}

func toCloudflareAccess(w http.ResponseWriter, r *http.Request) {
	http.Redirect(w, r, "https://team.cloudflareaccess.com/cdn-cgi/access/login/console.example.com?kid=x", http.StatusFound)
}

func TestAskDoor(t *testing.T) {
	srv, _ := testServer(t, nil)
	redgres := srv.Handler()
	for title, tc := range map[string]struct {
		handler http.HandlerFunc
		want    string
	}{
		"Redgres itself answers":    {redgres.ServeHTTP, doorOpen},
		"the sign-in of Cloudflare": {toCloudflareAccess, doorClosed},
		"only healthz is open": {func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/api/v1/healthz" {
				redgres.ServeHTTP(w, r)
				return
			}
			toCloudflareAccess(w, r)
		}, doorClosed},
		"a sign-in on the own name": {func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, "/cdn-cgi/access/login", http.StatusFound)
		}, doorClosed},
		"a refusal of Cloudflare": {func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Cf-Access-Domain", "console.example.com")
			w.WriteHeader(http.StatusForbidden)
		}, doorClosed},
		"another page": {func(w http.ResponseWriter, r *http.Request) {
			io.WriteString(w, `{"status":"ok","request_id":"x"}`)
		}, doorUnknown},
		"the page of a tunnel that is down": {func(w http.ResponseWriter, r *http.Request) {
			http.Error(w, "error code: 1033", 530)
		}, doorSilent},
		"a tunnel that goes away meanwhile": {func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/api/v1/healthz" {
				redgres.ServeHTTP(w, r)
				return
			}
			http.Error(w, "bad gateway", http.StatusBadGateway)
		}, doorSilent},
		"a limit on the way": {func(w http.ResponseWriter, r *http.Request) {
			http.Error(w, "error code: 1015", http.StatusTooManyRequests)
		}, doorSilent},
		"a check against robots": {func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Cf-Mitigated", "challenge")
			w.WriteHeader(http.StatusForbidden)
		}, doorSilent},
		"the sign-in of another provider": {func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Www-Authenticate", `Basic realm="x"`)
			w.WriteHeader(http.StatusUnauthorized)
		}, doorUnknown},
		"sent somewhere else": {func(w http.ResponseWriter, r *http.Request) {
			if r.Host != "console.example.com" {
				t.Errorf("a redirect to %s was followed", r.Host)
			}
			http.Redirect(w, r, "https://elsewhere.example.net/", http.StatusFound)
		}, doorUnknown},
		"an endless answer": {func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set(requestIDHeader, "x")
			for range 200 {
				if _, err := w.Write(bytes.Repeat([]byte("a"), 64<<10)); err != nil {
					return
				}
			}
		}, doorUnknown},
	} {
		t.Run(title, func(t *testing.T) {
			client := doorTo(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodGet || r.Header.Get("Cookie") != "" || r.Header.Get("Authorization") != "" || r.URL.RawQuery != "" {
					t.Errorf("the look sends more than it should: %s %s %v", r.Method, r.URL, r.Header)
				}
				tc.handler(w, r)
			}))
			if got := askDoor(t.Context(), client, "console.example.com"); got != tc.want {
				t.Fatalf("got %s, want %s", got, tc.want)
			}
		})
	}
	// A certificate that nobody vouches for is not the way a stranger takes.
	client := doorTo(t, redgres)
	client.Transport.(*http.Transport).TLSClientConfig = nil
	if got := askDoor(t.Context(), client, "console.example.com"); got != doorSilent {
		t.Fatalf("an untrusted certificate: %s", got)
	}
}

func TestTheDoorIsAskedAtPublicAddressesOnly(t *testing.T) {
	for address, want := range map[string]bool{
		"104.16.1.1:443": true, "[2606:4700::1]:443": true,
		"127.0.0.1:443": false, "[::1]:443": false, "10.0.0.5:443": false, "192.168.1.4:443": false, "172.20.0.1:443": false,
		"169.254.169.254:443": false, "[fe80::1]:443": false, "[fd00::1]:443": false, "[::ffff:127.0.0.1]:443": false, "0.0.0.0:443": false, "224.0.0.1:443": false, "nonsense": false,
	} {
		if err := publicAddressOnly("tcp", address, nil); (err == nil) != want {
			t.Errorf("%s: %v", address, err)
		}
	}
	reached := false
	srv := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { reached = true }))
	defer srv.Close()
	if got := askDoor(t.Context(), newDoorClient(), srv.Listener.Addr().String()); got != doorSilent || reached {
		t.Fatalf("a loopback address was asked: %s", got)
	}
}

type healthView struct {
	Certificate *certificateLook `json:"certificate"`
	Token       *tokenLook       `json:"token"`
	Door        *doorLook        `json:"door"`
	CheckedAt   time.Time        `json:"checked_at"`
}

func getHealth(t *testing.T, handler http.Handler, cookie string) healthView {
	t.Helper()
	rec := serve(handler, authed(http.MethodGet, "/api/v1/domain/health", cookie, "", ""))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET domain/health = %d %s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "test-token") || strings.Contains(rec.Body.String(), "canary") {
		t.Fatalf("the answer says too much: %s", rec.Body.String())
	}
	var out healthView
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	return out
}

// newHealthServer is a connected domain whose certificate is in use on both ports.
func newHealthServer(t *testing.T, until time.Time) (*Server, http.Handler, string, string, *cfAPI) {
	t.Helper()
	srv, handler, cookie, csrf, api := newTLSServer(t)
	srv.door = doorTo(t, http.HandlerFunc(toCloudflareAccess))
	if err := os.WriteFile(srv.cfg.TLSIssueResultFile, []byte(issuedResult), 0o644); err != nil {
		t.Fatal(err)
	}
	srv.cfg.PostgresHost = "/var/run/postgresql"
	srv.cfg.PostgresPort = showCertificate(t, until.Add(-90*oneDay), until, "db.example.com", "rs.example.com")
	srv.cfg.PostgresPooledPort = showCertificate(t, until.Add(-90*oneDay), until, "db.example.com", "rs.example.com")
	return srv, handler, cookie, csrf, api
}

func writeRenewal(t *testing.T, srv *Server, body string) {
	t.Helper()
	path := filepath.Join(filepath.Dir(srv.cfg.TLSIssueResultFile), "renewal.result")
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(tmp, path); err != nil {
		t.Fatal(err)
	}
}

func TestDomainHealth(t *testing.T) {
	until := days(80)
	srv, handler, cookie, _, _ := newHealthServer(t, until)
	got := getHealth(t, handler, cookie)
	if got.Certificate == nil || got.Certificate.State != certificateValid || !got.Certificate.NotAfter.Equal(until) || got.Certificate.Problem != nil {
		t.Fatalf("certificate = %+v", got.Certificate)
	}
	if got.Token == nil || got.Token.State != tokenWorks || got.Door == nil || got.Door.State != doorClosed {
		t.Fatalf("token = %+v, door = %+v", got.Token, got.Door)
	}
	if trouble, looked := srv.domainTrouble(); !looked || !trouble.CertificateUntil.Equal(until) || trouble.CertificateEnding || !trouble.OpenSince.IsZero() || !trouble.TokenRefusedSince.IsZero() {
		t.Fatalf("trouble = %+v", trouble)
	}
}

func TestDomainHealthFindsWhatIsWrong(t *testing.T) {
	srv, handler, cookie, _, api := newHealthServer(t, days(10))
	var logged bytes.Buffer
	srv.log = slog.New(slog.NewTextHandler(&logged, nil))
	srv.door = doorTo(t, srv.Handler())
	api.before = func(*http.Request) int { return http.StatusForbidden }
	writeRenewal(t, srv, "looked_at=2026-12-28T10:00:00Z\nuntil="+days(85).Format(time.RFC3339)+"\nrenewal_at=2026-12-28T09:00:00Z\nrenewal_failed=credentials\n")
	got := getHealth(t, handler, cookie)
	if c := got.Certificate; c == nil || c.State != certificateOld || c.RenewedUntil == nil || c.Problem == nil || c.Problem.What != "renewal" || c.Problem.Code != "credentials" {
		t.Fatalf("certificate = %+v", got.Certificate)
	}
	if got.Token.State != tokenRefused || got.Door.State != doorOpen {
		t.Fatalf("token = %+v, door = %+v", got.Token, got.Door)
	}
	first, _ := srv.domainTrouble()
	if first.OpenSince.IsZero() || first.TokenRefusedSince.IsZero() {
		t.Fatalf("trouble = %+v", first)
	}
	if told, err := srv.watchDomain(t.Context()); err != nil || !told.Open || !told.TokenRefused || !told.CertificateEnding {
		t.Fatalf("the alerts hear %+v, %v", told, err)
	}

	// Later nobody answers. That is no news about the door or the token.
	srv.door = doorTo(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { panic(http.ErrAbortHandler) }))
	api.before = func(*http.Request) int { return http.StatusBadGateway }
	srv.domainWatch.forget()
	got = getHealth(t, handler, cookie)
	if got.Token.State != tokenUnknown || got.Door.State != doorSilent {
		t.Fatalf("token = %+v, door = %+v", got.Token, got.Door)
	}
	if again, _ := srv.domainTrouble(); again != first {
		t.Fatalf("trouble = %+v, was %+v", again, first)
	}
	if n := strings.Count(logged.String(), "domain.door"); n != 1 {
		t.Fatalf("the open door is in the log %d times:\n%s", n, logged.String())
	}

	srv.door = doorTo(t, http.HandlerFunc(toCloudflareAccess))
	api.before = nil
	srv.domainWatch.forget()
	getHealth(t, handler, cookie)
	if after, _ := srv.domainTrouble(); !after.OpenSince.IsZero() || !after.TokenRefusedSince.IsZero() {
		t.Fatalf("trouble = %+v", after)
	}
}

// The error page of a tunnel that is away says nothing about the door, and neither does a
// start of the console with nobody there. What was told stays, until somebody has looked.
func TestWhoDoesNotAnswerEndsNoTrouble(t *testing.T) {
	srv, _, _, _, api := newHealthServer(t, days(10))
	now := time.Now()
	wrong := func(srv *Server) string {
		t.Helper()
		srv.domainWatch.forget()
		if _, err := srv.lookAtDomain(t.Context()); err != nil {
			t.Fatal(err)
		}
		srv.lookAfter(t.Context(), now)
		now = now.Add(watch.Every)
		var ids []string
		for _, f := range srv.alerts.watcher.Findings(now, nil) {
			ids = append(ids, string(f.ID)+f.Params.Reason)
		}
		return strings.Join(ids, " ")
	}
	const all = "console_open certificate domain_token"
	srv.door = doorTo(t, srv.Handler())
	api.before = func(*http.Request) int { return http.StatusForbidden }
	if got := wrong(srv); got != all {
		t.Fatalf("wrong: %q", got)
	}

	works := srv.cfg
	srv.door = doorTo(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { http.Error(w, "error code: 1033", 530) }))
	api.before = func(*http.Request) int { return http.StatusBadGateway }
	srv.cfg.PostgresPort, srv.cfg.PostgresPooledPort = closedPort(t), ""
	if got := wrong(srv); got != all {
		t.Errorf("while nobody answers: %q", got)
	}
	again := New(srv.cfg, srv.db, nil, srv.log, nil, nil)
	again.door, again.cloudflare = srv.door, srv.cloudflare
	if got := wrong(again); got != all {
		t.Errorf("while nobody answers after a restart: %q", got)
	}

	// The certificate is still the old one, and Cloudflare Access is not what came.
	again.door = doorTo(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "https://sign-in.example.net/", http.StatusFound)
	}))
	again.cfg.PostgresPort, api.before = works.PostgresPort, nil
	if got := wrong(again); got != "certificate" {
		t.Errorf("with another sign-in in front: %q", got)
	}
	again.cfg.PostgresPort = showCertificate(t, days(-1), days(89), "db.example.net")
	if got := wrong(again); got != "certificateother" {
		t.Errorf("with the certificate of another name: %q", got)
	}
	again.cfg.PostgresPort = closedPort(t)
	if got := wrong(again); got != "certificateother" {
		t.Errorf("while PostgreSQL does not answer: %q", got)
	}
	again.cfg.PostgresPort = showCertificate(t, days(-1), days(89), "db.example.com")
	if got := wrong(again); got != "" {
		t.Errorf("all is well, but %q", got)
	}
}

func closedPort(t *testing.T) string {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	_, port, _ := net.SplitHostPort(listener.Addr().String())
	return port
}

// Programs refuse these certificates now, so the next look is not a day away.
func TestAWrongCertificateIsTrouble(t *testing.T) {
	for _, state := range []string{certificateOther, certificateNoTLS} {
		srv, _ := testServer(t, nil)
		srv.noteDomainTrouble(domainLook{Certificate: &certificateLook{State: state}})
		trouble := srv.domainWatch.trouble
		if trouble.CertificateWrong != state || !trouble.any() || !trouble.CertificateKnown {
			t.Errorf("%s: %+v", state, trouble)
		}
		finding := watch.Finding{ID: watch.CertificateEnds, Params: watch.Params{Reason: state}}
		if said := watch.Sentence(finding, time.Now()); strings.Contains(said, "runs out") {
			t.Errorf("%s: %q", state, said)
		}
	}
}

func TestDomainHealthNamesTheRightThatIsMissing(t *testing.T) {
	srv, handler, cookie, _, api := newHealthServer(t, days(80))
	api.before = func(r *http.Request) int {
		if strings.Contains(r.URL.Path, "/dns_records/") {
			return http.StatusForbidden
		}
		return 0
	}
	if got := getHealth(t, handler, cookie); got.Token.State != tokenLacksRight || got.Token.Right != cloudflare.RightDNS {
		t.Fatalf("token = %+v", got.Token)
	}
	if now, _ := srv.domainTrouble(); now.TokenRefusedSince.IsZero() {
		t.Fatal("without this right nothing is renewed")
	}

	api.before = func(r *http.Request) int {
		if strings.Contains(r.URL.Path, "/access/apps/") {
			return http.StatusForbidden
		}
		return 0
	}
	srv.domainWatch.forget()
	if got := getHealth(t, handler, cookie); got.Token.State != tokenLacksRight || got.Token.Right != cloudflare.RightAccess {
		t.Fatalf("token = %+v", got.Token)
	}
	if now, _ := srv.domainTrouble(); !now.TokenRefusedSince.IsZero() {
		t.Fatal("the certificate needs no right for Access")
	}
}

// After a sign-in with OAuth certbot still has the token of before.
func TestDomainHealthChecksTheTokenOfTheCertificateToo(t *testing.T) {
	srv, handler, cookie, _, api := newHealthServer(t, days(80))
	srv.cloudflare, srv.cloudflareAPI = nil, api.srv.URL
	if err := tlsops.WriteCloudflareDNSCredentials(srv.cfg.CertbotDNSCredentialsFile, "older-token"); err != nil {
		t.Fatal(err)
	}
	api.before = func(r *http.Request) int {
		if r.Header.Get("Authorization") == "Bearer older-token" {
			return http.StatusForbidden
		}
		return 0
	}
	if got := getHealth(t, handler, cookie); got.Token.State != tokenRefused {
		t.Fatalf("token = %+v", got.Token)
	}
}

func TestDomainHealthIsAskedOnceAMinute(t *testing.T) {
	srv, handler, cookie, _, api := newHealthServer(t, days(80))
	first := getHealth(t, handler, cookie)
	api.mu.Lock()
	calls := len(api.calls)
	api.mu.Unlock()
	if again := getHealth(t, handler, cookie); !again.CheckedAt.Equal(first.CheckedAt) {
		t.Fatal("a second visitor within a minute made a new look")
	}
	api.mu.Lock()
	defer api.mu.Unlock()
	if len(api.calls) != calls {
		t.Fatalf("Cloudflare was asked again: %q", api.calls[calls:])
	}
	if srv.domainWatch.busy != nil {
		t.Fatal("a look is still marked as under way")
	}
}

// A look that began before a change says nothing about what is there now.
func TestDomainHealthForgetsALookThatAChangeOvertook(t *testing.T) {
	srv, handler, cookie, _, api := newHealthServer(t, days(80))
	began, goOn := make(chan struct{}), make(chan struct{})
	first := true
	api.before = func(r *http.Request) int {
		if r.URL.Path == "/zones" && first {
			first = false
			close(began)
			<-goOn
			return http.StatusForbidden
		}
		return 0
	}
	done := make(chan healthView, 1)
	go func() { done <- getHealth(t, handler, cookie) }()
	<-began
	dep, err := (domainStore{srv.db}).Get(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	dep.DisconnectPending = true
	if err := (domainStore{srv.db}).Save(t.Context(), dep); err != nil {
		t.Fatal(err)
	}
	srv.domainWatch.forget()
	close(goOn)
	got := <-done
	if got.Token.State != tokenWorks {
		t.Fatalf("token = %+v", got.Token)
	}
	if got.Certificate != nil || got.Door != nil {
		t.Fatalf("the new look is about the domain of before: %+v", got)
	}
}

// The next domain has nothing to do with what was wrong with the last one.
func TestDomainHealthForgetsADomainThatIsGone(t *testing.T) {
	srv, handler, cookie, csrf, api := newHealthServer(t, days(80))
	srv.door = doorTo(t, srv.Handler())
	getHealth(t, handler, cookie)
	if now, _ := srv.domainTrouble(); now.OpenSince.IsZero() {
		t.Fatal("the open door was not found")
	}
	api.before = nil
	srv.cfg.TLSIssueRequestFile = "" // no root job to wait for
	rec := serve(handler, authed(http.MethodDelete, "/api/v1/domain", cookie, csrf, ""))
	if rec.Code != http.StatusOK {
		t.Fatalf("disconnect: %d %s", rec.Code, rec.Body.String())
	}
	if trouble, _ := srv.domainTrouble(); trouble != (domainTrouble{}) {
		t.Fatalf("trouble = %+v", trouble)
	}
	if srv.domainWatch.good {
		t.Fatal("the look at the last domain would be shown for the next one")
	}
}

func TestDomainHealthWithoutADomain(t *testing.T) {
	srv, handler, cookie, _, api := newCFServer(t)
	rec := serve(handler, authed(http.MethodGet, "/api/v1/domain/health", cookie, "", ""))
	if rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), noDomainMessage) {
		t.Fatalf("%d %s", rec.Code, rec.Body.String())
	}
	if rec := serve(handler, httptest.NewRequest(http.MethodGet, "/api/v1/domain/health", nil)); rec.Code != http.StatusUnauthorized {
		t.Fatalf("without a session: %d", rec.Code)
	}
	if len(api.calls) != 0 {
		t.Fatalf("Cloudflare was asked: %q", api.calls)
	}
	// Set up by hand: Redgres has no token and no certificate, but the door counts.
	srv.door = doorTo(t, http.HandlerFunc(toCloudflareAccess))
	if err := (domainStore{srv.db}).Save(t.Context(), deployment{ZoneName: "example.com", ConsoleHostname: "console.example.com", DBHostname: "db.example.com", RSHostname: "rs.example.com", DNSProvider: "manual"}); err != nil {
		t.Fatal(err)
	}
	if got := getHealth(t, handler, cookie); got.Certificate != nil || got.Token != nil || got.Door == nil || got.Door.State != doorClosed {
		t.Fatalf("%+v", got)
	}
}

func TestDomainHealthWhileADisconnectWaits(t *testing.T) {
	srv, handler, cookie, _, _ := newHealthServer(t, days(80))
	dep, err := (domainStore{srv.db}).Get(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	dep.DisconnectPending = true
	if err := (domainStore{srv.db}).Save(t.Context(), dep); err != nil {
		t.Fatal(err)
	}
	if got := getHealth(t, handler, cookie); got.Certificate != nil || got.Door != nil || got.Token == nil || got.Token.State != tokenWorks {
		t.Fatalf("%+v", got)
	}
}

// A disconnect that Cloudflare refuses leaves the console where it was, and nobody looks at
// its door meanwhile.
func TestADisconnectThatWaitsDoesNotCloseTheDoor(t *testing.T) {
	srv, handler, cookie, csrf, api := newHealthServer(t, days(80))
	srv.door = doorTo(t, srv.Handler())
	getHealth(t, handler, cookie)
	api.before = func(*http.Request) int { return http.StatusForbidden }
	if rec := serve(handler, authed(http.MethodDelete, "/api/v1/domain", cookie, csrf, "")); rec.Code != http.StatusForbidden {
		t.Fatalf("disconnect: %d %s", rec.Code, rec.Body.String())
	}
	srv.domainWatch.forget()
	if got := getHealth(t, handler, cookie); got.Door != nil {
		t.Fatalf("door = %+v", got.Door)
	}
	if told, err := srv.watchDomain(t.Context()); err != nil || !told.Open || told.DoorUnknown {
		t.Fatalf("the alerts hear %+v, %v", told, err)
	}
	again := New(srv.cfg, srv.db, nil, srv.log, nil, nil)
	again.door, again.cloudflare = srv.door, srv.cloudflare
	if _, err := again.lookAtDomain(t.Context()); err != nil {
		t.Fatal(err)
	}
	if told, err := again.watchDomain(t.Context()); err != nil || !told.DoorUnknown {
		t.Fatalf("after a restart the alerts hear %+v, %v", told, err)
	}
}

func TestWatchDomainEndsWithTheConsole(t *testing.T) {
	srv, _ := testServer(t, nil)
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { srv.WatchDomain(ctx); close(done) }()
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("WatchDomain goes on")
	}
}
