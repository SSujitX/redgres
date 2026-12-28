package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"syscall"
	"time"
)

// What a visitor without a sign-in at Cloudflare finds at the address of the console.
const (
	doorClosed  = "closed"    // Cloudflare Access asks who it is
	doorOpen    = "open"      // Redgres itself answers
	doorSilent  = "no_answer" // nobody answered this server, or only something on the way
	doorUnknown = "unknown"   // something else, such as the sign-in of another provider
)

const doorMaxBytes = 64 << 10

// newDoorClient makes the client that asks the own public address, as a stranger would:
// without a cookie, a secret or a proxy, and without following where it is sent. A name
// that leads into this server or its network is not the way a stranger takes.
func newDoorClient() *http.Client {
	dialer := &net.Dialer{Timeout: 5 * time.Second, Control: publicAddressOnly}
	return &http.Client{
		Timeout: 10 * time.Second,
		Transport: &http.Transport{
			DialContext:            dialer.DialContext,
			ForceAttemptHTTP2:      true,
			TLSHandshakeTimeout:    5 * time.Second,
			DisableKeepAlives:      true,
			MaxResponseHeaderBytes: doorMaxBytes,
		},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

// publicAddressOnly sees the address after the name is resolved.
func publicAddressOnly(_, address string, _ syscall.RawConn) error {
	at, err := netip.ParseAddrPort(address)
	if err != nil {
		return err
	}
	if ip := at.Addr().Unmap(); !ip.IsGlobalUnicast() || ip.IsPrivate() {
		return errors.New("the address of the console is not a public one")
	}
	return nil
}

// askDoor asks for two pages that need no sign-in at Redgres. The first one names the
// request in its text and its header, which nothing but Redgres does. The second is the
// page itself: an owner can have opened the first one alone for a watch service.
func askDoor(ctx context.Context, client *http.Client, host string) string {
	answer, body, err := visitDoor(ctx, client, host, "/api/v1/healthz")
	if err != nil {
		return doorSilent
	}
	if atCloudflareAccess(answer) {
		return doorClosed
	}
	var health struct {
		RequestID string `json:"request_id"`
	}
	id := answer.Header.Get(requestIDHeader)
	if json.Unmarshal(body, &health) != nil || id == "" || health.RequestID != id {
		return notRedgres(answer)
	}
	answer, _, err = visitDoor(ctx, client, host, "/")
	switch {
	case err != nil:
		return doorSilent
	case atCloudflareAccess(answer):
		return doorClosed
	case answer.Header.Get(requestIDHeader) != "": // whatever Redgres says there, it was asked
		return doorOpen
	}
	return notRedgres(answer)
}

// notRedgres judges an answer that is neither Redgres nor the sign-in of Cloudflare. The
// error page of a tunnel that is away, a limit and a check against robots pass, and say
// nothing about what a stranger finds behind them.
func notRedgres(answer *http.Response) string {
	if answer.StatusCode >= http.StatusInternalServerError || answer.StatusCode == http.StatusTooManyRequests || answer.Header.Get("Cf-Mitigated") != "" {
		return doorSilent
	}
	return doorUnknown
}

func visitDoor(ctx context.Context, client *http.Client, host, path string) (*http.Response, []byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, (&url.URL{Scheme: "https", Host: host, Path: path}).String(), nil)
	if err != nil {
		return nil, nil, err
	}
	req.Header.Set("User-Agent", "Redgres")
	req.Header.Set("Accept", "text/html,application/json")
	answer, err := client.Do(req)
	if err != nil {
		return nil, nil, err
	}
	defer answer.Body.Close()
	body, err := io.ReadAll(io.LimitReader(answer.Body, doorMaxBytes))
	return answer, body, err
}

// atCloudflareAccess reports whether the answer sends a visitor to the sign-in of
// Cloudflare. A visitor that is no browser can get the refusal right away.
func atCloudflareAccess(answer *http.Response) bool {
	if answer.StatusCode == http.StatusUnauthorized || answer.StatusCode == http.StatusForbidden {
		return answer.Header.Get("Cf-Access-Aud") != "" || answer.Header.Get("Cf-Access-Domain") != "" ||
			strings.Contains(strings.ToLower(answer.Header.Get("Www-Authenticate")), "cloudflare-access")
	}
	if answer.StatusCode < 300 || answer.StatusCode > 399 {
		return false
	}
	to, err := answer.Location()
	if err != nil {
		return false
	}
	host := strings.ToLower(to.Hostname())
	return strings.HasSuffix(host, ".cloudflareaccess.com") || strings.HasPrefix(to.Path, "/cdn-cgi/access/")
}
