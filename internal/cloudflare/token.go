package cloudflare

import (
	"context"
	"errors"
	"net/http"
	"strings"
)

// ErrTokenRefused means that Cloudflare knows no such token: mistyped, deleted, ended or
// used from an address that it is not made for.
var ErrTokenRefused = errors.New("cloudflare does not accept the token")

// ErrTokenZone means that the token works, for other domains.
var ErrTokenZone = errors.New("the token does not reach the zone")

// Rights that a token of Redgres needs, by the names that Cloudflare gives them where a
// token is made.
const (
	RightDNS    = "Zone, DNS, Edit"
	RightTunnel = "Account, Cloudflare Tunnel, Edit"
	RightAccess = "Account, Access: Apps and Policies, Edit"
)

// MissingRightError names the right that a token lacks.
type MissingRightError struct{ Right string }

func (e *MissingRightError) Error() string { return "the token lacks the right " + e.Right }

// Reach is what a token must be able to work with: what Redgres made for a domain.
type Reach struct {
	ZoneID, ZoneName, AccountID string
	RecordIDs                   []string
	TunnelID, AppID             string // empty leaves that right out
}

// CheckToken asks Cloudflare whether the token of the client still does what Redgres
// needs it for. It changes nothing. write also tries a write to a DNS record, which
// leaves the record as it is: a token that can only read fails no other question.
//
// The error is ErrTokenRefused, ErrTokenZone or a MissingRightError. Any other one means
// that Cloudflare gave no answer to this question. A record, tunnel or application that
// is gone says nothing about the token.
func CheckToken(ctx context.Context, client Client, reach Reach, write bool) error {
	zone, err := client.DiscoverZone(ctx, reach.ZoneName)
	switch {
	case TokenRefused(err):
		return ErrTokenRefused
	case errors.Is(err, ErrNotFound):
		return ErrTokenZone
	case err != nil:
		return err
	case zone.ID != reach.ZoneID || reach.AccountID != "" && zone.AccountID != "" && zone.AccountID != reach.AccountID:
		return ErrTokenZone
	}
	for _, id := range reach.RecordIDs {
		ask := client.VerifyRecord
		if write {
			ask = client.RewriteRecord
		}
		err := ask(ctx, reach.ZoneID, id)
		if errors.Is(err, ErrNotFound) {
			continue
		}
		if err := missing(err, RightDNS); err != nil {
			return err
		}
		break
	}
	if reach.TunnelID != "" {
		if err := missing(client.VerifyTunnel(ctx, reach.AccountID, reach.TunnelID), RightTunnel); err != nil {
			return err
		}
	}
	if reach.AppID != "" {
		return missing(client.VerifyAccessApp(ctx, reach.AccountID, reach.AppID), RightAccess)
	}
	return nil
}

// AccessNotSetUp reports whether Cloudflare refuses Access applications because the
// account never chose a team name. It has a code of its own, and is no lack of a right.
func AccessNotSetUp(err error) bool {
	var apiErr *APIError
	if !errors.As(err, &apiErr) {
		return false
	}
	message := strings.ToLower(apiErr.Message)
	return apiErr.Code == 9999 && strings.Contains(message, "not enabled") ||
		strings.Contains(message, "access.api.error.not_enabled") || strings.Contains(message, "access is not enabled")
}

func missing(err error, right string) error {
	if err == nil || errors.Is(err, ErrNotFound) {
		return nil
	}
	if TokenRefused(err) {
		return &MissingRightError{Right: right}
	}
	return err
}

// TokenRefused reports whether Cloudflare refused a call because of the token. One that
// does not look like a token is a bad request there: 6003 and 6111 are about the
// Authorization header.
func TokenRefused(err error) bool {
	var apiErr *APIError
	if !errors.As(err, &apiErr) || AccessNotSetUp(err) {
		return false
	}
	switch apiErr.StatusCode {
	case http.StatusUnauthorized, http.StatusForbidden:
		return true
	case http.StatusBadRequest:
		return apiErr.Code == 6003 || apiErr.Code == 6111
	}
	return false
}
