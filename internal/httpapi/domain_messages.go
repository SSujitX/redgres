package httpapi

import "strings"

// What the Domain page says when a step failed. Each one says what to do next, because
// the owner sees it alone, without the documentation.
const (
	noDomainMessage          = "No domain is connected"
	diskAdvice               = "Look whether the disk of the server is full, then try again"
	noCloudflareTokenMessage = "The Cloudflare token is missing. Store it on this page, then try again"
	refusedMessage           = "Cloudflare refuses the token: it has ended, or it lacks a right. Store a new one on this page, then try again"
	noAnswerMessage          = "Cloudflare did not answer as it should. Try again in a few minutes"
	goneAtCloudflareMessage  = "Something that Redgres made at Cloudflare is not there any more. Disconnect the domain here, then connect it again"
	noZeroTrustMessage       = "This Cloudflare account has no Zero Trust yet, and the sign-in in front of the console needs it. Open one.dash.cloudflare.com, choose a team name and the Free plan, then try again"
	badHostnamesMessage      = "Check the domain and the addresses: each address has to end with the domain, and no two can be the same"
	badOriginMessage         = "Enter the public IPv4 or IPv6 address of this server"
	manualDomainMessage      = "This domain was set up by hand"

	tokenRefusedMessage  = "Cloudflare does not accept this token. Copy it again, or make a new one with the link on this page"
	tokenNoZoneMessage   = "This token reaches no domain at Cloudflare. Make one with the link on this page, and choose your domain under Zone Resources"
	tokenNoAnswerMessage = "Cloudflare did not answer, so the token was not checked and nothing was changed. Try again in a few minutes"
	tokenStorageMessage  = "The token could not be saved. " + diskAdvice
)

// missingSetting is for a server whose settings lack what an installation writes.
func missingSetting(name string) string {
	return "The settings of this server lack " + name + ". Run upgrade.sh with --repair, then try again"
}

// unknownZoneMessage is for a domain that the token does not reach. Cloudflare gives the
// same answer for one that was never added to the account.
func unknownZoneMessage(zone string) string {
	return "Cloudflare does not show " + zone + " to this token. Add the domain at Cloudflare first. If it is there, make the token again and choose it under Zone Resources"
}

// waitingZoneMessage is for a domain that is new at Cloudflare. Until its name servers are
// changed the internet asks somebody else, so nothing that Redgres sets up would work.
func waitingZoneMessage(zone string, nameServers []string) string {
	servers := "the name servers that Cloudflare shows for it"
	if len(nameServers) > 0 {
		servers = "these name servers: " + strings.Join(nameServers, " and ")
	}
	return zone + " does not use Cloudflare yet. Where you bought the domain, enter " + servers +
		". Cloudflare sends a mail when it is ready, which can take a few hours. Then connect it here"
}
