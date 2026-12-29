package main

import (
	"cmp"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/SSujitX/redgres/internal/backup"
	"github.com/SSujitX/redgres/internal/backupwork"
)

// The words of `redgres restore`. They follow those of the console.

const (
	restoreAgain   = "sudo " + installedBinary + " restore"
	fetchCopy      = "sudo " + installedBinary + " backup fetch"
	upgradeRedgres = "curl -fsSL https://raw.githubusercontent.com/SSujitX/redgres/master/upgrade.sh | sudo bash"
	restoreJournal = "journalctl -u " + restoreService
)

// sizeText writes 1.2 GB, and 9 GB without a ".0" that says nothing.
func sizeText(bytes int64) string {
	value, unit := float64(max(0, bytes)), 0
	units := []string{"B", "KB", "MB", "GB", "TB", "PB"}
	for value >= 1024 && unit < len(units)-1 {
		value /= 1024
		unit++
	}
	text := strconv.FormatFloat(value, 'f', 1, 64)
	return strings.TrimSuffix(text, ".0") + " " + units[unit]
}

func roomText(need, free int64) string {
	are := func(bytes int64) string {
		text := sizeText(bytes)
		if strings.HasPrefix(text, "1 ") {
			return text + " is"
		}
		return text + " are"
	}
	return are(need) + " needed, " + are(free) + " free"
}

// numberText writes 48,210.
func numberText(n int64) string {
	digits := strconv.FormatInt(n, 10)
	for at := len(digits) - 3; at > 0; at -= 3 {
		digits = digits[:at] + "," + digits[at:]
	}
	return digits
}

func countText(n int64, one string) string {
	if n != 1 {
		one += "s"
	}
	return numberText(n) + " " + one
}

// timeText is how long something took, as the installer writes it.
func timeText(took time.Duration) string {
	seconds := int(max(0, took) / time.Second)
	switch {
	case seconds < 60:
		return fmt.Sprintf("%ds", seconds)
	case seconds < 3600:
		return fmt.Sprintf("%dm %02ds", seconds/60, seconds%60)
	}
	return fmt.Sprintf("%dh %02dm", seconds/3600, seconds/60%60)
}

func dayText(at time.Time) string { return at.UTC().Format("2 Jan 2006, 15:04") + " UTC" }

const (
	// listMost is how many names a headline or a choice holds, and namesMost how many a
	// sentence by which somebody decides.
	listMost  = 3
	namesMost = 20
)

// fromText is the old server and the time of the backup.
func fromText(plan backupwork.Plan) string {
	if plan.Host == "" {
		return dayText(plan.MadeAt)
	}
	return plan.Host + ", " + dayText(plan.MadeAt)
}

// listText writes "a, b and c", or "a, b, c and 4 more".
func listText(names []string) string { return listOf(names, len(names), listMost) }

// namesText leaves out names only when there are very many.
func namesText(names []string) string { return listOf(names, len(names), namesMost) }

// listOf is for names of which not all are known: there are count of them.
func listOf(names []string, count, most int) string {
	if known := min(len(names), most); count > known {
		names = append(slices.Clone(names[:known]), numberText(int64(count-known))+" more")
	}
	if len(names) < 2 {
		return strings.Join(names, "")
	}
	return strings.Join(names[:len(names)-1], ", ") + " and " + names[len(names)-1]
}

// shellName makes one word of a command out of the name of a database or a file, which
// can hold anything. shows reports whether the terminal shows each letter of a text.
func shellName(name string, shows func(string) bool) string {
	plain := !strings.HasPrefix(name, "-")
	for _, r := range name {
		plain = plain && (r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("./_-", r))
	}
	if plain {
		return name
	}
	if shows(name) {
		return "'" + strings.ReplaceAll(name, "'", `'\''`) + "'"
	}
	var out strings.Builder
	for _, b := range []byte(name) {
		if b >= ' ' && b <= '~' && b != '\'' && b != '\\' {
			out.WriteByte(b)
		} else {
			fmt.Fprintf(&out, `\x%02x`, b)
		}
	}
	return "$'" + out.String() + "'"
}

// onlyCommand adds databases from the files that are still open, or from a locked one,
// whose name is a word of a command already.
func (c *restoreCommand) onlyCommand(file string, names []string) string {
	command := restoreAgain
	if file != "" {
		command += " " + file
	}
	for _, name := range names {
		// With the sign, so that a name such as -x is no option.
		command += " --only=" + shellName(name, c.screen.Shows)
	}
	return command
}

// leftText names something that did not come back, in the words of the console
// (web/src/features/backups/backupText.ts, thingOf).
func leftText(one backupwork.Left) string {
	kind, name := one.Kind, one.Name
	switch kind {
	case "ACL":
		if role, ok := strings.CutPrefix(name, "DATABASE for "); ok {
			return "rights on the database for " + role
		}
		return "rights on " + objectText(name)
	case "DEFAULT ACL":
		if m := defaultRights.FindStringSubmatch(name); m != nil {
			text := "default rights on " + strings.ToLower(m[1])
			if m[3] != "" {
				text += m[2] + m[3]
			}
			return text
		}
		return "default rights on " + name
	case "COMMENT":
		return "comment on " + objectText(name)
	case "SECURITY LABEL":
		return "security label on " + objectText(name)
	case "TABLE DATA":
		return "rows of " + name
	case "SEQUENCE SET":
		return "last number of " + name
	case "MATERIALIZED VIEW DATA":
		return "content of " + name
	case "CAST":
		return "cast " + strings.TrimPrefix(name, "CAST ")
	case "SETTING":
		if role, ok := strings.CutPrefix(name, "of "); ok {
			return "settings of " + role
		}
	case "DATABASE":
		return name + " of the database"
	case "MEMBERSHIP":
		return "membership in " + name
	case "ROLE":
		return "user " + name
	case "REDIS USER":
		return "Redis user " + name
	}
	return strings.ToLower(kind) + " " + name
}

// detailText is the same for the detail of a failure, which has kind and name in one text.
func detailText(detail string) string {
	if m := detailKind.FindStringSubmatch(detail); m != nil {
		return leftText(backupwork.Left{Kind: m[1], Name: m[2]})
	}
	return detail
}

var (
	// hypertable is one of the tables in which TimescaleDB keeps the rows of a hypertable.
	hypertable = regexp.MustCompile(`\b_timescaledb_|\b_hyper_\d`)
	// detailKind has the kinds with more than one word first. A name can be in capitals too.
	detailKind    = regexp.MustCompile(`^(TABLE (?:DATA|ATTACH)|INDEX ATTACH|SEQUENCE (?:SET|OWNED BY)|MATERIALIZED VIEW(?: DATA)?|(?:FK|CHECK) CONSTRAINT|FOREIGN (?:DATA WRAPPER|TABLE)|USER MAPPING|PROCEDURAL LANGUAGE|OPERATOR (?:CLASS|FAMILY)|SHELL TYPE|ACCESS METHOD|TEXT SEARCH [A-Z]+|EVENT TRIGGER|SECURITY LABEL|DEFAULT ACL|[A-Z]+) (.+)$`)
	defaultRights = regexp.MustCompile(`^(?:DEFAULT PRIVILEGES FOR )?(LARGE OBJECTS|[A-Z]+)(?:( in| for)( .*)?)?$`)
	// objectWord is what stands before the name of something that has rights or a comment.
	objectWord = regexp.MustCompile(`^(?:(?:EVENT|FOREIGN DATA|FOREIGN|LARGE|MATERIALIZED|OPERATOR|TEXT SEARCH) )?[A-Z]+ `)
)

func objectText(name string) string {
	word := objectWord.FindString(name)
	return strings.ToLower(word) + name[len(word):]
}

/* --------------------------------------------------- Databases that stay away */

// absent are databases that do not come back for the same reason.
type absent struct {
	failed, detail string
	extensions     []string // that all of them wait for
	names          []string
}

// addAbsent keeps the order in which the reasons came. Databases that wait for the same
// extensions belong together, in whatever order they were turned on there.
func addAbsent(groups []absent, name, failed, detail string, extensions []string) []absent {
	if failed == "" {
		return groups
	}
	if extensions = backupwork.ExtensionsOf(failed, detail, extensions); len(extensions) > 0 {
		detail = ""
	}
	i := slices.IndexFunc(groups, func(g absent) bool {
		return g.failed == failed && g.detail == detail && slices.Equal(slices.Sorted(slices.Values(g.extensions)), slices.Sorted(slices.Values(extensions)))
	})
	if i < 0 {
		return append(groups, absent{failed, detail, extensions, []string{name}})
	}
	groups[i].names = append(groups[i].names, name)
	return groups
}

func plannedAbsent(databases []backupwork.PlannedDatabase) (groups []absent) {
	for _, d := range databases {
		groups = addAbsent(groups, d.Name, d.Failed, d.Detail, d.MissingExtensions)
	}
	return groups
}

func finallyAbsent(databases []backupwork.Outcome) (groups []absent) {
	for _, d := range databases {
		groups = addAbsent(groups, d.Name, d.Failed, d.Detail, d.MissingExtensions)
	}
	return groups
}

func namesOf(groups []absent) (names []string) {
	for _, g := range groups {
		names = append(names, g.names...)
	}
	return names
}

// canCome reports whether another try can end better when something here has changed.
func (g absent) canCome() bool {
	return !slices.Contains([]string{backupwork.FailedDamaged, backupwork.FailedMissing, backupwork.FailedOutside, backupwork.FailedNotAllowed, backupwork.FailedRefused,
		backupwork.FailedRows, backupwork.FailedName, backupwork.FailedOldStrings}, g.failed)
}

func (g absent) pick(one, several string) string {
	if len(g.names) == 1 {
		return one
	}
	return several
}

// why stands behind the names and a colon.
func (g absent) why() string {
	switch g.failed {
	case backupwork.FailedExtension:
		needs := g.pick("it needs", "they need") + " the extension"
		switch n := len(g.extensions); n {
		case 0:
			return needs + " of another program"
		case 1:
			return needs + " " + g.extensions[0]
		default: // all of them, so that nobody installs one only to hear of the next
			return needs + "s " + listOf(g.extensions, n, n)
		}
	case backupwork.FailedNoSpace:
		return "there was not enough room"
	case backupwork.FailedMissing:
		return "the old server could not save " + g.pick("it", "them") + " in this backup"
	case backupwork.FailedOutside:
		return g.pick("it was made without Redgres or could not be described, so it is", "they were made without Redgres or could not be described, so they are") +
			" only on the old server and not in the file"
	case backupwork.FailedDamaged:
		// The files are whole when there is something that PostgreSQL did not take from them.
		if g.detail != "" {
			return "PostgreSQL did not accept " + detailText(g.detail) + " from " + g.pick("its backup", "their backups")
		}
		return "the backup of " + g.pick("it", "them") + " is damaged"
	case backupwork.FailedOldStrings:
		return g.pick("it has", "they have") + " the old setting standard_conforming_strings = off, which PostgreSQL 19 does not have any more. Update Redgres on the old server. The documentation in its console then shows how to turn it on, under Move to another server. Make a new backup there after that. If the old server is gone, restore the file on an empty server with PostgreSQL 18, where everything comes back as it was"
	case backupwork.FailedNotAllowed:
		if g.detail != "" {
			return "the login " + g.detail + " cannot be one of a project here"
		}
		return "a project cannot have " + g.pick("this name", "these names")
	case backupwork.FailedName:
		return g.pick("a database with this name is", "databases with these names are") + " here already"
	case backupwork.FailedRefused:
		if hypertable.MatchString(g.detail) {
			return g.pick("it has", "they have") + " hypertables of TimescaleDB, which come back only by hand"
		}
		if g.detail != "" {
			return g.pick("it holds", "they hold") + " something that a project cannot have, " + detailText(g.detail)
		}
		return g.pick("it holds", "they hold") + " something that a project cannot have"
	case backupwork.FailedRows:
		return "the tables did not have the rows of the backup"
	case backupwork.FailedUnsupported:
		if g.detail != "" {
			return "this server does not have the language " + g.detail
		}
		return "this server cannot do that"
	case backupwork.FailedInterrupted:
		return g.pick("it was", "they were") + " cut off again and again"
	case backupwork.FailedNotStarted:
		return "you left " + g.pick("it", "them") + " out"
	case backupwork.FailedPostgres:
		return "PostgreSQL did not answer"
	}
	return "the log says why"
}

/* ------------------------------------------- What else does not come along */

func leftCount(run *backupwork.RestoreRun) int { return max(run.LeftCount, len(run.LeftOut)) }

func thingsText(n int) string {
	if n == 1 {
		return "one thing"
	}
	return countText(int64(n), "thing")
}

// partOf returns the reason why the audit log or the account of the old server did not
// come along, or nil when it did.
func partOf(run *backupwork.RestoreRun, part backupwork.Step) *backupwork.Outcome {
	i := slices.IndexFunc(run.Parts, func(o backupwork.Outcome) bool { return o.Name == string(part) })
	if i < 0 {
		return nil
	}
	return &run.Parts[i]
}

// partText names it in a headline.
func partText(one backupwork.Outcome) string {
	switch one.Name {
	case string(backupwork.StepAccount):
		return "your old account"
	case string(backupwork.StepRecords):
		return "the old audit log"
	case string(backupwork.StepRedis):
		return "Redis"
	}
	return one.Name
}

// lacks reports whether the old server could not save a part.
func lacks(plan backupwork.Plan, part string) bool {
	return slices.ContainsFunc(plan.Without, func(g backup.Gap) bool { return g.Part == part })
}

// withoutPart says before the restore that a part is not in the file.
func withoutPart(gap backup.Gap) string {
	switch gap.Part {
	case backup.PartRedis:
		return "Redis is not in this file: " + gap.Why() + ". The Redis on this server stays empty."
	case backup.PartRecords:
		return "The records of Redgres are not in this file: " + gap.Why() + ". Your old account and the old audit log cannot come back."
	}
	return ""
}

// announced reports whether root knew before the restore that this stays behind.
func announced(one backupwork.Outcome) bool {
	return one.Failed == backupwork.FailedMissing || one.Name == string(backupwork.StepAccount) && one.Failed == backupwork.FailedNotStarted
}

// whyPart stands behind partText and a colon.
func whyPart(one backupwork.Outcome) string {
	switch one.Failed {
	case backupwork.FailedNotStarted:
		return "its password was not typed, or did not fit"
	case backupwork.FailedMissing:
		if one.Name == string(backupwork.StepRedis) || one.Name == string(backupwork.StepRecords) {
			return "the old server could not save it in this backup"
		}
		return "the file has none that this server can use"
	case backupwork.FailedNotAllowed:
		return "the account " + cmp.Or(one.Detail, "of somebody else") + " was made on this server meanwhile"
	case backupwork.FailedDamaged:
		return "it is damaged in the file"
	case backupwork.FailedNoSpace:
		return "there was not enough room"
	}
	return "the log says why"
}

/* ----------------------------------------------- Why nothing can be restored */

// refused is an end that root reads. Nothing was changed.
type refused struct {
	text string
	// commands do what the text says. Each stands alone, to be copied.
	commands []string
}

func (r *refused) Error() string { return r.text }

// obstacle is a reason with all that belongs to it, from a plan or from the end.
type obstacle struct {
	failed, detail string
	need, free     int64
	redgres, major backupwork.Versions
	update         string // what updates the packages of this server
}

// why says what is in the way of the whole file, and what helps.
func (o obstacle) why() *refused {
	switch o.failed {
	case backupwork.FailedNotEmpty:
		has := "its Redis holds data"
		if n, err := strconv.ParseInt(o.detail, 10, 64); err == nil {
			has = "it has " + countText(n, "database")
		}
		return &refused{text: "This server is in use: " + has + ". Everything can be restored only on an empty server. To bring back single databases, upload the file in the console under Backup and restore."}
	case backupwork.FailedNewerRedgres:
		from := "a newer Redgres"
		if o.redgres.File != "" && o.redgres.File != o.redgres.Here {
			from = "Redgres " + o.redgres.File
		}
		return &refused{"The file comes from " + from + ", and this server has " + cmp.Or(o.redgres.Here, "an older one") + ". Update Redgres here first, then run the same command again.", []string{upgradeRedgres}}
	case backupwork.FailedMajor:
		file, here := majorOf(o.major.File), majorOf(o.major.Here)
		return &refused{text: "The file comes from PostgreSQL " + file + ", and this server has " + here + ". When this server is still empty, remove Redgres here and install it again with PostgreSQL " + file + "."}
	case backupwork.FailedNoSpace:
		if o.need == 0 {
			return &refused{text: "There is not enough room on the disk."}
		}
		return &refused{text: "There is not enough room: " + roomText(o.need, o.free) + "."}
	case backupwork.FailedMemory:
		if o.need == 0 {
			return &refused{text: "The file holds more data than Redis may keep on this server."}
		}
		return &refused{text: "Redis may hold " + sizeText(o.free) + " on this server, and the file needs " + sizeText(o.need) + "."}
	case backupwork.FailedOldServer:
		return &refused{"PostgreSQL on this server cannot restore safely. Update it first, then run the same command again.", []string{o.update}}
	case backupwork.FailedRedisOld:
		return &refused{"The file comes from Redis " + cmp.Or(o.detail, "in a newer version") + ", which this Redgres cannot take. Update Redgres here first, then run the same command again.", []string{upgradeRedgres}}
	case backupwork.FailedUnsupported:
		if o.detail != "" {
			return &refused{text: "The file needs a newer Redis, and Redgres cannot change the one here: " + o.detail + " is not as the installer made it. When this server is still empty, remove Redgres here and install it again."}
		}
	case backupwork.FailedDamaged:
		return &refused{text: "The backup in this file is damaged. Take another one from the old server."}
	case backupwork.FailedMissing:
		return &refused{text: "The opened files are not here any more."}
	case backupwork.FailedPostgres:
		return &refused{text: "PostgreSQL does not answer on this server."}
	case backupwork.FailedRedis:
		if o.detail == backupwork.DetailDownload {
			return &refused{text: "The file needs a newer Redis, and it could not be downloaded from Docker Hub. Try it again later."}
		}
		return &refused{text: "Redis does not take the data on this server."}
	case backupwork.FailedBusy:
		return &refused{text: "Other work on this server did not end in time."}
	case backupwork.FailedInterrupted:
		return &refused{text: "It was cut off, for example by a restart of the server."}
	case backupwork.FailedNotAllowed:
		if o.detail != "" {
			return &refused{text: "The account " + o.detail + " was made on this server meanwhile."}
		}
	}
	text := "The log says why"
	if o.failed != "" && o.failed != backupwork.FailedInternal {
		text += " (" + o.failed + ")"
	}
	return &refused{text + ".", []string{restoreJournal}}
}

func majorOf(version string) string {
	major, _, _ := strings.Cut(version, ".")
	return major
}
