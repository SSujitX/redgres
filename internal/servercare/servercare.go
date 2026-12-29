// Package servercare is what the console and the root job that looks after this
// server say to each other (ADR-020): updates, clean-up and restarts, and the
// extensions of PostgreSQL (ADR-028). The console writes a request, the job writes
// what it found and what it did.
package servercare

import (
	"errors"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/SSujitX/redgres/internal/pgextensions"
)

const (
	// RequestFile belongs to the console, everything in Dir to root.
	RequestFile = "/var/lib/redgres/server-care.request"
	Dir         = "/var/lib/redgres-care"
	StateFile   = Dir + "/state.json"
	RunFile     = Dir + "/run.json"
	OutputFile  = Dir + "/run.log"

	// RequestLife is short, so that a request that was left behind does not
	// restart the server when the job starts again.
	RequestLife = 2 * time.Minute

	// MaxRequest is how long the request may be, in bytes. An update of an extension
	// names MaxTargets databases, each with up to maxDatabaseName bytes, and JSON writes
	// some characters with six.
	MaxRequest = 48 << 10

	// maxDatabaseName is how long a name can be in PostgreSQL, in bytes.
	maxDatabaseName = 63

	// MaxPackages and MaxItems are how many names a list holds. The counts beside
	// the lists are complete.
	MaxPackages = 500
	MaxItems    = 100

	// MemoryPause is how long the memory has to wait after it was freed. Whoever
	// takes over the console could otherwise keep the databases slow: they read from
	// the disk until the copies are back in memory.
	MemoryPause = 10 * time.Minute

	// RedisName is the name of Redis in the lists of packages. No package of apt or dnf
	// is called this: there it would be redis or redis-server.
	RedisName = "Redis"
)

// Action is all the job can do. It takes no command and no package name.
type Action string

const (
	Check   Action = "check"   // look for updates and for what can go
	Update  Action = "update"  // install the updates of the system and of Redis that the last look found
	Clean   Action = "clean"   // remove what the last look found unused
	Restart Action = "restart" // restart one service
	Reboot  Action = "reboot"  // restart the server
	Upgrade Action = "upgrade" // install the newest release of Redgres

	// The extensions of PostgreSQL (ADR-028). Each names one of pgextensions.All.
	ExtensionInstall Action = "extension-install" // install its packages, as the last look found them
	ExtensionOn      Action = "extension-on"      // turn it on in one project database
	ExtensionOff     Action = "extension-off"     // turn it off there, when nothing uses it
	ExtensionLoad    Action = "extension-load"    // let PostgreSQL load its library at the start, and restart PostgreSQL
	ExtensionUpdate  Action = "extension-update"  // give it the installed version in project databases that have an older one
)

// ExtensionActions are the five of ADR-028.
var ExtensionActions = []Action{ExtensionInstall, ExtensionOn, ExtensionOff, ExtensionLoad, ExtensionUpdate}

// MaxTargets is how many databases one extension-update names. A request stays small
// enough for the job to read, and the record of the run for the console.
const MaxTargets = 100

// Scope is which updates are meant.
type Scope string

const (
	SecurityOnly Scope = "security"
	AllUpdates   Scope = "all"
)

// Part is something that can be cleaned up.
type Part string

const (
	PartDownloads Part = "downloads" // packages that were downloaded and installed long ago
	PartPackages  Part = "packages"  // packages that nothing needs any more, old kernels too
	PartImages    Part = "images"    // old images of Redis, pgAdmin and Redis Insight
	PartCrashes   Part = "crashes"   // reports of programs that crashed
	PartMemory    Part = "memory"    // copies of files that the kernel keeps in memory
)

// Service is something that can be restarted on its own.
type Service string

const (
	ServicePostgreSQL Service = "postgresql"
	ServicePgBouncer  Service = "pgbouncer"
	ServiceRedis      Service = "redis"
	ServiceTunnel     Service = "tunnel"
	ServiceRedgres    Service = "redgres"
)

var (
	Parts    = []Part{PartDownloads, PartPackages, PartImages, PartCrashes, PartMemory}
	Services = []Service{ServicePostgreSQL, ServicePgBouncer, ServiceRedis, ServiceTunnel, ServiceRedgres}
)

// Why a run failed. The console has a sentence for each.
const (
	FailedInvalid     = "invalid_request"
	FailedBusy        = "packages_busy"   // another program installs packages right now
	FailedChanged     = "changed"         // not what the owner saw any more; the state is new
	FailedOffline     = "offline"         // the package servers, Docker Hub or GitHub do not answer
	FailedNoSpace     = "no_space"        // not enough room on the disk
	FailedPackages    = "packages_failed" // apt or dnf reported an error
	FailedService     = "service_failed"  // a service did not come back
	FailedRedisData   = "redis_data"      // Redis ends at every start, because it cannot read its data
	FailedRedis       = "redis_failed"    // Redis runs with the version from before
	FailedRedisDown   = "redis_down"      // neither the new version of Redis nor the one from before works
	FailedRedisBusy   = "redis_busy"      // a backup or a restore needed Redis as it is
	FailedUpgrade     = "upgrade_failed"  // the release was not installed; the old one runs
	FailedTooSoon     = "too_soon"        // the server started, or the memory was freed, a moment ago
	FailedRestore     = "restore_running" // a backup is being brought back right now
	FailedInterrupted = "interrupted"     // the job was killed or the server went down
	FailedUnsupported = "not_supported"   // no apt or dnf, no systemd, or no such service here
	FailedInternal    = "internal"

	// Extensions of PostgreSQL. After each of them everything is as it was before.
	FailedNotInstalled     = "not_installed"     // the files of the extension are not on this server
	FailedNotLoaded        = "not_loaded"        // PostgreSQL has to load its library at the start first
	FailedInUse            = "in_use"            // something in the database still needs the extension
	FailedOwnFunctions     = "own_functions"     // the database has functions or types of its own where the extension goes, and the administrator could run them
	FailedDatabaseBusy     = "database_busy"     // the database did not let go of a lock in time
	FailedDatabase         = "database_refused"  // PostgreSQL refused it; the output says why
	FailedPostgres         = "postgres_down"     // PostgreSQL does not answer
	FailedPreloadElsewhere = "preload_elsewhere" // somebody set shared_preload_libraries by hand, and the job leaves that alone
	FailedPreloadRefused   = "preload_refused"   // the settings of PostgreSQL do not allow it as they are; nothing was changed or restarted
	FailedPreload          = "preload_failed"    // PostgreSQL did not start with the library; it runs again as before
	FailedBackupRunning    = "backup_running"    // a backup ran for longer than a restart waits, also one of a service or the server
	FailedRestartFirst     = "restart_first"     // PostgreSQL still runs the version from before its own update
	FailedNoPath           = "no_update_path"    // the extension brings no script that leads from the old version to the new one
	FailedStillUsed        = "still_used"        // something in the database uses a part that the new version replaces
	FailedSome             = "some_databases"    // an update did not work in every database; Run.Refused says where and why
)

// Request asks for one action. Only the fields of that action may be set.
type Request struct {
	ID        string    `json:"id"`
	At        time.Time `json:"at"`
	Action    Action    `json:"action"`
	Plan      string    `json:"plan,omitempty"`      // update and clean: State.Plan that the owner saw
	Scope     Scope     `json:"scope,omitempty"`     // update
	Databases bool      `json:"databases,omitempty"` // update: also what restarts PostgreSQL, PgBouncer or Redis
	Parts     []Part    `json:"parts,omitempty"`     // clean
	Service   Service   `json:"service,omitempty"`   // restart
	// Version is the one that the owner saw: State.Release.Latest for an upgrade, and for
	// extension-update what PostgreSQL offers of the extension.
	Version string `json:"version,omitempty"`
	// Extension is a name of pgextensions.All, for the actions on extensions.
	// extension-install also names in Plan the Extension.Plan that the owner saw.
	Extension string `json:"extension,omitempty"`
	// Database is the project database of extension-on and extension-off.
	Database string `json:"database,omitempty"`
	// Targets are the project databases of extension-update.
	Targets []string `json:"targets,omitempty"`
}

var (
	ErrInvalid = errors.New("the request is not one that the job knows")

	hexID   = regexp.MustCompile(`^[0-9a-f]{32}$`)
	version = regexp.MustCompile(`^[0-9]{1,6}\.[0-9]{1,6}\.[0-9]{1,6}$`)
	// extensionVersion is the shape of a version of an extension: 1.6, 0.8.1, 3.7.0rc1.
	// PostgreSQL would take any word there, and some extensions use one for a step on
	// the way, as ANY of PostGIS.
	extensionVersion = regexp.MustCompile(`^[0-9][0-9A-Za-z.]{0,30}$`)
)

// ValidDatabase says whether the job takes this as the name of a database. PostgreSQL
// allows nearly every character in one, and a database that was made by hand or came from
// another server can be called my-shop or shop.example.com. Console and job hand the name
// on as a value and never as a part of a text, so its shape protects nothing. Refused is
// what nobody could read on the page, and what looks like an address: that can hold a
// password, and the audit log does not take it. The job still asks PostgreSQL whether there
// is such a database and whose it is.
func ValidDatabase(name string) bool {
	return name != "" && len(name) <= maxDatabaseName && utf8.ValidString(name) && !strings.Contains(name, "://") &&
		!strings.ContainsFunc(name, func(r rune) bool { return !unicode.IsPrint(r) })
}

// Validate refuses whatever does not belong to the action. Console and job both
// call it.
func (r Request) Validate() error {
	if !hexID.MatchString(r.ID) || r.At.IsZero() {
		return ErrInvalid
	}
	// What is left when the fields of the action are taken away must be empty.
	rest := r
	rest.ID, rest.At, rest.Action = "", time.Time{}, ""
	ok := false
	switch r.Action {
	case Check, Reboot:
		ok = true
	case Update:
		ok = hexID.MatchString(r.Plan) && (r.Scope == SecurityOnly || r.Scope == AllUpdates)
		rest.Plan, rest.Scope, rest.Databases = "", "", false
	case Clean:
		ok = hexID.MatchString(r.Plan) && len(r.Parts) > 0 && len(r.Parts) <= len(Parts)
		for i, part := range r.Parts {
			ok = ok && slices.Contains(Parts, part) && !slices.Contains(r.Parts[:i], part)
		}
		rest.Plan, rest.Parts = "", nil
	case Restart:
		ok = slices.Contains(Services, r.Service)
		rest.Service = ""
	case Upgrade:
		ok = version.MatchString(r.Version)
		rest.Version = ""
	case ExtensionInstall:
		extension, listed := pgextensions.Find(r.Extension)
		ok = listed && !extension.Bundled() && hexID.MatchString(r.Plan)
		rest.Extension, rest.Plan = "", ""
	case ExtensionOn, ExtensionOff:
		_, listed := pgextensions.Find(r.Extension)
		ok = listed && ValidDatabase(r.Database)
		rest.Extension, rest.Database = "", ""
	case ExtensionLoad:
		extension, listed := pgextensions.Find(r.Extension)
		ok = listed && extension.Preload != ""
		rest.Extension = ""
	case ExtensionUpdate:
		_, listed := pgextensions.Find(r.Extension)
		ok = listed && extensionVersion.MatchString(r.Version) && len(r.Targets) > 0 && len(r.Targets) <= MaxTargets
		for i, database := range r.Targets {
			ok = ok && ValidDatabase(database) && !slices.Contains(r.Targets[:i], database)
		}
		rest.Extension, rest.Version, rest.Targets = "", "", nil
	}
	if !ok || rest.Plan != "" || rest.Scope != "" || rest.Databases || rest.Parts != nil || rest.Service != "" || rest.Version != "" ||
		rest.Extension != "" || rest.Database != "" || rest.Targets != nil {
		return ErrInvalid
	}
	return nil
}

// State is what the last look at the server found.
type State struct {
	At time.Time `json:"at"`
	// By is the version of Redgres whose job looked. An upgrade on the page is still the
	// work of the job from before, and that one does not know the newer image of Redis.
	By string `json:"by,omitempty"`
	// Outdated is what the console makes of By: a look would find more.
	Outdated bool `json:"outdated,omitempty"`
	// Failed is a Failed constant when the look did not end; the rest is then from
	// the look before.
	Failed string `json:"failed,omitempty"`
	// Plan changes with every package, version or thing to clean below. An update
	// or a clean-up names the plan the owner agreed to.
	Plan string `json:"plan"`

	Packages      []Package `json:"packages"` // cut at MaxPackages
	PackageCount  int       `json:"package_count"`
	SecurityCount int       `json:"security_count"`
	// HeldBack are packages that could only be updated by removing others, or that
	// somebody holds. The job never touches them. RedisName is there when the installer
	// did not make the container of Redis as it is, and with RedisUsers.
	HeldBack []string `json:"held_back"`
	// RedisUsers says that Redis keeps its users only in memory, as before release 1.3.0.
	// Its patch waits until the owner has put them into a file with the installer.
	RedisUsers bool `json:"redis_users_in_memory,omitempty"`
	// RedisUnknown says that this server has a Redis of the installer that did not answer
	// or does not run, so nobody knows whether it needs an update.
	RedisUnknown bool `json:"redis_unknown,omitempty"`
	// Automatic says whether the system installs security updates by itself.
	Automatic bool `json:"automatic"`

	// RebootFor names the packages that wait for a restart of the server.
	RebootNeeded bool     `json:"reboot_needed"`
	RebootFor    []string `json:"reboot_for"`
	// RestartNeeded are services that still run the version from before an update.
	RestartNeeded []Service `json:"restart_needed"`
	// SettingsWait says that PostgreSQL has settings that it only takes at its next start.
	SettingsWait bool `json:"settings_wait,omitempty"`
	// Services are the ones that this server has.
	Services []Service `json:"services"`

	// Clean has one entry for every part, also when it is empty. The memory is the
	// only one that is not on the disk, and never part of what has to stay the same.
	Clean   []Unused `json:"clean"`
	Release Release  `json:"release"`

	// PostgresMajor is the version of the PostgreSQL that the installer set up, and 0
	// where it did not: then the job does nothing about extensions.
	PostgresMajor int `json:"postgres_major,omitempty"`
	// Extensions has one entry for each of pgextensions.All, in that order, when
	// PostgresMajor is set.
	Extensions []Extension `json:"extensions"`
	// Preload says who set shared_preload_libraries: a Preload constant.
	Preload string `json:"preload,omitempty"`
}

// Extension is what a look found about one extension of the fixed list. One that is not
// installed and has neither a Plan nor a Why is one about which the package manager
// could not be asked, or gave no answer: nothing is known about it.
type Extension struct {
	Name string `json:"name"`
	// Installed says that its files are on this server.
	Installed bool `json:"installed"`
	// Package is the first package that an installation asks for, and Version the
	// version of it that would be installed. Both are empty when it is installed, when
	// it comes with PostgreSQL, and when Why says why not.
	Package string `json:"package,omitempty"`
	Version string `json:"version,omitempty"`
	// Count is how many packages the installation brings in all, and Bytes what it
	// downloads; 0 when the package manager does not say.
	Count int   `json:"count,omitempty"`
	Bytes int64 `json:"bytes,omitempty"`
	// Plan changes with every package or version of that installation.
	// extension-install names the plan that the owner agreed to.
	Plan string `json:"plan,omitempty"`
	// Why is a Why constant when it is not installed and cannot be from here.
	Why string `json:"why,omitempty"`
	// Loaded says that the running PostgreSQL loaded the library it needs at its
	// start. It is false for an extension that needs none.
	Loaded bool `json:"loaded,omitempty"`
}

const (
	// WhySources: the package sources of this server do not offer it, or not
	// everything it needs. The job turns no source on.
	WhySources = "sources"
	// WhyUpdate: installing it would also change packages that are here or restart a
	// service, mostly because it needs a newer PostgreSQL than the one installed. The
	// updates bring that, with the restart that belongs to it.
	WhyUpdate = "update"

	PreloadFree      = "free"      // nobody set shared_preload_libraries
	PreloadOurs      = "redgres"   // only the file of the job does
	PreloadElsewhere = "elsewhere" // another file or ALTER SYSTEM does; the job leaves it alone
	PreloadUnknown   = "unknown"   // PostgreSQL did not answer
)

type Package struct {
	Name     string `json:"name"`
	From     string `json:"from"` // empty for a package that comes along with another
	To       string `json:"to"`
	Security bool   `json:"security"`
	// Restarts names the services that go down while this package is installed.
	Restarts []Service `json:"restarts,omitempty"`
	// Image tells the container of Redis from the packages: its update is an image, and no
	// package manager may ever get it.
	Image bool `json:"image,omitempty"`
}

// Unused is what one part of a clean-up would remove.
type Unused struct {
	Part  Part     `json:"part"`
	Bytes int64    `json:"bytes"`
	Count int      `json:"count"`
	Items []string `json:"items"` // cut at MaxItems
	// After is until when this part has to wait. Only the memory ever has to, for
	// MemoryPause. The job keeps to that by its own note, whatever stands here.
	After *time.Time `json:"after,omitempty"`
	// WaitSeconds is what the console makes of After, because the clock of a browser
	// can be wrong.
	WaitSeconds int `json:"wait_seconds,omitempty"`
}

// Run is the last action, or the one under way.
type Run struct {
	Request
	StartedAt time.Time `json:"started_at"`
	// EndedAt is missing while the action runs.
	EndedAt *time.Time `json:"ended_at,omitempty"`
	Failed  string     `json:"failed,omitempty"` // a Failed constant; empty when it worked
	Step    string     `json:"step,omitempty"`   // what it does right now, one of the Step constants
	// BootID is the start of the server in which the action ran. A run without an
	// end from another start was cut off, except a reboot, which then worked.
	BootID string `json:"boot_id"`

	Updated int   `json:"updated,omitempty"` // packages installed, and Redis
	Removed int   `json:"removed,omitempty"` // things removed
	Freed   int64 `json:"freed,omitempty"`   // bytes on the disk
	// FreedMemory is what a clean-up of the memory gave back, in bytes.
	FreedMemory int64 `json:"freed_memory,omitempty"`
	// LeftOut are the parts that were asked for and still had to wait.
	LeftOut []Part `json:"left_out,omitempty"`

	// Done and Total count the work of extension-install: every package is one part
	// when it is downloaded and one more when it is installed. For extension-update
	// they count databases. Total is 0 until the job knows it.
	Done  int `json:"done,omitempty"`
	Total int `json:"total,omitempty"`
	// Refused are the databases of extension-update that keep the version they had.
	Refused []Refused `json:"refused,omitempty"`
}

// Refused is a database in which an update did not work. Nothing in it was changed.
type Refused struct {
	Database string `json:"database"`
	Failed   string `json:"failed"` // a Failed constant
}

const (
	StepWaiting     = "waiting" // for another program that installs packages
	StepLooking     = "looking" // refreshing the lists
	StepDownloading = "downloading"
	StepInstalling  = "installing"
	StepBackup      = "backup" // waiting for a backup, which needs PostgreSQL and Redis as they are
	StepRemoving    = "removing"
	StepRestarting  = "restarting"
	StepChecking    = "checking" // whether everything answers again
	StepDatabase    = "database" // changing one database
)
