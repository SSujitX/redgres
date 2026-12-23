package main

import (
	"bufio"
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
	"strings"
	"syscall"
	"time"

	"github.com/SSujitX/redgres/internal/auth"
	"github.com/SSujitX/redgres/internal/config"
	"github.com/SSujitX/redgres/internal/hostterm"
	"github.com/SSujitX/redgres/internal/roothelper"
	"golang.org/x/term"
)

const (
	terminalUsage = "usage: redgres terminal on | off | status"

	installedBinary = "/opt/redgres/current/redgres"
	turnTerminalOn  = "sudo " + installedBinary + " terminal on"

	maxPasswordLine = 4 << 10
)

// terminalCommand is `redgres terminal`: it turns the terminal of the console
// on and off. The console itself can do neither.
type terminalCommand struct {
	passwords hostterm.Passwords
	client    hostterm.Client
	caller    hostterm.Caller
	// database is the state of the installed service, and ownerHash reads the hash
	// of the owner password in it.
	database  string
	ownerHash func(context.Context) (string, error)
	password  func() (string, error)
	// stop stops the service of the helper. It reports whether it ran.
	stop func(context.Context) (bool, error)
	out  io.Writer
}

func newTerminalCommand() (terminalCommand, error) {
	database, err := config.InstalledSQLitePath(config.DefaultEnvFile)
	return terminalCommand{
		passwords: hostterm.Passwords{Dir: hostterm.DefaultDir},
		client:    hostterm.Client{Path: envDefault("REDGRES_TERMINAL_SOCKET", config.DefaultTerminalSocket)},
		caller:    hostterm.Caller{Actor: "root", Client: "this server"},
		database:  database,
		ownerHash: func(ctx context.Context) (string, error) { return installedOwnerHash(ctx, database) },
		password:  askPassword,
		stop:      stopTerminalService,
		out:       os.Stdout,
	}, err
}

func runTerminal(args []string) error {
	if len(args) == 0 {
		return errors.New(terminalUsage)
	}
	if args[0] == readOwnerCommand && len(args) == 2 {
		return writeOwnerHash(args[1], os.Stdout)
	}
	if os.Geteuid() != 0 {
		return errors.New("redgres terminal needs root: put sudo in front")
	}
	if args[0] == "serve" {
		return serveTerminal(args[1:])
	}
	fromStdin := len(args) == 2 && args[0] == "on" && args[1] == "--password-stdin"
	if len(args) > 1 && !fromStdin {
		return errors.New(terminalUsage)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	command, err := newTerminalCommand()
	switch args[0] {
	case "on":
		if err != nil {
			return err
		}
		if fromStdin {
			command.password = func() (string, error) { return readPasswordLine(os.Stdin) }
		}
		return command.on(ctx)
	case "off":
		return command.off(ctx)
	case "status":
		return command.status(ctx)
	default:
		return errors.New(terminalUsage)
	}
}

// askPassword takes the password from the person at the keyboard.
func askPassword() (string, error) {
	fd := int(os.Stdin.Fd())
	if !term.IsTerminal(fd) {
		return "", errors.New("the password must be typed in a terminal, or come on standard input with --password-stdin")
	}
	fmt.Fprint(os.Stderr, "Redgres password: ")
	password, err := term.ReadPassword(fd)
	fmt.Fprintln(os.Stderr)
	return string(password), err
}

// readPasswordLine is for the installer, which has just made the password.
func readPasswordLine(in io.Reader) (string, error) {
	line, err := bufio.NewReader(io.LimitReader(in, maxPasswordLine)).ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return "", err
	}
	if line = strings.TrimRight(line, "\r\n"); line == "" {
		return "", errors.New("no password came on standard input")
	}
	return line, nil
}

func (c terminalCommand) on(ctx context.Context) error {
	hash, err := c.ownerHash(ctx)
	if errors.Is(err, errNoOwner) {
		return fmt.Errorf("Redgres has no owner yet, so there is no password. Create the owner first: sudo %s create-owner --username admin --sqlite-path %s", installedBinary, c.database)
	}
	if err != nil {
		return err
	}
	fmt.Fprintln(c.out, "The terminal is a root shell in the console, behind the password you sign in there with.")
	password, err := c.password()
	if err != nil {
		return err
	}
	if err := auth.Verify(hash, password); errors.Is(err, auth.ErrMismatchedHash) {
		return errors.New("that is not the password of the console. Nothing was changed")
	} else if err != nil {
		return err
	}
	if err := c.passwords.Set(password, time.Now()); err != nil {
		return err
	}
	// A page that was opened with an earlier password has to ask again.
	reachable := c.client.Lock(ctx, c.caller)
	fmt.Fprintln(c.out, "The terminal is on. Open Terminal in the console, over HTTPS, and enter your Redgres password.")
	return c.explain(reachable)
}

// follow gives the terminal the password that create-owner has just stored in
// database. It never turns the terminal on.
func (c terminalCommand) follow(ctx context.Context, root bool, database, password string) error {
	// Another database, such as a restored copy, has nothing to do with the terminal of this server.
	if !sameFile(database, c.database) {
		return nil
	}
	if !root {
		if status, err := c.client.Status(ctx); err == nil && status.State == hostterm.StateReady {
			fmt.Fprintf(c.out, "The terminal still asks for the password of before. Give it the new one with: %s\n", turnTerminalOn)
		}
		return nil
	}
	_, err := c.passwords.On()
	if errors.Is(err, hostterm.ErrOff) {
		return nil
	}
	if err == nil {
		err = c.passwords.Set(password, time.Now())
	}
	if err != nil {
		return fmt.Errorf("the owner has the new password, but the terminal still asks for the one of before. Run: %s: %w", turnTerminalOn, err)
	}
	// Without an answer the helper finds the new file within seconds and locks the page itself.
	_ = c.client.Lock(ctx, c.caller)
	fmt.Fprintln(c.out, "The terminal asks for the new password too.")
	return nil
}

func sameFile(a, b string) bool {
	first, err := os.Stat(a)
	if err != nil {
		return false
	}
	second, err := os.Stat(b)
	return err == nil && os.SameFile(first, second)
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
			return fmt.Errorf("the terminal opens no more, but the helper could not be stopped. Do it with: systemctl stop %s: %w", terminalService, err)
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
		fmt.Fprintln(c.out, "The terminal is off. Turn it on with: "+turnTerminalOn)
		return nil
	}
	if err != nil {
		return err
	}
	fmt.Fprintf(c.out, "The terminal is on. It asks for the Redgres password it was given %s.\n", since.Local().Format(time.DateTime))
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
