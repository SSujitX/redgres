package integration

import (
	"context"
	"testing"
)

// TestLiveFirstQuestionAfterARestart: a restart of PostgreSQL ends the connections that the
// console keeps, also those that it used a moment ago. The next request gets an answer.
func TestLiveFirstQuestionAfterARestart(t *testing.T) {
	live := openLiveAdmin(t, true)
	name := "again_" + liveSuffix(t)
	live.dropLater(t, []string{name}, []string{"app_" + name})
	created, err := live.svc.Create(context.Background(), name, "app_"+name)
	if err != nil {
		t.Fatal(err)
	}
	questions := map[string]func(context.Context) error{
		"reveal": func(ctx context.Context) error {
			shown, err := live.svc.Reveal(ctx, name)
			if err == nil && (shown.Password != created.Password || shown.Unchecked) {
				t.Error("the password is another one, or nobody looked whether it works")
			}
			return err
		},
		"list":    func(ctx context.Context) error { _, err := live.svc.List(ctx); return err },
		"details": func(ctx context.Context) error { _, err := live.svc.Details(ctx, name); return err },
		"tables":  func(ctx context.Context) error { _, err := live.svc.Tables(ctx, name); return err },
		"status":  live.svc.Ping,
	}
	for what, ask := range questions {
		for range 5 {
			if err := ask(t.Context()); err != nil {
				t.Fatalf("%s: %v", what, err)
			}
			ended := queryStrings(t, live.super, "SELECT pg_terminate_backend(pid, 5000)::text FROM pg_stat_activity WHERE usename = $1", live.admin)
			if len(ended) == 0 {
				t.Fatal("the console keeps no connection, so this proves nothing")
			}
			if err := ask(t.Context()); err != nil {
				t.Errorf("%s is refused after a restart: %v", what, err)
			}
		}
	}
}
