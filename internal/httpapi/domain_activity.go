package httpapi

import (
	"os"
	"sync"
	"time"

	"github.com/SSujitX/redgres/internal/tlsops"
)

const (
	domainActivityPending = "pending"
	domainActivityRunning = "running"
	domainActivityDone    = "done"
	domainActivityFailed  = "failed"
)

var domainActivityOperations = map[string]struct{}{
	"apply":          {},
	"manual_apply":   {},
	"access_policy":  {},
	"confirm_access": {},
	"tls":            {},
	"confirm":        {},
	"disconnect":     {},
}

var domainActivityLabels = map[string]string{
	"discover_zone":      "Looking up the zone",
	"create_tunnel":      "Creating the tunnel",
	"write_dns":          "Writing DNS records",
	"create_access":      "Creating Access applications",
	"store_connector":    "Storing the connector on the server",
	"queue_tls":          "Queuing certificates",
	"save_config":        "Saving the domain record",
	"write_instructions": "Preparing DNS instructions",
	"access_policy":      "Adding the Access allow policy",
	"confirm_access":     "Recording that Access is configured",
	"issue_tls":          "Issuing certificates",
	"close_bootstrap":    "Closing the bootstrap listener",
	"disconnect":         "Removing domain resources",
}

type domainActivityStep struct {
	ID          string `json:"id"`
	Label       string `json:"label"`
	State       string `json:"state"`
	FailureCode string `json:"failure_code,omitempty"`
	RetryAfter  string `json:"retry_after,omitempty"`
}

// domainActivity is in-memory, secret-safe progress for Domain mutations.
// Labels come only from domainActivityLabels. It never stores tokens, emails,
// hostnames, zone names, or raw dependency errors.
type domainActivity struct {
	mu         sync.Mutex
	operation  string
	inProgress bool
	steps      []domainActivityStep
	finishedAt time.Time
}

func (a *domainActivity) Start(operation string, ids []string) {
	if _, ok := domainActivityOperations[operation]; !ok {
		return
	}
	steps := make([]domainActivityStep, 0, len(ids))
	for _, id := range ids {
		label, ok := domainActivityLabels[id]
		if !ok {
			continue
		}
		steps = append(steps, domainActivityStep{ID: id, Label: label, State: domainActivityPending})
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.operation = operation
	a.inProgress = len(steps) > 0
	a.steps = steps
}

func (a *domainActivity) Advance(id string) {
	if _, ok := domainActivityLabels[id]; !ok {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	for i := range a.steps {
		if a.steps[i].ID == id {
			for j := 0; j < i; j++ {
				if a.steps[j].State == domainActivityRunning || a.steps[j].State == domainActivityPending {
					a.steps[j].State = domainActivityDone
				}
			}
			a.steps[i].State = domainActivityRunning
			return
		}
	}
}

// SetFailure adds only stable TLS failure state. Raw dependency output never
// enters activity snapshots.
func (a *domainActivity) SetFailure(id, code, retryAfter string) {
	if _, ok := domainActivityLabels[id]; !ok {
		return
	}
	if !tlsops.IsIssueFailureCode(code) {
		code = string(tlsops.IssueFailureDependency)
		retryAfter = ""
	}
	if code != string(tlsops.IssueFailureRateLimited) {
		retryAfter = ""
	} else if parsed, err := time.Parse(time.RFC3339, retryAfter); err != nil {
		retryAfter = ""
	} else {
		retryAfter = parsed.UTC().Format(time.RFC3339)
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	for i := range a.steps {
		if a.steps[i].ID == id {
			a.steps[i].FailureCode = code
			a.steps[i].RetryAfter = retryAfter
			return
		}
	}
}

func (a *domainActivity) Succeed() {
	a.mu.Lock()
	defer a.mu.Unlock()
	for i := range a.steps {
		if a.steps[i].State == domainActivityPending || a.steps[i].State == domainActivityRunning {
			a.steps[i].State = domainActivityDone
		}
	}
	a.inProgress = false
	a.finishedAt = time.Now()
}

func (a *domainActivity) FailCurrent() {
	a.mu.Lock()
	defer a.mu.Unlock()
	failed := false
	for i := range a.steps {
		if a.steps[i].State == domainActivityRunning {
			a.steps[i].State = domainActivityFailed
			failed = true
			break
		}
	}
	if !failed {
		for i := range a.steps {
			if a.steps[i].State == domainActivityPending {
				a.steps[i].State = domainActivityFailed
				break
			}
		}
	}
	a.inProgress = false
	a.finishedAt = time.Now()
}

func (a *domainActivity) Clear() {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.operation = ""
	a.inProgress = false
	a.steps = nil
}

func (a *domainActivity) Snapshot() (map[string]any, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.operation == "" || len(a.steps) == 0 {
		return nil, false
	}
	steps := make([]domainActivityStep, len(a.steps))
	copy(steps, a.steps)
	return map[string]any{
		"operation":   a.operation,
		"in_progress": a.inProgress,
		"steps":       steps,
	}, true
}

// failedBefore reports whether the last operation is one that failed before t.
func (a *domainActivity) failedBefore(operation string, t time.Time) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.operation != operation || a.inProgress || !a.finishedAt.Before(t) {
		return false
	}
	for _, step := range a.steps {
		if step.State == domainActivityFailed {
			return true
		}
	}
	return false
}

func (s *Server) beginDomainActivity(operation string, ids ...string) func(*bool) {
	s.domainActivity.Start(operation, ids)
	if len(ids) > 0 {
		s.domainActivity.Advance(ids[0])
	}
	return func(ok *bool) {
		if ok != nil && *ok {
			s.domainActivity.Succeed()
			return
		}
		s.domainActivity.FailCurrent()
	}
}

func (s *Server) attachDomainActivity(resp map[string]any) {
	snap, ok := s.domainActivity.Snapshot()
	if ok && snap["in_progress"] == true {
		resp["activity"] = snap
		return
	}
	if configured, _ := resp["configured"].(bool); !configured {
		if ok {
			resp["activity"] = snap
		}
		return
	}
	if ok {
		resp["activity"] = snap
	}
	pending, _ := resp["disconnect_pending"].(bool)
	if pending || resp["dns_provider"] == "manual" {
		return
	}
	// The root helper works outside this process: after an apply, a timeout, or a
	// restart its files are the only truth.
	step := domainActivityStep{ID: "issue_tls", Label: domainActivityLabels["issue_tls"]}
	hostState := s.hostTLS()
	names, _ := resp["hostnames"].(map[string]string)
	hosts := []string{names["db"], names["rs"]}
	resultFile := s.cfg.TLSIssueResultFile
	switch {
	case hostState == hostTLSRunning:
		step.State = domainActivityRunning
	case hostState == hostTLSAbandoned:
		step.State = domainActivityFailed
		step.FailureCode = string(tlsops.IssueFailureDependency)
	case tlsops.ReadIssueResult(resultFile) == "failed" && tlsops.ReadIssueFailure(resultFile).Covers(hosts):
		failure := tlsops.ReadIssueFailure(resultFile)
		step.State = domainActivityFailed
		step.FailureCode = string(failure.Code)
		if !failure.RetryAfter.IsZero() {
			step.RetryAfter = failure.RetryAfter.Format(time.RFC3339)
		}
	case tlsops.IssueResultCovers(resultFile, hosts):
		info, err := os.Stat(resultFile)
		if ok && (err != nil || !s.domainActivity.failedBefore("tls", info.ModTime())) {
			return
		}
		step.State = domainActivityDone
	default:
		return
	}
	resp["activity"] = map[string]any{
		"operation":   "tls",
		"in_progress": step.State == domainActivityRunning,
		"steps":       []domainActivityStep{step},
	}
}
