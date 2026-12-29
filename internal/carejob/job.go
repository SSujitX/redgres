// Package carejob is the root side of looking after this server (ADR-020) and of
// the extensions of PostgreSQL (ADR-028). It reads which of its fixed actions the
// console asks for, checks the request again, does that action and writes what it
// found and what it did.
package carejob

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"runtime/debug"
	"time"

	"github.com/SSujitX/redgres/internal/hostsystem"
	"github.com/SSujitX/redgres/internal/servercare"
)

const (
	// detailsFile holds what only the job needs: the plan in full, to tell whether
	// it is still the same.
	detailsFile = servercare.Dir + "/plan.json"

	// The timer comes once a day, at a time that varies.
	lookEvery = 20 * time.Hour
	lookTime  = 15 * time.Minute
	// timesFile holds when something was done that must not be done all the time.
	timesFile = servercare.Dir + "/times.json"
	// Whoever takes over the console could otherwise fill the journal of the system
	// until older entries go.
	refusalPause = time.Minute

	// clockStep is how far the clock may have been set back since the console wrote
	// a request.
	clockStep = 5 * time.Second
)

type Job struct {
	sys        System
	log        *slog.Logger
	packages   packages // nil on a system whose package manager the job does not know
	redisImage RedisImage
	pg         postgresHost // nil where the job cannot reach PostgreSQL: anywhere but on Linux

	release string // the version of Redgres that this job came with
	boot    Boot
	stuck   bool // the request cannot be removed
	out     *output
	run     servercare.Run // the action under way; without a number while the job looks by itself
	before  string         // the step to go back to after StepWaiting
	counted progress       // how far the installation of an extension is

	poll     time.Duration
	comeBack time.Duration // how long a service may need to answer again
	goDown   time.Duration // how long the server may need to go down
	pause    time.Duration // before systemd may start the job again for the same request
	patience time.Duration // how long a restart waits for a backup
}

func New(sys System, redis RedisImage, log *slog.Logger) *Job {
	j := &Job{sys: sys, redisImage: redis, log: log, out: &output{}, poll: time.Second, goDown: 5 * time.Minute, pause: time.Minute, patience: 30 * time.Minute}
	// PostgreSQL that was not shut down cleanly reads its log first.
	j.comeBack = 2 * time.Minute
	j.pg, _ = sys.(postgresHost)
	j.counted.every = countEvery
	j.counted.write = func(run servercare.Run) error { return j.write(servercare.RunFile, run) }
	// What a package manager says is counted before the output hides or shortens it.
	said := io.MultiWriter(&j.counted, j.out)
	// By the system and not by the program: there is an apt for AlmaLinux too.
	switch rhel := sys.Family() == hostsystem.RHEL; {
	case rhel && sys.Exists(dnfProgram) && sys.Exists(dnfPython):
		j.packages = &dnf{sys: sys, out: said, step: j.step, patience: 5 * time.Minute, poll: 2 * time.Second}
	case !rhel && sys.Exists(aptGet):
		j.packages = &apt{sys: sys, out: said, step: j.step, patience: 5 * time.Minute, poll: 2 * time.Second}
	}
	return j
}

// failure is an error with the reason that the console shows.
type failure struct {
	reason string
	err    error
}

func (f failure) Error() string { return f.reason + ": " + f.err.Error() }
func (f failure) Unwrap() error { return f.err }

func fail(reason string, err error) error {
	if err == nil || errors.As(err, new(failure)) {
		return err
	}
	return failure{reason, err}
}

func reasonOf(err error) string {
	var f failure
	switch {
	case err == nil:
		return ""
	case errors.As(err, &f):
		return f.reason
	case errors.Is(err, context.Canceled):
		return servercare.FailedInterrupted
	}
	return servercare.FailedInternal
}

// Run answers what the console asked for, until there is no other request. Without
// one it looks at the server when the last look is old.
func (j *Job) Run(ctx context.Context) error {
	err := j.serve(ctx)
	if err != nil || j.stuck {
		// The path unit starts the job again for as long as the request is there.
		select {
		case <-ctx.Done():
		case <-time.After(j.pause):
		}
	}
	return err
}

func (j *Job) serve(ctx context.Context) error {
	unlock, err := j.sys.Lock(ctx)
	if err != nil {
		return err
	}
	defer unlock()
	boot, err := j.sys.Boot()
	if err != nil {
		return err
	}
	j.boot, j.release = boot, j.installedRelease()
	last := j.lastRun()
	if last.EndedAt == nil && !last.StartedAt.IsZero() {
		j.settle(&last, boot)
	}
	// The look waits until Redis has read its data. What the start of the server has settled
	// must not stand on the page until then.
	if j.details().Boot != boot.Mark {
		j.lookAtServices(ctx)
	}
	for looked, mended, restore := false, false, false; ctx.Err() == nil; {
		if req, err, ok := j.request(last.ID); ok {
			// Whoever removes the request decides. When it is gone, the console has given
			// up on it and said so.
			if !j.drop() {
				continue
			}
			if last, ok = j.answer(ctx, boot, req, err); !ok {
				return nil // the server goes down
			}
			mended = false // it may have started Redis
			continue
		}
		// The start of the server after a power cut comes here. The look can take long, so it has
		// to wait. A request and a restore do not: both wait for this job.
		if !mended {
			mended = true
			if err := j.mendRedis(ctx, func() bool {
				_, _, asked := j.request(last.ID)
				restore = j.restoring(ctx)
				return !asked && !restore
			}); err != nil && ctx.Err() == nil {
				j.log.Warn("Redis left out a damaged end of its file, and its next start may lose what it wrote since", "error", err)
			}
			continue
		}
		switch state := j.lastState(); {
		case !looked && (time.Since(state.At).Abs() > lookEvery || j.behind(state)):
			looked = j.lookUnasked(ctx, boot, last.ID, true)
		case !looked && j.details().Boot != boot.Mark:
			looked = j.lookUnasked(ctx, boot, last.ID, false)
		case restore && !j.restoring(ctx): // it ended meanwhile; otherwise its job starts this one again
			mended, restore = false, false
		default:
			return nil
		}
	}
	return nil
}

// behind says that Redgres was updated since the last look, or that the job of another
// version made it: that one had another image of Redis.
func (j *Job) behind(state servercare.State) bool {
	return state.Release.Installed != j.installedRelease() || state.By != j.release
}

// settle ends the record of a run that did not do it itself.
func (j *Job) settle(run *servercare.Run, boot Boot) {
	end := time.Now().UTC()
	run.Failed = servercare.FailedInterrupted
	// In a container the kernel stays the same.
	if run.Action == servercare.Reboot && (run.BootID != boot.ID || boot.Since.After(run.StartedAt)) {
		run.Failed = ""
		if boot.Since.After(run.StartedAt) {
			end = boot.Since.UTC()
		}
	}
	run.EndedAt, run.Step = &end, ""
	j.log.Info("a run without an end", "action", run.Action, "failed", run.Failed)
	if err := j.write(servercare.RunFile, *run); err != nil {
		j.log.Error("the end of the last run was not written", "error", err)
	}
	// Nobody knows what it had done.
	j.forget()
}

// request returns what the console asks for. It is false when there is nothing to
// answer: no request, an old one, one that was answered, or one that nobody can
// be told about. An error comes with the number of an impossible request.
func (j *Job) request(answered string) (servercare.Request, error, bool) {
	body, err := j.sys.Request()
	if errors.Is(err, fs.ErrNotExist) {
		return servercare.Request{}, nil, false
	}
	var req servercare.Request
	if err == nil {
		dec := json.NewDecoder(bytes.NewReader(body))
		dec.DisallowUnknownFields()
		if err = dec.Decode(&req); err == nil {
			if _, more := dec.Token(); !errors.Is(more, io.EOF) {
				err = errors.New("something follows the request")
			}
		}
		if err != nil {
			// The reason of the decoder would repeat what is in the request.
			err = errUnreadable
		}
	}
	now := time.Now()
	switch {
	case err != nil:
	case req.ID != "" && req.ID == answered:
		err = errors.New("the request was answered already")
	case now.Sub(req.At) > servercare.RequestLife:
		err = errors.New("the request is too old")
	case req.At.After(now.Add(clockStep)):
		err = errors.New("the request is from the future")
	default:
		if invalid := req.Validate(); invalid != nil {
			// Whoever waits for an answer gets one, but nothing of the rest is
			// written where the console reads.
			known := servercare.Request{ID: req.ID, At: req.At, Action: servercare.Check}
			if known.Validate() == nil {
				known.Action = ""
				return known, fail(servercare.FailedInvalid, invalid), true
			}
			err = invalid
			break
		}
		return req, nil, true
	}
	j.refuse(err)
	j.drop()
	return servercare.Request{}, nil, false
}

var errUnreadable = errors.New("the request cannot be read")

// drop removes the request. It is false when there is none any more.
func (j *Job) drop() bool {
	kept, err := j.sys.DropRequest()
	if errors.Is(err, fs.ErrNotExist) {
		return false
	}
	if kept != "" {
		j.warn(requestMoved, "a folder stood in the place of the request, and it is out of the way now", "path", kept)
	}
	if j.stuck = err != nil; j.stuck {
		j.log.Error("the request could not be removed", "error", err)
	}
	return true
}

func (j *Job) refuse(reason error) {
	j.warn(requestRefused, "the request is not answered", "reason", reason)
}

// warn tells the journal about something that the account of the console can cause
// all the time, but not every time.
func (j *Job) warn(what, message string, details ...any) {
	if ago, known := j.ago(what); known && ago < refusalPause {
		return
	}
	if err := j.note(what); err != nil {
		details = append(details, "error", err)
	}
	j.log.Warn(message, details...)
}

// times counts from the start of the server, so that setting the clock changes
// nothing.
type times struct {
	Boot string                   `json:"boot"`
	Last map[string]time.Duration `json:"last"`
}

const (
	memoryFreed    = "memory_freed"
	requestRefused = "request_refused"
	requestMoved   = "request_moved"
)

// ago says how long ago something was noted. It is not known when that was before
// the server started.
func (j *Job) ago(what string) (time.Duration, bool) {
	var t times
	j.read(timesFile, &t)
	last, known := t.Last[what]
	return time.Since(j.boot.Since) - last, known && t.Boot == j.boot.Mark
}

func (j *Job) note(what string) error {
	var t times
	j.read(timesFile, &t)
	if t.Boot != j.boot.Mark || t.Last == nil {
		t = times{Boot: j.boot.Mark, Last: map[string]time.Duration{}}
	}
	t.Last[what] = time.Since(j.boot.Since)
	return j.write(timesFile, t)
}

// answer does one action. It is false when the server is about to restart.
func (j *Job) answer(ctx context.Context, boot Boot, req servercare.Request, invalid error) (servercare.Run, bool) {
	j.run = servercare.Run{Request: req, StartedAt: time.Now().UTC(), BootID: boot.ID}
	defer func() { j.run = servercare.Run{} }()
	// The record comes before the action. When the server goes down in the next moment
	// and the request is back, it is what keeps it from being answered twice.
	err := j.publish()
	if err != nil {
		j.log.Error("the run could not be recorded", "error", err)
	}
	switch {
	case j.stuck:
		err = errors.New("the request could not be removed")
	// On a full disk nothing can be recorded, and a clean-up is the way out.
	case err == nil, req.Action == servercare.Clean && invalid == nil:
		if err = invalid; err == nil {
			err = j.do(ctx, boot)
		}
	}
	if errors.Is(err, errRestarting) {
		return j.run, false
	}
	end := time.Now().UTC()
	j.run.EndedAt, j.run.Step, j.run.Failed = &end, "", reasonOf(err)
	if invalid != nil {
		j.refuse(err)
	} else if err != nil {
		j.log.Error("the action failed", "action", req.Action, "error", err)
	} else {
		j.log.Info("done", "action", req.Action, "updated", j.run.Updated, "removed", j.run.Removed)
	}
	if err := j.publish(); err != nil {
		j.log.Error("the result could not be written", "error", err)
	}
	return j.run, true
}

func (j *Job) do(ctx context.Context, boot Boot) (err error) {
	if file, e := j.sys.Output(); e == nil {
		j.out.file, j.out.at, j.out.kept = file, 0, nil
		defer j.out.Close()
	} else {
		j.log.Warn("the output cannot be kept", "error", e)
	}
	defer func() {
		if r := recover(); r != nil {
			j.log.Error("panic", "value", r, "stack", string(debug.Stack()))
			err = fail(servercare.FailedInternal, errors.New("the job itself failed"))
		}
		if err != nil && !errors.Is(err, errRestarting) {
			fmt.Fprintln(j.out, "Stopped:", err)
		}
	}()
	// The record of this run is written already, and the restore job looks at it after
	// writing its own. So one of the two always sees the other.
	if j.run.Action != servercare.Check && j.restoring(ctx) {
		return fail(servercare.FailedRestore, errors.New("a restore is running"))
	}
	switch j.run.Action {
	case servercare.Check:
		ctx, cancel := context.WithTimeout(ctx, lookTime)
		defer cancel()
		return j.look(ctx, boot, true)
	case servercare.Update:
		return j.update(ctx, boot)
	case servercare.Clean:
		return j.clean(ctx, boot)
	case servercare.Restart:
		return j.restart(ctx)
	case servercare.Reboot:
		return j.reboot(ctx, boot)
	case servercare.Upgrade:
		return j.upgrade(ctx, boot)
	case servercare.ExtensionInstall, servercare.ExtensionOn, servercare.ExtensionOff, servercare.ExtensionLoad, servercare.ExtensionUpdate:
		return j.extension(ctx, boot)
	}
	return fail(servercare.FailedInvalid, servercare.ErrInvalid)
}

// lookUnasked looks at the server without anybody waiting for it, so it gives way
// to a request. It is false when it did.
func (j *Job) lookUnasked(ctx context.Context, boot Boot, answered string, refresh bool) bool {
	ctx, cancel := context.WithTimeout(ctx, lookTime)
	defer cancel()
	asked := make(chan bool, 1)
	go func() {
		tick := time.NewTicker(j.poll)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				asked <- false
				return
			case <-tick.C:
				if _, _, ok := j.request(answered); ok {
					cancel()
					asked <- true
					return
				}
			}
		}
	}()
	err := j.look(ctx, boot, refresh)
	cancel()
	if <-asked {
		return false
	}
	if err != nil {
		j.log.Warn("the look at the server did not end", "error", err)
	}
	return true
}

// step says what the action does right now. An empty step takes back
// StepWaiting.
func (j *Job) step(step string) {
	if j.run.ID == "" {
		return
	}
	if step == "" {
		if j.run.Step != servercare.StepWaiting {
			return
		}
		step = j.before
	} else if step == servercare.StepWaiting && j.run.Step != step {
		j.before = j.run.Step
	}
	if step == j.run.Step {
		return
	}
	j.run.Step = step
	if err := j.publish(); err != nil {
		j.log.Warn("the step could not be written", "error", err)
	}
}

// publish writes the record of the run where the console reads it. The count of an
// installation writes the same file from another goroutine, so both do it behind
// its lock, and it gets the record as it is now.
func (j *Job) publish() error {
	p := &j.counted
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.line != nil {
		j.run.Done = p.base + p.count
	}
	p.run, p.last = j.run, time.Now()
	return j.write(servercare.RunFile, j.run)
}

func (j *Job) write(path string, value any) error {
	body, err := json.Marshal(value)
	if err != nil {
		return err
	}
	return j.sys.Write(path, append(body, '\n'), 0o644)
}

func (j *Job) read(path string, value any) {
	body, err := j.sys.Read(path)
	if err == nil {
		err = json.Unmarshal(body, value)
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		j.log.Warn("cannot be read", "file", path, "error", err)
	}
}

func (j *Job) lastRun() (run servercare.Run) {
	j.read(servercare.RunFile, &run)
	return run
}

func (j *Job) lastState() (state servercare.State) {
	j.read(servercare.StateFile, &state)
	return state
}

func (j *Job) details() (d details) {
	j.read(detailsFile, &d)
	return d
}

// forget makes every plan invalid until the next look.
func (j *Job) forget() {
	if err := j.sys.Remove(detailsFile); err != nil {
		j.log.Warn("the plan could not be removed", "error", err)
	}
}
