package redisadmin

import (
	"context"
	"errors"
	"slices"
	"testing"
)

const testHash = "#9f86d081884c7d659a2feaa0c55ad015a3bf4f1b2b0b822cd15d6c15b0f00a08"

func TestChannelsStayBelowThePrefix(t *testing.T) {
	for _, tc := range []struct {
		name     string
		commands []string
		want     []string
	}{
		{"no command for messages", []string{"get", "unsubscribe", "pubsub|numsub"}, nil},
		{"publish", []string{"get", "publish"}, []string{"shop:*"}},
		{"patterns", []string{"psubscribe"}, []string{"shop:*", "shop:/0.celery.pidbox", "shop:/0.celeryev/*", "shop:/0.celeryev/worker.*", "shop:socket.io#/#*"}},
	} {
		if got := channelsFor("shop:*", tc.commands); !slices.Equal(got, tc.want) {
			t.Errorf("%s: %v", tc.name, got)
		}
	}
}

func TestCreateForAnApplication(t *testing.T) {
	mem := &MemoryClient{}
	svc := NewService(mem)
	got, err := svc.CreateUser(context.Background(), "shop", "shop", PresetApp, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	rules := mem.ACLSetUserCalls[0].Rules
	for _, want := range []string{"reset", "~shop:*", "resetchannels", "&shop:*", "-@all", "+EVAL", "+CLIENT|SETNAME", "+SCRIPT|LOAD"} {
		if !slices.Contains(rules, want) {
			t.Errorf("no rule %s in %v", want, rules)
		}
	}
	read, err := svc.GetUser(context.Background(), "shop")
	if err != nil || read.Preset != PresetApp || read.RuleFidelity != RuleExact || len(read.ByHand) != 0 || !slices.Equal(read.Channels, got.User.Channels) {
		t.Fatalf("read back %#v, %v", read, err)
	}
	// Another prefix takes the channels with it, and fewer commands take them away.
	if read, err := svc.UpdatePermissions(context.Background(), "shop", "store", PresetApp, "", nil, nil); err != nil || read.Channels[0] != "store:*" || read.Preset != PresetApp {
		t.Fatalf("moved %#v, %v", read, err)
	}
	if read, err := svc.UpdatePermissions(context.Background(), "shop", "store", PresetReadOnly, "", nil, nil); err != nil || len(read.Channels) != 0 || read.RuleFidelity != RuleExact {
		t.Fatalf("less %#v, %v", read, err)
	}
	if _, err := svc.CreateUser(context.Background(), "other", "other", PresetApp, QueueLists, nil); !errors.Is(err, ErrInvalidQueueKind) {
		t.Fatalf("with a queue: %v", err)
	}
}

func TestRulesByHand(t *testing.T) {
	for _, tc := range []struct {
		name, rules string
		want        []string
		fidelity    string
	}{
		{"as Redgres writes them", "~shop:* resetchannels -@all +get", nil, RuleExact},
		{"a command", "~shop:* resetchannels -@all +get +flushdb", []string{"+flushdb"}, RuleExact},
		{"a whole container", "~shop:* resetchannels -@all +client", []string{"+client"}, RuleExact},
		{"one argument", "~shop:* resetchannels -@all +config|get", []string{"+config|get"}, RuleExact},
		{"a second pattern", "~shop:* ~other:* resetchannels -@all +get", []string{"~other:*"}, RuleLimited},
		{"a pattern without a colon", "~shop* resetchannels -@all +get", []string{"~shop*"}, RuleExact},
		{"every key", "~* resetchannels -@all +get", []string{"~*"}, RuleExact},
		{"read only keys", "~shop:* %R~other:* resetchannels -@all +get", []string{"%R~other:*"}, RuleLimited},
		{"a category", "~shop:* resetchannels -@all +@read -@dangerous", []string{"+@read", "-@dangerous"}, RuleLimited},
		{"without one command", "~shop:* resetchannels -@all +@read -keys", []string{"+@read", "-keys"}, RuleLimited},
		{"a channel of others", "~shop:* resetchannels &news:* -@all +publish", []string{"&news:*"}, RuleLimited},
		{"every channel", "~shop:* &* -@all +get", []string{"&*"}, RuleLimited},
		{"a selector", "~shop:* resetchannels -@all +get (~other:* resetchannels -@all +get +set) +ping", []string{"(~other:* resetchannels -@all +get +set)"}, RuleLimited},
		{"messages without a channel", "~shop:* resetchannels -@all +publish", nil, RuleLimited},
	} {
		user, ok := parseACLLine("user shop on sanitize-payload " + testHash + " " + tc.rules)
		if !ok || !slices.Equal(user.ByHand, tc.want) || user.RuleFidelity != tc.fidelity {
			t.Errorf("%s: %q %s", tc.name, user.ByHand, user.RuleFidelity)
		}
	}
	if user, _ := parseACLLine("user default on nopass ~* &* +@all"); len(user.ByHand) != 0 {
		t.Errorf("nobody changes the protected user: %q", user.ByHand)
	}
}

func TestUpdateAsksBeforeRulesByHandGo(t *testing.T) {
	line := "user shop on sanitize-payload " + testHash + " ~shop:* resetchannels -@all +get +flushdb +config|get"
	mem := &MemoryClient{ACLLines: []string{line}}
	svc := NewService(mem)
	for _, agreed := range [][]string{nil, {"+flushdb"}} {
		_, err := svc.UpdatePermissions(context.Background(), "shop", "shop", PresetApp, "", nil, agreed)
		var byHand *ByHandError
		if !errors.As(err, &byHand) || !slices.Contains(byHand.Rules, "+config|get") || len(mem.ACLSetUserCalls) != 0 {
			t.Fatalf("agreed to %v: %v, %d changes", agreed, err, len(mem.ACLSetUserCalls))
		}
	}
	got, err := svc.UpdatePermissions(context.Background(), "shop", "shop", PresetApp, "", nil, []string{"+flushdb", "+config|get", "+gone"})
	if err != nil || got.Preset != PresetApp || len(got.ByHand) != 0 {
		t.Fatalf("%#v, %v", got, err)
	}
}

func TestOpenConnectionsEnd(t *testing.T) {
	line := "user shop on sanitize-payload " + testHash + " ~shop:* resetchannels -@all +get"
	mem := &MemoryClient{ACLLines: []string{line}, Connections: map[string]int64{"shop": 3}}
	svc := NewService(mem)
	got, err := svc.SetEnabled(context.Background(), "shop", false)
	if err != nil || got.Enabled || got.Ended == nil || *got.Ended != 3 {
		t.Fatalf("disable: %#v, %v", got, err)
	}
	if got, err := svc.SetEnabled(context.Background(), "shop", true); err != nil || got.Ended != nil || len(mem.KillCalls) != 1 {
		t.Fatalf("enable: %#v, %v, %v", got, err, mem.KillCalls)
	}
	if got, err := svc.RotateUser(context.Background(), "shop", false); err != nil || got.Ended != nil || len(mem.KillCalls) != 1 {
		t.Fatalf("rotate: %v, %v, %v", got.Ended, err, mem.KillCalls)
	}
	mem.Connections = map[string]int64{"shop": 2}
	if got, err := svc.RotateUser(context.Background(), "shop", true); err != nil || got.Ended == nil || *got.Ended != 2 {
		t.Fatalf("rotate and end: %v, %v", got.Ended, err)
	}
	// Without the right to end them the change itself stands, and nobody says that they ended.
	mem.KillErr = errors.New("NOPERM")
	if got, err := svc.SetEnabled(context.Background(), "shop", false); err != nil || got.Enabled || got.Ended != nil {
		t.Fatalf("refused: %#v, %v", got, err)
	}
}
