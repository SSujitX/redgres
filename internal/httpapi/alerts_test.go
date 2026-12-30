package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/SSujitX/redgres/internal/auth"
	"github.com/SSujitX/redgres/internal/config"
	"github.com/SSujitX/redgres/internal/hoststats"
	"github.com/SSujitX/redgres/internal/notify"
	"github.com/SSujitX/redgres/internal/postgresadmin"
	"github.com/SSujitX/redgres/internal/redisadmin"
	"github.com/SSujitX/redgres/internal/retention"
	"github.com/SSujitX/redgres/internal/servercare"
	"github.com/SSujitX/redgres/internal/watch"
)

const (
	canaryBot  = "123456789:canary-Token_canary-Token_canary99"
	canaryHook = "https://hooks.slack.com/services/T0CANARY0/B0CANARY0/canarycanarycanary"
)

// fakeSender keeps what goes out.
type fakeSender struct {
	mu   sync.Mutex
	sent []string
	last []string // the words of the last messages to places that were changed
	err  error
	chat string
}

func (f *fakeSender) note(text string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sent = append(f.sent, text)
	return f.err
}

func (f *fakeSender) Send(_ context.Context, w notify.Way, m notify.Message) error {
	if m.Kind == notify.Changed {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.last = append(f.last, string(w.Kind)+" "+w.To+w.Chat+": "+m.Title+" "+m.Text)
		return f.err
	}
	return f.note(string(w.Kind) + " " + w.Password + w.Token + ": " + m.Title)
}

func (f *fakeSender) Alive(_ context.Context, l notify.Life, trouble bool) error {
	return f.note(fmt.Sprintf("life %s %t", l.Address, trouble))
}

func (f *fakeSender) FindChat(_ context.Context, token string) (string, error) {
	return f.chat, f.note("find chat with " + token)
}

func (f *fakeSender) take() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	sent := strings.Join(f.sent, "\n")
	f.sent = nil
	return sent
}

type alertsTest struct {
	*testing.T
	srv    *Server
	h      http.Handler
	sender *fakeSender
	log    *bytes.Buffer
	cookie string
	csrf   string
}

func newAlertsTest(t *testing.T) *alertsTest {
	srv, _ := testServer(t, nil)
	seedOwner(t, srv)
	a := &alertsTest{T: t, srv: srv, h: srv.Handler(), sender: &fakeSender{}, log: &bytes.Buffer{}}
	srv.log = slog.New(slog.NewTextHandler(a.log, nil))
	srv.alerts.sender = a.sender
	srv.alerts.name = func() string { return "web-1" }
	a.cookie, a.csrf = login(t, a.h)
	return a
}

// call sends a request and returns the answer without its secrets having to be looked
// for: none may be there.
func (a *alertsTest) call(method, path, body string, want int) map[string]any {
	a.Helper()
	rec := httptest.NewRecorder()
	r := authed(method, "/api/v1/alerts"+path, a.cookie, a.csrf, body)
	r.Host, r.RemoteAddr = "127.0.0.1:8790", "127.0.0.1:4711"
	a.h.ServeHTTP(rec, r)
	if rec.Code != want {
		a.Fatalf("%s %s: %d %s", method, path, rec.Code, rec.Body)
	}
	if strings.Contains(strings.ToLower(rec.Body.String()), "canary") {
		a.Errorf("%s %s shows a secret: %s", method, path, rec.Body)
	}
	var answer map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &answer); err != nil {
		a.Fatal(err)
	}
	return answer
}

// status is what Overview gets, or a program with this key.
func (a *alertsTest) status(token string) map[string]any {
	a.Helper()
	r := authed("GET", "/api/v1/status", a.cookie, a.csrf, "")
	if token != "" {
		r = keyRequest("GET", "/api/v1/status", token, "")
	}
	rec := httptest.NewRecorder()
	a.h.ServeHTTP(rec, r)
	var answer map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &answer); err != nil || rec.Code != 200 {
		a.Fatalf("%d %s", rec.Code, rec.Body)
	}
	return answer
}

func (a *alertsTest) fieldOf(answer map[string]any) string {
	fields, _ := answer["error"].(map[string]any)["fields"].(map[string]any)
	return fmt.Sprint(fields)
}

func (a *alertsTest) audited() string {
	a.Helper()
	page, err := a.srv.audit.List(a.Context(), 0, 100)
	if err != nil {
		a.Fatal(err)
	}
	var lines []string
	for _, e := range page.Events {
		if strings.HasPrefix(e.Action, "alerts.") && (e.Target != "" || e.Outcome != "failure") { // see ownWords
			lines = append([]string{e.Action + " | " + e.Target + " | " + e.Outcome}, lines...)
		}
	}
	return strings.Join(lines, "\n")
}

func with(fields string) string { return `{` + fields + `,"owner_password":"` + ownerPassword + `"}` }

const (
	mailFields = `"kind":"email","host":"SMTP.example.com","port":587,"user":"me@example.com","password":"canary pass","from":"me@example.com","to":"you@example.com"`
	hookFields = `"kind":"slack","address":"` + canaryHook + `"`
)

func TestAlertsSettings(t *testing.T) {
	a := newAlertsTest(t)
	empty := a.call("GET", "", "", 200)
	if fmt.Sprintf("%v %v %v %v %v %v", empty["ways"], empty["life"], empty["sign_ins"], empty["server_name"], empty["most_ways"], empty["unreadable"]) != "[] <nil> true web-1 5 false" {
		t.Errorf("a new server has %v", empty)
	}

	added := a.call("POST", "/ways", with(mailFields), 201)
	mail := added["added"].(string)
	way := added["ways"].([]any)[0].(map[string]any)
	if way["id"] != mail || way["host"] != "smtp.example.com" || way["to"] != "you@example.com" || way["password"] != nil || way["last_at"] != nil || way["failed"] != "" {
		t.Errorf("added %v", way)
	}
	a.sender.chat = "42"
	telegram := a.call("POST", "/ways", with(`"kind":"telegram","token":"`+canaryBot+`","address":"https://canary.example.com/x"`), 201)["added"].(string)
	if sent := a.sender.take(); sent != "find chat with "+canaryBot {
		t.Errorf("asked %q", sent)
	}
	slack := a.call("POST", "/ways", with(hookFields), 201)
	if shown := slack["ways"].([]any)[2].(map[string]any)["address"]; shown != "https://hooks.slack.com/…nary" && !strings.HasPrefix(fmt.Sprint(shown), "https://hooks.slack.com/…") {
		t.Errorf("shows %q", shown)
	}
	settings, err := a.srv.readAlerts()
	if err != nil || len(settings.Ways) != 3 || settings.Ways[1].Chat != "42" || settings.Ways[1].Address != "" || settings.Ways[0].Password != "canary pass" {
		t.Fatalf("stored %d, %v", len(settings.Ways), err)
	}
	if info, err := os.Stat(a.srv.alertsSettingsFile()); err != nil || runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Errorf("the file is %v, %v", info, err)
	}

	// The password stays when nothing goes to another server, and only then.
	a.call("PUT", "/ways/"+mail, with(strings.ReplaceAll(mailFields, `"password":"canary pass"`, `"password":""`)), 200)
	other := strings.ReplaceAll(strings.ReplaceAll(mailFields, `"password":"canary pass"`, `"password":""`), "SMTP.example.com", "mail.example.net")
	if fields := a.fieldOf(a.call("PUT", "/ways/"+mail, with(other), 400)); fields != "map[password:missing]" {
		t.Errorf("another server got the password: %s", fields)
	}
	a.call("PUT", "/ways/"+telegram, with(`"kind":"telegram","token":"","chat":"-100"`), 200)
	if settings, _ = a.srv.readAlerts(); settings.Ways[0].Password != "canary pass" || settings.Ways[1].Token != canaryBot || settings.Ways[1].Chat != "-100" {
		t.Error("a secret that was not typed again is lost")
	}

	a.call("POST", "/ways", with(`"kind":"ntfy","address":"https://ntfy.example.com/topic-canary99","token":"tk_canary"`), 201)
	fifth := a.call("POST", "/ways", with(`"kind":"web","address":"http://10.0.0.7:8080/hook/canary9999","own_network":true`), 201)["added"].(string)
	ntfy := a.call("GET", "", "", 200)["ways"].([]any)[3].(map[string]any)["id"].(string)
	a.call("PUT", "/ways/"+ntfy, with(`"kind":"ntfy","address":"https://ntfy.example.com/other-canary99"`), 200)
	if settings, _ = a.srv.readAlerts(); settings.Ways[3].Token != "tk_canary" {
		t.Error("the token of the same server is lost")
	}
	a.call("PUT", "/ways/"+ntfy, with(`"kind":"ntfy","address":"https://other.example.com/other-canary99"`), 200)
	if settings, _ = a.srv.readAlerts(); settings.Ways[3].Token != "" {
		t.Error("the token went to another server")
	}
	a.call("POST", "/ways", with(hookFields), 409)

	a.call("DELETE", "/ways/"+fifth, with(`"x":1`), 400) // no such field
	a.call("DELETE", "/ways/"+fifth, `{"owner_password":"`+ownerPassword+`"}`, 200)
	a.call("DELETE", "/ways/"+fifth, `{"owner_password":"`+ownerPassword+`"}`, 404)
	a.call("PUT", "/ways/"+mail, with(hookFields), 404) // another kind is another way
	a.call("PUT", "/ways/ffffffffffffffff", with(mailFields), 404)

	named := a.call("PUT", "", with(`"server_name":" Shop & Blog ","sign_ins":false`), 200)
	if named["server_name"] != "Shop & Blog" || named["server_name_default"] != "web-1" || named["sign_ins"] != false {
		t.Errorf("named %v", named)
	}
	if back := a.call("PUT", "", with(`"server_name":"","sign_ins":true`), 200); back["server_name"] != "web-1" {
		t.Errorf("named %v", back)
	}

	life := a.call("PUT", "/life", with(`"address":"https://hc-ping.com/canary-canary-0000"`), 200)["life"].(map[string]any)
	if life["address"] != "https://hc-ping.com/…0000" || life["tells_trouble"] != true {
		t.Errorf("life %v", life)
	}
	if off := a.call("PUT", "/life", with(`"address":""`), 200); off["life"] != nil {
		t.Errorf("life %v", off["life"])
	}

	want := `alerts.way.add | E-mail through smtp.example.com | success
alerts.way.add | Telegram | success
alerts.way.add | Slack | success
alerts.way.change | E-mail through smtp.example.com | success
alerts.way.change | Telegram | success
alerts.way.add | ntfy at ntfy.example.com | success
alerts.way.add | Web address at 10.0.0.7:8080 | success
alerts.way.change | ntfy at ntfy.example.com | success
alerts.way.change | ntfy at other.example.com | success
alerts.way.remove | Web address at 10.0.0.7:8080 | success
alerts.settings | Name Shop & Blog, sign-ins from a new address are not told | success
alerts.settings | Name web-1, sign-ins from a new address are told | success
alerts.life | Sign of life to hc-ping.com | success
alerts.life | Sign of life off | success`
	if got := a.audited(); got != want {
		t.Errorf("audited\n%s", got)
	}
	if strings.Contains(strings.ToLower(a.log.String()), "canary") {
		t.Errorf("logged %s", a.log)
	}
	var stored string
	if err := a.srv.db.QueryRow(`SELECT group_concat(coalesce(target, '') || metadata) FROM audit_events`).Scan(&stored); err != nil || strings.Contains(stored, "canary") {
		t.Errorf("the records hold a secret, %v", err)
	}
}

func TestAlertsRefuse(t *testing.T) {
	a := newAlertsTest(t)
	for body, want := range map[string]string{
		`"kind":"pager"`: "map[kind:invalid]",
		strings.ReplaceAll(mailFields, "you@example.com", `you@example.com\r\nBcc: x@example.com`): "map[to:invalid]",
		strings.ReplaceAll(mailFields, "587", "25"):                                                "map[port:invalid]",
		`"kind":"telegram","token":"x"`:                                                            "map[token:invalid]",
		`"kind":"slack","address":"https://example.com/services/a/b/c"`:                            "map[address:invalid]",
		`"kind":"web","address":"http://example.com/x"`:                                            "map[address:not_https]",
		`"kind":"web","address":"https://127.0.0.1/x"`:                                             "map[address:own]",
		`"kind":"web","address":"https://169.254.169.254/latest"`:                                  "map[address:own]",
		`"kind":"web","address":"http://93.184.216.34/x","own_network":true`:                       "map[address:not_private]",
	} {
		if got := a.fieldOf(a.call("POST", "/ways", with(body), 400)); got != want {
			t.Errorf("%s: %s, want %s", body, got, want)
		}
	}
	for code, want := range map[error]string{
		notify.NobodyWrote: "map[chat:nobody_wrote]", notify.SeveralWrote: "map[chat:several_wrote]", notify.BotTaken: "map[chat:bot_taken]", notify.NotAllowed: "map[token:not_allowed]", errors.New("canary"): "map[token:no_connection]",
	} {
		a.sender.err = code
		if got := a.fieldOf(a.call("POST", "/ways", with(`"kind":"telegram","token":"`+canaryBot+`"`), 400)); got != want {
			t.Errorf("%v: %s, want %s", code, got, want)
		}
	}
	a.sender.err = nil
	if got := a.fieldOf(a.call("PUT", "", with(`"server_name":"a\nb"`), 400)); got != "map[server_name:invalid sign_ins:missing]" {
		t.Errorf("a name of two lines: %s", got)
	}
	a.call("PUT", "", with(`"sign_ins":true,"server_name":"`+strings.Repeat("ä", 61)+`"`), 400)
	a.call("PUT", "/life", with(`"address":"http://example.com/x"`), 400)
	a.call("POST", "/ways/ffffffffffffffff/test", "{}", 404)
	a.call("POST", "/life/test", "{}", 404)
	if a.audited() != "" {
		t.Errorf("audited %s", a.audited())
	}
	if _, err := os.Stat(a.srv.alertsSettingsFile()); err == nil {
		t.Error("something was stored")
	}
}

// Whoever has the password of the owner, and signs in from a new address, could otherwise
// take away the place that would tell of him before the next look.
func TestAPlaceHearsThatItWasSilenced(t *testing.T) {
	a := newAlertsTest(t)
	said := func(want ...string) {
		t.Helper()
		a.srv.alerts.lastWords.Wait()
		a.sender.mu.Lock()
		defer a.sender.mu.Unlock()
		if len(a.sender.last) != len(want) {
			t.Fatalf("said %q", a.sender.last)
		}
		for i, one := range want {
			if !strings.HasPrefix(a.sender.last[i], one) || !strings.Contains(a.sender.last[i], ", from the address 127.0.0.1.") || !strings.HasSuffix(a.sender.last[i], "change your password at once, in Settings.") {
				t.Errorf("said %q, want %q", a.sender.last[i], one)
			}
		}
		a.sender.last = nil
	}
	mail := a.call("POST", "/ways", with(mailFields), 201)["added"].(string)
	said()

	a.call("PUT", "/ways/"+mail, with(mailFields), 200) // nothing is new
	said()
	a.call("PUT", "/ways/"+mail, with(strings.ReplaceAll(mailFields, "canary pass", `canary\u00a0pass`)), 200) // as copied from a web page
	said()
	a.call("PUT", "/ways/"+mail, with(strings.ReplaceAll(mailFields, "you@example.com", "thief@example.com")), 200)
	said("email you@example.com: web-1: this way was changed ")
	a.call("PUT", "/ways/"+mail, with(strings.ReplaceAll(mailFields, "canary pass", "nonsense")), 200) // or it could be broken like that
	said("email thief@example.com: web-1: this way was changed ")

	a.call("PUT", "", with(`"server_name":"shop","sign_ins":true`), 200)
	said()
	a.call("PUT", "", with(`"server_name":"another","sign_ins":false`), 200)
	said("email you@example.com: shop: sign-ins from a new address are not told any more ")
	a.call("PUT", "", with(`"server_name":"","sign_ins":false`), 200)
	said()

	a.call("DELETE", "/ways/"+mail, `{"owner_password":"wrong"}`, 403)
	said()
	a.sender.err = notify.TimedOut
	a.call("DELETE", "/ways/"+mail, `{"owner_password":"`+ownerPassword+`"}`, 200)
	said("email you@example.com: web-1: no more messages here ")
	if log := a.log.String(); !strings.Contains(log, "a way was not told that it was changed") || !strings.Contains(log, "error=timed_out") || strings.Contains(log, "canary") {
		t.Errorf("logged %s", log)
	}
}

// The first address of a server, port 8989, is plain HTTP.
func TestAlertsTakeNoSecretThatOthersCanRead(t *testing.T) {
	a := newAlertsTest(t)
	for _, call := range [][4]string{
		{"POST", "/ways", mailFields, "403"}, {"PUT", "/ways/ffffffffffffffff", mailFields, "403"}, {"PUT", "/life", `"address":"https://hc-ping.com/canary"`, "403"},
		{"PUT", "/life", `"address":""`, "200"}, {"PUT", "", `"server_name":"x","sign_ins":false`, "200"},
	} {
		r := authed(call[0], "/api/v1/alerts"+call[1], a.cookie, a.csrf, with(call[2]))
		r.Host, r.RemoteAddr = "203.0.113.5:8989", "198.51.100.7:4711"
		rec := httptest.NewRecorder()
		a.h.ServeHTTP(rec, r)
		if fmt.Sprint(rec.Code) != call[3] || rec.Code == 403 && !strings.Contains(rec.Body.String(), `"not_encrypted"`) {
			t.Errorf("%s %s: %d %s", call[0], call[1], rec.Code, rec.Body)
		}
	}
	if got := a.call("GET", "", "", 200); fmt.Sprint(got["ways"], got["life"]) != "[] <nil>" {
		t.Errorf("stored %v", got)
	}
}

func TestAlertsNeedTheOwner(t *testing.T) {
	a := newAlertsTest(t)
	way := a.call("POST", "/ways", with(hookFields), 201)["added"].(string)
	before, _ := os.ReadFile(a.srv.alertsSettingsFile())
	calls := [][3]string{
		{"POST", "/ways", mailFields}, {"PUT", "/ways/" + way, hookFields}, {"PUT", "", `"server_name":"x","sign_ins":false`},
		{"PUT", "/life", `"address":"https://hc-ping.com/x"`}, {"DELETE", "/ways/" + way, ""},
	}
	for _, call := range calls {
		body := `{` + strings.TrimPrefix(call[2]+`,"owner_password":"wrong"}`, ",")
		a.call(call[0], call[1], body, 403)
	}
	if after, _ := os.ReadFile(a.srv.alertsSettingsFile()); !bytes.Equal(before, after) {
		t.Error("something changed without the password")
	}
	if got := strings.Count(a.audited(), "failure"); got != len(calls) {
		t.Errorf("%d refusals are in the audit log:\n%s", got, a.audited())
	}
	for _, call := range append(calls, [3]string{"GET", "", ""}, [3]string{"POST", "/ways/" + way + "/test", ""}, [3]string{"POST", "/life/test", ""}) {
		rec := httptest.NewRecorder()
		a.h.ServeHTTP(rec, authed(call[0], "/api/v1/alerts"+call[1], "", "", "{}"))
		if rec.Code != http.StatusUnauthorized {
			t.Errorf("%s %s answers a stranger with %d", call[0], call[1], rec.Code)
		}
	}
}

func TestAlertsTestButton(t *testing.T) {
	a := newAlertsTest(t)
	way := a.call("POST", "/ways", with(hookFields), 201)["added"].(string)
	a.call("PUT", "/life", with(`"address":"https://watch.example.com/x"`), 200)

	answer := a.call("POST", "/ways/"+way+"/test", "{}", 200)["ways"].([]any)[0].(map[string]any)
	if sent := a.sender.take(); sent != "slack : web-1: this is a test" || answer["failed"] != "" || answer["last_at"] == nil {
		t.Errorf("sent %q, answered %v", sent, answer)
	}
	a.sender.err = notify.NotFound
	answer = a.call("POST", "/ways/"+way+"/test", "{}", 200)["ways"].([]any)[0].(map[string]any)
	if answer["failed"] != "not_found" || answer["failed_at"] == nil || answer["last_at"] == nil {
		t.Errorf("answered %v", answer)
	}
	life := a.call("POST", "/life/test", "{}", 200)["life"].(map[string]any)
	if life["failed"] != "not_found" {
		t.Errorf("answered %v", life)
	}
	if got := a.audited(); !strings.HasSuffix(got, "alerts.test | Slack | success\nalerts.test | Slack | failure\nalerts.test | Sign of life to watch.example.com | failure") {
		t.Errorf("audited\n%s", got)
	}
	for range alertTests - 3 {
		a.call("POST", "/life/test", "{}", 200)
	}
	a.call("POST", "/life/test", "{}", 429)
}

func TestAlertsFileThatIsDamaged(t *testing.T) {
	a := newAlertsTest(t)
	for _, text := range []string{`{"ways":"canary"}`, `{"ways":[{"id":"x","kind":"slack","address":"` + canaryHook + `"}]}`, `{"life":{"address":"http://canary.example.com"}}`} {
		if err := os.MkdirAll(filepath.Dir(a.srv.alertsSettingsFile()), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(a.srv.alertsSettingsFile(), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		if answer := a.call("GET", "", "", 200); answer["unreadable"] != true || len(answer["ways"].([]any)) != 0 {
			t.Errorf("%s: %v", text, answer)
		}
		a.srv.lookAfter(t.Context(), time.Now())
	}
	found := func() string { return fmt.Sprint(a.status("")["findings"]) }
	a.srv.lookAfter(t.Context(), time.Now())
	if got := found(); !strings.Contains(got, "id:messages") || !strings.Contains(got, "reason:settings") {
		t.Errorf("Overview says %s", got)
	}
	if answer := a.call("POST", "/ways", with(hookFields), 201); answer["unreadable"] != false {
		t.Errorf("after a new one: %v", answer)
	}
	for range 2 {
		a.srv.lookAfter(t.Context(), time.Now())
	}
	if got, sent := found(), a.sender.take(); got != "[]" || sent != "" {
		t.Errorf("after a new one Overview says %s, and %q was sent", got, sent)
	}
	if !strings.Contains(a.log.String(), "settings not read") || strings.Contains(strings.ToLower(a.log.String()), "canary") {
		t.Errorf("logged %s", a.log)
	}
}

// switchedRedis is a Redis that somebody stops and starts.
type switchedRedis struct {
	*redisadmin.Service
	client *redisadmin.MemoryClient
}

// TestRedisStopsAndComesBack goes the whole way: the check, the message, the real
// request over TLS to a program behind a web address, a restart of the console between,
// and what the page and an API key see.
func TestRedisStopsAndComesBack(t *testing.T) {
	var mu sync.Mutex
	var got []map[string]any
	hook := httptest.NewTLSServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var message map[string]any
		if err := json.Unmarshal(raw, &message); err != nil || r.Method != http.MethodPost || r.URL.Path != "/hook/canary" {
			t.Errorf("%s %s: %s", r.Method, r.URL, raw)
		}
		mu.Lock()
		defer mu.Unlock()
		got = append(got, message)
	}))
	defer hook.Close()
	roots := hook.Client().Transport.(*http.Transport).TLSClientConfig.RootCAs
	sender := &notify.Sender{Roots: roots, Connect: func(ctx context.Context, _ string, _ bool) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "tcp", hook.Listener.Addr().String())
	}}
	take := func() string {
		mu.Lock()
		defer mu.Unlock()
		out := ""
		for _, message := range got {
			out += fmt.Sprintf("%v %v; ", message["kind"], message["title"])
		}
		got = nil
		return out
	}

	a := newAlertsTest(t)
	a.srv.alerts.sender = sender
	redis := switchedRedis{client: &redisadmin.MemoryClient{}}
	redis.Service = redisadmin.NewService(redis.client)
	a.srv.redis = redis
	a.call("POST", "/ways", with(`"kind":"web","address":"https://example.com/hook/canary"`), 201)
	now := time.Now()
	minutes := func(srv *Server, n int) {
		for range n {
			srv.lookAfter(t.Context(), now)
			now = now.Add(watch.Every)
		}
	}
	findings := func() string {
		rec := httptest.NewRecorder()
		a.h.ServeHTTP(rec, authed("GET", "/api/v1/status", a.cookie, a.csrf, ""))
		var body statusBody
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || body.Findings == nil {
			t.Fatalf("%s: %v", rec.Body, err)
		}
		out := body.Components[3].State
		for _, f := range body.Findings {
			out += " " + string(f.ID) + " " + string(f.Level)
		}
		return out
	}

	minutes(a.srv, 5)
	if sent, seen := take(), findings(); sent != "" || seen != "ok" {
		t.Errorf("all is well, but told %q and shows %q", sent, seen)
	}
	redis.client.PingErr = redisadmin.ErrUnavailable
	if seen := findings(); seen != "unavailable redis_down serious" {
		t.Errorf("the page shows %q at once", seen)
	}
	minutes(a.srv, 20)
	if sent := take(); sent != "trouble web-1: Redis does not answer; " {
		t.Errorf("told %q", sent)
	}

	again := New(a.srv.cfg, a.srv.db, nil, a.srv.log, nil, redis)
	again.alerts.sender, again.alerts.name = sender, a.srv.alerts.name
	minutes(again, 20)
	if sent := take(); sent != "" {
		t.Errorf("told again after a restart of the console: %q", sent)
	}
	redis.client.PingErr = nil
	minutes(again, 20)
	if sent := take(); sent != "over web-1: Redis answers again; " {
		t.Errorf("told %q", sent)
	}
	minutes(again, 60)
	if sent := take(); sent != "" {
		t.Errorf("told %q", sent)
	}
	if raw, err := os.ReadFile(a.srv.alertsStateFile()); err != nil || bytes.Contains(raw, []byte("canary")) {
		t.Errorf("the state holds %s, %v", raw, err)
	}
}

func TestStatusAsksTheTools(t *testing.T) {
	code := http.StatusOK
	var both sync.Mutex // the two tools are asked at the same time
	var asked []string
	tool := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		both.Lock()
		asked = append(asked, r.URL.Path)
		both.Unlock()
		if code == http.StatusFound {
			http.Redirect(w, r, "/login", code)
			return
		}
		w.WriteHeader(code)
	}))
	a := newAlertsTest(t)
	a.srv.cfg.PgAdminURL, a.srv.cfg.ToolGatePgAdminUpstream = "https://pgadmin.example.com", tool.URL
	look := func() string {
		rec := httptest.NewRecorder()
		a.h.ServeHTTP(rec, authed("GET", "/api/v1/status", a.cookie, a.csrf, ""))
		var body statusBody
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		return fmt.Sprintf("%s %d", body.Components[4].State, len(body.Findings))
	}
	for _, step := range []struct {
		code int
		want string
	}{{200, "ok 0"}, {302, "ok 0"}, {404, "ok 0"}, {502, "unavailable 1"}} {
		if code = step.code; look() != step.want {
			t.Errorf("with %d: %s", step.code, look())
		}
	}
	code = http.StatusOK
	a.srv.cfg.RedisInsightURL = "https://redis-insight.example.com"
	if got := look(); got != "set_up 0" {
		t.Errorf("one that cannot be asked: %s", got)
	}
	a.srv.cfg.ToolGateRedisUpstream = tool.URL
	if got := look(); got != "ok 0" || asked[len(asked)-1] == asked[len(asked)-2] {
		t.Errorf("both: %s, asked %v", got, asked)
	}
	// Closed to the other programs of the server, it is asked through its socket and nowhere else.
	listener, err := net.Listen("unix", filepath.Join(t.TempDir(), "h.sock"))
	if err != nil {
		t.Fatal(err)
	}
	var throughDoor atomic.Value
	door := &http.Server{Handler: http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { throughDoor.Store(r.URL.Path) })}
	go func() { _ = door.Serve(listener) }()
	a.srv.cfg.ToolGateRedisSocket = listener.Addr().String()
	if got := look(); got != "ok 0" || throughDoor.Load() != "/api/health/" {
		t.Errorf("through its door: %s, asked %v", got, throughDoor.Load())
	}
	_ = door.Close()
	if got := look(); got != "unavailable 1" {
		t.Errorf("without its door, but at its port: %s", got)
	}
	tool.Close()
	if got := look(); got != "unavailable 2" {
		t.Errorf("both are away: %s", got)
	}
}

func TestWhatIsWatched(t *testing.T) {
	a := newAlertsTest(t)
	srv, now := a.srv, time.Now()
	if _, err := srv.watchBackup(t.Context()); !errors.Is(err, watch.ErrNotSetUp) {
		t.Errorf("backups: %v", err)
	}
	if _, err := srv.watchCopy(t.Context()); !errors.Is(err, watch.ErrNotSetUp) {
		t.Errorf("copies: %v", err)
	}
	if _, err := srv.watchDomain(t.Context()); !errors.Is(err, watch.ErrNotSetUp) {
		t.Errorf("the domain: %v", err)
	}
	if _, err := srv.watchRedis(t.Context()); !errors.Is(err, watch.ErrNotSetUp) {
		t.Errorf("Redis: %v", err)
	}
	if _, _, err := srv.watchConnections(t.Context()); !errors.Is(err, watch.ErrNotSetUp) {
		t.Errorf("connections: %v", err)
	}
	if _, err := srv.watchLocks(t.Context()); !errors.Is(err, watch.ErrNotSetUp) {
		t.Errorf("locks: %v", err)
	}
	if _, err := srv.watchUpdates(t.Context()); err == nil || errors.Is(err, watch.ErrNotSetUp) {
		t.Errorf("updates: %v", err)
	}

	srv.cfg.BackupCatalogDir, srv.cfg.BackupOffHostCommand = t.TempDir(), "/usr/local/bin/copy"
	status := func(text string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(srv.cfg.BackupCatalogDir, "status.json"), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	run := func(outcome, code string) string {
		return `"last_run":{"started_at":"2026-12-22T02:30:00Z","finished_at":"2026-12-22T02:41:00Z","outcome":"` + outcome + `","failure_code":` + code + `}`
	}
	const made = `"last_backup":{"completed_at":"2026-12-22T02:35:00Z","database_count":3,"size_bytes":1,"failed_databases":[{"name":"shop","reason":"dump_failed","last_good_at":null}],` +
		`"without":[{"part":"redis","reason":"redis_unavailable"}],"untested":[{"part":"database","name":"blog","reason":"no_room"}]}`
	const loaded = `"last_backup":{"completed_at":"2026-12-22T02:35:00Z","database_count":3,"size_bytes":1,"failed_databases":[],` +
		`"untested":[{"part":"redis","reason":"restore_failed"},{"part":"databases","reason":"once_a_day"}]}`
	for text, want := range map[string]string{
		`{` + run("failed", `"disk_full"`) + `,` + made + `}`: "disk_full 1 [redis] true | ",
		`{` + run("succeeded", `null`) + `,` + loaded + `}`:   " 0 [redis] false | ",
		`{` + run("failed", `"off_host_failed"`) + `}`:        " 0 [] false | off_host_failed",
		`{` + run("failed", `"cancelled"`) + `}`:              " 0 [] false | ",
		`{` + run("succeeded", `null`) + `,"off_host":{"completed":false,"copied_at":null,"last_good_at":"2026-12-01T02:35:00Z","failed":"command_failed"}}`: " 0 [] false | command_failed",
	} {
		status(text)
		made, err := srv.watchBackup(t.Context())
		copied, copyErr := srv.watchCopy(t.Context())
		if got := fmt.Sprintf("%s %d %v %v | %s", made.Failed, made.Incomplete, made.Without, made.Untested, copied.Failed); err != nil || copyErr != nil || got != want {
			t.Errorf("%s: %q, %v %v", text, got, err, copyErr)
		}
	}
	status("oops")
	if _, err := srv.watchBackup(t.Context()); err == nil || errors.Is(err, watch.ErrNotSetUp) {
		t.Errorf("a damaged status: %v", err)
	}

	srv.stats = &fakeStats{T: t, stats: hoststats.Stats{Disks: []hoststats.Disk{
		{Mount: "/", TotalBytes: 100, FreeBytes: 50}, {Mount: "/var", TotalBytes: 200, FreeBytes: 60}, {Mount: "/var/lib", TotalBytes: 300, FreeBytes: 70}, {Mount: "/varx", TotalBytes: 1},
	}}, points: []hoststats.Point{{At: now, MemoryPercent: 91}}}
	srv.cfg.BackupCatalogDir = "/var/backups/redgres"
	disks, err := srv.watchDisks(t.Context())
	if err != nil || fmt.Sprint(disks) != "[{[backups] 60 200} {[system] 50 100}]" {
		t.Errorf("disks %v, %v", disks, err)
	}
	if memory, err := srv.watchMemory(t.Context()); err != nil || len(memory) != 1 || memory[0].Percent != 91 {
		t.Errorf("memory %v, %v", memory, err)
	}
	for folder, want := range map[string]string{"/var/lib/pgsql/18": "/var/lib", "/var/library": "/var", "/varx": "/varx", "/home": "/"} {
		if found := mountOf(srv.stats.(*fakeStats).stats.Disks, folder); found == nil || found.Mount != want {
			t.Errorf("%s is on %v", folder, found)
		}
	}

	srv.care.state = filepath.Join(t.TempDir(), "state.json")
	raw, _ := json.Marshal(servercare.State{At: now, PackageCount: 3, SecurityCount: 1, RebootNeeded: true, Release: servercare.Release{Newer: true}})
	if err := os.WriteFile(srv.care.state, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	if updates, err := srv.watchUpdates(t.Context()); err != nil || updates.Waiting != 4 || updates.Security != 1 || !updates.Restart || !updates.At.Equal(now) {
		t.Errorf("updates %+v, %v", updates, err)
	}
}

// A failed restore test stays until another one passed, whatever backups come after it.
func TestTheWatchedRestoreTest(t *testing.T) {
	srv := newAlertsTest(t).srv
	srv.cfg.BackupCatalogDir = t.TempDir()
	const (
		failed    = `"last_restore_test":{"completed_at":"2026-12-22T02:40:00Z","outcome":"failed"}`
		redis     = `"last_restore_test":{"completed_at":"2026-12-22T02:40:00Z","outcome":"succeeded","parts":["redis"]}`
		passed    = `"last_restore_test":{"completed_at":"2026-12-22T02:40:00Z","outcome":"succeeded"}`
		done      = `"last_run":{"started_at":"2026-12-22T03:30:00Z","finished_at":"2026-12-22T03:41:00Z","outcome":"succeeded","failure_code":null}`
		cancelled = `"last_run":{"started_at":"2026-12-22T03:30:00Z","finished_at":"2026-12-22T03:41:00Z","outcome":"failed","failure_code":"cancelled"}`
	)
	later := func(untested string) string {
		return `"last_backup":{"completed_at":"2026-12-22T03:35:00Z","database_count":3,"size_bytes":1,"failed_databases":[],"untested":[` + untested + `]}`
	}
	const onceADay, noRoom, off = `{"part":"databases","reason":"once_a_day"}`, `{"part":"databases","reason":"no_room"}`, `{"part":"databases","reason":"turned_off"}`
	for name, c := range map[string]struct {
		status []string
		want   bool
	}{
		"the test of the day failed":           {[]string{done, later(onceADay), failed}, true},
		"Redis failed it":                      {[]string{done, later(onceADay), redis}, true},
		"it passed":                            {[]string{done, later(onceADay), passed}, false},
		"the next test had no room":            {[]string{done, later(noRoom), failed}, true},
		"the next test was ended":              {[]string{cancelled, later(""), failed}, true},
		"the owner turned the tests off since": {[]string{done, later(off), failed}, false},
		"there was none yet":                   {[]string{done, later(onceADay)}, false},
	} {
		if err := os.WriteFile(filepath.Join(srv.cfg.BackupCatalogDir, "status.json"), []byte("{"+strings.Join(c.status, ",")+"}"), 0o600); err != nil {
			t.Fatal(err)
		}
		if state, err := srv.watchBackup(t.Context()); err != nil || state.TestFailed != c.want || state.Failed != "" || state.Incomplete != 0 || len(state.Without) != 0 {
			t.Errorf("%s: %+v, %v", name, state, err)
		}
	}
}

func TestTheWatchedCopyIsOnItsWay(t *testing.T) {
	srv := newAlertsTest(t).srv
	srv.cfg.BackupCatalogDir, srv.backups.host.copies = t.TempDir(), filepath.Join(t.TempDir(), "copies.json")
	srv.backups.host.boot = func() (string, time.Time) { return "this start", time.Now() }
	for record, want := range map[string]watch.CopyState{
		`{"last":{"before":"no_connection"},"boot_id":"this start"}`:                                   {Place: true, Failed: "no_connection", Running: true},
		`{"last":{"before":"no_connection"},"boot_id":"another start"}`:                                {Place: true, Failed: "no_connection"},
		`{"last":{"failed":"no_connection","ended_at":"2026-12-22T03:35:00Z"},"boot_id":"this start"}`: {Place: true, Failed: "no_connection"},
		`{"last":{"ended_at":"2026-12-22T03:35:00Z"},"boot_id":"this start"}`:                          {Place: true},
	} {
		if err := os.WriteFile(srv.backups.host.copies, []byte(record), 0o600); err != nil {
			t.Fatal(err)
		}
		if state, err := srv.watchCopy(t.Context()); err != nil || state != want {
			t.Errorf("%s: %+v, %v", record, state, err)
		}
	}
}

// On the first day of a server every address is new, and nobody wants to hear that.
func TestWatchedSignIns(t *testing.T) {
	a := newAlertsTest(t)
	_, begun, err := a.srv.watchSignIns(t.Context(), 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := a.srv.audit.Record("admin", "owner.login", "admin", "success", "aabbccddeeff00112233445566778899", "::ffff:203.0.113.9", nil); err != nil {
		t.Fatal(err)
	}
	if _, err := a.srv.db.Exec(`INSERT INTO retention_settings (name, value, updated_at) VALUES (?, 30, '')`, string(retention.AuditKeepDays)); err != nil {
		t.Fatal(err)
	}
	for age, want := range map[time.Duration]bool{time.Hour: false, 25 * time.Hour: true} {
		if _, err := a.srv.db.Exec(`UPDATE schema_migrations SET applied_at = ?`, time.Now().Add(-age).UTC().Format(time.RFC3339Nano)); err != nil {
			t.Fatal(err)
		}
		list, newest, err := a.srv.watchSignIns(t.Context(), begun)
		if err != nil || len(list) != 1 || list[0].New != want || list[0].Address != "203.0.113.9" || list[0].Days != 30 || newest != begun+1 {
			t.Errorf("a server of %s: %+v up to %d, %v", age, list, newest, err)
		}
	}

	// Every key reads the status, and only one for the audit log reads from where it was.
	if _, err := a.srv.db.Exec(`UPDATE schema_migrations SET applied_at = ?`, time.Now().Add(-25*time.Hour).UTC().Format(time.RFC3339Nano)); err != nil {
		t.Fatal(err)
	}
	a.srv.lookAfter(t.Context(), time.Now())
	if err := a.srv.audit.Record("admin", "owner.login", "admin", "success", "aabbccddeeff00112233445566778899", "203.0.113.77", nil); err != nil {
		t.Fatal(err)
	}
	a.srv.lookAfter(t.Context(), time.Now())
	key := (&keyFixture{T: t, srv: a.srv}).key
	for token, want := range map[string]bool{"": true, key("status", "platform.read"): false, key("audit", "platform.read", "audit.read"): true} {
		found := fmt.Sprint(a.status(token)["findings"])
		if !strings.Contains(found, "id:new_address") || !strings.Contains(found, "days:30") || strings.Contains(found, "203.0.113.77") != want {
			t.Errorf("a key with audit.read %v reads %s", want, found)
		}
	}
}

// Every key reads the status, and only one for PostgreSQL reads whose locks these are.
func TestWatchedLocks(t *testing.T) {
	a := newAlertsTest(t)
	catalog := &postgresadmin.MemoryCatalog{MemoryActivity: postgresadmin.MemoryActivity{LocksUsed: postgresadmin.LockUse{Percent: 83, Database: "shop", User: "app_shop"}}}
	a.srv.postgres = postgresadmin.NewService(catalog, postgresadmin.NewPolicy(config.Config{PostgresDatabase: "postgres", PostgresUser: "redgres_admin"}))
	for range 3 {
		a.srv.lookAfter(t.Context(), time.Now())
	}
	key := (&keyFixture{T: t, srv: a.srv}).key
	for token, want := range map[string]bool{"": true, key("status", "platform.read"): false, key("reader", "platform.read", "postgres.read"): true} {
		found := fmt.Sprint(a.status(token)["findings"])
		if !strings.Contains(found, "id:locks") || !strings.Contains(found, "percent:83") || strings.Contains(found, "shop") != want {
			t.Errorf("a key with postgres.read %v reads %s", want, found)
		}
	}

	// Nobody can sign in, and that is the answer.
	catalog.LocksErr = postgresadmin.NoRoomForLocks{}
	if use, err := a.srv.watchLocks(t.Context()); err != nil || use != (watch.LockState{Percent: 100}) {
		t.Errorf("without room: %+v %v", use, err)
	}
	catalog.LocksErr = errors.New("canary")
	if _, err := a.srv.watchLocks(t.Context()); !errors.Is(err, postgresadmin.ErrUnavailable) {
		t.Errorf("without PostgreSQL: %v", err)
	}
}

// With a full disk the state is not written, and the log is on the same disk.
func TestAStateThatCannotBeWrittenIsLoggedOnce(t *testing.T) {
	a := newAlertsTest(t)
	if err := os.MkdirAll(filepath.Join(a.srv.alertsStateFile(), "in the way"), 0o700); err != nil {
		t.Fatal(err)
	}
	for i := range 10 {
		a.srv.lookAfter(t.Context(), time.Now().Add(time.Duration(i)*time.Minute))
	}
	if log := a.log.String(); strings.Count(log, "\n") != 1 || !strings.Contains(log, "state not written") || strings.Contains(log, ".alerts-state.json.") {
		t.Errorf("logged %s", log)
	}
}

func TestWatchedWrongCode(t *testing.T) {
	a := newAlertsTest(t)
	_, begun, err := a.srv.watchSignIns(t.Context(), 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, action := range []string{auth.CodeRefused, auth.SignInRefused} {
		if err := a.srv.audit.Record("admin", action, "admin", "failure", "aabbccddeeff00112233445566778899", "203.0.113.9", nil); err != nil {
			t.Fatal(err)
		}
	}
	if list, _, err := a.srv.watchSignIns(t.Context(), begun); err != nil || len(list) != 2 || !list[0].Code || list[1].Code {
		t.Errorf("%+v, %v", list, err)
	}
}

func TestWatchAlertsEndsWithTheConsole(t *testing.T) {
	a := newAlertsTest(t)
	a.call("POST", "/ways", with(hookFields), 201)
	if err := os.Remove(a.srv.alertsStateFile()); err != nil {
		t.Fatal(err)
	}
	write, writes := a.srv.alerts.watcher.Save, 0
	a.srv.alerts.watcher.Save = func(state []byte) error {
		if writes++; writes == 1 {
			return errors.New("no space left on device")
		}
		return write(state)
	}
	ctx, cancel := context.WithCancel(t.Context())
	ended := make(chan struct{})
	go func() { a.srv.WatchAlerts(ctx); close(ended) }()
	cancel()
	select {
	case <-ended:
	case <-time.After(10 * time.Second):
		t.Fatal("the watcher does not end")
	}
	if _, err := os.Stat(a.srv.alertsStateFile()); err != nil {
		t.Errorf("there is room again, but the state was not written: %v", err)
	}
	if a.log.Len() != 0 {
		t.Errorf("logged %s", a.log)
	}
}
