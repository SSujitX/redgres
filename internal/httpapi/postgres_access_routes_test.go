package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/SSujitX/redgres/internal/pgaccess"
	"github.com/SSujitX/redgres/internal/redisadmin"
)

const postgresAccessPath = "/api/v1/postgres/access"

// accessServer is a server on which the installer let the root job write its
// first result.
func accessServer(t *testing.T) *Server {
	t.Helper()
	srv := testServerWithPostgres(t, connectionInventory([]string{"project_a_role"}, nil))
	srv.cfg.PostgresHost, srv.cfg.PostgresPort, srv.cfg.PostgresPooledPort = "127.0.0.1", "5432", "6432"
	dir := t.TempDir()
	srv.accessRequestFile, srv.accessResultFile = filepath.Join(dir, "request"), filepath.Join(dir, "result")
	srv.accessTimes = accessTimes{answer: 5 * time.Second, poll: 5 * time.Millisecond}
	seedOwner(t, srv)
	jobSays(t, srv, pgaccess.Result{})
	return srv
}

// jobSays replaces the result as the job does. Windows refuses that for a moment
// while the console reads the old one.
func jobSays(t *testing.T, srv *Server, result pgaccess.Result) {
	t.Helper()
	result.At = time.Now()
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(time.Millisecond) {
		err := pgaccess.WriteResult(srv.accessResultFile, result)
		if err == nil {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal(err)
		}
	}
}

// auditAccess runs the loop that records how requests ended, as "redgres serve"
// does. Stopping it is what a restart does.
func auditAccess(t *testing.T, srv *Server) (stop func()) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	ended := make(chan struct{})
	go func() {
		defer close(ended)
		srv.KeepAccessAudited(ctx)
	}()
	stop = func() { cancel(); <-ended }
	t.Cleanup(stop)
	return stop
}

func readAccess(t *testing.T, h http.Handler, cookie string) postgresAccess {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, authed(http.MethodGet, postgresAccessPath, cookie, "", ""))
	return accessIn(t, rec, http.StatusOK)
}

func accessIn(t *testing.T, rec *httptest.ResponseRecorder, status int) postgresAccess {
	t.Helper()
	var body postgresAccessBody
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || rec.Code != status {
		t.Fatalf("%d %s", rec.Code, rec.Body.String())
	}
	return body.Access
}

func putAccess(h http.Handler, cookie, csrf, body string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, authed(http.MethodPut, postgresAccessPath, cookie, csrf, body))
	return rec
}

func accessAuditRows(t *testing.T, srv *Server) []string {
	t.Helper()
	rows, err := srv.db.Query(`SELECT COALESCE(target, '') || ' ' || outcome || ' ' || metadata FROM audit_events WHERE action = ? AND `+ownWords+` ORDER BY id`, accessAction)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var row string
		if err := rows.Scan(&row); err != nil {
			t.Fatal(err)
		}
		out = append(out, row)
	}
	return out
}

func waitForAudit(t *testing.T, srv *Server, want ...string) {
	t.Helper()
	var got []string
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		if got = accessAuditRows(t, srv); slices.Equal(got, want) {
			return
		}
	}
	t.Fatalf("audit = %q, want %q", got, want)
}

func TestPostgresAccessOpensAndCloses(t *testing.T) {
	srv := accessServer(t)
	auditAccess(t, srv)
	h := srv.Handler()
	cookie, csrf := login(t, h)

	start := readAccess(t, h, cookie)
	if !start.Available || start.Open || start.Applying || start.Failed != "" || start.Address != "" || start.SuggestedAddress != "" ||
		start.Asked != "" || start.Sources == nil || start.DirectPort != "5432" || start.PooledPort != "6432" || start.Certificate != certificateSelfSigned {
		t.Fatalf("start: %+v", start)
	}

	const open = `{"open":true,"address":"203.0.113.7","sources":["198.51.100.4","10.9.9.9/8"],"owner_password":"`
	if rec := putAccess(h, cookie, csrf, open+`wrong"}`); rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), CodeReauthRequired) {
		t.Fatalf("wrong password: %d %s", rec.Code, rec.Body.String())
	}
	if _, err := os.Stat(srv.accessRequestFile); !os.IsNotExist(err) {
		t.Fatalf("a request was written without the owner password: %v", err)
	}
	if got := accessIn(t, putAccess(h, cookie, csrf, open+ownerPassword+`"}`), http.StatusAccepted); !got.Applying || got.Open || got.Asked != askedOpen {
		t.Fatalf("asked to open: %+v", got)
	}
	asked, err := pgaccess.ReadRequest(srv.accessRequestFile)
	if err != nil || !asked.Open || asked.Host != "203.0.113.7" || !slices.Equal(asked.Sources, []string{"10.0.0.0/8", "198.51.100.4/32"}) {
		t.Fatalf("request = %+v, %v", asked, err)
	}
	if got := readAccess(t, h, cookie); !got.Applying || got.Open || got.Asked != askedOpen {
		t.Fatalf("while the job runs: %+v", got)
	}
	if rec := putAccess(h, cookie, csrf, `{"open":false}`); rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), CodeOperationInProgress) {
		t.Fatalf("a second change: %d %s", rec.Code, rec.Body.String())
	}

	jobSays(t, srv, pgaccess.Result{ID: asked.ID, Open: true, Host: asked.Host, Sources: asked.Sources, Firewall: pgaccess.FirewallOff})
	if got := readAccess(t, h, cookie); got.Applying || !got.Open || got.Address != "203.0.113.7" || !slices.Equal(got.Sources, asked.Sources) || got.Asked != askedOpen || got.Firewall != "off" {
		t.Fatalf("open: %+v", got)
	}
	const meta = `{"address":"203.0.113.7","sources":"10.0.0.0/8 198.51.100.4/32"}`
	const opened = "open to 10.0.0.0/8 and 1 more "
	waitForAudit(t, srv, opened+"failure "+meta, opened+"started "+meta, opened+"success "+meta)

	if got := accessIn(t, putAccess(h, cookie, csrf, `{"open":false}`), http.StatusAccepted); !got.Applying || !got.Open || got.Asked != askedClose {
		t.Fatalf("asked to close: %+v", got)
	}
	if got := readAccess(t, h, cookie); !got.Applying || got.Asked != askedClose {
		t.Fatalf("while the job closes: %+v", got)
	}
	asked, _ = pgaccess.ReadRequest(srv.accessRequestFile)
	jobSays(t, srv, pgaccess.Result{ID: asked.ID, Open: true, Host: "203.0.113.7", Sources: []string{"10.0.0.0/8"}, Failed: pgaccess.ReasonPostgres, Closing: true})
	if got := readAccess(t, h, cookie); got.Applying || !got.Open || got.Failed != pgaccess.ReasonPostgres || got.Asked != askedClose {
		t.Fatalf("closing failed: %+v", got)
	}
	waitForAudit(t, srv, opened+"failure "+meta, opened+"started "+meta, opened+"success "+meta, "closed started {}", "closed failure {}")
}

func TestPostgresAccessRefusals(t *testing.T) {
	srv := accessServer(t)
	h := srv.Handler()
	cookie, csrf := login(t, h)
	for body, field := range map[string]string{
		`{}`: "open",
		`{"open":true,"address":"127.0.0.1","sources":["198.51.100.4"]}`:                           "address",
		`{"open":true,"address":"203.0.113.7","sources":[]}`:                                       "sources",
		`{"open":true,"address":"203.0.113.7","sources":["198.51.100.4\nhost all all all trust"]}`: "sources",
	} {
		rec := putAccess(h, cookie, csrf, body)
		var answer struct {
			Error struct {
				Code   string            `json:"code"`
				Fields map[string]string `json:"fields"`
			} `json:"error"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &answer); err != nil || rec.Code != http.StatusBadRequest || answer.Error.Fields[field] == "" {
			t.Errorf("%s: %d %s", body, rec.Code, rec.Body.String())
		}
	}
	if rec := putAccess(h, cookie, "", `{"open":false}`); rec.Code != http.StatusForbidden {
		t.Errorf("without a CSRF token: %d", rec.Code)
	}

	jobSays(t, srv, pgaccess.Result{Failed: pgaccess.ReasonNotManaged})
	if got := readAccess(t, h, cookie); got.Available {
		t.Errorf("a PostgreSQL that Redgres did not install: %+v", got)
	}
	if rec := putAccess(h, cookie, csrf, `{"open":false}`); rec.Code != http.StatusConflict {
		t.Errorf("it was changed: %d %s", rec.Code, rec.Body.String())
	}
	if err := os.Remove(srv.accessResultFile); err != nil {
		t.Fatal(err)
	}
	if got := readAccess(t, h, cookie); got.Available {
		t.Errorf("without the root job: %+v", got)
	}
	if err := os.WriteFile(srv.accessResultFile, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, authed(http.MethodGet, postgresAccessPath, cookie, "", ""))
	if rec.Code != http.StatusServiceUnavailable {
		t.Errorf("a broken result reads as closed: %d %s", rec.Code, rec.Body.String())
	}
}

func TestPostgresAccessSaysWhenTheJobDoesNotAnswer(t *testing.T) {
	srv := accessServer(t)
	srv.accessTimes.answer = 20 * time.Millisecond
	auditAccess(t, srv)
	h := srv.Handler()
	cookie, csrf := login(t, h)
	accessIn(t, putAccess(h, cookie, csrf, `{"open":false}`), http.StatusAccepted)
	waitForAudit(t, srv, "closed started {}", "closed no_answer {}")
	if got := readAccess(t, h, cookie); got.Applying || got.Failed != accessNoAnswer || got.Asked != askedClose {
		t.Fatalf("%+v", got)
	}
	// The next attempt must not be locked out by the one before.
	accessIn(t, putAccess(h, cookie, csrf, `{"open":false}`), http.StatusAccepted)
	waitForAudit(t, srv, "closed started {}", "closed no_answer {}", "closed started {}", "closed no_answer {}")
}

const everyoneBody = `{"open":true,"address":"203.0.113.7","sources":["0.0.0.0/0"],"owner_password":"` + ownerPassword + `"}`

func TestTheAuditLogTellsHowAccessReallyEnded(t *testing.T) {
	srv := accessServer(t)
	srv.accessTimes.answer = 20 * time.Millisecond
	h := srv.Handler()
	cookie, csrf := login(t, h)
	ask := func(body string) pgaccess.Request {
		t.Helper()
		accessIn(t, putAccess(h, cookie, csrf, body), http.StatusAccepted)
		asked, err := pgaccess.ReadRequest(srv.accessRequestFile)
		if err != nil {
			t.Fatal(err)
		}
		return asked
	}
	answer := func(asked pgaccess.Request) {
		t.Helper()
		jobSays(t, srv, pgaccess.Result{ID: asked.ID, Open: asked.Open, Host: asked.Host, Sources: asked.Sources})
	}
	const meta = ` {"address":"203.0.113.7","sources":"0.0.0.0/0"}`
	const opened = "open to every address "
	var want []string
	expect := func(more ...string) {
		t.Helper()
		want = append(want, more...)
		waitForAudit(t, srv, want...)
	}

	stop := auditAccess(t, srv)
	late := ask(everyoneBody)
	expect(opened+"started"+meta, opened+"no_answer"+meta)
	answer(late)
	expect(opened + "success" + meta)

	// Redgres is not there while the job answers.
	stop()
	asked := ask(`{"open":false}`)
	answer(asked)
	expect("closed started {}")
	stop = auditAccess(t, srv)
	expect("closed success {}")
	stop()
	stop = auditAccess(t, srv)
	expect()
	stop()

	// The next request comes before anything looked at the answer to this one.
	answer(ask(everyoneBody))
	expect(opened + "started" + meta)
	ask(`{"open":false}`)
	expect(opened+"success"+meta, "closed started {}")

	// Root closes on the server itself, which takes the request away.
	if err := os.Remove(srv.accessRequestFile); err != nil {
		t.Fatal(err)
	}
	jobSays(t, srv, pgaccess.Result{ID: strings.Repeat("c", 32)})
	auditAccess(t, srv)
	expect("closed no_answer {}")
	time.Sleep(20 * srv.accessTimes.poll)
	expect()
}

// Nobody asked for this closing, so it is an event of its own, with the ID of the
// request that it ends.
func TestTheAuditLogTellsThatRedgresClosedAccess(t *testing.T) {
	const opened, meta = "open to every address ", ` {"address":"203.0.113.7","sources":"0.0.0.0/0"}`
	const itself, reason = "closed by Redgres itself ", ` {"reason":"too_many_roles"}`
	for name, tc := range map[string]struct {
		seen bool // Redgres was there when the job answered the request
		want []string
	}{
		"seen":     {true, []string{opened + "started" + meta, opened + "success" + meta, itself + "failure" + reason, itself + "success" + reason}},
		"not seen": {false, []string{opened + "started" + meta, opened + "no_answer" + meta, itself + "failure" + reason, itself + "success" + reason}},
	} {
		t.Run(name, func(t *testing.T) {
			srv := accessServer(t)
			h := srv.Handler()
			cookie, csrf := login(t, h)
			accessIn(t, putAccess(h, cookie, csrf, everyoneBody), http.StatusAccepted)
			asked, err := pgaccess.ReadRequest(srv.accessRequestFile)
			if err != nil {
				t.Fatal(err)
			}
			if tc.seen {
				jobSays(t, srv, pgaccess.Result{ID: asked.ID, Open: true, Host: asked.Host, Sources: asked.Sources})
				stop := auditAccess(t, srv)
				waitForAudit(t, srv, tc.want[:2]...)
				stop()
			}
			// Closing fails, and a later run finishes it.
			result := pgaccess.Result{ID: asked.ID, Open: true, Closing: true, Because: pgaccess.ReasonTooManyRoles, Failed: pgaccess.ReasonPgBouncer}
			jobSays(t, srv, result)
			stop := auditAccess(t, srv)
			waitForAudit(t, srv, tc.want[:3]...)
			result.Open, result.Failed = false, ""
			jobSays(t, srv, result)
			waitForAudit(t, srv, tc.want...)
			stop()
			stop = auditAccess(t, srv)
			time.Sleep(20 * srv.accessTimes.poll)
			waitForAudit(t, srv, tc.want...)
			stop()

			// Weeks later the audit log has forgotten it, and Redgres starts again.
			if _, err := srv.db.Exec(`DELETE FROM audit_events WHERE action = ?`, accessAction); err != nil {
				t.Fatal(err)
			}
			result.At = time.Now().Add(-40 * 24 * time.Hour)
			if err := pgaccess.WriteResult(srv.accessResultFile, result); err != nil {
				t.Fatal(err)
			}
			auditAccess(t, srv)
			time.Sleep(20 * srv.accessTimes.poll)
			waitForAudit(t, srv)
		})
	}
}

func TestPostgresAccessSaysWhyItIsClosedAndHowOldTheRulesAre(t *testing.T) {
	srv := accessServer(t)
	h := srv.Handler()
	cookie, _ := login(t, h)
	jobSays(t, srv, pgaccess.Result{ID: strings.Repeat("a", 32), Closing: true, Because: pgaccess.ReasonTooManyRoles})
	if got := readAccess(t, h, cookie); got.Open || !got.Available || got.ClosedBecause != "too_many_roles" || got.Failed != "" || got.NotRenewedSince != "" {
		t.Errorf("%+v", got)
	}
	old := time.Now().Add(-3 * time.Hour).UTC().Truncate(time.Second)
	for renewed, want := range map[time.Time]string{
		time.Now().Add(-2 * time.Hour): "", // one run missed
		old:                            old.Format(time.RFC3339),
		{}:                             "", // written by a version before this one
	} {
		jobSays(t, srv, pgaccess.Result{ID: strings.Repeat("a", 32), Open: true, Host: "203.0.113.7", Sources: []string{"0.0.0.0/0"}, Renewed: renewed})
		if got := readAccess(t, h, cookie); got.NotRenewedSince != want || got.ClosedBecause != "" {
			t.Errorf("renewed %s: %+v", renewed, got)
		}
	}
}

// The loop can miss the whole waiting time, when the server stood still.
func TestAMissedWaitingTimeStillEndsInTheAuditLog(t *testing.T) {
	srv := accessServer(t)
	srv.accessTimes = accessTimes{answer: time.Millisecond, poll: 100 * time.Millisecond}
	auditAccess(t, srv)
	h := srv.Handler()
	cookie, csrf := login(t, h)
	accessIn(t, putAccess(h, cookie, csrf, `{"open":false}`), http.StatusAccepted)
	waitForAudit(t, srv, "closed started {}", "closed no_answer {}")
}

func TestClosingIsAlwaysPossible(t *testing.T) {
	srv := accessServer(t)
	h := srv.Handler()
	cookie, csrf := login(t, h)
	for name, spoil := range map[string]func() error{
		"an empty request":   func() error { return os.WriteFile(srv.accessRequestFile, nil, 0o600) },
		"a broken request":   func() error { return os.WriteFile(srv.accessRequestFile, []byte(`{"id":`), 0o600) },
		"a request too long": func() error { return os.WriteFile(srv.accessRequestFile, make([]byte, 1<<20), 0o600) },
		"a request from the future": func() error {
			body, err := json.Marshal(pgaccess.Request{ID: strings.Repeat("b", 32), At: time.Now().Add(24 * time.Hour)})
			return errors.Join(err, os.WriteFile(srv.accessRequestFile, body, 0o600))
		},
	} {
		jobSays(t, srv, pgaccess.Result{ID: strings.Repeat("a", 32), Open: true, Host: "203.0.113.7", Sources: []string{"0.0.0.0/0"}})
		if err := spoil(); err != nil {
			t.Fatal(err)
		}
		if got := readAccess(t, h, cookie); !got.Open || got.Applying {
			t.Errorf("%s: %+v", name, got)
		}
		if rec := putAccess(h, cookie, csrf, `{"open":false}`); rec.Code != http.StatusAccepted {
			t.Errorf("%s: closing: %d %s", name, rec.Code, rec.Body)
		}
		if asked, err := pgaccess.ReadRequest(srv.accessRequestFile); err != nil || asked.ID == "" || asked.Open {
			t.Errorf("%s: the job gets %+v, %v", name, asked, err)
		}
	}
}

func TestAccessTargetNamesWhatMattersFirst(t *testing.T) {
	var six []string
	for i := range 6 {
		six = append(six, fmt.Sprintf("2001:db8:1111:2222:3333:4444:5555:%d666", i+1))
	}
	for want, sources := range map[string][]string{
		"open to 203.0.113.7":           {"203.0.113.7"},
		"open to 2001:db8::1":           {"2001:db8::1"},
		"open to 10.0.0.0/8 and 2 more": {"203.0.113.7", "10.0.0.0/8", "198.51.100.4"},
		"open to every address":         append(six, "::/0"),
		"open to every address ":        {"203.0.113.7", "0.0.0.0/1", "128.0.0.0/1"},
	} {
		asked, err := pgaccess.Request{ID: strings.Repeat("a", 32), Open: true, Host: "203.0.113.7", Sources: sources}.Normalize()
		if err != nil {
			t.Fatal(err)
		}
		if got := accessTarget(asked); got != strings.TrimSpace(want) {
			t.Errorf("%v: %q, want %q", sources, got, want)
		}
		listed := auditSources(asked.Sources)
		if !strings.HasPrefix(listed, asked.Sources[0]) || strings.Contains(listed, "more") {
			t.Errorf("%v: %q", sources, listed)
		}
	}
	// The longest list there can be still fits, and says how much it leaves out.
	var many []string
	for i := range pgaccess.MaxSources {
		many = append(many, fmt.Sprintf("2001:db8:1111:2222:3333:4444:5555:%x/128", 0x6000+i))
	}
	if got := auditSources(many); len(got) > 1024 || !strings.HasSuffix(got, " more") {
		t.Errorf("%d %q", len(got), got)
	}
}

func TestConnectionURLsNameWhatAnswers(t *testing.T) {
	srv := accessServer(t)
	h := srv.Handler()
	cookie, _ := login(t, h)
	connection := func() string {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, authed(http.MethodGet, postgresConnectionPath, cookie, "", ""))
		body := decodeConnectionBody(t, rec)
		direct, _ := body["masked_direct_url"].(string)
		pooled, _ := body["masked_pooled_url"].(string)
		place := func(url string) string {
			_, rest, _ := strings.Cut(url, "********@")
			host, _, _ := strings.Cut(rest, "/")
			return host
		}
		return place(direct) + " " + place(pooled) + " " + body["reach"].(string)
	}
	expect := func(when, want string) {
		t.Helper()
		if got := connection(); got != want {
			t.Errorf("%s: %q, want %q", when, got, want)
		}
	}
	expect("closed", "127.0.0.1:5432 127.0.0.1:6432 server")

	jobSays(t, srv, pgaccess.Result{Open: true, Host: "203.0.113.7", Sources: []string{"0.0.0.0/0"}})
	expect("open", "203.0.113.7:5432 203.0.113.7:6432 network")

	dep := deployment{ZoneName: "example.com", ConsoleHostname: "console.example.com", DBHostname: "db.example.com", RSHostname: "rs.example.com", OriginIP: "203.0.113.7"}
	if err := (domainStore{srv.db}).Save(context.Background(), dep); err != nil {
		t.Fatal(err)
	}
	expect("a domain without a certificate", "203.0.113.7:5432 203.0.113.7:6432 network")
	dep.TLSDBStatus = "issued"
	if err := (domainStore{srv.db}).Save(context.Background(), dep); err != nil {
		t.Fatal(err)
	}
	expect("a domain", "db.example.com:5432 db.example.com:6432 network")
	if got := readAccess(t, h, cookie); got.Address != "db.example.com" || got.SuggestedAddress != "db.example.com" || got.Certificate != certificateTrusted {
		t.Errorf("access: %+v", got)
	}
	jobSays(t, srv, pgaccess.Result{})
	expect("a domain, but closed", "127.0.0.1:5432 127.0.0.1:6432 server")

	srv.cfg.PostgresPublicHost = "pg.example.net"
	expect("set on the server", "pg.example.net:5432 pg.example.net:6432 network")
	srv.cfg.PostgresDirectPort = "15432"
	expect("set on the server with a port", "pg.example.net:15432 pg.example.net:6432 network")

	srv.cfg.PostgresPublicHost, srv.cfg.PostgresHost, srv.cfg.PostgresPooledPort = "", "10.0.0.5", ""
	expect("PostgreSQL on another machine", "10.0.0.5:5432  network")
}

func TestSuggestedAddressIsOneThatOthersCanUse(t *testing.T) {
	srv := accessServer(t)
	for base, want := range map[string]string{
		"http://203.0.113.7:8989":     "203.0.113.7",
		"http://[2001:db8::7]:8989":   "2001:db8::7",
		"http://127.0.0.1:8790":       "",
		"https://console.example.com": "",
	} {
		srv.cfg.BaseURL = base
		if got := srv.suggestedAddress(context.Background()); got != want {
			t.Errorf("%s: %q, want %q", base, got, want)
		}
	}
	if err := (domainStore{srv.db}).Save(context.Background(), deployment{ZoneName: "example.com", DBHostname: "db.example.com", OriginIP: "198.51.100.9"}); err != nil {
		t.Fatal(err)
	}
	if got := srv.suggestedAddress(context.Background()); got != "198.51.100.9" {
		t.Errorf("behind a domain without a certificate: %q", got)
	}
}

func TestRedisURLNamesWhereRedisAnswers(t *testing.T) {
	srv := testServerWithRedis(t, redisadmin.NewService(&redisadmin.MemoryClient{}))
	srv.cfg.RedisAdminURLFile = filepath.Join(t.TempDir(), "redis.url")
	for file, want := range map[string]redisCreateURLs{
		"redis://default:canary-secret@127.0.0.1:6380/0": {Primary: "redis://project_a:pw@127.0.0.1:6380/0", Reach: reachServer},
		"rediss://default:canary-secret@10.0.0.5":        {Primary: "rediss://project_a:pw@10.0.0.5:6379/0", Reach: reachNetwork},
	} {
		if err := os.WriteFile(srv.cfg.RedisAdminURLFile, []byte(file), 0o600); err != nil {
			t.Fatal(err)
		}
		if got := srv.redisURLs("project_a", "pw"); got == nil || *got != want {
			t.Errorf("%s: %+v", want.Primary, got)
		}
	}
	srv.cfg.RedisPublicHost, srv.cfg.RedisPublicPort = "rs.example.com", "6380"
	if got := srv.redisURLs("project_a", "pw"); got == nil || got.Primary != "rediss://project_a:pw@rs.example.com:6380/0" || got.Reach != reachNetwork {
		t.Errorf("set on the server: %+v", got)
	}
}
