package main

import (
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/SSujitX/redgres/internal/bootstrap"
	"github.com/SSujitX/redgres/internal/config"
)

func TestTheSetupAddressHasALimitOnlyWhereItNeedsOne(t *testing.T) {
	for name, test := range map[string]struct {
		from string
		ttl  time.Duration
		want time.Duration
		all  bool
	}{
		"one address":                   {from: "203.0.113.7"},
		"a small network":               {from: "203.0.113.0/24"},
		"everybody":                     {want: 30 * time.Minute, all: true},
		"a network that is everybody":   {from: "0.0.0.0/0", want: 30 * time.Minute},
		"one address, with a time":      {from: "203.0.113.7", ttl: 2 * time.Hour, want: 2 * time.Hour},
		"everybody, with a longer time": {ttl: time.Hour, want: time.Hour, all: true},
	} {
		listener, err := setupListener(config.Config{BootstrapAddress: "127.0.0.1:0", BootstrapAllowFrom: test.from, BootstrapTTL: test.ttl}, http.NotFoundHandler())
		if err != nil {
			t.Fatal(err)
		}
		if got := listener.Limit(); got != test.want || listener.OpenToAll() != test.all {
			t.Errorf("%s: closes after %s, open to all %t", name, got, listener.OpenToAll())
		}
	}
	if _, err := setupListener(config.Config{BootstrapAddress: "127.0.0.1:0", BootstrapAllowFrom: "not an address"}, http.NotFoundHandler()); err == nil {
		t.Error("a list that cannot be read was accepted")
	}
}

func TestAClosingThatWasInterruptedIsFinishedAtTheStart(t *testing.T) {
	closed := config.Config{BaseURL: "https://console.example.com", CookieSecure: true, BootstrapUFWRemoveCmd: "/usr/libexec/redgres/bootstrap-ufw-remove.sh"}
	for name, test := range map[string]struct {
		change func(*config.Config)
		want   bool
	}{
		"the settings are changed, the rest is missing": {func(*config.Config) {}, true},
		"it is still open":                    {func(c *config.Config) { c.BootstrapAddress = "0.0.0.0:8989" }, false},
		"there is no helper for the firewall": {func(c *config.Config) { c.BootstrapUFWRemoveCmd = "" }, false},
		"no domain closed it":                 {func(c *config.Config) { c.BaseURL, c.CookieSecure = "http://127.0.0.1:8790", false }, false},
	} {
		cfg := closed
		cfg.SQLitePath = filepath.Join(t.TempDir(), "redgres.db")
		test.change(&cfg)
		finished, err := finishSetupClose(cfg)
		_, request := os.Stat(bootstrap.UFWRemoveRequestPath(cfg.SQLitePath))
		if err != nil || finished != test.want || bootstrap.MarkerPresent(cfg.SQLitePath) != test.want || (request == nil) != test.want {
			t.Errorf("%s: finished %t, err %v, firewall request %v", name, finished, err, request)
		}
		// The helper took the request; it is not asked again at every start.
		if test.want {
			if err := os.Remove(bootstrap.UFWRemoveRequestPath(cfg.SQLitePath)); err != nil {
				t.Fatal(err)
			}
			if again, err := finishSetupClose(cfg); again || err != nil {
				t.Errorf("%s: a second time: %t %v", name, again, err)
			}
		}
	}
}
