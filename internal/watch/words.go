package watch

import (
	"strconv"
	"strings"
	"time"
)

// The sentences of the messages. The console has the same ones for Overview, in
// web/src/features/alerts/findings.ts, and testdata/sentences.json holds both to each
// other. The help stands only here: on Overview a button leads to the page.

type words struct {
	short string // for the title; sentence without its end when empty
	text  func(p Params, now time.Time) string
	help  string
	over  string
	// because has other words for a reason (Params.Reason). The end is the same for all.
	because map[string]words
}

// lackOf is what a backup can be without, beside databases.
var lackOf = map[string]string{"redis": "Redis", "records": "the records of Redgres"}

func listOf(words []string) string {
	if len(words) < 2 {
		return strings.Join(words, "")
	}
	return strings.Join(words[:len(words)-1], ", ") + " and " + words[len(words)-1]
}

func says(text string) func(Params, time.Time) string {
	return func(Params, time.Time) string { return text }
}

// The reasons of postgresadmin.Unavailable and redisadmin.Unavailable, and of the look at
// the domain.
const (
	reasonFull      = "too_many_connections"
	reasonLocks     = "locks_full"
	reasonBusy      = "busy"
	reasonStarting  = "starting"
	reasonSignIn    = "auth_failed"
	reasonRights    = "permission_denied"
	reasonVersion   = "wrong_version"
	reasonOther     = "other_program"
	reasonOtherName = "other"  // the certificate is made for another one
	reasonNoTLS     = "no_tls" // the service does not encrypt
)

const (
	restartHelp = "What to do: open Redgres, go to Updates and clean-up and restart it there. The page Logs says why it stopped."
	diskHelp    = "What to do: make room on the page Updates and clean-up, delete backups that you do not need, or get a larger disk. With nothing free nobody can sign in to the console any more. Then sign in to the server as root over SSH: du -xh / | sort -h | tail -n 20 shows what takes the space, and journalctl --vacuum-size=100M shortens the log of the system."
	backupHelp  = "What to do: open the page Backup and restore. It says what is wrong, and Back up now makes a new one."
	domainHelp  = "What to do: open the page Domain & Network. It says what is wrong and what you can do."
	versionHelp = "What to do: the log of Redgres on the page Logs names the version that runs. Go back to the one before. If the log says that Redgres does not work with it, no setting helps. Only if it says that the settings expect another one, and you changed it on purpose, write the number that runs into the line that the log names, in /etc/redgres/redgres.env, as root, and restart Redgres."
	usedHelp    = "What to do: the page Activity shows who has how many, and works also when all are taken. An application that opens too many should use the pooled connection. PHP, Laravel, and Go with lib/pq, such as Gitea, need one more setting there, which the page of the database names."
	locksHelp   = "What to do: the page Activity shows the connections that hold the most locks, and ends them. An application that takes locks and does not give them back has to be stopped or repaired, or it takes them again. If the page gets no answer, restart PostgreSQL on the page Updates and clean-up. That ends all connections."
)

// A service that runs and lets nobody in, or not the console. A restart helps with none
// of these. PgBouncer asks PostgreSQL as the user of the console who may sign in, so what
// keeps the console out can keep out applications with a pooled connection too.
var (
	postgresKeepsOut = words{
		short: "PostgreSQL does not let Redgres in",
		text:  says("PostgreSQL does not let Redgres in. Applications with a pooled connection may get an error too."),
		help:  "What to do: look at the log of PostgreSQL on the page Logs. It says why.",
	}
	pgBouncerKeepsOut = words{
		short: "PgBouncer does not let Redgres in",
		text:  says("PgBouncer does not let Redgres in. Applications with a pooled connection may get an error too."),
		help:  "What to do: look at the log of PgBouncer on the page Logs. It says why.",
	}
	redisKeepsOut = words{
		short: "Redis does not let Redgres in",
		text:  says("Redis does not let Redgres in, so the console cannot manage it. Applications have their own users and may still work."),
		help:  "What to do: somebody changed the user default of Redis, or its password. Redgres signs in as this user, with the password in /etc/redgres/redis.pass. As root, give the user that password again, and all keys, channels and commands.",
	}
)

// taken is for a program that has the port of a service, which then cannot start. Redgres
// sends it nothing. Other programs do not look who answers them.
func taken(service, port, then, start string) words {
	return words{
		short: "another program has the port of " + service,
		text: func(p Params, _ time.Time) string {
			return "Another program of this server has the port of " + service + ". It runs as the account " + p.Account + ". Until it is gone, " + then + "."
		},
		help: "What to do: sign in to the server as root. The command ss -lntpe 'sport = :" + port + "' names the program. End it, then restart " + service + " " + start + ". If you do not know the program, somebody else may be using that account. Redgres sent it no password, but your applications may have done so: give them new ones.",
	}
}

var wordsOf = map[ID]words{
	RecordsDown: {
		short: "Redgres cannot read its own records",
		text:  says("Redgres cannot read its own records, so nobody can sign in to the console."),
		help:  "What to do: sign in to the server as root and look at the log with: journalctl --namespace redgres -u redgres",
		over:  "Redgres can read its own records again.",
	},
	PostgresDown: {
		short: "PostgreSQL does not answer",
		text:  says("PostgreSQL does not answer, so no website can reach its database."),
		help:  restartHelp,
		over:  "PostgreSQL answers again.",
		because: map[string]words{
			reasonFull: {
				short: "all connections of PostgreSQL are in use",
				text:  says("All connections of PostgreSQL are in use, so websites get an error."),
				help:  usedHelp,
			},
			reasonLocks: {
				short: "PostgreSQL has no room for locks left",
				text:  says("PostgreSQL has no room for locks left, so websites get errors."),
				help:  locksHelp,
			},
			reasonStarting: {
				short: "PostgreSQL is starting or stopping",
				text:  says("PostgreSQL is starting or stopping. Until that is over, no website can reach its database."),
				help:  "What to do: wait, and do not restart it. The log of PostgreSQL on the page Logs says what it is doing.",
			},
			reasonOther:  taken("PostgreSQL", "5432", "no website can reach its database", "on the page Updates and clean-up"),
			reasonSignIn: postgresKeepsOut,
			reasonRights: postgresKeepsOut,
			reasonVersion: {
				short: "another version of PostgreSQL runs than Redgres expects",
				text:  says("Another version of PostgreSQL runs than Redgres expects, so Redgres does not use it."),
				help:  versionHelp,
			},
		},
	},
	PgBouncerDown: {
		short: "PgBouncer does not answer",
		text:  says("PgBouncer does not answer, so applications with a pooled connection cannot reach their databases."),
		help:  restartHelp,
		over:  "PgBouncer answers again.",
		because: map[string]words{
			reasonFull: {
				short: "all connections of PgBouncer are in use",
				text:  says("All connections of PgBouncer are in use, so applications with a pooled connection get an error."),
				help:  "What to do: the page Activity shows which database is busy, and what keeps others waiting. Stop or repair the application that holds too many connections.",
			},
			reasonOther:  taken("PgBouncer", "6432", "applications with a pooled connection cannot reach their databases", "with systemctl restart pgbouncer"),
			reasonSignIn: pgBouncerKeepsOut,
			reasonRights: pgBouncerKeepsOut,
		},
	},
	RedisDown: {
		short: "Redis does not answer",
		text:  says("Redis does not answer, so caches, sessions and queues do not work."),
		help:  restartHelp + " If a restart does not help, the page Backup and restore brings Redis back from a backup.",
		over:  "Redis answers again.",
		because: map[string]words{
			reasonFull: {
				short: "all connections of Redis are in use",
				text:  says("All connections of Redis are in use, so a website that opens a new one gets an error."),
				help:  "What to do: find the application that opens connections and does not close them, and restart it. A restart of Redis on the page Updates and clean-up closes all of them.",
			},
			reasonBusy: {
				short: "Redis is busy with a script",
				text:  says("Redis is busy with the script of one application. Until that is over, caches, sessions and queues do not work."),
				help:  "What to do: end the script as root. The documentation in the console has the command under \"End a script that blocks Redis\". Then correct the application that sent it.",
			},
			reasonStarting: {
				short: "Redis is starting",
				text:  says("Redis is starting and reads its data. Until that is over, caches, sessions and queues do not work."),
				help:  "What to do: wait, and do not restart it. The log of Redis on the page Logs says how far it is.",
			},
			reasonOther:  taken("Redis", "6380", "caches, sessions and queues do not work", "on the page Updates and clean-up"),
			reasonSignIn: redisKeepsOut,
			reasonRights: redisKeepsOut,
			reasonVersion: {
				short: "another version of Redis runs than Redgres expects",
				text:  says("Another version of Redis runs than Redgres expects, so Redgres does not use it."),
				help:  versionHelp,
			},
		},
	},
	DiskDatabases: {short: "the disk with the databases is nearly full", text: diskText, help: diskHelp, over: "The disk with the databases has room again."},
	DiskBackups:   {short: "the disk with the backups is nearly full", text: diskText, help: diskHelp, over: "The disk with the backups has room again."},
	DiskSystem:    {short: "the disk of the system is nearly full", text: diskText, help: diskHelp, over: "The disk of the system has room again."},
	RedisSave: {
		short: "Redis cannot save its data",
		text:  says("Redis could not save its data to the disk. Until that works, it can refuse to store anything new."),
		help:  "What to do: see whether the disk is full. The log of Redis on the page Logs says what went wrong.",
		over:  "Redis saves its data again.",
	},
	RedisFull: {
		short: "Redis is nearly full",
		text: func(p Params, _ time.Time) string {
			return "Redis is " + strconv.Itoa(p.Percent) + "% full. When it is full, it refuses to store more."
		},
		help: "What to do: delete keys that nobody needs on the page Keys, or give Redis more memory.",
		over: "Redis has room again.",
	},
	Connections: {
		short: "the connections of PostgreSQL are nearly used up",
		text: func(p Params, _ time.Time) string {
			return strconv.Itoa(p.Used) + " of " + strconv.Itoa(p.Most) + " connections of PostgreSQL are in use. When all are taken, websites get an error."
		},
		help: usedHelp,
		over: "PostgreSQL has free connections again.",
	},
	Locks: {
		short: "PostgreSQL has little room left for locks",
		text: func(p Params, _ time.Time) string {
			return "The room for locks in PostgreSQL is " + strconv.Itoa(p.Percent) + "% used. All databases share it. When it is used up, every website gets errors."
		},
		help: locksHelp,
		over: "PostgreSQL has room for locks again.",
	},
	Memory: {
		short: "the memory is almost used up",
		text:  says("The memory has been almost full for ten minutes. When it is used up, Linux ends a program, and often that is PostgreSQL."),
		help:  "What to do: the page Live stats shows which program takes the most.",
		over:  "There is free memory again.",
	},
	Backup: {
		text: func(p Params, now time.Time) string {
			switch p.Reason {
			case BackupNone:
				return "There is no backup yet."
			case BackupLate:
				if p.At != nil {
					return "There has been no backup for " + span(now.Sub(*p.At)) + "."
				}
			case BackupIncomplete:
				var lacks []string
				if p.Count > 0 {
					lacks = append(lacks, things(p.Count, "database"))
				}
				for _, one := range p.Holds {
					lacks = append(lacks, lackOf[one])
				}
				return "The last backup has no good copy of " + listOf(lacks) + "."
			case BackupUntested:
				return "The last backup was not tested, because the server had too little room or memory for the test."
			case BackupTestFailed:
				return "The last restore test of a backup failed."
			}
			return "The last backup did not work."
		},
		help: backupHelp,
		over: "The backups work again.",
	},
	Copy: {
		text: func(p Params, _ time.Time) string {
			switch p.Reason {
			case CopyFailed:
				return "The last copy of the backups to a place outside of this server did not work."
			case CopyNone:
				return "No copies of the backups leave this server by themselves, and none was downloaded for a week or more. If the server is lost, the newest backups are lost with it."
			}
			return "The newest backups have no copy outside of this server."
		},
		short: "the backups have no copy outside of this server",
		help:  "What to do: open the page Backup and restore. If this server is lost, only a copy somewhere else is left.",
		over:  "The newest backup has a copy outside of this server again.",
	},
	CertificateEnds: {
		text: func(p Params, now time.Time) string {
			if p.At != nil && !p.At.After(now) {
				return "The certificate of the databases has run out. Programs that check it refuse to connect."
			}
			return "The certificate of the databases runs out in " + things(p.Count, "day") + ", and no newer one is in use. Programs that check it then refuse to connect."
		},
		short: "the databases still use an old certificate",
		help:  domainHelp,
		over:  "The certificate of the databases is in order again.",
		because: map[string]words{
			reasonOtherName: {
				short: "the databases show a wrong certificate",
				text:  says("The databases show a certificate that is not made for your domain. Programs that check it cannot connect."),
				help:  domainHelp,
			},
			reasonNoTLS: {
				short: "the databases do not encrypt connections",
				text:  says("The databases do not encrypt connections. Programs that ask for encryption cannot connect."),
				help:  domainHelp,
			},
		},
	},
	DomainToken: {
		short: "Cloudflare refuses the token",
		text:  says("Cloudflare does not take the token any more, so the certificate of the databases will not be renewed."),
		help:  "What to do: open the page Domain & Network and choose Replace the token.",
		over:  "Cloudflare takes the token again.",
	},
	ConsoleOpen: {
		short: "everybody can reach the sign-in page",
		text:  says("Everybody can reach the sign-in page of the console. No other sign-in is in front of it."),
		help:  domainHelp,
		over:  "Not everybody can reach the sign-in page of the console any more.",
	},
	RestartNeeded: {
		short: "the server needs a restart",
		text:  says("Updates are installed that work only after a restart of the server."),
		help:  "What to do: choose a quiet hour and restart the server on the page Updates and clean-up. It is away for a minute or two.",
		over:  "The server has restarted, and the updates are in use.",
	},
	UpdatesWait: {
		short: "updates are waiting",
		text: func(p Params, _ time.Time) string {
			// These need not be the ones of two weeks ago, so since when stands beside it (when).
			switch {
			case p.Count == 1 && p.Security > 0:
				return "1 security update is waiting."
			case p.Count == 1:
				return "1 update is waiting."
			case p.Security > 0:
				return strconv.Itoa(p.Count) + " updates are waiting, " + strconv.Itoa(p.Security) + " of them for security."
			}
			return strconv.Itoa(p.Count) + " updates are waiting."
		},
		help: "What to do: install them on the page Updates and clean-up.",
		over: "The updates are installed.",
	},
	PgAdminDown: {
		short: "pgAdmin does not answer",
		text:  says("pgAdmin does not answer. The databases are not affected."),
		help:  "What to do: the page Logs says why it stopped. To restart it, sign in to the server as root and run: docker restart redgres-pgadmin",
		over:  "pgAdmin answers again.",
	},
	RedisInsightDown: {
		short: "Redis Insight does not answer",
		text:  says("Redis Insight does not answer. Redis itself is not affected."),
		help:  "What to do: the page Logs says why it stopped. To restart it, sign in to the server as root and run: docker restart redgres-redisinsight",
		over:  "Redis Insight answers again.",
	},
	MessagesFail: {
		short: "messages do not arrive",
		text: func(p Params, _ time.Time) string {
			if len(p.Ways) == 1 && p.Ways[0] == "life" {
				return "The watch service does not get the sign of life."
			}
			return "Messages about this server do not arrive everywhere."
		},
		help: "What to do: open Settings, Alerts. It says what went wrong, and there is a test for each way.",
		over: "Messages arrive again.",
		because: map[string]words{SettingsLost: {
			short: "nobody is told anything",
			text:  says("The file with the settings of the alerts is damaged, so nobody is told anything."),
			help:  "What to do: open Settings, Alerts, and set them up again.",
		}},
	},
	PasswordKnown: {
		short: "somebody has your password",
		text:  says("Somebody typed your right password and did not get past the code."),
		help:  "What to do: if it was not you, change your password at once, in Settings. The page Audit shows the address.",
		over:  "Nobody was stopped at the code for a day.",
	},
	SignInsRefused: {
		short: "many refused sign-ins",
		text: func(p Params, _ time.Time) string {
			return strconv.Itoa(p.Count) + " sign-ins to the console were refused within one hour."
		},
		help: "What to do: if it was not you, somebody is guessing the password. The page Audit shows the addresses. A long password and Cloudflare Access keep them out.",
		over: "For a day, fewer than ten sign-ins an hour were refused. The page Audit shows whether somebody still tries.",
	},
	BackupOutside: {
		short: "databases that are not in the file for a new server",
		text: func(p Params, _ time.Time) string {
			if p.Count == 1 {
				return "1 database that somebody made by hand is not in the file for a new server."
			}
			return strconv.Itoa(p.Count) + " databases that somebody made by hand are not in the file for a new server."
		},
		help: "What to do: the page Backup and restore names them, and says how to hand them over to Redgres.",
		over: "The file for a new server has every database again.",
	},
	NewAddress: {
		short: "a sign-in from a new address",
		text: func(p Params, _ time.Time) string {
			last := " not seen in the last " + things(p.Days, "day") + "."
			if p.Count > 1 {
				return "Somebody signed in to the console from " + p.Address + " and " + counted(p.Count-1, "other address", "other addresses") + ", which were" + last
			}
			return "Somebody signed in to the console from " + p.Address + ", which was" + last
		},
		help: "If it was you, there is nothing to do. If not, change your password at once, in Settings.",
	},
}

// diskText names what is on the disk, because that says what stops when it is full.
func diskText(p Params, _ time.Time) string {
	holds := strings.Join(p.Holds, " ")
	which, what := "the disk of the system", "When it is full, programs on the server fail."
	switch {
	case strings.Contains(holds, HoldsDatabases) && strings.Contains(holds, HoldsBackups):
		which, what = "the disk with the databases and the backups", "PostgreSQL stops when its disk is full."
	case strings.Contains(holds, HoldsDatabases):
		which, what = "the disk with the databases", "PostgreSQL stops when its disk is full."
	case strings.Contains(holds, HoldsBackups):
		which, what = "the disk with the backups", "When it is full, no new backup can be made."
	}
	share := "Only " + strconv.Itoa(p.Percent) + "%"
	if p.Percent < 1 {
		share = "Less than 1%"
	}
	return share + " of " + which + " is free, " + size(p.Bytes) + ". " + what
}

// size is a number of bytes as the console shows it.
func size(bytes int64) string {
	units := []string{"B", "KB", "MB", "GB", "TB", "PB"}
	value, unit := float64(bytes), 0
	for value >= 1024 && unit < len(units)-1 {
		value /= 1024
		unit++
	}
	return strings.TrimSuffix(strconv.FormatFloat(value, 'f', 1, 64), ".0") + " " + units[unit]
}

// span is "3 hours" or "9 days".
func span(d time.Duration) string {
	if hours := int(d / time.Hour); hours < 48 {
		return things(max(hours, 1), "hour")
	}
	return things(int(d/day), "day")
}

func wordsFor(f Finding) words {
	one := wordsOf[f.ID]
	if own, has := one.because[f.Params.Reason]; has {
		return own
	}
	return one
}

// Sentence says what is wrong.
func Sentence(f Finding, now time.Time) string {
	if one := wordsFor(f); one.text != nil {
		return one.text(f.Params, now)
	}
	return "Something needs a look."
}

func titleOf(f Finding) string {
	if own := wordsFor(f).short; own != "" {
		return own
	}
	return short(f)
}

func short(f Finding) string {
	if one := wordsOf[f.ID]; one.short != "" {
		return one.short
	}
	switch f.Params.Reason {
	case BackupNone:
		return "there is no backup yet"
	case BackupLate:
		return "there is no new backup"
	case BackupIncomplete:
		return "the last backup is not complete"
	case BackupFailed:
		return "the last backup did not work"
	case BackupTestFailed:
		return "the last restore test failed"
	case BackupUntested:
		return "the last backup was not tested"
	}
	return "something needs a look"
}
