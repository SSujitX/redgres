package cloudflare

import (
	"context"
	"errors"
	"net/url"
	"regexp"
	"strings"
)

const (
	// AccessPolicyName is the name of the only policy Redgres creates.
	AccessPolicyName = "Redgres allow"

	tunnelNamePrefix    = "redgres-"
	tunnelCNAMESuffix   = ".cfargotunnel.com"
	recordCommentPrefix = "Managed by Redgres (tunnel "
	recordCommentSuffix = ")"
)

var tunnelIDPattern = regexp.MustCompile(`^[0-9a-fA-F-]{36}$`)

// TunnelName is the tunnel name Redgres uses for a console hostname.
func TunnelName(consoleHostname string) string { return tunnelNamePrefix + consoleHostname }

// AccessAppName marks an Access application as created by Redgres. It is shown
// to people on the Cloudflare login page.
func AccessAppName(hostname string) string { return "Redgres: " + hostname }

// RecordComment marks a DNS record as created by Redgres. It names the tunnel so
// a later install can tell a leftover from another live Redgres. Free zones allow
// 100 characters.
func RecordComment(tunnelID string) string {
	return recordCommentPrefix + tunnelID + recordCommentSuffix
}

func recordCommentTunnel(comment string) (string, bool) {
	rest, ok := strings.CutPrefix(comment, recordCommentPrefix)
	if !ok {
		return "", false
	}
	return strings.CutSuffix(rest, recordCommentSuffix)
}

// ExistingKind is the type of an existing Cloudflare resource.
type ExistingKind string

const (
	ExistingTunnel ExistingKind = "tunnel"
	ExistingRecord ExistingKind = "record"
	ExistingApp    ExistingKind = "access_app"
)

// ExistingQuery names the resources an apply is about to create.
type ExistingQuery struct {
	AccountID   string
	ZoneID      string
	TunnelName  string
	Hostnames   []string // hostnames that get a DNS record
	AccessHosts []string // hostnames that get an Access application
}

// Existing is a resource that already occupies a requested name.
type Existing struct {
	Kind     ExistingKind
	ID       string
	Hostname string
	// Leftover is true only when the resource is provably from a Redgres install
	// whose tunnel is no longer connected.
	Leftover bool
	// Shared is true for an Access application that also protects a hostname that
	// was not requested; deleting it would remove that protection.
	Shared bool
	// Name is the name of the record or Access application. The fields below are
	// set for records only. Together they are what the owner needs to restore it.
	Name    string
	Type    string
	Content string
	Proxied bool
	TTL     int // seconds; 1 means automatic
}

// FindExisting is read-only. It reports everything that already occupies the
// requested names, or ErrTunnelNameInUse when the tunnel name is taken by a
// connected tunnel.
//
// Field names: https://developers.cloudflare.com/api/resources/dns/subresources/records/methods/list/
// https://developers.cloudflare.com/api/resources/zero_trust/subresources/access/subresources/applications/methods/list/
// https://developers.cloudflare.com/api/resources/zero_trust/subresources/tunnels/subresources/cloudflared/methods/list/
func (c *HTTPClient) FindExisting(ctx context.Context, q ExistingQuery) ([]Existing, error) {
	tunnels, err := c.listTunnels(ctx, q.AccountID, "include_prefix="+url.QueryEscape(tunnelNamePrefix))
	if err != nil {
		return nil, err
	}
	var out []Existing
	ours := map[string]tunnelListItem{}
	for _, item := range tunnels {
		if !strings.HasPrefix(item.Name, tunnelNamePrefix) {
			continue
		}
		ours[strings.ToLower(item.ID)] = item
		if item.Name != q.TunnelName {
			continue
		}
		if !tunnelOrphan(item) {
			return nil, ErrTunnelNameInUse
		}
		out = append(out, Existing{Kind: ExistingTunnel, ID: item.ID, Leftover: true})
	}
	// A record leads to a leftover when its tunnel is a disconnected Redgres
	// tunnel or no longer exists. cfargotunnel.com only serves records of the
	// tunnel's own account, so an unknown id in this account is a dead record:
	// https://developers.cloudflare.com/cloudflare-one/networks/connectors/cloudflare-tunnel/routing-to-tunnel/dns/
	leftoverTunnel := func(id string) (bool, error) {
		if !tunnelIDPattern.MatchString(id) {
			return false, nil
		}
		if item, ok := ours[strings.ToLower(id)]; ok {
			return tunnelOrphan(item), nil
		}
		err := c.VerifyTunnel(ctx, q.AccountID, id)
		if errors.Is(err, ErrNotFound) {
			return true, nil
		}
		return false, err
	}

	for _, hostname := range q.Hostnames {
		records, err := listAll[struct {
			ID      string `json:"id"`
			Name    string `json:"name"`
			Type    string `json:"type"`
			Content string `json:"content"`
			Comment string `json:"comment"`
			Proxied bool   `json:"proxied"`
			TTL     int    `json:"ttl"`
		}](ctx, c, "/zones/"+q.ZoneID+"/dns_records?name.exact="+url.QueryEscape(hostname))
		if err != nil {
			return nil, err
		}
		for _, rec := range records {
			if rec.ID == "" || !strings.EqualFold(rec.Name, hostname) || !occupiesHostname(rec.Type) {
				continue
			}
			tunnelID, marked := recordCommentTunnel(rec.Comment)
			if !marked && strings.EqualFold(rec.Type, "CNAME") {
				tunnelID, _ = strings.CutSuffix(strings.ToLower(strings.TrimSuffix(rec.Content, ".")), tunnelCNAMESuffix)
			}
			leftover, err := leftoverTunnel(tunnelID)
			if err != nil {
				return nil, err
			}
			out = append(out, Existing{
				Kind: ExistingRecord, ID: rec.ID, Hostname: hostname, Leftover: leftover,
				Name: rec.Name, Type: rec.Type, Content: rec.Content, Proxied: rec.Proxied, TTL: rec.TTL,
			})
		}
	}

	if len(q.AccessHosts) == 0 {
		return out, nil
	}
	apps, err := listAll[accessAppItem](ctx, c, "/accounts/"+q.AccountID+"/access/apps?")
	if err != nil {
		return nil, err
	}
	for _, app := range apps {
		if app.ID == "" {
			continue
		}
		covered, shared := "", false
		for _, host := range app.hostnames() {
			match := ""
			for _, want := range q.AccessHosts {
				if strings.EqualFold(host, want) {
					match = want
				}
			}
			if match == "" {
				shared = true
			} else if covered == "" {
				covered = match
			}
		}
		if covered == "" {
			continue
		}
		out = append(out, Existing{
			Kind: ExistingApp, ID: app.ID, Hostname: covered, Shared: shared, Name: app.Name,
			Leftover: !shared && app.Name == AccessAppName(covered),
		})
	}
	return out, nil
}

// occupiesHostname reports the types that block or shadow the records Redgres
// creates. TXT, MX, CAA and the like can coexist and are left alone.
// https://developers.cloudflare.com/dns/manage-dns-records/troubleshooting/records-with-same-name/
func occupiesHostname(recordType string) bool {
	switch strings.ToUpper(recordType) {
	case "A", "AAAA", "CNAME", "NS":
		return true
	default:
		return false
	}
}

type accessAppItem struct {
	ID                string   `json:"id"`
	Name              string   `json:"name"`
	Domain            string   `json:"domain"`
	SelfHostedDomains []string `json:"self_hosted_domains"`
	Destinations      []struct {
		URI string `json:"uri"`
	} `json:"destinations"`
}

func (a accessAppItem) hostnames() []string {
	raw := append([]string{a.Domain}, a.SelfHostedDomains...)
	for _, destination := range a.Destinations {
		raw = append(raw, destination.URI)
	}
	var out []string
	for _, value := range raw {
		if host := accessHostname(value); host != "" {
			out = append(out, host)
		}
	}
	return out
}

// accessHostname reduces an Access domain or destination URI, which may carry a
// scheme, port and path, to its hostname.
func accessHostname(value string) string {
	value = strings.ToLower(strings.TrimSpace(value))
	if _, rest, ok := strings.Cut(value, "://"); ok {
		value = rest
	}
	if i := strings.IndexAny(value, "/:?"); i >= 0 {
		value = value[:i]
	}
	return value
}
