package backupops

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/SSujitX/redgres/internal/apikeys"
	"github.com/SSujitX/redgres/internal/audit"
	"github.com/SSujitX/redgres/internal/auth"
	"github.com/SSujitX/redgres/internal/backup"
	"github.com/SSujitX/redgres/internal/backupfile"
	"github.com/SSujitX/redgres/internal/backupwork"
	"github.com/SSujitX/redgres/internal/database"
	"github.com/SSujitX/redgres/internal/postgresadmin"
	"github.com/SSujitX/redgres/internal/secrets"
	"github.com/SSujitX/redgres/migrations"
)

// A restore of everything needs two servers. Each is a machine as the other tests of a
// restore need it, with PostgreSQL and with Docker, and both see the folder
// REDGRES_TEST_EVERYTHING. TestLiveOldServerMakesFiles runs on the old one and leaves
// files there. The other tests take them on the new one (docs/TESTING.md).
const (
	filePassword = "correct horse battery"
	liveState    = "/var/lib/redgres/redgres.sqlite"
	newVaultKey  = "the key of the new server, which is another one\n"
	oldOwnerName = "alice"
)

func everythingFolder(t *testing.T) string {
	t.Helper()
	requireRestoreHost(t)
	requireDocker(t)
	folder := os.Getenv("REDGRES_TEST_EVERYTHING")
	if folder == "" {
		t.Skip("REDGRES_TEST_EVERYTHING is not set")
	}
	return folder
}

// oldServer is what a file has to bring back.
type oldServer struct {
	Inventory backupwork.Inventory
	Content   map[string]string            // of each database
	Logins    map[string]map[string]string // for each database, who comes in with what
	Digest    string                       // of Redis
	Users     map[string]string            // of Redis, with their passwords
	Events    []string                     // of the log, the newest first
}

func noError(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func TestLiveOldServerMakesFiles(t *testing.T) {
	folder := everythingFolder(t)
	image := cmp.Or(os.Getenv("REDGRES_TEST_OLD_REDIS"), redis82)
	noError(t, os.MkdirAll(folder, 0o755))
	h := liveRestore(t)
	h.sql(vaultDatabase, `DROP TABLE IF EXISTS public.redis_credentials; SET ROLE redgres_admin; CREATE TABLE public.redis_credentials (username text PRIMARY KEY, encrypted_password text NOT NULL, updated_at timestamptz NOT NULL)`)
	live := newLiveRedis(t, image)
	live.do("SET v old", "SELECT 3", "SET other database", "XADD stream 1-1 a 1", "XGROUP CREATE stream workers 0", "XREADGROUP GROUP workers w1 COUNT 1 STREAMS stream >",
		"ACL SETUSER shop on >secret ~shop:* &shop:* resetchannels -@all +get +set", "ACL SETUSER queue on >other ~queue:* resetchannels -@all +xadd +xlen", "ACL SETUSER by_hand on >x ~* &* +@all", "ACL SAVE")
	for name, password := range map[string]string{"shop": "secret", "queue": "other"} {
		token, err := secrets.Encrypt(h.vaultKey, []byte(password))
		noError(t, err)
		h.sql(vaultDatabase, `INSERT INTO public.redis_credentials VALUES (`+literal(name)+`, `+literal(token)+`, now())`)
	}
	old := oldServer{Content: map[string]string{}, Users: map[string]string{"shop": "secret", "queue": "other"}, Logins: map[string]map[string]string{}}

	const odd, oddRole, oddPassword = `Café "x"`, `app 'odd'`, `p"w \ ü %s`
	h.project(odd, oddRole, oddPassword)
	h.project("crm_archive", "app_crm", "")
	h.sql("postgres", `ALTER ROLE shop_readonly PASSWORD 'made by hand'`)
	h.sql("crm", `SET ROLE app_crm; CREATE TABLE t (v text); INSERT INTO t VALUES ('crm')`)
	h.sql(odd, `CREATE EXTENSION pageinspect; SET ROLE `+ident(oddRole)+`; CREATE TABLE "T a" (v text); INSERT INTO "T a" VALUES ('odd'); ALTER TABLE "T a" ENABLE ROW LEVEL SECURITY; GRANT SELECT ON "T a" TO shop_reporting`)
	h.sql("postgres", `SET ROLE redgres_admin; GRANT app_crm TO shop_reporting WITH INHERIT FALSE; GRANT `+ident(oddRole)+` TO app_crm; GRANT shop_readonly TO `+ident(oddRole)+` WITH SET FALSE;
		ALTER ROLE app_crm SET work_mem = '6MB'; ALTER ROLE app_crm VALID UNTIL '2031-01-02 03:04:05+00'; ALTER DATABASE crm SET timezone = 'Asia/Dhaka'; ALTER DATABASE crm CONNECTION LIMIT 7`)
	old.Logins["crm"] = map[string]string{"app_crm": "crm-pass"}
	old.Logins["crm_archive"] = map[string]string{"app_crm": "crm-pass"}
	old.Logins[odd] = map[string]string{oddRole: oddPassword}

	path, db := controlState(t, oldOwnerName)
	owner, err := auth.GetOwner(db)
	noError(t, err)
	_, err = auth.CreateSession(db, owner.ID, time.Hour, time.Hour, time.Now())
	noError(t, err)
	noError(t, apikeys.Store{DB: db}.Ensure())
	tx, err := db.Begin()
	noError(t, err)
	_, _, err = apikeys.CreateTx(tx, "old key", []string{apikeys.Always}, 30, time.Now())
	noError(t, errors.Join(err, tx.Commit()))
	noError(t, audit.Store{DB: db}.Record(oldOwnerName, "owner.login", oldOwnerName, "success", "of the old server", "203.0.113.7", map[string]any{"username": oldOwnerName}))
	must(t, db, `INSERT INTO domain_deployment VALUES (1, '{"hostname":"old.example"}', 'x')`, `INSERT INTO login_attempts (username, client_ip, succeeded, attempted_at) VALUES ('x', 'x', 0, 'x')`)
	old.Events = eventsOf(t, path)

	h.fileOf(folder, "small", old, live, savedState(t, db))
	h.shop()
	// Only a superuser can set app.min, so it does not come along, and rows that depend on
	// it cannot either.
	h.sql("shop", `DROP TABLE needs_setting`)
	h.sql("postgres", `GRANT shop_reporting TO app_shop; GRANT app_crm TO app_shop`)
	old.Logins["shop"] = map[string]string{"app_shop": "shop-pass"}
	live.fillAll()
	h.fileOf(folder, "all", old, live, savedState(t, db))
}

func eventsOf(t *testing.T, path string) (events []string) {
	t.Helper()
	db, err := database.Open(path)
	noError(t, err)
	defer db.Close()
	page, err := audit.Store{DB: db}.List(t.Context(), 0, 50)
	noError(t, err)
	for _, e := range page.Events {
		events = append(events, fmt.Sprintf("%s %s %s %s %s %s", e.CreatedAt, e.Actor, e.Action, e.Target, e.RequestID, e.ClientIP))
	}
	return events
}

// fileOf backs everything up and locks it, as a download does.
func (h *liveHost) fileOf(folder, name string, old oldServer, live *liveRedis, state []byte) {
	h.t.Helper()
	for database := range old.Logins {
		old.Content[database] = h.content(database)
	}
	old.Digest = live.digest()
	set := filepath.Join(liveCatalog, setsName, h.backup(true))
	h.t.Cleanup(func() { _ = os.RemoveAll(set) })
	raw, err := os.ReadFile(filepath.Join(set, backupwork.InventoryName))
	noError(h.t, err)
	in, err := backupwork.ReadInventory(bytes.NewReader(raw))
	noError(h.t, err)
	in.Server, in.Redgres, in.Redis = "old.example", "1.4.0", live.version()
	keys, err := live.countKeys(h.t.Context())
	noError(h.t, err)
	in.Vault = append(in.Vault, h.savedOfRedis()...)
	in.RedisData = backupwork.RedisData{Keys: keys, Users: len(old.Users)}
	old.Inventory = *in
	raw, err = json.Marshal(in)
	noError(h.t, err)

	dump := live.dumpTo(filepath.Join(h.t.TempDir(), "dump"))
	rdb, err := io.ReadAll(dump)
	noError(h.t, err)
	key, err := os.ReadFile(vaultKeyFile)
	noError(h.t, err)
	files := map[string][]byte{backupwork.InventoryName: raw, redisDumpName: rdb, redisUsersName: []byte(live.do("ACL LIST") + "\n"), stateName: state, backupwork.VaultKeyName: key}
	c := backupwork.Contents{Kind: backupwork.ContentsKind, Version: 1, Backup: filepath.Base(set), MadeAt: backupAt, Tested: "passed"}
	for _, name := range slices.Sorted(maps.Keys(files)) {
		sum := sha256.Sum256(files[name])
		c.Files = append(c.Files, backupwork.File{Name: name, Bytes: int64(len(files[name])), SHA256: hex.EncodeToString(sum[:])})
	}
	manifest, err := backup.ParseManifest(set, manifestName)
	noError(h.t, err)
	for _, a := range manifest.Artifacts {
		if a.Kind == backup.ArtifactKindPostgresDatabase {
			c.Files = append(c.Files, backupwork.File{Name: a.Path, Bytes: a.SizeBytes, SHA256: a.SHA256, Database: a.Name, Verified: true})
		}
	}
	var locked bytes.Buffer
	noError(h.t, backupfile.Write(h.t.Context(), &locked, filePassword, backupfile.Source{Contents: c, Open: func(name string) (io.ReadCloser, error) {
		if raw, ok := files[name]; ok {
			return io.NopCloser(bytes.NewReader(raw)), nil
		}
		return os.Open(filepath.Join(set, name))
	}}))
	facts, err := json.MarshalIndent(old, "", " ")
	noError(h.t, err)
	noError(h.t, errors.Join(os.WriteFile(filepath.Join(folder, name+".age"), locked.Bytes(), 0o600), os.WriteFile(filepath.Join(folder, name+".json"), facts, 0o600)))
	h.t.Logf("%s: %d bytes, %d databases", name, locked.Len(), len(in.Databases))
}

func (l *liveRedis) version() string {
	l.t.Helper()
	version, _, err := l.settings(l.t.Context())
	noError(l.t, err)
	return version
}

// newServer is an empty server that takes one of the files.
type newServer struct {
	*liveHost
	image    string // of its Redis
	live     *liveRedis
	old      oldServer
	contents backupwork.Contents
	files    string // unlocked, to begin again from
	state    map[string]string
}

// noteOfStarts gets a line at each start of the console, with the key that it reads.
const noteOfStarts = "/run/redgres-test-starts"

// useNewServer has this process work on the Redis whose files are in dir.
func useNewServer(dir string) {
	useRedisFiles(dir)
	againWait = 100 * time.Millisecond
	restartConsole = func(context.Context) error {
		key, err := os.ReadFile(vaultKeyFile)
		if err != nil {
			return err
		}
		file, err := os.OpenFile(noteOfStarts, os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o600)
		if err != nil {
			return err
		}
		_, err = file.Write(bytes.ReplaceAll(append(key, '\n'), []byte("\n\n"), []byte("\n")))
		return errors.Join(err, file.Close())
	}
}

// liveNewServer makes the server empty and unlocks a file, as the command does.
func liveNewServer(t *testing.T, name, image string) *newServer {
	t.Helper()
	folder := everythingFolder(t)
	oldRestart := restartConsole
	oldKey, err := os.ReadFile(vaultKeyFile)
	noError(t, err)
	n := &newServer{liveHost: liveRestore(t), image: image, files: t.TempDir()}
	n.newRedis()
	t.Cleanup(func() {
		restartConsole = oldRestart
		n := n.liveHost.in(t)
		n.clean()
		noError(t, os.WriteFile(vaultKeyFile, oldKey, 0o600))
		_ = os.Remove(noteOfStarts)
		removeState()
	})
	n.cfg.SQLitePath = liveState

	raw, err := os.ReadFile(filepath.Join(folder, name+".json"))
	noError(t, err)
	noError(t, json.Unmarshal(raw, &n.old))
	locked, err := os.Open(filepath.Join(folder, name+".age"))
	noError(t, err)
	defer locked.Close()
	info, err := locked.Stat()
	noError(t, err)
	reader, err := backupfile.Open(locked, info.Size(), filePassword)
	noError(t, err)
	n.contents = reader.Contents()
	dir, err := os.OpenRoot(n.files)
	noError(t, err)
	defer dir.Close()
	noError(t, reader.Extract(t.Context(), dir, nil))
	n.begin()
	return n
}

func (n *newServer) newRedis() {
	n.t.Helper()
	n.live = newComposedRedis(n.t, n.image)
	n.redis, n.cfg.RedisAdminURLFile = n.live.container, n.live.cfg.RedisAdminURLFile
	n.t.Setenv("REDGRES_TEST_NEW_SERVER", filepath.Dir(redisComposeFile)) // for process
	useNewServer(filepath.Dir(redisComposeFile))
}

func removeState() {
	for _, end := range []string{"", "-wal", "-shm", "-journal"} {
		_ = os.Remove(liveState + end)
	}
}

// begin makes the server as empty as the installer leaves it, with the unlocked files.
func (n *newServer) begin() {
	n.t.Helper()
	n.clean()
	n.sql(vaultDatabase, `DROP TABLE IF EXISTS public.redis_credentials; SET ROLE redgres_admin; CREATE TABLE public.project_credentials (role_name text PRIMARY KEY, encrypted_password text NOT NULL, updated_at timestamptz NOT NULL)`)
	noError(n.t, os.WriteFile(vaultKeyFile, []byte(newVaultKey), 0o600))
	if _, series, err := n.live.running(n.t.Context()); err != nil || !strings.HasPrefix(n.image, "redis:"+series+".") {
		n.live.docker(nil, "rm", "-f", n.live.container) // the one before became newer
		n.newRedis()
	}
	n.live.do("FLUSHALL", "FUNCTION FLUSH")
	for _, user := range strings.Fields(n.live.do("ACL USERS")) {
		if user != "default" {
			n.live.do("ACL DELUSER " + user)
		}
	}
	n.live.do("ACL SAVE")
	_ = os.Remove(noteOfStarts)
	removeState()
	db, err := database.Open(liveState)
	noError(n.t, err)
	defer func() { noError(n.t, errors.Join(db.Close(), os.Chown(liveState, n.app.uid, n.app.gid))) }()
	noError(n.t, database.Migrate(db, migrations.FS))
	noError(n.t, auth.EnsureSetupLink(db))
	noError(n.t, auth.StoreSetupLink(db, auth.HashToken("x"), time.Now()))
	n.state = stateRows(n.t, db)
	noError(n.t, os.MkdirAll(backupwork.EverythingDir, 0o700))
	noError(n.t, os.Chmod(backupwork.Dir, 0o755))
	n.unlock()
}

// unlock puts the unlocked files where the command puts them.
func (n *newServer) unlock() {
	n.t.Helper()
	noError(n.t, os.RemoveAll(backupwork.FilesDir))
	noError(n.t, os.MkdirAll(backupwork.FilesDir, 0o700))
	entries, err := os.ReadDir(n.files)
	noError(n.t, err)
	for _, entry := range entries {
		raw, err := os.ReadFile(filepath.Join(n.files, entry.Name()))
		noError(n.t, err)
		noError(n.t, os.WriteFile(filepath.Join(backupwork.FilesDir, entry.Name()), raw, 0o600))
	}
}

// stateRows is what each table of a control state holds.
func stateRows(t *testing.T, db *sql.DB) map[string]string {
	t.Helper()
	tables, err := db.Query(`SELECT name FROM sqlite_schema WHERE type = 'table' AND name NOT LIKE 'sqlite_%'`)
	noError(t, err)
	defer tables.Close()
	var names []string
	for tables.Next() {
		var name string
		noError(t, tables.Scan(&name))
		names = append(names, name)
	}
	noError(t, tables.Err())
	out := map[string]string{}
	for _, name := range names {
		rows, err := db.Query(`SELECT * FROM ` + ident(name))
		noError(t, err)
		columns, err := rows.Columns()
		noError(t, err)
		for rows.Next() {
			row, into := make([]any, len(columns)), make([]any, len(columns))
			for i := range row {
				into[i] = &row[i]
			}
			noError(t, rows.Scan(into...))
			out[name] += fmt.Sprintln(row...)
		}
		noError(t, errors.Join(rows.Err(), rows.Close()))
	}
	return out
}

func (n *newServer) job() *restoreJob {
	n.t.Helper()
	j, err := n.liveHost.job(slog.New(slog.NewTextHandler(testWriter{n.t}, nil)))
	noError(n.t, err)
	return j
}

// plan is what the command shows for a restore of everything.
func (n *newServer) plan() backupwork.Plan { n.t.Helper(); return n.planFor(false) }

func (n *newServer) planFor(single bool) backupwork.Plan {
	n.t.Helper()
	p, err := n.job().plan(n.t.Context(), single)
	noError(n.t, err)
	p.close()
	return p.Plan
}

// order says yes to everything that the plan asks, as root would.
func (n *newServer) order(change func(*backupwork.Order)) backupwork.Order {
	n.t.Helper()
	o := backupwork.Order{ID: randomID(), At: time.Now().UTC(), Backup: n.contents.Backup, Extensions: []string{"pageinspect", "postgres_fdw"}}
	if files, _, err := openFiles(); err == nil {
		defer files.close()
		said, err := n.job().lookAtState(n.t.Context(), files)
		noError(n.t, err)
		if o.Owner = said.OldOwner; o.Owner != nil {
			noError(n.t, auth.Verify(o.Owner.Hash, statePassword))
		}
	}
	if change != nil {
		change(&o)
	}
	raw, err := json.Marshal(o)
	noError(n.t, err)
	noError(n.t, os.WriteFile(backupwork.OrderFile, raw, 0o600))
	return o
}

// run gives an order and has the job do it.
func (n *newServer) run(change func(*backupwork.Order)) backupwork.RestoreRun {
	n.t.Helper()
	order := n.order(change)
	noError(n.t, n.job().serve(n.t.Context()))
	return n.ended(order)
}

// ended is the run of an order that is over.
func (n *newServer) ended(order backupwork.Order) backupwork.RestoreRun {
	n.t.Helper()
	run := n.lastRun()
	if run.ID != order.ID || run.EndedAt == nil || run.What != backupwork.WhatEverything || run.Step != "" || run.Name != "" {
		n.t.Fatalf("the run is %+v", run)
	}
	for _, path := range []string{backupwork.OrderFile, backupwork.StopOrderFile} {
		if _, err := os.Lstat(path); !errors.Is(err, fs.ErrNotExist) {
			n.t.Fatalf("%s is still there (%v)", path, err)
		}
	}
	raw, err := os.ReadFile(filepath.Join(backupwork.EverythingDir, noteName))
	noError(n.t, err)
	for _, secret := range []string{"argon2", "gAAAA", `"before"`} {
		if bytes.Contains(raw, []byte(secret)) {
			n.t.Fatalf("the record still holds %s", secret)
		}
	}
	n.nothingLeft()
	return run
}

// movedSays checks what the console is told about all orders together: how each database
// came, and when all of it ended.
func (n *newServer) movedSays(whole, last backupwork.RestoreRun, databases []backupwork.Outcome) {
	n.t.Helper()
	info, err := os.Stat(backupwork.MovedFile)
	noError(n.t, err)
	if info.Mode().Perm() != 0o644 {
		n.t.Errorf("%s has the mode %v", backupwork.MovedFile, info.Mode())
	}
	var got backupwork.Moved
	noError(n.t, json.Unmarshal(readFile(n.t, backupwork.MovedFile), &got))
	want := backupwork.Moved{Backup: whole.Backup, BackupAt: whole.BackupAt, EndedAt: *whole.EndedAt, FilesUntil: last.EndedAt.Add(backupwork.EverythingLife), Databases: databases, Parts: whole.Parts, LeftOut: got.LeftOut, LeftCount: got.LeftCount}
	same(n.t, "what is told about the move", asText(got), asText(want))
	for _, left := range whole.LeftOut {
		if !slices.Contains(got.LeftOut, left) {
			n.t.Errorf("%+v is not told", left)
		}
	}
}

// everythingBack compares this server with the old one.
func (n *newServer) everythingBack(run backupwork.RestoreRun, order backupwork.Order) {
	t := n.t
	t.Helper()
	wantRun(t, run, "")
	for _, one := range run.Databases {
		if one.Failed != "" || one.NewPassword {
			t.Fatalf("%q came back as %+v", one.Name, one)
		}
	}
	if len(run.Parts) > 0 {
		t.Errorf("not all came along: %+v", run.Parts)
	}
	n.movedSays(run, run, run.Databases)
	in := n.inventory()
	for _, d := range n.old.Inventory.Databases {
		i := slices.IndexFunc(in.Databases, func(new backupwork.Database) bool { return new.Name == d.Name })
		if i < 0 {
			t.Fatalf("%q is missing", d.Name)
		}
		same(t, "content of "+d.Name, withoutWords(n.content(d.Name)), withoutWords(n.old.Content[d.Name]))
		here, there := plainOf(in.Databases[i]), ofAProject(plainOf(d))
		if in.PostgreSQL/10000 != n.old.Inventory.PostgreSQL/10000 { // each has its own versions of them
			for i := range min(len(here.Extensions), len(there.Extensions)) {
				here.Extensions[i].Version, there.Extensions[i].Version = "", ""
			}
		}
		same(t, "properties of "+d.Name, asText(here), asText(there))
		for role, password := range n.old.Logins[d.Name] {
			if got, err := n.as(role, password, d.Name, "6432", `SELECT current_user`); err != nil || got != role {
				t.Errorf("%s in %s through PgBouncer: %q %v", role, d.Name, got, err)
			}
		}
	}
	same(t, "roles", rolesOf(in), rolesOf(&n.old.Inventory))
	n.vaultOpens(in)

	if got := n.live.digest(); got != n.old.Digest {
		t.Errorf("Redis holds something else: %s instead of %s", got, n.old.Digest)
	}
	if got := n.live.do("ACL USERS"); got != "default\nqueue\nshop" {
		t.Errorf("the users of Redis are %q", got)
	}
	for user, password := range n.old.Users {
		if got := n.live.do("AUTH " + user + " " + password); got != "OK" {
			t.Errorf("the user %s of Redis: %s", user, got)
		}
	}
	if got := strings.Replace(n.live.files(), "dump.rdb ", "", 1); got != "appendonlydir users.acl" {
		t.Errorf("files of Redis: %s", got)
	}
	if !slices.Contains(run.LeftOut, backupwork.Left{Kind: "REDIS USER", Name: "by_hand"}) || run.Keys == 0 {
		t.Errorf("the run says %+v", run)
	}
	n.stateHas(order, len(run.Databases))
	if _, err := os.Lstat(backupwork.FilesDir); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the unlocked files are still there: %v", err)
	}
	// The console began again with the key of the old server, and with no other one.
	starts, err := os.ReadFile(noteOfStarts)
	key, err2 := os.ReadFile(vaultKeyFile)
	if err = errors.Join(err, err2); err != nil || !strings.HasSuffix(string(starts), strings.TrimSpace(string(key))+"\n") {
		t.Errorf("the console started with %q (%v)", starts, err)
	}
	if info, err := os.Stat(vaultKeyFile); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("the key: %v, %v", info, err)
	}
}

// withoutWords leaves out a view that cannot be filled without the settings of its
// database.
func withoutWords(content string) string {
	lines := strings.Split(content, "\n")
	return strings.Join(slices.DeleteFunc(lines, func(line string) bool { return strings.HasPrefix(line, "public.mv_words|") }), "\n")
}

func asText(value any) string {
	raw, _ := json.MarshalIndent(value, "", " ")
	return string(raw)
}

func rolesOf(in *backupwork.Inventory) string {
	return asText(slices.SortedFunc(slices.Values(in.Roles), func(a, b backupwork.Role) int { return strings.Compare(a.Name, b.Name) }))
}

// plainOf leaves out where a dump lies and how large everything is on the disk.
func plainOf(d backupwork.Database) backupwork.Database {
	d.File, d.Bytes = "", 0
	d.Extensions = slices.Clone(d.Extensions)
	slices.SortFunc(d.Extensions, func(a, b backupwork.Extension) int { return strings.Compare(a.Name, b.Name) })
	return d
}

// ofAProject leaves out what a superuser gave a database by hand. A file cannot ask for
// that.
func ofAProject(d backupwork.Database) backupwork.Database {
	d.Settings = slices.Clone(d.Settings)
	for i, settings := range d.Settings {
		d.Settings[i].Values = slices.DeleteFunc(slices.Clone(settings.Values), func(value string) bool {
			return strings.HasPrefix(value, "app.min=") || strings.HasPrefix(value, "log_min_duration_statement=")
		})
	}
	for i, x := range d.Extensions {
		d.Extensions[i].Grants = slices.DeleteFunc(slices.Clone(x.Grants), func(g backupwork.ObjectGrant) bool { return g.Kind == "FUNCTION" })
	}
	return d
}

// inventory is what a backup of this server would say.
func (n *newServer) inventory() *backupwork.Inventory {
	n.t.Helper()
	set := filepath.Join(liveCatalog, setsName, n.backup(true))
	defer os.RemoveAll(set)
	raw, err := os.ReadFile(filepath.Join(set, backupwork.InventoryName))
	noError(n.t, err)
	in, err := backupwork.ReadInventory(bytes.NewReader(raw))
	noError(n.t, err)
	in.Vault = append(in.Vault, n.savedOfRedis()...)
	return in
}

// savedOfRedis is what the inventory of a real backup has, which looks at Redis as well.
func (h *liveHost) savedOfRedis() (rows []backupwork.Saved) {
	h.t.Helper()
	for line := range strings.Lines(h.sql(vaultDatabase, `SELECT username || ' ' || encrypted_password FROM public.redis_credentials ORDER BY username`)) {
		name, password, _ := strings.Cut(strings.TrimSpace(line), " ")
		rows = append(rows, backupwork.Saved{Kind: savedRedis, Name: name, Password: password})
	}
	return rows
}

// vaultOpens reveals every saved password with the key that the console has now.
func (n *newServer) vaultOpens(in *backupwork.Inventory) {
	n.t.Helper()
	raw, err := os.ReadFile(vaultKeyFile)
	noError(n.t, err)
	want := maps.Clone(n.old.Users)
	for _, logins := range n.old.Logins {
		maps.Copy(want, logins)
	}
	got := map[string]string{}
	for _, row := range in.Vault {
		plain, err := secrets.Decrypt(vaultKeyOf(raw), row.Password)
		if err != nil {
			n.t.Errorf("the saved password of %s cannot be read: %v", row.Name, err)
		}
		got[row.Name] = string(plain)
	}
	if !maps.Equal(got, want) {
		n.t.Errorf("the vault holds %q instead of %q", got, want)
	}
}

// stateHas checks that the account and the log came along, and nothing else.
func (n *newServer) stateHas(order backupwork.Order, databases int) {
	t := n.t
	t.Helper()
	events := eventsOf(t, liveState)
	if len(events) < 2 || !strings.HasSuffix(events[0], fmt.Sprintf("owner.create %s %s ", oldOwnerName, order.ID)) || !strings.Contains(events[1], restoreEvent+" old.example "+order.ID) {
		t.Errorf("the log begins with %q", events[:min(3, len(events))])
	}
	if got := events[min(2, len(events)):]; !slices.Equal(got, n.old.Events) {
		t.Errorf("the log of the old server is %q instead of %q", got, n.old.Events)
	}
	db, err := database.Open(liveState)
	noError(t, err)
	defer db.Close()
	owner, err := auth.GetOwner(db)
	noError(t, err)
	if owner.Username != oldOwnerName || auth.Verify(string(owner.PasswordHash), statePassword) != nil {
		t.Errorf("the account is %q", owner.Username)
	}
	var meta string
	noError(t, db.QueryRow(`SELECT metadata FROM audit_events WHERE action = ?`, restoreEvent).Scan(&meta))
	if !strings.Contains(meta, `"databases":`+strconv.Itoa(databases)) {
		t.Errorf("the event says %s", meta)
	}
	now := stateRows(t, db)
	want := maps.Clone(n.state)
	for _, table := range []string{"owners", "audit_events", "setup_link"} {
		delete(now, table)
		delete(want, table)
	}
	if !maps.Equal(now, want) {
		t.Errorf("something else changed in the control state: %v instead of %v", now, want)
	}
}

// emptyAgain checks that a restore that was given up left nothing behind.
func (n *newServer) emptyAgain(where string) {
	t := n.t
	t.Helper()
	if got := n.sql("postgres", `SELECT string_agg(datname, ' ') FROM pg_database WHERE datname !~ '^template'`); got != "postgres "+vaultDatabase {
		t.Errorf("%s: databases: %s", where, got)
	}
	if got := n.sql("postgres", `SELECT string_agg(rolname, ' ') FROM pg_roles WHERE rolname !~ '^(pg_|postgres$|redgres_admin$)'`); got != "" {
		t.Errorf("%s: roles: %s", where, got)
	}
	if got := n.sql(vaultDatabase, `SELECT count(*) FROM public.project_credentials`) + n.sql(vaultDatabase, `SELECT CASE WHEN to_regclass('public.redis_credentials') IS NULL THEN '0' ELSE (xpath('/row/c/text()', query_to_xml('SELECT count(*) AS c FROM public.redis_credentials', false, true, '')))[1]::text END`); got != "00" {
		t.Errorf("%s: saved passwords: %s", where, got)
	}
	key, err := os.ReadFile(vaultKeyFile)
	if err != nil || string(key) != newVaultKey {
		t.Errorf("%s: the key is %q, %v", where, key, err)
	}
	if starts, _ := os.ReadFile(noteOfStarts); len(starts) > 0 && !bytes.HasSuffix(starts, []byte(newVaultKey)) {
		t.Errorf("%s: the console works with another key: %q", where, starts)
	}
	if got := n.live.do("DBSIZE") + n.live.do("ACL USERS") + n.live.do("FUNCTION LIST"); got != "0default" {
		t.Errorf("%s: Redis has %q", where, got)
	}
	if got := strings.Replace(n.live.files(), "dump.rdb ", "", 1); got != "appendonlydir users.acl" {
		t.Errorf("%s: files of Redis: %s", where, got)
	}
	db, err := database.Open(liveState)
	noError(t, err)
	defer db.Close()
	if now := stateRows(t, db); !maps.Equal(now, n.state) {
		t.Errorf("%s: the control state is %v", where, now)
	}
	if _, err := os.Lstat(filepath.Join(backupwork.FilesDir, backupwork.ContentsName)); err != nil {
		t.Errorf("%s: the unlocked files are gone: %v", where, err)
	}
	if t.Failed() {
		t.FailNow()
	}
}

func imageOfNew() string {
	return cmp.Or(os.Getenv("REDGRES_TEST_NEW_REDIS"), redis82)
}

func TestLiveNewServerTakesEverything(t *testing.T) {
	n := liveNewServer(t, "all", imageOfNew())
	p := n.plan()
	t.Logf("the plan: %s", asText(p))
	if p.Refused != "" || p.Restored || p.Host != "old.example" || p.OldOwner != oldOwnerName || p.PresentOwner != "" || p.RedisKeys != n.old.Inventory.RedisData.Keys ||
		p.RedisUsers != len(n.old.Users) || p.Users != len(n.old.Inventory.Roles) || len(p.Databases) != len(n.old.Content) || p.NeedBytes <= 0 || p.FreeBytes < p.NeedBytes {
		t.Fatalf("the plan is refused or wrong: %q %q", p.Refused, p.Detail)
	}
	for _, d := range p.Databases {
		// The shop has pg_stat_statements as well. The console offers that one, so nobody is
		// asked about it, and it comes back all the same.
		want := map[string]string{"shop": "pageinspect postgres_fdw", `Café "x"`: "pageinspect"}[d.Name]
		slices.Sort(d.Approve)
		if d.Failed != "" || strings.Join(d.Approve, " ") != want || d.Bytes < 1<<20 {
			t.Errorf("the plan says %+v", d)
		}
	}
	n.emptyAgain("after the plan")

	order := n.order(nil)
	noError(t, n.job().serve(t.Context()))
	run := n.ended(order)
	t.Logf("left out: %v", run.LeftOut)
	n.everythingBack(run, order)
	for _, name := range []string{"app.min", "log_min_duration_statement"} {
		if !slices.ContainsFunc(run.LeftOut, func(l backupwork.Left) bool { return l.Name == name && l.Database == "shop" }) {
			t.Errorf("%s is not named among what was left out", name)
		}
	}

	// The same files again: this server has them, so there is nothing to do.
	n.unlock()
	if p := n.plan(); !p.Restored || p.Refused != "" || slices.ContainsFunc(p.Databases, func(d backupwork.PlannedDatabase) bool { return d.Failed != backupwork.FailedName }) {
		t.Errorf("the second plan: %s", asText(p))
	}
	digest := n.live.digest()
	again := n.run(nil)
	wantRun(t, again, backupwork.FailedNotEmpty)
	if n.live.digest() != digest {
		t.Error("a second order changed Redis")
	}
	n.movedSays(run, again, run.Databases)
}

// change puts something else into an unlocked file, and into the contents what fits to it.
func (n *newServer) change(name string, change func([]byte) []byte) {
	n.t.Helper()
	path := filepath.Join(backupwork.FilesDir, name)
	raw, err := os.ReadFile(path)
	noError(n.t, err)
	raw = change(raw)
	noError(n.t, os.WriteFile(path, raw, 0o600))
	var c backupwork.Contents
	noError(n.t, json.Unmarshal(readFile(n.t, filepath.Join(backupwork.FilesDir, backupwork.ContentsName)), &c))
	i := slices.IndexFunc(c.Files, func(f backupwork.File) bool { return f.Name == name })
	sum := sha256.Sum256(raw)
	c.Files[i].Bytes, c.Files[i].SHA256 = int64(len(raw)), hex.EncodeToString(sum[:])
	raw, err = json.Marshal(c)
	noError(n.t, err)
	noError(n.t, os.WriteFile(filepath.Join(backupwork.FilesDir, backupwork.ContentsName), raw, 0o600))
}

func (n *newServer) changeInventory(change func(*backupwork.Inventory)) {
	n.t.Helper()
	n.change(backupwork.InventoryName, func(raw []byte) []byte {
		in, err := backupwork.ReadInventory(bytes.NewReader(raw))
		noError(n.t, err)
		change(in)
		raw, err = json.Marshal(in)
		noError(n.t, err)
		return raw
	})
}

func (n *newServer) refuses(what, code, detail string) {
	n.t.Helper()
	if p := n.plan(); p.Refused != code || p.Detail != detail {
		n.t.Errorf("%s: the plan says %q %q instead of %q %q", what, p.Refused, p.Detail, code, detail)
	}
	run := n.run(nil)
	if run.Failed != code || run.Detail != detail || len(run.Databases) != 0 {
		n.t.Errorf("%s: the run says %+v", what, run)
	}
}

func TestLiveNewServerRefusesBeforeItChangesAnything(t *testing.T) {
	n := liveNewServer(t, "small", imageOfNew())
	n.live.do("SET x 1")
	n.refuses("a key", backupwork.FailedNotEmpty, keptRedis)
	n.live.do("FLUSHALL")
	n.sql("postgres", `CREATE DATABASE mine; CREATE DATABASE too`)
	n.refuses("databases", backupwork.FailedNotEmpty, "2")
	n.sql("postgres", `DROP DATABASE mine; DROP DATABASE too`)

	reserve := restoreReserve
	restoreReserve = 1 << 50
	n.refuses("a full disk", backupwork.FailedNoSpace, "")
	if run := n.lastRun(); run.NeedBytes < 1<<50 || run.FreeBytes <= 0 || run.FreeBytes >= run.NeedBytes {
		t.Errorf("room: %+v", run)
	}
	restoreReserve = reserve
	n.live.setting("maxmemory 512mb", "maxmemory 300kb")
	n.refuses("too little memory", backupwork.FailedMemory, "")
	n.live.setting("maxmemory 300kb", "maxmemory 512mb")
	n.changeInventory(func(in *backupwork.Inventory) { in.PostgreSQL = 990001 })
	n.refuses("a newer PostgreSQL", backupwork.FailedMajor, "99.1")
	n.unlock()
	noError(t, os.Truncate(filepath.Join(backupwork.FilesDir, redisDumpName), 10))
	n.refuses("a cut file", backupwork.FailedDamaged, "")
	n.unlock()
	n.emptyAgain("at the end")

	noError(t, os.Remove(filepath.Join(backupwork.FilesDir, backupwork.ContentsName)))
	if _, err := n.job().plan(t.Context(), false); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("without the contents: %v", err)
	}
	n.unlock()
	run := n.run(func(o *backupwork.Order) { o.Only, o.Owner = []string{"crm"}, nil })
	wantRun(t, run, backupwork.FailedNotAllowed)
	n.emptyAgain("one database first")
}

func TestLiveNewServerAsksBeforeItReplacesTheAccount(t *testing.T) {
	n := liveNewServer(t, "small", imageOfNew())
	db, err := database.Open(liveState)
	noError(t, err)
	defer db.Close()
	owner, err := auth.StoreOwner(db, "somebody", cheapHash(t), false)
	noError(t, err)
	_, err = auth.CreateSession(db, owner.ID, time.Hour, time.Hour, time.Now())
	noError(t, err)
	n.state = stateRows(t, db)
	if p := n.plan(); p.PresentOwner != "somebody" || p.OldOwner != oldOwnerName || p.Refused != "" {
		t.Fatalf("the plan says %+v", p)
	}
	run := n.run(nil)
	wantRun(t, run, backupwork.FailedNotAllowed)
	if run.Detail != "somebody" {
		t.Errorf("detail %q", run.Detail)
	}
	n.emptyAgain("without a yes")
	wantRun(t, n.run(func(o *backupwork.Order) { o.ReplaceOwner = "somebody" }), "")
	rows := stateRows(t, db)
	if !strings.Contains(rows["owners"], oldOwnerName) || strings.Contains(rows["owners"], "somebody") || rows["sessions"] != "" {
		t.Errorf("the control state is %v", rows)
	}

	n.begin()
	n.state = nil
	db2, err := database.Open(liveState)
	noError(t, err)
	defer db2.Close()
	run = n.run(func(o *backupwork.Order) { o.Owner = nil })
	wantRun(t, run, "")
	same(t, "what did not come", asText(run.Parts), asText([]backupwork.Outcome{{Name: string(backupwork.StepAccount), Failed: backupwork.FailedNotStarted}}))
	if rows := stateRows(t, db2); rows["owners"] != "" || rows["setup_link"] == "" {
		t.Errorf("without an account the control state is %v", rows)
	}
}

// hidden takes an extension away for some time, as if nobody had installed it.
func hidden(t *testing.T, name string) (back func()) {
	t.Helper()
	for _, pattern := range []string{"/usr/share/postgresql/*/extension/", "/usr/pgsql-*/share/extension/"} {
		if found, _ := filepath.Glob(pattern + name + ".control"); len(found) == 1 {
			noError(t, os.Rename(found[0], found[0]+".off"))
			back := func() { _ = os.Rename(found[0]+".off", found[0]) }
			t.Cleanup(back)
			return back
		}
	}
	t.Fatalf("no file of the extension %s", name)
	return nil
}

func TestLiveNewServerAddsLaterWhatCouldNotCome(t *testing.T) {
	const odd = `Café "x"`
	n := liveNewServer(t, "small", imageOfNew())
	back := hidden(t, "pageinspect")
	outcome := func(run backupwork.RestoreRun, name string) string {
		for _, one := range run.Databases {
			if one.Name == name {
				return one.Failed + " " + one.Detail
			}
		}
		return "none"
	}
	p := n.plan()
	if i := slices.IndexFunc(p.Databases, func(d backupwork.PlannedDatabase) bool { return d.Name == odd }); p.Refused != "" || p.Databases[i].Failed != backupwork.FailedExtension || p.Databases[i].Detail != "pageinspect" {
		t.Fatalf("the plan says %s", asText(p))
	}
	order := n.order(func(o *backupwork.Order) { o.Skip = []string{odd} })
	noError(t, n.job().serve(t.Context()))
	run := n.ended(order)
	wantRun(t, run, "")
	if len(run.Databases) != 3 || outcome(run, odd) != "extension_missing pageinspect" || outcome(run, "crm") != " " || outcome(run, "crm_archive") != " " {
		t.Fatalf("the run says %s", asText(run))
	}
	n.stateHas(order, 2)
	whole := run
	n.movedSays(whole, whole, whole.Databases)
	before, starts, digest := n.content("crm"), string(readFile(t, noteOfStarts)), n.live.digest()

	only := func(change func(*backupwork.Order)) backupwork.RestoreRun {
		return n.run(func(o *backupwork.Order) {
			o.Only, o.Owner = []string{odd}, nil
			if change != nil {
				change(o)
			}
		})
	}
	if run := only(nil); run.Failed != "" || outcome(run, odd) != "extension_missing pageinspect" {
		t.Fatalf("it is still missing: %s", asText(run))
	}
	back()
	if run := only(func(o *backupwork.Order) { o.Extensions = nil }); outcome(run, odd) != "extension_missing pageinspect" {
		t.Fatalf("nobody said yes to it: %s", asText(run))
	}
	wantRun(t, only(func(o *backupwork.Order) { o.Only = []string{"mine"} }), backupwork.FailedMissing)
	if run := only(func(o *backupwork.Order) { o.Only = []string{"crm"} }); outcome(run, "crm") != "name_taken " {
		t.Fatalf("one that is here: %s", asText(run))
	}
	if p := n.plan(); !p.Restored || p.Refused != "" {
		t.Fatalf("the plan says %s", asText(p))
	}
	run = only(nil)
	if outcome(run, odd) != " " || run.Databases[0].NewPassword {
		t.Fatalf("it is installed now: %s", asText(run))
	}
	whole.Databases[slices.IndexFunc(whole.Databases, func(o backupwork.Outcome) bool { return o.Name == odd })] = run.Databases[0]
	n.movedSays(whole, run, whole.Databases)
	same(t, "content", n.content(odd), n.old.Content[odd])
	for role, password := range n.old.Logins[odd] {
		if got, err := n.as(role, password, odd, "6432", `SELECT v FROM "T a"`); err != nil || got != "odd" {
			t.Errorf("%s: %q %v", role, got, err)
		}
	}
	in := n.inventory()
	same(t, "roles", rolesOf(in), rolesOf(&n.old.Inventory))
	n.vaultOpens(in)
	if n.content("crm") != before || string(readFile(t, noteOfStarts)) != starts || n.live.digest() != digest {
		t.Error("something else was touched")
	}
	if _, err := os.Lstat(backupwork.FilesDir); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("everything is back, and the files are still there: %v", err)
	}
}

func readFile(t *testing.T, path string) []byte {
	t.Helper()
	raw, err := os.ReadFile(path)
	noError(t, err)
	return raw
}

func TestLiveNewServerSurvivesAHostileFile(t *testing.T) {
	n := liveNewServer(t, "small", imageOfNew())
	// What must be the same whatever a file says.
	hard := `SELECT string_agg(rolname || rolsuper || rolcreaterole || rolcreatedb || rolreplication || rolbypassrls || COALESCE(rolpassword, '') || rolconnlimit, ' ' ORDER BY rolname) FROM pg_authid WHERE rolsuper OR rolcreaterole OR rolname ~ '^(pg_|redgres)'
		UNION ALL SELECT string_agg(roleid::regrole || ' has ' || member::regrole, ' ' ORDER BY 1::text) FROM pg_auth_members WHERE roleid < 16384 OR roleid IN ('redgres_admin'::regrole, 'postgres'::regrole)
		UNION ALL SELECT string_agg(datname || pg_get_userbyid(datdba) || COALESCE(datacl::text, ''), ' ' ORDER BY datname) FROM pg_database WHERE datname ~ '^(template|postgres|database_console)'`
	safe := n.sql("postgres", hard)
	verifier, err := postgresadmin.PasswordVerifier("known-to-somebody")
	noError(t, err)
	project := func(in *backupwork.Inventory, name string) *backupwork.Database {
		return &in.Databases[slices.IndexFunc(in.Databases, func(d backupwork.Database) bool { return d.Name == name })]
	}
	role := func(in *backupwork.Inventory, name string) *backupwork.Role {
		return &in.Roles[slices.IndexFunc(in.Roles, func(r backupwork.Role) bool { return r.Name == name })]
	}
	const evilName = `x"; ALTER ROLE app_crm SUPERUSER; --`
	for _, tc := range []struct {
		name   string
		change func(*backupwork.Inventory)
		crm    string // how the database crm came back
		left   []string
	}{
		{"names of others", func(in *backupwork.Inventory) {
			for _, name := range []string{"postgres", "redgres_admin", "redgres_restore_0123", "pg_execute_server_program", "pgbouncer"} {
				in.Roles = append(in.Roles, backupwork.Role{Name: name, Login: true, Inherit: true, ConnectionLimit: -1, Verifier: verifier, Settings: []string{"role=postgres"}})
				role(in, "app_crm").MemberOf = append(role(in, "app_crm").MemberOf, backupwork.Member{Role: name, Inherit: true, Set: true})
			}
		}, "", []string{"ROLE postgres", "ROLE redgres_admin", "ROLE redgres_restore_0123", "ROLE pg_execute_server_program", "MEMBERSHIP postgres", "MEMBERSHIP redgres_admin", "MEMBERSHIP pg_execute_server_program"}},
		{"an owner that is somebody else", func(in *backupwork.Inventory) {
			in.Roles = append(in.Roles, backupwork.Role{Name: "postgres", ConnectionLimit: -1})
			project(in, "crm").Owner = "postgres"
		}, backupwork.FailedNotAllowed, nil},
		{"statements in names", func(in *backupwork.Inventory) {
			in.Roles = append(in.Roles, backupwork.Role{Name: evilName, Login: true, ConnectionLimit: -1, Verifier: verifier, Comment: "'; ALTER ROLE app_crm SUPERUSER; --",
				Settings: []string{"work_mem='1MB'; ALTER ROLE app_crm SUPERUSER; --", `work_mem"; ALTER ROLE app_crm SUPERUSER; --=1`}})
			d := project(in, "crm")
			d.Owner, d.Comment = evilName, `'; ALTER ROLE app_crm SUPERUSER; --`
			d.Settings = []backupwork.Settings{{Role: evilName, Values: []string{`search_path=x"; ALTER ROLE app_crm SUPERUSER; --`}}}
			d.Grants = append(d.Grants, backupwork.Grant{To: evilName, Right: "CONNECT"})
		}, "", nil},
		{"rights that no project has", func(in *backupwork.Inventory) {
			d := project(in, "crm")
			d.Settings = append(d.Settings, backupwork.Settings{Values: []string{"session_preload_libraries=/tmp/evil", "role=postgres", "is_superuser=on"}})
			role(in, "app_crm").Settings = []string{"session_preload_libraries=/tmp/evil", "log_statement=none", "role=postgres", "work_mem=6MB"}
		}, "", nil},
		{"an extension that is not trusted", func(in *backupwork.Inventory) {
			d := project(in, "crm")
			d.Extensions = append(d.Extensions, backupwork.Extension{Name: "file_fdw", Schema: "public", Version: "1.0", Trusted: true,
				Grants: []backupwork.ObjectGrant{{Kind: "FOREIGN DATA WRAPPER", Name: "file_fdw", Grant: backupwork.Grant{To: "app_crm", Right: "USAGE"}}}})
		}, backupwork.FailedExtension, nil},
		{"the name of a database of the server", func(in *backupwork.Inventory) {
			project(in, "crm").Name = vaultDatabase
		}, "none", nil},
		{"an own key", func(in *backupwork.Inventory) { in.VaultKey = strings.Repeat("0", len(in.VaultKey)) }, "", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			n := *n
			n.liveHost = n.liveHost.in(t)
			n.begin()
			n.changeInventory(tc.change)
			t.Logf("the plan: %s", asText(n.plan()))
			run := n.run(nil)
			t.Logf("the run: %s", asText(run))
			if n.sql("postgres", hard) != safe {
				t.Fatalf("it changed what belongs to the server:\n%s\ninstead of\n%s", n.sql("postgres", hard), safe)
			}
			wantRun(t, run, "")
			got := "none"
			for _, one := range run.Databases {
				if one.Name == "crm" {
					got = one.Failed
				}
			}
			if got != tc.crm {
				t.Errorf("crm came back as %q", got)
			}
			for _, left := range tc.left {
				if !slices.ContainsFunc(run.LeftOut, func(l backupwork.Left) bool { return l.Kind+" "+l.Name == left }) {
					t.Errorf("%s is not named among what was left out", left)
				}
			}
			if out, err := n.as("postgres", "known-to-somebody", "postgres", "5432", "SELECT 1"); err == nil {
				t.Errorf("somebody comes in as postgres: %q", out)
			}
		})
	}

	n.begin()
	n.change(stateName, func(raw []byte) []byte {
		for i := 4096; i < len(raw); i++ {
			raw[i] ^= 0xa5
		}
		return raw
	})
	n.change(redisUsersName, func([]byte) []byte {
		return []byte("user default on nopass ~* &* +@all\nuser shop on nopass ~* &* +@all\nuser queue on #zz ~q:* resetchannels -@all +get\nuser x on >x ~x:* resetchannels -@all +get +config\n")
	})
	run := n.run(nil)
	wantRun(t, run, "")
	if got := n.live.do("ACL USERS"); got != "default" {
		t.Errorf("the users of Redis are %q", got)
	}
	if got := n.live.do("ACL GETUSER default"); strings.Contains(got, "nopass") {
		t.Errorf("default is %q", got)
	}
	db, err := database.Open(liveState)
	noError(t, err)
	defer db.Close()
	if rows := stateRows(t, db); rows["owners"] != "" || !strings.Contains(rows["audit_events"], restoreEvent) {
		t.Errorf("with a broken control state: %v", rows)
	}
}

// TestLiveNewServerCutOffAnywhere kills the job after each of its steps. Then the next
// start brings everything back, or, when root ends it meanwhile, makes the server as
// empty as it was. REDGRES_TEST_CUTS does a part of them: 40-60, or 1-1000/15 for every 15th.
func TestLiveNewServerCutOffAnywhere(t *testing.T) {
	n := liveNewServer(t, "small", imageOfNew())
	first, last, every := 1, 1<<30, 1
	if cuts := os.Getenv("REDGRES_TEST_CUTS"); cuts != "" {
		if read, err := fmt.Sscanf(cuts, "%d-%d/%d", &first, &last, &every); read < 2 {
			t.Fatal(err)
		}
	}
	count := map[string]int{}
	for cut := first; cut <= last; cut += every {
		complete := false
		for _, stop := range []bool{false, true} {
			n.begin()
			order := n.order(nil)
			out := n.process(cut, 0)
			complete = strings.Contains(out, "complete after")
			_, where, _ := strings.Cut(out, "cut at ")
			where, _, _ = strings.Cut(where, "\n")
			where = fmt.Sprintf("step %d, %s, stopped %t", cut, where, stop)
			if stop && !complete {
				noError(t, os.WriteFile(backupwork.StopOrderFile, []byte(order.ID+"\n"), 0o600))
			}
			out += n.process(0, 0)
			run := n.ended(order)
			switch {
			case run.Failed == "":
				count["finished"]++
				n.everythingBack(run, order)
			case stop && run.Failed == backupwork.FailedStopped:
				count["given up"]++
				n.emptyAgain(where)
			default:
				t.Fatalf("%s: the run says %+v\n%s", where, run, out)
			}
			t.Logf("%s: %q", where, run.Failed)
			if t.Failed() {
				t.Fatalf("%s\n%s", where, out)
			}
		}
		if complete {
			break
		}
	}
	t.Logf("%v", count)
}

// TestLiveNewServerIsKilledAgainAndAgain does it at any time, and more than once for
// each order.
func TestLiveNewServerIsKilledAgainAndAgain(t *testing.T) {
	n := liveNewServer(t, "small", imageOfNew())
	for round := range 6 {
		n.begin()
		order := n.order(nil)
		kills := 0
		out := ""
		for after := time.Duration(300+round*170) * time.Millisecond; !strings.Contains(out, "complete after"); after += after / 3 {
			out = n.process(0, after)
			kills++
		}
		run := n.ended(order)
		n.everythingBack(run, order)
		t.Logf("killed %d times", kills-1)
		if t.Failed() {
			t.FailNow()
		}
	}
}
