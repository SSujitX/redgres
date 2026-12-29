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
	reasonCannotSave       = "cannot_save"
)

// Unavailable is a 503 that knows why: Redis runs and has answered, but let the console not
// do what it asked for. Message is fixed and never the text of the server.
type Unavailable struct {
	Reason  string
	Message string
}

func (e Unavailable) Error() string { return e.Message }

// StatusReason is for platform.Collect.
func (e Unavailable) StatusReason() string { return e.Reason }

func (Unavailable) Unwrap() error { return ErrUnavailable }

var (
	ErrStarting         error = Unavailable{ReasonStarting, "Redis is starting and reads its data. Try again in a moment."}
	ErrAuthFailed       error = Unavailable{ReasonAuthFailed, "Redis refused the sign-in of the console."}
	ErrPermissionDenied error = Unavailable{ReasonPermissionDenied, "Redis does not allow the console to do this."}
	ErrFull             error = Unavailable{ReasonFull, "All connections of Redis are in use. Stop a program that holds too many, then try again."}
	ErrBusy             error = Unavailable{ReasonBusy, "Redis is busy with the script of a program and answers nobody else until it is done."}
	// ErrCannotSave is for a change. Redis answers questions then as always.
	ErrCannotSave error = Unavailable{reasonCannotSave, "Redis cannot save its data to the disk and takes no changes until it can. Most often the disk is full: make room, then try again."}
)
