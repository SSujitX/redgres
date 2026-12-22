package integration

import (
	"context"
	"testing"
	"time"

	"github.com/SSujitX/redgres/internal/postgresadmin"
)

// The connection bound (5 s) used to cover the statements as well, so anything
// slower failed. Each case makes PostgreSQL need about six seconds.
func TestLiveOperationsOutliveConnectBound(t *testing.T) {
	pg := openLiveAdmin(t, true)
	suffix := liveSuffix(t)
	name, owner := "slow_"+suffix, "app_slow_"+suffix
	clone, cloneOwner := "slowc_"+suffix, "app_slowc_"+suffix
	pg.dropLater(t, []string{clone, name}, []string{cloneOwner, owner})
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	created, err := pg.svc.Create(ctx, name, owner)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	conn := livePGConn(t, pg.host, pg.port, name, owner, created.Password)
	mustExec(t, conn, `
CREATE TABLE del (id int PRIMARY KEY);
INSERT INTO del VALUES (1), (2);
CREATE FUNCTION slow_row() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN PERFORM pg_sleep(6); RETURN OLD; END $$;
CREATE TRIGGER del_slow BEFORE DELETE ON del FOR EACH STATEMENT EXECUTE FUNCTION slow_row();
CREATE TABLE trunc (id int PRIMARY KEY);
CREATE TRIGGER trunc_slow BEFORE TRUNCATE ON trunc FOR EACH STATEMENT EXECUTE FUNCTION slow_row();`)

	if n, err := pg.svc.DeleteRows(ctx, name, "public", "del", []any{"1"}); err != nil || n != 1 {
		t.Fatalf("slow row delete = %d %v", n, err)
	}
	if result, err := pg.svc.Truncate(ctx, name); err != nil || result.Truncated != 2 {
		t.Fatalf("slow truncate = %+v %v", result, err)
	}
	// ALTER TABLE ... OWNER in the copy waits for this event trigger.
	super := livePGConn(t, pg.host, pg.port, name, "postgres", livePGPassword(t, livePasswordFile(t)))
	mustExec(t, super, `
CREATE FUNCTION slow_ddl() RETURNS event_trigger LANGUAGE plpgsql AS $$ BEGIN PERFORM pg_sleep(3); END $$;
CREATE EVENT TRIGGER slow_ddl ON ddl_command_end WHEN TAG IN ('ALTER TABLE') EXECUTE FUNCTION slow_ddl();`)
	// The restricted administrator cannot end a superuser session.
	_ = super.Close(ctx)
	store := liveOperationStore(t)
	op := enqueueLiveDuplicate(t, store, name, clone, cloneOwner)
	if err := postgresadmin.RunQueuedDuplicates(ctx, store, pg.svc, discardAuditor{}); err != nil {
		t.Fatal(err)
	}
	if got, err := store.Get(ctx, op.ID); err != nil || got.Status != "succeeded" {
		t.Fatalf("slow ownership transfer = %+v %v", got, err)
	}
}
