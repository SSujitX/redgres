package backupops

import (
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/SSujitX/redgres/internal/backupwork"
	"github.com/SSujitX/redgres/internal/copies"
)

func TestScheduleOfTheOwner(t *testing.T) {
	var said string
	dir := t.TempDir()
	s := schedule{file: filepath.Join(dir, "backup-schedule.json"), timer: filepath.Join(dir, "redgres-backup.timer"),
		logf: func(format string, _ ...any) { said = format }}
	if got := s.chosen(); !got.SameMoments(backupwork.DefaultSchedule()) || got.KeepDays != 0 || said != "" {
		t.Errorf("nothing was chosen: %+v, %q", got, said)
	}
	if err := os.WriteFile(s.file, []byte(`{"enabled":false,"days":["sun"],"time":"14:00","keep_days":30}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := s.chosen(); got.Enabled || got.KeepDays != 30 || said != "" {
		t.Errorf("off: %+v, %q", got, said)
	}
	for name, text := range map[string]string{"broken": `{"enabled":false`, "too large": `{"enabled":false,` + strings.Repeat(" ", maxRequest) + `"days":["sun"],"time":"14:00"}`} {
		said = ""
		if err := os.WriteFile(s.file, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		if got := s.chosen(); !got.SameMoments(backupwork.DefaultSchedule()) || got.KeepDays != backupwork.MaxKeepDays || said == "" {
			t.Errorf("%s: %+v, %q", name, got, said)
		}
	}
	if err := os.Remove(s.file); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(s.file, 0o755); err != nil {
		t.Fatal(err)
	}
	if got := s.chosen(); !got.Enabled || got.KeepDays != backupwork.MaxKeepDays {
		t.Errorf("a folder in its place: %+v", got)
	}
}

// systemd stops the look after 30 seconds, and it has to be over before that also when a copy
// waits for a helper that does not answer.
func TestALookDoesNotWaitForTheHelperOfTheCopies(t *testing.T) {
	dir, err := os.MkdirTemp("", "rd") // the path of a socket is short
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	socket := filepath.Join(dir, "s")
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: socket, Net: "unix"}) // as systemd does for a service that does not start
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	record := filepath.Join(dir, "copies.json")
	if err := os.WriteFile(record, []byte(`{"last":{"ended_at":"2026-12-28T02:41:00Z","failed":"no_connection","again":"2026-12-28T02:46:00Z"}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	said, begun := "", time.Now()
	goOn(t.Context(), record, copies.Client{Path: socket}, func(format string, _ ...any) { said = format })
	if took := time.Since(begun); took > 15*time.Second || said == "" {
		t.Fatalf("after %s: %q", took, said)
	}
}

// A server that never had a backup counts from when backups were set up there.
func TestTheFirstAutomaticBackup(t *testing.T) {
	dir := t.TempDir()
	s := schedule{file: filepath.Join(dir, "none"), timer: filepath.Join(dir, "redgres-backup.timer"), logf: t.Logf}
	setUp := time.Date(2026, 12, 27, 15, 0, 0, 0, time.Local)
	if err := os.WriteFile(s.timer, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(s.timer, setUp, setUp); err != nil {
		t.Fatal(err)
	}
	for at, want := range map[time.Time]bool{
		setUp.Add(30 * time.Minute):                        false,
		time.Date(2026, 12, 28, 2, 0, 0, 0, time.Local):    false,
		time.Date(2026, 12, 28, 2, 30, 10, 0, time.Local):  true,
		time.Date(2026, 12, 29, 12, 30, 10, 0, time.Local): true,
	} {
		if got := s.due(at, time.Time{}); got != want {
			t.Errorf("at %s: due is %v", at, got)
		}
	}
}
