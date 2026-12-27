package backupfile

import (
	"fmt"
	"slices"
	"strings"

	backupset "github.com/SSujitX/redgres/internal/backup"
	"github.com/SSujitX/redgres/internal/backupwork"
)

// Readme is the text of README.txt for somebody who has the file and no Redgres. c
// names the other files. without is what the server could not save, and untested what
// nobody tried to restore there.
func Readme(c backupwork.Contents, server string, without, untested []backupset.Gap) string {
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
	if notes := notes(c, without, untested); len(notes) > 0 {
		b.WriteString("\nWHAT IS NOT IN IT, OR NOT TESTED\n\n")
		for _, note := range notes {
			b.WriteString("  " + note + "\n")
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

func notes(c backupwork.Contents, without, untested []backupset.Gap) (notes []string) {
	for _, gap := range without {
		switch gap.Part {
		case backupset.PartRedis:
			notes = append(notes, "Without Redis: "+gap.Why())
		case backupset.PartRecords:
			notes = append(notes, "Without the records of Redgres, its accounts and its audit log: "+gap.Why())
		}
	}
	for _, f := range c.Files {
		if f.Database != "" && c.Tested == "failed" && !f.Verified && !slices.ContainsFunc(untested, func(g backupset.Gap) bool { return g.Name == f.Database }) {
			notes = append(notes, fmt.Sprintf("The database %q did not pass its restore test", f.Database))
		}
	}
	for _, gap := range untested {
		what := map[string]string{backupset.PartDatabase: fmt.Sprintf("The database %q", gap.Name), backupset.PartDatabases: "The databases", backupset.PartRedis: "Redis"}[gap.Part]
		switch gap.Reason {
		case backupset.UntestedNoRoom:
			notes = append(notes, what+": not tested, there was not enough room for the test")
		case backupset.UntestedNoMemory:
			notes = append(notes, what+": not tested, there was not enough memory for the test")
		case backupset.UntestedOnceADay:
			notes = append(notes, what+": not tested, one backup of each day is")
		case backupset.UntestedTurnedOff:
			notes = append(notes, what+": not tested, the restore test was turned off")
		case backupset.ReasonRestoreFailed:
			notes = append(notes, what+": did not pass the restore test")
		}
	}
	return notes
}

var files = map[string]string{
	backupwork.InventoryName: "databases, users, settings and rights; the saved passwords in it are encrypted",
	backupwork.VaultKeyName:  "the key for these saved passwords (Fernet)",
	"redis.rdb":              "all keys of Redis, as its file dump.rdb",
	"redis-users.acl":        "the users of Redis, with hashes of their passwords",
	"redgres.sqlite":         "the records of Redgres itself, a SQLite database",
}
