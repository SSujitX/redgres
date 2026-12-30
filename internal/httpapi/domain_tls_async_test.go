package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type domainView struct {
	TLS      map[string]string `json:"tls"`
	Activity *struct {
		Operation  string               `json:"operation"`
		InProgress bool                 `json:"in_progress"`
		Steps      []domainActivityStep `json:"steps"`
	} `json:"activity"`
}

func getDomain(t *testing.T, handler http.Handler, cookie string) domainView {
	t.Helper()
	rec := serve(handler, authed(http.MethodGet, "/api/v1/domain", cookie, "", ""))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET domain = %d %s", rec.Code, rec.Body.String())
	}
	var out domainView
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	return out
}

// tlsStep waits for the TLS operation to end and returns its only step.
func tlsStep(t *testing.T, handler http.Handler, cookie string) (domainView, domainActivityStep) {
	t.Helper()
	var view domainView
	eventually(t, "TLS activity to finish", func() bool {
		view = getDomain(t, handler, cookie)
		return view.Activity != nil && view.Activity.Operation == "tls" && !view.Activity.InProgress
	})
	return view, view.Activity.Steps[0]
}

const issuedResult = "issued\ndb.example.com\nrs.example.com\ndb_status=issued\nrs_status=certificate_prepared\n"

// newTLSServer is a configured domain whose apply-time request the helper has
// already taken, so a new issue can be queued.
func newTLSServer(t *testing.T) (*Server, http.Handler, string, string, *cfAPI) {
	t.Helper()
	srv, handler, cookie, csrf, api := newCFServer(t)
	useTLSHelper(t, srv)
	mustApply(t, handler, cookie, csrf)
	if err := os.Remove(srv.cfg.TLSIssueRequestFile); err != nil {
		t.Fatal(err)
	}
	return srv, handler, cookie, csrf, api
}

// finishTLSHelper plays the root helper: claim the request, publish a result.
func finishTLSHelper(t *testing.T, srv *Server, result string) {
	t.Helper()
	eventually(t, "TLS request", func() bool { _, err := os.Stat(srv.cfg.TLSIssueRequestFile); return err == nil })
	active := filepath.Join(filepath.Dir(srv.cfg.TLSIssueResultFile), "active.request")
	if err := os.Rename(srv.cfg.TLSIssueRequestFile, active); err != nil {
		t.Fatal(err)
	}
	tmp := srv.cfg.TLSIssueResultFile + ".tmp"
	if err := os.WriteFile(tmp, []byte(result), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(tmp, srv.cfg.TLSIssueResultFile); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(active); err != nil {
		t.Fatal(err)
	}
}

func startTLSIssue(t *testing.T, handler http.Handler, cookie, csrf string) {
	t.Helper()
	// The client goes away right after the response, as a real request does.
	ctx, cancel := context.WithCancel(context.Background())
	started := time.Now()
	rec := serve(handler, authed(http.MethodPost, "/api/v1/domain/tls/issue", cookie, csrf, `{}`).WithContext(ctx))
	cancel()
	if rec.Code != http.StatusAccepted || time.Since(started) > 5*time.Second {
		t.Fatalf("tls issue = %d after %s: %s", rec.Code, time.Since(started), rec.Body.String())
	}
	var body struct {
		OK        bool              `json:"ok"`
		Status    string            `json:"status"`
		TLS       map[string]string `json:"tls"`
		RequestID string            `json:"request_id"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if !body.OK || body.Status != "in_progress" || body.TLS["db"] == "" || body.TLS["rs"] == "" || body.RequestID == "" {
		t.Fatalf("202 body = %s", rec.Body.String())
	}
}

func TestDomainTLSIssueIsAsynchronousAndHoldsTheLock(t *testing.T) {
	srv, handler, cookie, csrf, _ := newTLSServer(t)
	startTLSIssue(t, handler, cookie, csrf)

	view := getDomain(t, handler, cookie)
	if view.Activity == nil || view.Activity.Operation != "tls" || !view.Activity.InProgress || view.Activity.Steps[0].State != domainActivityRunning {
		t.Fatalf("activity while running = %+v", view.Activity)
	}
	for _, req := range []*http.Request{
		authed(http.MethodPost, "/api/v1/domain/tls/issue", cookie, csrf, `{}`),
		authed(http.MethodPost, "/api/v1/domain/access-policy", cookie, csrf, `{"emails":["owner@example.com"]}`),
		authed(http.MethodDelete, "/api/v1/domain", cookie, csrf, ""),
	} {
		if rec := serve(handler, req); rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), `"operation_in_progress"`) {
			t.Fatalf("%s during TLS = %d %s", req.URL.Path, rec.Code, rec.Body.String())
		}
	}

	finishTLSHelper(t, srv, issuedResult)
	view, step := tlsStep(t, handler, cookie)
	if step.State != domainActivityDone || view.TLS["db"] != "issued" || view.TLS["rs"] != "certificate_prepared" {
		t.Fatalf("finished step=%+v tls=%v", step, view.TLS)
	}
	// A client that sees the end of the activity can start the next mutation.
	if rec := serve(handler, authed(http.MethodPost, "/api/v1/domain/access-policy", cookie, csrf, `{"emails":["owner@example.com"]}`)); rec.Code != http.StatusOK {
		t.Fatalf("mutation after TLS = %d %s", rec.Code, rec.Body.String())
	}
	// The failure is the second request, which came while the first one ran.
	for outcome, want := range map[string]int{"started": 1, "success": 1, "failure": 1} {
		if got := auditCount(t, srv, "domain.tls.issue", outcome); got != want {
			t.Fatalf("audit %s = %d, want %d", outcome, got, want)
		}
	}
}

func TestDomainTLSIssueReportsHelperFailure(t *testing.T) {
	srv, handler, cookie, csrf, _ := newTLSServer(t)
	startTLSIssue(t, handler, cookie, csrf)
	finishTLSHelper(t, srv, "failed\nreason=rate_limited\nhost=db.example.com\nhost=rs.example.com\nretry_after=2099-08-31T10:43:35Z\nraw=canary-secret\n")
	view, step := tlsStep(t, handler, cookie)
	if step.State != domainActivityFailed || step.FailureCode != "rate_limited" || step.RetryAfter != "2099-08-31T10:43:35Z" {
		t.Fatalf("step = %+v", step)
	}
	if view.TLS["db"] != "failed" {
		t.Fatalf("tls = %v", view.TLS)
	}
	for outcome, want := range map[string]int{"started": 1, "success": 0, "failure": 1} {
		if got := auditCount(t, srv, "domain.tls.issue", outcome); got != want {
			t.Fatalf("audit %s = %d, want %d", outcome, got, want)
		}
	}
}

// A filesystem with one-second timestamps can stamp a fresh result earlier than
// the wall clock at which the request was queued.
func TestDomainTLSIssueAcceptsCoarseResultTimestamps(t *testing.T) {
	srv, handler, cookie, csrf, _ := newTLSServer(t)
	startTLSIssue(t, handler, cookie, csrf)
	tmp := srv.cfg.TLSIssueResultFile + ".tmp"
	if err := os.WriteFile(tmp, []byte(issuedResult), 0o644); err != nil {
		t.Fatal(err)
	}
	coarse := time.Now().Truncate(time.Second).Add(-time.Second)
	if err := os.Chtimes(tmp, coarse, coarse); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(tmp, srv.cfg.TLSIssueResultFile); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(srv.cfg.TLSIssueRequestFile); err != nil {
		t.Fatal(err)
	}
	if _, step := tlsStep(t, handler, cookie); step.State != domainActivityDone {
		t.Fatalf("step = %+v", step)
	}
}

func TestDomainTLSIssueIgnoresThePreviousResult(t *testing.T) {
	srv, handler, cookie, csrf, _ := newTLSServer(t)
	if err := os.WriteFile(srv.cfg.TLSIssueResultFile, []byte("failed\nreason=dns\nhost=db.example.com\nhost=rs.example.com\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	startTLSIssue(t, handler, cookie, csrf)
	time.Sleep(300 * time.Millisecond)
	if view := getDomain(t, handler, cookie); !view.Activity.InProgress {
		t.Fatalf("stale result ended the new operation: %+v", view.Activity)
	}
	finishTLSHelper(t, srv, issuedResult)
	if _, step := tlsStep(t, handler, cookie); step.State != domainActivityDone {
		t.Fatalf("step = %+v", step)
	}
}

func TestDomainTLSIssueStorageErrorEndsTheActivity(t *testing.T) {
	srv, handler, cookie, csrf, _ := newTLSServer(t)
	startTLSIssue(t, handler, cookie, csrf)
	if _, err := srv.db.Exec(`CREATE TRIGGER no_domain_update BEFORE UPDATE ON domain_deployment BEGIN SELECT RAISE(ABORT, 'disk'); END`); err != nil {
		t.Fatal(err)
	}
	finishTLSHelper(t, srv, "issued\ndb.example.com\nrs.example.com\n")
	eventually(t, "domain mutation lock", func() bool {
		srv.domainMutationMu.Lock()
		defer srv.domainMutationMu.Unlock()
		return !srv.domainMutationActive
	})
	if auditCount(t, srv, "domain.tls.issue", "failure") != 1 {
		t.Fatal("storage error was not audited")
	}
	if view := getDomain(t, handler, cookie); view.Activity.InProgress {
		t.Fatalf("activity stuck: %+v", view.Activity)
	}
}

func TestDomainGetConvergesAfterRestartDuringTLS(t *testing.T) {
	srv, handler, cookie, csrf, _ := newTLSServer(t)
	stale := "failed\nreason=dns\nhost=db.example.com\nhost=rs.example.com\n"
	if err := os.WriteFile(srv.cfg.TLSIssueResultFile, []byte(stale), 0o644); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-time.Hour)
	if err := os.Chtimes(srv.cfg.TLSIssueResultFile, old, old); err != nil {
		t.Fatal(err)
	}
	active := filepath.Join(filepath.Dir(srv.cfg.TLSIssueResultFile), "active.request")
	if err := os.WriteFile(active, []byte("db.example.com\nrs.example.com\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	// A new process has no in-memory activity.
	srv.domainActivity.Clear()
	view := getDomain(t, handler, cookie)
	if view.Activity == nil || view.Activity.Operation != "tls" || !view.Activity.InProgress || view.Activity.Steps[0].State != domainActivityRunning {
		t.Fatalf("activity after restart = %+v", view.Activity)
	}
	if rec := serve(handler, authed(http.MethodPost, "/api/v1/domain/tls/issue", cookie, csrf, `{}`)); rec.Code != http.StatusConflict {
		t.Fatalf("issue while helper runs = %d", rec.Code)
	}
	if err := os.WriteFile(srv.cfg.TLSIssueResultFile, []byte(issuedResult), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(active); err != nil {
		t.Fatal(err)
	}
	view, step := tlsStep(t, handler, cookie)
	if step.State != domainActivityDone || view.TLS["db"] != "issued" {
		t.Fatalf("converged step=%+v tls=%v", step, view.TLS)
	}
}

func TestDomainGetDoesNotReportAnAbandonedHelperForever(t *testing.T) {
	srv, handler, cookie, _, _ := newTLSServer(t)
	if err := os.WriteFile(srv.cfg.TLSIssueRequestFile, []byte("db.example.com\nrs.example.com\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-time.Hour)
	if err := os.Chtimes(srv.cfg.TLSIssueRequestFile, old, old); err != nil {
		t.Fatal(err)
	}
	srv.domainActivity.Clear()
	if _, step := tlsStep(t, handler, cookie); step.State != domainActivityFailed || step.FailureCode != "dependency" {
		t.Fatalf("step = %+v", step)
	}
}

func TestDomainTLSIssueTimeoutUnblocksTheDomain(t *testing.T) {
	srv, handler, cookie, csrf, _ := newTLSServer(t)
	srv.domainTimeouts.tlsIssue = 200 * time.Millisecond
	startTLSIssue(t, handler, cookie, csrf)
	if _, step := tlsStep(t, handler, cookie); step.State != domainActivityFailed || step.FailureCode != "dependency" {
		t.Fatalf("step = %+v", step)
	}
	if view := getDomain(t, handler, cookie); view.TLS["db"] != "failed" {
		t.Fatalf("timed-out issue was not recorded: %v", view.TLS)
	}
	// No helper took the request; it must not block the next attempt.
	startTLSIssue(t, handler, cookie, csrf)
	tlsStep(t, handler, cookie)
}

// The helper can finish after the app gave up waiting.
func TestDomainGetShowsAResultThatArrivesAfterTheTimeout(t *testing.T) {
	srv, handler, cookie, csrf, _ := newTLSServer(t)
	srv.domainTimeouts.tlsIssue = 2 * time.Second // the helper below has to take the request before that
	startTLSIssue(t, handler, cookie, csrf)
	active := filepath.Join(filepath.Dir(srv.cfg.TLSIssueResultFile), "active.request")
	if err := os.Rename(srv.cfg.TLSIssueRequestFile, active); err != nil {
		t.Fatal(err)
	}
	eventually(t, "issue timeout", func() bool {
		activity, _ := srv.domainActivity.Snapshot()
		return activity["in_progress"] == false && auditCount(t, srv, "domain.tls.issue", "failure") == 1
	})
	if view := getDomain(t, handler, cookie); !view.Activity.InProgress {
		t.Fatalf("running helper is hidden: %+v", view.Activity)
	}
	if err := os.WriteFile(srv.cfg.TLSIssueResultFile, []byte(issuedResult), 0o644); err != nil {
		t.Fatal(err)
	}
	// The clock of a file system is a few milliseconds behind.
	later := time.Now().Add(time.Second)
	if err := os.Chtimes(srv.cfg.TLSIssueResultFile, later, later); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(active); err != nil {
		t.Fatal(err)
	}
	if view, step := tlsStep(t, handler, cookie); step.State != domainActivityDone || view.TLS["db"] != "issued" {
		t.Fatalf("step = %+v tls = %v", step, view.TLS)
	}
}

func TestDomainTLSIssuePanicFreesTheLock(t *testing.T) {
	srv, handler, cookie, csrf, _ := newTLSServer(t)
	lease, _ := srv.acquireDomainMutation(context.Background(), false, false)
	srv.domainActivity.Start("tls", []string{"issue_tls"})
	srv.domainActivity.Advance("issue_tls")
	job := &tlsIssueJob{s: srv, lease: lease, requestID: "req", actor: "admin", hostnames: []string{"db.example.com"}}
	// Comparing the result with this nil-backed FileInfo panics.
	job.previous = panicFileInfo{}
	if err := os.WriteFile(srv.cfg.TLSIssueResultFile, []byte(issuedResult), 0o644); err != nil {
		t.Fatal(err)
	}
	job.run()
	if view := getDomain(t, handler, cookie); view.Activity.InProgress {
		t.Fatalf("activity stuck: %+v", view.Activity)
	}
	if auditCount(t, srv, "domain.tls.issue", "failure") != 1 {
		t.Fatal("panic was not audited")
	}
	if rec := serve(handler, authed(http.MethodPost, "/api/v1/domain/access-policy", cookie, csrf, `{"emails":["owner@example.com"]}`)); rec.Code != http.StatusOK {
		t.Fatalf("lock still held: %d %s", rec.Code, rec.Body.String())
	}
}

type panicFileInfo struct{ os.FileInfo }
