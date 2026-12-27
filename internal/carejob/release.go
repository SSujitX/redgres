package carejob

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"regexp"
	"strings"

	"github.com/SSujitX/redgres/internal/servercare"
)

const (
	// This page leads to the one of the newest release. The API of GitHub says it too, but
	// answers one address only 60 times an hour, which servers that share one soon reach.
	latestRelease = "https://github.com/SSujitX/redgres/releases/latest"
	releasePage   = "https://github.com/SSujitX/redgres/releases/tag/v"
	currentDir    = "/opt/redgres/current"
	upgradeScript = currentDir + "/installer/upgrade.sh"
	// The update replaces the release that the script came with.
	scriptCopy = servercare.Dir + "/upgrade.sh"
)

var plainVersion = regexp.MustCompile(`^[0-9]{1,6}\.[0-9]{1,6}\.[0-9]{1,6}$`)

// newest asks GitHub, as upgrade.sh does. The version that is installed here is
// not part of the question.
func (j *Job) newest(ctx context.Context, known servercare.Release) servercare.Release {
	version, err := j.latest(ctx)
	if err != nil {
		j.log.Warn("the newest release is not known", "error", err)
		known.Latest, known.Newer, known.Failed = "", false, servercare.FailedOffline
		return known
	}
	return j.withNotes(ctx, known, version)
}

func (j *Job) latest(ctx context.Context) (string, error) {
	page, err := j.sys.LeadsTo(ctx, latestRelease)
	if err != nil {
		return "", fail(servercare.FailedOffline, err)
	}
	version := strings.TrimPrefix(page, releasePage)
	if !plainVersion.MatchString(version) {
		return "", fail(servercare.FailedOffline, errors.New("GitHub named no version"))
	}
	return version, nil
}

func (j *Job) installedRelease() string {
	body, err := j.sys.Read(currentDir + "/VERSION")
	version := strings.TrimSpace(string(body))
	if err != nil || !servercare.IsVersion(version) {
		return ""
	}
	return version
}

func (j *Job) upgrade(ctx context.Context, boot Boot) error {
	j.step(servercare.StepLooking)
	want := j.run.Version
	latest, err := j.latest(ctx)
	if err != nil {
		return err
	}
	if latest != want || !servercare.Newer(want, j.installedRelease()) {
		state := j.lastState()
		state.Release = j.withNotes(ctx, state.Release, latest)
		if err := j.write(servercare.StateFile, filled(state)); err != nil {
			return err
		}
		return errors.Join(fail(servercare.FailedChanged, fmt.Errorf("the newest release is %s", latest)), j.look(ctx, boot, false))
	}
	script, err := j.sys.Read(upgradeScript)
	if errors.Is(err, fs.ErrNotExist) {
		return fail(servercare.FailedUnsupported, errors.New("the installed release came without its upgrade script"))
	}
	if err != nil {
		return err
	}
	if err := j.sys.Write(scriptCopy, script, 0o700); err != nil {
		return err
	}
	defer j.sys.Remove(scriptCopy)
	j.forget()
	j.step(servercare.StepInstalling)
	// It ends this server's console, and must come to its end also when the server
	// goes down: it takes back what does not work.
	critical, cancel := context.WithTimeout(context.WithoutCancel(ctx), installTime)
	defer cancel()
	err = j.sys.Run(critical, j.out, aptEnv, "/bin/bash", "-p", scriptCopy, "--expect", want)
	if got := j.installedRelease(); err == nil && got != want {
		err = fmt.Errorf("version %s is installed", got)
	}
	j.step(servercare.StepChecking)
	down := j.wait(critical, []servercare.Service{servercare.ServiceRedgres})
	j.lookAgain(critical, boot)
	// upgrade_failed says that the old release runs.
	return errors.Join(down, fail(servercare.FailedUpgrade, err))
}
