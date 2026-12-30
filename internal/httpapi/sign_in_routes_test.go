package httpapi

import (
	"context"
	"crypto/hmac"
	"crypto/sha1"
	"encoding/base32"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/SSujitX/redgres/internal/audit"
	"github.com/SSujitX/redgres/internal/auth"
)

// signInFixture is a server with an owner, and a browser that keeps its cookies.
type signInFixture struct {
	*testing.T
	srv     *Server
	h       http.Handler
	cookies map[string]string
	csrf    string
	secret  []byte
}

func newSignInFixture(t *testing.T) *signInFixture {
	t.Helper()
	srv, _ := testServer(t, nil)
	seedOwner(t, srv)
	return &signInFixture{T: t, srv: srv, h: srv.Handler(), cookies: map[string]string{}}
}

type answered struct {
	code   int
	header http.Header
	raw    string
	body   map[string]any
}

func (a answered) errorCode() string {
	about, _ := a.body["error"].(map[string]any)
	code, _ := about["code"].(string)
	return code
}

func (a answered) field(name string) string {
	about, _ := a.body["error"].(map[string]any)
	fields, _ := about["fields"].(map[string]any)
	value, _ := fields[name].(string)
	return value
}

// send is a request of this browser, through the tunnel from an address, or from this server when it is empty.
func (f *signInFixture) send(method, path, body, from string) answered {
	f.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.RemoteAddr, req.Host = "127.0.0.1:12345", "127.0.0.1:8790"
	req.Header.Set("Origin", "http://127.0.0.1:8790")
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(csrfHeader, f.csrf)
	if from != "" {
		req.Header.Set("CF-Connecting-IP", from)
	}
	for name, value := range f.cookies {
		req.AddCookie(&http.Cookie{Name: name, Value: value})
	}
	rec := httptest.NewRecorder()
	f.h.ServeHTTP(rec, req)
	for _, cookie := range rec.Result().Cookies() {
		if f.cookies[cookie.Name] = cookie.Value; cookie.MaxAge < 0 {
			delete(f.cookies, cookie.Name)
		}
	}
	got := answered{code: rec.Code, header: rec.Header(), raw: rec.Body.String()}
	_ = json.Unmarshal(rec.Body.Bytes(), &got.body)
	if csrf, ok := got.body["csrf_token"].(string); ok {
		f.csrf = csrf
	}
	return got
}

func (f *signInFixture) password(password, from string) answered {
	f.Helper()
	return f.send("POST", "/api/v1/auth/login", `{"username":"admin","password":"`+password+`"}`, from)
}

func (f *signInFixture) code(code, from string) answered {
	f.Helper()
	return f.send("POST", "/api/v1/auth/login/code", `{"code":"`+code+`"}`, from)
}

func (f *signInFixture) want(got answered, code int, errorCode string) answered {
	f.Helper()
	if got.code != code || got.errorCode() != errorCode {
		f.Fatalf("got %d %q, want %d %q: %s", got.code, got.errorCode(), code, errorCode, got.raw)
	}
	return got
}

// appCode is what the app on the phone shows, some steps from now. It is written here again,
// so that it does not follow a mistake of the server.
func (f *signInFixture) appCode(steps int64) string {
	var counter [8]byte
	binary.BigEndian.PutUint64(counter[:], uint64(time.Now().Unix()/30+steps))
	mac := hmac.New(sha1.New, f.secret)
	mac.Write(counter[:])
	sum := mac.Sum(nil)
	at := sum[19] & 15
	return fmt.Sprintf("%06d", (binary.BigEndian.Uint32(sum[at:])&0x7fffffff)%1_000_000)
}

// wrongCode is one that no step of now has.
func (f *signInFixture) wrongCode() string {
	for n := 0; ; n++ {
		code, good := fmt.Sprintf("%06d", n), false
		for step := int64(-3); step <= 3; step++ {
			good = good || code == f.appCode(step)
		}
		if !good {
			return code
		}
	}
}

// turnOn signs in and turns the second step on, with the code of the step before now, so
// that the one of now is still good for a sign-in.
func (f *signInFixture) turnOn() (recovery []string) {
	f.Helper()
	f.want(f.password(ownerPassword, ""), 200, "")
	start := f.want(f.send("POST", "/api/v1/auth/two-step/start", `{"owner_password":"`+ownerPassword+`"}`, ""), 200, "")
	secret, err := base32.StdEncoding.DecodeString(start.body["key"].(string))
	if err != nil {
		f.Fatal(err)
	}
	f.secret = secret
	on := f.want(f.send("POST", "/api/v1/auth/two-step/on", `{"code":"`+f.appCode(-1)+`"}`, ""), 200, "")
	for _, code := range on.body["recovery_codes"].([]any) {
		recovery = append(recovery, code.(string))
	}
	if len(recovery) != auth.RecoveryCodes {
		f.Fatalf("%d recovery codes", len(recovery))
	}
	return recovery
}

func (f *signInFixture) audited(action, outcome string) (n int) {
	f.Helper()
	if err := f.srv.db.QueryRow(`SELECT COUNT(*) FROM audit_events WHERE action = ? AND outcome = ?`, action, outcome).Scan(&n); err != nil {
		f.Fatal(err)
	}
	return n
}

func (f *signInFixture) exec(statement string, args ...any) {
	f.Helper()
	if _, err := f.srv.db.Exec(statement, args...); err != nil {
		f.Fatal(err)
	}
}

// longAgo moves the last proof of the password out of its 30 minutes.
func (f *signInFixture) longAgo() {
	f.Helper()
	f.exec(`UPDATE session_facts SET proved_at = ?`, time.Now().Add(-auth.ProofLife-time.Minute).UTC().Format(time.RFC3339Nano))
}

func TestSignInWithTheSecondStep(t *testing.T) {
	f := newSignInFixture(t)
	recovery := f.turnOn()
	f.cookies = map[string]string{}

	// The password alone is no session.
	first := f.want(f.password(ownerPassword, ""), 200, "")
	if first.body["step"] != "code" || f.cookies[sessionCookieName] != "" || strings.Contains(first.raw, "csrf") || strings.Contains(first.raw, "admin") {
		t.Fatalf("after the password: %s %v", first.raw, f.cookies)
	}
	cookie := first.header.Get("Set-Cookie")
	for _, part := range []string{"redgres_sign_in=", "Path=/api/v1/auth/login", "Max-Age=300", "HttpOnly", "SameSite=Strict"} {
		if !strings.Contains(cookie, part) {
			t.Errorf("cookie without %s: %s", part, cookie)
		}
	}
	f.want(f.send("GET", "/api/v1/session", "", ""), 401, CodeUnauthorized)

	wrong := f.want(f.code(f.wrongCode(), ""), 401, CodeCodeWrong)
	if at, err := time.Parse(time.RFC3339, wrong.field("server_time")); err != nil || time.Since(at).Abs() > time.Minute {
		t.Errorf("the time of the server: %q", wrong.field("server_time"))
	}
	done := f.want(f.code(f.appCode(0), ""), 200, "")
	if f.cookies[sessionCookieName] == "" || f.cookies[signInCookieName] != "" || done.header.Get("Cache-Control") != "no-store, max-age=0" {
		t.Fatalf("after the code: %v %v", f.cookies, done.header)
	}
	session := f.want(f.send("GET", "/api/v1/session", "", ""), 200, "")
	before, _ := session.body["sign_in"].(map[string]any)
	if before["failed"] != 1.0 || before["had_password"] != 0.0 || before["address"] != "127.0.0.1" {
		t.Errorf("the sign-in before: %v", before)
	}

	// A recovery code goes into the same field, and once.
	f.cookies = map[string]string{}
	f.password(ownerPassword, "")
	f.want(f.code(recovery[0], ""), 200, "")
	f.cookies = map[string]string{}
	f.password(ownerPassword, "")
	f.want(f.code(recovery[0], ""), 401, CodeCodeWrong)
	var steps string
	if err := f.srv.db.QueryRow(`SELECT group_concat(COALESCE(json_extract(metadata, '$.second_step'), '-'), ' ') FROM audit_events WHERE action = 'owner.login' AND outcome = 'success'`).Scan(&steps); err != nil || steps != "- app recovery_code" {
		t.Errorf("audited %q %v", steps, err)
	}
	if got := f.audited(auth.CodeRefused, "failure"); got != 2 {
		t.Errorf("wrong codes audited %d times", got)
	}
}

func TestTheCodeIsAskedOnlyAfterThePassword(t *testing.T) {
	f := newSignInFixture(t)
	f.turnOn()
	f.cookies = map[string]string{}
	wrong := f.want(f.password("not-the-password", ""), 401, CodeUnauthorized)
	if strings.Contains(wrong.raw, "code\":\"code") || f.cookies[signInCookieName] != "" {
		t.Fatalf("a wrong password says that there is a second step: %s", wrong.raw)
	}
	f.want(f.code(f.appCode(0), ""), 401, CodeSignInExpired)
	f.cookies[signInCookieName] = strings.Repeat("ab", 32)
	f.want(f.code(f.appCode(0), ""), 401, CodeSignInExpired)
	if got := f.audited(auth.CodeRefused, "failure"); got != 0 {
		t.Fatalf("a code without the password counts as somebody who has it: %d", got)
	}

	// It is bound to the browser, to its time and to the password of that moment.
	f.password(ownerPassword, "")
	other := &signInFixture{T: t, srv: f.srv, h: f.h, cookies: map[string]string{}, secret: f.secret}
	other.want(other.code(other.appCode(0), ""), 401, CodeSignInExpired)

	for name, end := range map[string]func(){
		"five minutes": func() {
			for _, one := range f.srv.signIns.pending {
				one.until = time.Now().Add(-time.Second)
			}
		},
		"a new password": func() {
			hash, err := auth.HashWithParams("another-good-password", auth.Params{Memory: 64, Time: 1, Parallelism: 1, SaltLen: 16, KeyLen: 32})
			if err == nil {
				_, err = auth.StoreOwner(f.srv.db, "", hash, true)
			}
			if err != nil {
				t.Fatal(err)
			}
		},
	} {
		f.want(f.password(ownerPassword, ""), 200, "")
		left := len(f.srv.signIns.pending)
		if name == "a new password" {
			left-- // the other one stays until it is noted that no code came in time
		}
		end()
		f.want(f.code(f.appCode(0), ""), 401, CodeSignInExpired)
		if got := len(f.srv.signIns.pending); got != left {
			t.Errorf("%s: %d still pending, want %d", name, got, left)
		}
		if hash, err := ownerHash(); err != nil {
			t.Fatal(err)
		} else if _, err := auth.StoreOwner(f.srv.db, "", hash, true); err != nil {
			t.Fatal(err)
		}
	}
}

// Somebody who has the password and stops at the code leaves a trace, and the owner sees it.
func TestThePasswordWithoutACodeIsNoted(t *testing.T) {
	f := newSignInFixture(t)
	f.turnOn()
	stranger := &signInFixture{T: t, srv: f.srv, h: f.h, cookies: map[string]string{}}
	stranger.want(stranger.password(ownerPassword, "198.51.100.7"), 200, "")
	stranger.want(stranger.password(ownerPassword, "198.51.100.8"), 200, "")
	stranger.want(stranger.code(f.wrongCode(), "198.51.100.8"), 401, CodeCodeWrong)
	f.srv.notePasswordOnly(time.Now())
	if got := f.audited(auth.CodeRefused, audit.NoAnswer); got != 0 {
		t.Fatalf("%d noted while the code can still come", got)
	}
	// The owner begins twice and gets in. Neither is one that gave up.
	f.cookies = map[string]string{}
	f.password(ownerPassword, "203.0.113.9")
	f.password(ownerPassword, "203.0.113.9")
	f.want(f.code(f.appCode(1), "203.0.113.9"), 200, "")

	f.srv.notePasswordOnly(time.Now().Add(pendingLife))
	var address string
	if err := f.srv.db.QueryRow(`SELECT client_ip FROM audit_events WHERE action = ? AND outcome = ?`, auth.CodeRefused, audit.NoAnswer).Scan(&address); err != nil || address != "198.51.100.7" {
		t.Fatalf("noted %q, %v", address, err)
	}
	if got := f.audited(auth.CodeRefused, audit.NoAnswer); got != 1 {
		t.Fatalf("noted %d times", got)
	}
	f.srv.notePasswordOnly(time.Now().Add(2 * pendingLife))
	if got := f.audited(auth.CodeRefused, audit.NoAnswer); got != 1 {
		t.Fatalf("noted again: %d", got)
	}

	f.exec(`UPDATE two_step SET last_step = 0`)
	f.password(ownerPassword, "203.0.113.9")
	f.want(f.code(f.appCode(0), "203.0.113.9"), 200, "")
	before, _ := f.want(f.send("GET", "/api/v1/session", "", ""), 200, "").body["sign_in"].(map[string]any)
	if before["had_password"] != 1.0 || before["address"] != "203.0.113.9" {
		t.Fatalf("the owner sees %v", before)
	}
}

func TestWrongCodesEndTheSignIn(t *testing.T) {
	f := newSignInFixture(t)
	f.turnOn()
	f.cookies = map[string]string{}
	f.password(ownerPassword, "203.0.113.9")
	for i := 1; i < pendingWrongCodes; i++ {
		f.want(f.code(f.wrongCode(), "203.0.113.9"), 401, CodeCodeWrong)
	}
	// The last answer says what happened, with the clock that may be the reason.
	last := f.want(f.code(f.wrongCode(), "203.0.113.9"), 401, CodeSignInExpired)
	if !strings.Contains(last.raw, "fifth wrong code") || last.field("server_time") == "" || f.cookies[signInCookieName] != "" {
		t.Errorf("after the fifth: %s", last.raw)
	}
	f.want(f.code(f.appCode(0), "203.0.113.9"), 401, CodeSignInExpired)
	// The right password does not clear the count of the codes.
	f.want(f.password(ownerPassword, "203.0.113.9"), 200, "")
	limited := f.want(f.code(f.appCode(0), "203.0.113.9"), 429, CodeRateLimited)
	if limited.header.Get("Retry-After") == "" {
		t.Error("no Retry-After")
	}
	// Somewhere else the owner gets in at once.
	f.want(f.password(ownerPassword, "203.0.113.10"), 200, "")
	f.want(f.code(f.appCode(0), "203.0.113.10"), 200, "")
}

func TestRootTurnsTheSecondStepOffWhileSomebodySignsIn(t *testing.T) {
	f := newSignInFixture(t)
	f.turnOn()
	f.cookies = map[string]string{}
	f.password(ownerPassword, "")
	if _, err := f.srv.twoStep().TurnOff(auth.ByOwner{Actor: "admin", How: "command"}); err != nil {
		t.Fatal(err)
	}
	f.want(f.code("000000", ""), 200, "")
	f.cookies = map[string]string{}
	f.want(f.password(ownerPassword, ""), 200, "")
	if f.cookies[sessionCookieName] == "" {
		t.Fatal("the password alone opens again")
	}
}

func TestTheKeyFileIsGone(t *testing.T) {
	f := newSignInFixture(t)
	recovery := f.turnOn()
	if err := os.Remove(f.srv.twoStep().KeyFile); err != nil {
		t.Fatal(err)
	}
	f.cookies = map[string]string{}
	f.password(ownerPassword, "")
	if got := f.want(f.code(f.appCode(0), ""), 409, CodeConflict); !strings.Contains(got.raw, "recovery code") {
		t.Errorf("the answer names no way: %s", got.raw)
	}
	f.want(f.code(recovery[1], ""), 200, "")
}

func TestTwoStepSettings(t *testing.T) {
	f := newSignInFixture(t)
	f.want(f.password(ownerPassword, ""), 200, "")
	if got := f.want(f.send("GET", "/api/v1/auth/two-step", "", ""), 200, ""); got.body["on"] != false || got.body["since"] != nil {
		t.Fatalf("off: %s", got.raw)
	}
	path := "/api/v1/auth/two-step"
	f.want(f.send("POST", path+"/on", `{"code":"123456"}`, ""), 409, CodeSignInExpired)
	f.want(f.send("POST", path+"/start", `{"owner_password":"wrong"}`, ""), 403, CodeReauthRequired)
	f.want(f.send("POST", path+"/off", `{"owner_password":"`+ownerPassword+`","code":"123456"}`, ""), 409, CodeConflict)

	start := f.want(f.send("POST", path+"/start", `{"owner_password":"`+ownerPassword+`"}`, ""), 200, "")
	key, address := start.body["key"].(string), start.body["address"].(string)
	if !strings.HasPrefix(address, "otpauth://totp/Redgres:admin") || !strings.Contains(address, "secret="+key) || start.header.Get("Cache-Control") != "no-store, max-age=0" {
		t.Fatalf("start %s", start.raw)
	}
	rows := start.body["qr"].([]any)
	for _, row := range rows {
		if len(row.(string)) != len(rows) || strings.Trim(row.(string), "01") != "" {
			t.Fatalf("the picture is no square: %v", rows)
		}
	}
	// Every QR code has the same corner.
	for y, want := range []string{"1111111", "1000001", "1011101", "1011101", "1011101", "1000001", "1111111"} {
		if !strings.HasPrefix(rows[y].(string), want) {
			t.Fatalf("row %d of the picture: %s", y, rows[y])
		}
	}
	f.secret, _ = base32.StdEncoding.DecodeString(key)
	f.want(f.send("POST", path+"/on", `{"code":"`+f.wrongCode()+`"}`, ""), 403, CodeCodeWrong)
	if got := f.send("GET", path, "", ""); got.body["on"] != false {
		t.Fatal("on without a good code")
	}
	f.want(f.send("POST", path+"/on", `{"code":"`+f.appCode(-1)+`"}`, ""), 200, "")
	// Whoever sends it again, because the answer was lost, hears that it is on.
	f.want(f.send("POST", path+"/on", `{"code":"`+f.appCode(0)+`"}`, ""), 409, CodeConflict)
	got := f.want(f.send("GET", path, "", ""), 200, "")
	if got.body["on"] != true || got.body["recovery_codes_left"] != 10.0 || strings.Contains(got.raw, key) {
		t.Fatalf("on: %s", got.raw)
	}
	f.want(f.send("POST", path+"/start", `{"owner_password":"`+ownerPassword+`"}`, ""), 409, CodeConflict)

	change := func(password, code string) string {
		return `{"owner_password":"` + password + `","code":"` + code + `"}`
	}
	for _, way := range []string{"/off", "/recovery-codes"} {
		f.want(f.send("POST", path+way, change("wrong", f.appCode(0)), ""), 403, CodeReauthRequired)
		f.want(f.send("POST", path+way, change(ownerPassword, f.wrongCode()), ""), 403, CodeCodeWrong)
		f.want(f.send("POST", path+way, change(ownerPassword, ""), ""), 403, CodeCodeWrong)
	}
	fresh := f.want(f.send("POST", path+"/recovery-codes", change(ownerPassword, f.appCode(0)), ""), 200, "")
	// That code is used up, so the owner turns it off with a recovery code.
	f.want(f.send("POST", path+"/off", change(ownerPassword, fresh.body["recovery_codes"].([]any)[0].(string)), ""), 204, "")
	if got := f.send("GET", path, "", ""); got.body["on"] != false {
		t.Fatal("still on")
	}
	for _, want := range []struct {
		action, outcome string
		n               int
	}{
		{"owner.two_step.on", "started", 1}, {"owner.two_step.on", "success", 1}, {"owner.two_step.on", "failure", 5}, {"owner.two_step.off", "success", 1}, {"owner.two_step.off", "failure", 4}, {"owner.recovery_codes.new", "success", 1}, {"owner.recovery_codes.new", "failure", 3},
	} {
		if got := f.audited(want.action, want.outcome); got != want.n {
			t.Errorf("%s %s audited %d times, want %d", want.action, want.outcome, got, want.n)
		}
	}
}

func TestTheKeyIsShownOnlyOverAnEncryptedWay(t *testing.T) {
	f := newSignInFixture(t)
	f.password(ownerPassword, "")
	req := authed("POST", "/api/v1/auth/two-step/start", f.cookies[sessionCookieName], f.csrf, `{"owner_password":"`+ownerPassword+`"}`)
	req.Host = "203.0.113.10:8989"
	rec := httptest.NewRecorder()
	f.h.ServeHTTP(rec, req)
	if rec.Code != 403 || !strings.Contains(rec.Body.String(), CodeInsecureTransport) {
		t.Fatalf("%d %s", rec.Code, rec.Body.String())
	}
}

func TestTheStartedKeyBelongsToOneSession(t *testing.T) {
	f := newSignInFixture(t)
	f.password(ownerPassword, "")
	start := f.want(f.send("POST", "/api/v1/auth/two-step/start", `{"owner_password":"`+ownerPassword+`"}`, ""), 200, "")
	f.secret, _ = base32.StdEncoding.DecodeString(start.body["key"].(string))
	f.password(ownerPassword, "")
	f.want(f.send("POST", "/api/v1/auth/two-step/on", `{"code":"`+f.appCode(0)+`"}`, ""), 409, CodeSignInExpired)
}

func TestASessionThatAnotherSignInEndedSaysSo(t *testing.T) {
	f := newSignInFixture(t)
	f.password(ownerPassword, "203.0.113.9")
	other := &signInFixture{T: t, srv: f.srv, h: f.h, cookies: map[string]string{}}
	other.want(other.password(ownerPassword, "198.51.100.4"), 200, "")
	for _, path := range []string{"/api/v1/session", "/api/v1/audit"} {
		got := f.want(f.send("GET", path, "", "203.0.113.9"), 401, CodeUnauthorized)
		if got.field("reason") != "signed_in_elsewhere" || got.field("address") != "198.51.100.4" || got.field("at") == "" {
			t.Fatalf("%s: %s", path, got.raw)
		}
	}
	// Whoever has no such session learns nothing about the sign-ins.
	stranger := &signInFixture{T: t, srv: f.srv, h: f.h, cookies: map[string]string{sessionCookieName: strings.Repeat("ab", 32)}}
	if got := stranger.want(stranger.send("GET", "/api/v1/session", "", ""), 401, CodeUnauthorized); strings.Contains(got.raw, "198.51.100.4") || got.field("reason") != "" {
		t.Fatalf("a stranger: %s", got.raw)
	}
	// Signing out is not being signed out.
	other.want(other.send("POST", "/api/v1/auth/logout", "", ""), 200, "")
	other.cookies[sessionCookieName] = "gone"
	if got := other.send("GET", "/api/v1/session", "", ""); got.field("reason") != "" {
		t.Fatalf("after signing out: %s", got.raw)
	}
}

func TestSavedPasswordsAskAgainAfterHalfAnHour(t *testing.T) {
	f := newSignInFixture(t)
	reveal := func() answered {
		f.Helper()
		return f.send("POST", "/api/v1/tools/pgadmin/credentials/reveal", "", "")
	}
	f.password(ownerPassword, "")
	if got := reveal(); got.errorCode() == CodePasswordNeeded {
		t.Fatalf("right after the sign-in: %s", got.raw)
	}
	f.longAgo()
	f.want(reveal(), 403, CodePasswordNeeded)
	f.want(f.send("POST", "/api/v1/auth/confirm", `{"owner_password":"wrong"}`, ""), 403, CodeReauthRequired)
	f.want(reveal(), 403, CodePasswordNeeded)
	if got := f.audited("owner.confirm", "failure"); got != 1 {
		t.Errorf("a wrong password audited %d times", got)
	}
	f.want(f.send("POST", "/api/v1/auth/confirm", `{"owner_password":"`+ownerPassword+`"}`, ""), 204, "")
	if got := reveal(); got.errorCode() == CodePasswordNeeded {
		t.Fatalf("after the password: %s", got.raw)
	}
	// Anything that takes the password counts.
	f.longAgo()
	f.want(f.send("POST", "/api/v1/auth/two-step/start", `{"owner_password":"`+ownerPassword+`"}`, ""), 200, "")
	if got := reveal(); got.errorCode() == CodePasswordNeeded {
		t.Fatalf("after another dialog: %s", got.raw)
	}
	for range 5 {
		f.send("POST", "/api/v1/auth/confirm", `{"owner_password":"wrong"}`, "")
	}
	f.want(f.send("POST", "/api/v1/auth/confirm", `{"owner_password":"`+ownerPassword+`"}`, ""), 429, CodeRateLimited)
}

// Every route that shows a password of something that exists asks. A new route has to say
// what it shows, and the catalogue then puts the check in front of it.
func TestEveryRouteWithASavedPasswordAsks(t *testing.T) {
	f := newSignInFixture(t)
	f.password(ownerPassword, "")
	f.longAgo()
	asked := []string{}
	for _, e := range f.srv.endpoints() {
		if e.public || e.method == http.MethodGet {
			continue
		}
		path := strings.NewReplacer("{db}", "shop", "{username}", "app", "{id}", "1", "{name}", "x", "{schema}", "public", "{table}", "t", "{tool}", "x").Replace(e.path)
		if e.path == "/api/v1/auth/logout" || e.path == "/api/v1/auth/password" {
			continue
		}
		if got := f.send(e.method, path, "{}", ""); got.errorCode() == CodePasswordNeeded {
			asked = append(asked, e.method+" "+e.path)
		}
	}
	want := []string{
		"POST /api/v1/postgres/databases/{db}/connection/reveal",
		"POST /api/v1/postgres/databases/{db}/credentials/rotate",
		"POST /api/v1/redis/users/{username}/connection/reveal",
		"POST /api/v1/redis/users/{username}/credentials/rotate",
		"POST /api/v1/tools/pgadmin/credentials/reveal",
	}
	if strings.Join(asked, "\n") != strings.Join(want, "\n") {
		t.Fatalf("asked for\n%s\nwant\n%s", strings.Join(asked, "\n"), strings.Join(want, "\n"))
	}
}

// crowd is enough wrong passwords, each from another address, that new places have to wait.
func (f *signInFixture) crowd() {
	f.Helper()
	store := auth.AttemptStore{DB: f.srv.db}
	for i := range auth.ManyFailures {
		if err := store.ReserveFailure("admin", fmt.Sprintf("198.51.%d.%d", i/200, i%200), time.Now()); err != nil {
			f.Fatal(err)
		}
	}
}

func TestGuessingFromEverywhereSlowsStrangersOnly(t *testing.T) {
	f := newSignInFixture(t)
	f.want(f.password(ownerPassword, "203.0.113.9"), 200, "")
	f.crowd()
	for n := range maxWaiting {
		if _, ok := f.srv.signIns.takePlace(strconv.Itoa(n)); !ok {
			t.Fatalf("no place for number %d", n+1)
		}
	}
	// A crowd has any number of addresses, and is one row in the audit log.
	for n := range 30 {
		limited := f.want(f.password(ownerPassword, fmt.Sprintf("2001:db8:7:%x::1", n)), 429, CodeRateLimited)
		if got := limited.header.Get("Retry-After"); got != "11" {
			t.Errorf("Retry-After %q", got)
		}
	}
	if got := f.audited(auth.SignInRefused, "rate_limited"); got != 1 {
		t.Errorf("the crowd is audited %d times", got)
	}
	// The owner at a known place goes straight in.
	begun := time.Now()
	f.want(f.password(ownerPassword, "203.0.113.9"), 200, "")
	if took := time.Since(begun); took > turnEvery {
		t.Errorf("the owner waited %v", took)
	}
	// One customer of a provider has 65,536 networks of IPv6, and one place in the queue.
	f.srv.signIns.waiting = nil
	if _, ok := f.srv.signIns.takePlace("2001:db8:7::/48"); !ok {
		t.Fatal("no place in an empty queue")
	}
	f.want(f.password(ownerPassword, "2001:db8:7:99::1"), 429, CodeRateLimited)
	// With room in the queue a stranger gets a turn, and the right password still opens.
	f.srv.signIns.waiting = nil
	f.want(f.password(ownerPassword, "192.0.2.50"), 200, "")
	if got := len(f.srv.signIns.waiting); got != 0 {
		t.Errorf("%d still wait", got)
	}
}

// Somebody who asks and hangs up holds no place, and is counted, so that this ends too.
func TestHangingUpHoldsNobodyUp(t *testing.T) {
	f := newSignInFixture(t)
	f.crowd()
	f.srv.signIns.turn = time.Now().Add(time.Minute) // nobody is due
	for n := range 12 {
		req := httptest.NewRequest("POST", "/api/v1/auth/login", strings.NewReader(`{"username":"admin","password":"x"}`))
		req.RemoteAddr, req.Host = "127.0.0.1:12345", "127.0.0.1:8790"
		req.Header.Set("Origin", "http://127.0.0.1:8790")
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("CF-Connecting-IP", "203.0.113.66")
		ctx, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
		rec := httptest.NewRecorder()
		f.h.ServeHTTP(rec, req.WithContext(ctx))
		cancel()
		if held := rec.Code == http.StatusTooManyRequests; held != (n >= 5) {
			t.Fatalf("request %d: %d", n+1, rec.Code)
		}
	}
	f.srv.signIns.turn = time.Time{}
	begun := time.Now()
	f.want(f.password(ownerPassword, "192.0.2.50"), 200, "")
	if took := time.Since(begun); took > turnEvery {
		t.Errorf("the owner waited %v for turns that nobody took", took)
	}
}

// One network is one row, although every request has another address of it.
func TestALockedNetworkIsAuditedOnce(t *testing.T) {
	f := newSignInFixture(t)
	store := auth.AttemptStore{DB: f.srv.db}
	for range 10 {
		if err := store.Record("admin", "2001:db8:1:2::1", false, time.Now()); err != nil {
			t.Fatal(err)
		}
		_ = store.ReserveSetupFailure("2001:db8:1:2::1", time.Now())
	}
	f.exec(`UPDATE login_attempts SET attempted_at = ? WHERE username <> 'admin'`, time.Now().Add(time.Minute).UTC().Format(time.RFC3339Nano))
	for i := range 20 {
		from := fmt.Sprintf("2001:db8:1:2::%x", i+16)
		f.want(f.password("wrong", from), 429, CodeRateLimited)
		f.want(f.send("POST", "/api/v1/setup/check", `{"token":"`+strings.Repeat("ab", 32)+`"}`, from), 429, CodeRateLimited)
	}
	for _, action := range []string{auth.SignInRefused, "owner.create"} {
		if got := f.audited(action, "rate_limited"); got != 1 {
			t.Errorf("%s: %d rows", action, got)
		}
	}
}

func TestTurns(t *testing.T) {
	var turns signIns
	leave, ok := turns.takePlace("a")
	if !ok {
		t.Fatal("no place in an empty queue")
	}
	if _, twice := turns.takePlace("a"); twice {
		t.Fatal("one visitor has two places")
	}
	if !turns.waitTurn(t.Context()) {
		t.Fatal("the first has no turn")
	}
	leave()
	if leave, ok = turns.takePlace("a"); !ok {
		t.Fatal("the place did not come back")
	}
	begun := time.Now()
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer cancel()
	if turns.waitTurn(ctx) || time.Since(begun) > turnEvery/2 {
		t.Fatalf("a request that is gone had its turn after %v", time.Since(begun))
	}
	leave()
	for n := range maxWaiting {
		if _, ok := turns.takePlace(strconv.Itoa(n)); !ok {
			t.Fatalf("no place for number %d", n+1)
		}
	}
	if _, ok := turns.takePlace("one more"); ok {
		t.Fatal("more wait than may")
	}
}

// Somebody who has the password and begins again and again pushes out only himself.
func TestSignInsOfOthersStay(t *testing.T) {
	var p signIns
	now := time.Now()
	begin := func(from string, after time.Duration) string {
		t.Helper()
		token, err := p.begin(auth.Owner{Username: "admin"}, from, from, "1", now.Add(after))
		if err != nil {
			t.Fatal(err)
		}
		return token
	}
	owner := begin("the owner", 0)
	first := begin("a thief", time.Second)
	last := ""
	for i := range 200 {
		last = begin("a thief", 2*time.Second+time.Duration(i)*time.Millisecond)
	}
	if _, ok := p.find(owner, now); !ok {
		t.Error("the sign-in of the owner is gone")
	}
	if _, ok := p.find(first, now); ok || len(p.pending) != 1+maxPendingHere {
		t.Errorf("%d open, the first of the thief is there: %v", len(p.pending), ok)
	}
	if _, ok := p.find(last, now); !ok {
		t.Error("the newest is gone")
	}
}
