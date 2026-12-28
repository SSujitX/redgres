package main

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"github.com/SSujitX/redgres/internal/backup"
	"github.com/SSujitX/redgres/internal/backupwork"
)

func TestBackupStatusNamesTheDatabasesWithoutABackup(t *testing.T) {
	at := time.Date(2026, 12, 22, 2, 35, 0, 0, time.UTC)
	set := &backup.BackupStatus{CompletedAt: at, DatabaseCount: 2, SizeBytes: 5 << 20}
	status := backup.Status{LastBackup: set}
	print := func() string {
		var out bytes.Buffer
		printStatus(&out, status, true, nil)
		return out.String()
	}
	if got := print(); strings.Contains(got, "WITHOUT") || !strings.Contains(got, "not completed") {
		t.Fatalf("status without a failure:\n%s", got)
	}
	status.LastRestoreTest = &backup.RestoreStatus{CompletedAt: at, Outcome: backup.OutcomeSucceeded, Parts: []string{backup.PartRedis}}
	if got := print(); !strings.Contains(got, "last restore test: succeeded, 2026-12-22T02:35:00Z, but Redis did not restore\n") {
		t.Fatalf("status after a test that Redis did not pass:\n%s", got)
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

	set.FailedDatabases = nil
	set.Without = []backup.Gap{{Part: backup.PartRedis, Reason: backup.FailureRedisUnavailable}, {Part: backup.PartRecords, Reason: backup.FailureDiskFull}}
	set.Untested = []backup.Gap{{Part: backup.PartDatabase, Name: "shop\x1b[2J", Reason: backup.UntestedNoRoom}, {Part: backup.PartDatabases, Reason: backup.UntestedOnceADay}, {Part: backup.PartRedis, Reason: backup.UntestedNoMemory}}
	const gaps = `
The last backup is WITHOUT REDIS, its keys and its users: it did not run or did not answer.

The last backup is WITHOUT THE RECORDS OF REDGRES, its accounts and its audit log: there was not enough room.

The restore test of the last backup:
  "shop\x1b[2J": not tested: not enough room for the test
  the databases: not tested: one backup of each day is
  Redis: not tested: not enough memory for the test
`
	if got := print(); !strings.HasSuffix(got, gaps) {
		t.Fatalf("status:\n%s\nwant at the end:%s", got, gaps)
	}
}

// Redgres sends copies without a command of the owner, and the state must say so.
func TestBackupStatusKnowsTheCopiesOfRedgres(t *testing.T) {
	at := time.Date(2026, 12, 28, 2, 55, 0, 0, time.UTC)
	good := &backupwork.SentCopy{EndedAt: &at}
	for name, test := range map[string]struct {
		command bool
		record  *backupwork.Copies
		want    string
	}{
		"nothing":         {false, nil, "off-host copy:     not configured\n"},
		"the command":     {true, nil, "off-host copy:     not completed\n"},
		"complete":        {false, &backupwork.Copies{Last: good, Good: good}, "off-host copy:     completed, 2026-12-28T02:55:00Z\n"},
		"none yet":        {false, &backupwork.Copies{}, "off-host copy:     none is complete yet\n"},
		"the last failed": {false, &backupwork.Copies{Last: &backupwork.SentCopy{EndedAt: &at, Failed: "no_room"}, Good: good}, "off-host copy:     completed, 2026-12-28T02:55:00Z; the last one did not work: there is no room left at the other place\n"},
		"both":            {true, &backupwork.Copies{Last: good, Good: good}, "off-host copy:     not completed (your command)\ncopies by Redgres: completed, 2026-12-28T02:55:00Z\n"},
	} {
		var out bytes.Buffer
		printStatus(&out, backup.Status{}, test.command, test.record)
		if got := out.String(); !strings.Contains(got, test.want) || (test.record != nil) != strings.Contains(got, installedBinary+" backup copies\n") {
			t.Errorf("%s:\n%s", name, got)
		}
	}
}
