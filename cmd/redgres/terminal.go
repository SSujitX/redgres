package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/SSujitX/redgres/internal/auth"
	"github.com/SSujitX/redgres/internal/config"
	"github.com/SSujitX/redgres/internal/hostterm"
	"github.com/SSujitX/redgres/internal/roothelper"
)

const terminalUsage = "usage: redgres terminal on | off | status"

// terminalCommand is `redgres terminal`: it turns the terminal of the console
// on and off. The console itself can do neither.
type terminalCommand struct {
	passwords hostterm.Passwords
	client    hostterm.Client
	caller    hostterm.Caller
	readPair  func() (string, string, error)
	// stop stops the service of the helper. It reports whether it ran.
	stop func(context.Context) (bool, error)
	out  io.Writer
}

func runTerminal(args []string) error {
	if len(args) == 0 {
		return errors.New(terminalUsage)
	}
	if os.Geteuid() != 0 {
		return errors.New("redgres terminal needs root: put sudo in front")
	}
	if args[0] == "serve" {
		return serveTerminal(args[1:])
	}
	if len(args) > 1 {
		return errors.New(terminalUsage)
	}
	command := terminalCommand{
		passwords: hostterm.Passwords{Dir: hostterm.DefaultDir},
		client:    hostterm.Client{Path: envDefault("REDGRES_TERMINAL_SOCKET", config.DefaultTerminalSocket)},
		caller:    hostterm.Caller{Actor: "root", Client: "this server"},
		readPair:  defaultReadPasswordPair,
		stop:      stopTerminalService,
		out:       os.Stdout,
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	switch args[0] {
	case "on":
		return command.on(ctx)
	case "off":
		return command.off(ctx)
	case "status":
		return command.status(ctx)
	default:
		return errors.New(terminalUsage)
	}
}

func (c terminalCommand) on(ctx context.Context) error {
	fmt.Fprintln(c.out, "Choose the password of the terminal. The console asks for it before every connection.")
	fmt.Fprintf(c.out, "Do not take the password you sign in with. At least %d characters, or press Enter twice to get one.\n", auth.MinPasswordRunes)
	password, again, err := c.readPair()
	if err != nil {
		return err
	}
	if password != again {
		return auth.ErrPasswordConfirm
	}
	generated := password == ""
	if generated {
		if password, err = auth.GeneratePassword(); err != nil {
			return err
		}
	}
	if err := c.passwords.Set(password, time.Now()); err != nil {
		return err
	}
	// A page that was opened with an earlier password has to ask again.
	reachable := c.client.Lock(ctx, c.caller)
	if generated {
		fmt.Fprintf(c.out, "Terminal password: %s\nKeep it in your password manager. It is not shown again.\n", password)
	}
	fmt.Fprintln(c.out, "The terminal is on. Open Terminal in the console, over HTTPS, and enter this password.")
	return c.explain(reachable)
}

func (c terminalCommand) off(ctx context.Context) error {
	if err := c.passwords.Remove(); err != nil {
		return err
	}
	ended, err := c.client.End(ctx, c.caller)
	if errors.Is(err, roothelper.ErrUnavailable) {
		// Nothing answers. That is no helper at all, or one whose socket is off or
		// whose connections are all taken, and that one can still hold a shell.
		if ended, err = c.stop(ctx); err != nil {
			return fmt.Errorf("the password is removed, but the helper could not be stopped. Do it with: systemctl stop %s: %w", terminalService, err)
		}
	}
	if err != nil {
		return err
	}
	if ended {
		fmt.Fprintln(c.out, "The open shell was ended.")
	}
	fmt.Fprintln(c.out, "The terminal is off.")
	return nil
}

const terminalService = "redgres-terminal.service"

func stopTerminalService(ctx context.Context) (bool, error) {
	var exit *exec.ExitError
	err := exec.CommandContext(ctx, "systemctl", "is-active", "--quiet", terminalService).Run()
	if errors.As(err, &exit) || errors.Is(err, exec.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, exec.CommandContext(ctx, "systemctl", "stop", terminalService).Run()
}

func (c terminalCommand) status(ctx context.Context) error {
	since, err := c.passwords.On()
	if errors.Is(err, hostterm.ErrOff) {
		fmt.Fprintln(c.out, "The terminal is off. Turn it on with: redgres terminal on")
		return nil
	}
	if err != nil {
		return err
	}
	fmt.Fprintf(c.out, "The terminal is on. Its password was set %s.\n", since.Local().Format(time.DateTime))
	status, err := c.client.Status(ctx)
	if err != nil {
		return c.explain(err)
	}
	if status.WaitSeconds > 0 {
		fmt.Fprintf(c.out, "Wrong passwords keep it closed for another %s.\n", time.Duration(status.WaitSeconds)*time.Second)
	}
	switch session := status.Session; {
	case session == nil:
		fmt.Fprintln(c.out, "No shell is open.")
	case session.Attached:
		fmt.Fprintf(c.out, "A shell is open since %s, and a page shows it.\n", session.StartedAt.Local().Format(time.DateTime))
	default:
		fmt.Fprintf(c.out, "A shell is open since %s. No page shows it.\n", session.StartedAt.Local().Format(time.DateTime))
	}
	return nil
}

// explain says what to do when the helper does not answer.
func (c terminalCommand) explain(err error) error {
	if errors.Is(err, roothelper.ErrUnavailable) {
		return errors.New("the helper does not answer. Start it with: systemctl enable --now redgres-terminal.socket")
	}
	return err
}

func serveTerminal(args []string) error {
	fs := flag.NewFlagSet("terminal serve", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	socket := fs.String("socket", "", "listen on this path instead of the socket systemd passes")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *socket != "" && !filepath.IsAbs(*socket) {
		return errors.New("--socket must be an absolute path")
	}
	listener, err := roothelper.Listener(*socket)
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	log := slog.New(slog.NewJSONHandler(os.Stderr, nil))
	return hostterm.NewServer(hostterm.Passwords{Dir: hostterm.DefaultDir}, log).Serve(ctx, listener)
}
