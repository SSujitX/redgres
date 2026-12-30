package redisadmin

import "errors"

var (
	ErrNotConfigured    = errors.New("not configured")
	ErrUnavailable      = errors.New("dependency unavailable")
	ErrNotFound         = errors.New("not found")
	ErrInvalidUsername  = errors.New("invalid username")
	ErrInvalidPrefix    = errors.New("invalid key prefix")
	ErrInvalidPreset    = errors.New("invalid preset")
	ErrInvalidQueueKind = errors.New("invalid queue kind")
	ErrInvalidCommands  = errors.New("invalid commands")
	ErrProtectedUser    = errors.New("protected resource")
	ErrConflict         = errors.New("conflict")
	// ErrNoPrefix means that a user may use keys that are not below one prefix.
	ErrNoPrefix = errors.New("no single prefix")
)

// The reasons of Unavailable. The page Overview and the alerts know them by these names.
const (
	ReasonStarting         = "starting"
	ReasonAuthFailed       = "auth_failed"
	ReasonPermissionDenied = "permission_denied"
	ReasonWrongVersion     = "wrong_version"
	ReasonFull             = "too_many_connections"
	ReasonBusy             = "busy"
	ReasonOtherProgram     = "other_program"
	reasonCannotSave       = "cannot_save"
)

// Unavailable is a 503 that knows why: Redis runs and has answered, but let the console not
// do what it asked for, or another program is in its place. Message is made here and never
// the text of the server.
type Unavailable struct {
	Reason  string
	Message string
	// Account is the one of this server that the other program runs as.
	Account string
}

func (e Unavailable) Error() string { return e.Message }

// StatusReason is for platform.Collect.
func (e Unavailable) StatusReason() string { return e.Reason }

// HeldBy is for the alerts.
func (e Unavailable) HeldBy() string { return e.Account }

func (Unavailable) Unwrap() error { return ErrUnavailable }

func otherProgram(account string) Unavailable {
	return Unavailable{
		Reason: ReasonOtherProgram, Account: account,
		Message: "Another program of this server has the port of Redis. It runs as the account " + account + ". Redgres did not send it the password. End it, then restart Redis.",
	}
}

var (
	ErrStarting         error = Unavailable{Reason: ReasonStarting, Message: "Redis is starting and reads its data. Try again in a moment."}
	ErrAuthFailed       error = Unavailable{Reason: ReasonAuthFailed, Message: "Redis refused the sign-in of the console."}
	ErrPermissionDenied error = Unavailable{Reason: ReasonPermissionDenied, Message: "Redis does not allow the console to do this."}
	ErrFull             error = Unavailable{Reason: ReasonFull, Message: "All connections of Redis are in use. Stop a program that holds too many, then try again."}
	ErrBusy             error = Unavailable{Reason: ReasonBusy, Message: "Redis is busy with the script of a program and answers nobody else until it is done."}
	// ErrCannotSave is for a change. Redis answers questions then as always.
	ErrCannotSave error = Unavailable{Reason: reasonCannotSave, Message: "Redis cannot save its data to the disk and takes no changes until it can. Most often the disk is full: make room, then try again."}
)
