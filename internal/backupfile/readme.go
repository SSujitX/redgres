package backupfile

import (
	"fmt"
	"strings"

	"github.com/SSujitX/redgres/internal/backupwork"
)

// Readme is the text of README.txt for somebody who has the file and no Redgres. c
// names the other files.
func Readme(c backupwork.Contents, server string) string {
	var b strings.Builder
	fmt.Fprintf(&b, `A backup of Redgres (https://redgres.com)

Server:   %s
Made at:  %s

These files hold the data and the passwords of all projects. Whoever has them can
read everything, so keep them in a safe place.

To bring everything back, install Redgres on a new server and choose "Restore from
a backup file" on its first page. It takes the locked file that you downloaded.

WITHOUT REDGRES

The downloaded file is locked with your password in the format of age
(https://age-encryption.org). This program opens it, and tar unpacks it:

  age -d -o backup.tar FILE
  tar -xf backup.tar

Take the second step only when the first one ended without an error. Otherwise the
file is not complete.

WHAT IS IN IT

`, server, c.MadeAt.UTC().Format("2006-01-02 15:04 UTC"))
	entry := func(name, what string) { fmt.Fprintf(&b, "  %-19s %s\n", name, what) }
	entry(backupwork.ContentsName, "all files with their sizes and SHA-256 checksums")
	dump := ""
	for _, f := range c.Files {
		switch {
		case f.Database != "":
			entry(f.Name, fmt.Sprintf("the database %q", f.Database))
			if dump == "" {
				dump = f.Name
			}
		case files[f.Name] != "":
			entry(f.Name, files[f.Name])
		}
	}
	if dump != "" {
		fmt.Fprintf(&b, `
A database goes into a new, empty one with a program of PostgreSQL:

  pg_restore --no-owner --no-acl -d NEW_DATABASE %s

A restore runs code that the project stored in its database. Do it as a user who has
rights in the new database only, not as the administrator.
`, dump)
	}
	return b.String()
}

var files = map[string]string{
	backupwork.InventoryName: "databases, users, settings and rights; the saved passwords in it are encrypted",
	backupwork.VaultKeyName:  "the key for these saved passwords (Fernet)",
	"redis.rdb":              "all keys of Redis, as its file dump.rdb",
	"redis-users.acl":        "the users of Redis, with hashes of their passwords",
	"redgres.sqlite":         "the records of Redgres itself, a SQLite database",
}
