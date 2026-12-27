// Package cloudflare is a minimal, typed client for the Cloudflare API surface
// the Redgres Domain & Network wizard needs (PRD OPS-009, token-first). It is
// deliberately small: zone discovery, tunnels, DNS records, and Access
// applications. Live requests are not exercised by the test suite (a fake is
// used), so endpoint shapes are documented here and must be re-verified against
// Cloudflare before production sign-off.
package cloudflare

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// BaseURL is the Cloudflare v4 API root.
const BaseURL = "https://api.cloudflare.com/client/v4"

// ErrNotFound is returned when Cloudflare reports the resource does not exist.
var ErrNotFound = errors.New("cloudflare resource not found")

// ErrTunnelNameInUse is returned when a non-orphan tunnel already uses the name.
var ErrTunnelNameInUse = errors.New("cloudflare tunnel name already in use")

// ErrResourceExists is returned when a DNS record or Access application that
// this client did not create already uses the requested hostname.
var ErrResourceExists = errors.New("cloudflare resource already exists")

// Zone is the minimal zone identity the wizard needs.
type Zone struct {
	ID        string
	Name      string
	AccountID string
	// Status is "active" once the domain points to the name servers of Cloudflare.
	Status      string
	NameServers []string
}

// Active reports whether the internet asks Cloudflare about this domain.
func (z Zone) Active() bool { return z.Status == "" || z.Status == "active" }

// Tunnel is a created Cloudflare tunnel. Token is the one-time connector
// credential Cloudflare returns at creation (not retrievable later).
type Tunnel struct {
	ID    string
	Name  string
	Token string
}

// Record is a created DNS record.
type Record struct {
	ID      string
	Name    string
	Type    string
	Proxied bool
}

// AccessApp is a created Cloudflare Access application.
type AccessApp struct {
	ID     string
	Domain string
}

// AccessPolicy is an allow policy attached to an Access application.
type AccessPolicy struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// Client is the Cloudflare operations the wizard needs. A fake implements this
// for tests; HTTPClient implements it against the live API.
type Client interface {
	Zones(ctx context.Context) ([]Zone, error)
	DiscoverZone(ctx context.Context, name string) (Zone, error)
	CreateTunnel(ctx context.Context, accountID, name string) (Tunnel, error)
	ConfigureIngress(ctx context.Context, accountID, tunnelID, hostname, originHTTP string) error
	ConfigureIngressRoutes(ctx context.Context, accountID, tunnelID string, routes []IngressRoute) error
	FindExisting(ctx context.Context, q ExistingQuery) ([]Existing, error)
	CreateDNSRecord(ctx context.Context, zoneID, name, recordType, content string, proxied bool, comment string) (Record, error)
	CreateAccessApp(ctx context.Context, accountID, domain string) (AccessApp, error)
	CreateAccessPolicy(ctx context.Context, accountID, appID string, emails []string) (AccessPolicy, error)
	ListAccessPolicies(ctx context.Context, accountID, appID string) ([]AccessPolicy, error)
	DeleteTunnel(ctx context.Context, accountID, tunnelID string) error
	DeleteRecord(ctx context.Context, zoneID, recordID string) error
	DeleteAccessApp(ctx context.Context, accountID, appID string) error
	DeleteAccessPolicy(ctx context.Context, accountID, appID, policyID string) error
	VerifyTunnel(ctx context.Context, accountID, tunnelID string) error
	VerifyRecord(ctx context.Context, zoneID, recordID string) error
	RewriteRecord(ctx context.Context, zoneID, recordID string) error
	VerifyAccessApp(ctx context.Context, accountID, appID string) error
	VerifyAccessPolicy(ctx context.Context, accountID, appID, policyID string) error
}

// APIError is a Cloudflare API error envelope.
type APIError struct {
	StatusCode int
	Code       int
	Message    string
}

func (e *APIError) Error() string {
	if e == nil {
		return "<nil>"
	}
	return fmt.Sprintf("cloudflare api %d (%d): %s", e.StatusCode, e.Code, e.Message)
}

// HTTPClient calls the live Cloudflare API with a bearer token.
type HTTPClient struct {
	Token   string
	BaseURL string
	Client  *http.Client
}

func (c *HTTPClient) base() string {
	if c.BaseURL == "" {
		return BaseURL
	}
	return strings.TrimSuffix(c.BaseURL, "/")
}

func (c *HTTPClient) http() *http.Client {
	if c.Client == nil {
		return defaultHTTPClient
	}
	return c.Client
}

// defaultHTTPClient bounds a stalled connection. It never follows redirects:
// the API does not use them, and a 307 would replay a secret-bearing body.
var defaultHTTPClient = &http.Client{
	Timeout:       30 * time.Second,
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

const (
	maxResponseBytes = 16 << 20
	listPageSize     = 100
	maxListPages     = 1000
)

type resultInfo struct {
	TotalCount int `json:"total_count"`
	TotalPages int `json:"total_pages"`
}

func (c *HTTPClient) call(ctx context.Context, method, path string, body, out any) error {
	_, err := c.callInfo(ctx, method, path, body, out)
	return err
}

func (c *HTTPClient) callInfo(ctx context.Context, method, path string, body, out any) (resultInfo, error) {
	var rdr io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return resultInfo{}, err
		}
		rdr = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base()+path, rdr)
	if err != nil {
		return resultInfo{}, err
	}
	req.Header.Set("Authorization", "Bearer "+c.Token)
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.http().Do(req)
	if err != nil {
		return resultInfo{}, err
	}
	defer resp.Body.Close()

	// The DNS delete response is documented without a success field, so its
	// absence is not a failure on a 2xx status.
	var env struct {
		Success *bool `json:"success"`
		Errors  []struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
		} `json:"errors"`
		Result     json.RawMessage `json:"result"`
		ResultInfo resultInfo      `json:"result_info"`
	}
	ok := resp.StatusCode >= 200 && resp.StatusCode < 300
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxResponseBytes)).Decode(&env); err != nil {
		if !ok {
			return resultInfo{}, &APIError{StatusCode: resp.StatusCode, Message: "unreadable response"}
		}
		return resultInfo{}, err
	}
	if !ok || env.Success != nil && !*env.Success {
		code, message := 0, "unknown error"
		if len(env.Errors) > 0 {
			code, message = env.Errors[0].Code, env.Errors[0].Message
		}
		if resp.StatusCode == http.StatusNotFound || code == 1038 || code == 1002 {
			return resultInfo{}, ErrNotFound
		}
		return resultInfo{}, &APIError{StatusCode: resp.StatusCode, Code: code, Message: message}
	}
	if out != nil && len(env.Result) > 0 {
		if err := json.Unmarshal(env.Result, out); err != nil {
			return resultInfo{}, err
		}
	}
	return env.ResultInfo, nil
}

// listAll reads every page of a list endpoint. path must already contain a
// query string. It fails instead of returning a partial list, because callers
// decide from it what may be deleted.
func listAll[T any](ctx context.Context, c *HTTPClient, path string) ([]T, error) {
	var all []T
	for page := 1; page <= maxListPages; page++ {
		var items []T
		info, err := c.callInfo(ctx, http.MethodGet, fmt.Sprintf("%s&page=%d&per_page=%d", path, page, listPageSize), nil, &items)
		if err != nil {
			return nil, err
		}
		all = append(all, items...)
		switch {
		case len(items) == 0:
			return all, nil
		case info.TotalPages > 0:
			if page >= info.TotalPages {
				return all, nil
			}
		case info.TotalCount > 0:
			if len(all) >= info.TotalCount {
				return all, nil
			}
		case len(items) < listPageSize:
			return all, nil
		}
	}
	return nil, errors.New("cloudflare list has too many pages")
}

// DiscoverZone resolves a zone by name.
func (c *HTTPClient) DiscoverZone(ctx context.Context, name string) (Zone, error) {
	zones, err := c.zones(ctx, "name="+url.QueryEscape(name))
	if err != nil {
		return Zone{}, err
	}
	for _, z := range zones {
		if strings.EqualFold(z.Name, name) {
			return z, nil
		}
	}
	return Zone{}, ErrNotFound
}

// Zones returns domains that the token reaches, a page of them. None is no error: that
// is what Cloudflare answers to a token without a right to any domain.
func (c *HTTPClient) Zones(ctx context.Context) ([]Zone, error) {
	return c.zones(ctx, "per_page=50")
}

func (c *HTTPClient) zones(ctx context.Context, query string) ([]Zone, error) {
	var result []struct {
		ID          string   `json:"id"`
		Name        string   `json:"name"`
		Status      string   `json:"status"`
		NameServers []string `json:"name_servers"`
		Acct        struct {
			ID string `json:"id"`
		} `json:"account"`
	}
	if err := c.call(ctx, http.MethodGet, "/zones?"+query, nil, &result); err != nil {
		return nil, err
	}
	zones := make([]Zone, 0, len(result))
	for _, z := range result {
		zones = append(zones, Zone{ID: z.ID, Name: z.Name, AccountID: z.Acct.ID, Status: strings.ToLower(z.Status), NameServers: z.NameServers})
	}
	return zones, nil
}

// CreateTunnel creates a remotely managed tunnel (config_src=cloudflare).
// The one-time connector token is returned in result.token and must be stored
// server-side for cloudflared (never returned to the browser).
// Primary source: https://developers.cloudflare.com/cloudflare-one/networks/connectors/cloudflare-tunnel/get-started/create-remote-tunnel-api/
func (c *HTTPClient) CreateTunnel(ctx context.Context, accountID, name string) (Tunnel, error) {
	t, err := c.createTunnelOnce(ctx, accountID, name)
	if err == nil {
		return t, nil
	}
	if !isTunnelNameConflict(err) {
		return Tunnel{}, err
	}
	if delErr := c.deleteOrphanTunnelByName(ctx, accountID, name); delErr != nil {
		return Tunnel{}, delErr
	}
	return c.createTunnelOnce(ctx, accountID, name)
}

type tunnelListItem struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Status      string `json:"status"`
	Connections []any  `json:"connections"`
}

// listTunnels excludes deleted tunnels, which Cloudflare otherwise returns.
func (c *HTTPClient) listTunnels(ctx context.Context, accountID, filter string) ([]tunnelListItem, error) {
	return listAll[tunnelListItem](ctx, c, "/accounts/"+accountID+"/cfd_tunnel?is_deleted=false&"+filter)
}

func tunnelOrphan(item tunnelListItem) bool {
	if item.ID == "" || len(item.Connections) > 0 {
		return false
	}
	switch strings.ToLower(item.Status) {
	case "inactive", "down", "":
		return true
	default:
		return false
	}
}

func (c *HTTPClient) deleteOrphanTunnelByName(ctx context.Context, accountID, name string) error {
	tunnels, err := c.listTunnels(ctx, accountID, "name="+url.QueryEscape(name))
	if err != nil {
		return err
	}
	var orphans []tunnelListItem
	for _, item := range tunnels {
		if item.Name != name {
			continue
		}
		if tunnelOrphan(item) {
			orphans = append(orphans, item)
			continue
		}
		return ErrTunnelNameInUse
	}
	var lastErr error
	for _, item := range orphans {
		if err := c.DeleteTunnel(ctx, accountID, item.ID); err != nil && !errors.Is(err, ErrNotFound) {
			lastErr = err
		}
	}
	return lastErr
}

func (c *HTTPClient) createTunnelOnce(ctx context.Context, accountID, name string) (Tunnel, error) {
	var result struct {
		ID    string `json:"id"`
		Name  string `json:"name"`
		Token string `json:"token"`
	}
	body := map[string]string{"name": name, "config_src": "cloudflare"}
	if err := c.call(ctx, http.MethodPost, "/accounts/"+accountID+"/cfd_tunnel", body, &result); err != nil {
		return Tunnel{}, err
	}
	if result.ID == "" || result.Token == "" {
		return Tunnel{}, errors.New("cloudflare tunnel create returned empty id or token")
	}
	return Tunnel{ID: result.ID, Name: result.Name, Token: result.Token}, nil
}

func isTunnelNameConflict(err error) bool {
	return isAlreadyExists(err)
}

func isAlreadyExists(err error) bool {
	var apiErr *APIError
	if !errors.As(err, &apiErr) {
		return false
	}
	if apiErr.StatusCode == http.StatusConflict {
		return true
	}
	msg := strings.ToLower(apiErr.Message)
	return strings.Contains(msg, "already exists") || strings.Contains(msg, "already been taken") || apiErr.Code == 81053
}

// IngressRoute is one hostname → loopback HTTP service pair for tunnel ingress.
type IngressRoute struct {
	Hostname string
	Service  string
}

// ConfigureIngress sets remote tunnel ingress for one or more hostnames plus the
// required catch-all http_status:404 rule.
func (c *HTTPClient) ConfigureIngress(ctx context.Context, accountID, tunnelID, hostname, originHTTP string) error {
	return c.ConfigureIngressRoutes(ctx, accountID, tunnelID, []IngressRoute{{Hostname: hostname, Service: originHTTP}})
}

func (c *HTTPClient) ConfigureIngressRoutes(ctx context.Context, accountID, tunnelID string, routes []IngressRoute) error {
	if len(routes) == 0 {
		return errors.New("invalid tunnel ingress hostname or origin")
	}
	ingress := make([]map[string]any, 0, len(routes)+1)
	for _, route := range routes {
		hostname := strings.TrimSpace(strings.ToLower(route.Hostname))
		originHTTP := strings.TrimSpace(route.Service)
		if hostname == "" || !strings.HasPrefix(originHTTP, "http://") {
			return errors.New("invalid tunnel ingress hostname or origin")
		}
		ingress = append(ingress, map[string]any{
			"hostname":      hostname,
			"service":       originHTTP,
			"originRequest": map[string]any{},
		})
	}
	ingress = append(ingress, map[string]any{"service": "http_status:404"})
	body := map[string]any{
		"config": map[string]any{
			"ingress": ingress,
		},
	}
	var result any
	return c.call(ctx, http.MethodPut, "/accounts/"+accountID+"/cfd_tunnel/"+tunnelID+"/configurations", body, &result)
}

// OriginHTTPService builds the local origin URL cloudflared dials on this host.
// Always uses 127.0.0.1 with the port from REDGRES_ADDRESS (loopback UI bind).
func OriginHTTPService(listenAddr string) (string, error) {
	_, port, err := net.SplitHostPort(listenAddr)
	if err != nil || port == "" {
		return "", errors.New("invalid listen address for tunnel origin")
	}
	return "http://127.0.0.1:" + port, nil
}

// DeleteTunnel deletes a tunnel.
func (c *HTTPClient) DeleteTunnel(ctx context.Context, accountID, tunnelID string) error {
	var result any
	return c.call(ctx, http.MethodDelete, "/accounts/"+accountID+"/cfd_tunnel/"+tunnelID+"?cascade=true", nil, &result)
}

// VerifyTunnel checks a tunnel still exists. Cloudflare keeps answering for a
// deleted tunnel and sets deleted_at.
func (c *HTTPClient) VerifyTunnel(ctx context.Context, accountID, tunnelID string) error {
	var result struct {
		ID        string  `json:"id"`
		DeletedAt *string `json:"deleted_at"`
	}
	if err := c.call(ctx, http.MethodGet, "/accounts/"+accountID+"/cfd_tunnel/"+tunnelID, nil, &result); err != nil {
		return err
	}
	if result.DeletedAt != nil && *result.DeletedAt != "" {
		return ErrNotFound
	}
	return nil
}

// CreateDNSRecord creates a DNS record of the given type (CNAME, A, or AAAA).
// It never touches an existing record: a name collision is ErrResourceExists.
func (c *HTTPClient) CreateDNSRecord(ctx context.Context, zoneID, name, recordType, content string, proxied bool, comment string) (Record, error) {
	recordType = strings.ToUpper(strings.TrimSpace(recordType))
	switch recordType {
	case "CNAME", "A", "AAAA":
	default:
		return Record{}, errors.New("unsupported dns record type")
	}
	content = strings.TrimSpace(content)
	if name == "" || content == "" {
		return Record{}, errors.New("invalid dns record name or content")
	}
	var result struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	}
	body := map[string]any{
		"type":    recordType,
		"name":    name,
		"content": content,
		"proxied": proxied,
		"ttl":     1,
		"comment": comment,
	}
	if err := c.call(ctx, http.MethodPost, "/zones/"+zoneID+"/dns_records", body, &result); err != nil {
		if isAlreadyExists(err) {
			return Record{}, ErrResourceExists
		}
		return Record{}, err
	}
	if result.ID == "" {
		return Record{}, errors.New("cloudflare dns record create returned empty id")
	}
	return Record{ID: result.ID, Name: result.Name, Type: recordType, Proxied: proxied}, nil
}

// DeleteRecord deletes a DNS record.
func (c *HTTPClient) DeleteRecord(ctx context.Context, zoneID, recordID string) error {
	var result any
	return c.call(ctx, http.MethodDelete, "/zones/"+zoneID+"/dns_records/"+recordID, nil, &result)
}

// VerifyRecord checks a DNS record still exists.
func (c *HTTPClient) VerifyRecord(ctx context.Context, zoneID, recordID string) error {
	var result struct {
		ID string `json:"id"`
	}
	return c.call(ctx, http.MethodGet, "/zones/"+zoneID+"/dns_records/"+recordID, nil, &result)
}

// RewriteRecord writes the comment of a DNS record again, as it is. Nothing changes, and
// Cloudflare refuses it to a token that may only read.
func (c *HTTPClient) RewriteRecord(ctx context.Context, zoneID, recordID string) error {
	path := "/zones/" + zoneID + "/dns_records/" + recordID
	var found struct {
		Comment string `json:"comment"`
	}
	if err := c.call(ctx, http.MethodGet, path, nil, &found); err != nil {
		return err
	}
	return c.call(ctx, http.MethodPatch, path, map[string]string{"comment": found.Comment}, nil)
}

// CreateAccessApp creates a self-hosted Access application (deny-by-default
// until an operator adds an identity policy). An existing application for the
// same hostname is never touched: it is ErrResourceExists.
func (c *HTTPClient) CreateAccessApp(ctx context.Context, accountID, domain string) (AccessApp, error) {
	var result struct {
		ID     string `json:"id"`
		Domain string `json:"domain"`
	}
	body := map[string]string{"name": AccessAppName(domain), "domain": domain, "type": "self_hosted"}
	if err := c.call(ctx, http.MethodPost, "/accounts/"+accountID+"/access/apps", body, &result); err != nil {
		if isAlreadyExists(err) {
			return AccessApp{}, ErrResourceExists
		}
		return AccessApp{}, err
	}
	if result.ID == "" {
		return AccessApp{}, errors.New("cloudflare access app create returned empty id")
	}
	return AccessApp{ID: result.ID, Domain: result.Domain}, nil
}

// CreateAccessPolicy attaches an allow policy for exact emails to an Access app.
// Primary source: POST /accounts/{account_id}/access/apps/{app_id}/policies
func (c *HTTPClient) CreateAccessPolicy(ctx context.Context, accountID, appID string, emails []string) (AccessPolicy, error) {
	include := make([]map[string]any, 0, len(emails))
	for _, email := range emails {
		email = strings.TrimSpace(strings.ToLower(email))
		if email == "" {
			continue
		}
		include = append(include, map[string]any{"email": map[string]string{"email": email}})
	}
	if len(include) == 0 {
		return AccessPolicy{}, errors.New("access policy requires at least one email")
	}
	var result struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	}
	body := map[string]any{
		"name":       AccessPolicyName,
		"decision":   "allow",
		"precedence": 1,
		"include":    include,
	}
	path := "/accounts/" + accountID + "/access/apps/" + appID + "/policies"
	if err := c.call(ctx, http.MethodPost, path, body, &result); err != nil {
		return AccessPolicy{}, err
	}
	if result.ID == "" {
		return AccessPolicy{}, errors.New("cloudflare access policy create returned empty id")
	}
	return AccessPolicy{ID: result.ID, Name: result.Name}, nil
}

// ListAccessPolicies lists the policies attached to an Access application.
func (c *HTTPClient) ListAccessPolicies(ctx context.Context, accountID, appID string) ([]AccessPolicy, error) {
	return listAll[AccessPolicy](ctx, c, "/accounts/"+accountID+"/access/apps/"+appID+"/policies?")
}

// DeleteAccessApp deletes an Access application.
func (c *HTTPClient) DeleteAccessApp(ctx context.Context, accountID, appID string) error {
	var result any
	return c.call(ctx, http.MethodDelete, "/accounts/"+accountID+"/access/apps/"+appID, nil, &result)
}

// DeleteAccessPolicy deletes an Access application policy.
func (c *HTTPClient) DeleteAccessPolicy(ctx context.Context, accountID, appID, policyID string) error {
	var result any
	path := "/accounts/" + accountID + "/access/apps/" + appID + "/policies/" + policyID
	return c.call(ctx, http.MethodDelete, path, nil, &result)
}

// VerifyAccessApp checks an Access application still exists.
func (c *HTTPClient) VerifyAccessApp(ctx context.Context, accountID, appID string) error {
	var result struct {
		ID string `json:"id"`
	}
	return c.call(ctx, http.MethodGet, "/accounts/"+accountID+"/access/apps/"+appID, nil, &result)
}

// VerifyAccessPolicy checks an Access application policy still exists.
func (c *HTTPClient) VerifyAccessPolicy(ctx context.Context, accountID, appID, policyID string) error {
	var result struct {
		ID string `json:"id"`
	}
	path := "/accounts/" + accountID + "/access/apps/" + appID + "/policies/" + policyID
	return c.call(ctx, http.MethodGet, path, nil, &result)
}
