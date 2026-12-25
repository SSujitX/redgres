package main

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/SSujitX/redgres/internal/backupops"
	"github.com/SSujitX/redgres/internal/config"
)

// anew reads the settings each time as a process that was just started does, and leaves
// nothing of them in the environment. There it would win over what somebody corrects in
// the file later.
func anew(read func() (config.Config, error)) func() (config.Config, error) {
	own := os.Environ()
	return func() (config.Config, error) {
		defer func() {
			os.Clearenv()
			for _, entry := range own {
				name, value, _ := strings.Cut(entry, "=")
				_ = os.Setenv(name, value)
			}
		}()
		return read()
	}
}

// runRestoreJob is the root side of a restore (ADR-025). systemd starts it when the
// console writes a request, and when the server starts: a restore that was cut off is
// brought to an end then.
func runRestoreJob(args []string) error {
	if len(args) != 0 {
		return errors.New("backup restore-job takes no arguments")
	}
	if os.Geteuid() != 0 {
		return errors.New("backup restore-job must run as root; systemd starts it through redgres-restore.path")
	}
	// Only a server with PostgreSQL and Redis has backups, so its path rules always apply.
	if err := os.Setenv("REDGRES_ENVIRONMENT", config.EnvironmentProduction); err != nil {
		return err
	}
	settings := anew(installedConfig)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return backupops.RunRestoreJob(ctx, settings, slog.New(slog.NewTextHandler(os.Stderr, nil)))
}
