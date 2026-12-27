package backup

// Gap is a part of the server that a backup lacks, or that its restore test left out. The
// databases are saved all the same, and the gap says what the owner cannot rely on
// (ADR-034). It stands in the inventory of the backup and in the status file. The manifest
// cannot name it: older versions refuse one that has a field they do not know.
type Gap struct {
	Part string `json:"part"`
	// Name is that of the database, for PartDatabase.
	Name   string `json:"name,omitempty"`
	Reason string `json:"reason"`
}

// Parts of a backup.
const (
	PartDatabase  = "database"  // one, and only its test can be left out: see FailedDatabase
	PartDatabases = "databases" // all of them, and only their test
	PartRedis     = "redis"     // its data and its users
	PartRecords   = "records"   // of Redgres: the accounts and the audit log
)

// Why the restore test left something out. A copy of Redis that did not load has
// ReasonRestoreFailed.
const (
	UntestedNoRoom    = "no_room"
	UntestedNoMemory  = "no_memory"
	UntestedOnceADay  = "once_a_day"
	UntestedTurnedOff = "turned_off"
)

var untestedReasons = map[string]bool{
	UntestedNoRoom: true, UntestedNoMemory: true, UntestedOnceADay: true, UntestedTurnedOff: true, ReasonRestoreFailed: true,
}

// IsWithout reports whether g can say what a backup lacks. Its reason is a failure code.
func (g Gap) IsWithout() bool {
	return (g.Part == PartRedis || g.Part == PartRecords) && g.Name == "" && failureCodes[g.Reason]
}

// Why says why a part was not saved, to stand behind its name and a colon.
func (g Gap) Why() string {
	switch {
	case g.Reason == FailureDiskFull:
		return "there was not enough room"
	case g.Part == PartRecords:
		return "they could not be read"
	case g.Reason == FailureRedisUnavailable:
		return "it did not run or did not answer"
	}
	return "it could not be saved"
}

// IsUntested reports whether g can say what a restore test left out.
func (g Gap) IsUntested() bool {
	switch g.Part {
	case PartDatabase:
		return g.Name != "" && untestedReasons[g.Reason]
	case PartDatabases, PartRedis:
		return g.Name == "" && untestedReasons[g.Reason]
	}
	return false
}
