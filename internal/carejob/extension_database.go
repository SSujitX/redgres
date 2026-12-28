package carejob

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/SSujitX/redgres/internal/pgextensions"
	"github.com/SSujitX/redgres/internal/servercare"
)

// notProjects are never the database of a project, whoever owns them (ADR-028,
// point 7). template1 above all: what is turned on there comes with every later
// database.
var notProjects = []string{"postgres", "template0", "template1", "database_console_vault"}

var (
	scratchName = regexp.MustCompile(`^redgres_ext_[0-9a-f]{16}$`)
	// libraryName is a library as the job writes it into the settings: a plain name
	// that PostgreSQL looks up in its own folder, never a path.
	libraryName = regexp.MustCompile(`^[a-z][a-z0-9_]{0,62}$`)
)

// The scripts are all that the administrator ever runs in a project database:
// statements about one extension and a schema for it, locks on and reads of the
// catalogue. Nothing in them reads a table or a view of the project or calls one
// of its functions, and none has CASCADE. Names come in as variables of psql.
const (
	// aboutTheDatabase is a part of the two questions to a project database. The owner
	// of a database that vanished counts as an administrator, so that such a database is
	// refused.
	aboutTheDatabase = `'database', (SELECT json_build_object('template', d.datistemplate, 'open', d.datallowconn AND d.datconnlimit <> -2, 'superuser', COALESCE(o.rolsuper, true))
   FROM pg_database d LEFT JOIN pg_roles o ON o.oid = d.datdba
   WHERE d.datname = current_database() AND d.datname = :'database')`

	// databaseQuestion only reads.
	databaseQuestion = `SELECT json_build_object(
 ` + aboutTheDatabase + `,
 'offered', (SELECT json_build_object('trusted', v.trusted, 'relocatable', v.relocatable, 'schema', v.schema IS NOT NULL, 'requires', COALESCE(v.requires, '{}')::text[])
   FROM pg_available_extensions x JOIN pg_available_extension_versions v ON v.name = x.name AND v.version = x.default_version
   WHERE x.name = :'extension'),
 'on', EXISTS (SELECT FROM pg_extension e WHERE e.extname = :'extension'),
 'holds', EXISTS (SELECT FROM pg_extension e
   JOIN pg_depend m ON m.refclassid = 'pg_extension'::regclass AND m.refobjid = e.oid AND m.deptype = 'e' AND m.classid = 'pg_class'::regclass
   JOIN pg_class c ON c.oid = m.objid LEFT JOIN pg_roles o ON o.oid = c.relowner
   WHERE e.extname = :'extension' AND o.rolsuper IS NOT TRUE),
 'loaded', current_setting('shared_preload_libraries'));
`

	// A lock that the project holds is waited for this long, and no longer.
	lockWait = "SET lock_timeout = '10s';\n"

	// PostgreSQL marks the extension as trusted: its script is written to be run in a
	// schema that others can write, and the project could make it itself.
	turnOnTrusted = lockWait + `CREATE EXTENSION :"extension" WITH SCHEMA public;
`

	// Any other script may call a function or an operator without naming its schema,
	// and PostgreSQL then also looks into the schema the extension goes to. So it runs
	// where only the administrator can write, and the finished extension is moved.
	turnOnMoved = lockWait + `BEGIN;
CREATE SCHEMA :"scratch" AUTHORIZATION postgres;
CREATE EXTENSION :"extension" WITH SCHEMA :"scratch";
ALTER EXTENSION :"extension" SET SCHEMA public;
DROP SCHEMA :"scratch";
COMMIT;
`

	// An extension that cannot be moved has to be made in public itself. That is done
	// only while public holds no function, procedure, aggregate or operator of a role
	// without the rights of an administrator: the script could call it. The same goes
	// for a domain and a range: name('text') is a conversion where a type has that name,
	// and it runs the checks of a domain, which can call any function of the project. The
	// locks keep the project from making one, moving one there or putting another schema
	// in the place of public while the script runs; they let everybody read and call
	// what there is.
	//
	// They do not keep out what a transaction made before and has not committed yet:
	// PostgreSQL holds its own locks on the catalogue only for the length of a
	// statement. Nobody sees such a function, and it is there as soon as that
	// transaction ends. So nothing is made while another transaction of this database
	// has written something. That is asked ahead of the functions and in a statement of
	// its own, so that what has ended by then is seen by the next one. That holds with
	// this isolation level alone, and the owner of the database chooses the usual one.
	//
	// Whatever psql makes of an answer that is not yes ends without the extension.
	turnOnInPlace = lockWait + `\set place public
BEGIN ISOLATION LEVEL READ COMMITTED;
LOCK TABLE pg_catalog.pg_namespace, pg_catalog.pg_type, pg_catalog.pg_proc, pg_catalog.pg_operator IN SHARE ROW EXCLUSIVE MODE;
` + noWriters + noOwnCode + `CREATE EXTENSION :"extension" WITH SCHEMA public;
COMMIT;
\echo ` + madeInPlace + `
\else
ROLLBACK;
\echo ` + ownFunctions + `
\endif
\else
ROLLBACK;
\echo ` + openWriters + `
\endif
`

	// noWriters begins a block that runs only while no other transaction of this database
	// has written something.
	noWriters = `SELECT NOT EXISTS (SELECT FROM pg_stat_activity a WHERE a.datname = current_database() AND a.pid <> pg_backend_pid() AND a.backend_xid IS NOT NULL)
 AND NOT EXISTS (SELECT FROM pg_prepared_xacts x WHERE x.database = current_database()) AS quiet \gset
\if :quiet
`

	// noOwnCode begins a block that runs only when the schema :place holds nothing of the
	// project that a script could call.
	noOwnCode = `SELECT NOT EXISTS (SELECT FROM pg_proc p JOIN pg_namespace n ON n.oid = p.pronamespace LEFT JOIN pg_roles r ON r.oid = p.proowner
   WHERE n.nspname = :'place' AND r.rolsuper IS NOT TRUE)
 AND NOT EXISTS (SELECT FROM pg_operator o JOIN pg_namespace n ON n.oid = o.oprnamespace LEFT JOIN pg_roles r ON r.oid = o.oprowner
   WHERE n.nspname = :'place' AND r.rolsuper IS NOT TRUE)
 AND NOT EXISTS (SELECT FROM pg_type t JOIN pg_namespace n ON n.oid = t.typnamespace LEFT JOIN pg_roles r ON r.oid = t.typowner
   WHERE n.nspname = :'place' AND t.typtype IN ('d', 'r', 'm') AND r.rolsuper IS NOT TRUE) AS free \gset
\if :free
`
	madeInPlace  = "made"
	ownFunctions = "own_functions"
	openWriters  = "open_writers"
	// inPlaceTries is how often that is tried while other transactions write. Most of
	// them end within milliseconds.
	inPlaceTries = 20

	// Without CASCADE: when a column, an index, a view or a function still needs the
	// extension, PostgreSQL refuses and says which.
	turnOff = lockWait + `BEGIN;
DROP EXTENSION :"extension";
COMMIT;
`

	// readCounters lets the console read what pg_stat_statements counts, for the page
	// Activity (ADR-035). The counters are of the whole server, and the console only looks
	// for them here: in the database of a project, its owner could put a function of his
	// own in the place of this one. deploy/lib/platform.sh has the same for an update.
	readCounters = lockWait + `BEGIN;
SELECT NOT EXISTS (SELECT FROM pg_extension WHERE extname = 'pg_stat_statements') AS missing \gset
\if :missing
CREATE SCHEMA IF NOT EXISTS redgres_stats AUTHORIZATION postgres;
REVOKE ALL ON SCHEMA redgres_stats FROM PUBLIC;
CREATE EXTENSION pg_stat_statements WITH SCHEMA redgres_stats;
\endif
SELECT format('GRANT USAGE ON SCHEMA %I TO redgres_admin', n.nspname)
 FROM pg_extension e JOIN pg_namespace n ON n.oid = e.extnamespace WHERE e.extname = 'pg_stat_statements' \gexec
COMMIT;
`

	// preloadQuestion asks what the running PostgreSQL loaded at its start, where that
	// came from, which files set it now, and how many lines of the settings PostgreSQL
	// cannot use as they are. The line of the job itself is left out of that number: until
	// the restart PostgreSQL reports it as one that could not be applied. So are the two
	// numbers that an update of Redgres left for the next restart, as it wrote them
	// (deploy/lib/limits.sh, ADR-033). A number that the owner wrote there counts.
	preloadQuestion = `SELECT json_build_object(
 'running', current_setting('shared_preload_libraries'),
 'source', (SELECT s.source FROM pg_settings s WHERE s.name = 'shared_preload_libraries'),
 'rows', (SELECT COALESCE(json_agg(json_build_object('file', f.sourcefile, 'setting', f.setting) ORDER BY f.seqno), '[]')
   FROM pg_file_settings f WHERE f.name = 'shared_preload_libraries'),
 'refused', (SELECT count(*) FROM pg_file_settings f
   WHERE f.error IS NOT NULL AND (f.name IS DISTINCT FROM 'shared_preload_libraries' OR f.sourcefile IS DISTINCT FROM :'file')
     AND NOT COALESCE(f.sourcefile = :'limits' AND (f.name, f.setting) IN (('max_connections', '200'), ('reserved_connections', '10')), false)));
`

	// waitingQuestion asks whether a file has a setting that counts from the next restart.
	waitingQuestion = `SELECT EXISTS (SELECT FROM pg_settings WHERE pending_restart);
`
)

// listenFile is a setting that the installer wrote into the same folder. A new file
// beside it gets its owner and mode, so that PostgreSQL can read it.
const listenFile = "redgres-listen.conf"

// limitsFile has the numbers of connections that the installer or an update chose.
const limitsFile = "redgres-limits.conf"

// aDatabase is what PostgreSQL says about the database it was asked in. It is missing
// when there is none of that name.
type aDatabase struct {
	Template  bool `json:"template"`
	Open      bool `json:"open"`      // it takes connections
	Superuser bool `json:"superuser"` // its owner is an administrator of PostgreSQL
}

// project fails when the database is not one of a project: there is none of that
// name, it is a template, it takes no connections, or it belongs to an
// administrator of PostgreSQL (point 7).
func (d *aDatabase) project() error {
	if d == nil || d.Template || !d.Open || d.Superuser {
		return fail(servercare.FailedInvalid, errors.New("this is no database of a project"))
	}
	return nil
}

// anOffer is the version of an extension that PostgreSQL would turn on now. It is
// missing when the files of the extension are not on this server.
type anOffer struct {
	Version     string   `json:"version"` // only an update asks for it
	Trusted     bool     `json:"trusted"`
	Relocatable bool     `json:"relocatable"`
	Schema      bool     `json:"schema"` // its control file names the schema it has to be in
	Requires    []string `json:"requires"`
}

// alone fails for an extension that needs another one or a schema of its own. None on
// the list does. That would be one more thing made with all rights that nobody asked
// for.
func (o anOffer) alone() error {
	if o.Schema || slices.ContainsFunc(o.Requires, func(other string) bool { return other != "plpgsql" }) {
		return fail(servercare.FailedUnsupported, errors.New("the extension needs another extension or a schema of its own"))
	}
	return nil
}

// databaseFacts is what PostgreSQL says about one database and one extension.
type databaseFacts struct {
	Database *aDatabase `json:"database"`
	Offered  *anOffer   `json:"offered"`
	On       bool       `json:"on"`
	// Holds is a table, a view or a sequence of the project among the parts of the
	// extension. Only its owner can have put it there, with ALTER EXTENSION ... ADD.
	Holds  bool   `json:"holds"`
	Loaded string `json:"loaded"` // shared_preload_libraries of the running PostgreSQL
}

// way is how an extension is made or updated (ADR-028, point 8).
type way int

const (
	already   way = iota // it is as it should be, and nothing is done
	asTrusted            // where it stands, directly
	byMoving             // in a schema of its own, then moved to where it belongs
	inPlace              // where it stands, while the project has no function there
)

// answerOf reads what PostgreSQL answered to a question of this package.
func answerOf(out string, facts any) error {
	dec := json.NewDecoder(strings.NewReader(out))
	dec.DisallowUnknownFields()
	if err := dec.Decode(facts); err != nil {
		return errors.New("PostgreSQL answered in a way that the job does not know")
	}
	if _, more := dec.Token(); !errors.Is(more, io.EOF) {
		return errors.New("PostgreSQL answered more than it was asked")
	}
	return nil
}

// splitLibraries reads a value of shared_preload_libraries.
func splitLibraries(setting string) []string {
	var list []string
	for part := range strings.SplitSeq(setting, ",") {
		if name := strings.Trim(strings.TrimSpace(part), `"`); name != "" {
			list = append(list, name)
		}
	}
	return list
}

// on says how the extension is turned on, or why it is not. PostgreSQL itself
// said whether it is trusted and whether it can be moved; the list never does.
func (f databaseFacts) on(entry pgextensions.Extension) (way, error) {
	if err := f.Database.project(); err != nil {
		return already, err
	}
	offer := f.Offered
	switch {
	case offer == nil:
		return already, fail(servercare.FailedNotInstalled, errors.New("PostgreSQL does not offer the extension: its files are not on this server"))
	case f.On:
		return already, nil
	case entry.Preload != "" && !slices.Contains(splitLibraries(f.Loaded), entry.Preload):
		return already, fail(servercare.FailedNotLoaded, errors.New("PostgreSQL has not loaded the library of the extension at its start"))
	}
	if err := offer.alone(); err != nil {
		return already, err
	}
	switch {
	case offer.Trusted:
		return asTrusted, nil
	case offer.Relocatable:
		return byMoving, nil
	}
	return inPlace, nil
}

// aboutDatabase asks the database of the request about itself and about one
// extension.
func (j *Job) aboutDatabase(ctx context.Context, pg cluster, entry pgextensions.Extension) (databaseFacts, error) {
	var facts databaseFacts
	err := j.askDatabase(ctx, pg, entry, j.run.Database, databaseQuestion, &facts)
	return facts, err
}

// askDatabase asks one database one question of this package, which only reads. It
// refuses the databases that are never a project's before anything connects to them.
func (j *Job) askDatabase(ctx context.Context, pg cluster, entry pgextensions.Extension, database, question string, facts any) error {
	if j.pg == nil {
		return noPostgresHost()
	}
	// The console checked the names. The job does not take its word for it.
	if !servercare.DatabaseName.MatchString(database) || slices.Contains(notProjects, database) || !pgextensions.Name.MatchString(entry.Name) {
		return fail(servercare.FailedInvalid, errors.New("this is no database of a project"))
	}
	j.step(servercare.StepDatabase)
	out, err := j.psql(ctx, pg, database, askTime, question, "database="+database, "extension="+entry.Name)
	switch {
	case errors.Is(err, errNoAnswer) && j.ready(ctx, pg):
		// psql does not say why it could not connect, and what PostgreSQL says to that is
		// in the language of the server. But PostgreSQL answers, so it is this database: it
		// was deleted meanwhile, or it lets nobody in.
		return fail(servercare.FailedInvalid, errors.New("there is no such database, or it takes no connections"))
	case errors.Is(err, errSlow):
		return fail(servercare.FailedPostgres, err)
	case err != nil:
		return whyNot(err)
	}
	return fail(servercare.FailedInternal, answerOf(out, facts))
}

// scratchSchema is a name that nobody can have made beforehand.
func scratchSchema() (string, error) {
	random := make([]byte, 8)
	_, _ = rand.Read(random) // never fails
	name := "redgres_ext_" + hex.EncodeToString(random)
	if !scratchName.MatchString(name) {
		return "", fail(servercare.FailedInternal, errors.New("the name of the schema is not as it should be"))
	}
	return name, nil
}

// extensionOn turns an extension on in one project database (ADR-028, points 7
// and 8). It then belongs to postgres and stands in the schema public.
func (j *Job) extensionOn(ctx context.Context, pg cluster, entry pgextensions.Extension) error {
	facts, err := j.aboutDatabase(ctx, pg, entry)
	if err != nil {
		return err
	}
	how, err := facts.on(entry)
	if err != nil {
		return err
	}
	name, database := entry.Name, j.run.Database
	switch how {
	case already:
		fmt.Fprintf(j.out, "%s is on in the database %s already.\n", name, database)
		j.countersFor(ctx, pg, entry)
		return nil
	case asTrusted:
		fmt.Fprintf(j.out, "Turning %s on in the database %s. PostgreSQL trusts this extension, so it is made in the schema public.\n", name, database)
		_, err = j.psql(ctx, pg, database, changeTime, turnOnTrusted, "extension="+name)
	case byMoving:
		scratch, failed := scratchSchema()
		if failed != nil {
			return failed
		}
		fmt.Fprintf(j.out, "Turning %s on in the database %s, in four steps that count together or not at all:\n", name, database)
		fmt.Fprintln(j.out, "1. A schema is made that only the administrator of PostgreSQL can write.")
		fmt.Fprintf(j.out, "2. %s is made in that schema, where nothing of the project stands.\n", name)
		fmt.Fprintf(j.out, "3. %s is moved to the schema public.\n", name)
		fmt.Fprintln(j.out, "4. The schema of step 1 is removed.")
		_, err = j.psql(ctx, pg, database, changeTime, turnOnMoved, "extension="+name, "scratch="+scratch)
	case inPlace:
		fmt.Fprintf(j.out, "Turning %s on in the database %s. It can only be made in the schema public itself, and that is done only while the project has no function or operator of its own there.\n", name, database)
		var out string
		if out, err = j.inPlace(ctx, pg, database, turnOnInPlace, "extension="+name); err == nil {
			switch out {
			case madeInPlace:
			case ownFunctions:
				fmt.Fprintf(j.out, "The schema public of this database has functions or operators of its own. PostgreSQL could run them with all rights while it makes %s, so nothing was changed.\n", name)
				return fail(servercare.FailedOwnFunctions, errors.New("the database has functions or operators of its own in the schema public"))
			case openWriters:
				fmt.Fprintf(j.out, "Other transactions in this database write and have not ended. One of them could make a function that PostgreSQL then runs with all rights while it makes %s, so nothing was changed. pg_stat_activity shows them, and pg_prepared_xacts the prepared ones.\n", name)
				return fail(servercare.FailedDatabaseBusy, errors.New("other transactions of the database write and do not end"))
			default:
				return fail(servercare.FailedInternal, errors.New("psql did not say whether the extension was made"))
			}
		}
	}
	if err = whyNot(err); err != nil {
		return err
	}
	fmt.Fprintf(j.out, "%s is on.\n", name)
	j.countersFor(ctx, pg, entry)
	return nil
}

// countersFor makes the counters of pg_stat_statements readable for the page Activity.
// The extension of the project works without it, so a failure is only written down.
func (j *Job) countersFor(ctx context.Context, pg cluster, entry pgextensions.Extension) {
	if entry.Preload != "pg_stat_statements" {
		return
	}
	if _, err := j.psql(ctx, pg, adminDatabase, changeTime, readCounters); err != nil {
		fmt.Fprintln(j.out, "The page Activity cannot show the slowest queries yet: PostgreSQL did not turn pg_stat_statements on in its own database, postgres.")
	}
}

// inPlace runs the script that makes or updates an extension where it stands, and
// says what psql said. While other transactions of the database write, it tries
// again: each try holds its locks only for a moment, so that nobody waits for that.
func (j *Job) inPlace(ctx context.Context, pg cluster, database, script string, vars ...string) (string, error) {
	for try := 1; ; try++ {
		out, err := j.psql(ctx, pg, database, changeTime, script, vars...)
		out = strings.TrimSpace(out)
		if err != nil || out != openWriters || try == inPlaceTries {
			return out, err
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(j.poll):
		}
	}
}

// extensionOff turns it off there, when nothing uses it (point 9). What still
// needs it is named by PostgreSQL in the output of the run, and only there: it is a
// name of the project.
func (j *Job) extensionOff(ctx context.Context, pg cluster, entry pgextensions.Extension) error {
	facts, err := j.aboutDatabase(ctx, pg, entry)
	if err == nil {
		err = facts.Database.project()
	}
	if err != nil {
		return err
	}
	name, database := entry.Name, j.run.Database
	if !facts.On {
		fmt.Fprintf(j.out, "%s is off in the database %s already.\n", name, database)
		return nil
	}
	if facts.Holds {
		// PostgreSQL would delete it with its rows, also without CASCADE.
		fmt.Fprintf(j.out, "A table of the project was added to %s with ALTER EXTENSION. It would be deleted together with the extension, so nothing was changed. ALTER EXTENSION %s DROP TABLE takes it out first and keeps its rows.\n", name, name)
		return fail(servercare.FailedInUse, errors.New("a table of the project is a part of the extension"))
	}
	fmt.Fprintf(j.out, "Turning %s off in the database %s. Only the extension is removed: when something in the database still needs it, PostgreSQL refuses and nothing changes.\n", name, database)
	if _, err = j.psql(ctx, pg, database, changeTime, turnOff, "extension="+name); err != nil {
		return whyNot(err)
	}
	fmt.Fprintf(j.out, "%s is off.\n", name)
	return nil
}

// preloadFacts is what PostgreSQL says about shared_preload_libraries.
type preloadFacts struct {
	Running string `json:"running"`
	// Source is where the running value came from, in the words of pg_settings.
	Source string `json:"source"`
	// Rows are the lines of the files that set it now, the one that counts last.
	Rows []struct {
		File    string `json:"file"`
		Setting string `json:"setting"`
	} `json:"rows"`
	// Refused is how many other lines PostgreSQL cannot use as they are: with one of
	// them it may not start again.
	Refused int `json:"refused"`
}

// who says who set shared_preload_libraries: a servercare.Preload constant. ALTER
// SYSTEM shows as the file postgresql.auto.conf. A value from the command line of
// PostgreSQL stands in no file, and no file can change it.
func (f preloadFacts) who(file string) string {
	if f.Source != "default" && f.Source != "configuration file" {
		return servercare.PreloadElsewhere
	}
	for _, row := range f.Rows {
		if row.File != file {
			return servercare.PreloadElsewhere
		}
	}
	if len(f.Rows) > 0 {
		return servercare.PreloadOurs
	}
	return servercare.PreloadFree
}

// own is what the file of the job sets. It is false when that is not a list the
// job would write: somebody changed the file by hand.
func (f preloadFacts) own(file string) ([]string, bool) {
	setting := ""
	for _, row := range f.Rows {
		if row.File == file {
			setting = row.Setting
		}
	}
	var list []string
	if strings.TrimSpace(setting) == "" {
		return list, true
	}
	for part := range strings.SplitSeq(setting, ",") {
		name := strings.TrimSpace(part)
		if !libraryName.MatchString(name) {
			return nil, false
		}
		if !slices.Contains(list, name) {
			list = append(list, name)
		}
	}
	return list, true
}

// sets says that the file of the job is the one that counts, with exactly this
// list.
func (f preloadFacts) sets(file string, list []string) bool {
	if len(f.Rows) == 0 {
		return false
	}
	last := f.Rows[len(f.Rows)-1]
	return last.File == file && last.Setting == strings.Join(list, ",")
}

// confDir is where the settings of the cluster stand that Redgres wrote. The
// installer lays that out in the same way on all seven systems.
func confDir(pg cluster) string { return "/etc/postgresql/" + pg.version + "/" + pg.name + "/conf.d" }

func preloadFile(pg cluster) string { return confDir(pg) + "/" + pgextensions.PreloadFile }

// preloadText is the whole file. The names were checked, so none needs quotes of
// its own.
//
// pg_stat_statements keeps the text of what it counts, on the disk too. It takes the
// values out of a SELECT or an INSERT, but not the password out of a CREATE ROLE.
func preloadText(list []string) string {
	text := "# Redgres wrote this file. It names the libraries that PostgreSQL loads at its start. Do not change it by hand: Redgres stops when it finds something here that it did not write.\n" +
		"shared_preload_libraries = '" + strings.Join(list, ",") + "'\n"
	if slices.Contains(list, "pg_stat_statements") {
		text += "# Statements such as CREATE ROLE can hold a password, so their text is not kept.\npg_stat_statements.track_utility = off\n"
	}
	return text
}

// preload asks the database postgres about shared_preload_libraries.
func (j *Job) preload(ctx context.Context, pg cluster) (preloadFacts, error) {
	var facts preloadFacts
	out, err := j.psql(ctx, pg, adminDatabase, askTime, preloadQuestion, "file="+preloadFile(pg), "limits="+confDir(pg)+"/"+limitsFile)
	if err == nil {
		err = answerOf(out, &facts)
	}
	return facts, err
}

// settingsWait says that PostgreSQL has settings that it only takes at its next start.
func (j *Job) settingsWait(ctx context.Context) bool {
	pg, ours := j.cluster()
	if !ours {
		return false
	}
	out, err := j.psql(ctx, pg, adminDatabase, askTime, waitingQuestion)
	return err == nil && strings.TrimSpace(out) == "t"
}

// preloaded asks the running PostgreSQL which libraries it loaded at its start, and
// who set shared_preload_libraries: a servercare.Preload constant.
func (j *Job) preloaded(ctx context.Context, pg cluster) (who string, libraries []string) {
	facts, err := j.preload(ctx, pg)
	if err != nil {
		return servercare.PreloadUnknown, nil
	}
	return facts.who(preloadFile(pg)), facts.libraries()
}

// libraries are the ones that the running PostgreSQL loaded at its start.
func (f preloadFacts) libraries() []string { return splitLibraries(f.Running) }

// extensionLoad lets PostgreSQL load the library of an extension at its start, and
// restarts PostgreSQL with a way back (point 10).
func (j *Job) extensionLoad(ctx context.Context, boot Boot, pg cluster, entry pgextensions.Extension) error {
	library, file := entry.Preload, preloadFile(pg)
	switch {
	case j.pg == nil:
		return noPostgresHost()
	case !libraryName.MatchString(library):
		return fail(servercare.FailedInvalid, servercare.ErrInvalid)
	case !j.systemd():
		return fail(servercare.FailedUnsupported, errors.New("this server does not run systemd"))
	}
	facts, err := j.preload(ctx, pg)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return fail(servercare.FailedPostgres, err)
	}
	if slices.Contains(facts.libraries(), library) {
		// What the console read can be older than the last start of PostgreSQL.
		fmt.Fprintf(j.out, "PostgreSQL has loaded %s already.\n", library)
		j.countersFor(ctx, pg, entry)
		j.lookAgain(ctx, boot)
		return nil
	}
	kept, ours := facts.own(file)
	running := facts.libraries()
	// What PostgreSQL started with has to be a list of the job as well: the way back
	// may have to write it.
	ours = ours && !slices.ContainsFunc(running, func(name string) bool { return !libraryName.MatchString(name) })
	switch {
	case facts.who(file) == servercare.PreloadElsewhere:
		fmt.Fprintln(j.out, "shared_preload_libraries is set outside of the file of Redgres: in another file, with ALTER SYSTEM, or where PostgreSQL is started. Redgres leaves that alone, so nothing was changed.")
		return fail(servercare.FailedPreloadElsewhere, errors.New("shared_preload_libraries is set outside of the file of Redgres"))
	case !j.sys.Exists(entry.Library(j.sys.Family(), pg.major)):
		return fail(servercare.FailedNotInstalled, errors.New("the library is not on this server"))
	case !ours:
		fmt.Fprintf(j.out, "%s names something that Redgres did not write there. Nothing was changed.\n", file)
		return fail(servercare.FailedPreloadElsewhere, errors.New("the file of Redgres was changed by hand"))
	case facts.Refused > 0:
		// PostgreSQL does not say in a way that holds in every language whether such a
		// line only waits for a restart or is wrong. With a wrong one it would not start
		// again, and putting one file back would not help.
		fmt.Fprintf(j.out, "Lines of its settings that PostgreSQL cannot use as they are: %d. Each is wrong, or waits for a restart (see pg_file_settings). With a wrong line it would not start again, so nothing was changed. Restart PostgreSQL by itself first.\n", facts.Refused)
		return fail(servercare.FailedPreloadRefused, errors.New("the settings of PostgreSQL have lines that it cannot use as they are"))
	}
	if err := j.backupOver(ctx); err != nil {
		return err
	}

	// Once the file is written, a stop of the job must not leave a setting that nobody
	// tried, or PostgreSQL down.
	critical := context.WithoutCancel(ctx)
	before, err := j.pg.ReadSetting(file)
	absent := errors.Is(err, fs.ErrNotExist)
	if err != nil && !absent {
		return fail(servercare.FailedPreloadRefused, err)
	}
	neighbour := confDir(pg) + "/" + listenFile
	put := func(body []byte, none bool) error {
		if none {
			return j.pg.RemoveSetting(file)
		}
		return j.pg.WriteSetting(file, body, neighbour)
	}
	// Before the restart, the way back is the file as it was.
	back := func() error { return put(before, absent) }
	// After a start that failed, it is what PostgreSQL started with the last time:
	// that is known to work. The file can have named more than that before this run,
	// when a run was cut off ahead of its restart or somebody wrote a name into the
	// file since. Such a name was never tried, and can be why PostgreSQL does not
	// start.
	asItRan := back
	if !absent && !slices.Equal(kept, running) {
		asItRan = func() error { return put([]byte(preloadText(running)), len(running) == 0) }
	}
	// The run that was cut off can have written this very name.
	list := kept
	if !slices.Contains(list, library) {
		list = append(list, library)
	}
	// The last moment at which a stop of the job changes nothing.
	if err := ctx.Err(); err != nil {
		return err
	}
	fmt.Fprintf(j.out, "Writing %s, so that PostgreSQL loads this at its start: %s.\n", file, strings.Join(list, ", "))
	if err := j.pg.WriteSetting(file, []byte(preloadText(list)), neighbour); err != nil {
		return fail(servercare.FailedPreloadRefused, errors.Join(err, back()))
	}
	// PostgreSQL reads its files again for this question, and says what it would make
	// of them at a start.
	switch now, err := j.preload(critical, pg); {
	case err != nil:
		fmt.Fprintln(j.out, "PostgreSQL does not answer any more. The file is as it was before, and PostgreSQL was not restarted.")
		return fail(servercare.FailedPostgres, errors.Join(err, back()))
	case !now.sets(file, list) || now.Refused > 0:
		fmt.Fprintln(j.out, "PostgreSQL would not take this setting from the file, or would not start with it. The file is as it was before, and PostgreSQL was not restarted.")
		return fail(servercare.FailedPreloadRefused, errors.Join(errors.New("the file of Redgres is not the one that counts for PostgreSQL"), back()))
	}

	unit := j.sys.Family().PostgresUnit(pg.version, pg.name)
	started := j.restartPostgres(critical, unit)
	after, up := j.cameBack(critical, pg, started == nil)
	switch {
	case up && slices.Contains(after.libraries(), library):
		fmt.Fprintf(j.out, "PostgreSQL runs again and has loaded %s.\n", library)
		j.countersFor(critical, pg, entry)
		j.lookAgain(critical, boot)
		return nil
	case up:
		// It runs as before, so one more restart would change nothing.
		fmt.Fprintf(j.out, "PostgreSQL runs again, but without %s. The file is put back as it was.\n", library)
		undone := back()
		j.lookAgain(critical, boot)
		return fail(servercare.FailedPreload, errors.Join(errors.New("PostgreSQL started without the library"), undone))
	}
	fmt.Fprintf(j.out, "PostgreSQL did not start with %s. The file is put back to what PostgreSQL ran with before, and PostgreSQL is started again.\n", library)
	undone := asItRan()
	again := j.restartPostgres(critical, unit)
	_, up = j.cameBack(critical, pg, again == nil)
	j.lookAgain(critical, boot)
	if !up {
		fmt.Fprintln(j.out, "PostgreSQL does not run.")
		return fail(servercare.FailedService, errors.Join(errors.New("PostgreSQL does not run"), started, undone, again))
	}
	fmt.Fprintln(j.out, "PostgreSQL runs again as before.")
	return fail(servercare.FailedPreload, errors.Join(errors.New("PostgreSQL did not start with the library"), started, undone, again))
}

// backupOver waits for a backup that runs, before PostgreSQL, Redis or the server
// restarts: pg_dump ends with an error when PostgreSQL restarts under it. A restore
// that has begun meanwhile waits for this job, and the backup can wait for the
// restore, so the job gives way.
func (j *Job) backupOver(ctx context.Context) error {
	for start := time.Now(); j.properties(ctx, backupUnit)["ActiveState"] == "activating"; {
		if j.restoring(ctx) {
			return fail(servercare.FailedRestore, errors.New("a restore has begun"))
		}
		if time.Since(start) > j.patience {
			return fail(servercare.FailedBackupRunning, errors.New("a backup still runs"))
		}
		j.step(servercare.StepBackup)
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(2 * j.poll):
		}
	}
	return nil
}

// restartPostgres is not cut by a stop of the job: ctx is one that does not end
// with it.
func (j *Job) restartPostgres(ctx context.Context, unit string) error {
	j.step(servercare.StepRestarting)
	ctx, cancel := context.WithTimeout(ctx, restartTime)
	defer cancel()
	fmt.Fprintf(j.out, "$ systemctl restart %s\n", unit)
	said, err := j.pg.Restart(ctx, unit)
	j.say(said)
	return err
}

// cameBack waits until PostgreSQL answers after a restart, and returns what it
// loaded. When systemd said that the start failed, one look is enough: waiting
// would only keep the databases down for longer.
func (j *Job) cameBack(ctx context.Context, pg cluster, patient bool) (preloadFacts, bool) {
	j.step(servercare.StepChecking)
	for start := time.Now(); ; {
		if j.ready(ctx, pg) {
			if facts, err := j.preload(ctx, pg); err == nil {
				return facts, true
			}
		}
		if !patient || time.Since(start) > j.comeBack {
			return preloadFacts{}, false
		}
		select {
		case <-ctx.Done():
			return preloadFacts{}, false
		case <-time.After(2 * j.poll):
		}
	}
}
