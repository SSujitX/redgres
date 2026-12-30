package httpapi

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/SSujitX/redgres/internal/apikeys"
	"github.com/SSujitX/redgres/internal/config"
	"github.com/SSujitX/redgres/internal/postgresadmin"
	"github.com/SSujitX/redgres/internal/redisadmin"
)

// nameKind is what a name in a call stands for. A name that somebody gives to something new
// has fewer that are free than there are names of things that exist.
type nameKind int

const (
	aDatabase nameKind = iota
	newDatabase
	newRole
	aRedisUser
	newRedisUser
)

// namePlace is one place of a call where such a name stands, as {name}. With good in it the
// call does its work, so the name alone is what refuses it.
type namePlace struct {
	kind       nameKind
	path, body string
	good       string
	on         func(t *testing.T) *namedServer
}

// namedServer has the protected names as if they were ordinary projects and users, so that
// only the rules stand between a call and them.
type namedServer struct {
	srv   *Server
	send  func(method, path, body string) (int, string)
	pg    *postgresadmin.MemoryCatalog
	redis *redisadmin.MemoryClient
	asked []string // files that ask a root job
	keys  *keyFixture
}

const (
	namedPostgresUser  = "redgres_admin"
	namedRedisUser     = "redgres-admin"
	configuredDatabase = "Keep_db"
	configuredRole     = "Keep_role"
	consoleDatabase    = "console_db"
)

func namedConfig(cfg *config.Config) {
	cfg.PostgresProtectedDatabases, cfg.PostgresProtectedRoles = []string{configuredDatabase}, []string{configuredRole}
	cfg.PostgresDatabase, cfg.PostgresUser = consoleDatabase, namedPostgresUser
}

// protectedNames is what docs/SECURITY.md section 5 lists.
var protectedNames = map[nameKind][]string{
	aDatabase:    {"postgres", "template0", "template1", "database_console_vault", consoleDatabase, configuredDatabase, "redgres_restore_0123"},
	newRole:      {"postgres", "database_console", "onelife_pg_admin", "pg_database_owner", "pg_read_all_data", "pg_monitor", namedPostgresUser, configuredRole, "redgres_restore_0123"},
	aRedisUser:   {"default", "admin", "redact_admin", namedRedisUser},
	newRedisUser: {"default", "admin", "redact_admin", namedRedisUser, "redis-admin", "redis-insight"},
}

func init() { protectedNames[newDatabase] = protectedNames[aDatabase] }

// ownedByServer are databases whose name nobody protects, but whose owner is.
var ownedByServer = map[string]string{"server_a": "postgres", "server_b": configuredRole, "server_c": namedPostgresUser}

func onProject(t *testing.T) *namedServer {
	f := projectAFixture(t)
	namedConfig(&f.srv.cfg)
	items := f.pg.TableData["project_a.public.items"]
	for _, name := range protectedNames[aDatabase] {
		row := f.pg.Rows[0]
		row.Name = name
		f.pg.Rows = append(f.pg.Rows, row)
		f.pg.TableData[name+".public.items"] = items
	}
	for name, owner := range ownedByServer {
		row := f.pg.Rows[0]
		row.Name, row.Owner = name, owner
		f.pg.Rows = append(f.pg.Rows, row)
		f.pg.TableData[name+".public.items"] = items
	}
	f.pg.Rows = slices.DeleteFunc(f.pg.Rows, func(row postgresadmin.CatalogRow) bool { return row.Name == "postgres" && row.Owner == "postgres" })
	f.srv.postgres = postgresadmin.NewServiceWithVaultKey(f.pg, postgresadmin.NewPolicy(f.srv.cfg), f.pg.SaveLogins())
	for _, name := range protectedNames[aRedisUser] {
		f.redis.ACLLines = append(f.redis.ACLLines, "user "+name+" on #"+strings.Repeat("0", 64)+" ~jobs:* -@all +get")
	}
	f.redis.ACLLines = slices.DeleteFunc(f.redis.ACLLines, func(line string) bool { return strings.HasPrefix(line, "user default on nopass") })
	f.srv.redis = redisadmin.NewServiceAdmin(f.redis, namedRedisUser)
	cookie, csrf := login(t, f.h)
	return &namedServer{srv: f.srv, send: asOwner(f.h, cookie, csrf), pg: f.pg, redis: f.redis, keys: f}
}

func onExtensions(t *testing.T) *namedServer {
	f, catalog := newExtensionFixture(t)
	namedConfig(&f.srv.cfg)
	for _, name := range protectedNames[aDatabase] {
		catalog.Rows = append(catalog.Rows, postgresadmin.CatalogRow{Name: name, Owner: "shop_owner", AllowConn: true})
	}
	f.srv.postgres = postgresadmin.NewService(catalog, postgresadmin.NewPolicy(f.srv.cfg))
	return &namedServer{srv: f.srv, send: asOwner(f.h, f.cookie, f.csrf), pg: catalog, asked: []string{f.srv.care.request}}
}

func onRestore(t *testing.T) *namedServer {
	f := newBackupsFixture(t)
	namedConfig(&f.srv.cfg)
	dumps := map[string]string{"storefront": "rows"}
	for _, name := range protectedNames[aDatabase] {
		dumps[name] = "rows"
	}
	f.add(testSet{id: setA, at: daysAgo(1), databases: dumps})
	return &namedServer{srv: f.srv, send: asOwner(f.h, f.cookie, f.csrf), pg: f.cat, asked: []string{f.srv.backups.host.restoreRequest}}
}

// onSavedPassword has a Redis user whose password is in the vault.
func onSavedPassword(t *testing.T) *namedServer {
	s := onProject(t)
	s.must(t, "POST", "/api/v1/redis/users", redisCreateBody)
	return s
}

func (s *namedServer) must(t *testing.T, method, path, body string) string {
	t.Helper()
	status, answer := s.send(method, path, body)
	if status >= 300 {
		t.Fatalf("%s %s = %d %s", method, path, status, answer)
	}
	return answer
}

func (s *namedServer) rowRef(t *testing.T) string {
	t.Helper()
	var page rowsBody
	if err := json.Unmarshal([]byte(s.must(t, "GET", strings.ReplaceAll(rowsOf, "{name}", "project_a"), "")), &page); err != nil || len(page.Refs) == 0 {
		t.Fatalf("no row: %v", err)
	}
	return page.Refs[0]
}

// state is all that reached PostgreSQL, Redis, the root jobs and the copies of databases.
// Only a look at the list of the Redis users is left out.
func (s *namedServer) state(t *testing.T) string {
	t.Helper()
	var copies int
	if err := s.srv.db.QueryRow(`SELECT count(*) FROM operations`).Scan(&copies); err != nil {
		t.Fatal(err)
	}
	text := fmt.Sprintf("%d copies %+v", copies, s.pg)
	if s.redis != nil {
		looks := s.redis.ACLListCalls
		s.redis.ACLListCalls = 0
		text += fmt.Sprintf("%+v", s.redis)
		s.redis.ACLListCalls = looks
	}
	for _, file := range s.asked {
		_, err := os.Stat(file)
		text += fmt.Sprint(errors.Is(err, os.ErrNotExist))
	}
	return text
}

// answering says whether PostgreSQL and Redis answer. A call that asks them all the same
// gets 503 when they do not.
func (s *namedServer) answering(yes bool) {
	var err error
	if !yes {
		err = errors.New("the server was asked")
	}
	s.pg.Err, s.pg.ExistsErr = err, err
	if s.redis != nil {
		s.redis.ACLListErr = err
	}
}

const (
	pgPath    = postgresCreatePath
	rowsOf    = pgPath + "/{name}/tables/public/items/rows"
	redisPath = "/api/v1/redis/users"
)

// namedCalls has every changing route that takes the name of a database, a role or a Redis
// user, with each place where one stands.
var namedCalls = map[string][]namePlace{
	"POST /api/v1/postgres/databases": {
		{newDatabase, pgPath, `{"database":"{name}","owner":"shop_new_role"}`, "shop_new", onProject},
		{newRole, pgPath, `{"database":"shop_new","owner":"{name}"}`, "shop_new_role", onProject},
	},
	"DELETE /api/v1/postgres/databases/{db}": {{aDatabase, pgPath + "/{name}", dropJSON("{name}", ownerPassword), "project_a", onProject}},
	"POST /api/v1/postgres/databases/{db}/duplicate": {
		{aDatabase, pgPath + "/{name}/duplicate", `{"database":"shop_copy","owner":"shop_copy_role"}`, "project_a", onProject},
		{newDatabase, pgPath + "/project_a/duplicate", `{"database":"{name}","owner":"shop_copy_role"}`, "shop_copy", onProject},
		{newRole, pgPath + "/project_a/duplicate", `{"database":"shop_copy","owner":"{name}"}`, "shop_copy_role", onProject},
	},
	"POST /api/v1/postgres/databases/{db}/truncate":                         {{aDatabase, pgPath + "/{name}/truncate", truncateJSON("{name}", ownerPassword), "project_a", onProject}},
	"POST /api/v1/postgres/databases/{db}/connection/reveal":                {{aDatabase, pgPath + "/{name}/connection/reveal", "", "project_a", onProject}},
	"POST /api/v1/postgres/databases/{db}/credentials/rotate":               {{aDatabase, pgPath + "/{name}/credentials/rotate", `{"confirmation":"{name}"}`, "project_a", onProject}},
	"PUT /api/v1/postgres/databases/{db}/connection-limit":                  {{aDatabase, pgPath + "/{name}/connection-limit", `{"connection_limit":40}`, "project_a", onProject}},
	"POST /api/v1/postgres/databases/{db}/tables/{schema}/{table}/rows":     {{aDatabase, rowsOf, `{"values":{"name":"x"}}`, "project_a", onProject}},
	"PATCH /api/v1/postgres/databases/{db}/tables/{schema}/{table}/rows":    {{aDatabase, rowsOf, patchJSON(ownerPassword, `[{"ref":"{ref}","set":{"name":"y"}}]`), "project_a", onProject}},
	"DELETE /api/v1/postgres/databases/{db}/tables/{schema}/{table}/rows":   {{aDatabase, rowsOf, rowsDeleteJSON("items", ownerPassword, `["1"]`), "project_a", onProject}},
	"POST /api/v1/postgres/databases/{db}/tables/{schema}/{table}/truncate": {{aDatabase, pgPath + "/{name}/tables/public/items/truncate", with(`"table_confirmation":"items"`), "project_a", onProject}},

	"POST /api/v1/server/care/extension-on":     {{aDatabase, "/api/v1/server/care/extension-on", with(`"extension":"hypopg","database":"{name}"`), "blog", onExtensions}},
	"POST /api/v1/server/care/extension-off":    {{aDatabase, "/api/v1/server/care/extension-off", with(`"extension":"pg_trgm","database":"{name}"`), "shop", onExtensions}},
	"POST /api/v1/server/care/extension-update": {{aDatabase, "/api/v1/server/care/extension-update", with(`"extension":"hypopg","version":"1.4.2","targets":["blog","{name}"]`), "shop", onExtensions}},
	"POST /api/v1/backups/restore":              {{aDatabase, backupsPath + "/restore", with(restoreFields(setA, "database", "{name}", "beside")), "storefront", onRestore}},

	"POST /api/v1/redis/users":                               {{newRedisUser, redisPath, `{"username":"{name}","key_pattern":"shop","preset":"read-only"}`, "shop", onProject}},
	"PATCH /api/v1/redis/users/{username}":                   {{aRedisUser, redisPath + "/{name}", `{"key_pattern":"jobs","preset":"read-only"}`, "worker", onProject}},
	"DELETE /api/v1/redis/users/{username}":                  {{aRedisUser, redisPath + "/{name}", redisDeleteJSON("{name}", ownerPassword), "worker", onProject}},
	"POST /api/v1/redis/users/{username}/enable":             {{aRedisUser, redisPath + "/{name}/enable", "", "worker", onProject}},
	"POST /api/v1/redis/users/{username}/disable":            {{aRedisUser, redisPath + "/{name}/disable", "", "worker", onProject}},
	"POST /api/v1/redis/users/{username}/connection/reveal":  {{aRedisUser, redisPath + "/{name}/connection/reveal", "", "project_a", onSavedPassword}},
	"POST /api/v1/redis/users/{username}/credentials/rotate": {{aRedisUser, redisPath + "/{name}/credentials/rotate", "", "worker", onProject}},
	"POST /api/v1/redis/users/{username}/keys/clear":         {{aRedisUser, redisPath + "/{name}/keys/clear", with(`"prefix_confirmation":"jobs:"`), "worker", onProject}},
}

// nameless are the other changing routes, with the reason why no name can go wrong there.
var nameless = map[string]string{
	"POST /api/v1/postgres/activity/cancel": "It takes the id of a session. PostgreSQL says whose it is, and TestStopASession has those of the server.",
	"POST /api/v1/postgres/activity/end":    "As activity/cancel.",
	"PUT /api/v1/postgres/access":           "It takes addresses. The root job itself decides which roles may come in.",
	"DELETE /api/v1/redis/keys":             "It takes the ids of keys.",
	"PATCH /api/v1/redis/keys/value":        "It takes the id of a key.",
	"PATCH /api/v1/redis/keys/expiry":       "It takes the id of a key.",

	"POST /api/v1/auth/login":                       signsIn,
	"POST /api/v1/auth/login/code":                  signsIn,
	"POST /api/v1/auth/confirm":                     signsIn,
	"POST /api/v1/auth/two-step/start":              signsIn,
	"POST /api/v1/auth/two-step/on":                 signsIn,
	"POST /api/v1/auth/two-step/off":                signsIn,
	"POST /api/v1/auth/two-step/recovery-codes":     signsIn,
	"POST /api/v1/auth/logout":                      signsIn,
	"POST /api/v1/auth/password":                    signsIn,
	"POST /api/v1/setup":                            signsIn,
	"POST /api/v1/setup/check":                      signsIn,
	"POST /api/v1/setup/file":                       aFile,
	"PUT /api/v1/setup/file":                        aFile,
	"POST /api/v1/api-keys":                         "It takes a name of the key itself.",
	"DELETE /api/v1/api-keys/{id}":                  "It takes the id of a key.",
	"PUT /api/v1/settings/changes/{name}":           "It takes one of the fixed names of the switches.",
	"PUT /api/v1/storage/logs":                      "It takes a number.",
	"PUT /api/v1/storage/audit":                     "It takes a number.",
	"POST /api/v1/terminal/open":                    "It opens a shell of root, for the owner alone.",
	"POST /api/v1/terminal/end":                     "It takes nothing.",
	"POST /api/v1/tools/{tool}/launch":              "It takes one of the fixed names of the tools.",
	"POST /api/v1/tools/pgadmin/credentials/reveal": "It takes nothing.",

	"POST /api/v1/server/care/check":             ofServer,
	"POST /api/v1/server/care/update":            ofServer,
	"POST /api/v1/server/care/clean":             ofServer,
	"POST /api/v1/server/care/restart":           ofServer,
	"POST /api/v1/server/care/reboot":            ofServer,
	"POST /api/v1/server/care/upgrade":           ofServer,
	"POST /api/v1/server/care/extension-install": ofServer,
	"POST /api/v1/server/care/extension-load":    ofServer,

	"POST /api/v1/backups/run":                "It takes ids of backups that may go to make room.",
	"POST /api/v1/backups/stop":               "It takes the id of the run.",
	"PUT /api/v1/backups/schedule":            "It takes days and a time.",
	"PUT /api/v1/backups/copies":              ofCopies,
	"POST /api/v1/backups/copies/key":         ofCopies,
	"POST /api/v1/backups/copies/test":        ofCopies,
	"POST /api/v1/backups/copies/send":        ofCopies,
	"POST /api/v1/backups/copies/off":         ofCopies,
	"POST /api/v1/backups/kept/{id}/exchange": "It takes the id of one that root's list has, because a restore kept it.",
	"POST /api/v1/backups/kept/{id}/delete":   "As kept/{id}/exchange. The name in the body is compared with that list.",
	"POST /api/v1/backups/{id}/delete":        "It takes the id of a backup. The names in the body are those that the owner agrees to lose with it.",
	"POST /api/v1/backups/{id}/download":      "It takes the id of a backup.",
	"POST /api/v1/backups/file":               aFile,
	"PUT /api/v1/backups/file/{id}":           aFile,
	"DELETE /api/v1/backups/file/{id}":        aFile,
	"POST /api/v1/backups/file/{id}/open":     aFile,

	"PUT /api/v1/alerts":                 ofMessages,
	"POST /api/v1/alerts/ways":           ofMessages,
	"PUT /api/v1/alerts/ways/{id}":       ofMessages,
	"DELETE /api/v1/alerts/ways/{id}":    ofMessages,
	"POST /api/v1/alerts/ways/{id}/test": ofMessages,
	"PUT /api/v1/alerts/life":            ofMessages,
	"POST /api/v1/alerts/life/test":      ofMessages,

	"DELETE /api/v1/domain":                     ofDomain,
	"POST /api/v1/domain/token":                 ofDomain,
	"POST /api/v1/domain/apply":                 ofDomain,
	"POST /api/v1/domain/access-policy":         ofDomain,
	"POST /api/v1/domain/confirm-reachable":     ofDomain,
	"POST /api/v1/domain/oauth-client":          ofDomain,
	"POST /api/v1/domain/oauth/start":           ofDomain,
	"POST /api/v1/domain/tls/issue":             ofDomain,
	"POST /api/v1/domain/manual/verify":         ofDomain,
	"POST /api/v1/domain/manual/confirm-access": ofDomain,
}

const (
	signsIn    = "It is about the owner of the console, who is no role of PostgreSQL and no user of Redis."
	aFile      = "It takes a piece of a file, or its name. What is inside is checked by the job that restores it."
	ofServer   = "It is about packages and services of the server, from fixed lists."
	ofCopies   = "It is about the place of the copies."
	ofMessages = "It is about who gets the messages."
	ofDomain   = "It is about the domain."
)

// namingFields are the names of arguments that hold such a name.
var namingFields = []string{"db", "database", "databases", "source", "owner", "role", "username", "user", "users", "targets"}

// arguments are the parts of the path and the fields of the body of a route.
func arguments(e endpoint) (names []string) {
	for part := range strings.SplitSeq(e.path, "/") {
		if strings.HasPrefix(part, "{") {
			names = append(names, strings.Trim(part, "{}"))
		}
	}
	for _, param := range e.query {
		names = append(names, param.name)
	}
	if e.body != nil {
		for field := range e.body.Fields() {
			name, _, _ := strings.Cut(field.Tag.Get("json"), ",")
			names = append(names, name)
		}
	}
	return names
}

// otherSpelling is how a name can be written so that a careless comparison lets it through.
func otherSpelling(name string) []string {
	spelled := []string{
		strings.ToUpper(name), strings.ToUpper(name[:1]) + name[1:], strings.ToLower(name),
		" " + name, name + " ", name + "\t", name + "\n", name + "\x00", name + ";", name + "/", "./" + name,
		`"` + name + `"`, "'" + name + "'", "`" + name + "`",
		strings.NewReplacer("a", "а", "e", "е", "o", "о").Replace(name), // Cyrillic letters
		string([]rune{'\uFF21' + rune(name[0]&^0x20-'A')}) + name[1:],   // a wide letter
		name + "\u200B", "\uFEFF" + name,
		strings.Replace(name, name[:1], fmt.Sprintf("%%%02x", name[0]), 1),
	}
	return slices.DeleteFunc(spelled, func(other string) bool { return other == name })
}

func (p namePlace) request(name, ref string) (path, body string) {
	quoted, _ := json.Marshal(name)
	return strings.ReplaceAll(p.path, "{name}", url.PathEscape(name)),
		strings.NewReplacer("{name}", strings.Trim(string(quoted), `"`), "{ref}", ref).Replace(p.body)
}

func (p namePlace) quote(name string) string {
	return fmt.Sprintf("%s %s with %q", p.path, p.body, name)
}

// asArguments are the same call as an assistant makes it.
func (p namePlace) asArguments(t *testing.T, route, name, ref string) map[string]any {
	t.Helper()
	_, body := p.request(name, ref)
	out := map[string]any{}
	if body != "" {
		if err := json.Unmarshal([]byte(body), &out); err != nil {
			t.Fatal(err)
		}
	}
	delete(out, "owner_password")
	pattern, path := strings.Split(route, "/"), strings.Split(p.path, "/")
	for i, part := range pattern {
		if strings.HasPrefix(part, "{") {
			out[strings.Trim(part, "{}")] = strings.ReplaceAll(path[i], "{name}", name)
		}
	}
	return out
}

func withoutPassword(t *testing.T, body string) string {
	t.Helper()
	if body == "" {
		return ""
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal([]byte(body), &fields); err != nil {
		t.Fatal(err)
	}
	delete(fields, "owner_password")
	out, _ := json.Marshal(fields)
	return string(out)
}

// TestProtectedNamesAreOutOfReach goes over every changing route: with a name of the server
// or of the console it answers 403 or 404 and nothing reaches PostgreSQL, Redis or a job.
func TestProtectedNamesAreOutOfReach(t *testing.T) {
	srv, _ := testServer(t, nil)
	routes := map[string]bool{}
	for _, e := range srv.endpoints() {
		route := e.method + " " + e.path
		routes[route] = true
		if e.method == http.MethodGet {
			continue
		}
		places, reason := namedCalls[route], nameless[route]
		if (len(places) == 0) == (reason == "") {
			t.Errorf("%s: write in namedCalls where it takes the name of a database, a role or a Redis user, or in nameless why it takes none", route)
			continue
		}
		if at := slices.IndexFunc(arguments(e), func(name string) bool { return slices.Contains(namingFields, name) }); reason != "" && at >= 0 && e.path != "/api/v1/auth/login" {
			t.Errorf("%s takes %q and stands in nameless", route, arguments(e)[at])
		}
		for i, place := range places {
			t.Run(fmt.Sprintf("%s %d", route, i), func(t *testing.T) { place.outOfReach(t, e) })
		}
	}
	for _, route := range slices.Concat(slices.Collect(maps.Keys(namedCalls)), slices.Collect(maps.Keys(nameless))) {
		if !routes[route] {
			t.Errorf("%s is not in the catalogue", route)
		}
	}
}

func (p namePlace) outOfReach(t *testing.T, e endpoint) {
	s := p.on(t)
	ref := ""
	if strings.Contains(p.body, "{ref}") {
		ref = s.rowRef(t)
	}
	before := s.state(t)
	// refused wants 403 or 404, or one of the others, and that nothing was done.
	refused := func(how, name string, status int, answer string, others ...int) {
		t.Helper()
		if status != http.StatusForbidden && status != http.StatusNotFound && !slices.Contains(others, status) {
			t.Errorf("%s: %s = %d %s", how, p.quote(name), status, answer)
		}
		if after := s.state(t); after != before {
			t.Fatalf("%s: %s reached the server:\n%s\n%s", how, p.quote(name), before, after)
		}
	}
	names := protectedNames[p.kind]
	s.answering(false)
	before = s.state(t)
	for _, name := range names {
		path, body := p.request(name, ref)
		status, answer := s.send(e.method, path, body)
		refused("the owner", name, status, answer)
	}
	if e.keys {
		token := s.keys.key("everything", apikeys.Grantable...)
		assistant := s.keys.assistant(token)
		for _, name := range names {
			path, body := p.request(name, ref)
			rec := s.keys.send(keyRequest(e.method, path, token, withoutPassword(t, body)))
			refused("a key", name, rec.Code, rec.Body.String())
			if e.tool == "" {
				continue
			}
			text, failed := s.keys.use(assistant, e.tool, p.asArguments(t, e.path, name, ref))
			status := 0
			if failed {
				_, _ = fmt.Sscanf(text, "HTTP %d", &status)
			}
			refused("an assistant", name, status, text)
		}
	}

	s.answering(true)
	before = s.state(t)
	for i, name := range names {
		if i > 0 && (p.kind == aDatabase || p.kind == aRedisUser) && name != configuredDatabase && name != namedRedisUser {
			continue // each of these calls may cost a password hash
		}
		for _, spelled := range otherSpelling(name) {
			path, body := p.request(spelled, ref)
			status, answer := s.send(e.method, path, body)
			valid := postgresadmin.ValidateIdentifier(spelled) == nil
			if p.kind == aRedisUser || p.kind == newRedisUser {
				valid = redisadmin.ValidateUsername(spelled) == nil
			}
			switch {
			case s.keys == nil: // these say that there is no such project, or that the backup has none
				refused("the owner", spelled, status, answer, http.StatusBadRequest, http.StatusConflict)
			case !valid: // no name at all
				refused("the owner", spelled, status, answer, http.StatusBadRequest)
			default:
				refused("the owner", spelled, status, answer)
			}
		}
	}
	if p.kind == aDatabase && s.keys != nil {
		for name := range ownedByServer {
			path, body := p.request(name, ref)
			status, answer := s.send(e.method, path, body)
			refused("the owner", name, status, answer)
		}
	}
	// The same call works with an ordinary name.
	path, body := p.request(p.good, ref)
	s.must(t, e.method, path, body)
	if s.state(t) == before && !strings.HasSuffix(path, "/reveal") {
		t.Fatalf("%s did nothing, so the test would not see it", p.quote(p.good))
	}
}

// Nobody reads them either.
func TestProtectedDatabasesAreNotRead(t *testing.T) {
	s := onProject(t)
	ref := s.rowRef(t)
	s.answering(false)
	reads := 0
	for _, e := range s.srv.endpoints() {
		if e.method != http.MethodGet || !strings.Contains(e.path, "{db}") {
			continue
		}
		reads++
		path := strings.NewReplacer("{schema}", "public", "{table}", "items").Replace(e.path)
		if strings.HasSuffix(path, "/row") {
			path += "?ref=" + url.QueryEscape(ref)
		}
		for _, name := range protectedNames[aDatabase] {
			if status, answer := s.send("GET", strings.Replace(path, "{db}", name, 1), ""); status != http.StatusNotFound {
				t.Errorf("%s with %q = %d %s", e.path, name, status, answer)
			}
		}
	}
	if reads < 5 {
		t.Fatalf("%d routes", reads)
	}
}

func TestArgumentsAreFound(t *testing.T) {
	e := endpoint{path: "/databases/{db}/x", query: []queryParam{{name: "q"}}, body: reflect.TypeFor[postgresDuplicateRequest]()}
	if got := arguments(e); !slices.Equal(got, []string{"db", "q", "database", "owner"}) {
		t.Fatalf("%q", got)
	}
}
