package notify

import (
	"bytes"
	"cmp"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"
)

const (
	// Patience is how long one message may take, from the name to the answer.
	Patience = 15 * time.Second
	// checkTime is what a mail server gets beyond that once it has the whole mail. Many look
	// for spam and viruses before they say that they took it. Whoever hangs up then has sent
	// it all the same, and would send it again.
	checkTime   = 60 * time.Second
	connectTime = 8 * time.Second

	maxAnswer  = 4 << 10
	maxUpdates = 512 << 10

	telegramServer = "https://api.telegram.org"

	// What the services take, a little below their limits.
	telegramLimit = 4000
	discordLimit  = 1900
	slackLimit    = 8000
	ntfyLimit     = 3000 // bytes, of 4096 with the rest of the message
)

// Sender sends. The zero value is the one that is used; tests put a server of their
// own in the place of the others.
type Sender struct {
	Roots   *x509.CertPool
	Connect func(ctx context.Context, address string, onlyPrivate bool) (net.Conn, error)

	patience, checkTime time.Duration // shorter in tests
}

// Send brings a message to one place. The error is a Failure.
func (s *Sender) Send(ctx context.Context, w Way, m Message) error {
	if err := w.Check(); err != nil {
		return Refused // it was right when it was saved
	}
	console := ctx
	ctx, cancel := context.WithTimeout(ctx, cmp.Or(s.patience, Patience))
	defer cancel()
	switch w.Kind {
	case Email:
		return s.email(ctx, console, w, m)
	case Telegram:
		_, err := s.telegram(ctx, w.Token, "sendMessage", map[string]any{
			"chat_id": chatOf(w.Chat), "text": fit(m.Title+"\n\n"+m.Text, telegramLimit),
			"link_preview_options": map[string]any{"is_disabled": true},
		}, maxAnswer)
		return err
	case Discord:
		status, _, err := s.post(ctx, w.Address, false, nil, map[string]any{
			"content":          fit("**"+discordText(m.Title)+"**\n\n"+discordText(m.Text), discordLimit),
			"allowed_mentions": map[string]any{"parse": []string{}},
		}, 0)
		return whyStatus(status, err)
	case Slack:
		status, _, err := s.post(ctx, w.Address, false, nil, map[string]any{
			"text": slackText(fit(m.Title+"\n\n"+m.Text, slackLimit)), "mrkdwn": false,
		}, 0)
		return whyStatus(status, err)
	case Ntfy:
		at, err := url.Parse(w.Address)
		if err != nil {
			return Refused
		}
		// The title stands in the body, because a head of HTTP takes no other letters
		// than those of English.
		server, name := topicOf(at)
		priority := 3
		if m.Serious {
			priority = 4
		}
		head := http.Header{}
		if w.Token != "" {
			head.Set("Authorization", "Bearer "+w.Token)
		}
		status, _, err := s.post(ctx, server, w.OwnNetwork, head, map[string]any{
			"topic": name, "title": m.Title, "message": fitBytes(m.Text, ntfyLimit), "priority": priority,
		}, 0)
		return whyStatus(status, err)
	case Web:
		status, _, err := s.post(ctx, w.Address, w.OwnNetwork, nil, webBody(m), 0)
		return whyStatus(status, err)
	}
	return Refused
}

type webMessage struct {
	From     string    `json:"from"`
	Server   string    `json:"server"`
	Kind     string    `json:"kind"`
	Serious  bool      `json:"serious"`
	At       time.Time `json:"at"`
	Title    string    `json:"title"`
	Text     string    `json:"text"`
	Findings []Item    `json:"findings"`
}

func webBody(m Message) webMessage {
	items := m.Items
	if items == nil {
		items = []Item{}
	}
	return webMessage{From: "redgres", Server: m.Server, Kind: m.Kind, Serious: m.Serious, At: m.At.UTC(), Title: m.Title, Text: m.Text, Findings: items}
}

// Alive calls the address of a watch service. With trouble it says that something
// fails, in the way that service has for it. Without one the call stays away: then the
// service misses it, and that is the alarm.
func (s *Sender) Alive(ctx context.Context, l Life, trouble bool) error {
	at, err := checkAddress(l.Address, l.OwnNetwork)
	if err != nil {
		return Refused
	}
	kind := lifeOf(at)
	if trouble && kind == lifeOther {
		return nil
	}
	switch kind {
	case lifePush:
		query := url.Values{"status": {"up"}, "msg": {"OK"}}
		if trouble {
			query = url.Values{"status": {"down"}, "msg": {"A check on this server fails"}}
		}
		at.RawQuery = query.Encode()
	case lifePath:
		if trouble {
			at.Path = strings.TrimSuffix(at.Path, "/") + "/fail"
		}
	}
	ctx, cancel := context.WithTimeout(ctx, Patience)
	defer cancel()
	status, answer, err := s.request(ctx, http.MethodGet, at.String(), l.OwnNetwork, nil, nil, maxAnswer)
	if err == nil && status == http.StatusOK && kind == lifePath && bytes.Contains(answer, []byte("not found")) {
		return NotFound // healthchecks.io says OK also about an address that it does not know
	}
	return whyStatus(status, err)
}

const (
	lifeOther = iota
	lifePath  // healthchecks.io and Better Stack: the same address with /fail
	lifePush  // Uptime Kuma: status=up or status=down
)

// lifeOf tells the services apart by what their own documentation says about the
// address, so that also a healthchecks or an Uptime Kuma of the owner is known.
func lifeOf(at *url.URL) int {
	host, path := strings.ToLower(at.Hostname()), at.Path
	switch {
	case strings.Contains(path, "/api/push/"):
		return lifePush
	case host == "hc-ping.com", strings.Contains(path, "/ping/"), strings.Contains(path, "/api/v1/heartbeat/"):
		return lifePath
	}
	return lifeOther
}

// TellsTrouble reports whether the service can be told that something fails.
func (l Life) TellsTrouble() bool {
	at, err := url.Parse(l.Address)
	return err == nil && lifeOf(at) != lifeOther
}

// chatOf sends a number as a number, and the name of a channel as text.
func chatOf(chat string) any {
	if number, err := strconv.ParseInt(chat, 10, 64); err == nil {
		return number
	}
	return chat
}

type telegramAnswer struct {
	OK          bool            `json:"ok"`
	Description string          `json:"description"`
	Result      json.RawMessage `json:"result"`
}

// telegram calls one method of the bot. The token is a part of the address.
func (s *Sender) telegram(ctx context.Context, token, method string, body any, limit int64) (json.RawMessage, error) {
	status, raw, err := s.post(ctx, telegramServer+"/bot"+token+"/"+method, false, nil, body, limit)
	if err != nil {
		return nil, err
	}
	var answer telegramAnswer
	_ = json.Unmarshal(raw, &answer)
	switch status {
	case http.StatusUnauthorized, http.StatusNotFound:
		return nil, NotAllowed // it knows no bot with this token
	case http.StatusForbidden:
		return nil, BotBlocked
	case http.StatusConflict:
		return nil, BotTaken
	case http.StatusBadRequest:
		if strings.Contains(answer.Description, "chat not found") {
			return nil, ChatUnknown
		}
	}
	if err := whyStatus(status, nil); err != nil {
		return nil, err
	}
	if method != "sendMessage" && !answer.OK {
		return nil, Refused
	}
	return answer.Result, nil
}

// person is who did something in a chat. A post in a channel names nobody.
type person struct {
	ID int64 `json:"id"`
}

// FindChat returns the chat from which somebody wrote to the bot last. So the owner
// does not have to find out its number. Everybody who knows the name of a bot can write to
// it, so with more than one person there Redgres does not choose.
func (s *Sender) FindChat(ctx context.Context, token string) (string, error) {
	if !botToken.MatchString(token) {
		return "", wrong("token", token)
	}
	ctx, cancel := context.WithTimeout(ctx, Patience)
	defer cancel()
	raw, err := s.telegram(ctx, token, "getUpdates", map[string]any{
		"offset": -20, "limit": 20, "timeout": 0, "allowed_updates": []string{"message", "channel_post", "my_chat_member"},
	}, maxUpdates)
	if err != nil {
		return "", err
	}
	type from struct {
		Chat struct {
			ID int64 `json:"id"`
		} `json:"chat"`
		From person `json:"from"`
	}
	var updates []struct {
		Message *from `json:"message"`
		Post    *from `json:"channel_post"`
		Member  *from `json:"my_chat_member"`
	}
	if err := json.Unmarshal(raw, &updates); err != nil {
		return "", Refused
	}
	chat, chats, people, addedBy := int64(0), map[int64]bool{}, map[int64]bool{}, map[int64]int64{}
	for _, update := range updates {
		if one := update.Member; one != nil {
			addedBy[one.Chat.ID] = one.From.ID
		}
	}
	for _, update := range updates {
		for _, one := range []*from{update.Message, update.Post, update.Member} {
			if one != nil && one.Chat.ID != 0 {
				chat = one.Chat.ID
				chats[chat] = true
				// In a channel it is the one who added the bot to it, or somebody unknown.
				people[cmp.Or(one.From.ID, addedBy[chat], chat)] = true
			}
		}
	}
	switch {
	case chat == 0:
		return "", NobodyWrote
	case len(chats) > 1 && len(people) > 1:
		return "", SeveralWrote
	}
	return strconv.FormatInt(chat, 10), nil
}

func (s *Sender) post(ctx context.Context, address string, onlyPrivate bool, head http.Header, body any, limit int64) (int, []byte, error) {
	raw, err := json.Marshal(body)
	if err != nil {
		return 0, nil, Refused
	}
	if head == nil {
		head = http.Header{}
	}
	head.Set("Content-Type", "application/json")
	return s.request(ctx, http.MethodPost, address, onlyPrivate, head, raw, limit)
}

// request follows no redirect, uses no proxy and keeps no connection. It reads as much
// of the answer as the caller can use, which is nothing for most.
func (s *Sender) request(ctx context.Context, method, address string, onlyPrivate bool, head http.Header, body []byte, limit int64) (int, []byte, error) {
	r, err := http.NewRequestWithContext(ctx, method, address, bytes.NewReader(body))
	if err != nil {
		return 0, nil, Refused
	}
	if head != nil {
		r.Header = head
	}
	r.Header.Set("User-Agent", "Redgres")
	client := http.Client{
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		Transport: &http.Transport{
			Proxy:                  nil,
			DisableKeepAlives:      true,
			DialContext:            func(ctx context.Context, _, to string) (net.Conn, error) { return s.dial(ctx, to, onlyPrivate) },
			TLSClientConfig:        s.tls(""),
			TLSHandshakeTimeout:    connectTime,
			MaxResponseHeaderBytes: 32 << 10,
		},
	}
	answer, err := client.Do(r)
	if err != nil {
		return 0, nil, why(err)
	}
	defer answer.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(answer.Body, limit))
	if err != nil && limit > 0 {
		return 0, nil, why(err)
	}
	return answer.StatusCode, raw, nil
}

func (s *Sender) tls(server string) *tls.Config {
	return &tls.Config{ServerName: server, RootCAs: s.Roots, MinVersion: tls.VersionTLS12}
}

func whyStatus(status int, err error) error {
	switch {
	case err != nil:
		return err
	case status >= 200 && status < 300:
		return nil
	case status >= 300 && status < 400:
		return Redirected
	case status == http.StatusUnauthorized, status == http.StatusForbidden:
		return NotAllowed
	case status == http.StatusNotFound, status == http.StatusGone:
		return NotFound
	case status == http.StatusTooManyRequests:
		return TooMany
	case status >= 500:
		return ServerError
	}
	return Refused
}

// why turns an error of the network into a code. Its text can hold the address.
func why(err error) error {
	var failure Failure
	var name *net.DNSError
	var bad *tls.CertificateVerificationError
	var network net.Error
	switch {
	case errors.As(err, &failure):
		return failure
	case errors.As(err, &name) && !name.IsTimeout:
		return HostUnknown
	case errors.As(err, &bad):
		return Certificate
	case errors.Is(err, context.DeadlineExceeded), errors.Is(err, os.ErrDeadlineExceeded), errors.As(err, &network) && network.Timeout():
		return TimedOut
	}
	return NoConnection
}

const more = "\n\nMore is on the page Overview of Redgres."

// fit shortens a text at the end of a paragraph. Telegram and Discord count as
// JavaScript does.
func fit(text string, limit int) string {
	return shorten(text, limit, func(s string) int { return len(utf16.Encode([]rune(s))) })
}

func fitBytes(text string, limit int) string {
	return shorten(text, limit, func(s string) int { return len(s) })
}

func shorten(text string, limit int, size func(string) int) string {
	if size(text) <= limit {
		return text
	}
	kept := ""
	for i, part := range strings.Split(text, "\n\n") {
		next := kept
		if i > 0 {
			next += "\n\n"
		}
		next += part
		if size(next)+size(more) > limit {
			break
		}
		kept = next
	}
	return kept + more
}

var forDiscord = strings.NewReplacer(`\`, `\\`, `*`, `\*`, `_`, `\_`, `~`, `\~`, "`", "\\`", `|`, `\|`, `>`, `\>`, `[`, `\[`, `<`, `\<`, `#`, `\#`)

func discordText(text string) string { return forDiscord.Replace(text) }

var forSlack = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;")

func slackText(text string) string { return forSlack.Replace(text) }
