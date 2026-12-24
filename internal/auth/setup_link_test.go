package auth

import (
	"bytes"
	"database/sql"
	"encoding/base64"
	"errors"
	"sync"
	"testing"
	"time"
)

func setupDB(t *testing.T) *sql.DB {
	t.Helper()
	db := testDB(t)
	for range 2 { // the console and the command both do it
		if err := EnsureSetupLink(db); err != nil {
			t.Fatal(err)
		}
	}
	return db
}

func newSetupLink(t *testing.T, db *sql.DB, now time.Time) string {
	t.Helper()
	token, hash, err := NewSetupToken()
	if err != nil {
		t.Fatal(err)
	}
	if err := StoreSetupLink(db, hash, now); err != nil {
		t.Fatal(err)
	}
	return token
}

func setupOwner() SetupOwner {
	return SetupOwner{Username: " Admin ", PasswordHash: "a hash", ClientIP: "203.0.113.9", RequestID: "aabbccddeeff00112233445566778899"}
}

func rowsOf(t *testing.T, db *sql.DB, table string) (n int) {
	t.Helper()
	if err := db.QueryRow(`SELECT COUNT(*) FROM ` + table).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestSetupTokenIs256RandomBitsAndStoredAsAHash(t *testing.T) {
	db := setupDB(t)
	token := newSetupLink(t, db, time.Now())
	raw, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil || len(raw) != 32 || len(token) != 43 {
		t.Fatalf("token of %d characters, %d bytes: %v", len(token), len(raw), err)
	}
	var stored []byte
	if err := db.QueryRow(`SELECT token_hash FROM setup_link`).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(stored, HashToken(token)) || bytes.Contains(stored, []byte(token)) {
		t.Fatalf("stored %x", stored)
	}
}

func TestASetupLinkEnds(t *testing.T) {
	db, now := setupDB(t), time.Date(2026, 12, 24, 10, 0, 0, 0, time.UTC)
	token := newSetupLink(t, db, now)
	for name, tt := range map[string]struct {
		token string
		at    time.Time
		good  bool
	}{
		"at once":                       {token, now, true},
		"a second before the end":       {token, now.Add(SetupLinkLife - time.Second), true},
		"at the end":                    {token, now.Add(SetupLinkLife), false},
		"a day later":                   {token, now.Add(24 * time.Hour), false},
		"when the clock was set back":   {token, now.Add(-time.Hour), false},
		"another token":                 {newToken(t), now, false},
		"nothing":                       {"", now, false},
		"one character less":            {token[:42], now, false},
		"one character more":            {token + "A", now, false},
		"the hash instead of the token": {string(HashToken(token)), now, false},
	} {
		err := CheckSetupLink(db, tt.token, tt.at)
		if tt.good != (err == nil) || err != nil && !errors.Is(err, ErrSetupLink) {
			t.Errorf("%s: %v", name, err)
		}
		if tt.good {
			continue
		}
		if _, err := CreateOwnerWithLink(db, tt.token, setupOwner(), time.Hour, time.Hour, tt.at); !errors.Is(err, ErrSetupLink) {
			t.Errorf("%s made an owner: %v", name, err)
		}
	}
	if owners, links := rowsOf(t, db, "owners"), rowsOf(t, db, "setup_link"); owners != 0 || links != 1 {
		t.Fatalf("%d owners, %d links", owners, links)
	}
}

func newToken(t *testing.T) string {
	t.Helper()
	token, _, err := NewSetupToken()
	if err != nil {
		t.Fatal(err)
	}
	return token
}

func TestANewSetupLinkReplacesTheOneBefore(t *testing.T) {
	db, now := setupDB(t), time.Now()
	first, second := newSetupLink(t, db, now), newSetupLink(t, db, now)
	if rowsOf(t, db, "setup_link") != 1 {
		t.Fatal("more than one link")
	}
	if err := CheckSetupLink(db, first, now); !errors.Is(err, ErrSetupLink) {
		t.Fatalf("the first link: %v", err)
	}
	if err := CheckSetupLink(db, second, now); err != nil {
		t.Fatalf("the second link: %v", err)
	}
}

func TestASetupLinkMakesOneOwner(t *testing.T) {
	db, now := setupDB(t), time.Now()
	token := newSetupLink(t, db, now)
	issued, err := CreateOwnerWithLink(db, token, setupOwner(), time.Hour, 2*time.Hour, now)
	if err != nil {
		t.Fatal(err)
	}
	session, err := LookupSession(db, issued.RawToken, now)
	if err != nil || session.Username != "admin" || issued.Username != "admin" || !CSRFValid(session.CSRFHash, issued.RawCSRF) {
		t.Fatalf("session %+v, %v", session, err)
	}
	if rowsOf(t, db, "setup_link") != 0 {
		t.Fatal("the link is still there")
	}
	var actor, target, outcome, ip, request, metadata string
	if err := db.QueryRow(`SELECT actor, target, outcome, client_ip, request_id, metadata FROM audit_events WHERE action = 'owner.create'`).
		Scan(&actor, &target, &outcome, &ip, &request, &metadata); err != nil {
		t.Fatal(err)
	}
	if actor != "admin" || target != "admin" || outcome != "success" || ip != "203.0.113.9" || request != setupOwner().RequestID || metadata != `{"how":"browser","username":"admin"}` {
		t.Fatalf("event %s %s %s %s %s %s", actor, target, outcome, ip, request, metadata)
	}

	if _, err := CreateOwnerWithLink(db, token, setupOwner(), time.Hour, time.Hour, now); !errors.Is(err, ErrSetupLink) {
		t.Fatalf("the link worked twice: %v", err)
	}
	_, hash, _ := NewSetupToken()
	if err := StoreSetupLink(db, hash, now); !errors.Is(err, ErrOwnerExists) {
		t.Fatalf("a link for a server with an owner: %v", err)
	}
	if rowsOf(t, db, "setup_link") != 0 {
		t.Fatal("the refused link was stored")
	}
}

// The link of before does not open a server whose owner was made on the command line.
func TestAnOwnerFromTheCommandLineEndsTheSetupLink(t *testing.T) {
	db, now := setupDB(t), time.Now()
	token := newSetupLink(t, db, now)
	mustOwner(t, db)
	if err := CheckSetupLink(db, token, now); !errors.Is(err, ErrSetupLink) {
		t.Fatalf("check: %v", err)
	}
	if _, err := CreateOwnerWithLink(db, token, setupOwner(), time.Hour, time.Hour, now); !errors.Is(err, ErrSetupLink) {
		t.Fatalf("create: %v", err)
	}
	if rowsOf(t, db, "owners") != 1 {
		t.Fatal("a second owner")
	}
}

// Whatever step fails, nothing of the others stays.
func TestSetupIsAllOrNothing(t *testing.T) {
	for _, table := range []string{"audit_events", "sessions", "owners"} {
		t.Run(table, func(t *testing.T) {
			db, now := setupDB(t), time.Now()
			token := newSetupLink(t, db, now)
			if _, err := db.Exec(`CREATE TRIGGER refuse BEFORE INSERT ON ` + table + ` BEGIN SELECT RAISE(ABORT, 'refused'); END`); err != nil {
				t.Fatal(err)
			}
			if _, err := CreateOwnerWithLink(db, token, setupOwner(), time.Hour, time.Hour, now); err == nil || errors.Is(err, ErrSetupLink) {
				t.Fatalf("err = %v", err)
			}
			for other, want := range map[string]int{"owners": 0, "sessions": 0, "audit_events": 0, "setup_link": 1} {
				if got := rowsOf(t, db, other); got != want {
					t.Errorf("%s has %d rows", other, got)
				}
			}
			if _, err := db.Exec(`DROP TRIGGER refuse`); err != nil {
				t.Fatal(err)
			}
			if _, err := CreateOwnerWithLink(db, token, setupOwner(), time.Hour, time.Hour, now); err != nil {
				t.Fatalf("the link does not work any more: %v", err)
			}
		})
	}
}

func TestTwoRequestsMakeOneOwner(t *testing.T) {
	db, now := setupDB(t), time.Now()
	token := newSetupLink(t, db, now)
	errs := make([]error, 8)
	var wait sync.WaitGroup
	for i := range errs {
		wait.Go(func() { _, errs[i] = CreateOwnerWithLink(db, token, setupOwner(), time.Hour, time.Hour, now) })
	}
	wait.Wait()
	made := 0
	for _, err := range errs {
		if err == nil {
			made++
		} else if !errors.Is(err, ErrSetupLink) {
			t.Errorf("err = %v", err)
		}
	}
	if owners := rowsOf(t, db, "owners"); made != 1 || owners != 1 {
		t.Fatalf("%d requests made %d owners", made, owners)
	}
}

func TestSetupAttemptsDoNotLockTheSignIn(t *testing.T) {
	db, now := setupDB(t), time.Now()
	store := AttemptStore{DB: db}
	const ip = "203.0.113.9"
	var last error
	for range 40 {
		last = store.ReserveSetupFailure(ip, now)
	}
	if RateLimitRemaining(last) <= 0 {
		t.Fatalf("the setup page has no limit: %v", last)
	}
	if err := store.ReserveSetupFailure("203.0.113.10", now); err != nil {
		t.Fatalf("another address is locked too: %v", err)
	}
	for _, name := range []string{"admin", setupName} {
		if left, err := store.LockoutRemaining(name, ip, now); err != nil || left != 0 {
			t.Fatalf("the sign-in of %s waits %v, %v", name, left, err)
		}
		if left, err := store.ReauthLockoutRemaining(name, ip, now); err != nil || left != 0 {
			t.Fatalf("the owner password of %s waits %v, %v", name, left, err)
		}
	}
	if left, err := store.IPLockoutRemaining(ip, now); err != nil || left != 0 {
		t.Fatalf("the address waits %v, %v", left, err)
	}
	if err := store.RecordSetupSuccess(ip, now); err != nil {
		t.Fatal(err)
	}
	if err := store.ReserveSetupFailure(ip, now); err != nil {
		t.Fatalf("after a good link: %v", err)
	}
}
