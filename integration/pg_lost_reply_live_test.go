package integration

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SSujitX/redgres/internal/operations"
	"github.com/SSujitX/redgres/internal/postgresadmin"
)

// sslRequest is what a client sends first when it wants to encrypt.
const sslRequest = 80877103

// replyCutter is a TCP proxy that forwards one chosen statement to PostgreSQL
// and then drops the connection before the reply reaches the client.
type replyCutter struct {
	listener net.Listener
	target   string

	mu    sync.Mutex
	match string // statement prefix of a simple query, matched case-insensitively
	after string // arm match only once a statement with this prefix was seen
	cuts  int
}

func newReplyCutter(t *testing.T) *replyCutter {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	return &replyCutter{listener: listener}
}

func (p *replyCutter) serve(host, port string) (string, string) {
	p.target = net.JoinHostPort(host, port)
	go func() {
		for {
			client, err := p.listener.Accept()
			if err != nil {
				return
			}
			go p.handle(client)
		}
	}()
	proxyHost, proxyPort, _ := net.SplitHostPort(p.listener.Addr().String())
	return proxyHost, proxyPort
}

func (p *replyCutter) arm(after, match string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.after, p.match = strings.ToUpper(after), strings.ToUpper(match)
}

func (p *replyCutter) shouldCut(chunk []byte) bool {
	upper := bytes.ToUpper(chunk)
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.match == "" {
		return false
	}
	if p.after != "" {
		if bytes.Contains(upper, []byte(p.after)) {
			p.after = ""
		}
		return false
	}
	// 'Q' and a 4 byte length precede the text of a simple query.
	if i := bytes.Index(upper, []byte(p.match)); i < 5 || upper[i-5] != 'Q' {
		return false
	}
	p.match = ""
	p.cuts++
	return true
}

func (p *replyCutter) handle(client net.Conn) {
	defer client.Close()
	server, err := net.Dial("tcp", p.target)
	if err != nil {
		return
	}
	defer server.Close()
	// Only what is not encrypted can be read here, so it says for the server that it does not encrypt.
	first := make([]byte, 8)
	if _, err := io.ReadFull(client, first); err != nil {
		return
	}
	if binary.BigEndian.Uint32(first[4:]) == sslRequest {
		if _, err := client.Write([]byte{'N'}); err != nil {
			return
		}
	} else if _, err := server.Write(first); err != nil {
		return
	}
	var mu sync.Mutex
	cut := false
	done := make(chan struct{})
	go func() {
		defer close(done)
		buffer := make([]byte, 64*1024)
		for {
			n, err := server.Read(buffer)
			if err != nil {
				_ = client.Close()
				return
			}
			mu.Lock()
			dropped := cut
			mu.Unlock()
			if dropped {
				// The server has answered, so the statement is finished.
				_ = client.Close()
				return
			}
			if _, err := client.Write(buffer[:n]); err != nil {
				return
			}
		}
	}()
	buffer := make([]byte, 64*1024)
	for {
		n, err := client.Read(buffer)
		if err != nil {
			break
		}
		if p.shouldCut(buffer[:n]) {
			mu.Lock()
			cut = true
			mu.Unlock()
		}
		if _, err := server.Write(buffer[:n]); err != nil {
			break
		}
	}
	_ = server.Close()
	<-done
}

func (l livePG) exists(t *testing.T, catalog, column, name string) bool {
	t.Helper()
	return len(queryStrings(t, l.super, "SELECT "+column+"::text FROM "+catalog+" WHERE "+column+" = $1", name)) == 1
}

// Before the fix every one of these cuts left a role or database behind, or
// reported a failure for a password that had already changed.
func TestLiveLostReplies(t *testing.T) {
	proxy := newReplyCutter(t)
	pg := openLiveAdminVia(t, true, proxy.serve)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()

	for _, tc := range []struct{ name, after, match string }{
		{"commit of create role", "CREATE ROLE", "COMMIT"},
		{"create database", "", "CREATE DATABASE"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			suffix := liveSuffix(t)
			name, owner := "lost_"+suffix, "app_lost_"+suffix
			pg.dropLater(t, []string{name}, []string{owner})
			proxy.arm(tc.after, tc.match)
			created, err := pg.svc.Create(ctx, name, owner)
			if err != nil {
				t.Fatalf("the change was applied, so create must continue: %v", err)
			}
			conn := livePGConn(t, pg.host, pg.port, name, owner, created.Password)
			_ = conn.Close(ctx)
		})
	}

	t.Run("canceled during create database", func(t *testing.T) {
		// A fast server is done before a late cancel, so the next one comes earlier.
		for limit := 60 * time.Millisecond; ; limit /= 2 {
			suffix := liveSuffix(t)
			name, owner := "lostc_"+suffix, "app_lostc_"+suffix
			pg.dropLater(t, []string{name}, []string{owner})
			cctx, ccancel := context.WithCancel(ctx)
			go func() {
				for i := 0; i < 2000 && cctx.Err() == nil; i++ {
					// pg.super belongs to the test goroutine, so poll through the service.
					if _, err := pg.svc.Details(ctx, name); !errors.Is(err, postgresadmin.ErrNotFound) {
						break
					}
					time.Sleep(time.Millisecond)
				}
				ccancel()
			}()
			time.AfterFunc(limit, ccancel)
			if _, err := pg.svc.Create(cctx, name, owner); err != nil {
				if pg.exists(t, "pg_database", "datname", name) || pg.exists(t, "pg_roles", "rolname", owner) {
					t.Fatal("a canceled create left objects behind")
				}
				return
			}
			if ccancel(); limit < time.Millisecond {
				t.Fatal("no cancel came before the create was finished")
			}
		}
	})

	t.Run("rotate and drop", func(t *testing.T) {
		suffix := liveSuffix(t)
		name, owner := "lostr_"+suffix, "app_lostr_"+suffix
		pg.dropLater(t, []string{name}, []string{owner})
		if _, err := pg.svc.Create(ctx, name, owner); err != nil {
			t.Fatal(err)
		}
		proxy.arm("ALTER ROLE", "COMMIT")
		rotated, err := pg.svc.Rotate(ctx, name)
		if err != nil {
			t.Fatalf("Rotate: %v", err)
		}
		_ = livePGConn(t, pg.host, pg.port, name, owner, rotated.Password).Close(ctx)
		revealed, err := pg.svc.Reveal(ctx, name)
		if err != nil || revealed.Password != rotated.Password {
			t.Fatalf("vault does not match the changed password: %v", err)
		}
		proxy.arm("", "DROP DATABASE")
		dropped, err := pg.svc.Drop(ctx, name)
		if err != nil || dropped.DroppedRole != owner {
			t.Fatalf("Drop = %+v %v", dropped, err)
		}
	})
	if proxy.cuts != 4 {
		t.Fatalf("replies cut = %d want 4", proxy.cuts)
	}
}

// TestLiveDuplicateRecovery replays a crash at every durable step: a store row
// left "running" plus the objects that exist at that moment.
func TestLiveDuplicateRecovery(t *testing.T) {
	pg := openLiveAdmin(t, true)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	suffix := liveSuffix(t)
	source, sourceOwner := "rec_"+suffix, "app_rec_"+suffix
	pg.dropLater(t, []string{source}, []string{sourceOwner})
	if _, err := pg.svc.Create(ctx, source, sourceOwner); err != nil {
		t.Fatal(err)
	}
	probe, compensator := postgresadmin.NewDuplicateProbe(pg.svc), postgresadmin.NewDuplicateCompensator(pg.svc)

	crashed := func(t *testing.T, clone, owner string, phase operations.Phase) (operations.Store, operations.Operation) {
		t.Helper()
		pg.dropLater(t, []string{clone}, []string{owner})
		store := liveOperationStore(t)
		op := enqueueLiveDuplicate(t, store, source, clone, owner)
		if err := store.Transition(ctx, op.ID, operations.Transition{From: operations.StatusQueued, To: operations.StatusRunning, Phase: operations.PhaseCloning}); err != nil {
			t.Fatal(err)
		}
		if phase != operations.PhaseCloning {
			if err := store.SetPhase(ctx, op.ID, phase); err != nil {
				t.Fatal(err)
			}
		}
		return store, op
	}
	makeObjects := func(t *testing.T, clone, owner, marker string, database, vault bool) {
		t.Helper()
		mustExec(t, pg.super, "CREATE ROLE "+owner+" LOGIN")
		mustExec(t, pg.super, "GRANT "+owner+" TO "+pg.admin+" WITH ADMIN TRUE, INHERIT TRUE, SET TRUE")
		if marker != "" {
			mustExec(t, pg.super, "COMMENT ON ROLE "+owner+" IS '"+marker+"'")
		}
		if database {
			mustExec(t, pg.super, "CREATE DATABASE "+clone+" OWNER "+owner)
		}
		if vault {
			vconn := livePGConn(t, pg.host, pg.port, "database_console_vault", "postgres", livePGPassword(t, livePasswordFile(t)))
			mustExec(t, vconn, "INSERT INTO public.project_credentials VALUES ($1, 'x', now())", owner)
			_ = vconn.Close(ctx)
		}
	}

	for i, tc := range []struct {
		name            string
		phase           operations.Phase
		database, vault bool
		foreign         bool
		want            operations.Status
	}{
		{name: "role only", phase: operations.PhaseCloning, want: operations.StatusFailed},
		{name: "clone before transfer", phase: operations.PhaseCloning, database: true, want: operations.StatusFailed},
		{name: "all objects but not verified", phase: operations.PhaseTransferringOwnership, database: true, vault: true, want: operations.StatusFailed},
		{name: "vault row missing", phase: operations.PhaseVaulting, database: true, want: operations.StatusFailed},
		{name: "complete", phase: operations.PhaseVaulting, database: true, vault: true, want: operations.StatusSucceeded},
		{name: "objects of somebody else", phase: operations.PhaseVaulting, database: true, vault: true, foreign: true, want: operations.StatusFailed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			clone := "recc" + string(rune('a'+i)) + "_" + suffix
			owner := "app_" + clone
			store, op := crashed(t, clone, owner, tc.phase)
			marker := "redgres duplicate " + op.ID
			if tc.foreign {
				marker = ""
			}
			makeObjects(t, clone, owner, marker, tc.database, tc.vault)
			if err := store.Reconcile(ctx, probe, compensator, time.Now()); err != nil {
				t.Fatal(err)
			}
			got, err := store.Get(ctx, op.ID)
			if err != nil || got.Status != tc.want {
				t.Fatalf("operation = %+v %v", got, err)
			}
			keep := tc.foreign || tc.want == operations.StatusSucceeded
			if pg.exists(t, "pg_roles", "rolname", owner) != keep || pg.exists(t, "pg_database", "datname", clone) != keep {
				t.Fatalf("objects kept=%v, want %v", !keep, keep)
			}
			if held, err := store.LockHeld(ctx, []operations.ResourceLock{{Kind: operations.ResourceDatabase, Name: source}}); err != nil || held {
				t.Fatalf("source still locked: %v %v", held, err)
			}
			if !pg.exists(t, "pg_database", "datname", source) {
				t.Fatal("source dropped")
			}
		})
	}

	t.Run("blocked cleanup resolves later", func(t *testing.T) {
		clone := "recz_" + suffix
		owner := "app_" + clone
		store, op := crashed(t, clone, owner, operations.PhaseCloning)
		makeObjects(t, clone, owner, "redgres duplicate "+op.ID, false, false)
		blocker := "recz_block_" + suffix
		pg.dropLater(t, []string{blocker}, nil)
		mustExec(t, pg.super, "CREATE DATABASE "+blocker)
		mustExec(t, pg.super, "GRANT CREATE ON DATABASE "+blocker+" TO "+owner)
		if err := store.Reconcile(ctx, probe, compensator, time.Now()); err != nil {
			t.Fatal(err)
		}
		if got, _ := store.Get(ctx, op.ID); got.Status != operations.StatusIndeterminate {
			t.Fatalf("status = %s", got.Status)
		}
		mustExec(t, pg.super, "REVOKE ALL ON DATABASE "+blocker+" FROM "+owner)
		if err := store.Reconcile(ctx, probe, compensator, time.Now()); err != nil {
			t.Fatal(err)
		}
		if got, _ := store.Get(ctx, op.ID); got.Status != operations.StatusFailed {
			t.Fatalf("status = %s", got.Status)
		}
		if pg.exists(t, "pg_roles", "rolname", owner) {
			t.Fatal("role left behind")
		}
	})
}

// TestLiveCreateAfterInterruptedDrop starts from what a killed process leaves
// between DROP DATABASE and the role cleanup.
func TestLiveCreateAfterInterruptedDrop(t *testing.T) {
	pg := openLiveAdmin(t, true)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	suffix := liveSuffix(t)
	name, owner := "left_"+suffix, "app_left_"+suffix
	other := "leftother_" + suffix
	pg.dropLater(t, []string{name, other}, []string{owner})
	if _, err := pg.svc.Create(ctx, name, owner); err != nil {
		t.Fatal(err)
	}
	mustExec(t, pg.super, "DROP DATABASE "+name)

	// Privileges in another database mean the role is still used somewhere.
	mustExec(t, pg.super, "CREATE DATABASE "+other)
	mustExec(t, pg.super, "GRANT CREATE ON DATABASE "+other+" TO "+owner)
	var conflict postgresadmin.Conflict
	if _, err := pg.svc.Create(ctx, name, owner); !errors.As(err, &conflict) || conflict.Field != "owner" {
		t.Fatalf("create with a role in use = %v", err)
	}
	mustExec(t, pg.super, "REVOKE ALL ON DATABASE "+other+" FROM "+owner)
	created, err := pg.svc.Create(ctx, name, owner)
	if err != nil {
		t.Fatalf("create after interrupted drop: %v", err)
	}
	_ = livePGConn(t, pg.host, pg.port, name, owner, created.Password).Close(ctx)
}
