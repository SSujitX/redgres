package toolgate

import (
	"testing"
	"time"
)

func TestIssueConsumeAndRejectReuse(t *testing.T) {
	t.Parallel()
	m := NewMemory(signedIn)
	raw, err := m.Issue(ToolPgAdmin, "console")
	if err != nil || raw == "" {
		t.Fatalf("Issue: %v %q", err, raw)
	}
	token, err := m.Consume(raw, ToolPgAdmin)
	if err != nil || token == "" {
		t.Fatalf("Consume: %v", err)
	}
	if !m.ValidSession(token, ToolPgAdmin) {
		t.Fatal("session should be valid")
	}
	if _, err := m.Consume(raw, ToolPgAdmin); err == nil {
		t.Fatal("expected reused ticket to fail")
	}
	if m.ValidSession(token, ToolRedisInsight) {
		t.Fatal("session must be tool-scoped")
	}
}

func TestExpiredTicket(t *testing.T) {
	t.Parallel()
	m := NewMemory(signedIn)
	now := time.Now().UTC()
	m.now = func() time.Time { return now }
	raw, err := m.Issue(ToolRedisInsight, "console")
	if err != nil {
		t.Fatal(err)
	}
	m.now = func() time.Time { return now.Add(2 * ticketTTL) }
	if _, err := m.Consume(raw, ToolRedisInsight); err == nil {
		t.Fatal("expected expired ticket")
	}
}

func TestInvalidTool(t *testing.T) {
	t.Parallel()
	m := NewMemory(signedIn)
	if _, err := m.Issue("other", "console"); err == nil {
		t.Fatal("expected invalid tool")
	}
}

func signedIn(string) bool { return true }

func TestToolAccessEndsWithConsoleSession(t *testing.T) {
	t.Parallel()
	live := map[string]bool{"a": true, "b": true}
	m := NewMemory(func(console string) bool { return live[console] })
	open := func(console string) string {
		raw, err := m.Issue(ToolPgAdmin, console)
		if err != nil {
			t.Fatal(err)
		}
		token, err := m.Consume(raw, ToolPgAdmin)
		if err != nil {
			t.Fatal(err)
		}
		return token
	}
	first, second := open("a"), open("b")
	unused, err := m.Issue(ToolPgAdmin, "a")
	if err != nil {
		t.Fatal(err)
	}
	live["a"] = false
	if m.ValidSession(first, ToolPgAdmin) {
		t.Fatal("tool session outlived its console session")
	}
	if _, err := m.Consume(unused, ToolPgAdmin); err == nil {
		t.Fatal("ticket outlived its console session")
	}
	if !m.ValidSession(second, ToolPgAdmin) {
		t.Fatal("another console session lost its tool access")
	}
	live["a"] = true
	if m.ValidSession(first, ToolPgAdmin) {
		t.Fatal("a revoked tool session came back")
	}
}
