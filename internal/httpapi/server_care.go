package httpapi

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"math"
	"os"
	"slices"
	"strconv"
	"time"

	"github.com/SSujitX/redgres/internal/audit"
	"github.com/SSujitX/redgres/internal/buildinfo"
	"github.com/SSujitX/redgres/internal/hostlogs"
	"github.com/SSujitX/redgres/internal/hoststats"
	"github.com/SSujitX/redgres/internal/pgaccess"
	"github.com/SSujitX/redgres/internal/servercare"
)

// What the console knows of the root job that looks after the server (ADR-020).
// The job writes what it found and does; the console keeps what it asked for,
// because an action may restart the console or the server before it ends.

const (
	careUnit     = "redgres-care.service"
	careUnitFile = "/etc/systemd/system/redgres-care.path"

	careNotStarted = "not_started"

	maxCareState  = 1 << 20
	maxCareRun    = 128 << 10 // an update of an extension can name each of its databases twice
	maxCareOutput = 64 << 10
)

// careTimes bounds how long the console believes in a job that it does not see.
type careTimes struct {
	start  time.Duration // from the request to the beginning
	reboot time.Duration // from the last word of the job until the server is down
	any    time.Duration // for an action, where nothing tells whether the job is still there
	poll   time.Duration
}

var defaultCareTimes = careTimes{start: 30 * time.Second, reboot: 5 * time.Minute, any: 3 * time.Hour, poll: time.Second}

// careHost is what the console reads on the server. Tests replace it.
type careHost struct {
	unitFile, request, state, run, output string

	boot  func() (id string, startedAt time.Time)
	job   func() (runs, known bool)
	cache func() int64
}

func defaultCareHost() careHost {
	return careHost{
		unitFile: careUnitFile, request: servercare.RequestFile, state: servercare.StateFile, run: servercare.RunFile, output: servercare.OutputFile,
		boot:  hoststats.Boot,
		job:   func() (bool, bool) { return hoststats.UnitRuns(careUnit) },
		cache: hoststats.FileCache,
	}
}

func (h careHost) available() bool {
	info, err := os.Stat(h.unitFile)
	return err == nil && info.Mode().IsRegular()
}

// readCareFile reads one of the files of the job. A missing one is nil.
func readCareFile[T any](path string, limit int64) (*T, time.Time, error) {
	f, err := os.Open(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, time.Time{}, nil
	}
	if err != nil {
		return nil, time.Time{}, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, time.Time{}, err
	}
	var value T
	if err := json.NewDecoder(io.LimitReader(f, limit)).Decode(&value); err != nil {
		return nil, time.Time{}, err
	}
	return &value, info.ModTime(), nil
}

// readCareState returns nil when the job never looked. A file that cannot be read
// counts as none, so that the next look can replace it.
func (s *Server) readCareState() *servercare.State {
	state, _, err := readCareFile[servercare.State](s.care.state, maxCareState)
	if err != nil {
		s.noteCareFailure("state", err)
		return nil
	}
	if state != nil {
		state.Packages = orEmpty(state.Packages)
		state.HeldBack = orEmpty(state.HeldBack)
		state.RebootFor = orEmpty(state.RebootFor)
		state.RestartNeeded = orEmpty(state.RestartNeeded)
		state.Services = orEmpty(state.Services)
		state.Clean = orEmpty(state.Clean)
		state.Extensions = orEmpty(state.Extensions)
		// What runs here is known better than by the last look.
		if servercare.IsVersion(buildinfo.Version) {
			state.Release.Settle(buildinfo.Version)
		}
		// A look of the version before knows only the image of Redis that came with it.
		state.Outdated, state.By = state.By != state.Release.Installed, ""
		state.Release.Notes = orEmpty(state.Release.Notes)
		for i := range state.Clean {
			state.Clean[i].Items = orEmpty(state.Clean[i].Items)
			// The size of the last look says nothing about the memory of now.
			if state.Clean[i].Part == servercare.PartMemory && state.Clean[i].Count > 0 {
				state.Clean[i].Bytes = max(0, s.care.cache())
			}
			if after := state.Clean[i].After; after != nil {
				state.Clean[i].After, state.Clean[i].WaitSeconds = nil, waitSeconds(time.Until(*after))
			}
		}
	}
	return state
}

// waitSeconds rounds up, so that nothing waits any more when they are over. A wait
// that is longer than any comes from a clock that was put back, and counts as none:
// the job knows better.
func waitSeconds(left time.Duration) int {
	if left <= 0 || left > servercare.MemoryPause {
		return 0
	}
	return int(math.Ceil(left.Seconds()))
}

func orEmpty[T any](list []T) []T {
	if list == nil {
		return []T{}
	}
	return list
}

// careOutput returns the end of what the last action printed.
func (s *Server) careOutput() (text string, cut bool, err error) {
	f, err := os.Open(s.care.output)
	if errors.Is(err, fs.ErrNotExist) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return "", false, err
	}
	from := max(0, info.Size()-maxCareOutput)
	raw, err := io.ReadAll(io.NewSectionReader(f, from, maxCareOutput))
	if err != nil {
		return "", false, err
	}
	if from > 0 {
		// Half a line could hold half a secret, which no rule knows.
		_, raw, _ = bytes.Cut(raw, []byte("\n"))
	}
	return hostlogs.Redact(string(raw)), from > 0, nil
}

func (s *Server) noteCareFailure(what string, err error) {
	if s.careFailures[what].isNew(err.Error(), time.Now()) {
		s.log.Error("server care", slog.String("file", what), slog.String("error", err.Error()))
	}
}

// careRun is the last action or the one under way, as the console shows it.
type careRun struct {
	ID        string            `json:"id"`
	Action    servercare.Action `json:"action"`
	Running   bool              `json:"running"`
	Waiting   bool              `json:"waiting"`
	Step      string            `json:"step"`
	Failed    string            `json:"failed"`
	StartedAt time.Time         `json:"started_at"` // or when it was asked for, before it began
	EndedAt   *time.Time        `json:"ended_at"`

	Scope     servercare.Scope   `json:"scope"`
	Databases bool               `json:"databases"`
	Parts     []servercare.Part  `json:"parts"`
	Service   servercare.Service `json:"service"`
	Version   string             `json:"version"`
	// Extension and Database are what the actions on extensions name (ADR-028).
	Extension string `json:"extension"`
	Database  string `json:"database"`
	// Targets are the databases of extension-update, and Refused those of them that keep
	// the version they had.
	Targets []string             `json:"targets"`
	Refused []servercare.Refused `json:"refused"`

	Updated int   `json:"updated"`
	Removed int   `json:"removed"`
	Freed   int64 `json:"freed"` // bytes on the disk
	// FreedMemory is in bytes too.
	FreedMemory int64 `json:"freed_memory"`
	// LeftOut are the parts that were asked for and still had to wait.
	LeftOut []servercare.Part `json:"left_out"`
	// Done and Total count the work of extension-install, and the databases of
	// extension-update. Total is 0 until the job knows it.
	Done  int `json:"done"`
	Total int `json:"total"`
}

func (r *careRun) busy() bool { return r != nil && (r.Running || r.Waiting) }

func careRunOf(q servercare.Request) *careRun {
	return &careRun{ID: q.ID, Action: q.Action, StartedAt: q.At.UTC(), Scope: q.Scope, Databases: q.Databases, Parts: q.Parts, Service: q.Service, Version: q.Version,
		Extension: q.Extension, Database: q.Database, Targets: q.Targets}
}

// careAsked is the last request of the console.
type careAsked struct {
	request                    servercare.Request
	actor, requestID, clientIP string
	endedAt                    *time.Time // once the audit log knows how it ended
	failed                     string
}

// careNow puts together what the console asked for and what the job says.
// asked is how the last request of the console stands, last is the newest
// action, also one that this console did not ask for.
func (s *Server) careNow(ask *careAsked, now time.Time) (asked, last *careRun) {
	// In this order: a job that has gone before its file is read cannot write an
	// end into it any more.
	jobRuns, jobKnown := s.care.job()
	run, written, err := readCareFile[servercare.Run](s.care.run, maxCareRun)
	if err != nil {
		s.noteCareFailure("run", err)
	}
	bootID, bootAt := s.care.boot()

	if run != nil && run.ID != "" {
		last = careRunOf(run.Request)
		last.StartedAt, last.Step = run.StartedAt.UTC(), run.Step
		last.Failed, last.Updated, last.Removed, last.Freed, last.FreedMemory = run.Failed, run.Updated, run.Removed, run.Freed, run.FreedMemory
		last.LeftOut, last.EndedAt = run.LeftOut, run.EndedAt
		last.Done, last.Total, last.Refused = run.Done, run.Total, run.Refused
		restarted := run.BootID != "" && bootID != "" && run.BootID != bootID
		age := careAge(now, run.StartedAt)
		end := func(at time.Time, failed string) { last.EndedAt, last.Failed = &at, failed }
		switch {
		case run.Action == servercare.Reboot && restarted && (run.EndedAt == nil || run.Failed == servercare.FailedInterrupted):
			end(bootAt, "") // the job cannot see its own success
		case run.EndedAt != nil:
		case restarted:
			end(written, servercare.FailedInterrupted)
		case run.Action == servercare.Reboot && run.Step == servercare.StepRestarting:
			// From the last word of the job, which can have waited for Redis or a backup before.
			if careAge(now, written) > s.careTimes.reboot {
				end(written, servercare.FailedInterrupted)
			}
		case jobKnown && !jobRuns && age > s.careTimes.poll, !jobKnown && age > s.careTimes.any:
			end(written, servercare.FailedInterrupted)
		}
		last.Running = last.EndedAt == nil
		if !last.Running {
			last.Step = ""
			ended := last.EndedAt.UTC()
			last.EndedAt = &ended
		}
	}
	if ask == nil {
		return nil, last
	}
	if last != nil && last.ID == ask.request.ID {
		return last, last
	}

	asked = careRunOf(ask.request)
	waited := careAge(now, ask.request.At)
	switch {
	case ask.endedAt != nil:
		asked.EndedAt, asked.Failed = ask.endedAt, ask.failed
	case ask.request.Action == servercare.Reboot && bootAt.After(ask.request.At):
		asked.EndedAt = &bootAt // and a look has begun since then
	case waited < s.careTimes.start, jobRuns && waited < servercare.RequestLife:
		asked.Waiting = true // also behind a look that the timer began just before
	case (jobRuns || !jobKnown) && waited < servercare.RequestLife+s.careTimes.start && s.careTaken():
		asked.Waiting = true // it writes its record right after it has taken the request
	default:
		ended := asked.StartedAt.Add(s.careTimes.start)
		if ended.After(now) {
			ended = now
		}
		asked.EndedAt, asked.Failed = &ended, careNotStarted
	}
	if last != nil && (last.Running || ask.endedAt != nil && last.StartedAt.After(asked.StartedAt)) {
		return asked, last
	}
	return asked, asked
}

// careAge is how long ago something was. A time in the future comes from a clock
// that was put back and counts as long over, unless it was only corrected.
func careAge(now, at time.Time) time.Duration {
	if age := now.Sub(at); age > -pgaccess.ClockStep {
		return age
	}
	return math.MaxInt64
}

// careTaken reports whether the request is gone. Whoever removes it decides: the
// job, which then does it, or the console, which then says that nothing was done.
func (s *Server) careTaken() bool {
	_, err := os.Lstat(s.care.request)
	return errors.Is(err, fs.ErrNotExist)
}

// storedRequest is a request as the control state keeps it.
type storedRequest struct {
	servercare.Request
	// As is the action, where Action names another one for a release from before.
	As servercare.Action `json:"as,omitempty"`
}

// store writes an action that release 1.5.1 does not know as a look, with its own name
// beside it. That release can neither record the end of an action it does not know nor
// begin another one before that. After a rollback in the middle of an update of an
// extension it would refuse everything on this server from then on; a look it ends without
// a word.
func (a *careAsked) store() (string, error) {
	stored := storedRequest{Request: a.request}
	if a.request.Action == servercare.ExtensionUpdate {
		stored.Action, stored.As = servercare.Check, a.request.Action
	}
	body, err := json.Marshal(stored)
	return string(body), err
}

// ensureCareStore creates the table outside the numbered migrations, for the
// reason in changes.Store. It has one row at most.
func ensureCareStore(db *sql.DB) error {
	_, err := db.Exec(`
CREATE TABLE IF NOT EXISTS server_care_request (
    one INTEGER PRIMARY KEY CHECK (one = 1),
    request TEXT NOT NULL,
    actor TEXT NOT NULL,
    request_id TEXT NOT NULL,
    client_ip TEXT NOT NULL,
    ended_at TEXT,
    failed TEXT NOT NULL DEFAULT ''
)`)
	return err
}

func loadCareAsked(db *sql.DB) (*careAsked, error) {
	var ask careAsked
	var request string
	var ended sql.NullString
	err := db.QueryRow(`SELECT request, actor, request_id, client_ip, ended_at, failed FROM server_care_request`).
		Scan(&request, &ask.actor, &ask.requestID, &ask.clientIP, &ended, &ask.failed)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err == nil {
		var stored storedRequest
		err = json.Unmarshal([]byte(request), &stored)
		ask.request = stored.Request
		if stored.As != "" {
			ask.request.Action = stored.As
		}
	}
	if err == nil && ended.Valid {
		var at time.Time
		at, err = time.Parse(time.RFC3339Nano, ended.String)
		ask.endedAt = &at
	}
	if err != nil {
		return nil, err
	}
	return &ask, nil
}

// audited tells whether an action belongs into the audit log. A look does not.
func (a *careAsked) audited() bool { return a.request.Action != servercare.Check }

func careTarget(q servercare.Request) string {
	switch q.Action {
	case servercare.Update:
		return string(q.Scope)
	case servercare.Clean:
		target := ""
		for i, part := range q.Parts {
			if i > 0 {
				target += " "
			}
			target += string(part)
		}
		return target
	case servercare.Restart:
		return string(q.Service)
	case servercare.Upgrade:
		return q.Version
	case servercare.ExtensionInstall, servercare.ExtensionLoad:
		return q.Extension
	case servercare.ExtensionOn, servercare.ExtensionOff:
		// The list of the audit log shows no metadata, so the database stands here.
		return q.Extension + " in " + q.Database
	case servercare.ExtensionUpdate:
		if len(q.Targets) == 1 {
			return q.Extension + " in " + q.Targets[0]
		}
		return q.Extension + " in " + strconv.Itoa(len(q.Targets)) + " databases"
	}
	return "server"
}

// careAction is the name of an action in the audit log. The extensions are
// something of PostgreSQL there, though the same job does the work.
func careAction(q servercare.Request) string {
	switch q.Action {
	case servercare.ExtensionInstall:
		return "postgres.extension.install"
	case servercare.ExtensionOn:
		return "postgres.extension.on"
	case servercare.ExtensionOff:
		return "postgres.extension.off"
	case servercare.ExtensionLoad:
		return "postgres.extension.load"
	case servercare.ExtensionUpdate:
		return "postgres.extension.update"
	}
	return "server." + string(q.Action)
}

func careMeta(q servercare.Request) map[string]any {
	switch q.Action {
	case servercare.Update:
		return map[string]any{"databases": q.Databases}
	case servercare.ExtensionInstall, servercare.ExtensionLoad:
		return map[string]any{"extension": q.Extension}
	case servercare.ExtensionOn, servercare.ExtensionOff:
		return map[string]any{"extension": q.Extension, "database": q.Database}
	case servercare.ExtensionUpdate:
		return map[string]any{"extension": q.Extension, "version": q.Version, "database_count": len(q.Targets), "databases": listedNames(q.Targets)}
	}
	return map[string]any{}
}

// listedNames puts names of databases into one text for the audit log. Only as many as
// there is room for are written out; their number stands beside them.
func listedNames(names []string) string {
	const room = 1000 // the log takes 1024 characters
	text := ""
	for _, name := range names {
		if len(text)+len(name)+len(", …") > room {
			return text + ", …"
		}
		if text != "" {
			text += ", "
		}
		text += name
	}
	return text
}

func (a *careAsked) record(tx *sql.Tx, outcome string, meta map[string]any) error {
	if !a.audited() {
		return nil
	}
	if !audit.Knows(careAction(a.request)) {
		// A later release asked for it, and a rollback came before its end. Without an end
		// nothing else could begin on this server.
		return audit.EndTx(tx, a.requestID, outcome)
	}
	return audit.RecordTx(tx, a.actor, careAction(a.request), careTarget(a.request), outcome, a.requestID, a.clientIP, meta)
}

// begin remembers a request and records that it was made, in one step.
func (a *careAsked) begin(db *sql.DB) error {
	request, err := a.store()
	if err != nil {
		return err
	}
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.Exec(`INSERT OR REPLACE INTO server_care_request (one, request, actor, request_id, client_ip) VALUES (1, ?, ?, ?, ?)`,
		request, a.actor, a.requestID, a.clientIP); err != nil {
		return err
	}
	if err := a.record(tx, "started", careMeta(a.request)); err != nil {
		return err
	}
	return tx.Commit()
}

// end records how a request ended. The row changes in the same step, so a
// restart of the console between the two cannot lose the event or repeat it.
func (a *careAsked) end(db *sql.DB, run *careRun) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.Exec(`UPDATE server_care_request SET ended_at = ?, failed = ?`, run.EndedAt.UTC().Format(time.RFC3339Nano), run.Failed); err != nil {
		return err
	}
	outcome, meta := "success", careMeta(a.request)
	if run.Failed != "" {
		outcome, meta["failed"] = "failure", run.Failed
	}
	switch a.request.Action {
	case servercare.Update:
		meta["updated"] = run.Updated
	case servercare.Clean:
		meta["removed"], meta["freed"] = run.Removed, run.Freed
		if slices.Contains(a.request.Parts, servercare.PartMemory) {
			meta["freed_memory"] = run.FreedMemory
		}
	case servercare.ExtensionUpdate:
		if len(run.Refused) > 0 {
			refused := []string{}
			for _, one := range run.Refused {
				refused = append(refused, one.Database)
			}
			meta["refused"] = listedNames(refused)
		}
	}
	if err := a.record(tx, outcome, meta); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	a.endedAt, a.failed = run.EndedAt, run.Failed
	return nil
}

// settleCare records the end of the last request once it is over. It returns the
// request and says whether it is still open. The caller holds careMu.
func (s *Server) settleCare(now time.Time) (ask *careAsked, open bool, err error) {
	ask, err = loadCareAsked(s.db)
	if err != nil || ask == nil || ask.endedAt != nil {
		return ask, false, err
	}
	run, _ := s.careNow(ask, now)
	if run.busy() {
		return ask, true, nil
	}
	if run.Failed == careNotStarted {
		// It is over for the console, so it must not begin later.
		err := os.Remove(s.care.request)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return ask, true, err
		}
		if err != nil {
			// The job was quicker. By now it may even be done.
			if run, _ = s.careNow(ask, now); run.busy() {
				return ask, true, nil
			}
		}
	}
	return ask, false, ask.end(s.db, run)
}

// WatchServerCare records how requests to the root job end, until ctx ends. It
// also finds those from before a restart of the console.
func (s *Server) WatchServerCare(ctx context.Context) {
	for {
		s.careMu.Lock()
		_, open, err := s.settleCare(time.Now())
		s.careMu.Unlock()
		if err != nil {
			s.noteCareFailure("request", err)
		}
		var again <-chan time.Time
		if open || err != nil {
			again = time.After(s.careTimes.poll)
		}
		select {
		case <-ctx.Done():
			return
		case <-again:
		case <-s.careWake:
		}
	}
}

// writeCareRequest replaces the request in one step. The path unit starts the job.
func writeCareRequest(path string, request servercare.Request) error {
	body, err := json.Marshal(request)
	if err != nil {
		return err
	}
	return writeForJob(path, append(body, '\n'))
}
