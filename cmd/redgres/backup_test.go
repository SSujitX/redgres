package main

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"github.com/SSujitX/redgres/internal/backup"
)

func TestBackupStatusNamesTheDatabasesWithoutABackup(t *testing.T) {
	at := time.Date(2026, 12, 22, 2, 35, 0, 0, time.UTC)
	set := &backup.BackupStatus{CompletedAt: at, DatabaseCount: 2, SizeBytes: 5 << 20}
	status := backup.Status{LastBackup: set}
	print := func() string {
		var out bytes.Buffer
		printStatus(&out, status, true)
		return out.String()
	}
	if got := print(); strings.Contains(got, "WITHOUT") || !strings.Contains(got, "not completed") {
		t.Fatalf("status without a failure:\n%s", got)
	}
	set.FailedDatabases = []backup.FailedDatabase{
		{Name: "shop\x1b[2J", Reason: backup.ReasonRestoreFailed, LastGoodAt: &at},
		{Name: "closed", Reason: backup.ReasonNoConnections},
		{Name: "half", Reason: backup.ReasonInterruptedDrop},
		{Name: "locked", Reason: backup.ReasonDumpFailed},
	}
	const want = `
WITHOUT A GOOD BACKUP in the last backup:
  "shop\x1b[2J": its dump did not pass the restore test; last good backup 2026-12-22T02:35:00Z
  "closed": it accepts no connections; no good backup is kept on this server
  "half": a DROP DATABASE was interrupted; no good backup is kept on this server
  "locked": its dump failed; no good backup is kept on this server
`
	if got := print(); !strings.HasSuffix(got, want) {
		t.Fatalf("status:\n%s\nwant at the end:%s", got, want)
	}
}
