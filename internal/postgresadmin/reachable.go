package postgresadmin

import (
	"errors"
	"fmt"
	"sync/atomic"

	"github.com/jackc/pgx/v5/pgconn"
)

// The reasons of Unavailable. The page Overview and the alerts know them by these names.
const (
	ReasonTooManyConnections = "too_many_connections"
	ReasonLocksFull          = "locks_full"
	ReasonStarting           = "starting"
	ReasonAuthFailed         = "auth_failed"
	ReasonPermissionDenied   = "permission_denied"
	ReasonWrongVersion       = "wrong_version"
	ReasonOtherProgram       = "other_program"
)

// Unavailable is a 503 that knows why: PostgreSQL or PgBouncer runs and has answered,
// but let the console not do what it asked for, or another program is in its place. Message
// is made here and never the text of the server.
type Unavailable struct {
	Reason  string
	Message string
	// Limit is the number of connections that PostgreSQL or PgBouncer takes, when it is
	// known and all of them are in use.
	Limit int
	// Account is the one of this server that the other program runs as.
	Account string
}

func (e Unavailable) Error() string { return e.Message }

// StatusReason is for platform.Collect.
func (e Unavailable) StatusReason() string { return e.Reason }

// HeldBy is for the alerts.
func (e Unavailable) HeldBy() string { return e.Account }

func (Unavailable) Unwrap() error { return ErrUnavailable }

func otherProgram(service, account string) Unavailable {
	return Unavailable{
		Reason: ReasonOtherProgram, Account: account,
		Message: "Another program of this server has the port of " + service + ". It runs as the account " + account + ". Redgres did not send it the password. End it, then restart " + service + ".",
	}
}

const (
	locksFullMessage        = "PostgreSQL has no room for locks left. The page Activity shows who holds them."
	startingMessage         = "PostgreSQL is starting or stopping. Try again in a moment."
	authFailedMessage       = "PostgreSQL refused the sign-in of the console."
	permissionDeniedMessage = "PostgreSQL does not allow the console to do this."
	adminLimitMessage       = "The user of the console holds all connections that PostgreSQL gives it. Try again in a moment."
	databaseLimitMessage    = "All connections that this database may have are in use. Try again in a moment."
	databaseClosedMessage   = "This database is closed to Redgres."
	vaultClosedMessage      = "The database with the saved passwords is closed to Redgres."
	poolerFullMessage       = "All connections of PgBouncer are in use. Stop a program that holds too many, then try again."
)

// roleLimitRoutine is where PostgreSQL finds that a role has reached its own limit.
const roleLimitRoutine = "InitializeSessionUserId"

// databaseLimitRoutine is where it finds that a database has reached its own.
const databaseLimitRoutine = "CheckMyDatabase"

// maxConnectionsSeen is the limit of the one PostgreSQL that this process manages. It
// cannot be asked when it is needed most: while every connection is in use.
var maxConnectionsSeen atomic.Int64

func serverFullMessage(limit int) string {
	if limit > 0 {
		return fmt.Sprintf("All %d connections of PostgreSQL are in use. Stop a program that holds too many, then try again.", limit)
	}
	return "All connections of PostgreSQL are in use. Stop a program that holds too many, then try again."
}

// unavailable keeps the reasons that the owner can do something about. PostgreSQL
// translates its texts, but not the code and the name of the function behind an error.
func unavailable(err error) error {
	var known Unavailable
	if errors.As(err, &known) {
		return known
	}
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) {
		return ErrUnavailable
	}
	if noRoomForLocks(err) {
		return Unavailable{Reason: ReasonLocksFull, Message: locksFullMessage}
	}
	switch pgErr.Code {
	case "53300":
		switch pgErr.Routine {
		case roleLimitRoutine:
			return Unavailable{Reason: ReasonTooManyConnections, Message: adminLimitMessage}
		case databaseLimitRoutine:
			return Unavailable{Reason: ReasonTooManyConnections, Message: databaseLimitMessage}
		}
		limit := int(maxConnectionsSeen.Load())
		return Unavailable{Reason: ReasonTooManyConnections, Message: serverFullMessage(limit), Limit: limit}
	case "57P03":
		return Unavailable{Reason: ReasonStarting, Message: startingMessage}
	case "28P01", "28000":
		return Unavailable{Reason: ReasonAuthFailed, Message: authFailedMessage}
	case "42501":
		return Unavailable{Reason: ReasonPermissionDenied, Message: permissionDeniedMessage}
	}
	return ErrUnavailable
}

// NotManaged is a 409: the user of a database was made by hand, so PostgreSQL does not
// let the console act as that user or change it.
type NotManaged struct {
	Role string
}

func (e NotManaged) Error() string {
	return "The user " + e.Role + " was made by hand, and Redgres has no rights on it. The page of the database shows the command that hands it over."
}

func (NotManaged) Unwrap() error { return ErrConflict }
