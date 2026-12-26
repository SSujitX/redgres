package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/SSujitX/redgres/internal/auth"
	"github.com/SSujitX/redgres/internal/database"
	"github.com/SSujitX/redgres/migrations"
)

// readOwnerCommand is `redgres terminal read-owner PATH`. The command starts it
// as the account of the service; nobody types it.
const readOwnerCommand = "read-owner"

// storeOwnerCommand is `redgres create-owner store PATH USERNAME create|replace`,
// with the hash of the password on standard input. create-owner starts it as the
// account of the service; nobody types it.
const (
	storeOwnerCommand = "store"
	storeOwnerReplace = "replace"

	ownerStored   = "stored"
	ownerReplaced = "replaced"
	ownerExists   = "exists"

	maxOwnerHash = 1 << 10
)

var errNoOwner = errors.New("there is no owner yet")

// writeOwnerHash prints the hash of the owner password, or an empty line.
func writeOwnerHash(path string, out io.Writer) error {
	hash := ""
	// Opening makes a database where there is none.
	if _, err := os.Lstat(path); err == nil {
		db, err := database.Open(path)
		if err != nil {
			return err
		}
		defer db.Close()
		owner, err := auth.GetOwner(db)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		hash = owner.PasswordHash
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	_, err := fmt.Fprintln(out, hash)
	return err
}

// installedOwnerHash reads the hash of the owner password from the state of the
// service. SQLite opens its journal files by path, in a directory the web process
// controls, so root must not open the database itself. The web process can also
// change the hash: it finds a mistyped password and decides nothing else.
func installedOwnerHash(ctx context.Context, path string) (string, error) {
	path, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	out, err := runAsService(ctx, nil, "terminal", readOwnerCommand, path)
	if err != nil {
		return "", fmt.Errorf("%s could not be read: %w", path, err)
	}
	hash := strings.TrimSpace(string(out))
	if hash == "" {
		return "", errNoOwner
	}
	return hash, nil
}

// storeOwner creates or replaces the owner. Where the service can write to the
// folder of the database, root must not open it: SQLite opens its journal files by
// path, and the content is the service's too. The service gets the hash, which it
// can read there anyway, and never the password.
func storeOwner(ctx context.Context, path, username, hash string, replace bool) (name string, replaced bool, err error) {
	path, err = filepath.Abs(path)
	if err != nil {
		return "", false, err
	}
	controlled, err := serviceControls(path)
	if err != nil {
		return "", false, err
	}
	if !controlled {
		return writeOwner(path, username, hash, replace)
	}
	mode := "create"
	if replace {
		mode = storeOwnerReplace
	}
	out, err := runAsService(ctx, strings.NewReader(hash), "create-owner", storeOwnerCommand, path, username, mode)
	if err != nil {
		return "", false, serviceStateError("the owner was not stored", path, err)
	}
	result, name, _ := strings.Cut(strings.TrimSpace(string(out)), " ")
	switch result {
	case ownerStored, ownerReplaced:
		// It is shown on the terminal of root.
		if err := auth.ValidateUsername(name); err != nil {
			return "", false, err
		}
		return name, result == ownerReplaced, nil
	case ownerExists:
		return "", false, auth.ErrOwnerExists
	}
	return "", false, fmt.Errorf("the owner was not stored in %s", path)
}

// serviceStateError says how to give the service its state back.
func serviceStateError(what, path string, err error) error {
	return fmt.Errorf("%[1]s. The user %[2]s controls the folder of %[3]s and has to be able to write to it. If the file came back from a backup, give it back and try again: chown -h %[2]s:%[2]s '%[3]s'* (%[4]w)", what, serviceAccount, path, err)
}

func storeOwnerFromInput(path, username string, replace bool, in io.Reader, out io.Writer) error {
	hash, err := io.ReadAll(io.LimitReader(in, maxOwnerHash))
	if err != nil {
		return err
	}
	if len(hash) == 0 {
		return errors.New("no password hash was given")
	}
	name, replaced, err := writeOwner(path, username, string(hash), replace)
	result := ownerStored + " " + name
	if replaced {
		result = ownerReplaced + " " + name
	}
	if errors.Is(err, auth.ErrOwnerExists) {
		result = ownerExists
	} else if err != nil {
		return err
	}
	_, err = fmt.Fprintln(out, result)
	return err
}

// writeOwner returns the user name that the owner has now, and whether there was one before.
func writeOwner(path, username, hash string, replace bool) (string, bool, error) {
	db, err := database.Open(path)
	if err != nil {
		return "", false, err
	}
	defer db.Close()
	if err := database.Migrate(db, migrations.FS); err != nil {
		return "", false, err
	}
	_, err = auth.GetOwner(db)
	replaced := err == nil
	owner, err := auth.StoreOwner(db, username, hash, replace)
	return owner.Username, replaced, err
}
