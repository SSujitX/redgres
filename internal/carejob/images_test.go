package carejob

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"
)

func TestOldImages(t *testing.T) {
	id := func(c string) string { return "sha256:" + strings.Repeat(c, 64) }
	var images []string
	add := func(c string, tags, digests string) {
		images = append(images, fmt.Sprintf(`{"Id":%q,"RepoTags":[%s],"RepoDigests":[%s],"Size":10}`, id(c), tags, digests))
	}
	add("0", ``, `"redis@`+id("a")+`"`)              // pinned by the release
	add("1", `"redis:7.4.1"`, `"redis@`+id("1")+`"`) // old
	add("2", ``, `"dpage/pgadmin4@`+id("2")+`"`)     // old, by digest only
	add("3", `"redis:7.2.0"`, ``)                    // a stopped container has it
	add("4", `"redis:6", "mine/redis:6"`, ``)        // somebody else names it too
	add("5", `"postgres:18"`, ``)                    // not ours
	add("6", ``, ``)                                 // no name: a build of somebody
	add("8", ``, `"redis/redisinsight@`+id("b")+`"`) // a compose file names it
	add("9", `"registry.example/redis:7"`, ``)       // the same name elsewhere
	add("c", `"redis:7.0; reboot"`, ``)              // not a name
	add("d", ``, `"redis@`+id("d")+`"`)              // a container names its digest
	add("e", `"redis:7.1.0"`, ``)                    // a container names it
	s := newServer(t)
	s.sys.files[composeFiles[1]] = "    image: redis/redisinsight:3@" + id("b") + "\n"
	before := s.sys.program
	s.sys.program = func(ctx context.Context, out io.Writer, line string) error {
		switch {
		case strings.HasPrefix(line, "docker image ls"), strings.HasPrefix(line, "docker container ls"):
			fmt.Fprintln(out, "x")
		case strings.HasPrefix(line, "docker container inspect --format {{.Image}}"):
			fmt.Fprintln(out, id("3"), "redis:latest") // the name has moved on
			fmt.Fprintln(out, "none", "redis:7.1.0")
			fmt.Fprintln(out, "none", "redis:7@"+id("d"))
		case strings.HasPrefix(line, "docker image inspect"):
			fmt.Fprintln(out, strings.Join(images, "\n"))
		case strings.HasPrefix(line, "docker image rm sha256"):
			return errors.New("in use")
		default:
			return before(ctx, out, line)
		}
		return nil
	}
	old, err := s.oldImages(t.Context())
	if err != nil || len(old) != 2 || old[0].Name != "dpage/pgadmin4@222222222222" || old[1].Name != "redis:7.4.1" {
		t.Fatalf("%+v %v", old, err)
	}
	if err := s.removeImages(t.Context(), old); err == nil || s.run.Removed != 1 || s.run.Freed != 10 || s.sys.did("force") {
		t.Errorf("%v %+v", err, s.run)
	}

	// Without the list of the release nobody knows what is old.
	delete(s.sys.files, pinnedImages)
	if old, err := s.oldImages(t.Context()); err != nil || len(old) > 0 {
		t.Errorf("%v %v", old, err)
	}
	// A question to an engine that does not run would start it.
	s.sys.files[pinnedImages], s.sys.ran, s.down = "", nil, []string{"docker.service"}
	if old, err := s.oldImages(t.Context()); err != nil || len(old) > 0 || s.sys.did("docker image") {
		t.Errorf("%v %v %q", old, err, s.sys.ran)
	}
}
