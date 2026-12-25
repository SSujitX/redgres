package main

import (
	"context"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/SSujitX/redgres/internal/auth"
	"github.com/SSujitX/redgres/internal/bootstrap"
	"github.com/SSujitX/redgres/internal/config"
	"github.com/SSujitX/redgres/internal/database"
	"github.com/SSujitX/redgres/migrations"
)

// storeSetupLinkCommand is `redgres setup-link store PATH`, with the hash of the
// link on standard input. setup-link starts it as the account of the service;
// nobody types it.
const storeSetupLinkCommand = "store"

// installedSettings is the settings file of the service. Tests replace it.
var installedSettings = config.DefaultEnvFile

var plainHost = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9.-]{0,251}[A-Za-z0-9])?$`)

// setupLink is `redgres setup-link`: it makes the link that opens the page where
// the owner creates the account (ADR-022). Only its hash is stored.
func setupLink(args []string) error {
	if len(args) == 2 && args[0] == storeSetupLinkCommand {
		return storeSetupLinkFromInput(args[1], os.Stdin, os.Stdout)
	}
	fs := flag.NewFlagSet("setup-link", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	sqlitePath := fs.String("sqlite-path", "", "SQLite database path (default: that of the installed service)")
	baseURL := fs.String("base-url", "", "address of the console, such as http://203.0.113.10:8989 (default: that of the installed service)")
	linkFifo := fs.String("link-fifo", "", "absolute named pipe to receive the link once, instead of the terminal")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return errors.New("setup-link takes options only: redgres setup-link -h")
	}

	path, way, err := setupPlace(*sqlitePath, *baseURL)
	if err != nil {
		return err
	}
	// Where the link goes is known before anything is stored.
	var out io.Writer
	if *linkFifo != "" {
		if _, err := checkPipe("link-fifo", *linkFifo); err != nil {
			return err
		}
	} else {
		tty, err := openOwnerTTY()
		if err != nil {
			return errors.New("setup-link shows the link on a terminal, and there is none here. Nothing was stored")
		}
		defer tty.Close()
		out = tty
	}

	link, err := newSetupLink(context.Background(), path, way)
	if errors.Is(err, auth.ErrOwnerExists) {
		return fmt.Errorf("there is an account already, so it needs no link. If its password is lost, this command makes a new one: %s", newPasswordCommand(path))
	} else if err != nil {
		return err
	}
	if out == nil {
		err = writeToPipe("link-fifo", *linkFifo, link)
		if err == nil && way.forwardOnly {
			fmt.Fprintf(os.Stderr, "The link opens through SSH only. On your own computer: %s\n", way.forward)
		}
	} else {
		_, err = io.WriteString(out, setupText(way, link))
	}
	if err != nil {
		return fmt.Errorf("the link could not be shown. Run setup-link again; the new link replaces this one: %w", err)
	}
	return nil
}

// newPasswordCommand gives the account that is here another password. setup-link is only
// for a server without one.
func newPasswordCommand(sqlitePath string) string {
	return "sudo " + installedBinary + " create-owner --generate --replace --sqlite-path " + sqlitePath
}

// newSetupLink stores a new link and returns it. The one before opens nothing any more.
func newSetupLink(ctx context.Context, path string, way setupWay) (string, error) {
	token, hash, err := auth.NewSetupToken()
	if err != nil {
		return "", err
	}
	return way.origin + "/setup#" + token, storeSetupLink(ctx, path, hash)
}

func setupText(way setupWay, link string) string {
	text := "\nOpen this link in your browser and create your account. It works once, for the next 30 minutes:\n\n  " + link + "\n\n"
	switch {
	case way.forwardOnly:
		return "\nThe console can be reached through SSH only. Run this on your own computer and leave it open:\n\n  " + way.forward + "\n" + text
	case way.forward != "":
		return text + "If it does not open, your address is not the one that was allowed. Then run this on your own computer,\nand open the same link with " + way.local + " in front:\n\n  " + way.forward + "\n\n"
	}
	return text
}

// setupWay is how a browser reaches the console.
type setupWay struct {
	origin string
	// forward is the command that makes the console reachable at the address local,
	// where SSH can help. With forwardOnly there is no other way, and origin is local.
	forward, local string
	forwardOnly    bool
}

// setupPlace finds the state and the address of the console. What is not given
// comes from the settings of the installed service. The web process can write
// that file, so its entries are text to be checked and not trusted.
func setupPlace(sqlitePath, baseURL string) (path string, way setupWay, err error) {
	if baseURL != "" {
		if way.origin, err = plainOrigin(baseURL); err != nil {
			return "", way, fmt.Errorf("--base-url %w", err)
		}
	}
	if sqlitePath != "" && baseURL != "" {
		return sqlitePath, way, nil
	}
	settings, err := config.InstalledValues(installedSettings, "REDGRES_BASE_URL", "REDGRES_ADDRESS", "REDGRES_BOOTSTRAP_ADDRESS", "REDGRES_BOOTSTRAP_ALLOW_FROM")
	if err != nil {
		return "", way, fmt.Errorf("the settings of Redgres could not be read. Put sudo in front, or give --sqlite-path and --base-url: %w", err)
	}
	if path = sqlitePath; path == "" {
		if path, err = config.InstalledSQLitePath(installedSettings); err != nil {
			return "", way, fmt.Errorf("give --sqlite-path: %w", err)
		}
	}
	if baseURL == "" {
		way = installedWay(settings, bootstrap.MarkerPresent(path))
	}
	return path, way, nil
}

// installedWay is the address of the installed console while it can be opened, and
// otherwise the one behind an SSH port forward. The first-run port closes for good when
// the console is used over its domain, or after its limit (ADR-024), and it serves
// nobody but this server when no address was allowed.
func installedWay(settings map[string]string, firstRunClosed bool) setupWay {
	port, server := "8790", "SERVER"
	if _, listen, err := net.SplitHostPort(settings["REDGRES_ADDRESS"]); err == nil {
		if number, err := strconv.ParseUint(listen, 10, 16); err == nil && number > 0 {
			port = strconv.FormatUint(number, 10)
		}
	}
	local := "http://127.0.0.1:" + port
	way := setupWay{origin: local, local: local, forwardOnly: true}
	if origin, err := plainOrigin(settings["REDGRES_BASE_URL"]); err == nil {
		public, _ := url.Parse(origin)
		if public.Scheme == "https" {
			return setupWay{origin: origin}
		}
		if !loopbackName(public.Hostname()) {
			server = public.Hostname()
			if allowed := settings["REDGRES_BOOTSTRAP_ALLOW_FROM"]; settings["REDGRES_BOOTSTRAP_ADDRESS"] != "" && !firstRunClosed && !loopbackName(allowed) {
				way.origin, way.forwardOnly = origin, false
			}
		}
	}
	way.forward = fmt.Sprintf("ssh -L %[1]s:127.0.0.1:%[1]s root@%[2]s", port, server)
	return way
}

func loopbackName(host string) bool {
	ip := net.ParseIP(host)
	return strings.EqualFold(host, "localhost") || ip != nil && ip.IsLoopback()
}

// plainOrigin takes an address apart and puts together only what belongs to an
// origin, so that nothing else can reach the terminal of root.
func plainOrigin(raw string) (string, error) {
	invalid := errors.New("must be an address such as http://203.0.113.10:8989")
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Scheme != "http" && parsed.Scheme != "https" || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" ||
		parsed.Path != "" && parsed.Path != "/" {
		return "", invalid
	}
	host, port := parsed.Hostname(), parsed.Port()
	if ip := net.ParseIP(host); ip != nil {
		if host = ip.String(); strings.Contains(host, ":") {
			host = "[" + host + "]"
		}
	} else if !plainHost.MatchString(host) {
		return "", invalid
	}
	if port != "" {
		number, err := strconv.ParseUint(port, 10, 16)
		if err != nil || number == 0 {
			return "", invalid
		}
		host += ":" + strconv.FormatUint(number, 10)
	}
	return parsed.Scheme + "://" + strings.ToLower(host), nil
}

// storeSetupLink keeps the hash of a link. Like storeOwner it hands it to the
// service where the service controls the folder of the state.
func storeSetupLink(ctx context.Context, path string, hash []byte) error {
	path, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	controlled, err := serviceControls(path)
	if err != nil {
		return err
	}
	if !controlled {
		return writeSetupLink(path, hash)
	}
	out, err := runAsService(ctx, strings.NewReader(hex.EncodeToString(hash)), "setup-link", storeSetupLinkCommand, path)
	if err != nil {
		return serviceStateError("the link was not stored", path, err)
	}
	switch strings.TrimSpace(string(out)) {
	case ownerStored:
		return nil
	case ownerExists:
		return auth.ErrOwnerExists
	}
	return fmt.Errorf("the link was not stored in %s", path)
}

func storeSetupLinkFromInput(path string, in io.Reader, out io.Writer) error {
	text, err := io.ReadAll(io.LimitReader(in, maxOwnerHash))
	if err != nil {
		return err
	}
	hash, err := hex.DecodeString(string(text))
	if err != nil {
		return errors.New("no hash of a link was given")
	}
	result := ownerStored
	if err := writeSetupLink(path, hash); errors.Is(err, auth.ErrOwnerExists) {
		result = ownerExists
	} else if err != nil {
		return err
	}
	_, err = fmt.Fprintln(out, result)
	return err
}

func writeSetupLink(path string, hash []byte) error {
	db, err := database.Open(path)
	if err != nil {
		return err
	}
	defer db.Close()
	if err := database.Migrate(db, migrations.FS); err != nil {
		return err
	}
	if err := auth.EnsureSetupLink(db); err != nil {
		return err
	}
	return auth.StoreSetupLink(db, hash, time.Now())
}
