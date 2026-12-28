package audit

import (
	"context"
	"fmt"
	"testing"
	"time"
)

func TestSignInsAfter(t *testing.T) {
	store := listTestStore(t)
	now := time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)
	add := func(ago time.Duration, action, outcome, address string) int64 {
		t.Helper()
		var from any
		if address != "" {
			from = address
		}
		id := insertAt(t, store, action, now.Add(-ago).Format(time.RFC3339Nano), "admin", "admin", from)
		if _, err := store.DB.Exec(`UPDATE audit_events SET outcome = ? WHERE id = ?`, outcome, id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	const known = 90 * 24 * time.Hour
	read := func(after int64) (string, int64) {
		t.Helper()
		list, newest, err := store.SignInsAfter(t.Context(), after, known)
		if err != nil {
			t.Fatal(err)
		}
		out := ""
		for _, one := range list {
			out += fmt.Sprintf("%s %t %t", one.Address, one.OK, one.New)
			if one.Code {
				out += " at the code"
			}
			out += ", "
		}
		return out, newest
	}
	if list, newest := read(0); list != "" || newest != 0 {
		t.Errorf("an empty log gave %q up to %d", list, newest)
	}
	add(91*24*time.Hour, "owner.login", "success", "192.0.2.91")
	add(89*24*time.Hour, "owner.login", "success", "192.0.2.1")
	add(time.Hour, "owner.create", "success", "2001:db8:1:2::3")
	add(time.Hour, "owner.login", "failure", "192.0.2.66") // refused is not seen
	last := add(time.Hour, "backup.run", "success", "")
	if list, newest := read(0); list != "" || newest != last {
		t.Errorf("the first reading gave %q up to %d, want %d", list, newest, last)
	}
	if list, newest := read(last); list != "" || newest != last {
		t.Errorf("nothing new gave %q up to %d", list, newest)
	}

	add(9*time.Minute, "owner.login", "success", "192.0.2.1")
	add(8*time.Minute, "owner.login", "success", "::ffff:192.0.2.1")
	add(7*time.Minute, "owner.login", "success", "2001:db8:1:2:aaaa::9")
	add(6*time.Minute, "owner.login", "success", "2001:db8:1:3::3")
	add(5*time.Minute, "owner.login", "failure", "192.0.2.67")
	add(4*time.Minute, "owner.login.code", "failure", "192.0.2.1")
	add(4*time.Minute, "owner.login.code", NoAnswer, "192.0.2.69")
	add(4*time.Minute, "owner.login.code", "rate_limited", "192.0.2.69")
	add(4*time.Minute, "owner.logout", "success", "192.0.2.1")
	add(3*time.Minute, "owner.login", "success", "192.0.2.91")
	add(2*time.Minute, "owner.login", "success", "192.0.2.91")
	add(2*time.Minute, "owner.login", "success", "127.0.0.1")
	add(2*time.Minute, "owner.login", "success", "")
	end := add(time.Minute, "owner.login", "rate_limited", "192.0.2.66")
	want := "192.0.2.1 true false, ::ffff:192.0.2.1 true false, 2001:db8:1:2:aaaa::9 true false, 2001:db8:1:3::3 true true, " +
		"192.0.2.67 false false, 192.0.2.1 false false at the code, 192.0.2.69 false false at the code, 192.0.2.69 false false, 192.0.2.91 true true, 192.0.2.91 true false, 127.0.0.1 true false,  true false, 192.0.2.66 false false, "
	if list, newest := read(last); list != want || newest != end {
		t.Errorf("up to %d:\n got %s\nwant %s", newest, list, want)
	}

	for range maxSignIns + 3 {
		add(time.Second, "owner.login", "failure", "192.0.2.68")
	}
	list, newest, err := store.SignInsAfter(t.Context(), end, known)
	if err != nil || len(list) != maxSignIns || newest != end+maxSignIns {
		t.Fatalf("%d up to %d, %v", len(list), newest, err)
	}
	if list, newest, err = store.SignInsAfter(t.Context(), newest, known); err != nil || len(list) != 3 || newest != end+maxSignIns+3 {
		t.Fatalf("the rest is %d up to %d, %v", len(list), newest, err)
	}
	// The records of another server came back from a backup, and they are shorter.
	if list, newest := read(1_000_000); list != "" || newest != end+maxSignIns+3 {
		t.Errorf("gave %q up to %d", list, newest)
	}
	ended, cancel := context.WithCancel(t.Context())
	cancel()
	if _, _, err := store.SignInsAfter(ended, last, known); err == nil {
		t.Error("a reading that was given up says nothing")
	}
}
