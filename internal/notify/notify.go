// Package notify brings short messages to where the owner reads them (ADR-031):
// e-mail, Telegram, Discord, Slack, ntfy and any other web address. It also calls
// the address of a watch service, so that somebody outside notices a dead server.
//
// What the other side answers never leaves this package. A failure is one of the
// fixed codes below, because an answer can hold anything, the secret too.
package notify

import (
	"errors"
	"log/slog"
	"net/mail"
	"net/netip"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
)

type Kind string

const (
	Email    Kind = "email"
	Telegram Kind = "telegram"
	Discord  Kind = "discord"
	Slack    Kind = "slack"
	Ntfy     Kind = "ntfy"
	Web      Kind = "web"
)

// Kinds is every way there is, in the order of the page.
var Kinds = []Kind{Email, Telegram, Discord, Slack, Ntfy, Web}

const (
	// PortTLS speaks TLS from the first byte. The other ports begin in clear and must
	// switch with STARTTLS before anything is said.
	PortTLS = 465
)

// Ports are the ones that mail providers take messages of their customers on. Many
// hosting companies block the first two, and then the third often works.
var Ports = []int{587, PortTLS, 2525}

// Way is one place that messages go to, as it stands in the file with the secrets.
// Password, Token and Address are secret and never leave the server again.
type Way struct {
	ID   string `json:"id"`
	Kind Kind   `json:"kind"`

	Host     string `json:"host,omitempty"` // of the mail server
	Port     int    `json:"port,omitempty"`
	User     string `json:"user,omitempty"`
	Password string `json:"password,omitempty"`
	From     string `json:"from,omitempty"`
	To       string `json:"to,omitempty"`

	Token string `json:"token,omitempty"` // of the Telegram bot, or for a closed topic of ntfy
	Chat  string `json:"chat,omitempty"`  // of Telegram

	Address string `json:"address,omitempty"` // Discord, Slack, ntfy with the topic, any other
	// OwnNetwork allows http, and then only private addresses.
	OwnNetwork bool `json:"own_network,omitempty"`
}

// LogValue keeps the secrets out of the log, also when somebody logs the whole way.
func (w Way) LogValue() slog.Value { return slog.StringValue(string(w.Kind)) }

func (w Way) String() string { return string(w.Kind) }

// GoString is for %#v, which tests and panics print.
func (w Way) GoString() string { return string(w.Kind) }

// Life is the address of a watch service that expects a call every few minutes.
// The address is secret: whoever knows it can say that this server lives.
type Life struct {
	Address    string `json:"address"`
	OwnNetwork bool   `json:"own_network,omitempty"`
}

func (l Life) LogValue() slog.Value { return slog.StringValue("sign of life") }
func (l Life) String() string       { return "sign of life" }
func (l Life) GoString() string     { return "sign of life" }

// Message is what a person reads. Items say the same for programs.
type Message struct {
	Kind    string // one of the constants below
	Serious bool
	Server  string
	Title   string
	Text    string // paragraphs, with an empty line between them
	At      time.Time
	Items   []Item
}

const (
	Trouble  = "trouble"
	Reminder = "reminder"
	Over     = "over"
	Test     = "test"
	Changed  = "changed" // the settings, so this place may hear nothing more
)

// Item is one finding for the program behind a web address.
type Item struct {
	ID    string    `json:"id"`
	Level string    `json:"level"`
	Since time.Time `json:"since"`
	Over  bool      `json:"over"`
	Text  string    `json:"text"`
	Help  string    `json:"help,omitempty"`
}

// Failure says why something did not arrive. It is all that is shown, stored and
// logged about it.
type Failure string

func (f Failure) Error() string { return "the message did not go out: " + string(f) }

const (
	HostUnknown      Failure = "host_unknown"    // the name has no address
	AddressRefused   Failure = "address_refused" // Redgres does not call this one
	NoConnection     Failure = "no_connection"
	TimedOut         Failure = "timed_out"
	Certificate      Failure = "certificate" // it is not that of the server, or nobody trusts it
	NoTLS            Failure = "no_tls"      // the mail server does not offer to encrypt
	SignInRefused    Failure = "sign_in_refused"
	SenderRefused    Failure = "sender_refused"
	RecipientRefused Failure = "recipient_refused"
	NotAllowed       Failure = "not_allowed" // the token or the address is not valid any more
	NotFound         Failure = "not_found"
	ChatUnknown      Failure = "chat_unknown"
	BotBlocked       Failure = "bot_blocked"
	NoAnswer         Failure = "no_answer"     // the mail server has the mail and did not say whether it takes it
	NobodyWrote      Failure = "nobody_wrote"  // to the bot, so there is no chat to find
	SeveralWrote     Failure = "several_wrote" // to the bot, and nobody knows who is the owner
	BotTaken         Failure = "bot_taken"     // another program reads what is written to it
	TooMany          Failure = "too_many"
	Redirected       Failure = "redirected"
	Refused          Failure = "refused"
	ServerError      Failure = "server_error"
)

// CodeOf returns the code of a failure, and "" when there was none.
func CodeOf(err error) string {
	var failure Failure
	switch {
	case err == nil:
		return ""
	case errors.As(err, &failure):
		return string(failure)
	}
	return string(NoConnection)
}

// FieldError names the field of a form that cannot be right, and says why.
type FieldError struct{ Field, Reason string }

func (e FieldError) Error() string { return e.Field + ": " + e.Reason }

const (
	Missing    = "missing"
	Invalid    = "invalid"
	NotHTTPS   = "not_https"
	NotPrivate = "not_private" // http is for the own network only
	Own        = "own"         // this server, or an address that no message goes to
)

const (
	maxText    = 254
	maxSecret  = 512
	maxAddress = 2048
)

var (
	hostName = regexp.MustCompile(`^(?i)[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?(\.[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?)+$`)
	botToken = regexp.MustCompile(`^[0-9]{3,20}:[A-Za-z0-9_-]{20,100}$`)
	chatID   = regexp.MustCompile(`^(-?[0-9]{1,20}|@[A-Za-z0-9_]{4,64})$`)
	topic    = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)
	wayID    = regexp.MustCompile(`^[0-9a-f]{16}$`)

	discordHosts = []string{"discord.com", "discordapp.com", "ptb.discord.com", "canary.discord.com"}
	discordPath  = regexp.MustCompile(`^/api(/v[0-9]+)?/webhooks/[0-9]+/[A-Za-z0-9_-]+$`)
	slackHosts   = []string{"hooks.slack.com", "hooks.slack-gov.com"}
	slackPath    = regexp.MustCompile(`^/services/[A-Za-z0-9]+/[A-Za-z0-9]+/[A-Za-z0-9]+$`)
)

// ValidID reports whether id can be that of a way.
func ValidID(id string) bool { return wayID.MatchString(id) }

// Check says which field is wrong. Whether a message arrives is what a test says.
func (w Way) Check() error {
	switch w.Kind {
	case Email:
		return w.checkEmail()
	case Telegram:
		if !botToken.MatchString(w.Token) {
			return wrong("token", w.Token)
		}
		if !chatID.MatchString(w.Chat) {
			return wrong("chat", w.Chat)
		}
		return nil
	case Discord:
		return checkFixed(w.Address, discordHosts, discordPath)
	case Slack:
		return checkFixed(w.Address, slackHosts, slackPath)
	case Ntfy:
		at, err := checkAddress(w.Address, w.OwnNetwork)
		if err != nil {
			return err
		}
		if _, name := topicOf(at); !topic.MatchString(name) || at.RawQuery != "" {
			return FieldError{"address", Invalid}
		}
		if !plain(w.Token, maxSecret) || strings.Contains(w.Token, " ") {
			return FieldError{"token", Invalid}
		}
		return nil
	case Web:
		_, err := checkAddress(w.Address, w.OwnNetwork)
		return err
	}
	return FieldError{"kind", Invalid}
}

func wrong(field, value string) error {
	if value == "" {
		return FieldError{field, Missing}
	}
	return FieldError{field, Invalid}
}

func (w Way) checkEmail() error {
	if len(w.Host) > maxText || !hostName.MatchString(w.Host) || isAddress(w.Host) {
		return wrong("host", w.Host)
	}
	if !slices.Contains(Ports, w.Port) {
		return FieldError{"port", Invalid}
	}
	if w.User == "" || !plain(w.User, maxText) {
		return wrong("user", w.User)
	}
	if w.Password == "" || !plain(w.Password, maxSecret) {
		return wrong("password", w.Password)
	}
	if !mailAddress(w.From) {
		return wrong("from", w.From)
	}
	if !mailAddress(w.To) {
		return wrong("to", w.To)
	}
	return nil
}

func isAddress(host string) bool {
	_, err := netip.ParseAddr(host)
	return err == nil
}

// mailAddress allows one bare address in plain letters. A name, a second address or
// the end of a line in it would change the head of the message.
func mailAddress(text string) bool {
	if len(text) > maxText || !plain(text, maxText) || strings.ContainsAny(text, " <>,;:\"\\()[]") {
		return false
	}
	parsed, err := mail.ParseAddress(text)
	_, domain, _ := strings.Cut(text, "@")
	return err == nil && parsed.Address == text && hostName.MatchString(domain)
}

// plain is text of one line in ASCII, with no control characters.
func plain(text string, limit int) bool {
	return len(text) <= limit && !strings.ContainsFunc(text, func(r rune) bool { return r > unicode.MaxASCII || unicode.IsControl(r) })
}

// checkFixed is for the services whose addresses always look the same. Another host
// would get the secret without speaking their language.
func checkFixed(address string, hosts []string, path *regexp.Regexp) error {
	at, err := checkAddress(address, false)
	if err != nil {
		return err
	}
	if !slices.Contains(hosts, strings.ToLower(at.Host)) || !path.MatchString(at.Path) || at.RawQuery != "" {
		return FieldError{"address", Invalid}
	}
	return nil
}

// checkAddress reads a web address of the owner. A name that leads to this server is
// found out when it is called, because only then it is known where it leads.
func checkAddress(address string, ownNetwork bool) (*url.URL, error) {
	if address == "" {
		return nil, FieldError{"address", Missing}
	}
	if !plain(address, maxAddress) || strings.ContainsAny(address, " \\") {
		return nil, FieldError{"address", Invalid}
	}
	at, err := url.Parse(address)
	if err != nil || at.Host == "" || at.User != nil || at.Fragment != "" || at.Opaque != "" {
		return nil, FieldError{"address", Invalid}
	}
	switch {
	case at.Scheme == "http" && !ownNetwork:
		return nil, FieldError{"address", NotHTTPS}
	case at.Scheme != "https" && at.Scheme != "http":
		return nil, FieldError{"address", Invalid}
	}
	host := strings.TrimSuffix(strings.ToLower(at.Hostname()), ".")
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return nil, FieldError{"address", Own}
	}
	if ip, err := netip.ParseAddr(host); err == nil {
		if err := allowed(ip, ownNetwork); err != nil {
			if ownNetwork && allowed(ip, false) == nil {
				return nil, FieldError{"address", NotPrivate}
			}
			return nil, FieldError{"address", Own}
		}
	}
	return at, nil
}

// topicOf takes the address of a topic apart: the server, and the name of the topic.
func topicOf(at *url.URL) (server, name string) {
	path := strings.TrimSuffix(at.Path, "/")
	cut := strings.LastIndex(path, "/")
	if cut < 0 {
		return "", ""
	}
	base := url.URL{Scheme: at.Scheme, Host: at.Host, Path: path[:cut+1]}
	return base.String(), path[cut+1:]
}

// Check says what is wrong with the address of a watch service.
func (l Life) Check() error {
	_, err := checkAddress(l.Address, l.OwnNetwork)
	return err
}

// ShownAddress is what the owner recognizes an address by: where it leads and its last
// letters. The rest is the secret.
func ShownAddress(address string) string {
	at, err := url.Parse(address)
	if err != nil || at.Host == "" {
		return ""
	}
	shown := at.Scheme + "://" + at.Host + "/"
	return shown + Tail(strings.TrimPrefix(at.Path, "/"))
}

// Tail shows the last letters of a secret that is long enough for it.
func Tail(secret string) string {
	secret = strings.TrimSuffix(secret, "/")
	if secret == "" {
		return ""
	}
	if len(secret) < 12 {
		return "…"
	}
	return "…" + secret[len(secret)-4:]
}
