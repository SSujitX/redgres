package backupops

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"time"

	"github.com/SSujitX/redgres/internal/backupwork"
	"github.com/SSujitX/redgres/internal/copies"
)

const systemctl = "/usr/bin/systemctl"

// schedule is where the choice of the owner stands. The console writes it, and only the
// jobs of root act on it (ADR-027).
type schedule struct {
	console *account
	file    string
	timer   string // set up with the first version that has backups, and with every update
	stamp   string // of root: see seen
	logf    func(format string, args ...any)
}

func installedSchedule(console *account, logf func(format string, args ...any)) schedule {
	return schedule{console: console, file: backupwork.ScheduleFile, timer: backupwork.TimerFile, stamp: filepath.Join(backupwork.PrivateDir, "daily"), logf: logf}
}

func (s schedule) chosen() backupwork.Schedule {
	chosen, err := backupwork.ReadSchedule(readFromConsole(s.file, s.console))
	if err != nil {
		s.logf("the choice of the owner cannot be read, so it is %s, and old backups stay: %v", chosen, err)
	}
	return chosen
}

// due reports whether an automatic backup has to begin. While the backup job runs, systemd
// does not start it a second time, so the job asks this as well before it ends.
//
// dailyAt comes from the record of root. status.json cannot answer this. It belongs to the
// application user, who could get a backup for every request that is refused.
func (s schedule) due(now, dailyAt time.Time) bool {
	if dailyAt.IsZero() { // none yet, or the last one was made by 1.3
		if info, err := os.Lstat(s.timer); err == nil {
			dailyAt = info.ModTime()
		}
	}
	if info, err := os.Lstat(s.stamp); err == nil && !info.ModTime().After(now) && (info.ModTime().After(dailyAt) || dailyAt.After(now)) {
		dailyAt = info.ModTime()
	}
	return s.chosen().Due(now, dailyAt)
}

// seen notes that an automatic backup began when its record cannot say so. Otherwise the
// next one would begin half an hour later, and the one after that too.
func (s schedule) seen(at time.Time) error {
	file, err := os.OpenFile(s.stamp, os.O_CREATE|os.O_WRONLY|openNoFollow, 0o600)
	if err == nil {
		err = errors.Join(file.Close(), os.Chtimes(s.stamp, at, at))
	}
	return err
}

// Due starts the backup job when the owner wants a backup now. The timer asks it every
// half hour. The answer is a program of its own, so that starting redgres-backup.service
// by hand makes a backup at any time, and one that failed is still seen as failed when
// nothing is due.
func Due(ctx context.Context, out io.Writer) error {
	if runtime.GOOS != "linux" || os.Geteuid() != 0 {
		return errors.New("backup due must run as root on the Linux host; systemd starts it through redgres-backup.timer")
	}
	app, err := lookupAccount(appOSUser)
	if err != nil {
		return err
	}
	logf := func(format string, args ...any) { fmt.Fprintf(out, format+"\n", args...) }
	if installedSchedule(app, logf).due(time.Now(), lastRun(backupwork.BackupRunFile, logf).DailyAt) {
		// It does not wait for the backup, which can take hours.
		err = tool{path: systemctl, args: []string{"start", "--no-block", "redgres-backup.service"}, clean: true}.run(ctx)
	}
	goOn(ctx, backupwork.CopiesFile, copies.Client{Path: copies.DefaultSocket}, logf)
	return err
}

// goOn wakes the helper for a copy that a restart of the server has cut off. systemd gives the
// whole look 30 seconds, and a helper that does not answer must not use them up.
func goOn(ctx context.Context, record string, helper copies.Client, logf func(format string, args ...any)) {
	ctx, stop := context.WithTimeout(ctx, 5*time.Second)
	defer stop()
	if err := copies.Resume(ctx, record, helper); err != nil {
		logf("a copy that was cut off does not go on: %v", err)
	}
}

// lastRun is what the file of the backup job says about the run before. Without it nothing
// is known.
func lastRun(path string, logf func(format string, args ...any)) (run backupwork.BackupRun) {
	if err := readRecord(path, &run); err != nil && !errors.Is(err, fs.ErrNotExist) {
		logf("the last run is not known: %v", err)
		return backupwork.BackupRun{}
	}
	return run
}

// DescribeSchedule says when automatic backups run, for the terminal.
func DescribeSchedule(now time.Time) (string, error) {
	app, err := lookupAccount(appOSUser)
	if err != nil {
		return "", err
	}
	chosen, err := backupwork.ReadSchedule(readFromConsole(backupwork.ScheduleFile, app))
	if err != nil {
		return "", fmt.Errorf("the choice of the owner cannot be read: %w", err)
	}
	if _, err := os.Lstat(backupwork.TimerOn); err != nil {
		return "off, because redgres-backup.timer is disabled", nil
	}
	text := chosen.String()
	if next := chosen.Next(now); !next.IsZero() {
		text += ", next " + next.Format(time.RFC3339)
	}
	return text, nil
}
