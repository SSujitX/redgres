package integration

import (
	"bytes"
	"context"
	"crypto/rand"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/SSujitX/redgres/internal/redisadmin"
)

const mariadbImage = "mariadb:11.8.10@sha256:2b25eed044d8a905fc485627cd479a424b44561ae5f5a39b63cc3e89edbb20d8"

// Programs with their real libraries, in integration/libraries. Each signs in as a user of its
// own with the preset for applications, and with the setting for its prefix that the
// documentation of the console names. refused is all that Redis may have to refuse them.
var libraries = []struct {
	name, folder string
	command      []string
	refused      []string
	// keys is whether something of it has to be in Redis at the end.
	keys bool
}{
	{name: "bullmq", folder: "bullmq", refused: []string{"command client|list"}, keys: true},
	{name: "celery", folder: "celery", refused: []string{"command flushdb", "command keys"}, keys: true},
	{name: "laravel", folder: "laravel", refused: []string{"command flushdb"}, keys: true},
	{name: "rails", folder: "rails", refused: []string{"channel subscribe _action_cable_internal"}, keys: true},
	{name: "sidekiq", folder: "rails", command: []string{"bundle", "exec", "ruby", "sidekiq.rb"}, refused: []string{"key lpush queue:…", "key sadd queues"}},
	{name: "wordpress", folder: "wordpress", refused: []string{"command flushdb"}, keys: true},
}

// TestLiveRedisLibraries needs Docker and a Redis on a network of it, as scripts/redis-libraries-check.sh
// makes them. Where the documentation says that a library does not fit, this fails when it does.
func TestLiveRedisLibraries(t *testing.T) {
	network := os.Getenv("REDGRES_TEST_LIBRARIES_NETWORK")
	if network == "" {
		t.Skip("REDGRES_TEST_LIBRARIES_NETWORK not set")
	}
	svc, _ := openLiveRedis(t)
	docker := func(ctx context.Context, env []string, args ...string) (string, error) {
		var out bytes.Buffer
		run := exec.CommandContext(ctx, "docker", args...)
		run.Env, run.Stdout, run.Stderr = append(os.Environ(), env...), &out, &out
		err := run.Run()
		return out.String(), err
	}
	for _, library := range libraries {
		t.Run(library.name, func(t *testing.T) {
			t.Parallel()
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute)
			defer cancel()
			began := time.Now()
			// The two programs in one folder build it at the same time, and Docker does it once.
			image := network + "-" + library.name
			if out, err := docker(ctx, nil, "build", "-q", "-t", image, "libraries/"+library.folder); err != nil {
				t.Fatalf("build: %v\n%s", err, out)
			}
			built := time.Since(began)
			name := "check-" + library.name
			made, err := svc.CreateUser(ctx, name, name, redisadmin.PresetApp, "", nil)
			if err != nil {
				t.Fatal(err)
			}
			defer svc.DeleteUser(context.Background(), name)
			env := []string{"PREFIX=" + name, "REDIS_URL=redis://" + name + ":" + made.Password + "@redgres-redis:6379/0"}
			args := []string{"run", "--rm", "--network", network, "-e", "PREFIX", "-e", "REDIS_URL"}
			if library.name == "wordpress" {
				database := network + "-mariadb"
				password := rand.Text()
				env = append(env, "MARIADB_HOST="+database, "MARIADB_PASSWORD="+password, "MARIADB_ROOT_PASSWORD="+password)
				if out, err := docker(ctx, env, "run", "-d", "--rm", "--name", database, "--network", network, "-e", "MARIADB_ROOT_PASSWORD", "-e", "MARIADB_DATABASE=wordpress", mariadbImage); err != nil {
					t.Fatalf("MariaDB: %v\n%s", err, out)
				}
				defer docker(context.Background(), nil, "rm", "-f", "-v", database)
				for ctx.Err() == nil {
					if _, err := docker(ctx, nil, "exec", database, "healthcheck.sh", "--connect", "--innodb_initialized"); err == nil {
						break
					}
					time.Sleep(time.Second)
				}
				args = append(args, "-e", "MARIADB_HOST", "-e", "MARIADB_PASSWORD")
			}
			began = time.Now()
			out, err := docker(ctx, env, append(append(args, image), library.command...)...)
			out = strings.ReplaceAll(out, made.Password, "PASSWORD")
			t.Logf("built in %s, ran %s\n%s", built.Round(time.Second), time.Since(began).Round(time.Second), out)
			if err != nil || !strings.HasSuffix(strings.TrimSpace(out), "done") {
				t.Errorf("it ended with %v", err)
			}
			refusals, err := svc.Refused(ctx, name)
			if err != nil {
				t.Fatal(err)
			}
			var refused []string
			for _, one := range refusals {
				refused = append(refused, strings.TrimSpace(fmt.Sprintf("%s %s %s", one.Reason, one.Command, one.NameStart)))
			}
			slices.Sort(refused)
			if refused = slices.Compact(refused); !slices.Equal(refused, library.refused) {
				t.Errorf("Redis refused %q, and the documentation knows of %q", refused, library.refused)
			}
			keys, err := svc.UserKeys(ctx, name)
			if err != nil || (keys.Keys > 0) != library.keys {
				t.Errorf("it left %+v, %v", keys, err)
			}
		})
	}
}
