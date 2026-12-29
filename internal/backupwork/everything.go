package backupwork

import (
	"errors"
	"io"
	"slices"
	"time"

	"github.com/SSujitX/redgres/internal/backup"
)

// A restore of everything brings a downloaded file back on an empty server
// (ADR-025, points 20 to 24). The command `redgres restore` opens the file, shows
// what is in it and asks. The restore job does the work, so that it goes on when the
// terminal is closed and after a restart of the server.

const (
	// EverythingDir belongs to root and holds one restore of everything: the opened
	// files, the order, and the record of the job. Nobody else can look into it.
	EverythingDir = PrivateDir + "/everything"
	// FilesDir holds what was in the file, unlocked. ContentsName is written last, so a
	// folder without it was cut off.
	FilesDir = EverythingDir + "/files"
	// OrderFile is what root decided. The job begins when it is there, and removes it
	// when it is at an end.
	OrderFile = EverythingDir + "/order.json"
	// StopOrderFile ends an order that is under way: root writes its ID into it. The job
	// looks once a second, takes back what it has made, and removes the file.
	StopOrderFile = EverythingDir + "/stop"
	// MovedFile is for everybody to read, and holds a Moved.
	MovedFile = Dir + "/moved.json"

	// EverythingLife is how long the opened files stay after the end, so that a
	// database that could not come back can be added.
	EverythingLife = 24 * time.Hour

	maxOrder = 1 << 20
)

// Order is what root decided at the terminal after it was shown a Plan. The command
// writes it, and only root can.
type Order struct {
	ID     string    `json:"id"`
	At     time.Time `json:"at"`
	Backup string    `json:"backup"` // ID in the contents of the opened files
	// Only names the databases to bring back. Empty means all of the file, and Redis,
	// the saved passwords, the records and the account with them. When it is not empty,
	// an earlier restore of everything has ended here and nothing but these databases
	// is touched.
	Only []string `json:"only,omitempty"`
	// Skip names the databases that root was told cannot come back here.
	Skip []string `json:"skip,omitempty"`
	// Extensions are those that only a superuser can make and that root said yes to
	// after it saw their names, see PlannedDatabase.Approve.
	Extensions []string `json:"extensions,omitempty"`
	// Owner is the account of the old server when its password was typed and fits, with
	// the hash of the password as the file has it. Without it the new server gets no
	// account, and the command makes a setup link at the end.
	Owner *Owner `json:"owner,omitempty"`
	// ReplaceOwner is the name of the account on this server that root agreed to replace.
	ReplaceOwner string `json:"replace_owner,omitempty"`
}

// Owner is an account of the console.
type Owner struct {
	Name string `json:"name"`
	Hash string `json:"hash"`
}

func (o Order) Validate() error {
	if !ValidID(o.ID) || !ValidID(o.Backup) || !ValidTime(o.At) || (len(o.Only) > 0 && (o.Owner != nil || o.ReplaceOwner != "")) ||
		(o.Owner != nil && (o.Owner.Name == "" || o.Owner.Hash == "")) {
		return ErrInvalid
	}
	for _, name := range slices.Concat(o.Only, o.Skip, o.Extensions) {
		if !ValidName(name) {
			return ErrInvalid
		}
	}
	return nil
}

// ReadOrder reads and checks an order.
func ReadOrder(r io.Reader) (*Order, error) {
	var o Order
	if err := decode(r, maxOrder, &o); err != nil {
		return nil, errors.Join(ErrInvalid, err)
	}
	if err := o.Validate(); err != nil {
		return nil, err
	}
	return &o, nil
}

// Moved says how everything of another server came here, over all orders for its file.
// The record of the last run forgets that with the next restore.
type Moved struct {
	Backup   string    `json:"backup"`
	BackupAt time.Time `json:"backup_at,omitzero"`
	EndedAt  time.Time `json:"ended_at"` // of the first order, which was for all of it
	// FilesUntil is how long the opened files stay, so that a database can be added.
	FilesUntil time.Time `json:"files_until"`
	Databases  []Outcome `json:"databases"`
	Parts      []Outcome `json:"parts,omitempty"`    // as in RestoreRun
	LeftOut    []Left    `json:"left_out,omitempty"` // cut at MaxLeft
	LeftCount  int       `json:"left_count,omitempty"`
}

// Plan is what a restore of everything would do on this server. It is made before
// anything is changed, from the opened files and from what is here.
type Plan struct {
	Backup string    `json:"backup"`
	MadeAt time.Time `json:"made_at"`
	Host   string    `json:"host,omitempty"` // the name of the old server
	Tested string    `json:"tested"`         // as in Contents

	Redgres  Versions `json:"redgres"`
	Postgres Versions `json:"postgres"`
	Redis    Versions `json:"redis"`
	// RedisChanges says that the empty Redis here is changed to a newer series first.
	RedisChanges bool `json:"redis_changes,omitempty"`

	Databases  []PlannedDatabase `json:"databases"`
	Users      int               `json:"users"`      // of the databases
	RedisKeys  int64             `json:"redis_keys"` // as the head of the dump says, foreign
	RedisUsers int               `json:"redis_users"`
	// OldOwner is the name of the account in the file. PresentOwner is the one here.
	OldOwner     string `json:"old_owner,omitempty"`
	PresentOwner string `json:"present_owner,omitempty"`

	// Without names the parts that the old server could not save, as in Inventory. They do
	// not come back, and the rest does.
	Without []backup.Gap `json:"without,omitempty"`

	// NeedBytes and FreeBytes are on the disk, and with FailedMemory in Redis.
	NeedBytes int64 `json:"need_bytes"`
	FreeBytes int64 `json:"free_bytes"`

	// Restored says that these files were restored on this server already, so that only an
	// order with Only is possible, and databases that are here have FailedName. A server
	// that was emptied since can take everything once more, and then it is false, except in
	// a plan for single databases: these can be added all the same.
	Restored bool `json:"restored,omitempty"`

	// Refused says why nothing can be restored here: a Failed constant, with a name in
	// Detail. Then the rest of the plan is only for showing.
	Refused string `json:"refused,omitempty"`
	Detail  string `json:"detail,omitempty"`
}

// Versions are what the old server had and what this one has, such as 18.7.
type Versions struct {
	File string `json:"file"`
	Here string `json:"here"`
}

type PlannedDatabase struct {
	Name  string `json:"name"`
	Bytes int64  `json:"bytes"`
	// Failed says why this one cannot come back here, a Failed constant, with a name in
	// Detail. The others are restored without it. FailedMissing is for one that the old
	// server had and could not save, and FailedOutside for one that it did not put in the
	// file: somebody made it without Redgres, or it could not be described.
	Failed string `json:"failed,omitempty"`
	Detail string `json:"detail,omitempty"`
	// MissingExtensions are all that this server lacks for it, with FailedExtension.
	MissingExtensions []string `json:"missing_extensions,omitempty"`
	// Approve names its extensions that only a superuser can make here and that the
	// console does not offer. The code of such a one can do anything on this server, so
	// root is asked about each name. Without a yes in Order.Extensions the database does
	// not come back. One that the console offers is made without a question (ADR-028).
	Approve []string `json:"approve,omitempty"`
	// Untested says that its dump did not pass the restore test on the old server, and
	// Untried that there was no room for one.
	Untested bool `json:"untested,omitempty"`
	Untried  bool `json:"untried,omitempty"`
}

// Why a restore of everything is refused before the first change, beside the codes
// that every restore has. A restore of one database has FailedMajor too.
const (
	FailedNotEmpty     = "server_in_use"    // Detail: how many databases, or redis
	FailedNewerRedgres = "redgres_too_old"  // the file comes from a newer one
	FailedMajor        = "postgres_differs" // the file comes from a newer PostgreSQL; Detail: its version
)
