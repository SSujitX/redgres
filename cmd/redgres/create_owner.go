package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"github.com/SSujitX/redgres/internal/auth"
	"github.com/SSujitX/redgres/internal/config"
	"golang.org/x/term"
)

var readPasswordPair = defaultReadPasswordPair

var generateOwnerPassword = auth.GeneratePassword

var openOwnerTTY = func() (*os.File, error) {
	return os.OpenFile("/dev/tty", os.O_WRONLY, 0)
}

func createOwner(args []string) error {
	if len(args) == 4 && args[0] == storeOwnerCommand {
		return storeOwnerFromInput(args[1], args[2], args[3] == storeOwnerReplace, os.Stdin, os.Stdout)
	}
	// On a server root may stand in the folder of any application, and its .env is not ours.
	if !serviceInstalled() {
		if err := config.LoadDevelopmentDotEnv(args); err != nil {
			return err
		}
	}

	fs := flag.NewFlagSet("create-owner", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	username := fs.String("username", "", "owner username (default: the present one, or "+auth.DefaultOwnerName+" for the first owner)")
	sqlitePath := fs.String("sqlite-path", "", "SQLite database path (default: that of the installed service)")
	replace := fs.Bool("replace", false, "replace the existing owner")
	generate := fs.Bool("generate", false, "generate a strong password and print it once to the controlling terminal")
	passwordFifo := fs.String("password-fifo", "", "absolute named pipe to receive the generated password once")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return errors.New("create-owner takes options only: redgres create-owner -h")
	}
	if *sqlitePath == "" {
		var err error
		if *sqlitePath, err = ownerState(); err != nil {
			return err
		}
	}
	if *username != "" {
		if err := auth.ValidateUsername(*username); err != nil {
			return err
		}
	}
	if *passwordFifo != "" && !*generate {
		return errors.New("--password-fifo requires --generate")
	}

	var password string
	var generatedTTY *os.File
	if *generate {
		if *passwordFifo == "" {
			tty, err := openOwnerTTY()
			if err != nil {
				return errors.New("create-owner --generate requires a controlling terminal")
			}
			generatedTTY = tty
			defer tty.Close()
		}
		var err error
		password, err = generateOwnerPassword()
		if err != nil {
			return err
		}
	} else {
		pw1, pw2, err := readPasswordPair()
		if err != nil {
			return err
		}
		if pw1 != pw2 {
			return auth.ErrPasswordConfirm
		}
		password = pw1
	}

	hash, err := auth.HashOwnerPassword(*username, password)
	if err != nil {
		return err
	}
	stored, replaced, err := storeOwner(context.Background(), *sqlitePath, *username, hash, *replace)
	if errors.Is(err, auth.ErrOwnerExists) {
		return fmt.Errorf("%w and was not changed. To give it a new password, add --replace", err)
	} else if err != nil {
		return err
	}
	if *passwordFifo != "" {
		if err := writeToPipe("password-fifo", *passwordFifo, password); err != nil {
			return fmt.Errorf("owner created but the generated password could not be displayed; rerun create-owner --generate --replace: %w", err)
		}
	} else if generatedTTY != nil {
		if _, err := fmt.Fprintf(generatedTTY, "Generated owner password: %s\n", password); err != nil {
			return fmt.Errorf("owner created but the generated password could not be displayed; rerun create-owner --generate --replace: %w", err)
		}
	}
	fmt.Fprintf(os.Stderr, "The user name is %q.\n", stored)
	if replaced {
		fmt.Fprintln(os.Stderr, "Every session has ended, and every API key is deleted.")
		twoStepStays(*sqlitePath, os.Stderr)
	} else if *replace {
		fmt.Fprintf(os.Stderr, "There was no account in %s before. This is a new one.\n", *sqlitePath)
	}
	return errors.Join(terminalFollows(*sqlitePath, password), copiesFollow(*sqlitePath, password))
}

// ownerState is the control state for a command without --sqlite-path. On a server it is
// that of the installed service, and never a new one in the folder where root happens to
// be: the password would stay lost, and the folder would be closed to everybody else.
func ownerState() (string, error) {
	if path := os.Getenv("REDGRES_SQLITE_PATH"); path != "" {
		return path, nil
	}
	if !serviceInstalled() {
		return config.DefaultSQLitePath, nil
	}
	path, err := config.InstalledSQLitePath(installedSettings)
	if err != nil {
		return "", fmt.Errorf("the place of the account is not known. Put sudo in front, or give --sqlite-path: %w", err)
	}
	return path, nil
}

// installedState is where the service keeps its state unless the settings say otherwise.
// Tests replace it.
var installedState = config.ProductionStateDirectory + "/redgres.db"

// serviceInstalled also says yes when only the settings are lost, and to somebody who may
// not look into the folder.
func serviceInstalled() bool {
	for _, path := range []string{installedSettings, installedState} {
		if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
			return true
		}
	}
	return false
}

// terminalFollows keeps the password of the terminal the same as the owner
// password. Tests replace it.
var terminalFollows = func(database, password string) error {
	root := os.Geteuid() == 0
	command, err := newTerminalCommand()
	if err != nil {
		// Only root and the service can read the environment file, and nobody else
		// can write the state of the service.
		if root {
			return fmt.Errorf("the owner has the new password. If the terminal is on, give it the same one: %s: %w", turnTerminalOn, err)
		}
		return nil
	}
	command.out = os.Stderr
	return command.follow(context.Background(), root, database, password)
}

// copiesFollow does the same for the copies away from this server. Tests replace it.
var copiesFollow = func(database, password string) error {
	return newCopiesCommand().follow(os.Geteuid() == 0, database, password)
}

// checkPipe refuses everything that is not a named pipe. name is the option that
// gave the path.
func checkPipe(name, path string) (os.FileInfo, error) {
	if path == "" {
		return nil, fmt.Errorf("%s path is empty", name)
	}
	if !filepath.IsAbs(path) {
		return nil, fmt.Errorf("%s must be an absolute path", name)
	}
	st, err := os.Lstat(filepath.Clean(path))
	if err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	if st.Mode()&os.ModeSymlink != 0 {
		return nil, fmt.Errorf("%s must not be a symlink", name)
	}
	if st.Mode()&os.ModeNamedPipe == 0 {
		return nil, fmt.Errorf("%s must be a named pipe", name)
	}
	return st, nil
}

// writeToPipe writes one line with a secret into a named pipe.
func writeToPipe(name, path, line string) error {
	st, err := checkPipe(name, path)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(filepath.Clean(path), os.O_WRONLY, 0)
	if err != nil {
		return err
	}
	defer f.Close()
	// Somebody could have put another file in its place in between.
	if opened, err := f.Stat(); err != nil || !os.SameFile(st, opened) {
		return fmt.Errorf("%s changed while it was opened", name)
	}
	_, err = fmt.Fprintln(f, line)
	return err
}

func defaultReadPasswordPair() (string, string, error) {
	fd := int(os.Stdin.Fd())
	if !term.IsTerminal(fd) {
		return "", "", errors.New("password must be entered interactively from a terminal")
	}
	fmt.Fprint(os.Stderr, "Password: ")
	b1, err := term.ReadPassword(fd)
	fmt.Fprintln(os.Stderr)
	if err != nil {
		return "", "", err
	}
	fmt.Fprint(os.Stderr, "Confirm password: ")
	b2, err := term.ReadPassword(fd)
	fmt.Fprintln(os.Stderr)
	if err != nil {
		return "", "", err
	}
	return string(b1), string(b2), nil
}

func envDefault(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
