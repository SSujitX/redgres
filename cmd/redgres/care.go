package main

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/SSujitX/redgres/internal/backupops"
	"github.com/SSujitX/redgres/internal/carejob"
)

// runCare is the root side of looking after this server (ADR-020). systemd starts
// it when the console writes a request, once a day, and when the server starts.
func runCare(args []string) error {
	if len(args) != 1 || args[0] != "run" {
		return errors.New("usage: redgres care run")
	}
	if os.Geteuid() != 0 {
		return errors.New("care run must run as root; systemd starts it through redgres-care.path")
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return carejob.New(carejob.Host{}, backupops.NewRedisImage(), slog.New(slog.NewTextHandler(os.Stderr, nil))).Run(ctx)
}
