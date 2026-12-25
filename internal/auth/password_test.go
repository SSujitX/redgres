package auth

import (
	"strings"
	"testing"
	"time"
)

func TestHashAndVerify(t *testing.T) {
	encoded, err := Hash("correct horse battery staple")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(encoded, "$argon2id$v=19$m=65536,t=3,p=4$") {
		t.Fatalf("unexpected encoded form: %s", encoded)
	}
	if err := Verify(encoded, "correct horse battery staple"); err != nil {
		t.Fatalf("verify correct password: %v", err)
	}
}

func TestVerifyRejectsWrongPassword(t *testing.T) {
	encoded, err := Hash("secret-password-ok")
	if err != nil {
		t.Fatal(err)
	}
	if err := Verify(encoded, "other-password-ok"); err != ErrMismatchedHash {
		t.Fatalf("got %v, want ErrMismatchedHash", err)
	}
}

func TestUniqueSaltPerHash(t *testing.T) {
	a, err := Hash("same-password-15")
	if err != nil {
		t.Fatal(err)
	}
	b, err := Hash("same-password-15")
	if err != nil {
		t.Fatal(err)
	}
	if a == b {
		t.Fatal("expected unique salts")
	}
}

func TestHashWithCustomParamsRoundTrip(t *testing.T) {
	p := Params{Memory: 32 * 1024, Time: 2, Parallelism: 2, SaltLen: 16, KeyLen: 32}
	encoded, err := HashWithParams("pw", p)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(encoded, "m=32768,t=2,p=2") {
		t.Fatalf("params not encoded: %s", encoded)
	}
	if err := Verify(encoded, "pw"); err != nil {
		t.Fatal(err)
	}
}

func TestDummyHashVerifiesWithoutErrorPath(t *testing.T) {
	if DummyHash() == "" {
		t.Fatal("dummy hash missing")
	}
	// The answer must not come faster than for a known name: a check takes many
	// milliseconds, no check takes none.
	fastest := func(check func()) time.Duration {
		best := time.Hour
		for range 3 {
			start := time.Now()
			check()
			best = min(best, time.Since(start))
		}
		return best
	}
	known := fastest(func() { _ = Verify(DummyHash(), "anything") })
	if unknown := fastest(func() { VerifyUnknown("anything") }); unknown < known/4 {
		t.Fatalf("an unknown name answers in %v, a known one in %v", unknown, known)
	}
}

// An unknown user name must cost exactly what a known one costs.
func TestDummyHashHasTheCostOfARealOne(t *testing.T) {
	real, err := Hash("a password for this test")
	if err != nil {
		t.Fatal(err)
	}
	p, salt, sum, err := decode(real)
	if err != nil {
		t.Fatal(err)
	}
	dummy, dummySalt, dummySum, err := decode(DummyHash())
	if err != nil {
		t.Fatal(err)
	}
	if dummy != p || len(dummySalt) != len(salt) || len(dummySum) != len(sum) {
		t.Fatalf("dummy %+v with %d and %d bytes, real %+v with %d and %d", dummy, len(dummySalt), len(dummySum), p, len(salt), len(sum))
	}
	if err := Verify(DummyHash(), "anything"); err != ErrMismatchedHash {
		t.Fatalf("verify = %v", err)
	}
}

func TestOnlyAHashThatRedgresCouldHaveMadeIsUsable(t *testing.T) {
	hash, err := Hash(testPassword)
	if err != nil {
		t.Fatal(err)
	}
	if !UsableHash(hash) {
		t.Errorf("an own one is not usable: %s", hash)
	}
	for from, to := range map[string]string{"m=": "m=9", "t=": "t=9", "p=": "p=9", "$argon2id$": "$argon2i$", "v=19": "v=16"} {
		if changed := strings.Replace(hash, from, to, 1); UsableHash(changed) {
			t.Errorf("usable: %s", changed)
		}
	}
	for _, other := range []string{"", testPassword, hash + "$", "$2y$10$abcdefghijklmnopqrstuv", strings.TrimRight(hash, "=") + "\n"} {
		if UsableHash(other) {
			t.Errorf("usable: %q", other)
		}
	}
}
