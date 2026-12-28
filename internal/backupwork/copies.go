package backupwork

import (
	"slices"
	"time"
)

// The copies away from this server (ADR-030). A helper of root sends them and writes what
// became of them. Neither a secret nor the name of a key stands in here.

const (
	// CopiesFile belongs to root, and everybody may read it. Without copies there is none.
	CopiesFile = Dir + "/copies.json"
	// CopiesLate is how old the newest backup outside of this server may become before the
	// console says so.
	CopiesLate = 7 * 24 * time.Hour
	// MaxCopyDays is the most that the owner can choose for the copies at the other place.
	MaxCopyDays = 3650
)

// Why a copy did not work, apart from the codes of package copystore. The console has a
// sentence for each.
const (
	CopyBackup      = "backup_unreadable" // the backup on this server
	CopyAhead       = "backup_date"       // it lies in the future
	CopyInterrupted = "interrupted"       // the server or the helper went down
	CopyAllowed     = "allowed_list"      // the file of root with allowed addresses is damaged
	CopyInternal    = "internal"
)

// Copies is where they go and what became of the last one.
type Copies struct {
	Kind    string `json:"kind"`
	Address string `json:"address"`
	Folder  string `json:"folder,omitempty"`
	Region  string `json:"region,omitempty"`
	Bucket  string `json:"bucket,omitempty"`
	User    string `json:"user,omitempty"`
	SignIn  string `json:"sign_in,omitempty"`
	HostKey string `json:"host_key,omitempty"`
	// KeepDays is how many days with a copy stay there. 0 says that nothing is deleted.
	KeepDays int `json:"keep_days"`
	// AfterOwn sends the backups that the owner asked for, too.
	AfterOwn bool      `json:"after_own"`
	Since    time.Time `json:"since"`

	// Last is the copy under way, or how the last one ended. Good is the last complete one.
	Last *SentCopy `json:"last,omitempty"`
	Good *SentCopy `json:"good,omitempty"`
	// Tested is the last complete one whose backup passed its restore test. With several
	// backups a day that is often not Good. Neither of the two is ever deleted.
	Tested *SentCopy `json:"good_tested,omitempty"`
	// NotDeleted is the code for why old copies could not be deleted the last time.
	NotDeleted string `json:"not_deleted,omitempty"`
	BootID     string `json:"boot_id"`
}

// SentCopy is one backup on its way, or there.
type SentCopy struct {
	Backup string    `json:"backup"`  // ID
	MadeAt time.Time `json:"made_at"` // the backup
	Name   string    `json:"name"`    // of the file

	StartedAt time.Time  `json:"started_at"`
	EndedAt   *time.Time `json:"ended_at,omitempty"`
	Bytes     int64      `json:"bytes"`
	Sent      int64      `json:"sent"`
	Failed    string     `json:"failed,omitempty"`
	// Detail belongs to Failed, such as the region that the storage names.
	Detail string `json:"detail,omitempty"`
	// Before is why the copy before this one failed, until this one has ended.
	Before string `json:"before,omitempty"`
	// Again is when the same is tried once more. Tries counts what was tried so far.
	Again *time.Time `json:"again,omitempty"`
	Tries int        `json:"tries,omitempty"`
	// Relock says that it goes in any case, because the owner chose another password for the
	// copies.
	Relock bool `json:"relock,omitempty"`
}

// Failing is why the last copy did not work, or empty. While one is under way that is what
// is known of the one before.
func (c *Copies) Failing() string {
	switch {
	case c.Last == nil:
		return ""
	case c.Last.EndedAt == nil:
		return c.Last.Before
	}
	return c.Last.Failed
}

// LongestGap is the most time between two backups on these days of the week.
func LongestGap(days []string) time.Duration {
	longest, last := 0, -1
	for i := range 2 * len(WeekDays) { // two weeks, for the gap over the end of one
		if slices.Contains(days, WeekDays[i%len(WeekDays)]) {
			if last >= 0 {
				longest = max(longest, i-last)
			}
			last = i
		}
	}
	return time.Duration(longest) * 24 * time.Hour
}

// Running reports whether the copy is under way. boot is the ID of the present start of the
// server: what was under way before that has ended.
func (c *Copies) Running(boot string) bool {
	return c.Last != nil && c.Last.EndedAt == nil && c.BootID == boot
}
