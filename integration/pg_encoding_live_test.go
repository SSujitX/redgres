package integration

import (
	"context"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

// TestLiveProjectDatabaseHasUTF8 creates a project database on a server as it
// is, and on one that has no encoding, as the installer made it before 1.3.0 on
// Ubuntu and Debian.
func TestLiveProjectDatabaseHasUTF8(t *testing.T) {
	l := openLiveAdmin(t, true)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	template1 := func(options string) {
		t.Helper()
		mustExec(t, l.super, "ALTER DATABASE template1 IS_TEMPLATE false")
		mustExec(t, l.super, "DROP DATABASE template1 WITH (FORCE)")
		mustExec(t, l.super, "CREATE DATABASE template1 TEMPLATE template0 IS_TEMPLATE true "+options)
	}
	for _, server := range []string{"as it is", "without an encoding"} {
		t.Run(server, func(t *testing.T) {
			if server != "as it is" {
				template1("ENCODING 'SQL_ASCII' LOCALE_PROVIDER libc LOCALE 'C'")
				t.Cleanup(func() { template1("") })
			}
			suffix := liveSuffix(t)
			name, owner := "utf8_"+suffix, "app_utf8_"+suffix
			l.dropLater(t, []string{name, name + "_copy"}, []string{owner, owner + "_copy"})
			made, err := l.svc.Create(ctx, name, owner)
			if err != nil {
				t.Fatal(err)
			}
			app, err := pgx.Connect(ctx, livePGDSN(l.host, l.port, name, owner, made.Password))
			if err != nil {
				t.Fatal(err)
			}
			defer app.Close(ctx)
			var encoding, upper string
			var length int
			if err := app.QueryRow(ctx, "SELECT current_setting('server_encoding'), length('Zürich'), upper('zürich')").Scan(&encoding, &length, &upper); err != nil {
				t.Fatal(err)
			}
			if encoding != "UTF8" || length != 6 || upper != "ZÜRICH" {
				t.Errorf("%s %d %s", encoding, length, upper)
			}
			if _, err := app.Exec(ctx, `SELECT E'\xff'`); err == nil {
				t.Error("broken text is accepted")
			}
			// The project may still fill it as before.
			mustExec(t, app, "CREATE TABLE city (name text PRIMARY KEY); INSERT INTO city VALUES ('Zürich'), ('東京')")
		})
	}
}
