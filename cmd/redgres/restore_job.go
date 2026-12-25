package main

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/SSujitX/redgres/internal/backupops"
	"github.com/SSujitX/redgres/internal/config"
)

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
	if err := config.ApplyEnvFile(config.DefaultEnvFile); err != nil {
		return err
	}
	cfg, err := config.Load(nil)
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return backupops.RunRestoreJob(ctx, cfg, slog.New(slog.NewTextHandler(os.Stderr, nil)))
}
