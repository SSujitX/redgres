package auth

import (
	"testing"

	"github.com/SSujitX/redgres/internal/audit"
)

// A restore that was cut off after the account came brings it once more.
func TestTheSameOwnerIsBroughtOnlyOnce(t *testing.T) {
	db := testDB(t)
	hash, err := HashOwnerPassword("alice", testPassword)
	if err != nil {
		t.Fatal(err)
	}
	// The log of the old server is here before the account.
	if err := (audit.Store{DB: db}).Record("alice", "owner.login", "alice", "success", "of-the-old-server", "203.0.113.7", nil); err != nil {
		t.Fatal(err)
	}
	for _, when := range []string{"at first", "once more"} {
		if err := BringOwner(db, RestoredOwner{Username: "alice", PasswordHash: hash, RequestID: "restore-1"}); err != nil {
			t.Fatalf("%s: %v", when, err)
		}
		if owners, addresses := rowsOf(t, db, "owners"), rowsOf(t, db, "known_addresses"); owners != 1 || addresses != 0 {
			t.Errorf("%s: %d owners, and %d addresses of the old server", when, owners, addresses)
		}
	}
}
