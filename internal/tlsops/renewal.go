package tlsops

import (
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// What the root job (deploy/systemd/issue-tls.sh) can say about a certificate that did
// not reach a service.
const (
	CopyFailedFiles     = "files"
	CopyFailedPgBouncer = "pgbouncer"
	CopyFailedPostgres  = "postgres"
)

// Try is how one attempt at Let's Encrypt went. Failed is empty when it went well.
type Try struct {
	At         time.Time
	Failed     IssueFailureCode
	RetryAfter time.Time
}

// Renewal is what the root job found when it last looked after the certificate.
type Renewal struct {
	LookedAt   time.Time
	Answer     string    // the request that this answers, if any
	Until      time.Time // the end of the certificate on the disk
	CopyFailed string
	Renewed    Try
	Trial      Try // a renewal at the test server of Let's Encrypt, after a new token
}

// RenewalFiles are the result of the root job and the file that is there while certbot
// works without a request of the console. Both lie beside the result of an issue.
func RenewalFiles(issueResult string) (result, running string) {
	if issueResult = strings.TrimSpace(issueResult); issueResult == "" {
		return "", ""
	}
	dir := filepath.Dir(issueResult)
	return filepath.Join(dir, "renewal.result"), filepath.Join(dir, "renewal.running")
}

// ReadRenewal returns only what the root job is known to write. The second value is
// false when it never looked.
func ReadRenewal(path string) (Renewal, bool) {
	var out Renewal
	raw, err := os.ReadFile(path)
	if err != nil || len(raw) > 4096 {
		return out, false
	}
	for line := range strings.Lines(string(raw)) {
		key, value, _ := strings.Cut(strings.TrimSpace(line), "=")
		switch key {
		case "looked_at":
			out.LookedAt = resultTime(value)
		case "answer":
			if validRequestID(value) {
				out.Answer = value
			}
		case "until":
			out.Until = resultTime(value)
		case "copy_failed":
			switch value {
			case CopyFailedFiles, CopyFailedPgBouncer, CopyFailedPostgres:
				out.CopyFailed = value
			}
		case "renewal_at":
			out.Renewed.At = resultTime(value)
		case "renewal_failed":
			out.Renewed.Failed = failureCode(value)
		case "renewal_retry_after":
			out.Renewed.RetryAfter = resultTime(value)
		case "trial_at":
			out.Trial.At = resultTime(value)
		case "trial_failed":
			out.Trial.Failed = failureCode(value)
		case "trial_retry_after":
			out.Trial.RetryAfter = resultTime(value)
		}
	}
	return out, !out.LookedAt.IsZero()
}

func resultTime(value string) time.Time {
	parsed, err := time.Parse(time.RFC3339, value)
	if err != nil {
		return time.Time{}
	}
	return parsed.UTC()
}

// failureCode never loses a failure: a word that this version does not know is one, too.
func failureCode(value string) IssueFailureCode {
	if !IsIssueFailureCode(value) {
		return IssueFailureDependency
	}
	return IssueFailureCode(value)
}

// WriteRenewRequest asks the root job to renew the certificate for these names now, and
// to bring it to PostgreSQL and PgBouncer again. The answer is in the renewal result.
func WriteRenewRequest(path, id string, hostnames []string) error {
	if len(hostnames) != 2 {
		return errors.New("tls renewal requires exactly two hostnames")
	}
	lines := []string{"renew", id}
	for _, host := range hostnames {
		host = strings.TrimSpace(strings.ToLower(host))
		if !validIssueHostname(host) {
			return errors.New("invalid hostname for tls renewal")
		}
		lines = append(lines, host)
	}
	return writeRequest(path, id, lines)
}

// WriteNewTokenRequest tells the root job that the console stored another Cloudflare
// token, so it takes it over and tries a renewal with it.
func WriteNewTokenRequest(path, id string) error {
	return writeRequest(path, id, []string{"new_token", id})
}

func writeRequest(path, id string, lines []string) error {
	path = strings.TrimSpace(path)
	if path == "" {
		return errors.New("tls request path is empty")
	}
	if !validRequestID(id) {
		return errors.New("invalid request id for the tls helper")
	}
	return WriteSecretFile(path, []byte(strings.Join(lines, "\n")+"\n"))
}

func validRequestID(id string) bool {
	raw, err := hex.DecodeString(id)
	return err == nil && len(raw) == 16 && id == strings.ToLower(id)
}
