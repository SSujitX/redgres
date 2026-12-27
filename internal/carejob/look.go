package carejob

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"path"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/SSujitX/redgres/internal/servercare"
)

const crashes = "/var/crash"

var (
	rebootFiles = []string{"/run/reboot-required", "/run/reboot-required.pkgs"}
	// Other names in there, such as the dumps of the kernel, are left alone.
	crashName = regexp.MustCompile(`^[A-Za-z0-9_.+-]{1,200}\.(?:crash|upload|uploaded)$`)
)

// details is the plan in full.
type details struct {
	Plan    string                     `json:"plan"`
	Boot    string                     `json:"boot"`
	Updates string                     `json:"updates"`
	Clean   map[servercare.Part]string `json:"clean"`
	// Extensions has, for every extension that can be installed, the number of the
	// list of packages that the owner sees (ADR-028). It is no part of Plan: an update
	// and the installation of an extension do not stand in each other's way.
	Extensions map[string]string `json:"extensions,omitempty"`
}

// leftovers is what a clean-up would remove.
type leftovers struct {
	downloads, crashes []File
	packages           []unused
	images             []image
	// cache is what the kernel would give back, or -1 where it cannot be asked to,
	// as in many containers.
	cache int64
}

// digest gives a plan its number. Everything in it was read from this server and
// can be written as JSON.
func digest(value any) string {
	body, _ := json.Marshal(value)
	sum := sha256.Sum256(body)
	return hex.EncodeToString(sum[:16])
}

// look finds out how the server is doing and publishes it. With refresh it asks
// the package servers and GitHub first, otherwise it uses what they said last.
func (j *Job) look(ctx context.Context, boot Boot, refresh bool) error {
	j.step(servercare.StepLooking)
	old := j.lastState()
	state, d, err := j.see(ctx, boot, old, refresh)
	if err != nil {
		if errors.Is(err, context.Canceled) {
			return err
		}
		// The rest stays from the look before.
		state = old
		state.Failed = reasonOf(err)
	} else if err := j.write(detailsFile, d); err != nil {
		return err
	}
	state = filled(state)
	// Also when the look failed: this is known without it.
	for i := range state.Clean {
		if state.Clean[i].Part == servercare.PartMemory {
			state.Clean[i].After = j.memoryAfter()
		}
	}
	return errors.Join(err, j.write(servercare.StateFile, state))
}

func (j *Job) see(ctx context.Context, boot Boot, old servercare.State, refresh bool) (servercare.State, details, error) {
	state := servercare.State{At: old.At, By: j.release, Release: old.Release}
	d := details{Boot: boot.Mark, Clean: map[servercare.Part]string{}}
	var found updates
	if j.packages != nil {
		var err error
		if found, err = j.updates(ctx, refresh); err != nil {
			return state, d, err
		}
		state.Automatic = j.packages.Automatic(ctx)
	} else {
		// Without this the console would say that everything is up to date.
		state.Failed = servercare.FailedUnsupported
	}
	left, err := j.leftovers(ctx)
	if err != nil {
		return state, d, err
	}
	state.Release.Settle(j.installedRelease())
	if refresh {
		state.At = time.Now().UTC()
		state.Release = j.newest(ctx, state.Release)
	}

	state.Packages, state.HeldBack = cut(found.Packages, servercare.MaxPackages), cut(found.HeldBack, servercare.MaxPackages)
	state.PackageCount, state.RedisUnknown, state.RedisUsers = len(found.Packages), found.RedisUnknown, found.RedisUsers
	for _, p := range found.Packages {
		if p.Security {
			state.SecurityCount++
		}
	}
	d.Updates = digest(found.Packages)
	for _, part := range servercare.Parts {
		entry, what := left.describe(part)
		state.Clean = append(state.Clean, entry)
		d.Clean[part] = digest(what)
	}
	state.PostgresMajor, state.Extensions, state.Preload, d.Extensions = j.extensions(ctx)
	state.RebootNeeded, state.RebootFor = j.rebootNeeded(ctx)
	state.Services = j.services(ctx)
	state.RestartNeeded = j.outdated(ctx, state.Services)
	state.SettingsWait = j.settingsWait(ctx)
	// Somebody asked for something meanwhile, and what came last here was not asked any
	// more. It must not count as what the server is like.
	if err := ctx.Err(); err != nil {
		return state, d, err
	}
	d.Plan = digest(struct {
		Updates   string
		HeldBack  []string
		Clean     map[servercare.Part]string
		Installed string
		Latest    string
	}{d.Updates, found.HeldBack, d.Clean, state.Release.Installed, state.Release.Latest})
	state.Plan = d.Plan
	return state, d, nil
}

func (j *Job) leftovers(ctx context.Context) (l leftovers, err error) {
	if j.packages != nil {
		if l.downloads, err = j.packages.Downloads(); err != nil {
			return l, err
		}
		if l.packages, err = j.packages.Unused(ctx); err != nil {
			return l, err
		}
	}
	files, err := j.sys.Files(crashes)
	if err = ignoreMissing(err); err != nil {
		return l, err
	}
	l.crashes = slices.DeleteFunc(files, func(f File) bool { return !crashName.MatchString(f.Name) })
	l.cache = j.sys.FileCache()
	// An engine that does not answer is no reason to hide the updates.
	if l.images, err = j.oldImages(ctx); err != nil {
		j.log.Warn("old images are not known", "error", err)
		l.images = nil
	}
	return l, ctx.Err()
}

// describe says what the console shows of a part, and what has to stay the same
// until it is removed.
func (l leftovers) describe(part servercare.Part) (servercare.Unused, any) {
	entry := servercare.Unused{Part: part, Items: []string{}}
	add := func(name string, bytes int64) {
		entry.Count++
		entry.Bytes += bytes
		if len(entry.Items) < servercare.MaxItems {
			entry.Items = append(entry.Items, name)
		}
	}
	switch part {
	case servercare.PartDownloads:
		for _, f := range l.downloads {
			add(clean(path.Base(f.Name)), f.Bytes)
		}
		return entry, l.downloads
	case servercare.PartPackages:
		for _, p := range l.packages {
			add(p.Name, p.Bytes)
		}
		return entry, l.packages
	case servercare.PartImages:
		for _, i := range l.images {
			add(i.Name, i.Bytes)
		}
		return entry, l.images
	case servercare.PartMemory:
		if l.cache >= 0 {
			entry.Count, entry.Bytes = 1, l.cache
		}
		return entry, nil // it changes all the time, and that is fine
	default:
		for _, f := range l.crashes {
			add(f.Name, f.Bytes)
		}
		return entry, l.crashes
	}
}

func (j *Job) rebootNeeded(ctx context.Context) (bool, []string) {
	if j.packages == nil {
		return false, nil
	}
	needed, names := j.packages.Reboot(ctx)
	slices.Sort(names)
	return needed, cut(slices.Compact(names), servercare.MaxItems)
}

// Reboot reads what the packages of Ubuntu and Debian leave there.
func (a *apt) Reboot(context.Context) (bool, []string) {
	var names []string
	if body, err := a.sys.Read(rebootFiles[1]); err == nil {
		for line := range strings.Lines(string(body)) {
			if name := strings.TrimSpace(line); packageName.MatchString(name) {
				names = append(names, name)
			}
		}
	}
	return a.sys.Exists(rebootFiles[0]), names
}

func cut[T any](list []T, limit int) []T { return list[:min(len(list), limit)] }

// filled keeps the console from reading null where a list belongs.
func filled(s servercare.State) servercare.State {
	s.Packages = append([]servercare.Package{}, s.Packages...)
	s.HeldBack = append([]string{}, s.HeldBack...)
	s.RebootFor = append([]string{}, s.RebootFor...)
	s.RestartNeeded = append([]servercare.Service{}, s.RestartNeeded...)
	s.Services = append([]servercare.Service{}, s.Services...)
	s.Extensions = append([]servercare.Extension{}, s.Extensions...)
	if s.Clean == nil {
		for _, part := range servercare.Parts {
			entry, _ := leftovers{cache: -1}.describe(part)
			s.Clean = append(s.Clean, entry)
		}
	}
	return s
}
