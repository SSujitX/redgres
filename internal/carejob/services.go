package carejob

import (
	"context"
	"errors"
	"fmt"
	"path"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/SSujitX/redgres/internal/backupops"
	"github.com/SSujitX/redgres/internal/backupwork"
	"github.com/SSujitX/redgres/internal/servercare"
)

const (
	systemctl = "/usr/bin/systemctl"
	docker    = "/usr/bin/docker"

	// clusterRecord names the PostgreSQL cluster of this install. The installer
	// writes it and only root can change it.
	clusterRecord  = "/etc/redgres/tls-targets"
	redisContainer = "redgres-redis"
	// tunnelToken is there once a domain is set up. The unit is there before.
	tunnelToken = "/var/lib/redgres/secrets/cloudflared-tunnel-token"
	// releaseLock is held by an update or rollback of Redgres, see
	// redgres_lock_releases in deploy/lib/release.sh. Missing until the first one.
	releaseLock = "/run/redgres-release/lock"
	restoreUnit = "redgres-restore.service"
	backupUnit  = "redgres-backup.service"
	// restoreJournal is there for as long as a restore has something to finish or to
	// take back, see internal/backupops.
	restoreJournal = backupwork.PrivateDir + "/journal.json"

	restartTime = 5 * time.Minute
	// Whoever takes over the console could otherwise keep the owner out by
	// restarting the server again and again.
	quietAfterStart = 10 * time.Minute
)

var clusterLine = regexp.MustCompile(`(?m)^postgres_cluster=([0-9]{1,3})/([A-Za-z0-9_.]{1,60})$`)

// unit is the systemd unit of a service, or empty when this server has none.
func (j *Job) unit(service servercare.Service) string {
	switch service {
	case servercare.ServicePostgreSQL:
		body, err := j.sys.Read(clusterRecord)
		if m := clusterLine.FindSubmatch(body); err == nil && m != nil {
			return j.sys.Family().PostgresUnit(string(m[1]), string(m[2]))
		}
	case servercare.ServicePgBouncer:
		return "pgbouncer.service"
	case servercare.ServiceTunnel:
		return "cloudflared-redgres.service"
	case servercare.ServiceRedgres:
		return "redgres.service"
	}
	return ""
}

func (j *Job) systemd() bool { return j.sys.Exists("/run/systemd/system") }

// ask runs a program that only answers.
func (j *Job) ask(ctx context.Context, program string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, questionTime)
	defer cancel()
	text := &said{}
	err := j.sys.Run(ctx, text, aptEnv, program, args...)
	if err == nil && text.cut {
		err = errors.New("said too much")
	}
	if err != nil {
		return "", fmt.Errorf("%s: %w: %.300s", program, err, clean(strings.ReplaceAll(text.String(), "\n", " ")))
	}
	return text.String(), nil
}

// properties reads what systemd knows about a unit.
func (j *Job) properties(ctx context.Context, unit string) map[string]string {
	all := map[string]string{}
	if unit == "" || !j.systemd() {
		return all
	}
	text, err := j.ask(ctx, systemctl, "show", "--property=LoadState,ActiveState,ControlGroup", unit)
	if err != nil {
		return all
	}
	for line := range strings.Lines(text) {
		key, value, _ := strings.Cut(strings.TrimSpace(line), "=")
		all[key] = value
	}
	return all
}

func (j *Job) dockerRuns(ctx context.Context) bool {
	// Asked without this, a stopped engine would start.
	return j.sys.Exists(docker) && j.properties(ctx, "docker.service")["ActiveState"] == "active"
}

// redis says whether this server has a Redis, also one whose container somebody removed: a
// restart makes it again.
func (j *Job) redis(ctx context.Context) (here, running bool) {
	if !j.dockerRuns(ctx) {
		return false, false
	}
	text, err := j.ask(ctx, docker, "container", "inspect", "--format", "{{.State.Status}}", redisContainer)
	return err == nil || j.redisGone(err), strings.TrimSpace(text) == "running"
}

// redisGone tells by what Docker answered about the container.
func (j *Job) redisGone(err error) bool {
	return err != nil && strings.Contains(err.Error(), "No such container") && j.sys.Exists(redisFile)
}

// services lists what this server has.
func (j *Job) services(ctx context.Context) []servercare.Service {
	found := []servercare.Service{}
	for _, service := range servercare.Services {
		here := false
		if service == servercare.ServiceRedis {
			here, _ = j.redis(ctx)
		} else {
			here = j.properties(ctx, j.unit(service))["LoadState"] == "loaded"
		}
		if service == servercare.ServiceTunnel {
			here = here && j.sys.Exists(tunnelToken)
		}
		if here {
			found = append(found, service)
		}
	}
	return found
}

func (j *Job) running(ctx context.Context, service servercare.Service) bool {
	if service == servercare.ServiceRedis {
		_, running := j.redis(ctx)
		return running
	}
	return j.properties(ctx, j.unit(service))["ActiveState"] == "active"
}

func (j *Job) runningServices(ctx context.Context) []servercare.Service {
	var list []servercare.Service
	for _, service := range servercare.Services {
		if j.running(ctx, service) {
			list = append(list, service)
		}
	}
	return list
}

// outdated are the services that still run what an update has replaced.
func (j *Job) outdated(ctx context.Context, here []servercare.Service) []servercare.Service {
	found := []servercare.Service{}
	for _, service := range here {
		if group := j.properties(ctx, j.unit(service))["ControlGroup"]; group != "" && j.sys.Outdated(group) {
			found = append(found, service)
		}
	}
	return found
}

// renew restarts the services that an update was to restart and that still run the
// old program. The packages do it themselves, unless the server has a policy-rc.d
// or Docker was told not to. An old Docker does not even answer its new client.
func (j *Job) renew(ctx context.Context, updated []servercare.Package, running []servercare.Service) error {
	var failed error
	for _, service := range running {
		if !slices.ContainsFunc(updated, func(p servercare.Package) bool { return slices.Contains(p.Restarts, service) }) {
			continue
		}
		units := []string{j.unit(service)}
		if service == servercare.ServiceRedis {
			units = []string{"containerd.service", "docker.service"}
		}
		units = slices.DeleteFunc(units, func(unit string) bool {
			group := j.properties(ctx, unit)["ControlGroup"]
			return group == "" || !j.sys.Outdated(group)
		})
		if len(units) == 0 {
			continue
		}
		fmt.Fprintf(j.out, "$ systemctl restart %s\n", strings.Join(units, " "))
		err := j.sys.Run(ctx, j.out, aptEnv, systemctl, append([]string{"restart"}, units...)...)
		failed = errors.Join(failed, fail(servercare.FailedService, err))
	}
	return failed
}

// redisAnswers waits for a Redis that has just started. It is up at the first look, and Docker
// starts it again and again when it cannot read its data.
func (j *Job) redisAnswers(ctx context.Context) error {
	err := j.redisImage.Answers(ctx)
	switch {
	case ctx.Err() != nil: // the server goes down
		return nil
	case errors.Is(err, backupops.ErrRedisData):
		return fail(servercare.FailedRedisData, err)
	}
	return fail(servercare.FailedService, err)
}

// wait returns when all of these run, and still do a moment later: a program that
// fails soon after its start is up at the first look. ctx ends only the wait for the
// data of Redis, which can take long.
func (j *Job) wait(ctx context.Context, list []servercare.Service) error {
	if slices.Contains(list, servercare.ServiceRedis) {
		if err := j.redisAnswers(ctx); err != nil {
			others := slices.DeleteFunc(slices.Clone(list), func(s servercare.Service) bool { return s == servercare.ServiceRedis })
			return errors.Join(j.wait(ctx, others), err)
		}
	}
	ctx = context.WithoutCancel(ctx)
	var down []string
	for start, good := time.Now(), 0; good < 2; {
		down = down[:0]
		for _, service := range list {
			if !j.running(ctx, service) {
				down = append(down, string(service))
			}
		}
		good++
		if len(down) > 0 {
			good = 0
			if time.Since(start) > j.comeBack {
				return fail(servercare.FailedService, fmt.Errorf("not running: %s", strings.Join(down, ", ")))
			}
		}
		time.Sleep(2 * j.poll)
	}
	return nil
}

// restoring says that a restore is under way. One that was cut off and that its job
// could not finish does not count: a restart can be what it needs. When systemd does not
// say what the job does, it counts as running.
func (j *Job) restoring(ctx context.Context) bool {
	var run backupwork.RestoreRun
	j.read(backupwork.RestoreRunFile, &run)
	if (run.StartedAt.IsZero() || run.EndedAt != nil) && !j.sys.Exists(restoreJournal) {
		return false
	}
	state := j.properties(ctx, restoreUnit)["ActiveState"]
	return state != "inactive" && state != "failed"
}

// inBackup says that a backup reads from this service: one that restarts under it costs all
// databases that are not saved yet.
func inBackup(service servercare.Service) bool {
	return service == servercare.ServicePostgreSQL || service == servercare.ServiceRedis
}

// cutsBackup says that installing these restarts such a service.
func cutsBackup(list []servercare.Package) bool {
	return slices.ContainsFunc(list, func(p servercare.Package) bool { return slices.ContainsFunc(p.Restarts, inBackup) })
}

func (j *Job) restart(ctx context.Context) error {
	service := j.run.Service
	if !j.systemd() {
		return fail(servercare.FailedUnsupported, errors.New("this server does not run systemd"))
	}
	if !slices.Contains(j.services(ctx), service) {
		return fail(servercare.FailedUnsupported, fmt.Errorf("there is no %s here", service))
	}
	if service == servercare.ServiceRedis {
		if err := j.mendRedis(ctx, nil); err != nil {
			return err
		}
	}
	if inBackup(service) {
		if err := j.backupOver(ctx); err != nil {
			return err
		}
	}
	j.step(servercare.StepRestarting)
	program, args := systemctl, []string{"restart", j.unit(service)}
	if service == servercare.ServiceRedis {
		// Redis writes its data when it stops. Docker would kill it after ten seconds.
		program, args = docker, []string{"container", "restart", "-t", "120", redisContainer}
		if _, err := j.ask(ctx, docker, "container", "inspect", "--format", "{{.State.Status}}", redisContainer); j.redisGone(err) {
			args = []string{"compose", "-f", redisFile, "up", "--detach", "redis"}
			fmt.Fprintln(j.out, "The container of Redis was removed, so it is made again. A network that a website of yours uses for Redis has to be connected again.")
		}
	}
	critical, cancel := context.WithTimeout(context.WithoutCancel(ctx), restartTime)
	defer cancel()
	fmt.Fprintf(j.out, "$ %s %s\n", path.Base(program), strings.Join(args, " "))
	err := j.sys.Run(critical, j.out, aptEnv, program, args...)
	j.step(servercare.StepChecking)
	down := j.wait(ctx, []servercare.Service{service})
	j.lookAtServices(context.WithoutCancel(ctx))
	return errors.Join(down, fail(servercare.FailedService, err))
}

// lookAtServices shows what a restart has changed. The rest of the last look
// still holds, and packages take much longer.
func (j *Job) lookAtServices(ctx context.Context) {
	state := j.lastState()
	if state.At.IsZero() {
		return
	}
	state.Services = j.services(ctx)
	state.RestartNeeded = j.outdated(ctx, state.Services)
	state.SettingsWait = j.settingsWait(ctx)
	if state.RebootNeeded {
		state.RebootNeeded, state.RebootFor = j.rebootNeeded(ctx)
	}
	if err := j.write(servercare.StateFile, filled(state)); err != nil {
		j.log.Warn("the services could not be written", "error", err)
	}
}

// errRestarting leaves the run open: that the server started again is what ends
// it.
var errRestarting = errors.New("the server restarts")

func (j *Job) reboot(ctx context.Context, boot Boot) error {
	if !j.systemd() {
		return fail(servercare.FailedUnsupported, errors.New("this server does not run systemd"))
	}
	if up := time.Since(boot.Since); up < quietAfterStart {
		return fail(servercare.FailedTooSoon, fmt.Errorf("the server started %s ago", up.Round(time.Second)))
	}
	// This can take minutes, and what follows has to be true when the server goes down.
	if err := j.mendRedis(ctx, nil); err != nil {
		return err
	}
	if err := j.backupOver(ctx); err != nil {
		return err
	}
	if j.packages != nil {
		if err := j.packages.Idle(ctx); err != nil {
			return err
		}
	}
	if j.sys.Exists(releaseLock) {
		if err := j.sys.Run(ctx, j.out, aptEnv, "/usr/bin/flock", "--nonblock", releaseLock, "/bin/true"); err != nil {
			return fail(servercare.FailedBusy, errors.New("Redgres is being updated"))
		}
	}
	j.step(servercare.StepRestarting)
	if err := j.sys.Run(ctx, j.out, aptEnv, systemctl, "reboot"); err != nil {
		return err
	}
	select {
	case <-ctx.Done():
		return errRestarting
	case <-time.After(j.goDown):
		return errors.New("the server did not go down")
	}
}
