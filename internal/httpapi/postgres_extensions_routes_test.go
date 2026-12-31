package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/SSujitX/redgres/internal/apikeys"
	"github.com/SSujitX/redgres/internal/config"
	"github.com/SSujitX/redgres/internal/hostsystem"
	"github.com/SSujitX/redgres/internal/pgextensions"
	"github.com/SSujitX/redgres/internal/postgresadmin"
	"github.com/SSujitX/redgres/internal/servercare"
)

const (
	extensionsPath = "/api/v1/postgres/extensions"
	vectorPlan     = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
)

// extensionState is a look of the job on a server with PostgreSQL 19: pgvector can
// be installed, PostGIS and h3 cannot.
func extensionState() servercare.State {
	state := servercare.State{At: time.Date(2026, 12, 27, 10, 0, 0, 0, time.UTC), By: "1.0.0", Plan: carePlan, Release: servercare.Release{Installed: "1.0.0"},
		PostgresMajor: 19, Preload: servercare.PreloadFree}
	for _, extension := range pgextensions.All() {
		found := servercare.Extension{Name: extension.Name, Installed: extension.Bundled()}
		switch extension.Name {
		case "vector":
			found.Package, found.Version, found.Count, found.Bytes, found.Plan = "postgresql-19-pgvector", "0.8.1-1.pgdg24.04+1", 1, 337000, vectorPlan
		case "postgis":
			found.Why = servercare.WhySources
		case "h3":
			found.Why = servercare.WhyUpdate
		case "hypopg":
			found.Installed = true
		}
		state.Extensions = append(state.Extensions, found)
	}
	return state
}

// newExtensionFixture is a server with the root job and a PostgreSQL that has two
// project databases.
func newExtensionFixture(t *testing.T) (*careFixture, *postgresadmin.MemoryCatalog) {
	t.Helper()
	f := newCareFixture(t)
	catalog := &postgresadmin.MemoryCatalog{
		VersionNum: 190001,
		Rows: []postgresadmin.CatalogRow{
			{Name: "shop", Owner: "shop_owner", AllowConn: true},
			{Name: "blog", Owner: "blog_owner", AllowConn: true},
			{Name: "postgres", Owner: "postgres", AllowConn: true, OwnerIsSuperuser: true},
			{Name: "of_root", Owner: "postgres", AllowConn: true, OwnerIsSuperuser: true},
			{Name: "database_console_vault", Owner: "redgres_admin", AllowConn: true},
		},
		Offered: map[string]string{"hypopg": "1.4.2", "ip4r": "2.4"},
		// hypopg was updated on the server since it was turned on in shop.
		ExtensionsOn: map[string][]postgresadmin.ExtensionOn{
			"shop":     {{Name: "timescaledb", Version: "2.24.0"}, {Name: "pg_trgm", Version: "1.6"}, {Name: "hypopg", Version: "1.4.1"}, {Name: "dblink", Version: "1.2"}},
			"blog":     {{Name: "pg_trgm", Version: "1.5"}},
			"postgres": {{Name: "vector", Version: "0.8.1"}},
			"of_root":  {{Name: "vector", Version: "0.8.1"}},
		},
	}
	for _, extension := range pgextensions.All() {
		if extension.Bundled() {
			catalog.Offered[extension.Name] = "1.6"
		}
	}
	f.srv.postgres = postgresadmin.NewService(catalog, postgresadmin.NewPolicy(config.Config{PostgresDatabase: "postgres", PostgresUser: "redgres_admin"}))
	f.srv.extensions.fresh, f.srv.extensions.rest = 0, 0
	f.say(f.srv.care.state, extensionState())
	return f, catalog
}

func (f *careFixture) extensions() (body postgresExtensionsBody, raw string) {
	f.Helper()
	rec := f.call(http.MethodGet, extensionsPath+"?wait=true", "")
	decoder := json.NewDecoder(strings.NewReader(rec.Body.String()))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&body); err != nil || rec.Code != http.StatusOK || body.RequestID == "" {
		f.Fatalf("%d %s: %v", rec.Code, rec.Body, err)
	}
	if rec.Header().Get("Cache-Control") != "no-store" {
		f.Fatalf("cache = %q", rec.Header().Get("Cache-Control"))
	}
	// Whatever is known, the list is the fixed one, in its order, and no list is null.
	all := pgextensions.All()
	rest := strings.NewReplacer(`"package":null`, "", `"update":null`, "", `"looked_at":null`, "").Replace(rec.Body.String())
	if len(body.Extensions) != len(all) || body.Databases == nil || strings.Contains(rest, "null") {
		f.Fatalf("%s", rec.Body)
	}
	for i, extension := range all {
		got := body.Extensions[i]
		if got.Name != extension.Name || got.Group != string(extension.Group) || got.Bundled != extension.Bundled() || got.Preload != extension.Preload || got.Databases == nil {
			f.Fatalf("entry %d = %+v", i, got)
		}
	}
	return body, rec.Body.String()
}

// isOn says whether an extension is on in exactly these project databases, each as
// name and version, in this order.
func (e postgresExtension) isOn(databases ...string) bool {
	return slices.EqualFunc(e.Databases, databases, func(on postgresExtensionOn, want string) bool { return on.Name+" "+on.Version == want })
}

func extensionOf(body postgresExtensionsBody, name string) postgresExtension {
	for _, extension := range body.Extensions {
		if extension.Name == name {
			return extension
		}
	}
	return postgresExtension{}
}

func TestPostgresExtensionsShowsTheLookAndWhatPostgreSQLSays(t *testing.T) {
	f, catalog := newExtensionFixture(t)
	body, raw := f.extensions()
	if !body.Available || body.Reason != "" || body.Major != 19 || body.LookedAt == nil || body.Preload != servercare.PreloadFree || !body.Postgres || body.DatabasesCut {
		t.Fatalf("%s", raw)
	}
	for _, want := range []string{
		`{"available":true,"reason":"","major":19,"looked_at":"2026-12-27T10:00:00Z","preload":"free","postgres":true,"extensions":[` +
			`{"name":"vector","group":"search","bundled":false,"installed":false,"version":"","update":null,"package":{"name":"postgresql-19-pgvector","version":"0.8.1-1.pgdg24.04+1","count":1,"bytes":337000,"plan":"` + vectorPlan + `"},"why":"","preload":"","loaded":false,"databases":[]},` +
			`{"name":"pg_trgm","group":"search","bundled":true,"installed":true,"version":"1.6","update":null,"package":null,"why":"","preload":"","loaded":false,"databases":[{"name":"blog","version":"1.5"},{"name":"shop","version":"1.6"}]},`,
		`{"name":"postgis","group":"places","bundled":false,"installed":false,"version":"","update":null,"package":null,"why":"sources","preload":"","loaded":false,"databases":[]}`,
		`{"name":"h3","group":"places","bundled":false,"installed":false,"version":"","update":null,"package":null,"why":"update","preload":"","loaded":false,"databases":[]}`,
		`{"name":"hypopg","group":"speed","bundled":false,"installed":true,"version":"1.4.2","update":null,"package":null,"why":"","preload":"","loaded":false,"databases":[{"name":"shop","version":"1.4.1"}]}`,
		`{"name":"pg_stat_statements","group":"speed","bundled":true,"installed":true,"version":"1.6","update":null,"package":null,"why":"","preload":"pg_stat_statements","loaded":false,"databases":[]}`,
		// Every project database, and nothing of the databases of the server. What is not on the list was added by hand.
		`"databases":[{"name":"blog","known":true,"others":[]},{"name":"shop","known":true,"others":["dblink","timescaledb"]}],"databases_cut":false,"request_id":"`,
	} {
		if !strings.Contains(raw, want) {
			t.Fatalf("%s\nwant %s", raw, want)
		}
	}
	slices.Sort(catalog.ExtensionsInCalls) // several are asked at the same time
	if !slices.Equal(catalog.ExtensionsInCalls, []string{"blog", "shop"}) {
		t.Fatalf("asked %q", catalog.ExtensionsInCalls)
	}

	// What PostgreSQL offers counts, whoever put it there: root installed one by hand
	// since the look, and took another away.
	catalog.Offered["vector"] = "0.8.1"
	delete(catalog.Offered, "hypopg")
	body, _ = f.extensions()
	if got := extensionOf(body, "vector"); !got.Installed || got.Version != "0.8.1" || got.Package != nil || got.Why != "" {
		t.Errorf("installed by hand: %+v", got)
	}
	if got := extensionOf(body, "hypopg"); got.Installed || got.Version != "" || got.Package != nil || !got.isOn("shop 1.4.1") {
		t.Errorf("removed by hand: %+v", got)
	}

	// The library that the job found loaded.
	state := extensionState()
	state.Preload = servercare.PreloadOurs
	for i := range state.Extensions {
		state.Extensions[i].Loaded = state.Extensions[i].Name == "pg_stat_statements"
	}
	f.say(f.srv.care.state, state)
	body, _ = f.extensions()
	if got := extensionOf(body, "pg_stat_statements"); !got.Loaded || body.Preload != servercare.PreloadOurs {
		t.Errorf("loaded: %+v, preload %q", got, body.Preload)
	}
	if f.log.Len() > 0 {
		t.Fatalf("log: %s", f.log.String())
	}
}

func TestPostgresExtensionsAnswersWithWhatIsKnown(t *testing.T) {
	f, catalog := newExtensionFixture(t)

	// A PostgreSQL that the installer did not set up: the list can only be read.
	state := servercare.State{At: time.Date(2026, 12, 27, 10, 0, 0, 0, time.UTC), By: "1.0.0", Plan: carePlan, Release: servercare.Release{Installed: "1.0.0"}}
	f.say(f.srv.care.state, state)
	body, raw := f.extensions()
	if body.Available || body.Reason != extensionsNotManaged || body.Major != 0 || body.LookedAt == nil || body.Preload != "" || !body.Postgres || len(body.Databases) != 2 {
		t.Fatalf("not managed: %s", raw)
	}
	if got := extensionOf(body, "pg_trgm"); !got.Installed || got.Version != "1.6" || !got.isOn("blog 1.5", "shop 1.6") {
		t.Errorf("not managed: %+v", got)
	}
	if got := extensionOf(body, "vector"); got.Installed || got.Package != nil {
		t.Errorf("not managed: %+v", got)
	}

	// The look of a release from before this page says nothing about PostgreSQL.
	// That is no look, and not the news that this PostgreSQL is somebody else's.
	state.By = "0.9.0"
	f.say(f.srv.care.state, state)
	if body, raw = f.extensions(); !body.Available || body.Reason != "" || body.Major != 0 || body.LookedAt != nil || !strings.Contains(raw, `"looked_at":null`) {
		t.Fatalf("a look from before: %s", raw)
	}
	// Nobody looked yet.
	if err := os.Remove(f.srv.care.state); err != nil {
		t.Fatal(err)
	}
	if body, raw = f.extensions(); !body.Available || body.Reason != "" || body.Major != 0 || body.LookedAt != nil || body.Preload != "" || !extensionOf(body, "pg_trgm").Installed {
		t.Fatalf("no look: %s", raw)
	}

	// PostgreSQL is away, as while it restarts: what the look found is what is known.
	f.say(f.srv.care.state, extensionState())
	catalog.Err = errors.New("connection refused")
	body, raw = f.extensions()
	if !body.Available || body.Postgres || body.Major != 19 || len(body.Databases) != 0 || !strings.Contains(raw, `"databases":[],"databases_cut":false`) {
		t.Fatalf("PostgreSQL away: %s", raw)
	}
	if got := extensionOf(body, "hypopg"); !got.Installed || got.Version != "" || len(got.Databases) != 0 {
		t.Errorf("PostgreSQL away: %+v", got)
	}
	if got := extensionOf(body, "vector"); got.Installed || got.Package == nil || got.Package.Plan != vectorPlan {
		t.Errorf("PostgreSQL away: %+v", got)
	}
	if strings.Contains(raw, "refused") {
		t.Errorf("the answer says what PostgreSQL said: %s", raw)
	}
	f.srv.postgres = nil
	if body, raw = f.extensions(); body.Postgres || !extensionOf(body, "pg_trgm").Installed {
		t.Fatalf("without PostgreSQL: %s", raw)
	}
	f.srv.postgres = (*postgresadmin.Service)(nil)
	if body, raw = f.extensions(); body.Postgres {
		t.Fatalf("without PostgreSQL: %s", raw)
	}

	// The job is not installed here: nothing can be changed, and all can be read.
	catalog.Err = nil
	f.srv.postgres = postgresadmin.NewService(catalog, postgresadmin.NewPolicy(config.Config{}))
	if err := os.Remove(f.srv.care.unitFile); err != nil {
		t.Fatal(err)
	}
	body, raw = f.extensions()
	if body.Available || body.Reason != extensionsJobMissing || body.Major != 0 || body.LookedAt != nil || !body.Postgres || len(body.Databases) != 2 {
		t.Fatalf("no job: %s", raw)
	}
	if got := extensionOf(body, "vector"); got.Installed || got.Package != nil {
		t.Errorf("no job: %+v", got)
	}
	if f.log.Len() > 0 {
		t.Fatalf("log: %s", f.log.String())
	}
}

// A database that does not answer in time is not known, and the others are.
func TestPostgresExtensionsWithASlowDatabase(t *testing.T) {
	f, catalog := newExtensionFixture(t)
	catalog.ExtensionsSlow = []string{"blog"}
	began := time.Now()
	body, raw := f.extensions()
	if took := time.Since(began); took < postgresadmin.ExtensionWait || took > 4*postgresadmin.ExtensionWait {
		t.Fatalf("it took %s", took)
	}
	if !strings.Contains(raw, `"databases":[{"name":"blog","known":false,"others":[]},{"name":"shop","known":true,"others":["dblink","timescaledb"]}]`) || !body.Postgres {
		t.Fatalf("%s", raw)
	}
	if got := extensionOf(body, "pg_trgm"); !got.isOn("shop 1.6") {
		t.Errorf("%+v", got)
	}
}

func TestPostgresExtensionsCutsTheDatabases(t *testing.T) {
	f, catalog := newExtensionFixture(t)
	for i := range postgresadmin.ExtensionDatabases {
		catalog.Rows = append(catalog.Rows, postgresadmin.CatalogRow{Name: "a_" + strings.Repeat("x", i+1), Owner: "many", AllowConn: true})
	}
	if body, raw := f.extensions(); !body.DatabasesCut || len(body.Databases) != postgresadmin.ExtensionDatabases {
		t.Fatalf("%d databases: %s", len(body.Databases), raw)
	}
}

// One look into PostgreSQL answers the requests right after it, until the job did
// something.
func TestPostgresExtensionsLooksOncePerMoment(t *testing.T) {
	f, catalog := newExtensionFixture(t)
	f.srv.extensions.fresh = time.Hour
	f.extensions()
	catalog.ExtensionsOn["blog"] = []postgresadmin.ExtensionOn{{Name: "pg_trgm", Version: "1.5"}, {Name: "hypopg", Version: "1.4.2"}}
	if body, _ := f.extensions(); len(catalog.ExtensionsInCalls) != 2 || len(extensionOf(body, "hypopg").Databases) != 1 {
		t.Fatalf("asked %q", catalog.ExtensionsInCalls)
	}
	// The job turned it on: its record changed, so the look from before is no answer.
	request := servercare.Request{ID: vectorPlan, At: time.Now(), Action: servercare.ExtensionOn, Extension: "hypopg", Database: "blog"}
	f.say(f.srv.care.run, servercare.Run{Request: request, StartedAt: time.Now(), BootID: thisBoot})
	if body, _ := f.extensions(); len(catalog.ExtensionsInCalls) != 4 || !extensionOf(body, "hypopg").isOn("blog 1.4.2", "shop 1.4.1") {
		t.Fatalf("after the job began: asked %q", catalog.ExtensionsInCalls)
	}
	catalog.ExtensionsOn["blog"] = nil
	ended := time.Now()
	f.say(f.srv.care.run, servercare.Run{Request: request, StartedAt: ended, EndedAt: &ended, BootID: thisBoot})
	if body, _ := f.extensions(); len(catalog.ExtensionsInCalls) != 6 || !extensionOf(body, "hypopg").isOn("shop 1.4.1") {
		t.Fatalf("after the job ended: asked %q", catalog.ExtensionsInCalls)
	}
	f.extensions()
	// An answer that PostgreSQL did not give is kept for the same moment.
	f.srv.extensions.last.Store(nil)
	catalog.Err = errors.New("connection refused")
	f.extensions()
	catalog.Err = nil
	if body, _ := f.extensions(); body.Postgres || len(catalog.ExtensionsInCalls) != 6 {
		t.Fatalf("asked %q", catalog.ExtensionsInCalls)
	}
	f.srv.extensions.fresh = 0
	if body, _ := f.extensions(); !body.Postgres || len(catalog.ExtensionsInCalls) != 8 {
		t.Fatalf("asked %q", catalog.ExtensionsInCalls)
	}

	// Whoever goes away in the middle leaves no half answer behind for the others.
	f.srv.extensions.fresh = time.Hour
	f.srv.extensions.last.Store(nil)
	catalog.ExtensionsSlow = []string{"blog"}
	gone, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		for len(f.srv.extensions.slot) == 0 && gone.Err() == nil {
			time.Sleep(time.Millisecond)
		}
		cancel() // the look has begun
	}()
	f.h.ServeHTTP(httptest.NewRecorder(), authed(http.MethodGet, extensionsPath+"?wait=true", f.cookie, f.csrf, "").WithContext(gone))
	catalog.ExtensionsSlow = nil
	if body, raw := f.extensions(); !body.Postgres || len(body.Databases) != 2 || !body.Databases[0].Known || !body.Databases[1].Known {
		t.Fatalf("after a request that was given up: %s", raw)
	}
}

// The page does not wait for hundreds of databases. The look goes on without it.
func TestPostgresExtensionsWithoutWaiting(t *testing.T) {
	f, catalog := newExtensionFixture(t)
	f.srv.extensions.fresh = time.Hour
	catalog.ExtensionsSlow = []string{"blog"}
	ask := func() postgresExtensionsBody {
		t.Helper()
		began := time.Now()
		var body postgresExtensionsBody
		if err := json.Unmarshal(f.call(http.MethodGet, extensionsPath, "").Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		if took := time.Since(began); took > extensionsSoon+500*time.Millisecond {
			t.Fatalf("it took %s", took)
		}
		return body
	}
	if body := ask(); !body.Pending || body.Postgres || len(body.Databases) != 0 {
		t.Fatalf("while the first look runs: %+v", body)
	}
	deadline := time.Now().Add(4 * postgresadmin.ExtensionWait)
	body := ask()
	for ; body.Pending && time.Now().Before(deadline); body = ask() {
	}
	if body.Pending || !body.Postgres || len(body.Databases) != 2 || body.Databases[0].Known || !body.Databases[1].Known || len(catalog.ExtensionsInCalls) != 2 {
		t.Fatalf("asked %q: %+v", catalog.ExtensionsInCalls, body)
	}
	// The next look keeps what the one before found until it is done.
	f.srv.extensions.fresh = 0
	if body := ask(); !body.Pending || !body.Postgres || len(body.Databases) != 2 {
		t.Fatalf("while the second look runs: %+v", body)
	}
}

func TestPostgresExtensionsIsForKeysThatMayRead(t *testing.T) {
	f, _ := newExtensionFixture(t)
	keys := &keyFixture{T: t, srv: f.srv, h: f.h}
	rec := keys.send(keyRequest(http.MethodGet, extensionsPath, keys.key("reader", "postgres.read"), ""))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"plan":"`+vectorPlan+`"`) || !strings.Contains(rec.Body.String(), `"others":["dblink","timescaledb"]`) {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	rec = keys.send(keyRequest(http.MethodGet, extensionsPath, keys.key("redis", "redis.read", "platform.logs"), ""))
	if got := keys.expect(rec, http.StatusForbidden, CodeForbidden); got.Fields["capability"] != "postgres.read" {
		t.Fatalf("%+v", got)
	}
	if rec := keys.send(keyRequest(http.MethodGet, extensionsPath, "", "")); rec.Code != http.StatusUnauthorized {
		t.Fatalf("without a key: %d %s", rec.Code, rec.Body)
	}
	// No key installs an extension, turns one on or off, updates one, or restarts PostgreSQL.
	all := keys.key("all", apikeys.Grantable...)
	for action, body := range map[string]string{
		"extension-install": `{"extension":"vector","plan":"` + vectorPlan + `"}`,
		"extension-on":      `{"extension":"vector","database":"shop"}`,
		"extension-off":     `{"extension":"vector","database":"shop"}`,
		"extension-load":    `{"extension":"pg_stat_statements"}`,
		"extension-update":  `{"extension":"hypopg","version":"1.4.2","targets":["shop"]}`,
	} {
		keys.expect(keys.send(keyRequest(http.MethodPost, carePath+"/"+action, all, body)), http.StatusForbidden, CodeConsoleOnly)
	}
	f.noRequest()
	for _, e := range f.srv.endpoints() {
		if e.path != extensionsPath {
			continue
		}
		live, opened := keyRequest(http.MethodGet, extensionsPath+"?live=1", "", ""), keyRequest(http.MethodGet, extensionsPath, "", "")
		if e.isUse == nil || e.isUse(live) || !e.isUse(opened) {
			t.Fatal("a page that asks again and again keeps the session alive")
		}
	}
}

// Each of the five actions becomes the request that the job knows, with the name
// of an extension and of a database and nothing else, and an entry in the audit
// log for its start and its end.
func TestExtensionActionsBecomeRequests(t *testing.T) {
	f, _ := newExtensionFixture(t)
	for _, tc := range []struct{ action, fields, audited, target, meta string }{
		{"extension-install", `"extension":"vector","plan":"` + vectorPlan + `"`, "postgres.extension.install", "vector", `"extension":"vector"`},
		{"extension-on", `"extension":"vector","database":"shop"`, "postgres.extension.on", "vector in shop", `"database":"shop","extension":"vector"`},
		{"extension-off", `"extension":"uuid-ossp","database":"blog"`, "postgres.extension.off", "uuid-ossp in blog", `"database":"blog","extension":"uuid-ossp"`},
		{"extension-load", `"extension":"pg_stat_statements"`, "postgres.extension.load", "pg_stat_statements", `"extension":"pg_stat_statements"`},
		{"extension-update", `"extension":"hypopg","version":"1.4.2","targets":["shop"]`, "postgres.extension.update", "hypopg in shop",
			`"database_count":1,"databases":"shop","extension":"hypopg","version":"1.4.2"`},
		{"extension-update", `"extension":"pg_trgm","version":"1.6","targets":["shop","blog"]`, "postgres.extension.update", "pg_trgm in 2 databases",
			`"database_count":2,"databases":"shop, blog","extension":"pg_trgm","version":"1.6"`},
	} {
		event := "admin " + tc.audited + " [" + tc.target + "] "
		before := f.audited()
		f.refused(f.call(http.MethodPost, carePath+"/"+tc.action, "{"+tc.fields+`,"owner_password":"wrong"}`), http.StatusForbidden, CodeReauthRequired)
		f.noRequest()

		raw := f.ask(tc.action, tc.fields)
		asked := f.accepted(raw)
		var sent struct {
			Extension, Database, Plan, Version string
			Targets                            []string
		}
		if err := json.Unmarshal([]byte("{"+tc.fields+"}"), &sent); err != nil {
			t.Fatal(err)
		}
		if string(asked.Action) != tc.action || asked.Extension != sent.Extension || asked.Database != sent.Database || asked.Plan != sent.Plan ||
			asked.Version != sent.Version || !slices.Equal(asked.Targets, sent.Targets) {
			t.Fatalf("%s asks for %+v", tc.action, asked)
		}
		if run := f.read().Run; run == nil || !run.Waiting || run.Extension != sent.Extension || run.Database != sent.Database || !slices.Equal(run.Targets, sent.Targets) {
			t.Fatalf("%s waiting: %+v", tc.action, run)
		}
		f.refused(f.ask("extension-load", `"extension":"pg_stat_statements"`), http.StatusConflict, CodeOperationInProgress)

		// The job takes the request.
		if err := os.Remove(f.srv.care.request); err != nil {
			t.Fatal(err)
		}
		f.jobRuns.Store(true)
		run := servercare.Run{Request: asked, StartedAt: time.Now(), Step: servercare.StepDatabase, BootID: thisBoot, Done: 3, Total: 8}
		f.say(f.srv.care.run, run)
		if got := f.read().Run; !got.Running || got.Step != servercare.StepDatabase || got.Done != 3 || got.Total != 8 || got.Extension != sent.Extension || got.Database != sent.Database {
			t.Fatalf("%s running: %+v", tc.action, got)
		}
		ended := time.Now()
		run.EndedAt, run.Step, run.Done = &ended, "", 8
		f.say(f.srv.care.run, run)
		f.jobRuns.Store(false)
		if _, open, err := f.srv.settleCare(time.Now()); open || err != nil {
			t.Fatalf("%s: %v %v", tc.action, open, err)
		}
		want := append(before, event+"failure {"+tc.meta+"}", event+"started {"+tc.meta+"}", event+"success {"+tc.meta+"}")
		if got := f.audited(); !slices.Equal(got, want) {
			t.Fatalf("%s: audit = %q, want %q", tc.action, got, want)
		}
	}
	if body := f.call(http.MethodGet, carePath, "").Body.String(); !strings.Contains(body, `"version":"1.6","extension":"pg_trgm","database":"","targets":["shop","blog"],"refused":null,`) || !strings.Contains(body, `"left_out":null,"done":8,"total":8}`) {
		t.Fatalf("%s", body)
	}

	// What the job refused is the end of it, by its name.
	asked := f.accepted(f.ask("extension-off", `"extension":"vector","database":"shop"`))
	ended := time.Now()
	f.say(f.srv.care.run, servercare.Run{Request: asked, StartedAt: ended, EndedAt: &ended, BootID: thisBoot, Failed: servercare.FailedInUse})
	if got := f.read().Run; got.Failed != servercare.FailedInUse || got.Running {
		t.Fatalf("%+v", got)
	}
	if _, open, err := f.srv.settleCare(time.Now()); open || err != nil {
		t.Fatal(open, err)
	}
	if got := f.audited(); got[len(got)-1] != `admin postgres.extension.off [vector in shop] failure {"database":"shop","extension":"vector","failed":"in_use"}` {
		t.Fatalf("audit = %q", got)
	}

	// An update that did not work everywhere says where.
	asked = f.accepted(f.ask("extension-update", `"extension":"pg_trgm","version":"1.6","targets":["shop","blog"]`))
	ended = time.Now()
	f.say(f.srv.care.run, servercare.Run{Request: asked, StartedAt: ended, EndedAt: &ended, BootID: thisBoot, Failed: servercare.FailedSome, Done: 2, Total: 2,
		Refused: []servercare.Refused{{Database: "blog", Failed: servercare.FailedStillUsed}}})
	if got := f.read().Run; got.Failed != servercare.FailedSome || !slices.Equal(got.Refused, []servercare.Refused{{Database: "blog", Failed: servercare.FailedStillUsed}}) {
		t.Fatalf("%+v", got)
	}
	if _, open, err := f.srv.settleCare(time.Now()); open || err != nil {
		t.Fatal(open, err)
	}
	if got := f.audited(); got[len(got)-1] != `admin postgres.extension.update [pg_trgm in 2 databases] failure {"database_count":2,"databases":"shop, blog","extension":"pg_trgm","failed":"some_databases","refused":"blog","version":"1.6"}` {
		t.Fatalf("audit = %q", got[len(got)-1])
	}
	if strings.Contains(strings.Join(f.audited(), "\n"), ownerPassword) {
		t.Fatal("the audit log holds the owner password")
	}
}

// A database that was made by hand or came from another server can have any name. It is
// updated with the others, and one name may never keep the others from their update.
func TestExtensionActionsTakeAnyNameOfADatabase(t *testing.T) {
	f, catalog := newExtensionFixture(t)
	older := []postgresadmin.ExtensionOn{{Name: "pg_trgm", Version: "1.5"}}
	for _, name := range []string{"my-shop", `Café "x"`, "shop\n2"} {
		catalog.Rows = append(catalog.Rows, postgresadmin.CatalogRow{Name: name, Owner: "by_hand", AllowConn: true})
		catalog.ExtensionsOn[name] = older
	}
	body, raw := f.extensions()
	if got := extensionOf(body, "pg_trgm"); !got.isOn(`Café "x" 1.5`, "blog 1.5", "my-shop 1.5", "shop 1.6") {
		t.Errorf("%+v", got)
	}
	// Nobody can ask for a change in one with a line break in its name.
	if !strings.Contains(raw, `{"name":"shop\n2","known":false,"others":[]}`) || !strings.Contains(raw, `{"name":"my-shop","known":true,"others":[]}`) {
		t.Errorf("%s", raw)
	}
	f.refused(f.ask("extension-on", `"extension":"pg_trgm","database":"shop\n2"`), http.StatusBadRequest, CodeValidationError)

	asked := f.accepted(f.ask("extension-update", `"extension":"pg_trgm","version":"1.6","targets":["blog","Café \"x\"","my-shop"]`))
	if !slices.Equal(asked.Targets, []string{"blog", `Café "x"`, "my-shop"}) {
		t.Fatalf("%q", asked.Targets)
	}
	ended := time.Now()
	f.say(f.srv.care.run, servercare.Run{Request: asked, StartedAt: ended, EndedAt: &ended, BootID: thisBoot, Done: 3, Total: 3})
	if _, open, err := f.srv.settleCare(time.Now()); open || err != nil {
		t.Fatal(open, err)
	}
	asked = f.accepted(f.ask("extension-on", `"extension":"citext","database":"my-shop"`))
	if got := f.audited(); asked.Database != "my-shop" || len(got) != 3 ||
		got[1] != `admin postgres.extension.update [pg_trgm in 3 databases] success {"database_count":3,"databases":"blog, Café \"x\", my-shop","extension":"pg_trgm","version":"1.6"}` ||
		got[2] != `admin postgres.extension.on [citext in my-shop] started {"database":"my-shop","extension":"citext"}` {
		t.Fatalf("audit = %q", got)
	}
}

// The record of an update names a database twice where it was refused.
func TestExtensionUpdateWithTheLongestNames(t *testing.T) {
	f := newCareFixture(t)
	run := servercare.Run{Request: servercare.Request{ID: vectorPlan, At: time.Now(), Action: servercare.ExtensionUpdate, Extension: "vector", Version: "1.0.0"}, StartedAt: time.Now(), BootID: thisBoot}
	for i := range servercare.MaxTargets {
		name := fmt.Sprintf("d%03d%s", i, strings.Repeat("&", 59))
		run.Targets, run.Refused = append(run.Targets, name), append(run.Refused, servercare.Refused{Database: name, Failed: servercare.FailedOwnFunctions})
	}
	if err := run.Validate(); err != nil {
		t.Fatal(err)
	}
	f.jobRuns.Store(true)
	f.say(f.srv.care.run, run)
	if got := f.read().Run; got == nil || !slices.Equal(got.Targets, run.Targets) || !slices.Equal(got.Refused, run.Refused) || f.log.Len() > 0 {
		t.Fatalf("%+v; log %s", got, f.log.String())
	}
}

// The audit log takes only so much text, and an event that does not fit would be lost.
func TestExtensionUpdateNamesOnlyAsManyDatabasesAsFit(t *testing.T) {
	names := []string{}
	for i := range servercare.MaxTargets {
		names = append(names, fmt.Sprintf("d%03d%s", i, strings.Repeat("x", 59)))
	}
	if got := listedNames(names); len(got) > 1024 || !strings.HasPrefix(got, names[0]+", "+names[1]+", ") || !strings.HasSuffix(got, ", …") {
		t.Errorf("%d characters: %s", len(got), got)
	}
	if got := listedNames(names[:3]); got != strings.Join(names[:3], ", ") || listedNames(nil) != "" {
		t.Errorf("%s", got)
	}
}

// The version of the package that waits is what tells the owner whether an extension is
// the newest one for this PostgreSQL.
func TestPostgresExtensionsShowsTheUpdateThatWaits(t *testing.T) {
	f, catalog := newExtensionFixture(t)
	state := extensionState()
	state.Packages = []servercare.Package{{Name: "postgresql-19", From: "19.0-1", To: "19.1-1"}, {Name: "postgresql-19-hypopg", From: "1.4.2-1", To: "1.4.6-1"},
		{Name: "postgresql-19-pgvector", From: "", To: "0.8.2-1"}, {Name: "postgresql-18-ip4r", From: "2.4-1", To: "2.5-1"}, {Name: "ip4r_19", From: "2.4-1", To: "2.5-1"}}
	state.HeldBack = []string{"Redis", "postgresql-19-postgis-3"}
	catalog.Offered["postgis"] = "3.7.0"
	f.say(f.srv.care.state, state)
	want := func(name, update string) {
		t.Helper()
		body, _ := f.extensions()
		got := ""
		if found := extensionOf(body, name).Update; found != nil && found.Held {
			got = "held"
		} else if found != nil {
			got = found.Version
		}
		if got != update {
			t.Errorf("%s: %q", name, got)
		}
	}
	want("hypopg", "1.4.6-1")
	want("pg_trgm", "") // it comes with PostgreSQL
	want("vector", "")  // it is not installed, and package says what would be
	want("ip4r", "")    // a package for another PostgreSQL, and one of another system
	want("postgis", "held")
	f.srv.system = hostsystem.RHEL
	want("ip4r", "2.5-1")
	// The same version, only built anew. ip4r says 2.4 of itself in a package 2.4.3, so the
	// page cannot tell from the version alone.
	state.Packages = []servercare.Package{{Name: "postgresql-19-hypopg", From: "1.4.2-1.pgdg13+1", To: "1.4.2-2.pgdg13+1"}, {Name: "postgresql-19-ip4r", From: "2.4.3-1", To: "2.4.3-2"},
		{Name: "ip4r_19", From: "2.4.3-1PGDG.rhel9", To: "2.4.4-1PGDG.rhel9"}, {Name: "postgis36_19", From: "1:3.7.0-1PGDG.rhel9", To: "3.7.0-2PGDG.rhel9"}}
	state.HeldBack = nil
	f.say(f.srv.care.state, state)
	want("hypopg", "")
	want("ip4r", "2.4.4-1PGDG.rhel9")
	want("postgis", "")
	f.srv.system = hostsystem.Debian
	want("ip4r", "")
	state.Packages = []servercare.Package{{Name: "postgresql-19-hypopg", From: "1.4.2-1", To: "1.4.6-1"}}
	f.say(f.srv.care.state, state)
	// Without an answer of PostgreSQL, the look knows whether it is installed.
	catalog.Err = errors.New("connection refused")
	want("hypopg", "1.4.6-1")
}

// What the console knows itself, it refuses before it asks for the password.
func TestExtensionActionsTheConsoleRefuses(t *testing.T) {
	f, catalog := newExtensionFixture(t)
	const plan = `"plan":"` + vectorPlan + `"`
	wrong := func(action, fields string) apiError {
		t.Helper()
		rec := f.call(http.MethodPost, carePath+"/"+action, "{"+fields+`,"owner_password":"wrong"}`)
		return errorOf(t, rec)
	}
	for _, tc := range []struct {
		action, fields string
		status         int
		code, message  string
	}{
		// Not the installation that the owner saw, or none that the look found.
		{"extension-install", `"extension":"vector","plan":"ffffffffffffffffffffffffffffffff"`, 409, CodeConflict, extensionChanged},
		{"extension-install", `"extension":"postgis",` + plan, 409, CodeConflict, extensionChanged},
		{"extension-install", `"extension":"hypopg",` + plan, 409, CodeConflict, extensionChanged},
		{"extension-install", `"extension":"ip4r",` + plan, 409, CodeConflict, extensionChanged},
		// Only project databases.
		{"extension-on", `"extension":"vector","database":"nowhere"`, 409, CodeConflict, extensionNoProject},
		{"extension-off", `"extension":"vector","database":"of_root"`, 409, CodeConflict, extensionNoProject},
		{"extension-on", `"extension":"vector","database":"postgres"`, 403, CodeProtectedResource, "This PostgreSQL name is protected"},
		{"extension-off", `"extension":"vector","database":"database_console_vault"`, 403, CodeProtectedResource, "This PostgreSQL name is protected"},
		{"extension-update", `"extension":"hypopg","version":"1.4.2","targets":["shop","database_console_vault"]`, 403, CodeProtectedResource, "This PostgreSQL name is protected"},
		{"extension-update", `"extension":"hypopg","version":"1.4.2","targets":["shop","of_root"]`, 409, CodeConflict, extensionNoProject},
		// Another version than the one that the owner saw, and one whose files are gone.
		{"extension-update", `"extension":"hypopg","version":"1.4.1","targets":["shop"]`, 409, CodeConflict, extensionVersion},
		{"extension-update", `"extension":"postgis","version":"3.7.1","targets":["shop"]`, 409, CodeConflict, extensionVersion},
	} {
		rec := f.ask(tc.action, tc.fields)
		if got := errorOf(t, rec); rec.Code != tc.status || got.Code != tc.code || got.Message != tc.message {
			t.Errorf("%s {%s}: %d %s", tc.action, tc.fields, rec.Code, rec.Body)
		}
		if got := wrong(tc.action, tc.fields); got.Code != tc.code {
			t.Errorf("%s {%s} asked for the password first: %+v", tc.action, tc.fields, got)
		}
	}

	// Somebody set by hand what PostgreSQL loads at its start.
	state := extensionState()
	state.Preload = servercare.PreloadElsewhere
	f.say(f.srv.care.state, state)
	const load = `"extension":"pg_stat_statements"`
	if got := f.refused(f.ask("extension-load", load), http.StatusConflict, CodeConflict); got.Message != extensionElsewhere {
		t.Errorf("%+v", got)
	}
	if got := wrong("extension-load", load); got.Code != CodeConflict {
		t.Errorf("it asked for the password first: %+v", got)
	}

	// PostgreSQL does not answer, so nobody knows whose the database is.
	catalog.Err = errors.New("connection refused")
	const on = `"extension":"vector","database":"shop"`
	if got := f.refused(f.ask("extension-on", on), http.StatusServiceUnavailable, CodeDependencyUnavailable); got.Message != "PostgreSQL is unavailable" {
		t.Errorf("%+v", got)
	}
	if got := wrong("extension-off", on); got.Code != CodeDependencyUnavailable {
		t.Errorf("it asked for the password first: %+v", got)
	}
	const update = `"extension":"hypopg","version":"1.4.2","targets":["shop"]`
	if got := wrong("extension-update", update); got.Code != CodeDependencyUnavailable {
		t.Errorf("it asked for the password first: %+v", got)
	}
	catalog.Err, catalog.OfferedErr = nil, errors.New("canceling statement")
	if got := wrong("extension-update", update); got.Code != CodeDependencyUnavailable {
		t.Errorf("nobody knows what PostgreSQL offers: %+v", got)
	}
	catalog.OfferedErr = nil

	// Without the job nothing can be asked for.
	if err := os.Remove(f.srv.care.unitFile); err != nil {
		t.Fatal(err)
	}
	f.refused(f.ask("extension-on", on), http.StatusServiceUnavailable, CodeDependencyUnavailable)
	f.noRequest()
	if got := f.audited(); len(got) != 0 {
		t.Fatalf("audit = %q", got)
	}
}

// The look says that an extension is not installed, but root installed it by hand
// since. Turning it on is the job's to decide: what PostgreSQL offers counts.
func TestExtensionCanBeTurnedOnWhateverTheLookSays(t *testing.T) {
	f, _ := newExtensionFixture(t)
	for _, state := range []*servercare.State{nil, {At: time.Now(), By: "1.0.0", Plan: carePlan, Release: servercare.Release{Installed: "1.0.0"}}} {
		if state == nil {
			if err := os.Remove(f.srv.care.state); err != nil {
				t.Fatal(err)
			}
		} else {
			f.say(f.srv.care.state, state)
		}
		asked := f.accepted(f.ask("extension-on", `"extension":"postgis","database":"shop"`))
		ended := time.Now()
		f.say(f.srv.care.run, servercare.Run{Request: asked, StartedAt: ended, EndedAt: &ended, BootID: thisBoot, Failed: servercare.FailedNotInstalled})
		if _, open, err := f.srv.settleCare(time.Now()); open || err != nil {
			t.Fatal(open, err)
		}
		f.accepted(f.ask("extension-load", `"extension":"pg_stat_statements"`))
		f.say(f.srv.care.run, servercare.Run{Request: f.waiting(), StartedAt: ended, EndedAt: &ended, BootID: thisBoot, Failed: servercare.FailedUnsupported})
		if _, open, err := f.srv.settleCare(time.Now()); open || err != nil {
			t.Fatal(open, err)
		}
	}
}
