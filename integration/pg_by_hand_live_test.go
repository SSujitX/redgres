package integration

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SSujitX/redgres/internal/postgresadmin"
	"github.com/jackc/pgx/v5"
)

// handMade makes a database with its user as an administrator does it in psql, and
// closes it to everybody else.
func (l livePG) handMade(t *testing.T, name string) {
	t.Helper()
	l.dropLater(t, []string{name, name + "_copy"}, []string{name, name + "_copy"})
	mustExec(t, l.super, "CREATE ROLE "+name+" LOGIN PASSWORD 'by-hand'")
	mustExec(t, l.super, "CREATE DATABASE "+name+" OWNER "+name)
	mustExec(t, l.super, "REVOKE CONNECT ON DATABASE "+name+" FROM PUBLIC")
}

func listed(t *testing.T, svc *postgresadmin.Service, name string) postgresadmin.ListItem {
	t.Helper()
	list, err := svc.List(context.Background())
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	for _, item := range list.Databases {
		if item.Name == name {
			return item
		}
	}
	t.Fatalf("%s is not in the list", name)
	return postgresadmin.ListItem{}
}

// One database that is closed to the console took the whole page, the security overview
// and the search down. Everything that needs its user has to say so, and has to work
// after the one command that the console shows.
func TestLiveDatabaseMadeByHand(t *testing.T) {
	l := openLiveAdmin(t, true)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	name := "hand_" + liveSuffix(t)
	own := "own_" + liveSuffix(t)
	l.dropLater(t, []string{own}, []string{own})
	l.handMade(t, name)
	if _, err := l.svc.Create(ctx, own, own); err != nil {
		t.Fatal(err)
	}

	if item := listed(t, l.svc, own); !item.Managed || item.SizeBytes == nil || *item.SizeBytes == 0 || item.Size == "" {
		t.Fatalf("own = %+v", item)
	}
	if item := listed(t, l.svc, name); item.Managed || item.SizeBytes != nil || item.Size != "" {
		t.Fatalf("by hand = %+v", item)
	}
	if hits, err := l.svc.Search(ctx, name, 5); err != nil || len(hits.Hits) != 1 {
		t.Fatalf("search: %v %v", hits, err)
	}
	// A session of a user without rights of the console is hidden from it, but counts.
	site := livePGConn(t, l.host, l.port, name, name, "by-hand")
	details, err := l.svc.Details(ctx, name)
	if err != nil || details.Managed || !details.CanTakeOver || details.ConnectionLimit != nil || details.OwnerConnections != 1 || details.ConnectionCount != 1 {
		t.Fatalf("details = %+v %v", details, err)
	}
	// Its address is hidden, too. The page must not call a computer far away "local".
	seen := []string{}
	security, err := l.svc.SecurityOverview(ctx)
	if err != nil {
		t.Fatalf("security: %v", err)
	}
	for _, group := range security.Connections {
		if group.User == name {
			seen = append(seen, group.Client)
		}
	}
	if strings.Join(seen, ",") != "(hidden)" {
		t.Fatalf("clients = %v", seen)
	}
	var refused postgresadmin.Unavailable
	if _, err := l.svc.Tables(ctx, name); !errors.As(err, &refused) || refused.Reason != postgresadmin.ReasonPermissionDenied {
		t.Fatalf("tables: %v", err)
	}
	want := postgresadmin.NotManaged{Role: name}
	if _, err := l.svc.Rotate(ctx, name); err != want {
		t.Fatalf("rotate: %v", err)
	}
	if _, err := l.svc.Duplicate(ctx, name, name+"_copy", name+"_copy"); err != want {
		t.Fatalf("duplicate: %v", err)
	}
	if _, err := l.svc.Drop(ctx, name); err != want {
		t.Fatalf("drop: %v", err)
	}

	// Rights of an administrator would come to the console with the user.
	mustExec(t, l.super, "GRANT pg_read_server_files TO "+name)
	if details, err = l.svc.Details(ctx, name); err != nil || details.CanTakeOver {
		t.Fatalf("details = %+v %v", details, err)
	}
	mustExec(t, l.super, "REVOKE pg_read_server_files FROM "+name)

	mustExec(t, l.super, "GRANT "+name+" TO "+l.admin+" WITH ADMIN TRUE, INHERIT TRUE, SET TRUE")
	if item := listed(t, l.svc, name); !item.Managed || item.SizeBytes == nil {
		t.Fatalf("taken over = %+v", item)
	}
	limit := 40
	if owner, err := l.svc.SetConnectionLimit(ctx, name, &limit); err != nil || owner != name {
		t.Fatalf("limit: %q %v", owner, err)
	}
	rotated, err := l.svc.Rotate(ctx, name)
	if err != nil {
		t.Fatalf("rotate: %v", err)
	}
	if details, err = l.svc.Details(ctx, name); err != nil || !details.Managed || details.CanTakeOver || details.ConnectionLimit == nil || *details.ConnectionLimit != 40 || details.SavedCredential.Status != "present" {
		t.Fatalf("a new password changed more than the password: %+v %v", details, err)
	}
	if _, err := l.svc.SetConnectionLimit(ctx, name, nil); err != nil {
		t.Fatal(err)
	}
	if got := queryStrings(t, l.super, "SELECT rolconnlimit::text FROM pg_roles WHERE rolname = $1", name); got[0] != "-1" {
		t.Fatalf("limit = %v", got)
	}
	_ = site.Close(ctx)
	site = livePGConn(t, l.host, l.port, name, name, rotated.Password)
	mustExec(t, site, "CREATE TABLE mine (id int PRIMARY KEY)")
	_ = site.Close(ctx)
	if _, err := l.svc.Duplicate(ctx, name, name+"_copy", name+"_copy"); err != nil {
		t.Fatalf("duplicate: %v", err)
	}
	if _, err := l.svc.Drop(ctx, name+"_copy"); err != nil {
		t.Fatalf("drop the copy: %v", err)
	}
	if dropped, err := l.svc.Drop(ctx, name); err != nil || dropped.DroppedRole != name {
		t.Fatalf("drop: %+v %v", dropped, err)
	}
}

// Whoever restores a backup as postgres gets tables that the application cannot use.
// The page said that there are none.
func TestLiveTablesOfAnotherUser(t *testing.T) {
	l := openLiveAdmin(t, true)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	name := "foreign_" + liveSuffix(t)
	l.dropLater(t, []string{name}, []string{name})
	if _, err := l.svc.Create(ctx, name, name); err != nil {
		t.Fatal(err)
	}
	inside := livePGConn(t, l.host, l.port, name, "postgres", l.superPassword(t))
	mustExec(t, inside, `CREATE TABLE theirs (a int, b int, PRIMARY KEY (b, a)); INSERT INTO theirs SELECT n, n FROM generate_series(1, 500) n;
CREATE TABLE shared (id int); GRANT SELECT ON shared TO `+name+`; CREATE TEMPORARY TABLE gone (id int);
CREATE TABLE of_extension (id int); ALTER EXTENSION plpgsql ADD TABLE of_extension;
CREATE SCHEMA hidden; CREATE TABLE hidden.deep (id int); GRANT SELECT ON hidden.deep TO `+name+`;
CREATE TABLE parts (id int) PARTITION BY RANGE (id); CREATE TABLE parts_1 PARTITION OF parts FOR VALUES FROM (0) TO (9); ALTER TABLE parts_1 OWNER TO `+name)
	result, err := l.svc.Tables(ctx, name)
	if err != nil {
		t.Fatal(err)
	}
	got := []string{}
	for _, item := range result.Tables {
		line := item.Schema + "." + item.Name + " postgres"
		if item.Owner != "postgres" {
			line = item.Schema + "." + item.Name + " project"
		}
		if item.Readable {
			line += " readable"
		}
		if item.SizeBytes == nil {
			t.Errorf("%s has no size", item.Name)
		}
		got = append(got, line)
	}
	if want := "hidden.deep postgres,public.parts postgres,public.parts_1 project readable,public.shared postgres readable,public.theirs postgres"; strings.Join(got, ",") != want {
		t.Fatalf("got %s", strings.Join(got, ","))
	}
	if key, err := l.svc.PrimaryKey(ctx, name, "public", "theirs"); err != nil || strings.Join(key, ",") != "b,a" {
		t.Fatalf("key = %v %v", key, err)
	}
	var blocked postgresadmin.MutationBlocked
	if _, err := l.svc.Rows(ctx, name, "public", "theirs", postgresadmin.RowQuery{Limit: 5}); !errors.As(err, &blocked) {
		t.Fatalf("rows: %v", err)
	}
	if _, err := l.svc.Truncate(ctx, name); !errors.As(err, &blocked) || !strings.Contains(blocked.Message, "belong to another user") {
		t.Fatalf("empty: %v", err)
	}
	if got := queryStrings(t, inside, "SELECT count(*)::text FROM theirs"); got[0] != "500" {
		t.Fatalf("rows left = %v", got)
	}
}

func TestLiveEveryConnectionIsInUse(t *testing.T) {
	l := openLiveAdmin(t, true)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	name := "full_" + liveSuffix(t)
	l.dropLater(t, []string{name}, []string{name})
	created, err := l.svc.Create(ctx, name, name)
	if err != nil {
		t.Fatal(err)
	}
	status, err := l.svc.Status(ctx)
	if err != nil {
		t.Fatal(err)
	}
	limit := postgresadmin.MaxConnectionLimit
	if _, err := l.svc.SetConnectionLimit(ctx, name, &limit); err != nil {
		t.Fatal(err)
	}
	var held []*pgx.Conn
	defer func() {
		for _, conn := range held {
			_ = conn.Close(context.Background())
		}
	}()
	for len(held) <= status.MaxConnections {
		conn, err := pgx.Connect(ctx, livePGDSN(l.host, l.port, name, name, created.Password))
		if err != nil {
			break
		}
		held = append(held, conn)
	}
	if len(held) == 0 || status.Kept < 1 || len(held) > status.MaxConnections-status.Kept {
		t.Fatalf("%d of %d connections, %d kept", len(held), status.MaxConnections, status.Kept)
	}
	// The tables of a database need a new connection.
	var refused postgresadmin.Unavailable
	if _, err := l.svc.Tables(ctx, name); !errors.As(err, &refused) || refused.Reason != postgresadmin.ReasonTooManyConnections || refused.Limit != status.MaxConnections {
		t.Fatalf("tables: %#v", err)
	}
	// So does the vault.
	if _, err := l.svc.Reveal(ctx, name); !errors.As(err, &refused) || refused.Limit != status.MaxConnections {
		t.Fatalf("reveal: %#v", err)
	}
	// Without it the password must stay as it is.
	if _, err := l.svc.Rotate(ctx, name); !errors.As(err, &refused) || refused.Limit != status.MaxConnections {
		t.Fatalf("rotate: %#v", err)
	}
	// The limit of a user is something else than the limit of the server.
	for _, conn := range held {
		_ = conn.Close(ctx)
	}
	held = nil
	mustExec(t, l.super, "ALTER ROLE "+l.admin+" CONNECTION LIMIT 1")
	for i := 0; ; i++ {
		_, err = l.svc.Tables(ctx, name)
		if errors.As(err, &refused) && refused.Limit == 0 || i == 40 {
			break
		}
		time.Sleep(250 * time.Millisecond) // the server still ends the connections
	}
	if refused.Reason != postgresadmin.ReasonTooManyConnections || !strings.Contains(refused.Message, "user of the console") {
		t.Fatalf("tables: %v", err)
	}
	mustExec(t, l.super, "ALTER ROLE "+l.admin+" CONNECTION LIMIT -1")
	if _, err := l.svc.Tables(ctx, name); err != nil {
		t.Fatal(err)
	}
}

// A program that the console may not disconnect keeps PostgreSQL from copying.
func TestLiveDuplicateWhileAProgramIsConnected(t *testing.T) {
	l := openLiveAdmin(t, true)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	name := "busy_" + liveSuffix(t)
	l.dropLater(t, []string{name, name + "_copy"}, []string{name, name + "_copy"})
	if _, err := l.svc.Create(ctx, name, name); err != nil {
		t.Fatal(err)
	}
	program := livePGConn(t, l.host, l.port, name, "postgres", l.superPassword(t))
	_, err := l.svc.Duplicate(ctx, name, name+"_copy", name+"_copy")
	var blocked postgresadmin.MutationBlocked
	if !errors.As(err, &blocked) || !strings.Contains(blocked.Message, "still in use, so nothing was copied") {
		t.Fatalf("duplicate: %v", err)
	}
	if left := queryStrings(t, l.super, "SELECT rolname::text FROM pg_roles WHERE rolname = $1", name+"_copy"); len(left) != 0 {
		t.Fatalf("left behind: %v", left)
	}
	if _, err := l.svc.Drop(ctx, name); !errors.As(err, &blocked) {
		t.Fatalf("drop: %v", err)
	}
	_ = program.Close(ctx)
}

// The copy gets a user of its own. What belongs to a user that was made by hand stands in the way.
func TestLiveDuplicateWithTheTableOfAnotherUser(t *testing.T) {
	l := openLiveAdmin(t, true)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	name := "mixed_" + liveSuffix(t)
	other := "other_" + liveSuffix(t)
	l.dropLater(t, []string{name, name + "_copy"}, []string{name, name + "_copy", other})
	if _, err := l.svc.Create(ctx, name, name); err != nil {
		t.Fatal(err)
	}
	mustExec(t, l.super, "CREATE ROLE "+other)
	inside := livePGConn(t, l.host, l.port, name, "postgres", l.superPassword(t))
	mustExec(t, inside, "CREATE TABLE theirs (id int); ALTER TABLE theirs OWNER TO "+other)
	_ = inside.Close(ctx)
	_, err := l.svc.Duplicate(ctx, name, name+"_copy", name+"_copy")
	var blocked postgresadmin.MutationBlocked
	if !errors.As(err, &blocked) || !strings.Contains(blocked.Message, "belongs to the user "+other+",") {
		t.Fatalf("duplicate: %v", err)
	}
	if left := queryStrings(t, l.super, "SELECT datname::text FROM pg_database WHERE datname = $1", name+"_copy"); len(left) != 0 {
		t.Fatalf("left behind: %v", left)
	}
}

// Applications and imports make tables and drop them again while the owner looks.
func TestLiveTablesWhileTheyComeAndGo(t *testing.T) {
	l := openLiveAdmin(t, true)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	name := "moving_" + liveSuffix(t)
	l.dropLater(t, []string{name}, []string{name})
	created, err := l.svc.Create(ctx, name, name)
	if err != nil {
		t.Fatal(err)
	}
	busy, stop := context.WithCancel(ctx)
	var work sync.WaitGroup
	for i := range 4 {
		program := livePGConn(t, l.host, l.port, name, name, created.Password)
		work.Add(1)
		go func() {
			defer work.Done()
			table := "work_" + strconv.Itoa(i)
			for busy.Err() == nil {
				if _, err := program.Exec(ctx, "CREATE TABLE "+table+" (id int)"); err != nil {
					t.Errorf("create: %v", err)
					return
				}
				if _, err := program.Exec(ctx, "DROP TABLE "+table); err != nil {
					t.Errorf("drop: %v", err)
					return
				}
			}
		}()
	}
	failed := 0
	for range 150 {
		if _, err := l.svc.Tables(ctx, name); err != nil {
			failed++
		}
	}
	stop()
	work.Wait()
	if failed > 0 {
		t.Fatalf("%d of 150 lists failed", failed)
	}
}

func (l livePG) superPassword(t *testing.T) string {
	t.Helper()
	return livePGPassword(t, livePasswordFile(t))
}
