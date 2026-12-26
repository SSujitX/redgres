package carejob

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"regexp"
	"slices"
	"strings"
)

const (
	pinnedImages = currentDir + "/installer/lib/pins.sh"
	// redisFile is there when the installer brought Redis to this server.
	redisFile = "/etc/redgres/redis-compose.yml"
)

var (
	// ownRepositories are what the installer fetches images from.
	ownRepositories = []string{"redis", "dpage/pgadmin4", "redis/redisinsight"}
	composeFiles    = []string{redisFile, "/etc/redgres/expert-tools-compose.yml"}

	imageID  = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)
	imageRef = regexp.MustCompile(`^([a-z0-9][a-z0-9./_-]{0,200})(?::([A-Za-z0-9_][A-Za-z0-9_.-]{0,127})|@(sha256:[0-9a-f]{64}))$`)
	digests  = regexp.MustCompile(`sha256:[0-9a-f]{64}`)
)

type image struct {
	ID    string
	Name  string
	Tags  []string
	Bytes int64
}

// oldImages lists images of the installer that no container has and that the
// installed release does not use. An image that also has another name belongs to
// somebody else.
func (j *Job) oldImages(ctx context.Context) ([]image, error) {
	if !j.dockerRuns(ctx) {
		return nil, nil
	}
	// Without the list of the release, nothing says which images are old.
	pins, err := j.sys.Read(pinnedImages)
	if err != nil {
		return nil, ignoreMissing(err)
	}
	for _, path := range composeFiles {
		body, err := j.sys.Read(path)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return nil, err
		}
		pins = append(append(pins, '\n'), body...)
	}
	wanted := map[string]bool{}
	for _, digest := range digests.FindAllString(string(pins), -1) {
		wanted[digest] = true
	}
	ids, err := j.dockerIDs(ctx, "image", "ls", "--quiet", "--no-trunc")
	if err != nil || len(ids) == 0 {
		return nil, err
	}
	containers, err := j.dockerIDs(ctx, "container", "ls", "--all", "--quiet", "--no-trunc")
	if err != nil {
		return nil, err
	}
	if len(containers) > 0 {
		text, err := j.ask(ctx, docker, append([]string{"container", "inspect", "--format", "{{.Image}} {{.Config.Image}}"}, containers...)...)
		if err != nil {
			return nil, err
		}
		for _, word := range strings.Fields(text) {
			wanted[word] = true
			for _, digest := range digests.FindAllString(word, -1) {
				wanted[digest] = true
			}
		}
	}
	text, err := j.ask(ctx, docker, append([]string{"image", "inspect", "--format", "{{json .}}"}, ids...)...)
	if err != nil {
		return nil, err
	}
	var old []image
	for line := range strings.Lines(text) {
		var found struct {
			ID          string `json:"Id"`
			RepoTags    []string
			RepoDigests []string
			Size        int64
		}
		if err := json.Unmarshal([]byte(line), &found); err != nil {
			return nil, fmt.Errorf("docker image inspect: %w", err)
		}
		refs := append(slices.Clone(found.RepoTags), found.RepoDigests...)
		keep := !imageID.MatchString(found.ID) || wanted[found.ID] || len(refs) == 0
		for _, ref := range refs {
			m := imageRef.FindStringSubmatch(ref)
			keep = keep || m == nil || !slices.Contains(ownRepositories, m[1]) || wanted[ref] || wanted[m[3]]
		}
		if !keep {
			old = append(old, image{ID: found.ID, Name: imageName(refs[0]), Tags: found.RepoTags, Bytes: found.Size})
		}
	}
	slices.SortFunc(old, func(a, b image) int { return cmp.Or(cmp.Compare(a.Name, b.Name), cmp.Compare(a.ID, b.ID)) })
	return old, nil
}

// imageName keeps enough of a digest to tell two images apart.
func imageName(ref string) string {
	repository, digest, ok := strings.Cut(ref, "@sha256:")
	if !ok {
		return ref
	}
	return repository + "@" + digest[:12]
}

func (j *Job) dockerIDs(ctx context.Context, args ...string) ([]string, error) {
	text, err := j.ask(ctx, docker, args...)
	if err != nil {
		return nil, err
	}
	ids := strings.Fields(text)
	slices.Sort(ids)
	ids = slices.Compact(ids)
	if len(ids) > 1000 {
		return nil, errors.New("too many images or containers")
	}
	return ids, nil
}

// removeImages asks without force: Docker itself then refuses an image that a
// container uses.
func (j *Job) removeImages(ctx context.Context, list []image) error {
	var failed error
	for _, i := range list {
		names := i.Tags
		if len(names) == 0 {
			names = []string{i.ID}
		}
		fmt.Fprintf(j.out, "$ docker image rm %s\n", strings.Join(names, " "))
		one, cancel := context.WithTimeout(ctx, questionTime)
		err := j.sys.Run(one, j.out, aptEnv, docker, append([]string{"image", "rm"}, names...)...)
		cancel()
		if err != nil {
			failed = errors.Join(failed, fmt.Errorf("%s: %w", i.Name, err))
			continue
		}
		j.run.Removed++
		j.run.Freed += i.Bytes
	}
	return failed
}
