package httpapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/SSujitX/redgres/internal/backup"
	"github.com/SSujitX/redgres/internal/backupwork"
)

const everyDay = `"days":["mon","tue","wed","thu","fri","sat","sun"]`

// choose sends a schedule with the owner password.
func (f *backupsFixture) choose(fields string) *httptest.ResponseRecorder {
	return f.call(http.MethodPut, backupsPath+"/schedule", "{"+fields+`,"owner_password":"`+ownerPassword+`"}`)
}

func (f *backupsFixture) chosen() (got backupwork.Schedule) {
	f.Helper()
	raw, err := os.ReadFile(f.srv.backups.host.schedule)
	if err == nil {
		err = json.Unmarshal(raw, &got)
	}
	if err != nil {
		f.Fatal(err)
	}
	return got
}

func TestTheOwnerChoosesWhenBackupsRun(t *testing.T) {
	f := newBackupsFixture(t)
	got := f.list()
	if s := got.Schedule; s == nil || !s.Enabled || len(s.Days) != 7 || s.Time != "02:30" || s.Stopped || s.NextAt == nil || !s.NextAt.After(time.Now()) || got.KeepDays != 7 {
		t.Fatalf("nothing was chosen: %+v, kept %d", s, got.KeepDays)
	}
	if _, err := os.Lstat(f.srv.backups.host.schedule); err == nil {
		t.Fatal("reading it wrote a choice")
	}

	// The days come in any order.
	rec := f.choose(`"enabled":true,"days":["fri","mon"],"time":"14:00","keep_days":30`)
	var answer struct {
		Schedule scheduleBody `json:"schedule"`
		KeepDays int          `json:"keep_days"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &answer); err != nil || rec.Code != http.StatusOK {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	if s := answer.Schedule; !s.Enabled || !slices.Equal(s.Days, []string{"mon", "fri"}) || s.Time != "14:00" || s.Every != 0 || !slices.Equal(s.Times, []string{"14:00"}) || answer.KeepDays != 30 || s.NextAt == nil || s.NextAt.In(time.Local).Format("15:04") != "14:00" {
		t.Errorf("answer = %+v, %d", s, answer.KeepDays)
	}
	first := f.chosen()
	if first.Invalid() != "" || first.KeepDays != 30 || time.Since(first.Since) > time.Minute {
		t.Errorf("written: %+v", first)
	}
	if info, err := os.Stat(f.srv.backups.host.schedule); err != nil || runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Errorf("%v, %v", info.Mode(), err)
	}
	if got := f.list(); got.KeepDays != 30 || got.Schedule.Time != "14:00" {
		t.Errorf("the page: %+v, kept %d", got.Schedule, got.KeepDays)
	}

	// A backup that is due waits for a restore. Keeping it longer does not give it up.
	if rec := f.choose(`"enabled":true,"days":["mon","fri"],"time":"14:00","keep_days":1`); rec.Code != http.StatusOK {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	if now := f.chosen(); !now.Since.Equal(first.Since) || now.KeepDays != 1 {
		t.Errorf("only the days to keep: %+v", now)
	}
	if rec := f.choose(`"enabled":false,"days":["mon","fri"],"time":"14:00","keep_days":7`); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"next_at":null`) {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	if now := f.chosen(); now.Enabled || !slices.Equal(now.Days, []string{"mon", "fri"}) || now.Since.Equal(first.Since) {
		t.Errorf("off: %+v", now)
	}
	// Several on a chosen day, counted from the time.
	rec = f.choose(`"enabled":true,"days":["mon","fri"],"time":"14:00","every":6,"keep_days":7`)
	if err := json.Unmarshal(rec.Body.Bytes(), &answer); err != nil || rec.Code != http.StatusOK || answer.Schedule.Every != 6 || !slices.Equal(answer.Schedule.Times, []string{"02:00", "08:00", "14:00", "20:00"}) {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	if now := f.chosen(); now.Every != 6 || f.list().Schedule.Every != 6 {
		t.Errorf("every 6 hours: %+v", now)
	}
	want := []string{
		`admin backup.schedule [Mon, Fri at 14:00, kept for 30 days] success {"from":"every day at 02:30","keep_days_from":7}`,
		`admin backup.schedule [Mon, Fri at 14:00, kept for 1 day] success {"from":"Mon, Fri at 14:00","keep_days_from":30}`,
		`admin backup.schedule [off, kept for 7 days] success {"from":"Mon, Fri at 14:00","keep_days_from":1}`,
		`admin backup.schedule [Mon, Fri every 6 hours, counted from 14:00, kept for 7 days] success {"from":"off","keep_days_from":7}`,
	}
	if got := f.audited(); !slices.Equal(got, want) {
		t.Errorf("audit = %q", got)
	}
	f.noSecrets(ownerPassword)
}

func TestAScheduleThatIsRefusedChangesNothing(t *testing.T) {
	f := newBackupsFixture(t)
	good := `"enabled":true,` + everyDay + `,"time":"02:30","keep_days":7`
	for name, c := range map[string]struct{ fields, wrong string }{
		"no day":                {`"enabled":true,"days":[],"time":"02:30","keep_days":7`, "days"},
		"no day, and off":       {`"enabled":false,"time":"02:30","keep_days":7`, "days"},
		"a day twice":           {`"enabled":true,"days":["mon","mon"],"time":"02:30","keep_days":7`, "days"},
		"no such day":           {`"enabled":true,"days":["Monday"],"time":"02:30","keep_days":7`, "days"},
		"between the half hour": {`"enabled":true,` + everyDay + `,"time":"02:31","keep_days":7`, "time"},
		"no time":               {`"enabled":true,` + everyDay + `,"keep_days":7`, "time"},
		"every 5 hours":         {`"enabled":true,` + everyDay + `,"time":"02:30","every":5,"keep_days":7`, "every"},
		"nothing to keep":       {`"enabled":true,` + everyDay + `,"time":"02:30","keep_days":0`, "keep_days"},
		"too much to keep":      {`"enabled":true,` + everyDay + `,"time":"02:30","keep_days":366`, "keep_days"},
	} {
		if got := errorOf(t, f.choose(c.fields)); got.Code != CodeValidationError || got.Fields[c.wrong] != "invalid" {
			t.Errorf("%s: %+v", name, got)
		}
	}
	if rec := f.call(http.MethodPut, backupsPath+"/schedule", "{"+good+`,"owner_password":"no"}`); rec.Code != http.StatusForbidden || errorOf(t, rec).Code != CodeReauthRequired {
		t.Errorf("a wrong password: %d %s", rec.Code, rec.Body)
	}
	if err := os.Remove(f.srv.backups.host.unitFiles[0]); err != nil {
		t.Fatal(err)
	}
	f.refused(f.choose(good), http.StatusServiceUnavailable, CodeDependencyUnavailable, problemJobMissing)
	if _, err := os.Lstat(f.srv.backups.host.schedule); err == nil {
		t.Error("a schedule was written")
	}
	if got := f.audited(); len(got) != 1 || !strings.Contains(got[0], "failure") {
		t.Errorf("audit = %q", got)
	}
}

func TestAScheduleThatCannotBeWritten(t *testing.T) {
	f := newBackupsFixture(t)
	if err := os.MkdirAll(f.srv.backups.host.schedule+"/x", 0o700); err != nil {
		t.Fatal(err)
	}
	rec := f.choose(`"enabled":false,` + everyDay + `,"time":"02:30","keep_days":7`)
	if rec.Code != http.StatusServiceUnavailable || errorOf(t, rec).Message != scheduleUnwritten {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	if got := f.audited(); len(got) != 1 || !strings.Contains(got[0], "failure") {
		t.Errorf("audit = %q", got)
	}
	// Broken, it counts as the job of root counts it: every day, and nothing old goes.
	if got := f.list(); !got.Schedule.Enabled || got.KeepDays != backupwork.MaxKeepDays {
		t.Errorf("%+v, kept %d", got.Schedule, got.KeepDays)
	}
}

func TestBackupsThatAreLate(t *testing.T) {
	f := newBackupsFixture(t)
	installed := func(ago time.Duration) {
		t.Helper()
		if _, err := f.srv.db.Exec(`UPDATE schema_migrations SET applied_at = ?`, time.Now().Add(-ago).UTC().Format(time.RFC3339Nano)); err != nil {
			t.Fatal(err)
		}
	}
	late := func(what string, want bool) {
		t.Helper()
		if got := f.list().Overdue; got != want {
			t.Errorf("%s: the page says %v", what, got)
		}
		var status backupBody
		rec := f.call(http.MethodGet, "/api/v1/backup", "")
		if err := json.Unmarshal(rec.Body.Bytes(), &status); err != nil || rec.Code != http.StatusOK {
			t.Fatalf("%d %s", rec.Code, rec.Body)
		}
		if status.Overdue != want {
			t.Errorf("%s: the status says %v", what, status.Overdue)
		}
	}
	day := 24 * time.Hour
	installed(time.Hour)
	late("a new server", false)
	installed(3 * day)
	late("a server that never made one", true)

	if err := os.Remove(f.srv.backups.host.timerOn); err != nil {
		t.Fatal(err)
	}
	late("root stopped the timer", false)
	if s := f.list().Schedule; !s.Stopped || s.NextAt != nil {
		t.Errorf("stopped: %+v", s)
	}
	// Without the unit nobody turned it off. Something is broken.
	if err := os.Remove(f.srv.backups.host.timer); err != nil {
		t.Fatal(err)
	}
	late("the timer is gone", true)
	if got := f.list(); got.Schedule != nil || got.Problem != "" {
		t.Errorf("without the timer: %+v, problem %q", got.Schedule, got.Problem)
	}

	if rec := f.choose(`"enabled":false,` + everyDay + `,"time":"02:30","keep_days":7`); rec.Code != http.StatusOK {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	late("off", false)
	if err := os.Remove(f.srv.backups.host.schedule); err != nil {
		t.Fatal(err)
	}
	f.add(testSet{id: strings.Repeat("a", 32), at: time.Now().Add(-3 * day)})
	late("the last one is three days old", true)
	f.say(f.srv.backups.host.backupRun, backupwork.BackupRun{ID: strings.Repeat("c", 32), By: backupwork.ByTimer, StartedAt: time.Now().UTC(), Step: backupwork.StepWaiting})
	late("the next one waits for a restore", true)
	f.add(testSet{id: strings.Repeat("b", 32), at: time.Now().Add(-time.Minute)})
	late("the last one is a minute old", false)
}

// The job makes it again at its next look. A message in between would only be taken back.
func TestTheWatchedBackupThatARestartCutOff(t *testing.T) {
	f := newBackupsFixture(t)
	now := time.Now()
	served, still := now.UTC(), now.Add(-48*time.Hour).UTC()
	look := func(what, code string, dailyAt time.Time, failed string, running bool) {
		t.Helper()
		f.say(filepath.Join(f.catalog, "status.json"), backup.Status{LastRun: &backup.RunStatus{StartedAt: served, FinishedAt: &served, Outcome: backup.OutcomeFailed, FailureCode: &code}})
		f.say(f.srv.backups.host.backupRun, backupwork.BackupRun{ID: strings.Repeat("a", 32), By: backupwork.ByTimer, StartedAt: served, EndedAt: &served, Failed: code, DailyAt: dailyAt})
		if state, err := f.srv.watchBackup(t.Context()); err != nil || state.Failed != failed || state.Running != running {
			t.Errorf("%s: %+v, %v", what, state, err)
		}
	}
	look("it is made again", "interrupted", still, "", true)
	look("the power failed, and it is not", "interrupted", served, "interrupted", false)
	look("another failure", "disk_full", still, "disk_full", false)
	if err := os.Remove(f.srv.backups.host.timerOn); err != nil {
		t.Fatal(err)
	}
	look("nothing makes it again", "interrupted", still, "interrupted", false)
}
