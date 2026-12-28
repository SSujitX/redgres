package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/SSujitX/redgres/internal/backup"
	"github.com/SSujitX/redgres/internal/backupops"
	"github.com/SSujitX/redgres/internal/backupwork"
	"github.com/SSujitX/redgres/internal/buildinfo"
	"github.com/SSujitX/redgres/internal/config"
	"github.com/SSujitX/redgres/internal/copies"
	"github.com/SSujitX/redgres/internal/database"
)

// runBackup dispatches the backup command. `run` makes a complete set, `due` starts one
// when the owner wants it now, and `status` prints the schedule and the last result; the
// flag form below captures only the SQLite state and is what `run` starts as the
// application user.
func runBackup(args []string) error {
	if len(args) == 0 {
		return errors.New("usage: redgres backup run | redgres backup due | redgres backup status | redgres backup export FILE | redgres backup copies | redgres backup fetch [NAME]")
	}
	if args[0] == "sandbox" {
		return backupops.RunSandbox(args[1:])
	}
	if args[0] == "state" && len(args) == 1 {
		return backupops.RunState(os.Stdin, os.Stdout)
	}
	if args[0] == "restore-job" {
		return runRestoreJob(args[1:])
	}
	if args[0] == "export" || args[0] == "copies" || args[0] == "fetch" {
		return runCopies(args)
	}
	if args[0] != "run" && args[0] != "due" && args[0] != "status" {
		return captureSQLite(args)
	}
	if len(args) > 1 {
		return fmt.Errorf("backup %s takes no arguments", args[0])
	}
	if args[0] == "status" {
		cfg, err := installedConfig()
		if err != nil {
			return err
		}
		return printBackupStatus(cfg)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if args[0] == "due" {
		return backupops.Due(ctx, os.Stdout)
	}
	// Only the full-stack install is supported, so its path rules always apply.
	if err := os.Setenv("REDGRES_ENVIRONMENT", config.EnvironmentProduction); err != nil {
		return err
	}
	if err := backupops.Run(ctx, installedConfig, buildinfo.Version, os.Stdout); err != nil {
		return fmt.Errorf("backup failed: %w", err)
	}
	return nil
}

// installedConfig reads the settings of this installation.
func installedConfig() (config.Config, error) {
	if err := config.ApplyEnvFile(config.DefaultEnvFile); err != nil {
		return config.Config{}, err
	}
	return config.Load(nil)
}

func printBackupStatus(cfg config.Config) error {
	if cfg.BackupCatalogDir == "" {
		fmt.Println("backups: not configured (REDGRES_BACKUP_CATALOG is empty)")
		return nil
	}
	now := time.Now()
	status, err := backup.LoadStatus(cfg.BackupCatalogDir, now)
	if err != nil {
		return err
	}
	automatic, err := backupops.DescribeSchedule(now)
	if err != nil {
		automatic = "not known: " + err.Error()
	}
	fmt.Printf("automatic:         %s\n", automatic)
	record, err := copies.ReadRecord(backupwork.CopiesFile)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		fmt.Printf("copies by Redgres: not known: %v\n", err)
	}
	printStatus(os.Stdout, status, cfg.BackupOffHostCommand != "", record)
	return nil
}

var databaseReasonText = map[string]string{
	backup.ReasonNoConnections:   "it accepts no connections",
	backup.ReasonInterruptedDrop: "a DROP DATABASE was interrupted",
	backup.ReasonDumpFailed:      "its dump failed",
	backup.ReasonRestoreFailed:   "its dump did not pass the restore test",
}

var withoutText = map[string]string{
	backup.PartRedis:   "WITHOUT REDIS, its keys and its users",
	backup.PartRecords: "WITHOUT THE RECORDS OF REDGRES, its accounts and its audit log",
}

var untestedReason = map[string]string{
	backup.UntestedNoRoom:      "not tested: not enough room for the test",
	backup.UntestedNoMemory:    "not tested: not enough memory for the test",
	backup.UntestedOnceADay:    "not tested: one backup of each day is",
	backup.UntestedTurnedOff:   "not tested: the restore test was turned off",
	backup.ReasonRestoreFailed: "did not pass the restore test",
}

// describeCopies says how the copies stand that Redgres sends away itself.
func describeCopies(record *backupwork.Copies) string {
	text := "none is complete yet"
	if good := record.Good; good != nil && good.EndedAt != nil {
		text = "completed, " + good.EndedAt.Format(time.RFC3339)
	}
	if code := record.Failing(); code != "" {
		text += "; the last one did not work: " + troubleText(code, "")
	}
	return text + "\n                   more about it: sudo " + installedBinary + " backup copies"
}

// printStatus gets the record of the copies, or nil when Redgres sends none.
func printStatus(out io.Writer, status backup.Status, offHostConfigured bool, record *backupwork.Copies) {
	last, set, test, offHost := "never", "none", "none", "not configured"
	if run := status.LastRun; run != nil {
		last = run.Outcome + ", started " + run.StartedAt.Format(time.RFC3339)
		if run.FailureCode != nil {
			last += ", " + *run.FailureCode
		}
	}
	if b := status.LastBackup; b != nil {
		set = fmt.Sprintf("%s, %d databases, %d bytes", b.CompletedAt.Format(time.RFC3339), b.DatabaseCount, b.SizeBytes)
	}
	if r := status.LastRestoreTest; r != nil {
		test = r.Outcome + ", " + r.CompletedAt.Format(time.RFC3339)
		if slices.Contains(r.Parts, backup.PartRedis) {
			test += ", but Redis did not restore"
		}
	}
	if status.OffHost.Completed {
		offHost = "completed, " + status.OffHost.CopiedAt.Format(time.RFC3339)
	} else if offHostConfigured {
		offHost = "not completed"
	}
	if record != nil {
		if own := offHost; own != "not configured" {
			offHost = own + " (your command)\ncopies by Redgres: " + describeCopies(record)
		} else {
			offHost = describeCopies(record)
		}
	}
	fmt.Fprintf(out, "last run:          %s\nlast backup:       %s\nlast restore test: %s\noff-host copy:     %s\n", last, set, test, offHost)
	if b := status.LastBackup; b != nil {
		for _, gap := range b.Without {
			if text := withoutText[gap.Part]; text != "" {
				fmt.Fprintf(out, "\nThe last backup is %s: %s.\n", text, gap.Why())
			}
		}
		for i, gap := range b.Untested {
			if i == 0 {
				fmt.Fprintln(out, "\nThe restore test of the last backup:")
			}
			name := map[string]string{backup.PartDatabases: "the databases", backup.PartRedis: "Redis"}[gap.Part]
			if gap.Part == backup.PartDatabase {
				name = strconv.Quote(gap.Name)
			}
			if text := untestedReason[gap.Reason]; name != "" && text != "" {
				fmt.Fprintf(out, "  %s: %s\n", name, text)
			}
		}
	}
	if b := status.LastBackup; b != nil && len(b.FailedDatabases) > 0 {
		fmt.Fprintln(out, "\nWITHOUT A GOOD BACKUP in the last backup:")
		for _, database := range b.FailedDatabases {
			good := "no good backup is kept on this server"
			if at := database.LastGoodAt; at != nil {
				good = "last good backup " + at.Format(time.RFC3339)
			}
			// Quoted, so that a name cannot send control codes to the terminal.
			fmt.Fprintf(out, "  %q: %s; %s\n", database.Name, databaseReasonText[database.Reason], good)
		}
	}
}

// captureSQLite captures the SQLite control-state snapshot, verifies it with an
// isolated restore check, and prunes old snapshots by retention (OPS-004 /
// NFR-010).
func captureSQLite(args []string) error {
	fs := flag.NewFlagSet("backup", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	sqlitePath := fs.String("sqlite-path", envDefault("REDGRES_SQLITE_PATH", "./redgres.db"), "SQLite database path")
	stagingRoot := fs.String("staging-root", "", "absolute staging root for SQLite snapshots (required)")
	keep := fs.Int("keep", 7, "number of most recent snapshots to retain")
	if err := fs.Parse(args); err != nil {
		return err
	}

	if *stagingRoot == "" {
		return errors.New("backup: -staging-root is required")
	}
	if !filepath.IsAbs(*stagingRoot) {
		return errors.New("backup: -staging-root must be an absolute path")
	}
	if *keep < 1 {
		return errors.New("backup: -keep must be at least 1")
	}
	if info, err := os.Lstat(*stagingRoot); err != nil {
		return fmt.Errorf("backup: staging root: %w", err)
	} else if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return errors.New("backup: staging root must be a real directory")
	}
	if !filepath.IsAbs(*sqlitePath) {
		return errors.New("backup: -sqlite-path must be an absolute path")
	}
	if info, err := os.Lstat(*sqlitePath); err != nil {
		return errors.New("backup: sqlite database does not exist")
	} else if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		return errors.New("backup: sqlite database must be a regular file")
	}
	// `backup run` starts this as the service. By hand, root must not open the database either.
	if controlled, err := serviceControls(*sqlitePath); err != nil {
		return fmt.Errorf("backup: %w", err)
	} else if controlled {
		return fmt.Errorf("backup: the user %s controls the folder of this database, so run this as that user, or use: redgres backup run", serviceAccount)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	db, err := database.Open(*sqlitePath)
	if err != nil {
		return fmt.Errorf("backup: open sqlite database: %w", err)
	}
	defer db.Close()

	result, err := backupops.Capture(ctx, db, *stagingRoot)
	if err != nil {
		return fmt.Errorf("backup: %w", err)
	}

	protectName := filepath.Base(filepath.Dir(result.Snapshot.Path))
	removed, err := backupops.ApplyRetention(ctx, *stagingRoot, *keep, protectName)
	if err != nil {
		return fmt.Errorf("backup: apply retention: %w", err)
	}

	printBackupSummary(result, removed)
	return nil
}

func printBackupSummary(result backupops.Result, removed []string) {
	out := os.Stdout
	fmt.Fprintln(out, "backup ok")
	fmt.Fprintf(out, "snapshot sha256: %s\n", result.Snapshot.SHA256)
	fmt.Fprintf(out, "snapshot size_bytes: %d\n", result.Snapshot.SizeBytes)
	fmt.Fprintf(out, "schema_version: %d\n", result.Check.SchemaVersion)
	fmt.Fprintf(out, "owners: %d\n", result.Check.OwnerCount)
	fmt.Fprintf(out, "sessions: %d\n", result.Check.SessionCount)
	fmt.Fprintf(out, "login_attempts: %d\n", result.Check.LoginAttemptCount)
	fmt.Fprintf(out, "audit_events: %d\n", result.Check.AuditEventCount)
	fmt.Fprintf(out, "operations: %d\n", result.Check.OperationCount)
	fmt.Fprintf(out, "operation_locks: %d\n", result.Check.OperationLockCount)
	if len(removed) > 0 {
		fmt.Fprintf(out, "retention removed: %s\n", strings.Join(removed, " "))
	}
}
