package backupops

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/SSujitX/redgres/internal/backup"
	"github.com/SSujitX/redgres/internal/backupwork"
	"github.com/SSujitX/redgres/internal/copies"
)

const askedID = "0123456789abcdef0123456789abcdef"

// testJob is a job of a server that is made of folders. src can be changed between
// two runs.
func testJob(t *testing.T, src *fakeSource) (*backupJob, *runner) {
	t.Helper()
	first := testRunner(t, src)
	consoles, state := t.TempDir(), filepath.Join(t.TempDir(), "redgres-backup")
	j := &backupJob{
		requestFile: filepath.Join(consoles, "backup.request"), stopFile: filepath.Join(consoles, "backup.stop"),
		runFile: filepath.Join(state, "backup.json"), privateDir: filepath.Join(state, "private"),
		dailyWait: 5 * time.Second, ownerWait: time.Second, stuckWait: time.Millisecond,
		logf: t.Logf, goesDown: func() bool { return false },
	}
	j.schedule = schedule{file: filepath.Join(consoles, "backup-schedule.json"), timer: filepath.Join(consoles, "redgres-backup.timer"),
		stamp: filepath.Join(j.privateDir, "daily"), logf: t.Logf}
	if err := os.WriteFile(j.schedule.timer, nil, 0o644); err != nil { // set up just now
		t.Fatal(err)
	}
	j.load = func() (*runner, error) {
		r := *first
		return &r, nil
	}
	return j, first
}

func (j *backupJob) ask(t *testing.T, at time.Time) {
	t.Helper()
	writeRequest(t, j.requestFile, backupwork.BackupRequest{ID: askedID, At: at})
}

// chooses writes a schedule as the console does. Its time is the last half hour, so that
// its last moment was on this day.
func (j *backupJob) chooses(t *testing.T, change func(*backupwork.Schedule)) {
	t.Helper()
	chosen := backupwork.DefaultSchedule()
	now := time.Now()
	chosen.Time = fmt.Sprintf("%02d:%02d", now.Hour(), now.Minute()/30*30)
	if change != nil {
		change(&chosen)
	}
	raw, err := json.Marshal(chosen)
	if err == nil {
		err = os.WriteFile(j.schedule.file, raw, 0o600)
	}
	if err != nil {
		t.Fatal(err)
	}
}

// isDue lets the last automatic backup be the one of the day before.
func (j *backupJob) isDue(t *testing.T) {
	t.Helper()
	if _, err := os.Lstat(j.schedule.file); errors.Is(err, fs.ErrNotExist) {
		j.chooses(t, nil)
	}
	run := j.last()
	run.DailyAt = time.Now().Add(-24 * time.Hour)
	if err := errors.Join(os.MkdirAll(filepath.Dir(j.runFile), 0o755), writeRecord(j.runFile, run)); err != nil {
		t.Fatal(err)
	}
}

// rest changes when the next one by hand can begin.
func (j *backupJob) rest(t *testing.T, until time.Time) {
	t.Helper()
	run := j.last()
	run.PauseUntil = &until
	if err := writeRecord(j.runFile, run); err != nil {
		t.Fatal(err)
	}
}

func readStatus(t *testing.T, r *runner) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(r.catalogDir, backup.StatusName))
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func TestTheConsoleSeesWhatADailyBackupDoes(t *testing.T) {
	src := &fakeSource{}
	j, r := testJob(t, src)
	var during, testing backupwork.BackupRun
	src.onCapture = func() { during = j.last() }
	src.onTest = func() { testing = j.last() }
	if err := j.run(t.Context()); err != nil {
		t.Fatal(err)
	}
	set := loadCurrent(t, r).BackupSetID
	if during.By != backupwork.ByTimer || !backupwork.ValidID(during.ID) || during.Step != backupwork.StepPreparing || during.EndedAt != nil || during.Backup != "" {
		t.Errorf("during the capture: %+v", during)
	}
	if testing.ID != during.ID || testing.Backup != set {
		t.Errorf("during the test: %+v, the backup is %s", testing, set)
	}
	run := j.last()
	if run.ID != during.ID || run.EndedAt == nil || run.Step != "" || run.Failed != "" || run.Backup != set || run.Seconds < 1 || run.PauseUntil != nil {
		t.Errorf("at the end: %+v", run)
	}
}

func TestABackupByHand(t *testing.T) {
	src := &fakeSource{}
	j, r := testJob(t, src)
	src.onCapture = func() {
		if _, err := os.Lstat(j.requestFile); !errors.Is(err, fs.ErrNotExist) {
			t.Error("the request is still there while the backup is made")
		}
		if run := j.last(); run.PauseUntil == nil {
			t.Error("without a pause from the start, a power cut allows the next one at once")
		}
	}
	j.ask(t, time.Now())
	started := time.Now()
	if err := j.run(t.Context()); err != nil {
		t.Fatal(err)
	}
	run := j.last()
	if run.ID != askedID || run.By != backupwork.ByOwner || run.PauseUntil == nil || run.PauseUntil.Before(started.Add(backupwork.BackupPause)) {
		t.Fatalf("run = %+v", run)
	}
	status := loadStatus(t, r)
	if status.LastRun == nil || status.LastRun.Outcome != backup.OutcomeSucceeded || status.LastBackup == nil || status.LastRestoreTest == nil {
		t.Fatalf("status = %+v", status)
	}

	// The pause goes on through a daily one.
	if err := j.run(t.Context()); err != nil {
		t.Fatal(err)
	}
	after := j.last()
	if after.By != backupwork.ByTimer || after.PauseUntil == nil || !after.PauseUntil.Equal(*run.PauseUntil) || after.Seconds < 1 {
		t.Fatalf("after the daily one: %+v", after)
	}
	src.onCapture = func() { t.Error("a backup was made in the pause") }
	j.ask(t, time.Now())
	if err := j.run(t.Context()); err != nil {
		t.Fatal(err)
	}
	if last := j.last(); last.ID != after.ID {
		t.Fatalf("a refused request is told as a run: %+v", last)
	}

	// Over, or from a clock that was wrong.
	for _, until := range []time.Time{time.Now().Add(-time.Second), time.Now().AddDate(2, 0, 0)} {
		made := false
		src.onCapture = func() { made = true }
		j.rest(t, until)
		j.ask(t, time.Now())
		if err := j.run(t.Context()); err != nil || !made {
			t.Fatalf("pause until %s: made %v, %v", until, made, err)
		}
	}
}

// The copy away from this server is asked for once, after everything else, and is no part
// of what the run says about itself.
func TestACopyIsAskedForWhenTheBackupIsComplete(t *testing.T) {
	src := &fakeSource{}
	j, r := testJob(t, src)
	var asked []string
	j.sendAway = func(ctx context.Context, id string) {
		if run := j.last(); run.EndedAt == nil || run.Backup != id || ctx.Err() != nil {
			t.Errorf("asked for %s during %+v, %v", id, run, ctx.Err())
		}
		release, err := j.lock(ctx, &progress{path: filepath.Join(t.TempDir(), "run.json"), logf: t.Logf})
		if err != nil {
			t.Fatalf("the next backup would have to wait: %v", err)
		}
		release()
		asked = append(asked, id)
	}
	if err := j.run(t.Context()); err != nil {
		t.Fatal(err)
	}
	if want := []string{loadCurrent(t, r).BackupSetID}; !slices.Equal(asked, want) {
		t.Fatalf("asked for %v, want %v", asked, want)
	}

	// If this server is lost, a backup that did not pass its test may be all there is.
	src.testErr = errors.New("pg_restore failed")
	if err := j.run(t.Context()); err == nil || len(asked) != 2 || asked[1] != j.last().Backup {
		t.Fatalf("after a failed test: %v, asked for %v", err, asked)
	}
	src.captureErr = errors.New("pg_dump failed")
	if err := j.run(t.Context()); err == nil || len(asked) != 2 {
		t.Fatalf("without a backup: %v, asked for %v", err, asked)
	}
	ctx, stop := context.WithCancel(t.Context())
	src.captureErr, src.onTest = nil, stop
	if err := j.run(ctx); err == nil || len(asked) != 3 {
		t.Fatalf("a stopped test: %v, asked for %v", err, asked)
	}
}

func TestABackupIsAsGoodWithoutAHelperForTheCopies(t *testing.T) {
	requireLinux(t) // Windows says something else about a socket that is not there
	var said []string
	logf := func(format string, args ...any) { said = append(said, fmt.Sprintf(format, args...)) }
	sendAway(t.Context(), copies.Client{Path: filepath.Join(t.TempDir(), "no.sock")}, askedID, logf)
	if len(said) != 0 {
		t.Fatalf("a server without copies says %q", said)
	}
}

func TestARequestThatIsNotOneMakesNoBackup(t *testing.T) {
	j, r := testJob(t, &fakeSource{onCapture: func() { t.Error("a backup was made") }})
	for name, request := range map[string]any{
		"too old":         backupwork.BackupRequest{ID: askedID, At: time.Now().Add(-backupwork.RequestLife - time.Second)},
		"from the future": backupwork.BackupRequest{ID: askedID, At: time.Now().Add(time.Minute)},
		"without an ID":   backupwork.BackupRequest{At: time.Now()},
		"something else":  map[string]string{"run": "everything"},
	} {
		writeRequest(t, j.requestFile, request)
		if err := j.run(t.Context()); err != nil {
			t.Errorf("%s: %v", name, err)
		}
		if _, err := os.Lstat(j.requestFile); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("%s: it is still there, and systemd starts the job again", name)
		}
	}
	for _, path := range []string{j.runFile, r.catalogDir} {
		if _, err := os.Lstat(path); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("%s was made", path)
		}
	}
}

func TestARequestGoesBeforeBrokenSettingsAreRead(t *testing.T) {
	j, _ := testJob(t, &fakeSource{})
	broken := errors.New("REDGRES_BACKUP_KEEP is not a number")
	j.load = func() (*runner, error) { return nil, broken }
	j.ask(t, time.Now())
	if err := j.run(t.Context()); !errors.Is(err, broken) {
		t.Fatalf("run: %v", err)
	}
	if _, err := os.Lstat(j.requestFile); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("the request is still there, and systemd starts the job again")
	}
}

// The timer asks every half hour. An answer that nobody noted would be a failure each time.
func TestBrokenSettingsFailOnceForEachMoment(t *testing.T) {
	j, _ := testJob(t, &fakeSource{})
	broken := errors.New("REDGRES_BACKUP_KEEP is not a number")
	j.load = func() (*runner, error) { return nil, broken }
	j.isDue(t)
	if !j.schedule.due(time.Now(), j.last().DailyAt) {
		t.Fatal("nothing is due")
	}
	if err := j.run(t.Context()); !errors.Is(err, broken) {
		t.Fatalf("run: %v", err)
	}
	if j.schedule.due(time.Now(), j.last().DailyAt) {
		t.Error("it is due again")
	}
	if last := j.last(); last.ID != "" || !last.StartedAt.IsZero() {
		t.Errorf("the console would show a run that never was: %+v", last)
	}
}

func TestTheDailyBackupIsNotLostToARequest(t *testing.T) {
	made := 0
	src := &fakeSource{onCapture: func() { made++ }}
	j, _ := testJob(t, src)
	run := func(what string, want int, by backupwork.By) {
		t.Helper()
		made = 0
		_ = j.run(t.Context())
		if last := j.last(); made != want || last.By != by {
			t.Errorf("%s: %d backups, the last one by %s", what, made, last.By)
		}
	}
	refused := func() { j.ask(t, time.Now().Add(-time.Hour)) }
	good := func() {
		j.rest(t, time.Now())
		j.ask(t, time.Now())
	}
	j.chooses(t, nil)
	refused()
	run("backups were set up after the moment of this day", 0, "")
	j.isDue(t)
	refused()
	run("a refused request at the same time", 1, backupwork.ByTimer)
	refused()
	run("another one right after it", 0, backupwork.ByTimer)

	j.isDue(t)
	good()
	run("a good one by hand at the same time", 1, backupwork.ByOwner)
	refused()
	run("a refused one after the good one", 0, backupwork.ByOwner)

	j.isDue(t)
	good()
	src.captureErr = failuref(backup.FailurePostgresBackup, "pg_dump failed")
	run("one by hand that failed", 2, backupwork.ByTimer)
	good()
	run("one by hand that failed after an automatic one that failed", 1, backupwork.ByOwner)

	src.captureErr = nil
	j.isDue(t)
	j.chooses(t, func(chosen *backupwork.Schedule) { chosen.Enabled = false })
	refused()
	run("automatic backups are off", 0, backupwork.ByOwner)
	good()
	run("one by hand while they are off", 1, backupwork.ByOwner)

	j.isDue(t)
	j.chooses(t, func(chosen *backupwork.Schedule) { chosen.Since = time.Now() })
	refused()
	run("the time was chosen after it had passed", 0, backupwork.ByOwner)
}

// status.json belongs to the application user.
func TestTheConsoleGetsNoDailyBackupByChangingTheStatus(t *testing.T) {
	src := &fakeSource{}
	j, r := testJob(t, src)
	j.isDue(t)
	if err := j.run(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(r.catalogDir, backup.StatusName)); err != nil {
		t.Fatal(err)
	}
	src.onCapture = func() { t.Error("a backup was made for a refused request") }
	j.ask(t, time.Now().Add(-time.Hour))
	if err := j.run(t.Context()); err != nil {
		t.Fatal(err)
	}
}

func TestADailyBackupThatTheEndOfTheServerPreventsIsInTheStatus(t *testing.T) {
	src := &fakeSource{}
	j, r := testJob(t, src)
	if err := j.run(t.Context()); err != nil {
		t.Fatal(err)
	}
	ctx, shutdown := context.WithCancel(t.Context())
	src.onCapture = shutdown
	j.goesDown = func() bool { return true }
	j.isDue(t)
	j.ask(t, time.Now())
	if err := j.run(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("run: %v", err)
	}
	if last := loadStatus(t, r).LastRun; last.Outcome != backup.OutcomeFailed || *last.FailureCode != backup.FailureInterrupted {
		t.Errorf("status = %+v", last)
	}
	if names := setNames(t, r); len(names) != 1 {
		t.Errorf("sets = %v", names)
	}
}

// systemd ends the job in both cases. After a restart of the server nobody would know that a
// backup is missing, so it is told and made up for. Whoever stops the job wants neither.
func TestABackupThatARestartOfTheServerCutOffIsMadeUpFor(t *testing.T) {
	for _, during := range []string{"capture", "restore test"} {
		for name, c := range map[string]struct {
			goesDown bool
			code     string
		}{
			"the server goes down": {true, backup.FailureInterrupted},
			"systemctl stop":       {false, backup.FailureCancelled},
		} {
			ctx, stop := context.WithCancel(t.Context())
			src := &fakeSource{onCapture: stop}
			if during == "restore test" {
				src = &fakeSource{onTest: stop}
			}
			j, r := testJob(t, src)
			j.goesDown = func() bool { return c.goesDown }
			j.isDue(t)
			if err := j.run(ctx); !errors.Is(err, context.Canceled) {
				t.Fatalf("%s, %s: %v", during, name, err)
			}
			if last := loadStatus(t, r).LastRun; last.FailureCode == nil || *last.FailureCode != c.code || last.FinishedAt == nil {
				t.Errorf("%s, %s: status = %+v", during, name, last)
			}
			if run := j.last(); run.Failed != c.code || j.schedule.due(time.Now(), run.DailyAt) != c.goesDown {
				t.Errorf("%s, %s: run = %+v, due again: %v", during, name, run, !c.goesDown)
			}
		}
	}
}

// The pause stands in this file alone.
func TestWithoutItsRecordThereIsNoBackupByHand(t *testing.T) {
	made := 0
	j, _ := testJob(t, &fakeSource{onCapture: func() { made++ }})
	if err := os.MkdirAll(j.runFile, 0o755); err != nil {
		t.Fatal(err)
	}
	j.ask(t, time.Now())
	if err := j.run(t.Context()); err == nil || made != 0 {
		t.Fatalf("by hand: %d backups, %v", made, err)
	}
	if err := j.run(t.Context()); err != nil || made != 1 {
		t.Fatalf("the daily one: %d backups, %v", made, err)
	}
}

// The timer asks every half hour, also on a server whose disk is broken.
func TestWithoutItsRecordThereIsStillOneBackupForEachMoment(t *testing.T) {
	made := 0
	j, r := testJob(t, &fakeSource{onCapture: func() { made++ }})
	j.chooses(t, nil)
	if err := os.MkdirAll(j.runFile, 0o755); err != nil {
		t.Fatal(err)
	}
	due := func(ago time.Duration) bool {
		t.Helper()
		at := time.Now().Add(-ago)
		if err := os.Chtimes(j.schedule.timer, at, at); err != nil {
			t.Fatal(err)
		}
		return j.schedule.due(time.Now(), j.last().DailyAt)
	}
	if !due(24 * time.Hour) {
		t.Fatal("nothing is due")
	}
	if err := j.run(t.Context()); err != nil || made != 1 {
		t.Fatalf("%d backups, %v", made, err)
	}
	if due(24 * time.Hour) {
		t.Error("the next one begins half an hour later")
	}
	// A wrong clock does not end the backups.
	ahead := time.Now().AddDate(3, 0, 0)
	if err := os.Chtimes(j.schedule.stamp, ahead, ahead); err != nil {
		t.Fatal(err)
	}
	if !due(24 * time.Hour) {
		t.Error("one from the future counts")
	}
	if err := errors.Join(os.Remove(j.schedule.stamp), os.Mkdir(j.schedule.stamp, 0o700)); err != nil {
		t.Fatal(err)
	}
	if err := j.run(t.Context()); err == nil || made != 1 {
		t.Errorf("nothing can be noted: %d backups, %v", made, err)
	}
	if last := loadStatus(t, r).LastRun; last.Outcome != backup.OutcomeFailed || *last.FailureCode != backup.FailureStorage {
		t.Errorf("status = %+v", last)
	}
}

func TestAFailingRunByHandLeavesTheStateOfTheNight(t *testing.T) {
	src := &fakeSource{}
	j, r := testJob(t, src)
	if err := j.run(t.Context()); err != nil {
		t.Fatal(err)
	}
	night := readStatus(t, r)
	good := loadCurrent(t, r).BackupSetID
	byHand := func() backupwork.BackupRun {
		t.Helper()
		j.rest(t, time.Now())
		j.ask(t, time.Now())
		if err := j.run(t.Context()); err == nil {
			t.Fatal("run succeeded")
		}
		return j.last()
	}
	for code, broken := range map[string]fakeSource{
		backup.FailurePostgresUnavailable: {prepareErr: failuref(backup.FailurePostgresUnavailable, "no answer")},
		backup.FailurePostgresBackup:      {captureErr: failuref(backup.FailurePostgresBackup, "pg_dump failed")},
		backup.FailureRestoreTest:         {testErr: errors.New("pg_restore failed")},
	} {
		*src = broken
		if run := byHand(); run.Failed != code || run.EndedAt == nil {
			t.Errorf("%s: %+v", code, run)
		}
		if status := readStatus(t, r); status != night {
			t.Errorf("%s changed the state: %s", code, status)
		}
	}
	if loadCurrent(t, r).BackupSetID != good {
		t.Error("another backup became the current one")
	}

	// One that is good but for a single database counts, and says so about that one.
	*src = fakeSource{closed: []string{"shut"}}
	run := byHand()
	status := loadStatus(t, r)
	if run.Failed != backup.FailurePostgresBackup || run.Backup != loadCurrent(t, r).BackupSetID || run.Backup == good {
		t.Errorf("run = %+v", run)
	}
	if status.LastRun.Outcome != backup.OutcomeSucceeded || len(status.LastBackup.FailedDatabases) != 1 {
		t.Errorf("status = %+v", status)
	}
}

func TestMissingRoomIsSaidInNumbers(t *testing.T) {
	src := &fakeSource{need: space{set: 5 << 30, scratch: 1 << 30}}
	j, r := testJob(t, src)
	r.free = func(string) (int64, uint64, error) { return 2 << 30, 1, nil }
	if err := j.run(t.Context()); err == nil {
		t.Fatal("run succeeded")
	}
	if run := j.last(); run.Failed != backup.FailureDiskFull || run.NeedBytes != 5<<30+spareBytes || run.WantBytes != 6<<30+spareBytes || run.FreeBytes != 2<<30 {
		t.Errorf("before the start: %+v", run)
	}
	src.need, src.captureErr = space{set: 1 << 30}, failure(backup.FailurePostgresBackup, &fs.PathError{Op: "write", Err: syscall.ENOSPC})
	if err := j.run(t.Context()); err == nil {
		t.Fatal("run succeeded")
	}
	// The estimate was too low: at least what is free was not enough.
	if run := j.last(); run.Failed != backup.FailureDiskFull || run.NeedBytes != 2<<30+spareBytes || run.FreeBytes != 2<<30 {
		t.Errorf("in the middle: %+v", run)
	}
}

// The owner reads what would go, and nothing went before. So he need not wait to agree.
func TestTheOwnerAgreesToWhatGoes(t *testing.T) {
	const unit = spareBytes
	src := &fakeSource{need: space{set: unit}}
	j, r := testJob(t, src)
	var hourly []string
	for hour := 12; hour > 5; hour-- {
		id := placeSetBy(t, r, backupwork.ByTimer, hoursAgo(hour), true, "app")
		resizeSet(t, r, id, unit)
		hourly = append(hourly, id)
	}
	spare := spareOf(t, r)
	roomFor(t, r, unit, 1)
	j.ask(t, time.Now())
	if err := j.run(t.Context()); err == nil {
		t.Fatal("run succeeded")
	}
	run := j.last()
	if run.Failed != backup.FailureDiskFull || run.WantBytes != 2*unit || run.PauseUntil == nil || run.PauseUntil.After(time.Now()) || len(setNames(t, r)) != len(hourly) {
		t.Fatalf("run = %+v, %d backups", run, len(setNames(t, r)))
	}
	// The last two are not among those that can be spared, whoever names them.
	writeRequest(t, j.requestFile, backupwork.BackupRequest{ID: askedID, At: time.Now(), Remove: append([]string{hourly[6], hourly[5]}, spare...)})
	if err := j.run(t.Context()); err != nil {
		t.Fatal(err)
	}
	left := setNames(t, r)
	if len(left) != len(hourly) || slices.Contains(left, spare[0]) || !slices.Contains(left, spare[1]) || !slices.Contains(left, hourly[6]) {
		t.Errorf("left are %v, want them without %s", left, spare[0])
	}
}

func TestOnlyOneBackupOfADayIsTested(t *testing.T) {
	src := &fakeSource{}
	j, _ := testJob(t, src)
	tests := 0
	src.onTest = func() { tests++ }
	j.chooses(t, func(s *backupwork.Schedule) { s.Every = 1 })
	run := func(want int, why string) backupwork.BackupRun {
		t.Helper()
		if err := j.run(t.Context()); err != nil {
			t.Fatal(err)
		}
		if tests != want {
			t.Errorf("%s: %d tests, want %d", why, tests, want)
		}
		return j.last()
	}
	first := run(1, "the first one")
	if first.TestedAt.IsZero() || !first.TestedAt.Equal(first.StartedAt) {
		t.Errorf("first = %+v", first)
	}
	if second := run(1, "the next one"); !second.TestedAt.Equal(first.TestedAt) || second.Seconds != first.Seconds {
		t.Errorf("second = %+v", second)
	}
	j.rest(t, time.Now())
	j.ask(t, time.Now())
	run(2, "one by hand")
	last := j.last()
	last.TestedAt = time.Now().AddDate(0, 0, -1)
	if err := writeRecord(j.runFile, last); err != nil {
		t.Fatal(err)
	}
	run(3, "the day after")
	j.chooses(t, nil)
	run(4, "one a day")
	run(5, "one a day, started by root")
}

// The owner chose the time in the zone of the server, and the job writes its records in UTC.
func TestTheTestRunsAtTheChosenTimeInEveryZone(t *testing.T) {
	was := time.Local
	defer func() { time.Local = was }()
	for name, hours := range map[string]int{"east": 6, "here": 0, "west": -5} {
		time.Local = time.FixedZone(name, hours*3600)
		src := &fakeSource{}
		j, _ := testJob(t, src)
		tests := 0
		src.onTest = func() { tests++ }
		j.chooses(t, func(s *backupwork.Schedule) { s.Every = 1 }) // the chosen time was just now
		run := j.last()
		run.TestedAt = time.Now().UTC().Add(-time.Hour)
		if err := errors.Join(os.MkdirAll(filepath.Dir(j.runFile), 0o755), writeRecord(j.runFile, run)); err != nil {
			t.Fatal(err)
		}
		if err := errors.Join(j.run(t.Context()), j.run(t.Context())); err != nil || tests != 1 {
			t.Errorf("%s: %d tests, want the one of the chosen time; %v", name, tests, err)
		}
	}
}

func TestTheOwnerEndsARun(t *testing.T) {
	src := &fakeSource{hang: true}
	j, r := testJob(t, src)
	src.onTest = func() {
		if err := os.WriteFile(j.stopFile, []byte(askedID+"\n"), 0o600); err != nil {
			t.Error(err)
		}
	}
	j.ask(t, time.Now())
	started := time.Now()
	err := j.run(t.Context())
	if !errors.Is(err, context.Canceled) || time.Since(started) > 10*time.Second {
		t.Fatalf("run ended after %s: %v", time.Since(started), err)
	}
	run := j.last()
	if run.Failed != backup.FailureCancelled || run.PauseUntil == nil || run.Seconds != 0 {
		t.Errorf("run = %+v", run)
	}
	if _, err := os.Lstat(j.stopFile); !errors.Is(err, fs.ErrNotExist) {
		t.Error("the stop is still there")
	}
	if names := setNames(t, r); len(names) != 1 {
		t.Errorf("sets = %v, want the one that was complete", names)
	}

	// Ending every one of them does not fill the disk.
	for i := range 4 {
		if i == 3 {
			ageSets(t, r, 3)
		}
		j.rest(t, time.Now())
		j.ask(t, time.Now())
		if err := j.run(t.Context()); !errors.Is(err, context.Canceled) {
			t.Fatalf("run: %v", err)
		}
	}
	if names := setNames(t, r); len(names) != 2 {
		t.Errorf("sets = %v, want the two newest", names)
	}
}

func TestARunWaitsForARestore(t *testing.T) {
	requireLinux(t)
	src := &fakeSource{}
	j, r := testJob(t, src)
	restore := func() func() {
		t.Helper()
		release, err := lockAs(t.Context(), j.privateDir, "backup restore-job", 0)
		if err != nil {
			t.Fatal(err)
		}
		return release
	}
	during := func(release func()) (run backupwork.BackupRun) {
		time.Sleep(800 * time.Millisecond)
		run = j.last()
		release()
		return run
	}
	release, seen := restore(), make(chan backupwork.BackupRun, 1)
	go func() { seen <- during(release) }()
	if err := j.run(t.Context()); err != nil {
		t.Fatal(err)
	}
	if run := <-seen; run.Step != backupwork.StepWaiting || run.By != backupwork.ByTimer || run.EndedAt != nil {
		t.Errorf("while it waited: %+v", run)
	}
	if run := j.last(); run.EndedAt == nil || run.EndedAt.Sub(run.StartedAt) > 700*time.Millisecond+time.Duration(run.Seconds)*time.Second {
		t.Errorf("the time that it waited counts: %+v", run)
	}

	// What does not come to its turn is not lost without a word.
	j.dailyWait = 100 * time.Millisecond
	j.isDue(t)
	release = restore()
	src.onCapture = func() { t.Error("a backup was made beside the restore") }
	if err := j.run(t.Context()); err == nil || !strings.Contains(err.Error(), "restore-job") {
		t.Fatalf("run: %v", err)
	}
	if last := loadStatus(t, r).LastRun; last.Outcome != backup.OutcomeFailed || *last.FailureCode != backup.FailureTimedOut || last.FinishedAt == nil {
		t.Errorf("status = %+v", last)
	}
	if run := j.last(); run.Failed != backup.FailureTimedOut || run.EndedAt == nil {
		t.Errorf("run = %+v", run)
	}
	if !j.schedule.due(time.Now(), j.last().DailyAt) {
		t.Error("the backup is given up, because a restore took too long")
	}

	// The server goes down while it waits.
	j.dailyWait = time.Hour
	down, shutDown := context.WithCancel(t.Context())
	time.AfterFunc(100*time.Millisecond, shutDown)
	if err := j.run(down); !errors.Is(err, context.Canceled) {
		t.Errorf("run: %v", err)
	}
	if !j.schedule.due(time.Now(), j.last().DailyAt) {
		t.Error("the backup is given up, because the server went down while it waited")
	}

	// Whoever sits in front of it is told soon. That one did not begin, so there is no
	// pause after it, and the state of the night stays.
	served := j.last()
	served.DailyAt = time.Now()
	if err := writeRecord(j.runFile, served); err != nil {
		t.Fatal(err)
	}
	night := readStatus(t, r)
	j.ownerWait = 100 * time.Millisecond
	j.ask(t, time.Now())
	if err := j.run(t.Context()); err == nil {
		t.Fatal("run succeeded")
	}
	if run := j.last(); run.ID != askedID || run.Failed != backup.FailureTimedOut || run.PauseUntil != nil {
		t.Errorf("run = %+v", run)
	}
	if readStatus(t, r) != night {
		t.Error("a run by hand that did not begin changed the state")
	}

	// The wait can be ended too.
	j.dailyWait = time.Hour
	ended := make(chan error, 1)
	go func() { ended <- j.run(t.Context()) }()
	for j.last().Step != backupwork.StepWaiting {
		time.Sleep(10 * time.Millisecond)
	}
	if err := os.WriteFile(j.stopFile, []byte(j.last().ID), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := <-ended; !errors.Is(err, context.Canceled) {
		t.Errorf("run: %v", err)
	}
	if last := loadStatus(t, r).LastRun; *last.FailureCode != backup.FailureCancelled {
		t.Errorf("status = %+v", last)
	}
	if j.schedule.due(time.Now(), j.last().DailyAt) {
		t.Error("the owner ended it, and it begins again")
	}
	release()
}

func TestTwoBackupsAreNotMadeAtOnce(t *testing.T) {
	requireLinux(t)
	src := &fakeSource{}
	j, _ := testJob(t, src)
	src.onCapture = func() {
		src.onCapture = nil
		first := j.last()
		if err := j.run(t.Context()); !errors.Is(err, ErrAlreadyRunning) {
			t.Errorf("second run: %v", err)
		}
		if run := j.last(); run.ID != first.ID || run.EndedAt != nil {
			t.Errorf("the second one wrote into the file of the first: %+v", run)
		}
	}
	if err := j.run(t.Context()); err != nil {
		t.Fatal(err)
	}
}

func TestLargeServersGetMoreTime(t *testing.T) {
	src := &fakeSource{}
	r := testRunner(t, src)
	r.free = func(string) (int64, uint64, error) { return 1 << 50, 1, nil }
	during := ""
	src.onCapture = func() { during = readStatus(t, r) }
	for size, longer := range map[int64]bool{20 << 30: false, 1 << 40: true} {
		src.need = space{set: size}
		mustRun(t, r)
		if strings.Contains(during, "limit_seconds") != longer || !strings.Contains(during, backup.OutcomeRunning) {
			t.Errorf("%d GiB: %s", size>>30, during)
		}
		if strings.Contains(readStatus(t, r), "limit_seconds") {
			t.Error("a limit stands in the state of a run that ended")
		}
	}
}

func TestTheConsoleIsNotToldTwiceThatItCannotBeTold(t *testing.T) {
	var log bytes.Buffer
	r := &runner{out: &log}
	p := &progress{path: filepath.Join(t.TempDir(), "missing", "backup.json"), logf: r.logf}
	p.at(backupwork.StepRedis, 0, 0)
	p.at(backupwork.StepRecords, 0, 0)
	if lines := strings.Count(log.String(), "\n"); lines != 1 {
		t.Fatalf("log = %q", log.String())
	}
}

// day is an hour of three days ago or of a day before that. All younger ones stay.
func day(before, hour int) time.Time {
	now := time.Now()
	return time.Date(now.Year(), now.Month(), now.Day()-3-before, hour, 0, 0, 0, time.Local)
}

// placeSet puts a backup from another time into the catalog. A name with a minus is a
// database whose dump did not restore.
func placeSet(t *testing.T, r *runner, at time.Time, tested bool, databases ...string) string {
	t.Helper()
	return placeSetBy(t, r, backupwork.ByUnknown, at, tested, databases...)
}

// placeSetBy adds an inventory, unless nobody knows who asked for the backup.
func placeSetBy(t *testing.T, r *runner, by backupwork.By, at time.Time, tested bool, databases ...string) string {
	t.Helper()
	c, err := openCatalog(r.catalogDir, r.owner)
	if err != nil {
		t.Fatal(err)
	}
	defer c.close()
	set, err := c.newSet()
	if err != nil {
		t.Fatal(err)
	}
	defer set.close()
	set.manifest.CompletedAt, set.manifest.Cluster.SystemIdentifier = at.UTC(), "7300000000000000001"
	for _, name := range databases {
		name, bad := strings.CutPrefix(name, "-")
		kind := map[bool]string{false: backup.ArtifactKindPostgresDatabase, true: backup.ArtifactKindPostgresUnverified}[bad]
		if _, err := set.add(t.Context(), kind, name, name+".dump", func(_ context.Context, f *os.File) error { _, err := f.WriteString(name); return err }); err != nil {
			t.Fatal(err)
		}
	}
	if tested {
		set.manifest.Restore = backup.RestoreEvidence{Isolated: true, Outcome: backup.RestoreOutcomeSucceeded, BackupSetID: set.id, CompletedAt: at.UTC()}
	}
	if by != backupwork.ByUnknown {
		err = set.describe(&backupwork.Inventory{Kind: backupwork.InventoryKind, Version: 1, MadeAt: at.UTC(), By: by})
	}
	if err := errors.Join(err, set.writeManifest(), set.place()); err != nil {
		t.Fatal(err)
	}
	return set.id
}

func TestWhichBackupsAreKept(t *testing.T) {
	type made struct {
		days, hour int
		tested     bool
		databases  string
		kept       bool
	}
	for name, sets := range map[string][]made{
		"the newest of three days, and the two newest": {
			{0, 3, true, "app", true}, {0, 2, true, "app", true}, {0, 1, true, "app", false},
			{1, 5, true, "app", true}, {1, 4, true, "app", false}, {2, 5, true, "app", true},
			{3, 5, true, "app", false}, {9, 5, true, "app", false},
		},
		"a day without a backup does not count": {
			{0, 1, true, "app", true}, {7, 1, true, "app", true}, {14, 1, true, "app", true}, {21, 1, true, "app", false},
		},
		"the newest that passed its test": {
			{0, 1, false, "app", true}, {1, 1, false, "app", true}, {2, 1, false, "app", true}, {3, 1, false, "app", false},
			{8, 1, true, "app", true}, {9, 1, true, "app", false},
		},
		"the newest good one of a database that exists": {
			{0, 1, true, "app", true}, {1, 1, true, "app -shut", true}, {2, 1, true, "app", true},
			{90, 1, true, "app shut", true}, {91, 1, true, "app shut", false},
		},
		"the last good one of a deleted database, for a while": {
			{0, 1, true, "app", true}, {1, 1, true, "app", true}, {2, 1, true, "app", true}, {4, 1, true, "app -gone", false},
			{70, 1, true, "app gone", true}, {71, 1, true, "app gone", false}, {12, 1, true, "app longgone", false},
		},
		"of a deleted database that never restored the last one": {
			{0, 1, true, "app", true}, {1, 1, true, "app", true}, {2, 1, true, "app", true},
			{5, 1, true, "app -gone", true}, {6, 1, true, "app -gone", false},
		},
		"those from the future are the oldest": {
			{-400, 1, true, "app", false}, {0, 1, true, "app", true}, {1, 1, true, "app", true}, {2, 1, true, "app", true},
		},
	} {
		t.Run(name, func(t *testing.T) {
			r := testRunner(t, &fakeSource{closed: []string{"shut"}})
			r.keep = days(3)
			var want []string
			for _, s := range sets {
				if id := placeSet(t, r, day(s.days, s.hour), s.tested, strings.Fields(s.databases)...); s.kept {
					want = append(want, id)
				}
			}
			c, err := openCatalog(r.catalogDir, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer c.close()
			set := &backupSet{id: want[0], failed: []failedDatabase{{name: "shut"}}}
			set.manifest.Artifacts = []backup.Artifact{{Kind: backup.ArtifactKindPostgresDatabase, Name: "app"}}
			since := map[string]time.Time{"gone": time.Now().AddDate(0, 0, -29), "longgone": time.Now().AddDate(0, 0, -31)}
			asked := func(names []string) map[string]time.Time {
				if slices.Contains(names, "app") || slices.Contains(names, "shut") {
					t.Errorf("%q are not deleted", names)
				}
				return since
			}
			removed, _, err := c.prune(t.Context(), r.keep(), set, asked)
			if err != nil {
				t.Fatal(err)
			}
			got := setNames(t, r)
			slices.Sort(got)
			slices.Sort(want)
			if !slices.Equal(got, want) || len(removed) != len(sets)-len(want) {
				t.Errorf("%d are left, want %d; removed %d of %d", len(got), len(want), len(removed), len(sets))
			}
		})
	}
}

// Its backup failed for weeks before somebody deleted the database.
func TestTheLastGoodBackupStaysForAMonthAfterTheDatabaseIsGone(t *testing.T) {
	src := &fakeSource{closed: []string{"shut"}}
	r := testRunner(t, src)
	r.keep = days(1)
	last := placeSet(t, r, day(40, 1), true, "app", "shut")
	there := func() bool { return slices.Contains(setNames(t, r), last) }
	if err := r.run(t.Context()); err == nil || !there() {
		t.Fatalf("while it exists: %v, kept %v", err, there())
	}
	src.closed = nil
	for range 2 {
		if mustRun(t, r); !there() {
			t.Fatal("it went with the first backup without the database")
		}
	}
	since := func(at time.Time) {
		t.Helper()
		if err := writeRecord(r.deletedFile, backupwork.DeletedList{Since: map[string]time.Time{"shut": at}}); err != nil {
			t.Fatal(err)
		}
	}
	since(time.Now().Add(time.Hour)) // the clock was wrong
	mustRun(t, r)
	var list backupwork.DeletedList
	if err := readRecord(r.deletedFile, &list); err != nil || len(list.Since) != 1 || list.Since["shut"].After(time.Now()) || !there() {
		t.Fatalf("list = %+v, %v, kept %v", list, err, there())
	}

	// Somebody makes it again and deletes it again: the month begins anew.
	since(time.Now().Add(-29 * 24 * time.Hour))
	src.closed = []string{"shut"}
	if err := r.run(t.Context()); err == nil {
		t.Fatal("run succeeded")
	}
	src.closed = nil
	mustRun(t, r)
	if err := readRecord(r.deletedFile, &list); err != nil || time.Since(list.Since["shut"]) > time.Hour {
		t.Fatalf("list = %+v, %v", list, err)
	}
	since(time.Now().Add(-31 * 24 * time.Hour))
	if mustRun(t, r); there() {
		t.Error("it is still there after a month")
	}
	if mustRun(t, r); readRecord(r.deletedFile, &list) != nil {
		t.Fatal("no list")
	}
	list = backupwork.DeletedList{}
	if err := readRecord(r.deletedFile, &list); err != nil || len(list.Since) != 0 {
		t.Errorf("a database without a backup is still in the list: %+v, %v", list, err)
	}
}

// The power went during its restore test. Nothing was removed then, and the next one
// has no room.
func TestWhatIsTooOldGoesBeforeTheRoomIsMeasured(t *testing.T) {
	r := testRunner(t, &fakeSource{})
	r.keep = days(1)
	oldest := placeSet(t, r, day(2, 1), true, "app")
	placeSet(t, r, day(1, 1), true, "app")
	placeSet(t, r, day(0, 1), false, "app")
	r.free = func(string) (int64, uint64, error) { return 0, 1, nil }
	if err := r.run(t.Context()); err == nil {
		t.Fatal("run succeeded")
	}
	if names := setNames(t, r); len(names) != 2 || slices.Contains(names, oldest) {
		t.Errorf("sets = %v, want them without %s", names, oldest)
	}
}

func TestABackupThatSomebodyDeletesMeanwhileIsNoFailure(t *testing.T) {
	r := testRunner(t, &fakeSource{})
	placeSet(t, r, day(3, 1), true, "app")
	c, err := openCatalog(r.catalogDir, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer c.close()
	id := setNames(t, r)[0]
	removed, err := removeDirs(t.Context(), c.sets, func() error { return c.sets.RemoveAll(id) }, []string{id})
	if err != nil || len(removed) != 0 {
		t.Fatalf("removed %v, %v", removed, err)
	}
}
