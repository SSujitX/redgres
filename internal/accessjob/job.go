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
	// undoFile exists only while a change is being made. It holds the state that a
	// run after a power cut goes to: the one from before, or closed.
	undoFile = "/var/lib/redgres-access/postgres.undo"

	maxRequestBytes = 16 << 10
	maxConfigBytes  = 1 << 20
	// The rules of both services, in which JSON can write one byte as six.
	maxUndoBytes = 16 * maxConfigBytes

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

// lasts says whether the next run would fail for the same reason.
func lasts(err error) bool {
	reason := reasonOf(err)
	return reason == pgaccess.ReasonTooManyRoles || reason == pgaccess.ReasonNotManaged
}

type undo struct {
	ID      string `json:"id"`                // the request that was being applied, or the last one
	Because string `json:"because,omitempty"` // why the job was closing by itself
	// Renewing says that the files may have newer rules than the services.
	Renewing bool  `json:"renewing,omitempty"`
	Before   state `json:"before"`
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
		req, refused := j.request()
		last := j.lastResult()
		if req.ID == "" && refused != nil {
			// The path unit does not start again while a link that leads nowhere is there,
			// and the console cannot put its request where a directory is.
			j.Log.Warn("removing what is no request", "error", refused)
			j.discardRequest()
		}
		if req.ID == "" || req.ID == last.ID {
			if answered {
				return nil
			}
			return j.settle(ctx, last)
		}
		if err := j.answer(ctx, req, refused, last); err != nil {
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
	// The console owns the directory. It must not keep the owner from closing.
	j.discardRequest()
	if err := j.answer(ctx, pgaccess.Request{ID: id}, nil, j.lastResult()); err != nil {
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

func (j *Job) discardRequest() {
	switch kept, err := j.System.Discard(pgaccess.RequestFile); {
	case err != nil && !errors.Is(err, fs.ErrNotExist):
		j.Log.Warn("what stands in place of a request is still there", "error", err)
	case kept != "":
		j.Log.Warn("a directory stood in place of a request; delete it by hand", "kept", kept)
	}
}

// request returns the zero Request when there is none that can be answered. An
// error comes with a request that must not be carried out.
func (j *Job) request() (pgaccess.Request, error) {
	body, err := j.System.Read(pgaccess.RequestFile, maxRequestBytes)
	if errors.Is(err, fs.ErrNotExist) {
		return pgaccess.Request{}, nil
	}
	if err != nil {
		return pgaccess.Request{}, err
	}
	var raw pgaccess.Request
	if json.Unmarshal(body, &raw) != nil {
		// Its own error would repeat what stands in the file.
		return pgaccess.Request{}, pgaccess.ErrUnreadable
	}
	req, err := raw.Normalize()
	switch {
	case errors.Is(err, pgaccess.ErrInvalidID):
		return pgaccess.Request{}, err
	case err != nil:
		return pgaccess.Request{ID: raw.ID, Open: true}, fail(pgaccess.ReasonInvalid, err)
	case req.Open && !req.Waits(pgaccess.RequestLife):
		return req, fail(pgaccess.ReasonTooLate, errors.New("the console no longer waits for this request"))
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
func (j *Job) answer(ctx context.Context, req pgaccess.Request, refused error, last pgaccess.Result) error {
	c, err := j.cluster()
	switch {
	case err != nil:
	case refused != nil:
		err = errors.Join(refused, j.takeBack(ctx, c, last.ID))
	case req.Open:
		err = j.change(ctx, c, req, last.ID)
	default:
		err = j.shut(ctx, c, undo{ID: req.ID})
	}
	return j.report(ctx, c, last, pgaccess.Result{ID: req.ID, Closing: !req.Open}, err)
}

// closeBecause closes a server whose rules cannot be renewed: a new superuser could
// come in by the old ones.
func (j *Job) closeBecause(ctx context.Context, c *cluster, last pgaccess.Result, reason string) error {
	err := j.shut(ctx, c, undo{ID: last.ID, Because: reason})
	return j.report(ctx, c, last, pgaccess.Result{ID: last.ID, Closing: true, Because: reason}, err)
}

// report writes what is in force after an opening or a closing.
func (j *Job) report(ctx context.Context, c *cluster, last, done pgaccess.Result, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	res := j.inForce(ctx, c, last)
	res.ID, res.Closing, res.Because = done.ID, done.Closing, done.Because
	switch {
	case !res.Open:
	case err == nil:
		res.Renewed = stamp()
	default:
		res.Renewed = last.Renewed
	}
	if err != nil {
		res.Failed = reasonOf(err)
		j.Log.Error("access from other computers: the change failed", "request", res.ID, "closing", res.Closing, "because", res.Because, "open", res.Open, "error", err)
	} else {
		j.Log.Info("access from other computers", "request", res.ID, "open", res.Open, "because", res.Because, "sources", res.Sources, "firewall", res.Firewall)
	}
	if err := j.publish(res); err != nil {
		return err
	}
	return j.System.Remove(undoFile)
}

// change opens the server or lets in others, or brings back the state from before.
func (j *Job) change(ctx context.Context, c *cluster, req pgaccess.Request, answered string) error {
	// A run that was cut short left something between the two states, and PostgreSQL
	// can be down. It has to say which roles it has.
	pending, halfway := j.pending(answered)
	before := pending.Before
	if halfway {
		if err := j.put(ctx, c, before, true); err != nil {
			j.Log.Error("the state from before is not fully back", "error", err)
		}
	} else {
		var err error
		if before, err = j.observe(ctx, c); err != nil {
			return err
		}
	}
	want, err := j.opened(ctx, c, req.Host, req.Sources)
	if err == nil {
		err = j.remember(undo{ID: req.ID, Before: before})
		if err == nil {
			halfway = true
			err = j.put(ctx, c, want, false)
		}
		if err == nil {
			err = j.endOthers(ctx, c, req.Sources)
		}
	}
	if err == nil || !halfway {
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

// shut closes the server as far as it can. It never goes back: what is closed stays
// closed, also when the run is cut short.
func (j *Job) shut(ctx context.Context, c *cluster, record undo) error {
	if err := j.remember(record); err != nil {
		j.Log.Warn("closing without a record of it", "error", err)
		// The one of an opening before could open the server again.
		if err := j.System.Remove(undoFile); err != nil {
			j.Log.Warn("an older record is still there", "error", err)
		}
	}
	err := j.put(ctx, c, state{}, false)
	// What still listens matters more than a rule that stayed in the firewall.
	return errors.Join(j.listening(c, state{}), err)
}

// takeBack ends a change that was cut short and that nobody asks for any more. The
// one of a closing ends closed.
func (j *Job) takeBack(ctx context.Context, c *cluster, answered string) error {
	pending, ok := j.pending(answered)
	if !ok {
		return nil
	}
	j.Log.Warn("a change was cut short, and its request is gone or too old", "request", pending.ID)
	return j.putBack(ctx, c, pending.Before)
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

// settle runs without a new request: every hour, at every start of the server and
// after every update. It opens nothing, and says nothing when all is as it was. It
// closes a server whose rules it cannot renew, unless the reason can pass by itself.
func (j *Job) settle(ctx context.Context, last pgaccess.Result) error {
	renewed := false
	var old error // why the rules are not the newest
	c, err := j.cluster()
	if err == nil {
		if done, err := j.finish(ctx, c, last); done || err != nil {
			return err
		}
		if renewed, old = j.refresh(ctx, c, last); old != nil {
			j.Log.Warn("the lists of roles and addresses were not renewed", "error", old)
		}
		if lasts(old) {
			// Closing restarts PostgreSQL. With a line in pg_hba.conf that it does not accept
			// it would stay down, also for the programs on this server.
			bad := j.checkRules(ctx, c)
			if bad == nil {
				return j.closeBecause(ctx, c, last, reasonOf(old))
			}
			j.Log.Warn("not closing, because PostgreSQL would not start again", "error", bad)
		}
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	res := j.inForce(ctx, c, last)
	res.ID, res.Closing, res.Because, res.Failed = last.ID, last.Closing, last.Because, last.Failed
	switch {
	case renewed:
		res.Renewed = stamp()
	case res.Open:
		res.Renewed = last.Renewed
	}
	switch {
	case err != nil:
		if last.Failed != pgaccess.ReasonNotManaged {
			j.Log.Info("access from other computers is not managed here", "reason", err)
		}
		res.Failed = pgaccess.ReasonNotManaged
	case last.Failed == pgaccess.ReasonNotManaged:
		res.Failed = ""
	}
	if last.At.IsZero() || renewed || res.Open != last.Open || res.Host != last.Host || res.Failed != last.Failed || res.Firewall != last.Firewall || !slices.Equal(res.Sources, last.Sources) {
		if err := j.publish(res); err != nil {
			return err
		}
	}
	if old != nil && j.renewing() {
		return nil
	}
	return j.System.Remove(undoFile)
}

// finish ends what an earlier run left behind. It says whether that was all there is
// to do.
func (j *Job) finish(ctx context.Context, c *cluster, last pgaccess.Result) (bool, error) {
	if cut, ok := j.pending(last.ID); ok && cut.Because != "" {
		return true, j.closeBecause(ctx, c, last, cut.Because)
	}
	if err := j.takeBack(ctx, c, last.ID); err != nil {
		return false, err
	}
	switch {
	case !last.Closing || last.Failed == "" || j.listening(c, state{}) != nil:
		return false, nil
	// Whatever did not close has started again since, so the rest of that closing
	// interrupts nobody.
	case last.Because != "":
		return true, j.closeBecause(ctx, c, last, last.Because)
	}
	return true, j.answer(ctx, pgaccess.Request{ID: last.ID}, nil, last)
}

// refresh writes the rules again while the server is open: there can be new
// superusers, and the server can have new addresses. It says whether they are the
// newest now.
func (j *Job) refresh(ctx context.Context, c *cluster, last pgaccess.Result) (bool, error) {
	// Most servers are closed. This looks at their files alone.
	switch now, err := j.settings(c); {
	case err != nil || !now.Postgres && !now.Bouncer:
		return false, err
	case !now.Postgres:
		return false, fail(pgaccess.ReasonNotManaged, errors.New("PgBouncer is open and PostgreSQL is not"))
	case !now.Bouncer && c.bouncer:
		// It came to the server after the opening, or somebody closed it. It stays closed.
		direct := *c
		direct.bouncer = false
		c = &direct
	}
	now, err := j.observe(ctx, c)
	if err != nil {
		return false, err
	}
	host, sources := readBlock(now.HBA)
	if host == "" {
		return false, fail(pgaccess.ReasonNotManaged, errors.New("the lines of Redgres in pg_hba.conf were changed by hand"))
	}
	// A server that does not listen as its files say was changed by hand, too.
	if err := j.listening(c, now); err != nil {
		return false, err
	}
	want, err := j.opened(ctx, c, host, sources)
	if err != nil {
		return false, err
	}
	// While the firewall is off, its rules wait until the owner turns it on again.
	// Those that a closing removed stay away, also when the rest did not close.
	if len(want.Rules) == 0 || last.Closing {
		want.Rules = now.Rules
	}
	if want.equal(now) && !j.renewing() {
		return true, nil
	}
	// The files alone do not tell the next run that a service has not read them.
	if err := j.remember(undo{ID: last.ID, Renewing: true}); err != nil {
		return false, err
	}
	if err := j.put(ctx, c, want, false); err != nil {
		return false, err
	}
	j.Log.Info("renewed the lists of roles and addresses")
	return true, nil
}

// inForce goes by the files and by the sockets: a service that did not restart
// listens where it did.
func (j *Job) inForce(ctx context.Context, c *cluster, last pgaccess.Result) pgaccess.Result {
	res := pgaccess.Result{Open: j.reachable(c)}
	if c != nil {
		if now, err := j.settings(c); err == nil {
			res.Open = res.Open || now.Postgres || now.Bouncer
			switch {
			case res.Open && now.HBA != "":
				res.Host, res.Sources = readBlock(now.HBA)
			case res.Open:
				// PostgreSQL has closed and PgBouncer has not.
				res.Host, res.Sources = last.Host, last.Sources
			}
		}
	}
	// Without an answer the field stays empty; opening reports the error.
	res.Firewall, _ = j.firewall().state(ctx)
	return res
}

// reachable says whether something listens for other computers. Without a cluster
// of Redgres nobody knows the accounts, so every program on the two ports counts.
func (j *Job) reachable(c *cluster) bool {
	accounts := map[int]string{directPort: "", pooledPort: ""}
	if c != nil {
		accounts = map[int]string{directPort: postgresAccount}
		if c.bouncer {
			accounts[pooledPort] = c.bouncerAccount
		}
	}
	for port, account := range accounts {
		at, err := j.System.Listening(account, port)
		if err != nil {
			j.Log.Warn("cannot see who listens, so this counts as open", "port", port, "error", err)
		}
		if err != nil || slices.ContainsFunc(at, outside) {
			return true
		}
	}
	return false
}

func outside(addr netip.Addr) bool { return !addr.IsLoopback() }

func (j *Job) publish(res pgaccess.Result) error {
	res.At = stamp()
	return j.System.Publish(res)
}

func stamp() time.Time { return time.Now().UTC().Truncate(time.Second) }

func (j *Job) remember(u undo) error {
	body, err := json.Marshal(u)
	if err != nil {
		return err
	}
	return j.System.Write(undoFile, append(body, '\n'), "")
}

// pending returns the change that was cut short. The last answer can belong to it:
// then it was done, and only the record stayed. A closing of the job itself has the
// number of the request before it, and may be done twice.
func (j *Job) pending(answered string) (undo, bool) {
	body, err := j.System.Read(undoFile, maxUndoBytes)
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
	return u, u.ID != answered || u.Because != ""
}

func (j *Job) renewing() bool {
	last, _ := j.pending("")
	return last.Renewing
}
