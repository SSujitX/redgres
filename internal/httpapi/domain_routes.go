package httpapi

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/SSujitX/redgres/internal/auth"
	"github.com/SSujitX/redgres/internal/bootstrap"
	"github.com/SSujitX/redgres/internal/cloudflare"
	"github.com/SSujitX/redgres/internal/config"
	"github.com/SSujitX/redgres/internal/securefile"
	"github.com/SSujitX/redgres/internal/tlsops"
)

var errNoDeployment = errors.New("no domain deployment")

type accessAppBinding struct {
	Hostname string `json:"hostname,omitempty"`
	AppID    string `json:"app_id"`
	PolicyID string `json:"policy_id,omitempty"`
}

// deployment is the persisted, non-secret record of what the wizard created so
// disconnect can delete exactly those resources.
type deployment struct {
	AccountID             string             `json:"account_id"`
	ZoneID                string             `json:"zone_id"`
	ZoneName              string             `json:"zone_name"`
	TunnelID              string             `json:"tunnel_id"`
	AccessAppID           string             `json:"access_app_id"`
	AccessPolicyID        string             `json:"access_policy_id,omitempty"`
	AccessApps            []accessAppBinding `json:"access_apps,omitempty"`
	Records               []record           `json:"records"`
	Hostname              string             `json:"hostname"` // legacy alias for console
	ConsoleHostname       string             `json:"console_hostname,omitempty"`
	DBHostname            string             `json:"db_hostname,omitempty"`
	RSHostname            string             `json:"rs_hostname,omitempty"`
	RedisHostname         string             `json:"redis_hostname,omitempty"` // legacy raw Redis endpoint
	PgAdminHostname       string             `json:"pgadmin_hostname,omitempty"`
	RedisInsightHostname  string             `json:"redis_insight_hostname,omitempty"`
	OriginIP              string             `json:"origin_ip,omitempty"`
	TLSStatus             string             `json:"tls_status,omitempty"`
	TLSDBStatus           string             `json:"tls_db_status,omitempty"`
	TLSRSStatus           string             `json:"tls_rs_status,omitempty"`
	TLSRedisStatus        string             `json:"tls_redis_status,omitempty"`
	DNSProvider           string             `json:"dns_provider,omitempty"`
	AccessManualConfirmed bool               `json:"access_manual_confirmed,omitempty"`
	DisconnectPending     bool               `json:"disconnect_pending,omitempty"`
	DisconnectRemoteDone  bool               `json:"disconnect_remote_done,omitempty"`
}

func (d deployment) hasAccessAllowPolicy() bool {
	if d.AccessPolicyID != "" {
		return true
	}
	for _, app := range d.AccessApps {
		if app.PolicyID != "" {
			return true
		}
	}
	return false
}

func (d deployment) accessAllow() bool {
	if d.AccessManualConfirmed {
		return true
	}
	if d.AccessPolicyID != "" {
		return true
	}
	for _, app := range d.AccessApps {
		if app.PolicyID != "" {
			return true
		}
	}
	return false
}

type record struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Type    string `json:"type,omitempty"`
	Proxied bool   `json:"proxied,omitempty"`
}

func (d deployment) consoleHostname() string {
	if d.ConsoleHostname != "" {
		return d.ConsoleHostname
	}
	return d.Hostname
}

// consoleOrigin is empty when the stored hostname is not one.
func (d deployment) consoleOrigin() string {
	host := strings.ToLower(strings.TrimSpace(d.consoleHostname()))
	if !validHostname(host) {
		return ""
	}
	return "https://" + host
}

type domainStore struct{ db *sql.DB }

func (s domainStore) Get(ctx context.Context) (deployment, error) {
	var raw string
	err := s.db.QueryRowContext(ctx, `SELECT payload FROM domain_deployment WHERE id = 1`).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return deployment{}, errNoDeployment
	}
	if err != nil {
		return deployment{}, err
	}
	var d deployment
	if err := json.Unmarshal([]byte(raw), &d); err != nil {
		return deployment{}, err
	}
	d.normalizeLegacyHostnames()
	return d, nil
}

func (s domainStore) Save(ctx context.Context, d deployment) error {
	raw, err := json.Marshal(d)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx,
		`INSERT INTO domain_deployment (id, payload, updated_at) VALUES (1, ?, ?)
		 ON CONFLICT(id) DO UPDATE SET payload = excluded.payload, updated_at = excluded.updated_at`,
		string(raw), time.Now().UTC().Format(time.RFC3339Nano))
	return err
}

func (s domainStore) Clear(ctx context.Context) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM domain_deployment WHERE id = 1`)
	return err
}

func (s *Server) handleDomainGet(w http.ResponseWriter, r *http.Request) {
	// Progress is read before the state it describes. The other way round, a
	// client could see a finished operation next to the state from before it, and
	// stop polling.
	activity, hasActivity := s.domainActivity.Snapshot()
	dep, err := (domainStore{s.db}).Get(r.Context())
	if err != nil {
		if errors.Is(err, errNoDeployment) {
			resp := map[string]any{
				"configured":           false,
				"bootstrap_still_open": s.bootstrapOpen(),
				"request_id":           requestID(r),
			}
			if hasActivity {
				resp["activity"] = activity
			}
			s.writeJSON(w, r, http.StatusOK, resp)
			return
		}
		s.writeError(w, r, http.StatusServiceUnavailable, CodeDependencyUnavailable, storageUnavailable)
		return
	}
	access := "deny_by_default"
	if dep.accessAllow() {
		access = "allow"
	}
	resp := map[string]any{
		"configured":           true,
		"zone":                 dep.ZoneName,
		"hostname":             dep.consoleHostname(),
		"hostnames":            dep.hostnamesMap(),
		"origin_ip":            dep.OriginIP,
		"access":               access,
		"credential":           s.domainCredentialKind(),
		"dns_provider":         dep.DNSProvider,
		"bootstrap_still_open": s.bootstrapOpen(),
		"disconnect_pending":   dep.DisconnectPending,
		"request_id":           requestID(r),
	}
	if dep.TunnelID != "" {
		resp["tunnel_id"] = dep.TunnelID
	}
	if dep.DNSProvider == "manual" {
		if instructions, err := manualInstructionsForDep(dep); err == nil {
			resp["instructions"] = instructions
		}
	}
	if current := s.currentDomainActivity(dep, activity, hasActivity); current != nil {
		resp["activity"] = current
	}
	resp["tls"] = s.domainTLSMap(dep)
	s.writeJSON(w, r, http.StatusOK, resp)
}

func (s *Server) bootstrapOpen() bool {
	return s.bootstrapCloser != nil && s.bootstrapCloser.Open()
}

func (s *Server) handleDomainTokenSet(w http.ResponseWriter, r *http.Request) {
	if s.cfg.CloudflareTokenFile == "" {
		s.writeError(w, r, http.StatusBadRequest, CodeValidationError, "Cloudflare token file is not configured")
		return
	}
	var body struct {
		Token string `json:"token"`
	}
	if err := decodeJSON(r, &body); err != nil {
		s.writeDecodeError(w, r, err)
		return
	}
	token := strings.TrimSpace(body.Token)
	if token == "" || len(token) > 512 || strings.ContainsAny(token, " \t\r\n") {
		s.writeError(w, r, http.StatusBadRequest, CodeValidationError, "Invalid token")
		return
	}
	if err := writeTokenFile(s.cfg.CloudflareTokenFile, token); err != nil {
		_ = s.auditDomain(r, "domain.token.set", "", "failure", map[string]any{"configured": false})
		s.writeError(w, r, http.StatusServiceUnavailable, CodeDependencyUnavailable, "Cloudflare token could not be stored")
		return
	}
	if err := s.auditDomain(r, "domain.token.set", "", "success", map[string]any{"configured": true}); err != nil {
		s.writeError(w, r, http.StatusServiceUnavailable, CodeDependencyUnavailable, storageUnavailable)
		return
	}
	// The stored OAuth grant would otherwise keep winning over the token the
	// owner just pasted, which is how a revoked grant is replaced.
	if s.cfg.CloudflareOAuthTokenFile != "" {
		ctx, cancel := detached(r, 10*time.Second)
		s.revokeOAuthIfPresent(ctx)
		cancel()
		_ = os.Remove(s.cfg.CloudflareOAuthTokenFile)
	}
	s.writeJSON(w, r, http.StatusOK, map[string]any{"ok": true, "request_id": requestID(r)})
}

func (s *Server) handleDomainApply(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Zone        string            `json:"zone"`
		Hostname    string            `json:"hostname"`
		OriginIP    string            `json:"origin_ip"`
		Hostnames   map[string]string `json:"hostnames"`
		DNSProvider string            `json:"dns_provider"`
		// ReplaceExisting allows deleting DNS records and Access applications that
		// Redgres did not create but that use a requested hostname.
		ReplaceExisting bool `json:"replace_existing"`
	}
	if err := decodeJSON(r, &body); err != nil {
		s.writeDecodeError(w, r, err)
		return
	}
	if strings.TrimSpace(body.DNSProvider) == "manual" {
		s.handleDomainManualApplyBody(w, r, body.Zone, body.OriginIP, body.Hostnames)
		return
	}
	if s.cfg.CloudflareTokenFile == "" {
		s.writeError(w, r, http.StatusBadRequest, CodeValidationError, "Cloudflare token file is not configured")
		return
	}
	if s.cfg.TunnelTokenFile == "" {
		s.writeError(w, r, http.StatusBadRequest, CodeValidationError, "Tunnel token file is not configured")
		return
	}
	zone := strings.ToLower(strings.TrimSpace(body.Zone))
	hosts, err := parseDomainHostnames(zone, body.Hostname, body.Hostnames)
	if err != nil {
		s.writeError(w, r, http.StatusBadRequest, CodeValidationError, "Invalid zone or hostname")
		return
	}
	originIP := strings.TrimSpace(body.OriginIP)
	if net.ParseIP(originIP) == nil {
		s.writeError(w, r, http.StatusBadRequest, CodeValidationError, "Invalid origin IP")
		return
	}
	if !s.requireNoDeployment(w, r) {
		return
	}

	token, err := readTokenFile(s.cfg.CloudflareTokenFile)
	if err != nil || token == "" {
		s.writeError(w, r, http.StatusBadRequest, CodeValidationError, "Cloudflare token is not configured")
		return
	}
	origin, err := cloudflare.OriginHTTPService(s.cfg.Address)
	if err != nil {
		s.writeError(w, r, http.StatusInternalServerError, CodeInternal, "Internal server error")
		return
	}
	greySpecs, err := cloudflare.GreyCloudRecords(originIP)
	if err != nil {
		s.writeError(w, r, http.StatusBadRequest, CodeValidationError, "Invalid origin IP")
		return
	}

	ok := false
	finish := s.beginDomainActivity("apply",
		"discover_zone", "create_tunnel", "write_dns", "create_access", "store_connector", "save_config", "queue_tls")
	defer finish(&ok)
	run := &domainApply{
		s: s, r: r, client: s.cloudflareClient(token), zone: zone, hosts: hosts, origin: origin,
		originIP: originIP, greySpecs: greySpecs, replace: body.ReplaceExisting,
	}
	if err := s.auditDomain(r, "domain.apply", hosts.Console, "started", map[string]any{"zone": zone}); err != nil {
		s.writeError(w, r, http.StatusServiceUnavailable, CodeDependencyUnavailable, storageUnavailable)
		return
	}
	defer func() {
		if !ok {
			_ = s.auditDomain(r, "domain.apply", hosts.Console, "failure", run.auditMetadata())
		}
	}()

	ctx, cancel := detached(r, s.domainTimeouts.work)
	defer cancel()
	if failure := run.create(ctx); failure != nil {
		if run.compensate(); len(run.leftovers) > 0 {
			s.logLeftovers(r, "domain.apply", run.leftovers)
			failure.message += ". Some Cloudflare resources may remain; the next apply replaces them"
		}
		s.writeDomainFailure(w, r, failure)
		return
	}
	dep := run.dep
	// The deployment is durable from here on, so make it effective before anything
	// else can fail.
	s.activateToolPublicURLs(hosts)
	s.refreshConsoleOrigin(ctx)
	// Dispatch only after the deployment is durable. If the queue is unavailable,
	// the configured deployment and credentials remain so the owner can retry TLS
	// or disconnect without orphaning root-side work.
	s.domainActivity.Advance("queue_tls")
	if s.cfg.TLSIssueRequestFile != "" {
		if err := tlsops.WriteTLSIssueRequest(s.cfg.TLSIssueRequestFile, []string{hosts.DB, hosts.RS}); err != nil {
			s.writeError(w, r, http.StatusServiceUnavailable, CodeDependencyUnavailable, "TLS issue could not be queued")
			return
		}
	}

	success := run.auditMetadata()
	success["hostname_count"] = len(dep.hostnamesMap())
	if err := s.auditDomain(r, "domain.apply", hosts.Console, "success", success); err != nil {
		s.writeError(w, r, http.StatusServiceUnavailable, CodeDependencyUnavailable, storageUnavailable)
		return
	}
	s.log.Info("domain.apply",
		slog.String("request_id", requestID(r)),
		slog.String("zone", zone),
		slog.String("hostname", hosts.Console),
		slog.Int("hostname_count", len(dep.hostnamesMap())),
		slog.String("access", "deny_by_default"),
		slog.Bool("bootstrap_still_open", s.bootstrapOpen()),
	)
	ok = true
	s.writeJSON(w, r, http.StatusOK, map[string]any{
		"zone":                 dep.ZoneName,
		"hostname":             hosts.Console,
		"hostnames":            dep.hostnamesMap(),
		"origin_ip":            originIP,
		"tunnel_id":            dep.TunnelID,
		"bootstrap_still_open": s.bootstrapOpen(),
		"access":               "deny_by_default",
		"tls":                  dep.tlsMap(),
		"request_id":           requestID(r),
	})
}

// requireNoDeployment answers the request itself unless no domain is configured.
func (s *Server) requireNoDeployment(w http.ResponseWriter, r *http.Request) bool {
	_, err := (domainStore{s.db}).Get(r.Context())
	switch {
	case errors.Is(err, errNoDeployment):
		return true
	case err == nil:
		s.writeError(w, r, http.StatusConflict, CodeConflict, "A domain is already configured; disconnect first")
	default:
		s.writeError(w, r, http.StatusServiceUnavailable, CodeDependencyUnavailable, storageUnavailable)
	}
	return false
}

func (s *Server) handleDomainAccessPolicy(w http.ResponseWriter, r *http.Request) {
	store := domainStore{s.db}
	dep, err := store.Get(r.Context())
	if err != nil {
		if errors.Is(err, errNoDeployment) {
			s.writeError(w, r, http.StatusNotFound, CodeNotFound, "No domain configured")
			return
		}
		s.writeError(w, r, http.StatusServiceUnavailable, CodeDependencyUnavailable, storageUnavailable)
		return
	}
	if dep.DNSProvider == "manual" {
		s.writeError(w, r, http.StatusConflict, CodeConflict, "Manual DNS mode uses POST /api/v1/domain/manual/confirm-access")
		return
	}
	if dep.AccessManualConfirmed {
		s.writeError(w, r, http.StatusConflict, CodeConflict, "Manual Access is already confirmed")
		return
	}
	if dep.hasAccessAllowPolicy() {
		s.writeError(w, r, http.StatusConflict, CodeConflict, "An Access allow policy is already configured")
		return
	}
	var body struct {
		Emails []string `json:"emails"`
	}
	if err := decodeJSON(r, &body); err != nil {
		s.writeDecodeError(w, r, err)
		return
	}
	emails, err := normalizeAccessEmails(body.Emails)
	if err != nil {
		s.writeError(w, r, http.StatusBadRequest, CodeValidationError, err.Error())
		return
	}
	ctx, cancel := detached(r, s.domainTimeouts.work)
	defer cancel()
	token, err := s.resolveCloudflareBearer(ctx)
	if err != nil || token == "" {
		s.writeError(w, r, http.StatusBadRequest, CodeValidationError, "Cloudflare credentials are not configured")
		return
	}
	client := s.cloudflareClient(token)
	ok := false
	finish := s.beginDomainActivity("access_policy", "access_policy")
	defer finish(&ok)
	metadata := map[string]any{"email_count": len(emails)}
	failure, left := s.createAccessPolicies(ctx, r, client, &dep, emails)
	if failure != nil {
		if len(left) > 0 {
			s.logLeftovers(r, "domain.access.allow", left)
			metadata["leftover_count"] = len(left)
			failure.message += ". An Access allow policy may remain active in Cloudflare; retry or remove it there"
		}
		_ = s.auditDomain(r, "domain.access.allow", dep.consoleHostname(), "failure", metadata)
		s.writeDomainFailure(w, r, failure)
		return
	}
	if err := s.auditDomain(r, "domain.access.allow", dep.consoleHostname(), "success", metadata); err != nil {
		s.writeError(w, r, http.StatusServiceUnavailable, CodeDependencyUnavailable, storageUnavailable)
		return
	}
	s.log.Info("domain.access.allow",
		slog.String("request_id", requestID(r)),
		slog.String("hostname", dep.consoleHostname()),
		slog.Int("email_count", len(emails)),
	)
	ok = true
	s.writeJSON(w, r, http.StatusOK, map[string]any{
		"ok":                   true,
		"access":               "allow",
		"bootstrap_still_open": s.bootstrapOpen(),
		"request_id":           requestID(r),
	})
}

func (s *Server) handleDomainConfirmReachable(w http.ResponseWriter, r *http.Request) {
	store := domainStore{s.db}
	dep, err := store.Get(r.Context())
	if err != nil {
		if errors.Is(err, errNoDeployment) {
			s.writeError(w, r, http.StatusNotFound, CodeNotFound, "No domain configured")
			return
		}
		s.writeError(w, r, http.StatusServiceUnavailable, CodeDependencyUnavailable, storageUnavailable)
		return
	}
	if !dep.accessAllow() {
		s.writeError(w, r, http.StatusConflict, CodeConflict, "Configure Access before you close the setup address")
		return
	}
	ok := false
	finish := s.beginDomainActivity("confirm", "close_bootstrap")
	defer finish(&ok)
	ctx, cancel := detached(r, s.domainTimeouts.work)
	defer cancel()
	s.setupMu.Lock()
	willClose := s.bootstrapOpen()
	ufwRequested, failure := s.closeSetupAddress(ctx, r, sessionFrom(r).Username, dep, willClose, "button")
	s.setupMu.Unlock()
	if failure != "" {
		s.writeError(w, r, http.StatusServiceUnavailable, CodeDependencyUnavailable, failure)
		return
	}
	ufwConfigured := strings.TrimSpace(s.cfg.BootstrapUFWRemoveCmd) != ""
	ufwRemoved := false
	if ufwConfigured && ufwRequested {
		ufwRemoved = waitUFWRemoved(ctx, bootstrap.UFWRemoveRequestPath(s.cfg.SQLitePath), s.domainTimeouts.ufwWait)
	}
	if willClose {
		s.stopSetupListener()
	}
	ok = true
	s.writeJSON(w, r, http.StatusOK, map[string]any{
		"ok":                      true,
		"bootstrap_still_open":    !willClose && s.bootstrapOpen(),
		"bootstrap_closed":        willClose,
		"bootstrap_ufw_removed":   ufwRemoved,
		"bootstrap_ufw_attempted": ufwConfigured,
		"request_id":              requestID(r),
	})
}

// closeSetupAddress makes the end of the setup address durable: the settings, the
// marker, and the request to the root helper for the firewall rule. The caller holds
// setupMu, and calls stopSetupListener once nothing needs the listener any more. A
// failure is a message for the client. Nothing but the settings file can have changed
// then, so the owner can try again on the address that is still open.
//
// closed says whether the listener was open, and how what closed it.
func (s *Server) closeSetupAddress(ctx context.Context, r *http.Request, actor string, dep deployment, closed bool, how string) (ufwRequested bool, failure string) {
	hostname := dep.consoleHostname()
	record := func(outcome string, closed bool) error {
		return s.audit.Record(actor, "domain.confirm_reachable", hostname, outcome, requestID(r), requestClientIP(r), map[string]any{"bootstrap_closed": closed, "how": how})
	}
	defer func() {
		if failure != "" {
			_ = record("failure", false)
		}
	}()
	origin, rewritten := "https://"+hostname, false
	if hostname != "" {
		var err error
		rewritten, err = config.PersistBootstrapClosed(s.cfg.EnvFile, origin)
		if err != nil || !rewritten && s.liveConfig().Production() {
			return false, "The settings could not be saved, so the setup address stays open"
		}
	}
	if err := record("success", closed); err != nil {
		return false, storageUnavailable
	}
	if rewritten {
		s.updateConfig(func(c *config.Config) {
			c.BaseURL = origin
			c.CookieSecure = true
			c.BootstrapAddress = ""
		})
	}
	s.refreshConsoleOrigin(ctx)
	if request := bootstrap.UFWRemoveRequestPath(s.cfg.SQLitePath); request != "" {
		// An earlier attempt's marker must not decide this one.
		_ = os.Remove(ufwFailedPath(request))
	}
	if err := bootstrap.WriteClosedState(s.cfg.SQLitePath); err != nil {
		s.log.Error("domain.confirm_reachable",
			slog.String("request_id", requestID(r)),
			slog.String("error", "bootstrap closed state could not be written"))
		return false, ""
	}
	return s.cfg.SQLitePath != "", ""
}

// FinishSetupClose does the rest when Redgres stopped while the setup address closed:
// the settings are changed first, and the marker and the request for the firewall rule
// come after that. Settings that are not those of the stored domain were written by the
// owner and stay as they are. Call it at the start, before anything is served.
func (s *Server) FinishSetupClose(ctx context.Context) (bool, error) {
	cfg := s.liveConfig()
	if cfg.BootstrapAddress != "" || cfg.BootstrapUFWRemoveCmd == "" || !cfg.CookieSecure || bootstrap.MarkerPresent(cfg.SQLitePath) {
		return false, nil
	}
	dep, err := (domainStore{s.db}).Get(ctx)
	if errors.Is(err, errNoDeployment) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if origin := dep.consoleOrigin(); origin == "" || cfg.BaseURL != origin {
		return false, nil
	}
	err = bootstrap.WriteClosedState(cfg.SQLitePath)
	return err == nil, err
}

// stopSetupListener ends the listener in the background. It waits for requests that
// the listener still answers, the one that closes it among them (force Close remains
// the hard-cap timer path).
func (s *Server) stopSetupListener() {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		_ = s.bootstrapCloser.Shutdown(ctx)
	}()
}

// closeSetupAddressAfterSignIn closes the setup address when this sign-in shows that
// the console works over its domain (ADR-024). It takes no domain lease: a TLS issue
// holds that for minutes and has nothing to do with it. When it fails the sign-in
// goes on, and the button on Domain & Network is the other way.
func (s *Server) closeSetupAddressAfterSignIn(r *http.Request, owner string) (closed bool) {
	if !s.bootstrapOpen() || !throughTunnel(r) {
		return false
	}
	s.setupMu.Lock()
	defer s.setupMu.Unlock()
	// Two sign-ins at once: the other one closed it.
	if bootstrap.MarkerPresent(s.cfg.SQLitePath) {
		return false
	}
	ctx, cancel := detached(r, 10*time.Second)
	defer cancel()
	dep, err := (domainStore{s.db}).Get(ctx)
	if errors.Is(err, errNoDeployment) {
		return false
	}
	failure := storageUnavailable
	if err == nil {
		origin := dep.consoleOrigin()
		if origin == "" || r.Header.Get("Origin") != origin || !dep.accessAllow() || dep.DisconnectPending {
			return false
		}
		_, failure = s.closeSetupAddress(ctx, r, owner, dep, true, "sign-in")
	}
	if failure != "" {
		s.log.Error("domain.confirm_reachable",
			slog.String("request_id", requestID(r)),
			slog.String("error", failure),
			slog.String("reason", "the owner signed in over the domain, but the setup address could not be closed"),
			slog.String("action", "close it on Domain & Network"))
		return false
	}
	s.log.Info("domain.confirm_reachable",
		slog.String("request_id", requestID(r)),
		slog.String("reason", "the owner signed in over the domain, so the setup address closes"))
	return true
}

func ufwFailedPath(request string) string {
	return filepath.Join(filepath.Dir(request), "bootstrap-ufw-remove.failed")
}

// waitUFWRemoved waits for the root path unit, which alone may change the
// firewall. It removes the request on success and renames it to .failed otherwise.
func waitUFWRemoved(ctx context.Context, request string, limit time.Duration) bool {
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	for {
		if _, err := os.Lstat(request); errors.Is(err, os.ErrNotExist) {
			_, failed := os.Lstat(ufwFailedPath(request))
			return errors.Is(failed, os.ErrNotExist)
		}
		select {
		case <-ctx.Done():
			return false
		case <-ticker.C:
		}
	}
}

func normalizeAccessEmails(raw []string) ([]string, error) {
	if len(raw) == 0 {
		return nil, errors.New("At least one email is required")
	}
	if len(raw) > 8 {
		return nil, errors.New("At most 8 emails are allowed")
	}
	out := make([]string, 0, len(raw))
	seen := map[string]struct{}{}
	for _, item := range raw {
		email := strings.TrimSpace(strings.ToLower(item))
		if email == "" || len(email) > 254 || strings.ContainsAny(email, " \t\r\n") {
			return nil, errors.New("Invalid email")
		}
		at := strings.IndexByte(email, '@')
		if at < 1 || at == len(email)-1 || strings.Count(email, "@") != 1 {
			return nil, errors.New("Invalid email")
		}
		if _, ok := seen[email]; ok {
			continue
		}
		seen[email] = struct{}{}
		out = append(out, email)
	}
	if len(out) == 0 {
		return nil, errors.New("At least one email is required")
	}
	return out, nil
}

func (s *Server) handleDomainDisconnect(w http.ResponseWriter, r *http.Request) {
	store := domainStore{s.db}
	dep, err := store.Get(r.Context())
	if err != nil {
		if errors.Is(err, errNoDeployment) {
			s.writeError(w, r, http.StatusNotFound, CodeNotFound, "No domain configured")
			return
		}
		s.writeError(w, r, http.StatusServiceUnavailable, CodeDependencyUnavailable, storageUnavailable)
		return
	}
	ctx, cancel := detached(r, s.domainTimeouts.disconnect)
	defer cancel()
	ok := false
	finish := s.beginDomainActivity("disconnect", "disconnect")
	defer finish(&ok)
	sess := sessionFrom(r)
	if err := s.audit.Record(sess.Username, "domain.disconnect", dep.consoleHostname(), "started", requestID(r), requestClientIP(r), map[string]any{"zone": dep.ZoneName}); err != nil {
		s.writeError(w, r, http.StatusServiceUnavailable, CodeDependencyUnavailable, storageUnavailable)
		return
	}
	defer func() {
		if !ok {
			_ = s.audit.Record(sess.Username, "domain.disconnect", dep.consoleHostname(), "failure", requestID(r), requestClientIP(r), map[string]any{"zone": dep.ZoneName})
		}
	}()
	dep.DisconnectPending = true
	// From here on no sign-in closes the setup address, and none is in the middle of it.
	s.setupMu.Lock()
	err = store.Save(ctx, dep)
	s.setupMu.Unlock()
	if err != nil {
		s.writeError(w, r, http.StatusServiceUnavailable, CodeDependencyUnavailable, storageUnavailable)
		return
	}

	if dep.DNSProvider != "manual" && !dep.DisconnectRemoteDone {
		token, err := s.resolveCloudflareBearer(ctx)
		if err != nil || token == "" {
			s.writeError(w, r, http.StatusBadRequest, CodeValidationError, "Cloudflare credentials are not configured")
			return
		}
		client := s.cloudflareClient(token)
		if left, unauthorized := s.deleteDeployment(ctx, client, dep); len(left) > 0 {
			s.logLeftovers(r, "domain.disconnect", left)
			if unauthorized {
				s.writeError(w, r, http.StatusForbidden, CodeForbidden, "Cloudflare token is unauthorized")
				return
			}
			s.writeError(w, r, http.StatusServiceUnavailable, CodeDependencyUnavailable, "Cloudflare resources could not be fully removed")
			return
		}
	}
	if !dep.DisconnectRemoteDone {
		dep.DisconnectRemoteDone = true
		if err := store.Save(ctx, dep); err != nil {
			s.writeError(w, r, http.StatusServiceUnavailable, CodeDependencyUnavailable, storageUnavailable)
			return
		}
	}

	s.revokeOAuthIfPresent(ctx)
	rootCopyUnconfirmed := false
	if s.cfg.TLSIssueRequestFile != "" {
		cleanupResult := filepath.Join(filepath.Dir(s.cfg.TLSIssueResultFile), "cleanup.result")
		previous := statFile(cleanupResult)
		if err := tlsops.WriteTLSCredentialCleanupRequest(s.cfg.TLSIssueRequestFile); err != nil {
			s.writeError(w, r, http.StatusServiceUnavailable, CodeDependencyUnavailable, "TLS credentials could not be queued for cleanup")
			return
		}
		if s.cfg.TLSIssueResultFile != "" {
			err := s.waitTLSCleanup(ctx, cleanupResult, previous)
			if errors.Is(err, errTLSHelperAbsent) {
				if rootCopy := s.rootDNSCredentialCopy(); rootCopy != "" {
					rootCopyUnconfirmed = true
					s.log.Error("domain.disconnect.root_copy_unconfirmed",
						slog.String("request_id", requestID(r)),
						slog.String("reason", "the root TLS helper did not take the cleanup request"),
						slog.String("path", rootCopy),
						slog.String("action", "delete this file as root, or revoke the Cloudflare API token"),
					)
				}
			} else if err != nil {
				s.writeError(w, r, http.StatusServiceUnavailable, CodeDependencyUnavailable, "TLS credential cleanup did not complete")
				return
			}
		}
	}
	if err := store.Clear(ctx); err != nil {
		s.writeError(w, r, http.StatusServiceUnavailable, CodeDependencyUnavailable, storageUnavailable)
		return
	}
	if s.cfg.TunnelTokenFile != "" {
		_ = os.Remove(s.cfg.TunnelTokenFile)
	}
	s.removeCloudflareCredentialFiles()
	s.setToolPublicURLs("", "")
	s.refreshConsoleOrigin(ctx)
	meta := map[string]any{"zone": dep.ZoneName}
	body := map[string]any{"ok": true, "request_id": requestID(r)}
	if rootCopyUnconfirmed {
		meta["root_copy_removed"], body["root_copy_removed"] = false, false
	}
	if err := s.audit.Record(sess.Username, "domain.disconnect", dep.consoleHostname(), "success", requestID(r), requestClientIP(r), meta); err != nil {
		s.writeError(w, r, http.StatusServiceUnavailable, CodeDependencyUnavailable, storageUnavailable)
		return
	}
	ok = true
	s.domainActivity.Clear()
	s.writeJSON(w, r, http.StatusOK, body)
}

func (s *Server) originAllowed(r *http.Request) bool {
	return auth.SameOriginAny(r.Header.Get("Origin"), r.Header.Get("Referer"), s.consoleOrigins(r)...)
}

// hostAllowed is for reading, where a browser names no origin: it reports whether the
// request came to an address of the console. A page whose maker points its name to this
// server is the same origin for the browser, but it keeps that name.
func (s *Server) hostAllowed(r *http.Request) bool {
	return slices.ContainsFunc(s.consoleOrigins(r), func(origin string) bool {
		base, err := url.Parse(origin)
		return err == nil && base.Host != "" && strings.EqualFold(base.Host, r.Host)
	})
}

// consoleOrigins are the addresses under which this browser can have the console.
func (s *Server) consoleOrigins(r *http.Request) []string {
	bases := []string{s.liveConfig().BaseURL}
	if extra := s.configuredConsoleOrigin(r.Context()); extra != "" {
		bases = append(bases, extra)
	}
	if local := localConsoleOrigin(r); local != "" {
		bases = append(bases, local)
	}
	return bases
}

// localConsoleOrigin is the origin of a browser on this server or behind an SSH
// port forward to it. It keeps the console reachable when the public address is
// gone, for example after a disconnect. The Host must be loopback too, so a page
// that rebinds its DNS name to 127.0.0.1 does not match.
func localConsoleOrigin(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.Host)
	if err != nil || !loopbackHost(host) || !localPeer(r) {
		return ""
	}
	return "http://" + r.Host
}

// localPeer reports whether a program on this server sent the request, and not
// the tunnel, which is one too.
func localPeer(r *http.Request) bool {
	peer, _, err := net.SplitHostPort(r.RemoteAddr)
	return err == nil && loopbackHost(peer) && len(r.Header.Values("CF-Connecting-IP")) == 0
}

// throughTunnel reports whether the tunnel on this server sent the request.
func throughTunnel(r *http.Request) bool {
	peer, _, err := net.SplitHostPort(r.RemoteAddr)
	return err == nil && loopbackHost(peer) && len(r.Header.Values("CF-Connecting-IP")) == 1
}

func loopbackHost(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func (s *Server) configuredConsoleOrigin(ctx context.Context) string {
	if s.db == nil {
		return ""
	}
	dep, err := (domainStore{s.db}).Get(ctx)
	if err != nil {
		return ""
	}
	return dep.consoleOrigin()
}

func (s *Server) cloudflareClient(token string) cloudflare.Client {
	if s.cloudflare != nil {
		return s.cloudflare
	}
	return &cloudflare.HTTPClient{Token: token}
}

func (s *Server) writeCFError(w http.ResponseWriter, r *http.Request, err error) {
	s.writeDomainFailure(w, r, s.cfFailure(r, err))
}

func (s *Server) cfFailure(r *http.Request, err error) *domainFailure {
	if errors.Is(err, cloudflare.ErrNotFound) {
		return &domainFailure{status: http.StatusNotFound, code: CodeNotFound, message: "Cloudflare resource not found"}
	}
	if errors.Is(err, cloudflare.ErrTunnelNameInUse) {
		return &domainFailure{status: http.StatusConflict, code: CodeConflict, message: "Another server is still connected to this domain. Disconnect the domain there, or turn that server off, then try again."}
	}
	if errors.Is(err, cloudflare.ErrResourceExists) {
		return &domainFailure{status: http.StatusConflict, code: CodeConflict, message: existingResourcesMessage}
	}
	var apiErr *cloudflare.APIError
	if errors.As(err, &apiErr) {
		s.log.Warn("domain.cloudflare",
			slog.String("request_id", requestID(r)),
			slog.Int("status", apiErr.StatusCode),
			slog.Int("code", apiErr.Code),
		)
	}
	if unauthorizedCF(err) {
		return &domainFailure{status: http.StatusForbidden, code: CodeForbidden, message: "Cloudflare token is unauthorized"}
	}
	return &domainFailure{status: http.StatusServiceUnavailable, code: CodeDependencyUnavailable, message: "Cloudflare API error"}
}

func writeTokenFile(path, token string) error {
	return tlsops.WriteSecretFile(path, []byte(token))
}

func readTokenFile(path string) (string, error) {
	raw, err := securefile.ReadRegular(path, nil)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(raw)), nil
}

func validHostname(s string) bool {
	s = strings.ToLower(strings.TrimSpace(s))
	if len(s) == 0 || len(s) > 253 || !strings.Contains(s, ".") {
		return false
	}
	if strings.ContainsAny(s, " /:@?%#\\*") {
		return false
	}
	for _, label := range strings.Split(s, ".") {
		if label == "" || len(label) > 63 {
			return false
		}
		if label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for i := 0; i < len(label); i++ {
			c := label[i]
			if (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '-' {
				continue
			}
			return false
		}
	}
	return true
}

func (s *Server) domainTLSMap(dep deployment) map[string]string {
	tls := dep.tlsMap()
	hosts := []string{dep.DBHostname, dep.rsHostname()}
	if tlsops.IssueResultCovers(s.cfg.TLSIssueResultFile, hosts) {
		statuses := tlsops.ReadIssueEndpointStatuses(s.cfg.TLSIssueResultFile)
		tls["db"] = statuses["db"]
		tls["rs"] = statuses["rs"]
		if tls["db"] == "" {
			tls["db"] = "certificate_prepared"
		}
		if tls["rs"] == "" {
			tls["rs"] = "certificate_prepared"
		}
	} else if tlsops.ReadIssueResult(s.cfg.TLSIssueResultFile) == "failed" && tlsops.ReadIssueFailure(s.cfg.TLSIssueResultFile).Covers(hosts) {
		tls["db"] = "failed"
		tls["rs"] = "failed"
	}
	return tls
}

func (s *Server) syncCertbotDNSCredentialsFromAPIToken() error {
	if s.cfg.CertbotDNSCredentialsFile == "" {
		return errors.New("certbot dns credentials file is not configured")
	}
	token, err := readTokenFile(s.cfg.CloudflareTokenFile)
	if err != nil || token == "" {
		return errors.New("cloudflare token is not configured")
	}
	return tlsops.WriteCloudflareDNSCredentials(s.cfg.CertbotDNSCredentialsFile, token)
}

func (s *Server) domainCredentialKind() string {
	if s.cfg.CloudflareOAuthTokenFile != "" {
		if _, err := os.Stat(s.cfg.CloudflareOAuthTokenFile); err == nil {
			return "oauth"
		}
	}
	if s.cfg.CloudflareTokenFile != "" {
		if tok, err := readTokenFile(s.cfg.CloudflareTokenFile); err == nil && tok != "" {
			return "api_token"
		}
	}
	return "none"
}
