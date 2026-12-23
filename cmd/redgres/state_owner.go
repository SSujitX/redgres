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
)

// readOwnerCommand is `redgres terminal read-owner PATH`. The command starts it
// as the account of the service; nobody types it.
const readOwnerCommand = "read-owner"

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
	out, err := runAsService(ctx, "terminal", readOwnerCommand, path)
	if err != nil {
		return "", fmt.Errorf("%s could not be read: %w", path, err)
	}
	hash := strings.TrimSpace(string(out))
	if hash == "" {
		return "", errNoOwner
	}
	return hash, nil
}
