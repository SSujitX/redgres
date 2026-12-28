package httpapi

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/SSujitX/redgres/internal/cloudflare"
	"github.com/SSujitX/redgres/internal/tlsops"
)

func (s *Server) handleDomainTLSIssue(w http.ResponseWriter, r *http.Request) {
	store := domainStore{s.db}
	dep, err := store.Get(r.Context())
	if err != nil {
		if errors.Is(err, errNoDeployment) {
			s.writeError(w, r, http.StatusNotFound, CodeNotFound, noDomainMessage)
			return
		}
		s.writeError(w, r, http.StatusServiceUnavailable, CodeDependencyUnavailable, storageUnavailable)
		return
	}
	if dep.DNSProvider == "manual" {
		s.writeError(w, r, http.StatusConflict, CodeConflict, manualDomainMessage+", and so are its certificates")
		return
	}
	if dep.DBHostname == "" || dep.rsHostname() == "" {
		s.writeError(w, r, http.StatusConflict, CodeConflict, "This domain has no addresses for the databases. Disconnect it, then connect it again")
		return
	}
	creds := s.cfg.CertbotDNSCredentialsFile
	if creds == "" {
		s.writeError(w, r, http.StatusBadRequest, CodeValidationError, missingSetting("REDGRES_CERTBOT_DNS_TOKEN_FILE"))
		return
	}
	hostnames := []string{dep.DBHostname, dep.rsHostname()}
	// A certificate that is there is renewed under its name and brought to the databases
	// again. The root job can do that while Cloudflare is down or refuses the token.
	renew := s.cfg.TLSIssueRequestFile != "" && tlsops.IssueResultCovers(s.cfg.TLSIssueResultFile, hostnames)
	// A token pasted after apply must reach certbot. After an OAuth connect there
	// is no API token any more and the existing file stays in use.
	if err := s.syncCertbotDNSCredentialsFromAPIToken(); err != nil {
		if _, statErr := os.Stat(creds); statErr != nil {
			s.writeError(w, r, http.StatusBadRequest, CodeValidationError, noCloudflareTokenMessage)
			return
		}
	}
	ctx, cancel := detached(r, s.domainTimeouts.work)
	defer cancel()
	var client cloudflare.Client
	if !renew {
		if client, err = s.cloudflareClientFromConfig(ctx); err != nil {
			s.writeError(w, r, http.StatusBadRequest, CodeValidationError, noCloudflareTokenMessage)
			return
		}
	}
	job := &tlsIssueJob{
		s: s, lease: domainLeaseFrom(r), dep: dep, credentials: creds, hostnames: hostnames, renew: renew,
		actor: sessionFrom(r).Username, requestID: requestID(r), clientIP: requestClientIP(r),
	}
	queued := false
	s.beginDomainActivity("tls", "issue_tls")
	defer func() {
		if !queued {
			s.domainActivity.FailCurrent()
		}
	}()
	if err := job.audit("started"); err != nil {
		s.writeError(w, r, http.StatusServiceUnavailable, CodeDependencyUnavailable, storageUnavailable)
		return
	}
	defer func() {
		if !queued {
			_ = job.audit("failure")
		}
	}()
	if tlsops.ReadIssueResult(s.cfg.TLSIssueResultFile) == "failed" {
		failure := tlsops.ReadIssueFailure(s.cfg.TLSIssueResultFile)
		if failure.Covers(job.hostnames) && failure.Code == tlsops.IssueFailureRateLimited && failure.RetryAfter.After(time.Now().UTC()) {
			s.domainActivity.SetFailure("issue_tls", string(failure.Code), failure.RetryAfter.Format(time.RFC3339))
			s.writeError(w, r, http.StatusTooManyRequests, CodeRateLimited, "Let's Encrypt gives out no more certificates for these addresses for now. Try again after "+failure.RetryAfter.Format("2 January 2006, 15:04")+" UTC")
			return
		}
	}
	if !renew {
		for _, rec := range dep.Records {
			if err := client.VerifyRecord(ctx, dep.ZoneID, rec.ID); err != nil {
				s.writeCFError(w, r, err)
				return
			}
		}
	}
	if s.cfg.TLSIssueRequestFile != "" {
		if err := job.queue(); err != nil {
			s.log.Error("domain.tls.issue", slog.String("request_id", requestID(r)), slog.String("error", err.Error()))
			s.writeError(w, r, http.StatusServiceUnavailable, CodeDependencyUnavailable, "The certificate could not be asked for. "+diskAdvice)
			return
		}
	}
	body := map[string]any{
		"ok":         true,
		"status":     "in_progress",
		"tls":        s.domainTLSMap(dep),
		"request_id": requestID(r),
	}
	queued = true
	job.lease.detached = true
	go job.run()
	s.writeJSON(w, r, http.StatusAccepted, body)
}

// tlsIssueJob is the part of a TLS issue that outlives the HTTP request. It owns
// the domain mutation lock until it ends.
type tlsIssueJob struct {
	s           *Server
	lease       *domainLease
	dep         deployment
	hostnames   []string
	credentials string
	previous    os.FileInfo // result file before the request was queued
	renew       bool        // the certificate is there
	renewID     string      // names the request of a renewal, and its answer
	actor       string
	requestID   string
	clientIP    string
}

func (j *tlsIssueJob) audit(outcome string) error {
	meta := map[string]any{"hostname_count": len(j.hostnames)}
	if j.renew {
		meta["renewed"] = true
	}
	return j.s.audit.Record(j.actor, "domain.tls.issue", j.dep.consoleHostname(), outcome, j.requestID, j.clientIP, meta)
}

// queue writes the request for the root job.
func (j *tlsIssueJob) queue() error {
	cfg := &j.s.cfg
	if !j.renew {
		j.previous = statFile(cfg.TLSIssueResultFile)
		return tlsops.WriteTLSIssueRequest(cfg.TLSIssueRequestFile, j.hostnames)
	}
	id, err := newRequestID()
	if err != nil {
		return err
	}
	j.renewID = id
	return tlsops.WriteRenewRequest(cfg.TLSIssueRequestFile, id, j.hostnames)
}

func (j *tlsIssueJob) save() error {
	// Not the issue context: a timed-out issue must still be recorded.
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return domainStore{j.s.db}.Save(ctx, j.dep)
}

func (j *tlsIssueJob) run() {
	ok := false
	// Whatever happens below, the activity ends and the lock is freed.
	defer j.lease.release(func() {
		if ok {
			j.s.domainActivity.Succeed()
		} else {
			j.s.domainActivity.FailCurrent()
		}
	})
	defer func() {
		if rec := recover(); rec != nil {
			j.s.log.Error("panic", slog.String("type", fmt.Sprintf("%T", rec)), slog.String("request_id", j.requestID))
			j.s.domainActivity.SetFailure("issue_tls", string(tlsops.IssueFailureDependency), "")
		}
		if !ok {
			_ = j.audit("failure")
		}
	}()

	ctx, cancel := context.WithTimeout(context.Background(), j.s.domainTimeouts.tlsIssue)
	defer cancel()
	failure, err := j.issue(ctx)
	if err != nil {
		retryAfter := ""
		if !failure.RetryAfter.IsZero() {
			retryAfter = failure.RetryAfter.Format(time.RFC3339)
		}
		j.s.domainActivity.SetFailure("issue_tls", string(failure.Code), retryAfter)
		j.s.log.Warn("domain.tls.issue", slog.String("request_id", j.requestID), slog.String("failure_code", string(failure.Code)))
		if j.renew {
			return // the certificate of before is still there and in use
		}
		j.dep.TLSStatus = "failed"
		j.dep.TLSDBStatus = "failed"
		j.dep.TLSRSStatus = "failed"
		_ = j.save()
		return
	}
	j.dep.TLSStatus = "issued"
	if j.dep.TLSDBStatus == "" {
		j.dep.TLSDBStatus = "certificate_prepared"
	}
	if j.dep.TLSRSStatus == "" {
		j.dep.TLSRSStatus = "certificate_prepared"
	}
	if err := j.save(); err != nil {
		j.s.domainActivity.SetFailure("issue_tls", string(tlsops.IssueFailureDependency), "")
		return
	}
	if err := j.audit("success"); err != nil {
		j.s.domainActivity.SetFailure("issue_tls", string(tlsops.IssueFailureDependency), "")
		return
	}
	ok = true
}

// issue waits for the root helper, or runs certbot itself when no helper is
// configured, and stores the endpoint states in dep.
func (j *tlsIssueJob) issue(ctx context.Context) (tlsops.IssueFailure, error) {
	cfg := &j.s.cfg
	if j.renew {
		return j.waitRenewal(ctx)
	}
	if cfg.TLSIssueRequestFile == "" {
		dependency := tlsops.IssueFailure{Code: tlsops.IssueFailureDependency}
		issuer := tlsops.Issuer{Bin: cfg.CertbotBin, DNSCredentialsFile: j.credentials}
		if err := issuer.Issue(ctx, j.hostnames); err != nil {
			return dependency, err
		}
		j.dep.TLSDBStatus, j.dep.TLSRSStatus = "", ""
		return dependency, tlsops.VerifyCertFiles(j.hostnames, time.Now().UTC())
	}
	failure, err := waitTLSIssueResult(ctx, cfg.TLSIssueResultFile, j.hostnames, j.previous)
	if err != nil {
		if ctx.Err() != nil {
			// Nobody claimed the request. Left in place it would block every later
			// domain change. A claimed request is gone already.
			_ = os.Remove(cfg.TLSIssueRequestFile)
		}
		return failure, err
	}
	statuses := tlsops.ReadIssueEndpointStatuses(cfg.TLSIssueResultFile)
	j.dep.TLSDBStatus, j.dep.TLSRSStatus = statuses["db"], statuses["rs"]
	return failure, nil
}

func (j *tlsIssueJob) waitRenewal(ctx context.Context) (tlsops.IssueFailure, error) {
	renewal, err := j.s.waitRenewal(ctx, j.renewID)
	switch {
	case err != nil:
		return tlsops.IssueFailure{Code: tlsops.IssueFailureDependency}, err
	case renewal.Renewed.Failed != "":
		return tlsops.IssueFailure{Code: renewal.Renewed.Failed, RetryAfter: renewal.Renewed.RetryAfter}, errors.New("tls renewal failed")
	case renewal.CopyFailed != "":
		return tlsops.IssueFailure{Code: tlsops.IssueFailureCode(copyFailedCode + renewal.CopyFailed)}, errors.New("the certificate did not reach the databases")
	case renewal.Trial.Failed != "":
		// The certificate is still fresh, so certbot had nothing to renew. That the next
		// renewal will not work is what the owner asked about.
		return tlsops.IssueFailure{Code: renewal.Trial.Failed, RetryAfter: renewal.Trial.RetryAfter}, errors.New("tls renewal trial failed")
	}
	return tlsops.IssueFailure{}, nil
}

// statFile returns nil when the file does not exist.
func statFile(path string) os.FileInfo {
	info, err := os.Stat(path)
	if err != nil {
		return nil
	}
	return info
}

// fileReplaced compares with an earlier stat instead of the wall clock, because
// file timestamps can be coarser than, or behind, time.Now.
func fileReplaced(path string, previous os.FileInfo) bool {
	info := statFile(path)
	if info == nil {
		return false
	}
	return previous == nil || !info.ModTime().Equal(previous.ModTime()) || info.Size() != previous.Size() || !os.SameFile(previous, info)
}

func waitTLSIssueResult(ctx context.Context, path string, hostnames []string, previous os.FileInfo) (tlsops.IssueFailure, error) {
	if strings.TrimSpace(path) == "" {
		return tlsops.IssueFailure{Code: tlsops.IssueFailureDependency}, errors.New("tls issue result file is not configured")
	}
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	for {
		if fileReplaced(path, previous) {
			if tlsops.IssueResultCovers(path, hostnames) {
				return tlsops.IssueFailure{}, nil
			}
			if tlsops.ReadIssueResult(path) == "failed" {
				// The helper omits hostnames when it could not read the request.
				if failure := tlsops.ReadIssueFailure(path); len(failure.Hostnames) == 0 || failure.Covers(hostnames) {
					return failure, errors.New("tls issue failed")
				}
			}
		}
		select {
		case <-ctx.Done():
			return tlsops.IssueFailure{Code: tlsops.IssueFailureDependency}, ctx.Err()
		case <-ticker.C:
		}
	}
}

var errTLSHelperAbsent = errors.New("the root TLS helper did not take the request")

// waitTLSCleanup waits for the root helper as long as it has or can still take
// the request. When nobody takes it, it withdraws the request, so it neither
// blocks later domain changes nor runs after a new connect.
func (s *Server) waitTLSCleanup(ctx context.Context, result string, previous os.FileInfo) error {
	for {
		claimCtx, cancel := context.WithTimeout(ctx, s.domainTimeouts.tlsClaim)
		err := waitTLSCleanupResult(claimCtx, result, previous)
		cancel()
		if !errors.Is(err, context.DeadlineExceeded) || ctx.Err() != nil {
			return err
		}
		if s.hostTLSBusy() {
			continue // with an earlier request, or with a renewal of its own
		}
		// Fails when the helper claimed the request meanwhile.
		if os.Remove(s.cfg.TLSIssueRequestFile) == nil {
			return errTLSHelperAbsent
		}
	}
}

// hostTLSBusy reports whether the root job works, so that it takes the next request later.
func (s *Server) hostTLSBusy() bool {
	_, running := tlsops.RenewalFiles(s.cfg.TLSIssueResultFile)
	for _, path := range []string{filepath.Join(filepath.Dir(s.cfg.TLSIssueResultFile), "active.request"), running} {
		if info := statFile(path); info != nil && time.Since(info.ModTime()) <= hostTLSMaxAge {
			return true
		}
	}
	return false
}

// rootDNSCredentialCopy returns the path of the helper's own copy of the DNS
// credential, or "" when it certainly does not exist. The directory is readable
// for the application, the file is not.
func (s *Server) rootDNSCredentialCopy() string {
	path := filepath.Join(filepath.Dir(s.cfg.TLSIssueResultFile), "certbot-dns.ini")
	if _, err := os.Lstat(path); errors.Is(err, os.ErrNotExist) {
		return ""
	}
	return path
}

func waitTLSCleanupResult(ctx context.Context, path string, previous os.FileInfo) error {
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	for {
		if fileReplaced(path, previous) {
			raw, readErr := os.ReadFile(path)
			if readErr == nil && string(raw) == "cleaned\n" {
				return nil
			}
			if readErr == nil && string(raw) == "failed\n" {
				return errors.New("tls credential cleanup failed")
			}
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
}
