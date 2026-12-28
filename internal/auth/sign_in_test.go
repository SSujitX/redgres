package auth

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/SSujitX/redgres/internal/audit"
)

func signInAt(t *testing.T, in SignedIn, now time.Time, store AttemptStore) IssuedSession {
	t.Helper()
	if err := EnsureSignIn(store.DB); err != nil {
		t.Fatal(err)
	}
	issued, err := SignIn(store.DB, in, time.Hour, 24*time.Hour, now)
	if err != nil {
		t.Fatal(err)
	}
	return issued
}

func TestSignInSaysWhatHappenedSinceTheLastOne(t *testing.T) {
	db := testDB(t)
	owner := mustOwner(t, db)
	store, log := AttemptStore{DB: db}, audit.Store{DB: db}
	now := time.Now().UTC()

	first := signInAt(t, SignedIn{Owner: owner, ClientIP: "203.0.113.7", RequestID: "a"}, now, store)
	if before, err := SignInBefore(db, first.Session); err != nil || before != (LastSignIn{}) {
		t.Fatalf("the first sign-in has one before it: %+v %v", before, err)
	}
	about := map[string]any{"username": "admin"}
	for _, event := range []struct{ action, outcome string }{
		{SignInRefused, "failure"}, {SignInRefused, "failure"}, {SignInRefused, "rate_limited"}, {CodeRefused, "failure"}, {CodeRefused, audit.NoAnswer}, {"owner.logout", "success"},
	} {
		if err := log.Record("admin", event.action, "admin", event.outcome, "x", "198.51.100.1", about); err != nil {
			t.Fatal(err)
		}
	}
	second := signInAt(t, SignedIn{Owner: owner, ClientIP: "198.51.100.9", RequestID: "b", SecondStep: "app"}, now.Add(time.Hour), store)
	before, err := SignInBefore(db, second.Session)
	if err != nil || before.ClientIP != "203.0.113.7" || before.Failed != 4 || before.HadPassword != 2 || before.At == "" {
		t.Fatalf("before %+v %v", before, err)
	}
	// A slip of the owner just before the sign-in is refused too, and no reason for a warning.
	if err := log.Record("admin", CodeRefused, "admin", "failure", "x", "198.51.100.9", about); err != nil {
		t.Fatal(err)
	}
	slip := signInAt(t, SignedIn{Owner: owner, ClientIP: "198.51.100.9", RequestID: "s", SecondStep: "app"}, time.Now().UTC(), store)
	if before, err := SignInBefore(db, slip.Session); err != nil || before.Failed != 1 || before.HadPassword != 0 {
		t.Fatalf("after a slip: %+v %v", before, err)
	}
	third := signInAt(t, SignedIn{Owner: owner, ClientIP: "198.51.100.9", RequestID: "c"}, now.Add(2*time.Hour), store)
	if before, err := SignInBefore(db, third.Session); err != nil || before.ClientIP != "198.51.100.9" || before.Failed != 0 {
		t.Fatalf("the third: %+v %v", before, err)
	}
}

func TestSignInEndsTheOtherSessionAndSaysSo(t *testing.T) {
	db := testDB(t)
	owner := mustOwner(t, db)
	store := AttemptStore{DB: db}
	now := time.Now().UTC()
	old := signInAt(t, SignedIn{Owner: owner, ClientIP: "203.0.113.7", RequestID: "a"}, now, store)
	if _, ok, err := EndedSession(db, old.RawToken, now); ok || err != nil {
		t.Fatalf("a live session is over: %v %v", ok, err)
	}
	later := now.Add(10 * time.Minute)
	fresh := signInAt(t, SignedIn{Owner: owner, ClientIP: "198.51.100.9", RequestID: "b"}, later, store)
	if _, err := LookupSession(db, old.RawToken, later); !errors.Is(err, ErrSessionNotFound) {
		t.Fatalf("two sessions at once: %v", err)
	}
	ended, ok, err := EndedSession(db, old.RawToken, later)
	if err != nil || !ok || ended.By != EndedBySignIn || ended.ClientIP != "198.51.100.9" || ended.At != later.Format(time.RFC3339Nano) {
		t.Fatalf("ended %+v %v %v", ended, ok, err)
	}
	// Nobody learns it by guessing, and it is no secret kept for ever.
	for _, token := range []string{"", "abc", fresh.RawToken} {
		if _, ok, _ := EndedSession(db, token, later); ok {
			t.Errorf("token %q has a note", token)
		}
	}
	if _, ok, _ := EndedSession(db, old.RawToken, later.Add(endedNoteLife+time.Second)); ok {
		t.Error("the note outlives a day")
	}

	if _, err := CreateOrReplaceOwner(db, "", "another-good-password", true); err != nil {
		t.Fatal(err)
	}
	if ended, ok, err := EndedSession(db, fresh.RawToken, time.Now()); err != nil || !ok || ended.By != EndedByPassword {
		t.Fatalf("a new password of root: %+v %v %v", ended, ok, err)
	}
}

func TestASessionThatRanOutGetsNoNote(t *testing.T) {
	db := testDB(t)
	owner := mustOwner(t, db)
	store := AttemptStore{DB: db}
	now := time.Now().UTC()
	old := signInAt(t, SignedIn{Owner: owner, ClientIP: "203.0.113.7", RequestID: "a"}, now, store)
	later := now.Add(3 * time.Hour) // idle after one
	signInAt(t, SignedIn{Owner: owner, ClientIP: "198.51.100.9", RequestID: "b"}, later, store)
	if _, ok, err := EndedSession(db, old.RawToken, later); ok || err != nil {
		t.Fatalf("a session that ran out was ended by another: %v %v", ok, err)
	}
}

func TestEndedNotesStayFew(t *testing.T) {
	db := testDB(t)
	owner := mustOwner(t, db)
	store := AttemptStore{DB: db}
	now := time.Now().UTC()
	for i := range 3 * maxEndedNotes {
		signInAt(t, SignedIn{Owner: owner, ClientIP: "203.0.113.7", RequestID: "a"}, now.Add(time.Duration(i)*time.Second), store)
	}
	if n := rowsOf(t, db, "session_facts"); n > maxEndedNotes+1 {
		t.Fatalf("%d rows", n)
	}
}

func TestProofOfThePassword(t *testing.T) {
	db := testDB(t)
	owner := mustOwner(t, db)
	now := time.Now().UTC()
	issued := signInAt(t, SignedIn{Owner: owner, ClientIP: "203.0.113.7", RequestID: "a"}, now, AttemptStore{DB: db})
	proved := func(sess Session, at time.Time) bool {
		t.Helper()
		ok, err := Proved(db, sess, at)
		if err != nil {
			t.Fatal(err)
		}
		return ok
	}
	if !proved(issued.Session, now.Add(ProofLife-time.Second)) || proved(issued.Session, now.Add(ProofLife)) {
		t.Fatal("the sign-in counts for 30 minutes")
	}
	later := now.Add(5 * time.Hour)
	if err := Prove(db, issued.Session, later); err != nil {
		t.Fatal(err)
	}
	if !proved(issued.Session, later.Add(ProofLife-time.Second)) || proved(issued.Session, later.Add(ProofLife)) {
		t.Fatal("a typed password counts for 30 minutes")
	}
	// After a clock that ran far ahead was set right, an old proof does not last for hours.
	if proved(issued.Session, later.Add(-time.Hour)) {
		t.Fatal("a proof from the future counts")
	}
	// The session of a setup link, or of a release before this one, has no note.
	plain, err := CreateSession(db, owner.ID, time.Hour, 24*time.Hour, now)
	if err != nil {
		t.Fatal(err)
	}
	if !proved(plain.Session, now.Add(time.Minute)) || proved(plain.Session, now.Add(ProofLife)) {
		t.Fatal("without a note the start of the session counts")
	}
	if err := Prove(db, issued.Session, later); err != nil {
		t.Fatal(err)
	}
	if n := rowsOf(t, db, "session_facts"); n != 1 {
		t.Fatalf("%d rows: a session that is gone got a new one", n)
	}
}

func TestAddressOwner(t *testing.T) {
	for address, want := range map[string]string{
		"203.0.113.7":                      "203.0.113.7",
		"::ffff:203.0.113.7":               "203.0.113.7",
		"2001:db8:1:2:3:4:5:6":             "2001:db8:1:2::/64",
		"2001:db8:1:2:ffff:ffff:ffff:ffff": "2001:db8:1:2::/64",
		"2001:db8:1:3::1":                  "2001:db8:1:3::/64",
		"fe80::1%eth0":                     "fe80::/64",
		"::1":                              "::1",
		"127.0.0.1":                        "127.0.0.1",
		"127.0.0.1 account 33":             "127.0.0.1 account 33",
		"":                                 "",
	} {
		if got := AddressOwner(address); got != want {
			t.Errorf("AddressOwner(%q) = %q, want %q", address, got, want)
		}
	}
	for address, want := range map[string]string{
		"203.0.113.7":        "203.0.113.7",
		"2001:db8:1:2:3::9":  "2001:db8:1::/48",
		"2001:db8:1:ff:3::9": "2001:db8:1::/48",
		"2001:db8:2::9":      "2001:db8:2::/48",
	} {
		if got := AddressBlock(address); got != want {
			t.Errorf("AddressBlock(%q) = %q, want %q", address, got, want)
		}
	}
	for stream, want := range map[string]string{
		reauthIPPrefix + "2001:db8:1:2:3::9": reauthIPPrefix + "2001:db8:1:2::/64",
		codeIPPrefix + "2001:db8:1:2:3::9":   codeIPPrefix + "2001:db8:1:2::/64",
		"2001:db8:1:2:3::9":                  "2001:db8:1:2::/64",
	} {
		if got := countedFor(stream); got != want {
			t.Errorf("countedFor(%q) = %q, want %q", stream, got, want)
		}
	}
}

// One customer has 2^64 addresses in IPv6, and a brake for each of them is none.
func TestOneIPv6NetworkIsOneAddress(t *testing.T) {
	db := testDB(t)
	store := AttemptStore{DB: db}
	now := time.Now().UTC()
	for i := range lockoutThreshold {
		if err := store.ReserveFailure("admin", fmt.Sprintf("2001:db8:1:2::%x", i+1), now); err != nil {
			t.Fatalf("attempt %d: %v", i+1, err)
		}
	}
	if err := store.ReserveFailure("admin", "2001:db8:1:2:aaaa::9", now); !errors.Is(err, ErrRateLimited) {
		t.Fatalf("another address of the same network: %v", err)
	}
	if err := store.ReserveFailure("admin", "2001:db8:1:3::1", now); err != nil {
		t.Fatalf("the network beside it: %v", err)
	}
}

func TestFailuresOfEverybody(t *testing.T) {
	db := testDB(t)
	owner := mustOwner(t, db)
	store := AttemptStore{DB: db}
	now := time.Now().UTC()
	signInAt(t, SignedIn{Owner: owner, ClientIP: "203.0.113.7", RequestID: "a"}, now, store)
	for i := range 6 {
		if err := store.ReserveFailure("admin", fmt.Sprintf("198.51.100.%d", i), now); err != nil {
			t.Fatal(err)
		}
	}
	for _, reserve := range []func() error{
		func() error { return store.ReserveFailure("admin", "203.0.113.7", now) },
		func() error { return store.ReserveReauthFailure("admin", "198.51.100.1", now) },
		func() error { _, err := store.ReserveCode("admin", "198.51.100.1", now); return err },
		func() error { return store.ReserveSetupFailure("198.51.100.1", now) },
		func() error { return store.ReserveFailure("admin", "127.0.0.1 account 1001", now) },
	} {
		if err := reserve(); err != nil {
			t.Fatal(err)
		}
	}
	// Those of a known address, of a signed-in owner and of codes have a brake of their own.
	if n, err := store.Failures(false, now); err != nil || n != 6 {
		t.Fatalf("failures %d %v, want 6", n, err)
	}
	if n, err := store.Failures(true, now); err != nil || n != 1 {
		t.Fatalf("failures of programs here %d %v, want 1", n, err)
	}
	if n, _ := store.Failures(false, now.Add(lockoutWindow+time.Second)); n != 0 {
		t.Fatalf("failures after the window %d", n)
	}

	for address, want := range map[string]bool{"203.0.113.7": true, "203.0.113.8": false} {
		if known, err := store.Known(address, now); err != nil || known != want {
			t.Errorf("Known(%s) = %v %v", address, known, err)
		}
	}
	if known, _ := store.Known("203.0.113.7", now.Add(knownAddressLife+time.Hour)); known {
		t.Error("an address is known for ever")
	}

	if _, err := CreateOrReplaceOwner(db, "", "another-good-password", true); err != nil {
		t.Fatal(err)
	}
	if n := rowsOf(t, db, "login_attempts"); n != 0 {
		t.Fatalf("%d counted attempts outlive a new password", n)
	}
}

func TestReleaseTakesBackOneAttemptOnly(t *testing.T) {
	db := testDB(t)
	store := AttemptStore{DB: db}
	now := time.Now().UTC()
	if err := store.ReserveFailure("admin", "198.51.100.1", now); err != nil {
		t.Fatal(err)
	}
	id, err := store.Reserve("admin", "198.51.100.1", now)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Release(id); err != nil {
		t.Fatal(err)
	}
	if n := rowsOf(t, db, "login_attempts"); n != 1 {
		t.Fatalf("%d attempts, want the first one", n)
	}
}

func TestKnownAddressesStayFew(t *testing.T) {
	db := testDB(t)
	owner := mustOwner(t, db)
	now := time.Now().UTC()
	for i := range maxKnown + 10 {
		signInAt(t, SignedIn{Owner: owner, ClientIP: fmt.Sprintf("203.0.113.%d", i), RequestID: "a"}, now.Add(time.Duration(i)*time.Second), AttemptStore{DB: db})
	}
	if n := rowsOf(t, db, "known_addresses"); n != maxKnown {
		t.Fatalf("%d known addresses", n)
	}
}

// A release before this one kept no list of addresses, but it did write the audit log.
func TestTheUpdateKnowsWhereTheOwnerSignedIn(t *testing.T) {
	db := testDB(t)
	owner := mustOwner(t, db)
	now := time.Now().UTC()
	for _, event := range []struct {
		action, outcome, address string
		ago                      time.Duration
	}{
		{"owner.login", "success", "203.0.113.7", 24 * time.Hour},
		{"owner.login", "success", "2001:db8:1:2::9", 48 * time.Hour},
		{"owner.login", "success", "127.0.0.1", time.Hour},
		{"owner.login", "failure", "198.51.100.1", time.Hour},
		{"owner.logout", "success", "198.51.100.2", time.Hour},
		{"owner.login", "success", "198.51.100.3", knownAddressLife + time.Hour},
	} {
		if err := (audit.Store{DB: db}).Record(owner.Username, event.action, owner.Username, event.outcome, "r", event.address, nil); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(`UPDATE audit_events SET created_at = ? WHERE id = (SELECT MAX(id) FROM audit_events)`, now.Add(-event.ago).Format(time.RFC3339Nano)); err != nil {
			t.Fatal(err)
		}
	}
	for range 2 {
		if err := EnsureSignIn(db); err != nil {
			t.Fatal(err)
		}
	}
	store := AttemptStore{DB: db}
	for address, want := range map[string]bool{
		"203.0.113.7": true, "2001:db8:1:2:3::4": true, "127.0.0.1": false, "198.51.100.1": false, "198.51.100.2": false, "198.51.100.3": false,
	} {
		if known, err := store.Known(address, now); err != nil || known != want {
			t.Errorf("Known(%s) = %v %v, want %v", address, known, err, want)
		}
	}
	// It is the time of that sign-in that counts, not the one of the update.
	if known, _ := store.Known("203.0.113.7", now.Add(knownAddressLife-time.Hour)); known {
		t.Error("the update made a sign-in younger")
	}
}
