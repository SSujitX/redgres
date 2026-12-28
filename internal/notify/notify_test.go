package notify

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"time"
)

const token = "123456789:AAExampleExampleExampleExample_12345"

// taken is one request as a service got it.
type taken struct {
	method, address string
	head            http.Header
	body            map[string]any
}

// service stands in for every web service at once and keeps what it was sent.
func service(t *testing.T, answer http.HandlerFunc) (*Sender, *[]taken) {
	t.Helper()
	var got []taken
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		one := taken{method: r.Method, address: "https://" + r.Host + r.URL.String(), head: r.Header}
		_ = json.NewDecoder(r.Body).Decode(&one.body)
		got = append(got, one)
		answer(w, r)
	}))
	server.TLS = certificate(t, "discord.com", "hooks.slack.com", "api.telegram.org", "ntfy.sh", "hc-ping.com", "status.example.com", "hook.example.com")
	server.Config.ErrorLog = slog.NewLogLogger(slog.DiscardHandler, slog.LevelError)
	server.StartTLS()
	t.Cleanup(server.Close)
	return &Sender{Roots: roots(t, server.TLS), Connect: func(ctx context.Context, _ string, _ bool) (net.Conn, error) {
		return new(net.Dialer).DialContext(ctx, "tcp", server.Listener.Addr().String())
	}}, &got
}

func says(status int, body string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}
}

var down = Message{
	Kind: Trouble, Serious: true, Server: "web_1", Title: "web_1: Redis does not answer", At: time.Date(2026, 12, 28, 14, 3, 0, 0, time.UTC),
	Text:  "Redis does not answer. <!channel> @everyone\n\nWhat to do: restart it.",
	Items: []Item{{ID: "redis_down", Level: "serious", Since: time.Date(2026, 12, 28, 14, 0, 0, 0, time.UTC), Text: "Redis does not answer."}},
}

// The shapes are those of the documentation of each service, read on 2026-12-28.
func TestRequestShapes(t *testing.T) {
	for _, test := range []struct {
		name   string
		way    Way
		answer http.HandlerFunc
		want   taken
	}{
		{"telegram", Way{Kind: Telegram, Token: token, Chat: "-1001234567890"}, says(200, `{"ok":true,"result":{}}`), taken{
			method: "POST", address: "https://api.telegram.org/bot" + token + "/sendMessage",
			body: map[string]any{"chat_id": float64(-1001234567890), "text": down.Title + "\n\n" + down.Text, "link_preview_options": map[string]any{"is_disabled": true}},
		}},
		{"a channel of telegram", Way{Kind: Telegram, Token: token, Chat: "@my_channel"}, says(200, `{"ok":true}`), taken{
			method: "POST", address: "https://api.telegram.org/bot" + token + "/sendMessage",
			body: map[string]any{"chat_id": "@my_channel", "text": down.Title + "\n\n" + down.Text, "link_preview_options": map[string]any{"is_disabled": true}},
		}},
		{"discord", Way{Kind: Discord, Address: "https://discord.com/api/webhooks/123/abc-DEF_1"}, says(204, ""), taken{
			method: "POST", address: "https://discord.com/api/webhooks/123/abc-DEF_1",
			body: map[string]any{
				"content":          "**web\\_1: Redis does not answer**\n\nRedis does not answer. \\<!channel\\> @everyone\n\nWhat to do: restart it.",
				"allowed_mentions": map[string]any{"parse": []any{}},
			},
		}},
		{"slack", Way{Kind: Slack, Address: "https://hooks.slack.com/services/T000/B000/XXXX"}, says(200, "ok"), taken{
			method: "POST", address: "https://hooks.slack.com/services/T000/B000/XXXX",
			body: map[string]any{"text": "web_1: Redis does not answer\n\nRedis does not answer. &lt;!channel&gt; @everyone\n\nWhat to do: restart it.", "mrkdwn": false},
		}},
		{"ntfy", Way{Kind: Ntfy, Address: "https://ntfy.sh/my-topic", Token: "tk_abc"}, says(200, `{"id":"x"}`), taken{
			method: "POST", address: "https://ntfy.sh/",
			body: map[string]any{"topic": "my-topic", "title": down.Title, "message": down.Text, "priority": float64(4)},
		}},
		{"any other", Way{Kind: Web, Address: "https://hook.example.com/in?key=1"}, says(202, ""), taken{
			method: "POST", address: "https://hook.example.com/in?key=1",
			body: map[string]any{
				"from": "redgres", "server": "web_1", "kind": "trouble", "serious": true, "at": "2026-12-28T14:03:00Z", "title": down.Title, "text": down.Text,
				"findings": []any{map[string]any{"id": "redis_down", "level": "serious", "since": "2026-12-28T14:00:00Z", "over": false, "text": "Redis does not answer."}},
			},
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			sender, got := service(t, test.answer)
			if err := sender.Send(t.Context(), test.way, down); err != nil {
				t.Fatal(err)
			}
			if len(*got) != 1 {
				t.Fatalf("%d requests", len(*got))
			}
			one := (*got)[0]
			have, _ := json.Marshal(one.body)
			want, _ := json.Marshal(test.want.body)
			if one.method != test.want.method || one.address != test.want.address || string(have) != string(want) {
				t.Errorf("sent %s %s %s\nwant %s %s %s", one.method, one.address, have, test.want.method, test.want.address, want)
			}
			if one.head.Get("Content-Type") != "application/json" {
				t.Errorf("content type %q", one.head.Get("Content-Type"))
			}
			authorization := ""
			if test.way.Kind == Ntfy {
				authorization = "Bearer tk_abc"
			}
			if one.head.Get("Authorization") != authorization {
				t.Errorf("authorization %q", one.head.Get("Authorization"))
			}
		})
	}
}

func TestWhatTheOtherSideRefuses(t *testing.T) {
	telegram, slack := Way{Kind: Telegram, Token: token, Chat: "1"}, Way{Kind: Slack, Address: "https://hooks.slack.com/services/T/B/X"}
	moved := func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "https://hook.example.com/", http.StatusFound)
	}
	for _, test := range []struct {
		way    Way
		answer http.HandlerFunc
		want   Failure
	}{
		{telegram, says(401, `{"ok":false,"error_code":401,"description":"Unauthorized"}`), NotAllowed},
		{telegram, says(404, `{"ok":false,"error_code":404,"description":"Not Found"}`), NotAllowed},
		{telegram, says(400, `{"ok":false,"error_code":400,"description":"Bad Request: chat not found"}`), ChatUnknown},
		{telegram, says(400, `{"ok":false,"error_code":400,"description":"Bad Request: message is too long"}`), Refused},
		{telegram, says(403, `{"ok":false,"error_code":403,"description":"Forbidden: bot was blocked by the user"}`), BotBlocked},
		{telegram, says(429, `{"ok":false}`), TooMany},
		{slack, says(403, "invalid_token"), NotAllowed},
		{slack, says(404, "no_service"), NotFound},
		{slack, says(410, "channel_is_archived"), NotFound},
		{slack, says(400, "invalid_payload"), Refused},
		{slack, says(500, "rollup_error"), ServerError},
		{slack, moved, Redirected},
	} {
		sender, got := service(t, test.answer)
		if err := sender.Send(t.Context(), test.way, down); !errors.Is(err, test.want) {
			t.Errorf("%s: %v, want %v", test.way.Kind, err, test.want)
		}
		if len(*got) != 1 {
			t.Errorf("%s, %s: %d requests, and a redirect is never followed", test.way.Kind, test.want, len(*got))
		}
	}
}

func TestFindChat(t *testing.T) {
	sender, got := service(t, says(200, `{"ok":true,"result":[
		{"update_id":1,"message":{"message_id":1,"from":{"id":11},"chat":{"id":11,"type":"private"},"text":"/start"}},
		{"update_id":2,"my_chat_member":{"from":{"id":11},"chat":{"id":-22,"type":"group"}}}]}`))
	chat, err := sender.FindChat(t.Context(), token)
	if err != nil || chat != "-22" {
		t.Fatalf("chat %q, %v", chat, err)
	}
	if one := (*got)[0]; one.address != "https://api.telegram.org/bot"+token+"/getUpdates" || one.body["timeout"] != float64(0) {
		t.Errorf("asked %+v", one)
	}
	// Everybody can write to a bot, and only one of them is the owner.
	const start = `{"message":{"chat":{"id":11,"type":"private"},"from":{"id":11},"text":"/start"}}`
	for updates, want := range map[string]string{
		start: "11",
		start + `,{"my_chat_member":{"chat":{"id":-22,"type":"group"},"from":{"id":11}}}`:                                                                          "-22",
		start + `,{"my_chat_member":{"chat":{"id":-100,"type":"channel"},"from":{"id":11}}},{"channel_post":{"chat":{"id":-100,"type":"channel"},"text":"hello"}}`: "-100",
		`{"message":{"chat":{"id":-22,"type":"group"},"from":{"id":11}}},{"message":{"chat":{"id":-22,"type":"group"},"from":{"id":666}}}`:                         "-22",
		start + `,{"message":{"chat":{"id":666,"type":"private"},"from":{"id":666},"text":"hello"}}`:                                                               "",
		start + `,{"my_chat_member":{"chat":{"id":-666,"type":"group"},"from":{"id":666}}}`:                                                                        "",
		start + `,{"channel_post":{"chat":{"id":-100,"type":"channel"},"text":"hello"}}`:                                                                           "",
	} {
		sender, _ := service(t, says(200, `{"ok":true,"result":[`+updates+`]}`))
		chat, err := sender.FindChat(t.Context(), token)
		if chat != want || want == "" && !errors.Is(err, SeveralWrote) || want != "" && err != nil {
			t.Errorf("%s: chat %q, %v", updates, chat, err)
		}
	}
	for answer, want := range map[string]Failure{`{"ok":true,"result":[]}`: NobodyWrote, `{"ok":false}`: Refused, `nonsense`: Refused} {
		sender, _ := service(t, says(200, answer))
		if _, err := sender.FindChat(t.Context(), token); !errors.Is(err, want) {
			t.Errorf("%s: %v, want %v", answer, err, want)
		}
	}
	sender, _ = service(t, says(409, `{"ok":false}`))
	if _, err := sender.FindChat(t.Context(), token); !errors.Is(err, BotTaken) {
		t.Errorf("%v", err)
	}
}

func TestSignOfLife(t *testing.T) {
	for _, test := range []struct{ address, fine, trouble string }{
		{"https://hc-ping.com/1b6b0d2c-aaaa", "https://hc-ping.com/1b6b0d2c-aaaa", "https://hc-ping.com/1b6b0d2c-aaaa/fail"},
		{"https://status.example.com/ping/1b6b/", "https://status.example.com/ping/1b6b/", "https://status.example.com/ping/1b6b/fail"},
		{"https://status.example.com/api/v1/heartbeat/abc", "https://status.example.com/api/v1/heartbeat/abc", "https://status.example.com/api/v1/heartbeat/abc/fail"},
		{
			"https://status.example.com/api/push/Ab12?status=up&msg=OK&ping=", "https://status.example.com/api/push/Ab12?msg=OK&status=up",
			"https://status.example.com/api/push/Ab12?msg=A+check+on+this+server+fails&status=down",
		},
		{"https://hook.example.com/alive?key=1", "https://hook.example.com/alive?key=1", ""},
	} {
		sender, got := service(t, says(200, "OK"))
		life := Life{Address: test.address}
		if err := errors.Join(sender.Alive(t.Context(), life, false), sender.Alive(t.Context(), life, true)); err != nil {
			t.Fatal(err)
		}
		var called []string
		for _, one := range *got {
			if one.method != http.MethodGet {
				t.Errorf("%s by %s", one.address, one.method)
			}
			called = append(called, one.address)
		}
		want := []string{test.fine}
		if test.trouble != "" {
			want = append(want, test.trouble)
		}
		if fmt.Sprint(called) != fmt.Sprint(want) {
			t.Errorf("called %q, want %q", called, want)
		}
		if life.TellsTrouble() != (test.trouble != "") {
			t.Errorf("%s: tells trouble %v", test.address, life.TellsTrouble())
		}
	}
	sender, _ := service(t, says(200, "OK (not found)"))
	if err := sender.Alive(t.Context(), Life{Address: "https://hc-ping.com/none"}, false); !errors.Is(err, NotFound) {
		t.Errorf("an address that healthchecks.io does not know: %v", err)
	}
}

// Nothing goes to this server itself, whatever name leads here.
func TestNeverToThisServer(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			t.Error("somebody was let through")
			_ = conn.Close()
		}
	}()
	_, port, _ := net.SplitHostPort(listener.Addr().String())
	for _, host := range []string{"127.0.0.1", "localhost", "[::ffff:127.0.0.1]"} {
		for _, ownNetwork := range []bool{false, true} {
			conn, err := new(Sender).dial(t.Context(), host+":"+port, ownNetwork)
			if !errors.Is(err, AddressRefused) {
				t.Errorf("%s: %v", host, err)
			}
			if conn != nil {
				_ = conn.Close()
			}
		}
	}
}

func TestAllowedAddresses(t *testing.T) {
	for _, test := range []struct {
		address         string
		anywhere, inOwn bool
	}{
		{"93.184.216.34", true, false}, {"2606:4700::1111", true, false},
		{"10.1.2.3", true, true}, {"172.17.0.2", true, true}, {"192.168.1.10", true, true}, {"100.90.1.2", true, true}, {"fd12::1", true, true},
		{"127.0.0.1", false, false}, {"127.8.8.8", false, false}, {"::1", false, false}, {"0.0.0.0", false, false}, {"0.1.2.3", false, false}, {"::", false, false},
		{"::ffff:127.0.0.1", false, false}, {"::127.0.0.1", false, false}, {"::ffff:169.254.169.254", false, false},
		{"169.254.169.254", false, false}, {"169.254.1.1", false, false}, {"fe80::1", false, false}, {"fe80::1%eth0", false, false},
		{"fd00:ec2::254", false, false}, {"100.100.100.200", false, false}, {"192.0.0.192", false, false}, {"168.63.129.16", false, false},
		{"64:ff9b::7f00:1", false, false}, {"64:ff9b::a9fe:a9fe", false, false}, {"64:ff9b::5db8:d822", true, false}, {"2002:7f00:1::", false, false},
		{"224.0.0.1", false, false}, {"ff02::1", false, false}, {"255.255.255.255", false, false},
	} {
		ip := netip.MustParseAddr(test.address)
		if got := allowed(ip, false) == nil; got != test.anywhere {
			t.Errorf("%s: allowed %v", test.address, got)
		}
		if got := allowed(ip, true) == nil; got != test.inOwn {
			t.Errorf("%s in the own network: allowed %v", test.address, got)
		}
	}
}

func TestCheck(t *testing.T) {
	mail := Way{Kind: Email, Host: "smtp.example.com", Port: 587, User: "a", Password: "b", From: "a@example.com", To: "b@example.com"}
	with := func(change func(*Way)) Way {
		w := mail
		change(&w)
		return w
	}
	for _, test := range []struct {
		way  Way
		want string
	}{
		{mail, ""},
		{with(func(w *Way) { w.Host = "" }), "host: missing"},
		{with(func(w *Way) { w.Host = "localhost" }), "host: invalid"},
		{with(func(w *Way) { w.Host = "127.0.0.1" }), "host: invalid"},
		{with(func(w *Way) { w.Host = "smtp.example.com:587" }), "host: invalid"},
		{with(func(w *Way) { w.Port = 25 }), "port: invalid"},
		{with(func(w *Way) { w.User = "a\r\nb" }), "user: invalid"},
		{with(func(w *Way) { w.Password = "" }), "password: missing"},
		{with(func(w *Way) { w.From = "Me <a@example.com>" }), "from: invalid"},
		{with(func(w *Way) { w.To = "b@example.com\r\nBcc: c@example.com" }), "to: invalid"},
		{with(func(w *Way) { w.To = "b@example.com,c@example.com" }), "to: invalid"},
		{with(func(w *Way) { w.To = "b" }), "to: invalid"},
		{Way{Kind: Telegram, Token: token, Chat: "1"}, ""},
		{Way{Kind: Telegram, Token: "x/../y", Chat: "1"}, "token: invalid"},
		{Way{Kind: Telegram, Token: token}, "chat: missing"},
		{Way{Kind: Discord, Address: "https://discord.com/api/webhooks/1/a"}, ""},
		{Way{Kind: Discord, Address: "https://discord.com.example.com/api/webhooks/1/a"}, "address: invalid"},
		{Way{Kind: Discord, Address: "http://discord.com/api/webhooks/1/a"}, "address: not_https"},
		{Way{Kind: Discord, Address: "http://discord.com/api/webhooks/1/a", OwnNetwork: true}, "address: not_https"},
		{Way{Kind: Slack, Address: "https://hooks.slack.com/triggers/1/2/3"}, "address: invalid"},
		{Way{Kind: Ntfy, Address: "https://ntfy.sh"}, "address: invalid"},
		{Way{Kind: Ntfy, Address: "https://ntfy.sh/a b"}, "address: invalid"},
		{Way{Kind: Ntfy, Address: "http://192.168.1.5:8080/alerts"}, "address: not_https"},
		{Way{Kind: Ntfy, Address: "http://192.168.1.5:8080/alerts", OwnNetwork: true}, ""},
		{Way{Kind: Ntfy, Address: "http://93.184.216.34/alerts", OwnNetwork: true}, "address: not_private"},
		{Way{Kind: Ntfy, Address: "http://127.0.0.1/alerts", OwnNetwork: true}, "address: own"},
		{Way{Kind: Web, Address: "https://localhost/x"}, "address: own"},
		{Way{Kind: Web, Address: "https://169.254.169.254/latest"}, "address: own"},
		{Way{Kind: Web, Address: "https://me:secret@example.com/x"}, "address: invalid"},
		{Way{Kind: Web, Address: "ftp://example.com/x"}, "address: invalid"},
		{Way{Kind: Web, Address: "https://example.com/x#y"}, "address: invalid"},
		{Way{Kind: Web, Address: ""}, "address: missing"},
		{Way{Kind: "sms"}, "kind: invalid"},
	} {
		got := ""
		if err := test.way.Check(); err != nil {
			got = err.Error()
		}
		if got != test.want {
			t.Errorf("%s %q %q: %q, want %q", test.way.Kind, test.way.Address, test.way.Host, got, test.want)
		}
	}
}

func TestSecretsAreNotPrinted(t *testing.T) {
	way, life := Way{Kind: Web, Address: "https://example.com/canary", Password: "canary", Token: "canary"}, Life{Address: "https://example.com/canary"}
	var logged strings.Builder
	log := slog.New(slog.NewJSONHandler(&logged, nil))
	log.Info("way", "way", way, "life", life)
	for _, text := range []string{logged.String(), fmt.Sprintf("%v %+v %#v %s", way, way, way, way), fmt.Sprintf("%v %+v %#v", life, life, life)} {
		if strings.Contains(text, "canary") {
			t.Errorf("a secret stands in %q", text)
		}
	}
	if got := ShownAddress("https://hooks.slack.com/services/T000/B000/abcdefgh1234"); got != "https://hooks.slack.com/…1234" {
		t.Errorf("shown as %q", got)
	}
	if got := ShownAddress("https://ntfy.sh/short"); got != "https://ntfy.sh/…" {
		t.Errorf("shown as %q", got)
	}
}

func TestShorten(t *testing.T) {
	text := "Title\n\n" + strings.Repeat("a", 50) + "\n\n" + strings.Repeat("b", 100)
	if got := fit(text, 120); got != "Title\n\n"+strings.Repeat("a", 50)+more {
		t.Errorf("got %q", got)
	}
	if got := fit(text, 500); got != text {
		t.Errorf("got %q", got)
	}
}
