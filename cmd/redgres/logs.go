package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"os/user"
	"strconv"
	"syscall"

	"github.com/SSujitX/redgres/internal/hostlogs"
	"github.com/SSujitX/redgres/internal/logtidy"
	"github.com/SSujitX/redgres/internal/retention"
	"github.com/SSujitX/redgres/internal/roothelper"
)

// stateDir is where the console leaves the limit for the logs.
const stateDir = "/var/lib/redgres"

func runLogs(args []string) error {
	switch {
	case len(args) > 0 && args[0] == "serve":
		return serveLogs(args[1:])
	case len(args) == 1 && args[0] == "tidy":
		return tidyLogs()
	}
	return errors.New("usage: redgres logs serve [--socket PATH] | redgres logs tidy")
}

// tidyLogs brings the logs of this server under the limit of the owner.
func tidyLogs() error {
	if os.Geteuid() != 0 {
		return errors.New("logs tidy must run as root; systemd starts it through redgres-logs-tidy.timer")
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return logtidy.Run(ctx, "", int64(retention.ReadLogLimit(stateDir))<<20, os.Stdout)
}

// serveLogs is the root helper that reads the logs of this server for the console
// (ADR-016). systemd starts one per connection and passes it as standard input.
func serveLogs(args []string) error {
	fs := flag.NewFlagSet("logs serve", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	socket := fs.String("socket", "", "listen on this path instead of taking the connection from systemd")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return errors.New("usage: redgres logs serve [--socket PATH]")
	}
	if os.Geteuid() != 0 {
		return errors.New("logs serve must run as root; systemd starts it through redgres-logs.socket")
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	helper := hostlogs.NewHelper()
	if *socket == "" {
		conn, err := roothelper.Accepted()
		if err != nil {
			return err
		}
		// The journal keeps only warnings and worse from this unit, and reads how
		// bad a line is from its start.
		if err := helper.HandleCaller(ctx, conn); err != nil {
			fmt.Fprintf(os.Stderr, "<4>logs request: %v\n", err)
		}
		return nil
	}
	listener, err := roothelper.Listener(*socket)
	if err != nil {
		return err
	}
	defer listener.Close()
	if err := shareSocket(*socket); err != nil {
		return err
	}
	return helper.Serve(ctx, listener, slog.New(slog.NewTextHandler(os.Stderr, nil)))
}

// shareSocket lets the group of redgres.service connect, as the socket unit
// does. Without that group only root can.
func shareSocket(path string) error {
	group, err := user.LookupGroup("redgres")
	if err != nil {
		return nil
	}
	gid, err := strconv.Atoi(group.Gid)
	if err != nil {
		return err
	}
	return errors.Join(os.Chown(path, 0, gid), os.Chmod(path, 0o660))
}
