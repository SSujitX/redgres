package backupwork

import (
	"errors"
	"io"
	"slices"
	"time"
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
	for _, name := range slices.Concat(o.Only, o.Skip) {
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

	NeedBytes int64 `json:"need_bytes"`
	FreeBytes int64 `json:"free_bytes"`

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
	// Detail. The others are restored without it.
	Failed string `json:"failed,omitempty"`
	Detail string `json:"detail,omitempty"`
	// Untested says that its dump did not pass the restore test on the old server.
	Untested bool `json:"untested,omitempty"`
}

// Why a restore of everything is refused before the first change, beside the codes
// that every restore has.
const (
	FailedNotEmpty     = "server_in_use"    // Detail: how many databases, or redis
	FailedNewerRedgres = "redgres_too_old"  // the file comes from a newer one
	FailedMajor        = "postgres_differs" // the file comes from a newer PostgreSQL
)
