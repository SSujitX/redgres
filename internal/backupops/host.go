package backupops

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"os"
	"os/user"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/SSujitX/redgres/internal/backup"
	"github.com/SSujitX/redgres/internal/backupwork"
	"github.com/SSujitX/redgres/internal/config"
	"github.com/SSujitX/redgres/internal/copies"
	"github.com/SSujitX/redgres/internal/hostsystem"
)

const (
	appOSUser      = "redgres"
	scratchRoot    = "/var/tmp"
	offHostDir     = "/etc/redgres-offhost"
	offHostTimeout = 6 * time.Hour

	scopeNote = "backup run supports only the full-stack install, where PostgreSQL and the redgres-redis container run on this host"
)

// Run makes the backup that the timer or the console wants, of the full-stack host
// that settings describe.
func Run(ctx context.Context, settings func() (config.Config, error), version string, out io.Writer) error {
	if runtime.GOOS != "linux" || os.Geteuid() != 0 {
		return errors.New("backup run must be started as root on the Linux host; use: systemctl start redgres-backup.service")
	}
	app, err := lookupAccount(appOSUser)
	if err != nil {
		return err
	}
	logf := func(format string, args ...any) { fmt.Fprintf(out, format+"\n", args...) }
	j := &backupJob{
		console: app, requestFile: backupwork.BackupRequestFile, stopFile: backupwork.StopFile, runFile: backupwork.BackupRunFile,
		privateDir: backupwork.PrivateDir, schedule: installedSchedule(app, logf), dailyWait: dailyWait, ownerWait: ownerWait, stuckWait: stuckWait,
		logf: logf, sendAway: func(ctx context.Context, id string) {
			sendAway(ctx, copies.Client{Path: copies.DefaultSocket}, id, logf)
		},
		goesDown: func() bool { return goesDown(ctx) },
	}
	j.load = func() (*runner, error) {
		cfg, err := settings()
		if err != nil {
			return nil, err
		}
		r, err := newRunner(cfg, app, version, out)
		if err != nil {
			return nil, err
		}
		r.keep = func() int {
			if days := j.schedule.chosen().KeepDays; days > 0 {
				return days
			}
			return cfg.BackupKeep
		}
		return r, nil
	}
	if err := sweepFiles(time.Now()); err != nil {
		j.logf("the unlocked files of a restore stay: %v", err)
	}
	return j.run(ctx)
}

// goesDown asks systemd whether the server itself goes down.
func goesDown(ctx context.Context) bool {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	var state strings.Builder
	// It fails in every state but one, so only the word counts.
	_ = tool{path: systemctl, args: []string{"is-system-running"}, stdout: &state, clean: true}.run(ctx)
	return strings.TrimSpace(state.String()) == "stopping"
}

// sendAway gives a backup to the helper for the copies away from this server.
func sendAway(ctx context.Context, helper copies.Client, id string, logf func(format string, args ...any)) {
	err := helper.Send(ctx, copies.Caller{Actor: "the backup job", Client: "this server"}, id)
	switch {
	case err == nil:
		logf("a copy of backup set %s goes to the other place", id)
	case errors.Is(err, copies.ErrOff), errors.Is(err, copies.ErrThere), errors.Is(err, copies.ErrRunning), errors.Is(err, fs.ErrNotExist): // the last one: no helper is installed
	default:
		logf("no copy of backup set %s was begun: %v", id, err)
	}
}

func newRunner(cfg config.Config, app *account, version string, out io.Writer) (*runner, error) {
	if cfg.BackupCatalogDir == "" {
		return nil, errors.New("REDGRES_BACKUP_CATALOG is not set, so backups are turned off")
	}
	executable, err := os.Executable()
	if err != nil {
		return nil, errors.New("cannot locate the redgres executable")
	}
	r := &runner{
		catalogDir: cfg.BackupCatalogDir, keep: func() int { return cfg.BackupKeep }, restoreTest: cfg.BackupRestoreTest,
		version: version, owner: app, scratchRoot: scratchRoot, deletedFile: backupwork.DeletedFile, free: diskFree, out: out,
	}
	if command := cfg.BackupOffHostCommand; command != "" {
		r.offHost = func(ctx context.Context, setDir string) error { return runOffHost(ctx, command, setDir) }
	}
	postgres, err := lookupAccount(postgresOSUser)
	if err != nil || !cfg.PostgresConfigured() || !cfg.RedisConfigured() || !isLoopback(cfg.PostgresHost) {
		r.sources = []source{unsupported{}}
		return r, nil
	}
	r.sources = []source{
		&postgresSource{as: postgres, restoreAs: restoreAccount, box: sandbox{executable: executable}, port: cfg.PostgresPort, family: hostsystem.Read(""),
			adminDB: cfg.PostgresDatabase, vaultKey: vaultKeyFile, kept: r.kept, logf: r.logf},
		&redisSource{cfg: cfg},
		&sqliteSource{as: app, executable: executable, database: cfg.SQLitePath},
	}
	return r, nil
}

// kept is read under the lock, so that no restore changes it meanwhile. When it
// cannot be read, too much is in the backup, and never too little.
func (r *runner) kept() []backupwork.Kept {
	var list backupwork.KeptList
	if err := readRecord(backupwork.KeptFile, &list); err != nil && !errors.Is(err, fs.ErrNotExist) {
		r.logf("what restores left behind is backed up too, because its list cannot be read: %v", err)
		return nil
	}
	return list.Kept
}

func isLoopback(host string) bool {
	ip := net.ParseIP(host)
	return host == "localhost" || filepath.IsAbs(host) || (ip != nil && ip.IsLoopback())
}

// restoreAccount returns the OS account for the throwaway cluster. It must not
// share an identity with anything that owns data or answers peer authentication.
func restoreAccount() (*account, error) {
	restore, err := lookupAccount(restoreOSUser)
	if err != nil {
		return nil, fmt.Errorf("OS user %s does not exist; install the backup units again to create it", restoreOSUser)
	}
	for _, name := range []string{"root", postgresOSUser, appOSUser} {
		other, err := lookupAccount(name)
		if err != nil {
			return nil, err
		}
		if restore.uid == other.uid || restore.gid == other.gid {
			return nil, fmt.Errorf("OS user %s must not share its user or group ID with %s", restoreOSUser, name)
		}
	}
	return restore, nil
}

func lookupAccount(name string) (*account, error) {
	entry, err := user.Lookup(name)
	if err != nil {
		return nil, fmt.Errorf("OS user %s does not exist; %s", name, scopeNote)
	}
	uid, err1 := strconv.Atoi(entry.Uid)
	gid, err2 := strconv.Atoi(entry.Gid)
	if err := errors.Join(err1, err2); err != nil {
		return nil, err
	}
	return &account{uid: uid, gid: gid}, nil
}

// unsupported records why an app-only install cannot be backed up from here.
type unsupported struct{}

func (unsupported) part() string { return "" }
func (unsupported) prepare(context.Context) (space, error) {
	return space{}, failure(backup.FailureNotSupported, errors.New(scopeNote))
}
func (unsupported) capture(context.Context, *backupSet, string) error            { return nil }
func (unsupported) restoreTest(context.Context, *backupSet, string, guard) error { return nil }

// runOffHost runs the owner's executable with the set directory as its only
// argument. Its output is discarded because it can contain credentials.
func runOffHost(ctx context.Context, command, setDir string) error {
	if err := checkOffHostCommand(command); err != nil {
		return err
	}
	return tool{path: command, args: []string{setDir}, stdout: io.Discard, env: []string{"HOME=/root"}}.run(ctx)
}

// checkOffHostCommand accepts only an executable that nobody but root can
// change, in the one directory where the owner puts it for this purpose. The
// application user can edit the setting, and must not be able to choose which of
// the programs on this host root runs.
func checkOffHostCommand(command string) error {
	if !strings.HasPrefix(command, offHostDir+"/") {
		return errors.New("the off-host command must be in " + offHostDir)
	}
	for path := command; ; path = filepath.Dir(path) {
		info, err := os.Lstat(path)
		if err != nil {
			return errors.New("the off-host command does not exist")
		}
		switch {
		case ownerOf(info) != 0:
			return errors.New("the off-host command and its directories must be owned by root")
		case path == command && (!info.Mode().IsRegular() || info.Mode().Perm()&0o100 == 0 || info.Mode().Perm()&0o077 != 0):
			return errors.New("the off-host command must be a regular file with mode 0700")
		case path != command && (!info.IsDir() || info.Mode().Perm()&0o022 != 0):
			return errors.New("the off-host command must be below directories only root can write")
		}
		if path == filepath.Dir(path) {
			return nil
		}
	}
}
