package carejob

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/SSujitX/redgres/internal/servercare"
)

// postgresHost is what the work on extensions needs from the server besides System:
// a word with PostgreSQL as its administrator, one file among its settings, and its
// restart (ADR-028, points 8 and 10). Host has it on Linux only. Without it every
// action on a database or on the start of PostgreSQL ends as not supported.
type postgresHost interface {
	// AsPostgres starts a program of PostgreSQL as the account postgres, with nothing
	// of the environment of the job, and writes input to its standard input. It returns
	// what the program printed, what it said besides, and the status it ended with. err
	// is set when it could not be started or did not end by itself. When ctx ends, the
	// program is interrupted as from a keyboard, so that psql takes its statement back,
	// and killed when that does not end it.
	AsPostgres(ctx context.Context, input, program string, args ...string) (out, said string, status int, err error)

	// ReadSetting reads a file among the settings of the cluster. Their folder belongs
	// to postgres, so no link in it is followed. A file that is not there is
	// fs.ErrNotExist.
	ReadSetting(path string) ([]byte, error)
	// WriteSetting replaces such a file in one step that also survives a power cut. The
	// file keeps its owner and mode; a new one gets those of the file like.
	WriteSetting(path string, body []byte, like string) error
	// RemoveSetting is no error when the file is gone already.
	RemoveSetting(path string) error

	// Restart starts a unit again, also one that systemd has given up on, and returns
	// what systemctl said.
	Restart(ctx context.Context, unit string) (said string, err error)
}

const (
	// The installer leaves the socket and the port of PostgreSQL where its packages
	// put them, on all seven systems.
	socketDir    = "/run/postgresql"
	postgresPort = "5432"
	// adminDatabase is where the job asks about the cluster as a whole.
	adminDatabase = "postgres"

	askTime = 30 * time.Second
	// PostGIS makes thousands of functions.
	changeTime = 2 * time.Minute
	readyTime  = 10 * time.Second

	// How psql ends, besides 0.
	psqlNoConnection = 2 // it could not connect, or the connection broke

	dependentObjects = "2BP01" // the SQLSTATE of dependent_objects_still_exist
)

// sessionOptions win over the settings of a database and of a role in it. The owner
// of a project database chooses those, and could otherwise make the session of the
// administrator give up its rights, look for names in a schema of the project, read
// only, not see what others committed since a transaction began, end early, or read
// the text of a script of an extension in another way. No event trigger runs: only an
// administrator can have made one, but its function can be one of the project, and
// what the job changes would call it with all rights. In a value, the backslashes
// keep the space: one is for the connection string, the other for PostgreSQL.
// Messages come in English and only for errors, so that nothing but a refusal is
// ever said.
const sessionOptions = "-c role=none -c search_path=pg_catalog -c local_preload_libraries=" +
	" -c default_transaction_isolation=read\\\\ committed -c default_transaction_deferrable=off" +
	" -c event_triggers=off -c default_transaction_read_only=off -c statement_timeout=0 -c lock_timeout=0 -c transaction_timeout=0" +
	" -c idle_session_timeout=0 -c idle_in_transaction_session_timeout=0" +
	" -c standard_conforming_strings=on -c quote_all_identifiers=off -c array_nulls=on -c restrict_nonsystem_relation_kind=" +
	" -c client_min_messages=error -c lc_messages=C"

var (
	errNoAnswer = errors.New("PostgreSQL does not answer")
	errSlow     = errors.New("PostgreSQL did not finish in time, and the statement was stopped")
)

// refusal is a script that PostgreSQL did not run to its end. Only the SQLSTATE is
// kept: the words can be in any language, and they can quote names of a project.
type refusal struct{ state string }

func (r refusal) Error() string {
	if r.state == "" {
		return "PostgreSQL refused it"
	}
	return "PostgreSQL refused it with SQLSTATE " + r.state
}

func noPostgresHost() error {
	return fail(servercare.FailedUnsupported, errors.New("the job reaches PostgreSQL on Linux only"))
}

// inConninfo keeps a value of a connection string within its quotation marks.
var inConninfo = strings.NewReplacer(`\`, `\\`, `'`, `\'`)

// conninfo is the way to one database over the socket, where PostgreSQL lets the
// account postgres in without a password. A name can hold a space, a quotation mark or
// an equals sign, and none of them may add a setting of its own.
func conninfo(database string) string {
	return "host=" + socketDir + " port=" + postgresPort + " user=postgres dbname='" + inConninfo.Replace(database) + "'" +
		" client_encoding=UTF8 connect_timeout=10 application_name=redgres-care options='" + sessionOptions + "'"
}

// psql runs a script in one database as the administrator of PostgreSQL and returns
// what it printed. The script is always one of the constants of this package: a
// name reaches PostgreSQL as a variable, which psql quotes, and never as a part of
// the text. psql replaces variables only in what it reads from its standard input,
// so the script goes there.
//
// What psql says besides goes to the output of the run and nowhere else. The error
// is errNoAnswer, errSlow, a refusal, or the end of ctx.
func (j *Job) psql(ctx context.Context, pg cluster, database string, limit time.Duration, script string, vars ...string) (string, error) {
	if j.pg == nil {
		return "", noPostgresHost()
	}
	if !servercare.ValidDatabase(database) {
		return "", fail(servercare.FailedInvalid, servercare.ErrInvalid)
	}
	// Without -X a file of the account would be read first. VERBOSITY makes psql print
	// the SQLSTATE.
	args := []string{"-X", "-q", "-A", "-t", "-v", "ON_ERROR_STOP=1", "-v", "VERBOSITY=verbose"}
	for _, assignment := range vars {
		args = append(args, "-v", assignment)
	}
	args = append(args, "-d", conninfo(database))
	call, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	out, said, status, err := j.pg.AsPostgres(call, script, j.sys.Family().PostgresBin(pg.version)+"/psql", args...)
	j.say(plainRefusal(said))
	switch {
	case ctx.Err() != nil:
		return "", ctx.Err()
	case call.Err() != nil:
		return "", errSlow
	case err != nil:
		return "", fmt.Errorf("%w: %w", errNoAnswer, err)
	case status == psqlNoConnection:
		return "", errNoAnswer
	case status != 0:
		return "", refusal{state: sqlstateOf(said)}
	}
	return out, nil
}

// plainRefusal leaves out two things of what psql says about a refusal. When something
// still needs an extension, PostgreSQL suggests to add CASCADE, which would delete the
// columns with their data; the owner must not find that advice on the page. And the
// place in the source of PostgreSQL tells nobody anything here.
func plainRefusal(said string) string {
	var kept strings.Builder
	for line := range strings.Lines(said) {
		if strings.HasPrefix(line, "LOCATION:") || strings.HasPrefix(line, "HINT:") && strings.Contains(line, "CASCADE") {
			continue
		}
		kept.WriteString(line)
	}
	return kept.String()
}

// say passes on what a program said. The output hides what looks like a secret.
func (j *Job) say(text string) {
	if text = strings.TrimRight(text, "\n"); text != "" {
		fmt.Fprintln(j.out, text)
	}
}

// ready asks whether PostgreSQL takes connections on its socket.
func (j *Job) ready(ctx context.Context, pg cluster) bool {
	if j.pg == nil {
		return false
	}
	ctx, cancel := context.WithTimeout(ctx, readyTime)
	defer cancel()
	_, _, status, err := j.pg.AsPostgres(ctx, "", j.sys.Family().PostgresBin(pg.version)+"/pg_isready", "-q", "-h", socketDir, "-p", postgresPort, "-t", "5")
	return err == nil && status == 0
}

// sqlstateLine is how psql begins an error with VERBOSITY verbose:
//
//	ERROR:  2BP01: cannot drop extension vector because other objects depend on it
//
// The first word is in the language of the server, so only its place counts.
var sqlstateLine = regexp.MustCompile(`(?m)^(?:psql:\S*:[0-9]+: )?\S+:  ([0-9A-Z]{5}): `)

// sqlstateOf finds the error that ended a script, or nothing. Classes 00, 01 and 02
// are no errors: a notice has a number as well. Every SQLSTATE of PostgreSQL has a
// digit, which tells it from a word such as ERROR at the start of a quoted line.
func sqlstateOf(said string) string {
	for _, line := range sqlstateLine.FindAllStringSubmatch(said, -1) {
		state := line[1]
		if class := state[:2]; class != "00" && class != "01" && class != "02" && strings.ContainsAny(state, "0123456789") {
			return state
		}
	}
	return ""
}

// whyNot turns the way a script ended into the reason for the console. It goes by
// the SQLSTATE alone.
func whyNot(err error) error {
	var refused refusal
	switch {
	case errors.Is(err, errNoAnswer):
		return fail(servercare.FailedPostgres, err)
	case errors.As(err, &refused) && refused.state == "55P03": // lock_not_available
		return fail(servercare.FailedDatabaseBusy, err)
	case errors.As(err, &refused) && refused.state == dependentObjects:
		return fail(servercare.FailedInUse, err)
	case errors.As(err, &refused), errors.Is(err, errSlow):
		return fail(servercare.FailedDatabase, err)
	}
	return err
}
