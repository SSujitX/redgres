package carejob

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/SSujitX/redgres/internal/pgextensions"
	"github.com/SSujitX/redgres/internal/servercare"
)

// The scripts of an update (ADR-028, point 14). They follow the three ways of turning
// an extension on, for the same reason: the script that leads from one version to the
// next is a text of the extension that PostgreSQL runs with all rights.
//
// Each of them counts as a whole or not at all, and none has CASCADE.
const (
	// updateQuestion only reads. The way from one version to another is asked for only
	// where the files of the extension are here: PostgreSQL ends the question with an
	// error otherwise.
	updateQuestion = `SELECT json_build_object(
 ` + aboutTheDatabase + `,
 'offered', (SELECT json_build_object('version', v.version, 'trusted', v.trusted, 'relocatable', v.relocatable, 'schema', v.schema IS NOT NULL, 'requires', COALESCE(v.requires, '{}')::text[])
   FROM pg_available_extensions x JOIN pg_available_extension_versions v ON v.name = x.name AND v.version = x.default_version
   WHERE x.name = :'extension'),
 'on', (SELECT json_build_object('version', e.extversion, 'relocatable', e.extrelocatable) FROM pg_extension e WHERE e.extname = :'extension'),
 'path', EXISTS (SELECT FROM pg_extension e JOIN pg_available_extensions x ON x.name = e.extname CROSS JOIN LATERAL pg_extension_update_paths(x.name) u
   WHERE x.name = :'extension' AND u.source = e.extversion AND u.target = x.default_version AND u.path IS NOT NULL),
 'server', current_setting('server_version'));
`

	// PostgreSQL trusts the script in a schema that others can write.
	updateTrusted = lockWait + `ALTER EXTENSION :"extension" UPDATE TO :'version';
`

	// The extension is taken into a schema where only the administrator can write, gets
	// its new version there, and goes back to where it was. What the project added to the
	// extension comes along, so the schema is looked at before the script runs. A table
	// that came along is locked by now, and nobody can put a trigger on it any more.
	updateMoved = lockWait + `BEGIN ISOLATION LEVEL READ COMMITTED;
SELECT n.nspname AS home, :'scratch' AS place FROM pg_extension e JOIN pg_namespace n ON n.oid = e.extnamespace WHERE e.extname = :'extension' \gset
CREATE SCHEMA :"scratch" AUTHORIZATION postgres;
ALTER EXTENSION :"extension" SET SCHEMA :"scratch";
` + noOwnCode + noOwnTables + `ALTER EXTENSION :"extension" UPDATE TO :'version';
ALTER EXTENSION :"extension" SET SCHEMA :"home";
DROP SCHEMA :"scratch";
COMMIT;
\echo ` + madeInPlace + `
` + elseOwnTables + elseOwnCode

	// An extension that cannot be moved gets its new version where it stands, under the
	// conditions of turnOnInPlace. An update also writes: PostGIS adds rows to its table
	// of coordinate systems, and that would run a trigger that the project put on it.
	updateInPlace = lockWait + `BEGIN ISOLATION LEVEL READ COMMITTED;
LOCK TABLE pg_catalog.pg_namespace, pg_catalog.pg_type, pg_catalog.pg_proc, pg_catalog.pg_operator, pg_catalog.pg_trigger IN SHARE ROW EXCLUSIVE MODE;
SELECT n.nspname AS place FROM pg_extension e JOIN pg_namespace n ON n.oid = e.extnamespace WHERE e.extname = :'extension' \gset
` + noWriters + noOwnCode + noOwnTables + `ALTER EXTENSION :"extension" UPDATE TO :'version';
COMMIT;
\echo ` + madeInPlace + `
` + elseOwnTables + elseOwnCode + `\else
ROLLBACK;
\echo ` + openWriters + `
\endif
`

	// noOwnTables begins a block that runs only when every table and view of the
	// extension belongs to an administrator and has no trigger.
	noOwnTables = `SELECT NOT EXISTS (SELECT FROM pg_extension e
   JOIN pg_depend m ON m.refclassid = 'pg_extension'::regclass AND m.refobjid = e.oid AND m.deptype = 'e' AND m.classid = 'pg_class'::regclass
   JOIN pg_class c ON c.oid = m.objid LEFT JOIN pg_roles r ON r.oid = c.relowner
   WHERE e.extname = :'extension' AND (r.rolsuper IS NOT TRUE OR EXISTS (SELECT FROM pg_trigger t WHERE t.tgrelid = c.oid AND NOT t.tgisinternal))) AS untouched \gset
\if :untouched
`
	elseOwnTables = `\else
ROLLBACK;
\echo ` + ownTables + `
\endif
`
	elseOwnCode = `\else
ROLLBACK;
\echo ` + ownFunctions + `
\endif
`
	ownTables = "own_tables"
)

// updateFacts is what PostgreSQL says about one database and an extension that is to
// get a newer version there.
type updateFacts struct {
	Database *aDatabase `json:"database"`
	Offered  *anOffer   `json:"offered"`
	// On is missing when the extension is off in this database.
	On *struct {
		Version     string `json:"version"`
		Relocatable bool   `json:"relocatable"`
	} `json:"on"`
	Path   bool   `json:"path"`   // the extension brings scripts from this version to the offered one
	Server string `json:"server"` // the version of the running PostgreSQL
}

// way says how the extension gets the version that the owner saw, or why it does not.
// installed is the version of the programs of PostgreSQL on the disk.
func (f updateFacts) way(version, installed string) (way, error) {
	if err := f.Database.project(); err != nil {
		return already, err
	}
	switch offer := f.Offered; {
	case offer == nil:
		return already, fail(servercare.FailedNotInstalled, errors.New("PostgreSQL does not offer the extension: its files are not on this server"))
	case f.On == nil:
		return already, fail(servercare.FailedChanged, errors.New("the extension is off in this database"))
	case offer.Version != version:
		return already, fail(servercare.FailedChanged, errors.New("PostgreSQL offers another version than the one that was asked for"))
	case f.On.Version == version:
		return already, nil
	case f.Server != installed:
		// The new files of an extension that comes with PostgreSQL belong to the new
		// PostgreSQL, and any script can need a library of it that the running one cannot
		// load.
		return already, fail(servercare.FailedRestartFirst, errors.New("PostgreSQL was updated and still runs the version from before"))
	case !f.Path:
		return already, fail(servercare.FailedNoPath, errors.New("the extension brings no script that leads from the version of this database to the new one"))
	}
	if err := f.Offered.alone(); err != nil {
		return already, err
	}
	switch {
	case f.Offered.Trusted:
		return asTrusted, nil
	case f.Offered.Relocatable && f.On.Relocatable:
		return byMoving, nil
	}
	return inPlace, nil
}

// installedPostgres is the version of the programs on the disk, in the words of
// server_version. It differs from the one of the running PostgreSQL between an update
// of its package and the restart.
func (j *Job) installedPostgres(ctx context.Context, pg cluster) (string, error) {
	if j.pg == nil {
		return "", noPostgresHost()
	}
	ctx, cancel := context.WithTimeout(ctx, askTime)
	defer cancel()
	out, _, status, err := j.pg.AsPostgres(ctx, "", j.sys.Family().PostgresBin(pg.version)+"/postgres", "--version")
	version, ok := strings.CutPrefix(strings.TrimSpace(out), "postgres (PostgreSQL) ")
	if err != nil || status != 0 || !ok || version == "" {
		return "", fail(servercare.FailedInternal, errors.New("the installed PostgreSQL does not say which version it is"))
	}
	return version, nil
}

// extensionUpdate gives an extension the installed version in the databases of the
// request. Each of them counts for itself: what does not work in one says nothing
// about the next, and none is changed in part.
func (j *Job) extensionUpdate(ctx context.Context, pg cluster, entry pgextensions.Extension) error {
	targets := slices.Clone(j.run.Targets)
	installed, err := j.installedPostgres(ctx, pg)
	if err != nil {
		return err
	}
	j.run.Total = len(targets)
	reasons := map[string]bool{}
	var last error
	for i, database := range targets {
		err := j.updateIn(ctx, pg, entry, database, installed)
		if err != nil && ctx.Err() != nil {
			// The databases before this one have the new version, and the record says how many.
			return ctx.Err()
		}
		if err != nil {
			last = err
			reason := reasonOf(err)
			reasons[reason] = true
			fmt.Fprintf(j.out, "Nothing was changed in the database %s: %v\n", database, err)
			refused := []string{database}
			if reason == servercare.FailedPostgres {
				refused = targets[i:]
			}
			for _, name := range refused {
				j.run.Refused = append(j.run.Refused, servercare.Refused{Database: name, Failed: reason})
			}
			if len(refused) > 1 {
				fmt.Fprintln(j.out, "PostgreSQL does not answer, so the databases after it were not tried.")
				break
			}
		}
		j.run.Done = i + 1
		if err := j.publish(); err != nil {
			j.log.Warn("the count could not be written", "error", err)
		}
	}
	switch refused := len(j.run.Refused); {
	case refused == 0:
		return nil
	case refused == len(targets) && len(reasons) == 1:
		return last
	default:
		return fail(servercare.FailedSome, fmt.Errorf("%d of %d databases keep the version they had", refused, len(targets)))
	}
}

// updateIn gives the extension the version of the request in one project database.
func (j *Job) updateIn(ctx context.Context, pg cluster, entry pgextensions.Extension, database, installed string) error {
	name, version := entry.Name, j.run.Version
	var facts updateFacts
	if err := j.askDatabase(ctx, pg, entry, database, updateQuestion, &facts); err != nil {
		return err
	}
	how, err := facts.way(version, installed)
	if err != nil {
		return err
	}
	if how == already {
		fmt.Fprintf(j.out, "%s has the version %s in the database %s already.\n", name, version, database)
		return nil
	}
	from := facts.On.Version
	extension, to := "extension="+name, "version="+version
	out := madeInPlace
	switch how {
	case asTrusted:
		fmt.Fprintf(j.out, "Updating %s from %s to %s in the database %s.\n", name, from, version, database)
		_, err = j.psql(ctx, pg, database, changeTime, updateTrusted, extension, to)
	case byMoving:
		scratch, failed := scratchSchema()
		if failed != nil {
			return failed
		}
		fmt.Fprintf(j.out, "Updating %s from %s to %s in the database %s, in a schema that only the administrator of PostgreSQL can write. Then it goes back to where it was.\n", name, from, version, database)
		out, err = j.psql(ctx, pg, database, changeTime, updateMoved, extension, to, "scratch="+scratch)
	case inPlace:
		fmt.Fprintf(j.out, "Updating %s from %s to %s in the database %s. It cannot be moved, so this is done only while the project has no function or operator of its own beside it.\n", name, from, version, database)
		out, err = j.inPlace(ctx, pg, database, updateInPlace, extension, to)
	}
	if err != nil {
		var refused refusal
		if errors.As(err, &refused) && refused.state == dependentObjects {
			return fail(servercare.FailedStillUsed, err)
		}
		return whyNot(err)
	}
	switch strings.TrimSpace(out) {
	case madeInPlace:
	case ownFunctions:
		fmt.Fprintf(j.out, "The schema in which %s stands has functions, operators or types of the project. PostgreSQL could run them with all rights during the update.\n", name)
		return fail(servercare.FailedOwnFunctions, errors.New("the project has functions, operators or types of its own beside the extension"))
	case ownTables:
		fmt.Fprintf(j.out, "A table of %s belongs to the project or has a trigger. PostgreSQL could run a function of the project with all rights during the update.\n", name)
		return fail(servercare.FailedOwnFunctions, errors.New("a table of the extension belongs to the project or has a trigger"))
	case openWriters:
		fmt.Fprintln(j.out, "Other transactions in this database write and have not ended. One of them could make a function that PostgreSQL then runs with all rights. pg_stat_activity shows them, and pg_prepared_xacts the prepared ones.")
		return fail(servercare.FailedDatabaseBusy, errors.New("other transactions of the database write and do not end"))
	default:
		return fail(servercare.FailedInternal, errors.New("psql did not say whether the extension was updated"))
	}
	fmt.Fprintf(j.out, "%s has the version %s in the database %s now.\n", name, version, database)
	return nil
}
