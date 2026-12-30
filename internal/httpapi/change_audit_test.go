package httpapi

import (
	"context"
	"encoding/base32"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/SSujitX/redgres/internal/apikeys"
	"github.com/SSujitX/redgres/internal/audit"
	"github.com/SSujitX/redgres/internal/backupwork"
	"github.com/SSujitX/redgres/internal/changes"
	"github.com/SSujitX/redgres/internal/redisadmin"
)

// typed is a password that somebody put into the wrong field.
const typed = "Typed-canary-password"

const onlyPassword = `{"owner_password":"` + ownerPassword + `"}`

// changingCall is a server on which a call of a route succeeds, and another one is refused
// for what it says.
type changingCall struct {
	srv     *Server
	send    func(method, path, body string) (status int, answer string)
	path    string // with real names in it, when the route has names
	good    string
	bad     string
	badPath string   // when it is refused for its path
	ready   func()   // makes the server ready for the good one, when it is not at the start
	done    string   // action of the success, when it is another one
	secrets []string // values that are sent, besides the owner password and the typed one
}

// asOwner sends as the signed-in owner, from this server.
func asOwner(h http.Handler, cookie, csrf string) func(method, path, body string) (int, string) {
	return func(method, path, body string) (int, string) {
		req := authed(method, path, cookie, csrf, body)
		req.Host, req.RemoteAddr = "127.0.0.1:8790", "127.0.0.1:40000"
		rec := serve(h, req)
		return rec.Code, rec.Body.String()
	}
}

func (f *keyFixture) changing(path, good, bad string) changingCall {
	f.Helper()
	cookie, csrf := login(f.T, f.h)
	return changingCall{srv: f.srv, send: asOwner(f.h, cookie, csrf), path: path, good: good, bad: bad}
}

// projectAFixture has a project database with a saved password and a backup.
func projectAFixture(t *testing.T) *keyFixture {
	f := newKeyFixture(t)
	f.pg.Rows[0].OwnerCanLogin = true
	f.pg.Tables = truncateCatalog().Tables
	f.pg.SystemIdentifierValue = dropGateSystemID
	f.srv.cfg.FeaturePostgresDrop = true
	f.srv.cfg.BackupCatalogDir = writeDropCurrentJSON(t, allowDropManifest(dropGateSystemID, "project_a"))
	return f
}

func onProjectA(path, good, bad string) func(t *testing.T) changingCall {
	return func(t *testing.T) changingCall {
		return projectAFixture(t).changing(postgresCreatePath+path, good, bad)
	}
}

func onWorker(path, good, bad string) func(t *testing.T) changingCall {
	return func(t *testing.T) changingCall {
		return newKeyFixture(t).changing("/api/v1/redis/users"+path, good, bad)
	}
}

func onKeys(path, good, bad string) func(t *testing.T) changingCall {
	return func(t *testing.T) changingCall {
		c := newKeyFixture(t).changing("/api/v1/redis/keys"+path, good, bad)
		c.secrets = []string{keyCanaryName, keyID(keyCanaryName), keyCanaryValue}
		return c
	}
}

func onActivity(what string) func(t *testing.T) changingCall {
	return func(t *testing.T) changingCall {
		f, _ := activityFixture(t, nil)
		c := f.changing("", `{"id":"`+websiteID+`"}`, `{"id":"`+typed+`"}`)
		c.secrets = []string{activitySecret}
		return c
	}
}

func signInTo(path string, prepare func(f *signInFixture) (good, bad string)) func(t *testing.T) changingCall {
	return func(t *testing.T) changingCall {
		f := newSignInFixture(t)
		good, bad := prepare(f)
		return changingCall{srv: f.srv, path: path, good: good, bad: bad, send: func(method, path, body string) (int, string) {
			got := f.send(method, path, body, "")
			return got.code, got.raw
		}}
	}
}

func (f *signInFixture) signedIn() {
	f.Helper()
	f.want(f.password(ownerPassword, ""), 200, "")
}

func onCare(action string, extension bool, good, bad string) func(t *testing.T) changingCall {
	return func(t *testing.T) changingCall {
		var f *careFixture
		if extension {
			f, _ = newExtensionFixture(t)
		} else {
			f = newCareFixture(t)
		}
		return changingCall{srv: f.srv, send: asOwner(f.h, f.cookie, f.csrf), good: good, bad: with(bad)}
	}
}

// onBackups is a call on a server with two backups and one database that a restore kept.
func onBackups(path, good, bad string, prepare func(f *backupsFixture)) func(t *testing.T) changingCall {
	return func(t *testing.T) changingCall {
		f := newBackupsFixture(t)
		f.add(testSet{id: setA, at: daysAgo(2), databases: map[string]string{"storefront": "rows"}})
		f.add(testSet{id: setB, at: daysAgo(1), databases: map[string]string{"storefront": "rows"}})
		f.say(f.srv.backups.host.kept, backupwork.KeptList{Kept: []backupwork.Kept{{ID: keptA, What: backupwork.WhatDatabase, State: backupwork.Before,
			Name: "storefront_before_20261225", Of: "storefront", StateAt: daysAgo(1), MadeAt: daysAgo(1)}}})
		if prepare != nil {
			prepare(f)
		}
		return changingCall{srv: f.srv, send: asOwner(f.h, f.cookie, f.csrf), path: backupsPath + path, good: good, bad: bad, secrets: []string{filePassword, storageSecret}}
	}
}

func onAlerts(path, good, bad string) func(t *testing.T) changingCall {
	return func(t *testing.T) changingCall {
		a := newAlertsTest(t)
		way := a.call("POST", "/ways", with(hookFields), 201)["added"].(string)
		a.call("PUT", "/life", with(`"address":"https://hc-ping.com/canary-canary-0000"`), 200)
		return changingCall{srv: a.srv, send: asOwner(a.h, a.cookie, a.csrf), path: "/api/v1/alerts" + strings.Replace(path, "{id}", way, 1),
			good: good, bad: bad, secrets: []string{canaryHook, canaryBot, "canary"}}
	}
}

// onDomain is a call that is refused as long as there is no domain, unless it is refused
// for what it says. set makes the domain.
func onDomain(good, bad string, set func(t *testing.T, c changingCall)) func(t *testing.T) changingCall {
	return func(t *testing.T) changingCall {
		srv, h, cookie, csrf, _ := newCFServer(t)
		useTLSHelper(t, srv)
		srv.cfg.CloudflareOAuthClientFile = filepath.Join(t.TempDir(), "client.json")
		c := changingCall{srv: srv, send: asOwner(h, cookie, csrf), good: good, bad: bad, secrets: []string{"canary", "test-token", "csecret"}}
		if set != nil {
			c.ready = func() { set(t, c) }
		}
		return c
	}
}

func applied(t *testing.T, c changingCall) {
	c.must(t, "POST", "/api/v1/domain/apply", domainApplyBody)
	if err := os.Remove(c.srv.cfg.TLSIssueRequestFile); err != nil {
		t.Fatal(err)
	}
}

// byHand makes a domain whose records the owner makes. Its hosts are addresses, so that
// nobody is asked for them.
func byHand(t *testing.T, c changingCall) {
	err := domainStore{c.srv.db}.Save(context.Background(), deployment{ZoneName: "example.com", Hostname: "console.example.com", ConsoleHostname: "console.example.com",
		DBHostname: "203.0.113.10", RSHostname: "203.0.113.10", OriginIP: "203.0.113.10", TLSStatus: "not_issued", DNSProvider: "manual"})
	if err != nil {
		t.Fatal(err)
	}
}

func (c changingCall) must(t *testing.T, method, path, body string) {
	t.Helper()
	if status, answer := c.send(method, path, body); status >= 300 {
		t.Fatalf("%s %s = %d %s", method, path, status, answer)
	}
}

func onPlainServer(path, good, bad string, prepare func(t *testing.T, srv *Server)) func(t *testing.T) changingCall {
	return func(t *testing.T) changingCall {
		srv, _ := testServer(t, nil)
		seedOwner(t, srv)
		if prepare != nil {
			prepare(t, srv)
		}
		h := srv.Handler()
		cookie, csrf := login(t, h)
		return changingCall{srv: srv, send: asOwner(h, cookie, csrf), path: path, good: good, bad: bad}
	}
}

func onTerminal(good, bad string, prepare func(f *terminalFixture)) func(t *testing.T) changingCall {
	return func(t *testing.T) changingCall {
		f := newTerminalFixture(t)
		if prepare != nil {
			prepare(f)
		}
		return changingCall{srv: f.srv, good: good, bad: bad, secrets: []string{terminalPassword}, send: func(method, path, body string) (int, string) {
			reply := f.do(method, path, body, nil)
			return reply.code, reply.raw
		}}
	}
}

func onAccess(t *testing.T) changingCall {
	srv := accessServer(t)
	auditAccess(t, srv)
	h := srv.Handler()
	cookie, csrf := login(t, h)
	return changingCall{srv: srv, send: asOwner(h, cookie, csrf), good: with(`"open":true,"address":"203.0.113.10","sources":["198.51.100.7"]`), bad: with(`"open":true,"address":"` + typed + `","sources":[]`)}
}

func withPath(c func(t *testing.T) changingCall, badPath string) func(t *testing.T) changingCall {
	return func(t *testing.T) changingCall {
		call := c(t)
		call.badPath = badPath
		return call
	}
}

const (
	inProject = "/project_a"
	inItems   = "/project_a/tables/public/items"
	atWorker  = "/worker"
)

// changingCalls has every route that is no GET and writes an audit event. Whoever adds one
// writes here how it succeeds and how it is refused.
var changingCalls = map[string]func(t *testing.T) changingCall{
	"POST /api/v1/postgres/databases":                                     onProjectA("", `{"database":"shop_new","owner":"shop_new_role"}`, `{"database":"`+typed+`","owner":"`+typed+`"}`),
	"DELETE /api/v1/postgres/databases/{db}":                              onProjectA(inProject, dropJSON("project_a", ownerPassword), dropJSON(typed, ownerPassword)),
	"POST /api/v1/postgres/databases/{db}/duplicate":                      onProjectA(inProject+"/duplicate", `{"database":"shop_copy","owner":"shop_copy_role"}`, `{"database":"`+typed+`","owner":"shop_copy_role"}`),
	"POST /api/v1/postgres/databases/{db}/truncate":                       onProjectA(inProject+"/truncate", truncateJSON("project_a", ownerPassword), truncateJSON(typed, ownerPassword)),
	"POST /api/v1/postgres/databases/{db}/connection/reveal":              withPath(onProjectA(inProject+"/connection/reveal", "", ""), postgresCreatePath+"/"+typed+"/connection/reveal"),
	"POST /api/v1/postgres/databases/{db}/credentials/rotate":             onProjectA(inProject+"/credentials/rotate", `{"confirmation":"project_a"}`, `{"confirmation":"`+typed+`"}`),
	"PUT /api/v1/postgres/databases/{db}/connection-limit":                onProjectA(inProject+"/connection-limit", `{"connection_limit":40}`, `{"connection_limit":"`+typed+`"}`),
	"POST /api/v1/postgres/databases/{db}/tables/{schema}/{table}/rows":   onProjectA(inItems+"/rows", `{"values":{"name":"`+typed+`"}}`, `{"values":{"`+typed+`":"x"}}`),
	"PATCH /api/v1/postgres/databases/{db}/tables/{schema}/{table}/rows":  onFirstRow,
	"DELETE /api/v1/postgres/databases/{db}/tables/{schema}/{table}/rows": onProjectA(inItems+"/rows", rowsDeleteJSON("items", ownerPassword, `["1"]`), rowsDeleteJSON(typed, ownerPassword, `["1"]`)),
	"POST /api/v1/postgres/databases/{db}/tables/{schema}/{table}/truncate": onProjectA(inItems+"/truncate", `{"table_confirmation":"items","owner_password":"`+ownerPassword+`"}`,
		`{"table_confirmation":"`+typed+`","owner_password":"`+ownerPassword+`"}`),
	"POST /api/v1/postgres/activity/cancel": onActivity("cancel"),
	"POST /api/v1/postgres/activity/end":    onActivity("end"),
	"PUT /api/v1/postgres/access":           onAccess,

	"POST /api/v1/redis/users":                               onWorker("", redisCreateBody, `{"username":"`+typed+`!","key_pattern":"`+typed+` *"}`),
	"PATCH /api/v1/redis/users/{username}":                   onWorker(atWorker, `{"key_pattern":"jobs","preset":"read-only"}`, `{"key_pattern":"`+typed+` *","preset":"`+typed+`"}`),
	"DELETE /api/v1/redis/users/{username}":                  onWorker(atWorker, redisDeleteJSON("worker", ownerPassword), redisDeleteJSON(typed, ownerPassword)),
	"POST /api/v1/redis/users/{username}/enable":             withPath(onWorker(atWorker+"/enable", "", ""), "/api/v1/redis/users/"+typed+"!/enable"),
	"POST /api/v1/redis/users/{username}/disable":            withPath(onWorker(atWorker+"/disable", "", ""), "/api/v1/redis/users/"+typed+"!/disable"),
	"POST /api/v1/redis/users/{username}/connection/reveal":  onSavedRedisUser,
	"POST /api/v1/redis/users/{username}/credentials/rotate": onWorker(atWorker+"/credentials/rotate", "", `{"password":"`+typed+`"}`),
	"POST /api/v1/redis/users/{username}/keys/clear": onWorker(atWorker+"/keys/clear", `{"prefix_confirmation":"jobs:","owner_password":"`+ownerPassword+`"}`,
		`{"prefix_confirmation":"`+typed+`","owner_password":"`+ownerPassword+`"}`),
	"DELETE /api/v1/redis/keys":       onKeys("", with(`"ids":["`+keyID(keyCanaryName)+`"]`), with(`"ids":["`+typed+`!"]`)),
	"PATCH /api/v1/redis/keys/value":  onKeys("/value", editBody(keyCanaryName, ownerPassword, `{"op":"set","value":"`+typed+`","expected":"`+keyCanaryValue+`"}`), editBody(keyCanaryName, ownerPassword, "")),
	"PATCH /api/v1/redis/keys/expiry": onKeys("/expiry", with(`"id":"`+keyID(keyCanaryName)+`","ttl_seconds":60`), with(`"id":"`+keyID(keyCanaryName)+`","ttl_seconds":"`+typed+`"`)),

	"POST /api/v1/auth/login": signInTo("", func(f *signInFixture) (string, string) {
		return `{"username":"admin","password":"` + ownerPassword + `"}`, `{"username":"admin","password":"` + typed + `"}`
	}),
	"POST /api/v1/auth/login/code": func(t *testing.T) changingCall {
		c := signInTo("", func(f *signInFixture) (string, string) {
			f.turnOn()
			f.cookies = map[string]string{}
			f.password(ownerPassword, "")
			return `{"code":"` + f.appCode(0) + `"}`, `{"code":"` + f.wrongCode() + `"}`
		})(t)
		c.done = "owner.login"
		return c
	},
	"POST /api/v1/auth/confirm": signInTo("", func(f *signInFixture) (string, string) {
		f.signedIn()
		return onlyPassword, `{"owner_password":"` + typed + `"}`
	}),
	"POST /api/v1/auth/two-step/start": signInTo("", func(f *signInFixture) (string, string) {
		f.signedIn()
		return onlyPassword, `{"owner_password":"` + typed + `"}`
	}),
	"POST /api/v1/auth/two-step/on": signInTo("", func(f *signInFixture) (string, string) {
		f.signedIn()
		start := f.want(f.send("POST", "/api/v1/auth/two-step/start", `{"owner_password":"`+ownerPassword+`"}`, ""), 200, "")
		f.secret, _ = base32.StdEncoding.DecodeString(start.body["key"].(string))
		return `{"code":"` + f.appCode(0) + `"}`, `{"code":"` + f.wrongCode() + `"}`
	}),
	"POST /api/v1/auth/two-step/off": signInTo("", func(f *signInFixture) (string, string) {
		f.turnOn()
		return `{"owner_password":"` + ownerPassword + `","code":"` + f.appCode(0) + `"}`, `{"owner_password":"` + typed + `","code":"` + f.appCode(0) + `"}`
	}),
	"POST /api/v1/auth/two-step/recovery-codes": signInTo("", func(f *signInFixture) (string, string) {
		f.turnOn()
		return `{"owner_password":"` + ownerPassword + `","code":"` + f.appCode(0) + `"}`, `{"owner_password":"` + typed + `","code":"` + f.appCode(0) + `"}`
	}),
	"POST /api/v1/auth/logout": signInTo("", func(f *signInFixture) (string, string) { f.signedIn(); return "", "" }),
	"POST /api/v1/auth/password": signInTo("", func(f *signInFixture) (string, string) {
		f.signedIn()
		return changePasswordJSON(ownerPassword, typed+"-new"), changePasswordJSON(typed, "a-new-owner-secret-17")
	}),
	"POST /api/v1/setup": func(t *testing.T) changingCall {
		f := newSetupFixture(t)
		token := f.link(time.Now())
		body, _ := json.Marshal(setupRequest{token, "olga", setupPassword})
		return changingCall{srv: f.srv, good: string(body), secrets: []string{token, setupPassword}, send: func(_, path, body string) (int, string) {
			rec := f.send(setupHTTP(path, body))
			return rec.Code, rec.Body.String()
		}}
	},

	"POST /api/v1/api-keys": onPlainServer("", with(`"name":"laptop","capabilities":["redis.read"],"expires_in_days":30`), with(`"name":"<`+typed+`>","capabilities":["redis.read"],"expires_in_days":30`), nil),
	"DELETE /api/v1/api-keys/{id}": func(t *testing.T) changingCall {
		f := newKeyFixture(t)
		f.key("laptop", "redis.read")
		keys, err := apikeys.Store{DB: f.srv.db}.List(time.Now())
		if err != nil || len(keys) != 1 {
			t.Fatalf("%d keys, %v", len(keys), err)
		}
		c := f.changing("/api/v1/api-keys/"+keys[0].ID, "", "")
		c.badPath = "/api/v1/api-keys/" + typed
		return c
	},
	"PUT /api/v1/settings/changes/{name}": onPlainServer("/api/v1/settings/changes/"+string(changes.RedisEdit), `{"allowed":true,"owner_password":"`+ownerPassword+`"}`, `{"allowed":"`+typed+`"}`, nil),
	"PUT /api/v1/storage/logs":            onPlainServer("", `{"limit_mb":2048}`, `{"limit_mb":"`+typed+`"}`, nil),
	"PUT /api/v1/storage/audit":           onPlainServer("", `{"keep_days":365}`, `{"keep_days":"`+typed+`"}`, nil),

	"POST /api/v1/terminal/open": onTerminal(`{"password":"`+terminalPassword+`","cols":80,"rows":24}`, `{"password":"`+typed+`","cols":80,"rows":24}`, nil),
	"POST /api/v1/terminal/end": onTerminal("", "", func(f *terminalFixture) {
		if reply := f.do("POST", "/api/v1/terminal/open", `{"password":"`+terminalPassword+`","cols":80,"rows":24}`, nil); reply.code != http.StatusOK {
			f.t.Fatalf("open = %d %s", reply.code, reply.raw)
		}
	}),
	"POST /api/v1/tools/{tool}/launch": withPath(onPlainServer("/api/v1/tools/pgadmin/launch", "", "", func(_ *testing.T, srv *Server) { srv.cfg.PgAdminURL = "https://pgadmin.example.com" }),
		"/api/v1/tools/"+typed+"/launch"),
	"POST /api/v1/tools/pgadmin/credentials/reveal": onPgAdmin,

	"POST /api/v1/server/care/update":            onCare("update", false, with(`"plan":"`+carePlan+`","scope":"security"`), `"plan":"`+typed+`","scope":"security"`),
	"POST /api/v1/server/care/clean":             onCare("clean", false, with(`"plan":"`+carePlan+`","parts":["packages"]`), `"plan":"`+carePlan+`","parts":["`+typed+`"]`),
	"POST /api/v1/server/care/restart":           onCare("restart", false, with(`"service":"redis"`), `"service":"`+typed+`"`),
	"POST /api/v1/server/care/reboot":            onCare("reboot", false, onlyPassword, `"plan":"`+typed+`"`),
	"POST /api/v1/server/care/upgrade":           onCare("upgrade", false, with(`"version":"1.1.0"`), `"version":"`+typed+`"`),
	"POST /api/v1/server/care/extension-install": onCare("extension-install", true, with(`"extension":"vector","plan":"`+vectorPlan+`"`), `"extension":"`+typed+`"`),
	"POST /api/v1/server/care/extension-on":      onCare("extension-on", true, with(`"extension":"hypopg","database":"blog"`), `"extension":"`+typed+`","database":"blog"`),
	"POST /api/v1/server/care/extension-off":     onCare("extension-off", true, with(`"extension":"pg_trgm","database":"shop"`), `"extension":"`+typed+`","database":"shop"`),
	"POST /api/v1/server/care/extension-load":    onCare("extension-load", true, with(`"extension":"pg_stat_statements"`), `"extension":"`+typed+`"`),
	"POST /api/v1/server/care/extension-update":  onCare("extension-update", true, with(`"extension":"hypopg","version":"1.4.2","targets":["shop"]`), `"extension":"`+typed+`","version":"1","targets":["shop"]`),

	"POST /api/v1/backups/run":                onBackups("/run", "{}", `{"remove":["`+typed+`"]}`, nil),
	"POST /api/v1/backups/stop":               onRunningBackup,
	"PUT /api/v1/backups/schedule":            onBackups("/schedule", with(`"enabled":true,`+everyDay+`,"time":"14:00","keep_days":14`), with(`"enabled":true,`+everyDay+`,"time":"`+typed+`","keep_days":14`), nil),
	"PUT /api/v1/backups/copies":              onBackups("/copies", with(s3Choice), with(`"place":{"kind":"`+typed+`"}`), withCopies),
	"POST /api/v1/backups/copies/key":         onCopiesKey,
	"POST /api/v1/backups/copies/test":        onBackups("/copies/test", "{"+s3Choice+"}", `{"place":{"kind":"`+typed+`"}}`, withCopies),
	"POST /api/v1/backups/copies/send":        onCopiesSend,
	"POST /api/v1/backups/copies/off":         onBackups("/copies/off", onlyPassword, `{"owner_password":"`+typed+`"}`, withCopies),
	"POST /api/v1/backups/restore":            onBackups("/restore", with(restoreFields(setA, "database", "storefront", "beside")), with(restoreFields(setA, "database", typed, "sideways")), nil),
	"POST /api/v1/backups/kept/{id}/exchange": withPath(onBackups("/kept/"+keptA+"/exchange", onlyPassword, "", nil), backupsPath+"/kept/"+typed+"/exchange"),
	"POST /api/v1/backups/kept/{id}/delete":   onBackups("/kept/"+keptA+"/delete", with(`"name_confirmation":"storefront_before_20261225"`), with(`"name_confirmation":"`+typed+`"`), nil),
	"POST /api/v1/backups/{id}/delete":        withPath(onBackups("/"+setA+"/delete", with(`"last_of":[]`), "", nil), backupsPath+"/"+typed+"/delete"),
	"POST /api/v1/backups/{id}/download":      onBackups("/"+setA+"/download", with(`"file_password":"`+filePassword+`"`), with(`"file_password":"short"`), nil),
	"POST /api/v1/backups/file":               onBackups("/file", `{"name":"`+fileName+`","size_bytes":100}`, `{"name":"`+typed+`","size_bytes":0}`, nil),
	"DELETE /api/v1/backups/file/{id}":        onSentFile("DELETE"),
	"POST /api/v1/backups/file/{id}/open":     onSentFile("POST"),

	"PUT /api/v1/alerts":                 onAlerts("", with(`"server_name":"Shop","sign_ins":true`), with(`"server_name":"`+typed+`\nx","sign_ins":true`)),
	"POST /api/v1/alerts/ways":           onAlerts("/ways", with(mailFields), with(`"kind":"`+typed+`"`)),
	"PUT /api/v1/alerts/ways/{id}":       onAlerts("/ways/{id}", with(hookFields), with(`"kind":"slack","address":"https://example.com/`+typed+`"`)),
	"DELETE /api/v1/alerts/ways/{id}":    onAlerts("/ways/{id}", onlyPassword, `{"owner_password":"`+typed+`"}`),
	"POST /api/v1/alerts/ways/{id}/test": withPath(onAlerts("/ways/{id}/test", "{}", ""), "/api/v1/alerts/ways/"+typed+"/test"),
	"PUT /api/v1/alerts/life":            onAlerts("/life", with(`"address":"https://hc-ping.com/canary-canary-1111"`), with(`"address":"http://example.com/`+typed+`"`)),
	"POST /api/v1/alerts/life/test":      onLife,

	"DELETE /api/v1/domain":             onDomain("", "", applied),
	"POST /api/v1/domain/token":         onDomain(`{"token":"canary-new-token","owner_password":"`+ownerPassword+`"}`, `{"token":"canary new token","owner_password":"`+typed+`"}`, nil),
	"POST /api/v1/domain/apply":         onDomain(domainApplyBody, `{"zone":"`+typed+`","origin_ip":"`+typed+`"}`, nil),
	"POST /api/v1/domain/access-policy": onDomain(`{"emails":["owner@example.com"]}`, `{"emails":["`+typed+`"]}`, applied),
	"POST /api/v1/domain/confirm-reachable": onDomain(`{}`, `{}`, func(t *testing.T, c changingCall) {
		applied(t, c)
		c.must(t, "POST", "/api/v1/domain/access-policy", `{"emails":["owner@example.com"]}`)
		c.srv.SetBootstrapCloser(&fakeBootstrap{open: true})
	}),
	"POST /api/v1/domain/oauth-client": onDomain(oauthClientBody(ownerPassword), `{"client_id":"","client_secret":"`+typed+`","owner_password":"`+ownerPassword+`"}`, nil),
	"POST /api/v1/domain/oauth/start": func(t *testing.T) changingCall {
		f := startOAuthFlow(t)
		return changingCall{srv: f.srv, send: asOwner(f.handler, f.cookie, f.csrf), good: oauthStartBody(ownerPassword), bad: oauthStartBody(typed), secrets: []string{"canary", "csecret"}}
	},
	"POST /api/v1/domain/tls/issue":             onDomain(`{}`, `{}`, applied),
	"POST /api/v1/domain/manual/verify":         onDomain(`{}`, `{}`, byHand),
	"POST /api/v1/domain/manual/confirm-access": onDomain(`{}`, `{}`, byHand),
}

func onFirstRow(t *testing.T) changingCall {
	c := onProjectA(inItems+"/rows", "", patchJSON(ownerPassword, `[{"ref":"`+typed+`","set":{"name":"x"}}]`))(t)
	_, answer := c.send("GET", postgresCreatePath+inItems+"/rows", "")
	var page rowsBody
	if err := json.Unmarshal([]byte(answer), &page); err != nil || len(page.Refs) == 0 {
		t.Fatalf("%s, %v", answer, err)
	}
	c.good = patchJSON(ownerPassword, `[{"ref":"`+page.Refs[0]+`","set":{"name":"`+typed+`"}}]`)
	return c
}

func onSavedRedisUser(t *testing.T) changingCall {
	f := newRedisConnectionFixture(t)
	created := f.credential(http.MethodPost, "/api/v1/redis/users", redisCreateBody, http.StatusCreated)
	return changingCall{srv: f.srv, send: asOwner(f.h, f.cookie, f.csrf), path: redisRevealPath, badPath: "/api/v1/redis/users/" + typed + "!/connection/reveal", secrets: []string{created["password"].(string)}}
}

func onPgAdmin(t *testing.T) changingCall {
	const login, vault = "canary-password-of-pgadmin", "canary-master-of-pgadmin"
	c := onPlainServer("", "", "", nil)(t)
	c.secrets = []string{login, vault}
	c.ready = func() {
		dir := t.TempDir()
		c.srv.cfg.PgAdminEmail, c.srv.cfg.PgAdminPasswordFile, c.srv.cfg.PgAdminMasterPasswordFile = "admin@redgres.com", filepath.Join(dir, "login"), filepath.Join(dir, "vault")
		for path, text := range map[string]string{c.srv.cfg.PgAdminPasswordFile: login, c.srv.cfg.PgAdminMasterPasswordFile: vault} {
			if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
	return c
}

func onLife(t *testing.T) changingCall {
	c := onAlerts("/life/test", "{}", "{}")(t)
	c.must(t, "PUT", "/api/v1/alerts/life", with(`"address":""`))
	c.ready = func() {
		c.must(t, "PUT", "/api/v1/alerts/life", with(`"address":"https://hc-ping.com/canary-canary-0000"`))
	}
	return c
}

func onCopiesSend(t *testing.T) (c changingCall) {
	var ready func()
	c = onBackups("/copies/send", "", "", func(f *backupsFixture) { ready = func() { withCopies(f) } })(t)
	c.ready = ready
	return c
}

func withCopies(f *backupsFixture) {
	f.copiesHelper()
	f.say(f.srv.backups.host.copies, sentRecord(setB, daysAgo(1)))
}

func onCopiesKey(t *testing.T) (c changingCall) {
	var ready func()
	c = onBackups("/copies/key", "", "", func(f *backupsFixture) {
		ready = func() {
			line, _ := aHostKey(t)
			answer, _ := json.Marshal(map[string]string{"key": line})
			f.copiesHelper().says(string(answer))
		}
	})(t)
	c.ready = ready
	return c
}

func onRunningBackup(t *testing.T) changingCall {
	return onBackups("/stop", `{"id":"`+runA+`"}`, `{"id":"`+typed+`"}`, func(f *backupsFixture) {
		f.runs[backupUnit].Store(true)
		f.say(f.srv.backups.host.backupRun, backupwork.BackupRun{ID: runA, StartedAt: time.Now(), BootID: thisBoot})
	})(t)
}

func onSentFile(method string) func(t *testing.T) changingCall {
	return func(t *testing.T) changingCall {
		var id string
		c := onBackups("/file", "", "", func(f *backupsFixture) {
			id = f.arrived(fileName, lockedFile(t, backupwork.Contents{}))
		})(t)
		c.path, c.badPath = filePath+"/"+id, filePath+"/"+typed
		if method == http.MethodPost {
			c.path, c.badPath = c.path+"/open", ""
			c.good, c.bad = with(`"file_password":"`+filePassword+`"`), with(`"file_password":""`)
		}
		return c
	}
}

// Nothing in them can be refused for what it says, or a refusal must not fill the log.
var refusedWithoutEvent = map[string]string{
	"POST /api/v1/auth/logout":  "It takes nothing.",
	"POST /api/v1/terminal/end": "It takes nothing.",
	"POST /api/v1/setup":        "Anybody can send a wrong link before there is an owner, and must not fill the log.",
}

// These tell of their success elsewhere.
var doneWithoutEvent = map[string]string{
	"POST /api/v1/backups/{id}/download": "It gives a ticket for one minute. Taking the file with it writes the events.",
}

// The routes that write no audit event at all, by hand. Their reasons are in the catalogue.
var withoutEvent = []string{
	"POST /api/v1/setup/check", "POST /api/v1/setup/file", "PUT /api/v1/setup/file", "POST /api/v1/server/care/check", "PUT /api/v1/backups/file/{id}",
}

// A browser opens these with a GET, and they change something all the same.
var changedByGet = map[string]string{
	"GET /api/v1/terminal/stream":       "It joins the shell that terminal/open opened, which is in the log.",
	"GET /api/v1/domain/oauth/callback": "Anybody can open it. What it does for the owner is in the log, see domain_oauth_callback_test.go.",
}

type auditLine struct {
	id                                                            int64
	actor, action, target, outcome, requestID, clientIP, metadata string
}

func auditLines(t *testing.T, srv *Server, after int64) (lines []auditLine) {
	t.Helper()
	rows, err := srv.db.Query(`SELECT id, COALESCE(actor, ''), action, COALESCE(target, ''), outcome, COALESCE(request_id, ''), COALESCE(client_ip, ''), COALESCE(metadata, '') FROM audit_events WHERE id > ? ORDER BY id`, after)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var line auditLine
		if err := rows.Scan(&line.id, &line.actor, &line.action, &line.target, &line.outcome, &line.requestID, &line.clientIP, &line.metadata); err != nil {
			t.Fatal(err)
		}
		lines = append(lines, line)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return lines
}

func lastAuditID(t *testing.T, srv *Server) (id int64) {
	t.Helper()
	if err := srv.db.QueryRow(`SELECT COALESCE(max(id), 0) FROM audit_events`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

// event wants one of these ends of this action since then, and no secret in any event.
func (c changingCall) event(t *testing.T, after int64, action string, outcomes ...string) {
	t.Helper()
	lines := auditLines(t, c.srv, after)
	found := false
	for _, line := range lines {
		text := fmt.Sprintf("%+v", line)
		for _, secret := range append([]string{ownerPassword, typed}, c.secrets...) {
			if strings.Contains(text, secret) {
				t.Errorf("%q is in the log: %s", secret, text)
			}
		}
		if line.action == action && slices.Contains(outcomes, line.outcome) {
			found = true
			if line.actor == "" || line.requestID == "" || line.clientIP == "" {
				t.Errorf("who, which request or from where is missing: %s", text)
			}
		}
	}
	if !found {
		t.Errorf("no event %s with %q in %+v", action, outcomes, lines)
	}
}

func TestEveryChangeIsInTheAuditLog(t *testing.T) {
	srv, _ := testServer(t, nil)
	routes := map[string]bool{}
	for _, e := range srv.endpoints() {
		route := e.method + " " + e.path
		routes[route] = true
		if e.method == http.MethodGet {
			if (e.effect != effectRead) != (changedByGet[route] != "") {
				t.Errorf("%s: a GET that changes something, or no more. Correct changedByGet", route)
			}
			continue
		}
		if (e.action == "") == (e.unlogged == "") {
			t.Errorf("%s: name the action of its audit event, or say why it has none", route)
			continue
		}
		if e.unlogged != "" {
			if !slices.Contains(withoutEvent, route) {
				t.Errorf("%s writes no audit event. Is that right?", route)
			}
			continue
		}
		if !audit.Knows(e.action) {
			t.Errorf("%s: the audit log does not know %q", route, e.action)
		}
		begin, ok := changingCalls[route]
		if !ok {
			t.Errorf("%s: no test calls it. Add it to changingCalls", route)
			continue
		}
		t.Run(route, func(t *testing.T) {
			c := begin(t)
			if c.path == "" {
				c.path = e.path
			}
			if _, ok := refusedWithoutEvent[route]; !ok {
				after := lastAuditID(t, c.srv)
				path := c.path
				if c.badPath != "" {
					path = c.badPath
				}
				if status, answer := c.send(e.method, path, c.bad); status < 400 {
					t.Fatalf("refused = %d %s", status, answer)
				}
				c.event(t, after, e.action, "failure")
			}
			if c.ready != nil {
				c.ready()
			}
			after := lastAuditID(t, c.srv)
			if status, answer := c.send(e.method, c.path, c.good); status >= 300 {
				t.Fatalf("%d %s", status, answer)
			}
			if c.done == "" {
				c.done = e.action
			}
			if _, ok := doneWithoutEvent[route]; !ok {
				c.event(t, after, c.done, "success", "started")
			}
		})
	}
	named := slices.Concat(withoutEvent, slices.Collect(maps.Keys(changingCalls)), slices.Collect(maps.Keys(refusedWithoutEvent)), slices.Collect(maps.Keys(doneWithoutEvent)), slices.Collect(maps.Keys(changedByGet)))
	for _, route := range named {
		if !routes[route] {
			t.Errorf("%s is not in the catalogue", route)
		}
	}
}

// What an assistant sends never reaches a route when an argument is wrong, so it is written
// down before.
func TestARefusedToolCallIsInTheAuditLog(t *testing.T) {
	f := newKeyFixture(t)
	session := f.assistant(f.key("claude", apikeys.Grantable...))
	after := lastAuditID(t, f.srv)
	if text, failed := f.use(session, "redgres_drop_database", map[string]any{"db": "project_a", "password": typed}); !failed {
		t.Fatalf("a tool took an argument it does not know: %s", text)
	}
	c := changingCall{srv: f.srv}
	c.event(t, after, "postgres.database.drop", "failure")
	for _, line := range auditLines(t, f.srv, after) {
		if line.action == "postgres.database.drop" && line.actor != "key claude" {
			t.Errorf("actor = %q", line.actor)
		}
	}
}

// A handler that ends without an answer, or that forgets its event, has one all the same.
func TestACallThatFailsWithoutAWordIsWrittenDown(t *testing.T) {
	f := newKeyFixture(t)
	f.srv.log = slog.New(slog.NewTextHandler(io.Discard, nil))
	f.srv.postgres = nil
	cookie, csrf := login(t, f.h)
	send := asOwner(f.h, cookie, csrf)
	if status, answer := send("POST", postgresCreatePath+"/project_a/credentials/rotate", `{"confirmation":"project_a"}`); status != http.StatusServiceUnavailable {
		t.Fatalf("%d %s", status, answer)
	}
	if got := f.audited("postgres.credential.rotate"); len(got) != 1 || !strings.HasPrefix(got[0], "admin|project_a|failure|") {
		t.Fatalf("audit = %q", got)
	}
}

// Nobody knows whether a change was made when the answer to it got lost. The log says that,
// and not that it failed.
func TestALostAnswerIsNoFailureInTheAuditLog(t *testing.T) {
	lost := func(f *keyFixture) { f.redis.ACLSetUserLost = true }
	for _, tc := range []struct {
		method, path, body, action string
		lose                       func(f *keyFixture)
	}{
		{"POST", postgresCreatePath + "/project_a/credentials/rotate", `{"confirmation":"project_a"}`, "postgres.credential.rotate", func(f *keyFixture) { f.pg.AlterRolePasswordLost = true }},
		{"POST", "/api/v1/redis/users", redisCreateBody, "redis.user.create", lost},
		{"PATCH", "/api/v1/redis/users/worker", `{"key_pattern":"jobs","preset":"read-only"}`, "redis.user.update", lost},
		{"POST", "/api/v1/redis/users/worker/disable", "", "redis.user.disable", lost},
		{"DELETE", "/api/v1/redis/users/worker", redisDeleteJSON("worker", ownerPassword), "redis.user.delete", func(f *keyFixture) { f.redis.ACLDelUserErr = redisadmin.ErrOutcomeUnknown }},
	} {
		t.Run(tc.action, func(t *testing.T) {
			f := projectAFixture(t)
			c := f.changing(tc.path, tc.body, "")
			tc.lose(f)
			if status, answer := c.send(tc.method, tc.path, tc.body); status != http.StatusServiceUnavailable || !strings.Contains(answer, CodeOutcomeUnknown) {
				t.Fatalf("%d %s", status, answer)
			}
			if got := f.audited(tc.action); len(got) != 1 || !strings.Contains(got[0], "|"+audit.NoAnswer+"|") {
				t.Fatalf("audit = %q", got)
			}
		})
	}
}

// Another process can hold the file of the log at the moment when a change is written down.
// The change was made all the same, so a second try must not call it a failure.
func TestAnEventThatIsWrittenLateIsTheSame(t *testing.T) {
	const project = postgresCreatePath + "/project_a"
	for _, tc := range []struct{ method, path, body, action, says string }{
		{"POST", project + "/credentials/rotate", `{"confirmation":"project_a"}`, "postgres.credential.rotate", "The password was changed."},
		{"POST", project + "/truncate", truncateJSON("project_a", ownerPassword), "postgres.database.truncate", postgresChangeUnauditedMessage},
		{"DELETE", project, dropJSON("project_a", ownerPassword), "postgres.database.drop", postgresChangeUnauditedMessage},
	} {
		t.Run(tc.action, func(t *testing.T) {
			f := projectAFixture(t)
			c := f.changing("", "", "")
			execSQL(t, f.srv, `CREATE TABLE tries (n INTEGER)`)
			execSQL(t, f.srv, `CREATE TRIGGER busy BEFORE INSERT ON audit_events WHEN NEW.outcome = 'success' AND NOT EXISTS (SELECT 1 FROM tries) BEGIN INSERT INTO tries VALUES (1); SELECT RAISE(FAIL, 'busy'); END`)
			if status, answer := c.send(tc.method, tc.path, tc.body); status != http.StatusServiceUnavailable || !strings.Contains(answer, tc.says) {
				t.Fatalf("%d %s", status, answer)
			}
			if got := f.audited(tc.action); len(got) == 0 || strings.Contains(strings.Join(got, " "), "|failure|") || !strings.Contains(strings.Join(got, " "), "|project_a|success|") {
				t.Fatalf("audit = %q", got)
			}
		})
	}
}
