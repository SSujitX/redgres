package backupops

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/SSujitX/redgres/internal/backupwork"
	"github.com/jackc/pgx/v5"
)

// Files of the job in backupwork.PrivateDir.
const (
	journalFile = backupwork.PrivateDir + "/journal.json"
	heldFile    = backupwork.PrivateDir + "/held.json"
	leftFile    = backupwork.PrivateDir + "/left.json"
)

// journal says what a restore is about to change, so that the next start of the job can
// bring it to an end after a power cut. It is on the disk before the change is made.
type journal struct {
	Run backupwork.RestoreRun `json:"run"` // as it was then
	// Paused is the database whose applications wait in PgBouncer.
	Paused string       `json:"paused,omitempty"`
	Made   *temporary   `json:"made,omitempty"`
	Role   *madeRole    `json:"role,omitempty"`
	Forget *forgotten   `json:"forget,omitempty"`
	Redis  *redisChange `json:"redis,omitempty"`
	Moves  []move       `json:"moves,omitempty"`
	After  *after       `json:"after,omitempty"`
}

// leftover is what a run made for itself and could not remove. Here too name and number,
// and the mark of a role, prove later on that it is still the same.
type leftover struct {
	Made *temporary `json:"made,omitempty"`
	Role *madeRole  `json:"role,omitempty"`
}

func (l leftover) String() string {
	var names []string
	if l.Made != nil {
		names = append(names, fmt.Sprintf("the database and the login %q", l.Made.Name))
	}
	if l.Role != nil {
		names = append(names, fmt.Sprintf("the role %q", l.Role.Name))
	}
	return strings.Join(names, " and ")
}

// forgotten is something kept that is deleted.
type forgotten struct {
	backupwork.Kept
	Folder string `json:"folder,omitempty"` // of Redis
}

// after is what holds from the moment when all moves have happened.
type after struct {
	Run  backupwork.RestoreRun `json:"run"`
	Kept []backupwork.Kept     `json:"kept"`
	Held heldList              `json:"held"`
}

// redisChange is an exchange of the data of Redis. Inode is that of the data in the
// folder before it, or empty when there is none. Afterwards other data lies there.
type redisChange struct {
	Folder string `json:"folder"`
	Inode  string `json:"inode"`
}

// heldList is what only the job has to know about the databases of restores.
type heldList struct {
	Held []held `json:"held"`
	Came []came `json:"came"`
}

// held is what a kept thing had before it was put aside.
type held struct {
	ID     string             `json:"id"` // of the kept one
	Owner  string             `json:"owner,omitempty"`
	Grants []backupwork.Grant `json:"grants,omitempty"`
	Folder string             `json:"folder,omitempty"` // in /data of Redis
}

// came is a database whose content came from a backup, which its name does not show.
type came struct {
	OID uint32    `json:"oid"`
	At  time.Time `json:"at"` // when the backup was made
}

func (l heldList) of(id string) held {
	i := slices.IndexFunc(l.Held, func(h held) bool { return h.ID == id })
	if i < 0 {
		return held{}
	}
	return l.Held[i]
}

func (l heldList) from(oid uint32) time.Time {
	i := slices.IndexFunc(l.Came, func(c came) bool { return c.OID == oid })
	if i < 0 {
		return time.Time{}
	}
	return l.Came[i].At
}

// readIfThere reads a record of the job and leaves value alone when there is none.
func readIfThere(path string, value any) error {
	if err := readRecord(path, value); !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

func removeRecord(path string) error {
	dir, err := os.OpenRoot(filepath.Dir(path))
	if err != nil {
		return err
	}
	defer dir.Close()
	if err := dir.Remove(filepath.Base(path)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return syncDir(dir)
}

// checkKept takes out what somebody dropped or renamed by hand. A number alone can
// belong to another database by now, a name as well.
func (j *restoreJob) checkKept(ctx context.Context) error {
	rows, _ := j.server.admin.Query(ctx, `SELECT oid, datname FROM pg_database`)
	databases := map[uint32]string{}
	var oid uint32
	var name string
	if _, err := pgx.ForEachRow(rows, []any{&oid, &name}, func() error { databases[oid] = name; return nil }); err != nil {
		return withoutText(err)
	}
	kept := slices.DeleteFunc(slices.Clone(j.kept), func(k backupwork.Kept) bool {
		return k.What == backupwork.WhatDatabase && databases[k.OID] != k.Name
	})
	list := heldList{
		Held: slices.DeleteFunc(slices.Clone(j.held.Held), func(h held) bool {
			return !slices.ContainsFunc(kept, func(k backupwork.Kept) bool { return k.ID == h.ID })
		}),
		Came: slices.DeleteFunc(slices.Clone(j.held.Came), func(c came) bool { return databases[c.OID] == "" }),
	}
	if len(kept) == len(j.kept) && len(list.Held) == len(j.held.Held) && len(list.Came) == len(j.held.Came) {
		return nil
	}
	return j.writeKept(kept, list)
}

// writeKept writes the private list first: what a kept database had before must not
// get lost once the console shows it.
func (j *restoreJob) writeKept(kept []backupwork.Kept, list heldList) error {
	if err := writeRecord(heldFile, list); err != nil {
		return err
	}
	done()
	if kept == nil {
		kept = []backupwork.Kept{}
	}
	if err := writeRecord(backupwork.KeptFile, backupwork.KeptList{Kept: kept}); err != nil {
		return err
	}
	done()
	j.kept, j.held = kept, list
	return nil
}

func (j *restoreJob) keptOf(what backupwork.What, project string) (n int) {
	for _, k := range j.kept {
		if k.What == what && k.Of == project {
			n++
		}
	}
	return n
}
