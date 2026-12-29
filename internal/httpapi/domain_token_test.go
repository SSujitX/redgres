package httpapi

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/SSujitX/redgres/internal/tlsops"
)

func readText(t *testing.T, path string) string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func TestFirstTokenIsCheckedBeforeItIsStored(t *testing.T) {
	for title, tc := range map[string]struct {
		status  int
		zones   []map[string]any
		code    int
		message string
	}{
		"refused":              {status: http.StatusForbidden, code: http.StatusBadRequest, message: tokenRefusedMessage},
		"no domain":            {zones: []map[string]any{}, code: http.StatusBadRequest, message: tokenNoZoneMessage},
		"Cloudflare is silent": {status: http.StatusBadGateway, code: http.StatusServiceUnavailable, message: tokenNoAnswerMessage},
		"works":                {code: http.StatusOK},
	} {
		t.Run(title, func(t *testing.T) {
			srv, handler, cookie, csrf, api := newCFServer(t)
			if err := os.Remove(srv.cfg.CloudflareTokenFile); err != nil {
				t.Fatal(err)
			}
			if tc.zones != nil {
				api.zones = tc.zones
			}
			api.before = func(*http.Request) int { return tc.status }
			rec := serve(handler, authed(http.MethodPost, "/api/v1/domain/token", cookie, csrf, `{"token":"canary-new"}`))
			if rec.Code != tc.code || !strings.Contains(rec.Body.String(), tc.message) || strings.Contains(rec.Body.String(), "canary") {
				t.Fatalf("%d %s", rec.Code, rec.Body.String())
			}
			_, err := os.Stat(srv.cfg.CloudflareTokenFile)
			if stored := err == nil; stored != (tc.code == http.StatusOK) {
				t.Fatalf("stored = %v", stored)
			}
			if len(api.mutations()) != 0 {
				t.Fatalf("the check changed something: %q", api.mutations())
			}
		})
	}
}

// newReplaceServer is a connected domain with a certificate in use, and every token goes
// to the fake Cloudflare as itself.
func newReplaceServer(t *testing.T) (*Server, http.Handler, string, string, *cfAPI) {
	t.Helper()
	srv, handler, cookie, csrf, api := newHealthServer(t, days(80))
	srv.cloudflare, srv.cloudflareAPI = nil, api.srv.URL
	return srv, handler, cookie, csrf, api
}

func replaceBody(password string) string {
	return `{"token":"canary-new","owner_password":"` + password + `"}`
}

func TestReplaceTokenRefusals(t *testing.T) {
	for title, tc := range map[string]struct {
		password string
		before   func(r *http.Request) int
		zones    []map[string]any
		code     int
		says     string
		asked    bool
	}{
		"no password":    {code: http.StatusForbidden, says: CodeReauthRequired},
		"wrong password": {password: "not-it", code: http.StatusForbidden, says: CodeReauthRequired},
		"refused":        {password: ownerPassword, before: func(*http.Request) int { return 403 }, code: http.StatusBadRequest, says: tokenRefusedMessage, asked: true},
		"another domain": {password: ownerPassword, zones: []map[string]any{}, code: http.StatusBadRequest, says: "does not reach example.com", asked: true},
		"can only read":  {password: ownerPassword, before: func(r *http.Request) int { return map[bool]int{true: 403}[r.Method == http.MethodPatch] }, code: http.StatusBadRequest, says: "Zone, DNS, Edit", asked: true},
		"no tunnel": {password: ownerPassword, before: func(r *http.Request) int {
			return map[bool]int{true: 403}[strings.Contains(r.URL.Path, "/cfd_tunnel/")]
		}, code: http.StatusBadRequest, says: "Cloudflare Tunnel", asked: true},
		"Cloudflare down": {password: ownerPassword, before: func(*http.Request) int { return 502 }, code: http.StatusServiceUnavailable, says: tokenNoAnswerMessage, asked: true},
	} {
		t.Run(title, func(t *testing.T) {
			srv, handler, cookie, csrf, api := newReplaceServer(t)
			dns := readText(t, srv.cfg.CertbotDNSCredentialsFile)
			api.before = tc.before
			if tc.zones != nil {
				api.zones = tc.zones
			}
			asked := len(api.calls)
			rec := serve(handler, authed(http.MethodPost, "/api/v1/domain/token", cookie, csrf, replaceBody(tc.password)))
			if rec.Code != tc.code || !strings.Contains(rec.Body.String(), tc.says) || strings.Contains(rec.Body.String(), "canary") {
				t.Fatalf("%d %s", rec.Code, rec.Body.String())
			}
			if got := readText(t, srv.cfg.CloudflareTokenFile); got != "test-token" {
				t.Fatalf("the token that worked was replaced by %q", got)
			}
			if got := readText(t, srv.cfg.CertbotDNSCredentialsFile); got != dns {
				t.Fatalf("the token of the certificate was replaced")
			}
			if _, err := os.Stat(srv.cfg.TLSIssueRequestFile); err == nil {
				t.Fatal("the root job was asked")
			}
			if tc.asked != (len(api.calls) > asked) {
				t.Fatalf("asked Cloudflare: %q", api.calls[asked:])
			}
			if got := auditCount(t, srv, "domain.token.set", "failure"); got != 1 {
				t.Fatalf("audit failures = %d", got)
			}
		})
	}
}

func startReplace(t *testing.T, srv *Server, handler http.Handler, cookie, csrf string) (id string) {
	t.Helper()
	rec := serve(handler, authed(http.MethodPost, "/api/v1/domain/token", cookie, csrf, replaceBody(ownerPassword)))
	if rec.Code != http.StatusAccepted || !strings.Contains(rec.Body.String(), `"in_progress"`) || strings.Contains(rec.Body.String(), "canary") {
		t.Fatalf("%d %s", rec.Code, rec.Body.String())
	}
	request := readText(t, srv.cfg.TLSIssueRequestFile)
	id, found := strings.CutPrefix(request, "new_token\n")
	if id = strings.TrimSpace(id); !found || len(id) != 32 {
		t.Fatalf("request = %q", request)
	}
	return id
}

// answerRequest plays the root job for a request with an id.
func answerRequest(t *testing.T, srv *Server, id, result string) {
	t.Helper()
	if err := os.Remove(srv.cfg.TLSIssueRequestFile); err != nil {
		t.Fatal(err)
	}
	writeRenewal(t, srv, "looked_at="+time.Now().UTC().Format(time.RFC3339)+"\nanswer="+id+"\n"+result)
}

func activityStep(t *testing.T, handler http.Handler, cookie, operation string) domainActivityStep {
	t.Helper()
	var view domainView
	eventually(t, operation+" to finish", func() bool {
		view = getDomain(t, handler, cookie)
		return view.Activity != nil && view.Activity.Operation == operation && !view.Activity.InProgress
	})
	return view.Activity.Steps[0]
}

// When the root job was at work. The console says nothing about a trial of long ago.
var anHourAgo, justNow = time.Now().UTC().Add(-time.Hour).Format(time.RFC3339), time.Now().UTC().Format(time.RFC3339)

func TestReplaceToken(t *testing.T) {
	srv, handler, cookie, csrf, api := newReplaceServer(t)
	before := api.counts()
	id := startReplace(t, srv, handler, cookie, csrf)
	if got := readText(t, srv.cfg.CloudflareTokenFile); got != "canary-new" {
		t.Fatalf("token file = %q", got)
	}
	if got := readText(t, srv.cfg.CertbotDNSCredentialsFile); got != "dns_cloudflare_api_token = canary-new\n" {
		t.Fatalf("token of the certificate = %q", got)
	}
	if after := api.counts(); after != before {
		t.Fatalf("Cloudflare had %s, has %s", before, after)
	}
	if view := getDomain(t, handler, cookie); view.Activity == nil || view.Activity.Operation != "token" || !view.Activity.InProgress || view.Activity.Steps[0].ID != "try_renewal" {
		t.Fatalf("activity = %+v", view.Activity)
	}
	if rec := serve(handler, authed(http.MethodPost, "/api/v1/domain/token", cookie, csrf, replaceBody(ownerPassword))); rec.Code != http.StatusConflict {
		t.Fatalf("a second token meanwhile = %d %s", rec.Code, rec.Body.String())
	}
	answerRequest(t, srv, id, "trial_at="+anHourAgo+"\n")
	if step := activityStep(t, handler, cookie, "token"); step.State != domainActivityDone {
		t.Fatalf("step = %+v", step)
	}
	if got := auditCount(t, srv, "domain.token.set", "success"); got != 1 {
		t.Fatalf("audit = %d", got)
	}
	for _, row := range auditRows(t, srv) {
		if strings.Contains(row, "canary") {
			t.Fatalf("the token is in the audit list: %s", row)
		}
	}
}

func TestReplaceTokenSaysWhenTheTrialFailed(t *testing.T) {
	srv, handler, cookie, csrf, _ := newReplaceServer(t)
	answerRequest(t, srv, startReplace(t, srv, handler, cookie, csrf), "trial_at="+anHourAgo+"\ntrial_failed=dns\n")
	if step := activityStep(t, handler, cookie, "token"); step.State != domainActivityFailed || step.FailureCode != "dns" {
		t.Fatalf("step = %+v", step)
	}
	if got := readText(t, srv.cfg.CloudflareTokenFile); got != "canary-new" {
		t.Fatalf("the checked token is gone: %q", got)
	}
	if got := getHealth(t, handler, cookie); got.Certificate.State != certificateValid || got.Certificate.Problem == nil || got.Certificate.Problem.What != "trial" {
		t.Fatalf("certificate = %+v", got.Certificate)
	}
}

func TestReplaceTokenWithoutAnAnswerOfTheRootJob(t *testing.T) {
	srv, handler, cookie, csrf, _ := newReplaceServer(t)
	srv.domainTimeouts.tlsIssue = 50 * time.Millisecond
	startReplace(t, srv, handler, cookie, csrf)
	if step := activityStep(t, handler, cookie, "token"); step.State != domainActivityFailed || step.FailureCode != string(tlsops.IssueFailureDependency) {
		t.Fatalf("step = %+v", step)
	}
	if _, err := os.Stat(srv.cfg.TLSIssueRequestFile); err == nil {
		t.Fatal("the request stays and blocks every later change")
	}

	// The hourly look finds the token and tries it. Only a trial that works ends the failure.
	later := time.Now().UTC().Add(2 * time.Second).Format(time.RFC3339)
	writeRenewal(t, srv, "looked_at="+later+"\ntrial_at="+later+"\ntrial_failed=dns\n")
	if step := activityStep(t, handler, cookie, "token"); step.State != domainActivityFailed {
		t.Fatalf("step = %+v", step)
	}
	writeRenewal(t, srv, "looked_at="+later+"\ntrial_at="+later+"\n")
	if step := activityStep(t, handler, cookie, "token"); step.State != domainActivityDone || step.ID != "try_renewal" || step.FailureCode != "" {
		t.Fatalf("step = %+v", step)
	}
}

// certbot can work for a quarter of an hour, and the new token waits behind it.
func TestReplaceTokenWaitsForARenewalOfTheRootJob(t *testing.T) {
	for _, name := range []string{"renewal.running", "active.request"} {
		t.Run(name, func(t *testing.T) {
			srv, handler, cookie, csrf, _ := newReplaceServer(t)
			srv.domainTimeouts.tlsIssue, srv.domainTimeouts.tlsClaim = 250*time.Millisecond, 250*time.Millisecond
			// The job begins right after the request: a request that is worked on already
			// refuses every change of the domain.
			id := startReplace(t, srv, handler, cookie, csrf)
			works := filepath.Join(filepath.Dir(srv.cfg.TLSIssueResultFile), name)
			if err := os.WriteFile(works, nil, 0o644); err != nil {
				t.Fatal(err)
			}
			time.Sleep(700 * time.Millisecond)
			if view := getDomain(t, handler, cookie); view.Activity == nil || !view.Activity.InProgress {
				t.Fatalf("activity = %+v", view.Activity)
			}
			_ = os.Remove(works)
			answerRequest(t, srv, id, "trial_at="+anHourAgo+"\n")
			if step := activityStep(t, handler, cookie, "token"); step.State != domainActivityDone {
				t.Fatalf("step = %+v", step)
			}
		})
	}
}

// A disconnect that failed because of the token waits for exactly this, and nothing is
// renewed any more.
func TestReplaceTokenWhileADisconnectWaits(t *testing.T) {
	srv, handler, cookie, csrf, _ := newReplaceServer(t)
	dep, err := (domainStore{srv.db}).Get(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	dep.DisconnectPending = true
	if err := (domainStore{srv.db}).Save(t.Context(), dep); err != nil {
		t.Fatal(err)
	}
	rec := serve(handler, authed(http.MethodPost, "/api/v1/domain/token", cookie, csrf, replaceBody(ownerPassword)))
	if rec.Code != http.StatusOK || readText(t, srv.cfg.CloudflareTokenFile) != "canary-new" {
		t.Fatalf("%d %s", rec.Code, rec.Body.String())
	}
	if _, err := os.Stat(srv.cfg.TLSIssueRequestFile); err == nil {
		t.Fatal("the root job was asked for a trial")
	}
}

func TestReplaceTokenOfADomainSetUpByHand(t *testing.T) {
	srv, handler, cookie, csrf, api := newCFServer(t)
	if err := (domainStore{srv.db}).Save(t.Context(), deployment{ZoneName: "example.com", ConsoleHostname: "console.example.com", DNSProvider: "manual"}); err != nil {
		t.Fatal(err)
	}
	rec := serve(handler, authed(http.MethodPost, "/api/v1/domain/token", cookie, csrf, replaceBody(ownerPassword)))
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), manualDomainMessage) || len(api.calls) != 0 {
		t.Fatalf("%d %s", rec.Code, rec.Body.String())
	}
}

func startRenewal(t *testing.T, srv *Server, handler http.Handler, cookie, csrf string) (id string) {
	t.Helper()
	startTLSIssue(t, handler, cookie, csrf)
	lines := strings.Split(readText(t, srv.cfg.TLSIssueRequestFile), "\n")
	if len(lines) != 5 || lines[0] != "renew" || lines[2] != "db.example.com" || lines[3] != "rs.example.com" {
		t.Fatalf("request = %q", lines)
	}
	return lines[1]
}

// The databases keep their certificate whatever comes of it, and Cloudflare need not be
// there: a copy that failed is no matter of a token.
func TestGetItAgainRenewsWhatIsThere(t *testing.T) {
	for title, tc := range map[string]struct{ result, state, code string }{
		"goes well":                   {"renewal_at=" + anHourAgo + "\n", domainActivityDone, ""},
		"the token is dead":           {"renewal_at=" + anHourAgo + "\nrenewal_failed=credentials\n", domainActivityFailed, "credentials"},
		"PostgreSQL does not take it": {"renewal_at=" + anHourAgo + "\ncopy_failed=postgres\n", domainActivityFailed, "copy_postgres"},
		"the trial fails once more":   {"renewal_at=" + anHourAgo + "\ntrial_at=" + justNow + "\ntrial_failed=dns\n", domainActivityFailed, "dns"},
	} {
		t.Run(title, func(t *testing.T) {
			srv, handler, cookie, csrf, api := newReplaceServer(t)
			api.before = func(*http.Request) int { return http.StatusForbidden }
			asked := len(api.calls)
			answerRequest(t, srv, startRenewal(t, srv, handler, cookie, csrf), tc.result)
			if step := activityStep(t, handler, cookie, "tls"); step.State != tc.state || step.FailureCode != tc.code {
				t.Fatalf("step = %+v", step)
			}
			if len(api.calls) != asked {
				t.Fatalf("Cloudflare was asked: %q", api.calls[asked:])
			}
			if got := srv.databaseHostname(t.Context()); got != "db.example.com" {
				t.Fatalf("the connection addresses lost their name: %q", got)
			}
			outcome := map[string]string{domainActivityDone: "success", domainActivityFailed: "failure"}[tc.state]
			eventually(t, "the audit event", func() bool { return auditCount(t, srv, "domain.tls.issue", outcome) == 1 })
		})
	}
}

// The timer of the root job repairs it later, and the page must not go on about it.
func TestARepairByTheTimerEndsTheFailure(t *testing.T) {
	srv, handler, cookie, csrf, _ := newReplaceServer(t)
	answerRequest(t, srv, startRenewal(t, srv, handler, cookie, csrf), "copy_failed=pgbouncer\n")
	if step := activityStep(t, handler, cookie, "tls"); step.FailureCode != "copy_pgbouncer" {
		t.Fatalf("step = %+v", step)
	}
	writeRenewal(t, srv, "looked_at="+time.Now().UTC().Add(2*time.Second).Format(time.RFC3339)+"\n")
	if step := activityStep(t, handler, cookie, "tls"); step.State != domainActivityDone {
		t.Fatalf("step = %+v", step)
	}
}

func TestDisconnectWaitsForARenewalOfTheRootJob(t *testing.T) {
	srv, handler, cookie, csrf, _ := newReplaceServer(t)
	srv.domainTimeouts.tlsClaim = 50 * time.Millisecond
	dir := filepath.Dir(srv.cfg.TLSIssueResultFile)
	running := filepath.Join(dir, "renewal.running")
	if err := os.WriteFile(running, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	go func() {
		time.Sleep(400 * time.Millisecond)
		_ = os.Remove(srv.cfg.TLSIssueRequestFile)
		_ = os.WriteFile(filepath.Join(dir, "cleanup.result"), []byte("cleaned\n"), 0o644)
		_ = os.Remove(running)
	}()
	rec := serve(handler, authed(http.MethodDelete, "/api/v1/domain", cookie, csrf, ""))
	if rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), "root_copy_removed") {
		t.Fatalf("%d %s", rec.Code, rec.Body.String())
	}
}

// Everything that a new account and a new domain lack at Cloudflare, in the order in
// which an owner meets it.
func TestApplySaysWhatANewDomainLacks(t *testing.T) {
	srv, handler, cookie, csrf, api := newCFServer(t)
	apply := func(want int, says ...string) {
		t.Helper()
		rec := serve(handler, authed(http.MethodPost, "/api/v1/domain/apply", cookie, csrf, domainApplyBody))
		for _, text := range says {
			if rec.Code != want || !strings.Contains(rec.Body.String(), text) || strings.Contains(rec.Body.String(), "canary upstream") {
				t.Fatalf("%d %s, want %d %q", rec.Code, rec.Body.String(), want, text)
			}
		}
		if got := api.counts(); got != "tunnels=0 records=0 apps=0 policies=0" {
			t.Fatalf("left behind: %s", got)
		}
	}
	zone := api.zones[0]
	api.zones = []map[string]any{}
	apply(http.StatusNotFound, "Add the domain at Cloudflare first")
	zone["status"], zone["name_servers"] = "pending", []string{"ada.ns.cloudflare.com", "bob.ns.cloudflare.com"}
	api.zones = []map[string]any{zone}
	apply(http.StatusConflict, "example.com does not use Cloudflare yet", "ada.ns.cloudflare.com and bob.ns.cloudflare.com")
	if len(api.mutations()) != 0 {
		t.Fatalf("something was made for a domain that does not work yet: %q", api.mutations())
	}
	zone["status"] = "active"
	api.noAccess = true
	apply(http.StatusConflict, noZeroTrustMessage)
	api.noAccess = false
	if rec := serve(handler, authed(http.MethodPost, "/api/v1/domain/apply", cookie, csrf, domainApplyBody)); rec.Code != http.StatusOK {
		t.Fatalf("%d %s", rec.Code, rec.Body.String())
	}
	_ = srv
}
