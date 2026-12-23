// Package accessjob is the root side of access to PostgreSQL from other
// computers (ADR-019). It reads what the console asks for, checks it again,
// changes PostgreSQL, PgBouncer and the firewall, and writes what is in force.
package accessjob

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"log/slog"
	"net/netip"
	"slices"
	"time"

	"github.com/SSujitX/redgres/internal/hostsystem"
	"github.com/SSujitX/redgres/internal/pgaccess"
)

const (
	// undoFile exists only while a change is being made. It holds the state from
	// before, for a run that starts after a power cut.
	undoFile = "/var/lib/redgres-access/postgres.undo"

	maxRequestBytes = 16 << 10
	maxConfigBytes  = 1 << 20

	rollbackTime = 3 * time.Minute
)

// Job applies the requests of the console.
type Job struct {
	System System
	Log    *slog.Logger

	family         hostsystem.Family
	poll, patience time.Duration
	login          time.Duration // longer than both servers wait for a login: 60 s
}

func New(system System, family hostsystem.Family, log *slog.Logger) *Job {
	return &Job{System: system, Log: log, family: family, poll: 250 * time.Millisecond, patience: 30 * time.Second, login: 70 * time.Second}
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
	if errors.As(err, &f) {
		return f.reason
	}
	return pgaccess.ReasonInternal
}

type undo struct {
	ID     string `json:"id"` // the request that was being applied
	Before state  `json:"before"`
}

// Apply does what the console asked for last, and looks again when it is done.
// Without a new request it writes what is in force.
func (j *Job) Apply(ctx context.Context) error {
	unlock, err := j.System.Lock(ctx)
	if err != nil {
		return err
	}
	defer unlock()
	for answered := false; ; answered = true {
		req, err := j.request()
		last := j.lastResult()
		if req.ID == "" || req.ID == last.ID {
			if answered {
				return nil
			}
			return j.settle(ctx, last)
		}
		if err := j.answer(ctx, req, err); err != nil {
			return err
		}
	}
}

// Again starts the job once more when a request still waits. systemd does not
// notice one that is written while the job runs, and watches the file again only
// after the job ended, so the job cannot look late enough by itself.
func (j *Job) Again(ctx context.Context) error {
	req, _ := j.request()
	if req.ID == "" || req.ID == j.lastResult().ID {
		return nil
	}
	_, err := j.System.Run(ctx, "", systemctl, "start", "--no-block", "redgres-access.service")
	return err
}

// Close is for the owner on the server itself. It takes away the last request,
// so that the console does not wait for it and no later run applies it again.
func (j *Job) Close(ctx context.Context, id string) error {
	unlock, err := j.System.Lock(ctx)
	if err != nil {
		return err
	}
	defer unlock()
	if err := j.System.Remove(pgaccess.RequestFile); err != nil {
		return err
	}
	if err := j.answer(ctx, pgaccess.Request{ID: id}, nil); err != nil {
		return err
	}
	switch last := j.lastResult(); {
	case last.Open:
		return errors.New("still open: " + last.Failed)
	case last.Failed != "":
		return errors.New("closed, but not everything went well: " + last.Failed)
	}
	return nil
}

// request returns the zero Request when there is none that can be answered. An
// error comes with the number of a request that asks for something impossible.
func (j *Job) request() (pgaccess.Request, error) {
	body, err := j.System.Read(pgaccess.RequestFile, maxRequestBytes)
	if errors.Is(err, fs.ErrNotExist) {
		return pgaccess.Request{}, nil
	}
	var raw pgaccess.Request
	if err == nil && json.Unmarshal(body, &raw) != nil {
		// Its own error would repeat what stands in the file.
		err = pgaccess.ErrUnreadable
	}
	if err != nil {
		j.Log.Warn("the request cannot be read", "error", err)
		return pgaccess.Request{}, nil
	}
	req, err := raw.Normalize()
	switch {
	case errors.Is(err, pgaccess.ErrInvalidID):
		j.Log.Warn("the request has no valid number")
		return pgaccess.Request{}, nil
	case err != nil:
		return pgaccess.Request{ID: raw.ID}, err
	}
	return req, nil
}

func (j *Job) lastResult() pgaccess.Result {
	last, err := j.System.Result()
	if err != nil {
		j.Log.Warn("the last result cannot be read", "error", err)
		return pgaccess.Result{}
	}
	return last
}

// answer applies a request and writes the result. An error says that there is no
// answer, so that the next run tries again.
func (j *Job) answer(ctx context.Context, req pgaccess.Request, invalid error) error {
	c, err := j.cluster()
	if err == nil && invalid != nil {
		err = fail(pgaccess.ReasonInvalid, invalid)
	}
	if err == nil {
		err = j.change(ctx, c, req)
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	res := j.inForce(c)
	res.ID = req.ID
	if err != nil {
		res.Failed = reasonOf(err)
		j.Log.Error("access from other computers was not changed", "request", req.ID, "error", err)
	} else {
		j.Log.Info("access from other computers", "request", req.ID, "open", res.Open, "sources", res.Sources)
	}
	if err := j.publish(res); err != nil {
		return err
	}
	return j.System.Remove(undoFile)
}

// change brings the server into the state that the request asks for, or back to
// the one from before.
func (j *Job) change(ctx context.Context, c *cluster, req pgaccess.Request) error {
	before, err := j.observe(ctx, c)
	// Closing goes on without the firewall: what no longer listens needs no rule.
	if err != nil && (req.Open || reasonOf(err) != pgaccess.ReasonFirewall) {
		return err
	}
	// A run that was cut short left something between the two states.
	pending, halfway := j.pending()
	if halfway {
		before = pending.Before
		// Opening asks PostgreSQL about its roles, and the cut can have left it down.
		if req.Open {
			if err := j.put(ctx, c, before, true); err != nil {
				j.Log.Error("the state from before is not fully back", "error", err)
			}
		}
	}
	var want state
	err = nil
	if req.Open {
		want, err = j.opened(ctx, c, req.Host, req.Sources)
	}
	if err == nil {
		err = j.remember(undo{ID: req.ID, Before: before})
		if err == nil {
			halfway = true
			err = j.put(ctx, c, want, false)
		}
		if err == nil && req.Open {
			err = j.endOthers(ctx, c, req.Sources)
		}
	}
	if err == nil || !halfway {
		return err
	}
	// Closed all the same: a rule that stayed in the firewall lets nobody in.
	if !req.Open && j.listening(c, want) == nil {
		return err
	}
	j.Log.Warn("taking the change back", "request", req.ID, "error", err)
	back, stop := context.WithTimeout(context.WithoutCancel(ctx), rollbackTime)
	defer stop()
	if err := j.putBack(back, c, before); err != nil {
		j.Log.Error("the state from before is not fully back", "error", err)
	}
	return err
}

func (j *Job) putBack(ctx context.Context, c *cluster, before state) error {
	err := j.put(ctx, c, before, true)
	if !before.Postgres && !before.Bouncer {
		return err
	}
	// The change can have let in others for a moment.
	_, sources := readBlock(before.HBA)
	return errors.Join(err, j.endOthers(ctx, c, sources))
}

// settle runs without a new request: at every start of the server and after
// every update. It never opens or closes anything.
func (j *Job) settle(ctx context.Context, last pgaccess.Result) error {
	c, err := j.cluster()
	if err == nil {
		if pending, ok := j.pending(); ok && pending.ID != last.ID {
			j.Log.Warn("the request that was being applied is gone, taking it back", "request", pending.ID)
			if err := j.putBack(ctx, c, pending.Before); err != nil {
				return err
			}
		}
		if err := j.refresh(ctx, c); err != nil {
			j.Log.Warn("the lists of roles and addresses were not renewed", "error", err)
		}
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	res := j.inForce(c)
	res.ID, res.Failed = last.ID, last.Failed
	switch {
	case err != nil:
		j.Log.Info("access from other computers is not managed here", "reason", err)
		res.Failed = pgaccess.ReasonNotManaged
	case last.Failed == pgaccess.ReasonNotManaged:
		res.Failed = ""
	}
	if last.At.IsZero() || res.Open != last.Open || res.Host != last.Host || res.Failed != last.Failed || !slices.Equal(res.Sources, last.Sources) {
		if err := j.publish(res); err != nil {
			return err
		}
	}
	return j.System.Remove(undoFile)
}

// refresh writes the rules again while the server is open: there can be new
// superusers, and the server can have new addresses.
func (j *Job) refresh(ctx context.Context, c *cluster) error {
	now, err := j.observe(ctx, c)
	if err != nil || !now.Postgres || now.Bouncer != c.bouncer {
		return err
	}
	host, sources := readBlock(now.HBA)
	if host == "" {
		return errors.New("the lines of Redgres in pg_hba.conf were changed by hand")
	}
	// A server that does not listen as its files say was changed by hand, too.
	if err := j.listening(c, now); err != nil {
		return err
	}
	want, err := j.opened(ctx, c, host, sources)
	if err != nil || want.equal(now) {
		return err
	}
	return j.put(ctx, c, want, false)
}

// inForce says what the files of the server say. Without a cluster of Redgres
// the sockets have to do.
func (j *Job) inForce(c *cluster) pgaccess.Result {
	var res pgaccess.Result
	if c != nil {
		if now, err := j.settings(c); err == nil {
			res.Open = now.Postgres || now.Bouncer
			if res.Open {
				res.Host, res.Sources = readBlock(now.HBA)
			}
		}
	}
	if at, err := j.System.Listening(postgresAccount, directPort); err == nil && slices.ContainsFunc(at, outside) {
		res.Open = true
	}
	return res
}

func outside(addr netip.Addr) bool { return !addr.IsLoopback() }

func (j *Job) publish(res pgaccess.Result) error {
	res.At = time.Now().UTC().Truncate(time.Second)
	return j.System.Publish(res)
}

func (j *Job) remember(u undo) error {
	body, err := json.Marshal(u)
	if err != nil {
		return err
	}
	return j.System.Write(undoFile, append(body, '\n'), "")
}

func (j *Job) pending() (undo, bool) {
	body, err := j.System.Read(undoFile, 4*maxConfigBytes)
	if errors.Is(err, fs.ErrNotExist) {
		return undo{}, false
	}
	var u undo
	if err == nil {
		err = json.Unmarshal(body, &u)
	}
	if err != nil {
		j.Log.Warn("the state from before a change cannot be read", "error", err)
		return undo{}, false
	}
	return u, true
}
