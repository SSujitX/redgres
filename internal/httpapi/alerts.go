package httpapi

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/SSujitX/redgres/internal/audit"
	"github.com/SSujitX/redgres/internal/backup"
	"github.com/SSujitX/redgres/internal/backupwork"
	"github.com/SSujitX/redgres/internal/hoststats"
	"github.com/SSujitX/redgres/internal/notify"
	"github.com/SSujitX/redgres/internal/platform"
	"github.com/SSujitX/redgres/internal/retention"
	"github.com/SSujitX/redgres/internal/securefile"
	"github.com/SSujitX/redgres/internal/toolgate"
	"github.com/SSujitX/redgres/internal/watch"
)

const (
	alertsSettingsName = "alerts.json" // in the folder of the secrets
	alertsStateName    = "alerts-state.json"
	maxAlertWays       = 5

	// toolTime bounds a question to pgAdmin or Redis Insight, and serviceTime one to
	// PostgreSQL, PgBouncer or Redis.
	toolTime    = 5 * time.Second
	serviceTime = 5 * time.Second
	// knownAddress is how long an address stays known after a sign-in from it.
	knownAddress = 90 * 24 * time.Hour
	// settlingIn is the first day of a server, when the owner signs in from here and
	// there and every address is new.
	settlingIn = 24 * time.Hour
	// alertsRepeatLog is how often the log gets the same failure.
	alertsRepeatLog = time.Hour
)

// alertsSettings is the file of the owner's choices (ADR-031). It holds secrets, so it
// has mode 0600 and never goes into SQLite, a backup, the log or an answer.
type alertsSettings struct {
	ServerName string `json:"server_name,omitempty"` // empty is the name that the server gives itself
	// QuietSignIns is no word about a sign-in from a new address.
	QuietSignIns bool         `json:"quiet_sign_ins,omitempty"`
	Ways         []notify.Way `json:"ways"`
	Life         *notify.Life `json:"life,omitempty"`
}

// alertSender is notify.Sender, or what a test puts in its place.
type alertSender interface {
	watch.Sender
	FindChat(ctx context.Context, token string) (string, error)
}

// alerts is what the console watches, and whom it tells.
type alerts struct {
	watcher *watch.Watcher
	sender  alertSender
	mu      sync.Mutex // the settings file
	tests   countWindow
	// failures are the last ones that the log has, each kind on its own.
	stateFailure, failure logsFailure
	lastWords             sync.WaitGroup // on their way
	// databases are the folders where PostgreSQL can have its data on this server.
	databases []string
	name      func() string
}

func (s *Server) alertsSettingsFile() string {
	return filepath.Join(s.stateDir(), "secrets", alertsSettingsName)
}

func (s *Server) alertsStateFile() string { return filepath.Join(s.stateDir(), alertsStateName) }

func (s *Server) newAlerts() *alerts {
	raw, err := securefile.ReadRegular(s.alertsStateFile(), nil)
	if errors.Is(err, fs.ErrNotExist) {
		err = nil
	}
	watcher, badState := watch.New(raw)
	if err := cmp.Or(err, badState); err != nil {
		s.log.Error("the state of the alerts cannot be read and begins anew", slog.String("error", err.Error()))
	}
	a := &alerts{
		watcher: watcher, sender: &notify.Sender{},
		databases: []string{"/var/lib/postgresql", "/var/lib/pgsql"},
		name:      func() string { _, server := hoststats.Names(); return cmp.Or(server, "this server") },
	}
	watcher.Here = hoststats.Location
	watcher.Save = func(state []byte) error {
		err := writeForJob(s.alertsStateFile(), state)
		if err != nil {
			s.noteAlertsFailure(&a.stateFailure, "state not written", err)
		}
		return err
	}
	watcher.Facts = watch.Facts{
		Records:      forWatch(serviceTime, s.pingState),
		Postgres:     forWatch(serviceTime, s.postgresPing),
		PgBouncer:    forWatch(serviceTime, s.pgbouncerPing),
		Redis:        forWatch(serviceTime, s.redisPing),
		PgAdmin:      forWatch(toolTime, s.pgAdminPing),
		RedisInsight: forWatch(toolTime, s.redisInsightPing),
		Connections:  s.watchConnections,
		Locks:        s.watchLocks,
		RedisState:   s.watchRedis,
		Disks:        s.watchDisks,
		Memory:       s.watchMemory,
		Backup:       s.watchBackup,
		Copy:         s.watchCopy,
		Domain:       s.watchDomain,
		Updates:      s.watchUpdates,
		SignIns:      s.watchSignIns,
	}
	return a
}

// noteAlertsFailure logs an error once an hour while it stays the same. The path is left
// out: the one of a file that is replaced has another name each time, so every error would
// be a new one, and with a full disk that fills the log.
func (s *Server) noteAlertsFailure(last *logsFailure, what string, err error) {
	reason := withoutPath(err)
	if last.isNewAfter(what+reason, time.Now(), alertsRepeatLog) {
		s.log.Error("alerts", slog.String("what", what), slog.String("error", reason))
	}
}

func withoutPath(err error) string {
	var path *fs.PathError
	var link *os.LinkError
	switch {
	case errors.As(err, &path):
		return path.Op + ": " + path.Err.Error()
	case errors.As(err, &link):
		return link.Op + ": " + link.Err.Error()
	}
	return err.Error()
}

// WatchAlerts looks after the server every minute and tells the owner, until ctx ends. The
// program waits for it, because what it told last is written then.
func (s *Server) WatchAlerts(ctx context.Context) {
	defer s.alerts.watcher.Stop()
	ticker := time.NewTicker(watch.Every)
	defer ticker.Stop()
	for {
		s.lookAfter(ctx, time.Now())
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (s *Server) lookAfter(ctx context.Context, now time.Time) {
	s.alerts.watcher.Look(ctx, now)
	settings, err := s.readAlerts()
	if err != nil {
		s.noteAlertsFailure(&s.alerts.failure, "settings not read", err)
		s.alerts.watcher.Lost()
		return
	}
	s.alerts.watcher.Tell(ctx, now, watch.Settings{Server: s.alertsName(settings), SignIns: !settings.QuietSignIns, Ways: settings.Ways, Life: settings.Life}, s.alerts.sender)
}

func (s *Server) alertsName(settings alertsSettings) string {
	return cmp.Or(settings.ServerName, s.alerts.name())
}

// readAlerts returns no settings with an error when the file is damaged. A server without
// the file has none.
func (s *Server) readAlerts() (alertsSettings, error) {
	raw, err := securefile.ReadRegular(s.alertsSettingsFile(), nil)
	if errors.Is(err, fs.ErrNotExist) {
		return alertsSettings{}, nil
	}
	if err != nil {
		return alertsSettings{}, err
	}
	var settings alertsSettings
	if json.Unmarshal(raw, &settings) != nil {
		return alertsSettings{}, errors.New("the file is not valid") // the reason would quote it
	}
	valid := len(settings.Ways) <= maxAlertWays && validServerName(settings.ServerName)
	seen := map[string]bool{}
	for _, way := range settings.Ways {
		valid = valid && notify.ValidID(way.ID) && !seen[way.ID] && way.Check() == nil
		seen[way.ID] = true
	}
	if !valid || settings.Life != nil && settings.Life.Check() != nil {
		return alertsSettings{}, errors.New("the file is not valid")
	}
	return settings, nil
}

// forWatch asks a service with a limit, and says what is not on this server.
func forWatch(limit time.Duration, ping platform.PingFunc) func(context.Context) error {
	return func(ctx context.Context) error {
		ctx, cancel := context.WithTimeout(ctx, limit)
		defer cancel()
		err := ping(ctx)
		if errors.Is(err, platform.ErrNotConfigured) || errors.Is(err, platform.ErrNotAsked) {
			return watch.ErrNotSetUp
		}
		return err
	}
}

func (s *Server) pgAdminPing(ctx context.Context) error {
	cfg := s.liveConfig()
	return askTool(ctx, toolClient, cfg.PgAdminURL, cfg.ToolGatePgAdminUpstream, "/misc/ping")
}

func (s *Server) redisInsightPing(ctx context.Context) error {
	cfg := s.liveConfig()
	client := toolClient
	if cfg.ToolGateRedisSocket != "" {
		// Never the address: Redis Insight without its door is one that does not answer.
		door := toolgate.SocketTransport(cfg.ToolGateRedisSocket)
		defer door.CloseIdleConnections()
		client = &http.Client{Transport: door, CheckRedirect: toolClient.CheckRedirect}
	}
	return askTool(ctx, client, cfg.RedisInsightURL, cfg.ToolGateRedisUpstream, "/api/health/")
}

// toolClient asks only this server itself, so no proxy and no redirect has a part in it.
var toolClient = &http.Client{
	Transport:     &http.Transport{MaxIdleConns: 2, IdleConnTimeout: time.Minute, ResponseHeaderTimeout: toolTime},
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

// askTool reports whether pgAdmin or Redis Insight answers. An answer that is no fault of
// the server is one, also when the address of the question has moved in a newer version.
func askTool(ctx context.Context, client *http.Client, link, upstream, path string) error {
	switch {
	case link == "":
		return platform.ErrNotConfigured
	case upstream == "":
		return platform.ErrNotAsked
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimSuffix(upstream, "/")+path, nil)
	if err != nil {
		return err
	}
	answer, err := client.Do(request)
	if err != nil {
		return err
	}
	_ = answer.Body.Close()
	if answer.StatusCode >= http.StatusInternalServerError {
		return errors.New("the tool answered with a fault")
	}
	return nil
}

func (s *Server) watchConnections(ctx context.Context) (used, most int, err error) {
	if s.postgres == nil {
		return 0, 0, watch.ErrNotSetUp
	}
	status, err := s.postgres.Status(ctx)
	// The console counts among the used ones, also with a reserved one.
	most = status.MaxConnections - status.Kept
	return min(status.Connections, most), most, err
}

func (s *Server) watchLocks(ctx context.Context) (watch.LockState, error) {
	if s.postgres == nil {
		return watch.LockState{}, watch.ErrNotSetUp
	}
	use, err := s.postgres.LockUse(ctx)
	return watch.LockState{Percent: use.Percent, Database: use.Database, User: use.User}, err
}

func (s *Server) watchRedis(ctx context.Context) (watch.RedisState, error) {
	if s.redis == nil {
		return watch.RedisState{}, watch.ErrNotSetUp
	}
	m, err := s.redis.Status(ctx)
	return watch.RedisState{Used: m.UsedMemoryBytes, Most: m.MaxMemoryBytes, Policy: m.MaxMemoryPolicy, CannotSave: m.CannotSave}, err
}

// watchDisks finds the disks with the databases, the backups and the system among the
// ones that Live stats shows.
func (s *Server) watchDisks(ctx context.Context) ([]watch.Disk, error) {
	ctx, cancel := context.WithTimeout(ctx, statsWait)
	defer cancel()
	stats, err := s.stats.Now(ctx)
	if err != nil {
		return nil, err
	}
	cfg := s.liveConfig()
	var disks []watch.Disk
	at := map[string]int{}
	add := func(holds, folder string) {
		if real, err := filepath.EvalSymlinks(folder); err == nil {
			folder = real
		}
		found := mountOf(stats.Disks, filepath.ToSlash(folder))
		if found == nil {
			return
		}
		i, known := at[found.Mount]
		if !known {
			i = len(disks)
			at[found.Mount] = i
			disks = append(disks, watch.Disk{FreeBytes: found.FreeBytes, Total: found.TotalBytes})
		}
		if !slices.Contains(disks[i].Holds, holds) {
			disks[i].Holds = append(disks[i].Holds, holds)
		}
	}
	if s.postgres != nil && onThisServer(cfg.PostgresHost) {
		for _, folder := range s.alerts.databases {
			if _, err := os.Stat(folder); err == nil {
				add(watch.HoldsDatabases, folder)
			}
		}
	}
	if cfg.BackupCatalogDir != "" {
		add(watch.HoldsBackups, cfg.BackupCatalogDir)
	}
	add(watch.HoldsSystem, "/")
	return disks, nil
}

func onThisServer(host string) bool {
	ip, err := netip.ParseAddr(host)
	return host == "" || host == "localhost" || strings.HasPrefix(host, "/") || err == nil && ip.IsLoopback()
}

// mountOf is the disk that a folder is on, or nil when Live stats does not list it.
func mountOf(disks []hoststats.Disk, folder string) *hoststats.Disk {
	var found *hoststats.Disk
	for i, disk := range disks {
		mount := strings.TrimSuffix(disk.Mount, "/") + "/"
		if strings.HasPrefix(folder+"/", mount) && (found == nil || len(disk.Mount) > len(found.Mount)) {
			found = &disks[i]
		}
	}
	return found
}

func (s *Server) watchMemory(context.Context) ([]watch.Sample, error) {
	points := s.stats.History()
	samples := make([]watch.Sample, len(points))
	for i, point := range points {
		samples[i] = watch.Sample{At: point.At, Percent: point.MemoryPercent}
	}
	return samples, nil
}

// watchBackup judges the backups as the page of the backups does.
func (s *Server) watchBackup(ctx context.Context) (watch.BackupState, error) {
	if s.cfg.BackupCatalogDir == "" {
		return watch.BackupState{}, watch.ErrNotSetUp
	}
	now := time.Now()
	status, err := backup.LoadStatus(s.cfg.BackupCatalogDir, now)
	if err != nil {
		return watch.BackupState{}, err
	}
	run, _, err := readCareFile[backupwork.BackupRun](s.backups.host.backupRun, maxRunFile)
	list := s.storedBackups(run, err == nil && run != nil && run.EndedAt == nil, now)
	state := watch.BackupState{Overdue: s.backupOverdue(ctx, newestOwn(list, now), now), Outside: len(outsideOf(list))}
	if last := status.LastBackup; last != nil {
		state.NewestAt, state.Incomplete = &last.CompletedAt, len(last.FailedDatabases)
		lacks := func(part string) bool {
			return slices.ContainsFunc(last.Without, func(gap backup.Gap) bool { return gap.Part == part }) ||
				slices.ContainsFunc(last.Untested, func(gap backup.Gap) bool { return gap.Part == part && gap.Reason == backup.ReasonRestoreFailed })
		}
		for _, part := range []string{backup.PartRedis, backup.PartRecords} {
			if lacks(part) {
				state.Without = append(state.Without, part)
			}
		}
		state.Untested = slices.ContainsFunc(last.Untested, func(gap backup.Gap) bool {
			return gap.Reason == backup.UntestedNoRoom || gap.Reason == backup.UntestedNoMemory
		})
		// Only another test takes a failed one back. Whoever turned the tests off gets none.
		test := status.LastRestoreTest
		state.TestFailed = test != nil && (test.Outcome == backup.OutcomeFailed || len(test.Parts) > 0) &&
			!slices.ContainsFunc(last.Untested, func(gap backup.Gap) bool { return gap.Reason == backup.UntestedTurnedOff })
	}
	if last := status.LastRun; last != nil {
		state.Running = last.Outcome == backup.OutcomeRunning
		// A copy that did not arrive is a matter of the copies, and one that the owner
		// ended needs no message.
		if code := last.FailureCode; code != nil && *code != backup.FailureOffHost && *code != backup.FailureCancelled {
			state.Failed = *code
		}
		// One that a restart of the server cut off is made again within half an hour, and
		// that one says more.
		if err == nil && run != nil && state.Failed == backup.FailureInterrupted && s.backupDue(run.DailyAt, now) {
			state.Failed, state.Running = "", true
		}
	}
	return state, nil
}

func (s *Server) watchCopy(ctx context.Context) (watch.CopyState, error) {
	if s.cfg.BackupCatalogDir == "" {
		return watch.CopyState{}, watch.ErrNotSetUp
	}
	now := time.Now()
	status, err := backup.LoadStatus(s.cfg.BackupCatalogDir, now)
	if err != nil {
		return watch.CopyState{}, err
	}
	record := s.copiesRecord()
	off := s.offHost(status, record)
	state := watch.CopyState{Place: off.Configured, Late: s.copyLate(ctx, status, off, now), GoodAt: off.LastGoodAt}
	if boot, _ := s.backups.host.boot(); record != nil {
		state.Running = record.Running(boot)
	}
	if off.Configured {
		state.Failed = off.Failed
		if run := status.LastRun; state.Failed == "" && run != nil && run.FailureCode != nil && *run.FailureCode == backup.FailureOffHost {
			state.Failed = backup.FailureOffHost
		}
	}
	return state, nil
}

// watchDomain tells what the last look at the domain found. It asks nobody.
func (s *Server) watchDomain(ctx context.Context) (watch.DomainState, error) {
	switch _, err := (domainStore{s.db}).Get(ctx); {
	case errors.Is(err, errNoDeployment):
		return watch.DomainState{}, watch.ErrNotSetUp
	case err != nil:
		return watch.DomainState{}, err
	}
	trouble, looked := s.domainTrouble()
	if !looked {
		return watch.DomainState{}, errors.New("nobody has looked at the domain yet")
	}
	return watch.DomainState{Open: !trouble.OpenSince.IsZero(), TokenRefused: !trouble.TokenRefusedSince.IsZero(),
		CertificateUntil: trouble.CertificateUntil, CertificateEnding: trouble.CertificateEnding, CertificateWrong: trouble.CertificateWrong,
		DoorUnknown: !trouble.DoorKnown, TokenUnknown: !trouble.TokenKnown, CertificateUnknown: !trouble.CertificateKnown}, nil
}

func (s *Server) watchUpdates(context.Context) (watch.UpdateState, error) {
	found := s.readCareState()
	if found == nil {
		return watch.UpdateState{}, errors.New("nobody has looked for updates yet")
	}
	state := watch.UpdateState{At: found.At, Waiting: found.PackageCount, Security: found.SecurityCount, Restart: found.RebootNeeded}
	if found.Release.Newer {
		state.Waiting++
	}
	return state, nil
}

func (s *Server) watchSignIns(ctx context.Context, after int64) ([]watch.SignIn, int64, error) {
	list, newest, err := s.audit.SignInsAfter(ctx, after, knownAddress)
	if err != nil {
		return nil, 0, err
	}
	var installed time.Time
	days := int(knownAddress / (24 * time.Hour))
	if slices.ContainsFunc(list, func(one audit.SignIn) bool { return one.New }) {
		if installed, err = s.installedAt(ctx); err != nil {
			return nil, 0, err
		}
		// Only the audit log knows where the owner was, and it can be kept for less.
		kept, err := retention.Store{DB: s.db}.Load()
		if err != nil {
			return nil, 0, err
		}
		days = min(days, kept[retention.AuditKeepDays])
	}
	out := make([]watch.SignIn, len(list))
	for i, one := range list {
		out[i] = watch.SignIn{ID: one.ID, At: one.At, Address: shownClient(one.Address), OK: one.OK, Code: one.Code, New: one.New && one.At.Sub(installed) > settlingIn, Days: days}
	}
	return out, newest, nil
}

// shownClient is an address as a person writes it, without the form that IPv4 has
// inside of IPv6.
func shownClient(address string) string {
	if ip := net.ParseIP(address); ip != nil {
		return ip.String()
	}
	return address
}
