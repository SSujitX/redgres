package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"log/slog"
	"os"
	"os/signal"
	"slices"
	"syscall"

	"github.com/SSujitX/redgres/internal/accessjob"
	"github.com/SSujitX/redgres/internal/hostsystem"
)

// runAccess is the root side of access to PostgreSQL from other computers
// (ADR-019). systemd starts "apply" when the console writes a request, and
// "again" after each run; "close" is for the owner over SSH.
func runAccess(args []string) error {
	if len(args) != 1 || !slices.Contains([]string{"apply", "again", "close"}, args[0]) {
		return errors.New("usage: redgres access apply | redgres access close")
	}
	if os.Geteuid() != 0 {
		return errors.New("access " + args[0] + " must run as root")
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	job := accessjob.New(accessjob.Host{}, hostsystem.Read(""), slog.New(slog.NewTextHandler(os.Stderr, nil)))
	switch args[0] {
	case "apply":
		return job.Apply(ctx)
	case "again":
		return job.Again(ctx)
	}
	id := make([]byte, 16)
	_, _ = rand.Read(id) // never fails
	if err := job.Close(ctx, hex.EncodeToString(id)); err != nil {
		return err
	}
	os.Stdout.WriteString("Closed: only programs on this server reach PostgreSQL.\n")
	return nil
}
