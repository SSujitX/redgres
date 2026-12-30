package integration

import (
	"context"
	"slices"
	"testing"

	"github.com/SSujitX/redgres/internal/postgresadmin"
)

// TestLiveHalfMadeDatabase looks at what a console leaves that was killed right after
// CREATE DATABASE: nobody gets in but the superuser who makes the backups, and the next
// console lists it, deletes it, or finishes it. It touches no database that somebody closed.
func TestLiveHalfMadeDatabase(t *testing.T) {
	live := openLiveAdmin(t, true)
	name := "half_" + liveSuffix(t)
	role, stranger, closed, foreign := "app_"+name, name+"_stranger", name+"_closed", name+"_foreign"
	live.dropLater(t, []string{name, closed, foreign}, []string{role, stranger})
	mustExec(t, live.super, "CREATE ROLE "+stranger+" LOGIN PASSWORD 'stranger-password'")
	limit := func(database string) string {
		t.Helper()
		return queryStrings(t, live.super, "SELECT datconnlimit::text FROM pg_database WHERE datname = $1", database)[0]
	}
	finish := func() (names []string) {
		t.Helper()
		if err := live.svc.FinishCreates(context.Background(), func(made postgresadmin.ProjectDatabase) { names = append(names, made.Database) }); err != nil {
			t.Fatal(err)
		}
		return names
	}
	// The real creation, put back to the moment after CREATE DATABASE.
	half := func() string {
		t.Helper()
		created, err := live.svc.Create(context.Background(), name, role)
		if err != nil {
			t.Fatal(err)
		}
		mustExec(t, live.super, "ALTER DATABASE "+name+" CONNECTION LIMIT 0")
		mustExec(t, live.super, "UPDATE pg_database SET datacl = NULL WHERE datname = $1", name)
		return created.Password
	}

	half()
	list, err := live.svc.List(context.Background())
	if err != nil || !slices.ContainsFunc(list.Databases, func(item postgresadmin.ListItem) bool { return item.Name == name }) {
		t.Fatalf("the list does not have it: %v", err)
	}
	if _, err := live.svc.Details(context.Background(), name); err != nil {
		t.Fatalf("its page: %v", err)
	}
	if _, err := live.svc.Drop(context.Background(), name); err != nil {
		t.Fatalf("it cannot be deleted: %v", err)
	}

	password := half()
	if signsIn(t, live, name, role, password) || signsIn(t, live, name, stranger, "stranger-password") {
		t.Fatal("somebody gets into a database that is half made")
	}
	if !signsIn(t, live, name, "postgres", livePGPassword(t, livePasswordFile(t))) {
		t.Fatal("the backup does not get in")
	}
	// Closed by the owner of the server, and one that Redgres did not make.
	mustExec(t, live.super, "CREATE DATABASE "+closed+" OWNER "+role+" CONNECTION LIMIT 0")
	mustExec(t, live.super, "REVOKE CONNECT ON DATABASE "+closed+" FROM PUBLIC")
	mustExec(t, live.super, "CREATE DATABASE "+foreign+" OWNER "+stranger+" CONNECTION LIMIT 0")
	if names := finish(); !slices.Equal(names, []string{name}) {
		t.Fatalf("finished %v", names)
	}
	if !signsIn(t, live, name, role, password) || signsIn(t, live, name, stranger, "stranger-password") {
		t.Fatal("a database that was finished has to let its owner in, and nobody else")
	}
	if limit(name) != "-1" || limit(closed) != "0" || limit(foreign) != "0" {
		t.Fatalf("limits %s, %s, %s", limit(name), limit(closed), limit(foreign))
	}
	if names := finish(); names != nil {
		t.Fatalf("finished once more: %v", names)
	}
}
