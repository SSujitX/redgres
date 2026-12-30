package backupops

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/SSujitX/redgres/internal/release"
)

// patches is this Redis as the job that looks after the server sees it.
func (l *liveRedis) patches() *RedisImage {
	r := NewRedisImage()
	r.redis.container = l.container
	r.dir = filepath.Join(filepath.Dir(redisComposeFile), "backup", "private")
	return r
}

// fillForAPatch puts one of everything into Redis, and a user that is only in memory. It
// returns a check that all of that is there.
func (l *liveRedis) fillForAPatch() (whole func(when string)) {
	l.t.Helper()
	l.fillAll()
	l.do("ACL SETUSER memory on >secret +get")
	want := l.digest()
	return func(when string) {
		l.t.Helper()
		if got := l.digest(); got != want {
			l.t.Fatalf("%s: digest %s instead of %s", when, got, want)
		}
		if got := l.do("FCALL hello 0"); got != "there" {
			l.t.Errorf("%s: the function says %q", when, got)
		}
		if got := l.do("AUTH memory secret"); got != "OK" {
			l.t.Errorf("%s: the user that was in memory: %s", when, got)
		}
	}
}

func TestLiveRedisGetsAPatch(t *testing.T) {
	for series, old := range map[string]string{"8.2": redis82, "8.8": redis88} {
		t.Run(series, func(t *testing.T) {
			ctx, image := t.Context(), release.RedisImage(series)
			live := newComposedRedis(t, old)
			whole, r := live.fillForAPatch(), live.patches()
			from, to, err := r.Versions(ctx)
			if err != nil || from != release.RedisImageVersion(old) || to != release.RedisImageVersion(image) {
				t.Fatalf("%q to %q, %v", from, to, err)
			}
			if err := r.Fetch(ctx); err != nil {
				t.Fatal(err)
			}
			whole("after the download")
			if err := r.Replace(ctx); err != nil {
				t.Fatal(err)
			}
			live.is("after the change", image, series)
			whole("after the change")
			live.docker(nil, "restart", "-t", "120", live.container)
			if _, err := live.start(ctx, nil); err != nil {
				t.Fatal(err)
			}
			whole("after a restart")
			if from, to, err := r.Versions(ctx); err != nil || from+to != "" {
				t.Errorf("then %q to %q, %v", from, to, err)
			}
		})
	}
}

// The owner has given a website a network of its own with Redis in it (ADR-029, point 12). The
// compose file does not know of it.
func TestLiveRedisStaysInTheNetworkOfAWebsite(t *testing.T) {
	ctx := t.Context()
	requireDocker(t)
	const own, shop = "redgres-live-own", "redgres-live-shop"
	t.Cleanup(func() { _, _ = docker(context.Background(), nil, "network", "rm", own, shop) })
	for _, network := range []string{own, shop} {
		if err := dockerDo(ctx, "network", "create", "--internal", network); err != nil {
			t.Fatal(err)
		}
	}
	live := newComposedRedis(t, redis82)
	compose := strings.Replace(live.compose(redis82), "    network_mode: none\n", "", 1) + "networks:\n  default:\n    name: " + own + "\n    external: true\n"
	if err := live.runImage(ctx, []byte(compose), redis82); err != nil {
		t.Fatal(err)
	}
	live.docker(nil, "network", "connect", shop, live.container)
	live.badPatches()
	for _, image := range []string{patchBroken, release.RedisImage("8.2")} { // first back to the version from before
		imageOf = func(string) string { return image }
		if err := live.patches().Replace(ctx); (err != nil) != (image == patchBroken) {
			t.Fatalf("%s: %v", image, err)
		}
		if got := live.networks(ctx); !slices.Equal(got, []string{own, shop}) {
			t.Errorf("%s: it is in %q", image, got)
		}
	}
}

// Applications go on while Redis is changed. What Redis has confirmed to them is there.
func TestLiveRedisGetsAPatchWhileItIsUsed(t *testing.T) {
	live := newComposedRedis(t, redis82)
	live.fillForAPatch()
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	confirmed, done := 0, make(chan struct{})
	go func() {
		defer close(done)
		for ctx.Err() == nil {
			answer, err := live.ask(ctx, "INCR shop:count\nSET shop:temporary 1 PX 5\nSET shop:x 1\nDEL shop:x")
			if err != nil {
				continue
			}
			first, _, _ := strings.Cut(answer, "\n")
			if n, err := strconv.Atoi(first); err == nil {
				confirmed = n
			}
		}
	}()
	err := live.patches().Replace(t.Context())
	stop()
	<-done
	if err != nil {
		t.Fatal(err)
	}
	live.is("after the change", release.RedisImage("8.2"), "8.2")
	if got, err := strconv.Atoi(live.do("GET shop:count")); err != nil || got < confirmed || confirmed == 0 {
		t.Errorf("Redis counted to %d and has %d, %v", confirmed, got, err)
	}
}

// Versions of Redis that do not work.
const (
	patchOther  = "redis:8.2.99999" // it has another version than its name says
	patchBroken = "redis:8.2.99998" // it ends at once
	patchRotten = "redis:8.2.99997" // Docker cannot start it
)

// badPatches makes these images from the one that runs.
func (l *liveRedis) badPatches() {
	l.t.Helper()
	l.t.Cleanup(func() {
		imageOf = release.RedisImage
		_, _ = docker(context.Background(), nil, "rmi", patchOther, patchBroken, patchRotten)
	})
	l.docker(nil, "tag", redis82, patchOther)
	l.docker(nil, "commit", `--change=ENTRYPOINT ["sh", "-c", "echo The kernel is too old; echo \"Bad 'requirepass hunter2'\" >&2; exit 1"]`, l.container, patchBroken)
	l.docker(nil, "commit", `--change=ENTRYPOINT ["/no/program"]`, l.container, patchRotten)
}

func TestLiveRedisGoesBackToTheVersionBefore(t *testing.T) {
	ctx := t.Context()
	live := newComposedRedis(t, redis82)
	whole := live.fillForAPatch()
	live.badPatches()
	for image, says := range map[string][]string{
		patchOther:  {`has version "8.2.9"`, "Ready to accept connections"},
		patchBroken: {"starts again and again", "\n  The kernel is too old", "\n  Bad [hidden]"},
		patchRotten: {"make the container of Redis again", "/no/program"},
	} {
		imageOf = func(string) string { return image }
		if from, to, err := live.patches().Versions(ctx); err != nil || from != "8.2.9" || "redis:"+to != image {
			t.Errorf("%s: %q to %q, %v", image, from, to, err)
		}
		err := live.patches().Replace(ctx)
		if err == nil || errors.Is(err, ErrRedisDown) || strings.Contains(err.Error(), "hunter2") {
			t.Errorf("%s: %v", image, err)
		}
		for _, said := range append(says, "so 8.2.9 runs again") {
			if err != nil && !strings.Contains(err.Error(), said) {
				t.Errorf("%s: %q is not in: %v", image, said, err)
			}
		}
		live.is("after "+image, redis82, "8.2")
		whole("after " + image)
	}

	// The power went before the new image was on the disk as a whole.
	if err := errors.Join(writeRecord(live.patches().note(), imageChange{From: redis82, To: patchRotten}), writeImage([]byte(live.compose(redis82)), patchRotten)); err != nil {
		t.Fatal(err)
	}
	live.docker(nil, "rm", "--force", live.container)
	if err := live.makeAgain(ctx); err == nil {
		t.Fatal("Docker starts an image without a program")
	}
	if from, to, err := live.patches().Versions(ctx); err != nil || from != "8.2.9" || "redis:"+to != imageOf("8.2") {
		t.Errorf("after a cut: %q to %q, %v", from, to, err)
	}
	if _, err := live.start(ctx, nil); err != nil {
		t.Fatal(err)
	}
	live.is("after a cut", redis82, "8.2")
	whole("after a cut")
}

// The same for a patch that does not work: killed anywhere on its way back, the next look
// has Redis run as before.
func TestLiveRedisGoesBackAfterAKill(t *testing.T) {
	ctx := t.Context()
	live := newComposedRedis(t, redis82)
	whole := live.fillForAPatch()
	live.do("ACL SAVE")
	live.badPatches()
	killable(t)
	job := []string{"back", live.container, live.cfg.RedisAdminURLFile, filepath.Dir(redisComposeFile)}
	calls, ended := killAt(t, 0, "never", job...)
	first := slices.Index(calls, "logs")
	if !ended || first < 10 {
		t.Fatalf("the calls were %v", calls)
	}
	imageOf = func(string) string { return patchBroken }
	killed := 0
	for at := first; at <= len(calls); at++ {
		mode := []string{"before", "during", "later"}[at%3]
		if _, ended := killAt(t, at, mode, job...); !ended {
			killed++
		}
		where := fmt.Sprintf("%s call %d of %d (%s)", mode, at, len(calls), calls[at-1])
		if from, to, err := live.patches().Versions(ctx); err != nil || from != "8.2.9" || "redis:"+to != patchBroken {
			t.Fatalf("%s: %q to %q, %v", where, from, to, err)
		}
		if _, err := live.start(ctx, nil); err != nil {
			t.Fatalf("%s: %v", where, err)
		}
		live.is(where, redis82, "8.2")
		whole(where)
	}
	// How often it looks at Redis before that is there differs, so the end can move.
	if t.Logf("killed %d times, from call %d to %d", killed, first, len(calls)); killed < 5 {
		t.Error("that is no proof")
	}
}

// Killed anywhere, the next look has Redis run again, and the next call brings the patch.
func TestLiveRedisGetsAPatchAfterAKill(t *testing.T) {
	ctx, image := t.Context(), release.RedisImage("8.2")
	live := newComposedRedis(t, redis82)
	whole := live.fillForAPatch()
	live.do("ACL SAVE")
	if err := pullImage(ctx, image); err != nil { // so the first try makes the same calls as the others
		t.Fatal(err)
	}
	killable(t)
	job := []string{"patch", live.container, live.cfg.RedisAdminURLFile, filepath.Dir(redisComposeFile)}
	calls, ended := killAt(t, 0, "never", job...)
	first := slices.Index(calls, "compose") - 4 // it asks, stops, removes and looks before
	if !ended || first < 10 {
		t.Fatalf("the calls were %v", calls)
	}
	live.is("without a kill", image, "8.2")
	for at := first; at <= len(calls); at++ {
		for _, mode := range []string{"before", "during", "later"} {
			if err := live.runImage(ctx, []byte(live.compose(redis82)), redis82); err != nil {
				t.Fatal(err)
			}
			if _, ended := killAt(t, at, mode, job...); ended && at < len(calls)-2 {
				t.Fatalf("it ended before call %d of %d", at, len(calls))
			}
			where := fmt.Sprintf("%s call %d (%s)", mode, at, calls[at-1])
			from, to, err := live.patches().Versions(ctx)
			if err != nil {
				t.Fatalf("%s: %v", where, err)
			}
			if _, err := live.start(ctx, nil); err != nil {
				t.Fatalf("%s: after the look: %v", where, err)
			}
			whole(where + ", after the look")
			if err := live.patches().Replace(ctx); err != nil {
				t.Fatalf("%s: %q to %q: %v", where, from, to, err)
			}
			live.is(where, image, "8.2")
			whole(where)
		}
	}
}
