package httpapi

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"

	"github.com/SSujitX/redgres/internal/cloudflare"
)

const (
	existingResourcesMessage = "Existing Cloudflare resources use these hostnames"
	sharedAccessAppMessage   = "An existing Access application also protects other hostnames; change it in Cloudflare first"
)

// domainApply creates the Cloudflare side of a deployment and can undo it.
type domainApply struct {
	s         *Server
	r         *http.Request
	client    cloudflare.Client
	zone      string
	hosts     domainHostnames
	origin    string
	originIP  string
	greySpecs []struct {
		Type    string
		Content string
	}
	replace bool

	dep         deployment
	query       cloudflare.ExistingQuery
	existing    []cloudflare.Existing
	replaced    int
	unknown     bool // a create may have succeeded although its reply was lost
	tunnelToken bool // the connector credential was written
	leftovers   []leftover
}

func (a *domainApply) auditMetadata() map[string]any {
	out := map[string]any{"zone": a.zone}
	if a.replaced > 0 {
		out["replaced_count"] = a.replaced
	}
	if len(a.leftovers) > 0 {
		out["leftover_count"] = len(a.leftovers)
	}
	return out
}

func (a *domainApply) fail(err error) *domainFailure { return a.s.cfFailure(a.r, err) }

func (a *domainApply) failCreate(err error) *domainFailure {
	a.unknown = a.unknown || createOutcomeUnknown(err)
	return a.fail(err)
}

func (a *domainApply) unavailable(message string) *domainFailure {
	return &domainFailure{status: http.StatusServiceUnavailable, code: CodeDependencyUnavailable, message: message}
}

func (a *domainApply) create(ctx context.Context) *domainFailure {
	z, err := a.client.DiscoverZone(ctx, a.zone)
	if errors.Is(err, cloudflare.ErrNotFound) {
		return &domainFailure{status: http.StatusNotFound, code: CodeNotFound, message: unknownZoneMessage(a.zone)}
	}
	if err != nil {
		return a.fail(err)
	}
	if !z.Active() {
		return &domainFailure{status: http.StatusConflict, code: CodeConflict, message: waitingZoneMessage(z.Name, z.NameServers)}
	}
	a.dep = deployment{
		AccountID:            z.AccountID,
		ZoneID:               z.ID,
		ZoneName:             z.Name,
		Hostname:             a.hosts.Console,
		ConsoleHostname:      a.hosts.Console,
		DBHostname:           a.hosts.DB,
		RSHostname:           a.hosts.RS,
		PgAdminHostname:      a.hosts.PgAdmin,
		RedisInsightHostname: a.hosts.RedisInsight,
		OriginIP:             a.originIP,
		TLSStatus:            "not_issued",
		DNSProvider:          "cloudflare",
	}
	if failure := a.preflight(ctx); failure != nil {
		return failure
	}

	a.s.domainActivity.Advance("create_tunnel")
	tunnel, err := a.client.CreateTunnel(ctx, z.AccountID, a.query.TunnelName)
	if err != nil {
		return a.failCreate(err)
	}
	a.dep.TunnelID = tunnel.ID
	if err := a.client.ConfigureIngressRoutes(ctx, z.AccountID, tunnel.ID, []cloudflare.IngressRoute{
		{Hostname: a.hosts.Console, Service: a.origin},
		{Hostname: a.hosts.PgAdmin, Service: defaultPgAdminTunnelOrigin},
		{Hostname: a.hosts.RedisInsight, Service: defaultRedisInsightTunnelOrigin},
	}); err != nil {
		return a.fail(err)
	}

	a.s.domainActivity.Advance("write_dns")
	target := tunnel.ID + ".cfargotunnel.com"
	if failure := a.createRecord(ctx, a.hosts.Console, "CNAME", target, true); failure != nil {
		return failure
	}
	for _, host := range []string{a.hosts.DB, a.hosts.RS} {
		for _, spec := range a.greySpecs {
			if failure := a.createRecord(ctx, host, spec.Type, spec.Content, false); failure != nil {
				return failure
			}
		}
	}
	for _, host := range []string{a.hosts.PgAdmin, a.hosts.RedisInsight} {
		if failure := a.createRecord(ctx, host, "CNAME", target, true); failure != nil {
			return failure
		}
	}

	a.s.domainActivity.Advance("create_access")
	for _, host := range a.dep.tunnelHostnames() {
		if failure := a.clearExisting(ctx, cloudflare.ExistingApp, host); failure != nil {
			return failure
		}
		app, err := a.client.CreateAccessApp(ctx, z.AccountID, host)
		if err != nil {
			return a.failCreate(err)
		}
		a.dep.AccessApps = append(a.dep.AccessApps, accessAppBinding{Hostname: host, AppID: app.ID})
		if a.dep.AccessAppID == "" {
			a.dep.AccessAppID = app.ID
		}
	}

	// Verify the resources exist in Cloudflare (API reflection only until
	// cloudflared + an Access policy are wired later).
	if err := a.client.VerifyTunnel(ctx, z.AccountID, tunnel.ID); err != nil {
		return a.fail(err)
	}
	for _, rec := range a.dep.Records {
		if err := a.client.VerifyRecord(ctx, z.ID, rec.ID); err != nil {
			return a.fail(err)
		}
	}
	for _, binding := range a.dep.AccessApps {
		if err := a.client.VerifyAccessApp(ctx, z.AccountID, binding.AppID); err != nil {
			return a.fail(err)
		}
	}

	// Persist the one-time tunnel connector credential server-side; it is never
	// returned to the browser. cloudflared loads it later from this file.
	a.s.domainActivity.Advance("store_connector")
	a.tunnelToken = true
	if err := writeTokenFile(a.s.cfg.TunnelTokenFile, tunnel.Token); err != nil {
		return a.unavailable("The connector of the tunnel could not be saved on this server. " + diskAdvice)
	}
	if a.s.cfg.CertbotDNSCredentialsFile != "" {
		if err := a.s.syncCertbotDNSCredentialsFromAPIToken(); err != nil {
			return a.unavailable("The token for the certificate could not be saved on this server. " + diskAdvice)
		}
	}
	a.s.domainActivity.Advance("save_config")
	if err := (domainStore{a.s.db}).Save(ctx, a.dep); err != nil {
		return a.unavailable(storageUnavailable)
	}
	return nil
}

// preflight is read-only. It stops the apply before any change when a hostname
// is used by something Redgres did not create (contract: never replace silently).
func (a *domainApply) preflight(ctx context.Context) *domainFailure {
	a.query = cloudflare.ExistingQuery{
		AccountID:   a.dep.AccountID,
		ZoneID:      a.dep.ZoneID,
		TunnelName:  cloudflare.TunnelName(a.hosts.Console),
		Hostnames:   []string{a.hosts.Console, a.hosts.DB, a.hosts.RS, a.hosts.PgAdmin, a.hosts.RedisInsight},
		AccessHosts: a.dep.tunnelHostnames(),
	}
	existing, err := a.client.FindExisting(ctx, a.query)
	if err != nil {
		return a.fail(err)
	}
	a.existing = existing
	conflicts, shared := map[string]string{}, map[string]string{}
	for _, item := range existing {
		if item.Leftover {
			continue
		}
		conflicts[a.hosts.fieldFor(item.Hostname)] = "exists"
		if item.Shared {
			shared[a.hosts.fieldFor(item.Hostname)] = "exists"
		}
	}
	if len(conflicts) > 0 && !a.replace {
		// This is a question to the owner, and no step that failed.
		a.s.domainActivity.Clear()
		return &domainFailure{status: http.StatusConflict, code: CodeConflict, message: existingResourcesMessage, fields: conflicts}
	}
	if len(shared) > 0 {
		return &domainFailure{status: http.StatusConflict, code: CodeConflict, message: sharedAccessAppMessage, fields: shared}
	}
	return nil
}

// clearExisting deletes what preflight found on a hostname, as late as possible.
func (a *domainApply) clearExisting(ctx context.Context, kind cloudflare.ExistingKind, hostname string) *domainFailure {
	for _, item := range a.existing {
		if item.Kind != kind || item.Hostname != hostname {
			continue
		}
		a.logReplaced(item)
		if err := a.deleteExisting(ctx, item); err != nil {
			return a.fail(err)
		}
		a.replaced++
	}
	return nil
}

// logReplaced keeps what the owner needs to restore a resource by hand. Nothing
// else remembers it once it is deleted.
func (a *domainApply) logReplaced(item cloudflare.Existing) {
	attrs := []any{
		slog.String("request_id", requestID(a.r)),
		slog.String("kind", string(item.Kind)),
		slog.String("id", item.ID),
		slog.String("name", item.Name),
	}
	if item.Kind == cloudflare.ExistingRecord {
		attrs = append(attrs,
			slog.String("type", item.Type),
			slog.String("content", item.Content),
			slog.Bool("proxied", item.Proxied),
			slog.Int("ttl", item.TTL),
		)
	}
	a.s.log.Warn("domain.replaced", attrs...)
}

func (a *domainApply) deleteExisting(ctx context.Context, item cloudflare.Existing) error {
	switch item.Kind {
	case cloudflare.ExistingTunnel:
		return deleteCFTunnel(ctx, a.client, a.dep.AccountID, item.ID)
	case cloudflare.ExistingApp:
		return deleteCF(ctx, func(ctx context.Context) error {
			return a.client.DeleteAccessApp(ctx, a.dep.AccountID, item.ID)
		})
	default:
		return deleteCF(ctx, func(ctx context.Context) error {
			return a.client.DeleteRecord(ctx, a.dep.ZoneID, item.ID)
		})
	}
}

func (a *domainApply) createRecord(ctx context.Context, hostname, recordType, content string, proxied bool) *domainFailure {
	if failure := a.clearExisting(ctx, cloudflare.ExistingRecord, hostname); failure != nil {
		return failure
	}
	rec, err := a.client.CreateDNSRecord(ctx, a.dep.ZoneID, hostname, recordType, content, proxied, cloudflare.RecordComment(a.dep.TunnelID))
	if err != nil {
		return a.failCreate(err)
	}
	a.dep.Records = append(a.dep.Records, record{ID: rec.ID, Name: rec.Name, Type: recordType, Proxied: proxied})
	return nil
}

// compensate removes whatever this apply created. It has its own time budget,
// because the usual reason to be here is that the apply ran out of its own.
func (a *domainApply) compensate() {
	ctx, cancel := detached(a.r, a.s.domainTimeouts.cleanup)
	defer cancel()
	if a.tunnelToken {
		_ = os.Remove(a.s.cfg.TunnelTokenFile)
	}
	a.leftovers, _ = a.s.deleteDeployment(ctx, a.client, a.dep)
	if !a.unknown {
		return
	}
	// The lost resource carries our tunnel name, record comment or app name.
	existing, err := a.client.FindExisting(ctx, a.query)
	if err != nil {
		kind := "unknown"
		if errors.Is(err, cloudflare.ErrTunnelNameInUse) {
			kind = "tunnel"
		}
		a.leftovers = append(a.leftovers, leftover{kind: kind})
		return
	}
	for _, item := range existing {
		if !item.Leftover {
			continue
		}
		if err := a.deleteExisting(ctx, item); err != nil && !a.listed(item.ID) {
			a.leftovers = append(a.leftovers, leftover{kind: string(item.Kind), id: item.ID, hostname: item.Hostname})
		}
	}
}

func (a *domainApply) listed(id string) bool {
	for _, item := range a.leftovers {
		if item.id == id {
			return true
		}
	}
	return false
}

// deleteDeployment deletes every recorded Cloudflare resource, Access first and
// the tunnel last, and returns what is still there.
func (s *Server) deleteDeployment(ctx context.Context, client cloudflare.Client, dep deployment) (left []leftover, unauthorized bool) {
	note := func(kind cloudflare.ExistingKind, id, hostname string, err error) {
		if err != nil {
			left = append(left, leftover{kind: string(kind), id: id, hostname: hostname})
			unauthorized = unauthorized || cloudflare.TokenRefused(err)
		}
	}
	for _, binding := range dep.accessAppsForDisconnect() {
		if binding.AppID == "" {
			continue
		}
		if binding.PolicyID != "" {
			// Deleting the application removes its policies too; this only closes
			// access as early as possible.
			_ = deleteCF(ctx, func(ctx context.Context) error {
				return client.DeleteAccessPolicy(ctx, dep.AccountID, binding.AppID, binding.PolicyID)
			})
		}
		note(cloudflare.ExistingApp, binding.AppID, binding.Hostname, deleteCF(ctx, func(ctx context.Context) error {
			return client.DeleteAccessApp(ctx, dep.AccountID, binding.AppID)
		}))
	}
	for _, rec := range dep.Records {
		note(cloudflare.ExistingRecord, rec.ID, rec.Name, deleteCF(ctx, func(ctx context.Context) error {
			return client.DeleteRecord(ctx, dep.ZoneID, rec.ID)
		}))
	}
	if dep.TunnelID != "" {
		note(cloudflare.ExistingTunnel, dep.TunnelID, dep.consoleHostname(), deleteCFTunnel(ctx, client, dep.AccountID, dep.TunnelID))
	}
	return left, unauthorized
}

// createAccessPolicies adds the allow policy to every Access application and
// saves the deployment, or removes every policy again.
func (s *Server) createAccessPolicies(ctx context.Context, r *http.Request, client cloudflare.Client, dep *deployment, emails []string) (*domainFailure, []leftover) {
	next := *dep
	next.AccessApps = append([]accessAppBinding(nil), dep.accessAppsForDisconnect()...)
	touched := 0
	failure := func() *domainFailure {
		for i := range next.AccessApps {
			app := &next.AccessApps[i]
			touched = i + 1
			// An earlier attempt whose cleanup failed must not stay in force with
			// other email addresses.
			if err := s.removeRedgresPolicies(ctx, client, dep.AccountID, app.AppID); err != nil {
				return s.cfFailure(r, err)
			}
			policy, err := client.CreateAccessPolicy(ctx, dep.AccountID, app.AppID, emails)
			if err != nil {
				return s.cfFailure(r, err)
			}
			if err := client.VerifyAccessPolicy(ctx, dep.AccountID, app.AppID, policy.ID); err != nil {
				return s.cfFailure(r, err)
			}
			app.PolicyID = policy.ID
			if app.AppID == dep.AccessAppID {
				next.AccessPolicyID = policy.ID
			}
		}
		if err := (domainStore{s.db}).Save(ctx, next); err != nil {
			return &domainFailure{status: http.StatusServiceUnavailable, code: CodeDependencyUnavailable, message: storageUnavailable}
		}
		return nil
	}()
	if failure == nil {
		*dep = next
		return nil, nil
	}
	cleanupCtx, cancel := detached(r, s.domainTimeouts.cleanup)
	defer cancel()
	var left []leftover
	for _, app := range next.AccessApps[:touched] {
		if err := s.removeRedgresPolicies(cleanupCtx, client, dep.AccountID, app.AppID); err != nil {
			left = append(left, leftover{kind: "access_policy", id: app.AppID, hostname: app.Hostname})
		}
	}
	return failure, left
}

// removeRedgresPolicies works from the live list instead of remembered ids, so
// it also finds a policy whose create reply was lost. Redgres created the
// application, so the policy with its name is its own.
func (s *Server) removeRedgresPolicies(ctx context.Context, client cloudflare.Client, accountID, appID string) error {
	var policies []cloudflare.AccessPolicy
	if err := deleteCF(ctx, func(ctx context.Context) (err error) {
		policies, err = client.ListAccessPolicies(ctx, accountID, appID)
		return err
	}); err != nil {
		return err
	}
	for _, policy := range policies {
		if policy.Name != cloudflare.AccessPolicyName {
			continue
		}
		if err := deleteCF(ctx, func(ctx context.Context) error {
			return client.DeleteAccessPolicy(ctx, accountID, appID, policy.ID)
		}); err != nil {
			return err
		}
	}
	return nil
}
