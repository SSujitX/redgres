package postgresadmin

import "errors"

var (
	ErrInvalidIdentifier   = errors.New("invalid identifier")
	ErrNotFound            = errors.New("not found")
	ErrUnavailable         = errors.New("dependency unavailable")
	ErrNotConfigured       = errors.New("not configured")
	ErrVaultUnavailable    = errors.New("vault unavailable")
	ErrProtected           = errors.New("protected resource")
	ErrConflict            = errors.New("conflict")
	ErrOperationInProgress = errors.New("operation in progress")
	ErrVaultUnsynced       = errors.New("vault unsynced after rotate")
)

const vaultUnsyncedMessage = "The PostgreSQL password was changed but the vault could not be saved. Rotate again."

const duplicateInProgressMessage = "A database duplicate is already in progress."

const truncateInProgressMessage = "A truncate is already in progress."

const dropInProgressMessage = "A drop is already in progress."

const dropUnfinishedMessage = "PostgreSQL is still dropping this database and will finish on its own."

const mutationInProgressMessage = "Another change to this database or role is in progress."

const truncateBlockedMessage = "Another table that Redgres does not truncate references these tables. No rows were removed."

const truncateBusyMessage = "The tables are in use. No rows were removed. Try again."

const rowsReferencedMessage = "Other rows reference the selected rows. No rows were deleted."

const invalidKeyValuesMessage = "A primary key value does not match the column type. No rows were deleted."

const roleDropFailedMessage = "The database was dropped but the project role could not be removed."

const vaultDeleteFailedMessage = "The database and role were dropped but the vault row could not be removed."

const tableListTruncatedMessage = "Table list is truncated. Truncate cannot run."

const isolationChangedMessage = "The source database ownership or CONNECT ACL changed during duplicate. The clone was rolled back."

const duplicateSameOwnerMessage = "Choose a different project user than the source database owner."

// DuplicateInProgress is a 409 distinct from rotate's in-progress copy.
type DuplicateInProgress struct{}

func (DuplicateInProgress) Error() string {
	return duplicateInProgressMessage
}

func (DuplicateInProgress) Unwrap() error {
	return ErrOperationInProgress
}

// TruncateInProgress is a 409 distinct from rotate/duplicate in-progress copy.
type TruncateInProgress struct{}

func (TruncateInProgress) Error() string {
	return truncateInProgressMessage
}

func (TruncateInProgress) Unwrap() error {
	return ErrOperationInProgress
}

// DropInProgress is a 409 distinct from truncate/rotate/duplicate copy.
type DropInProgress struct{}

func (DropInProgress) Error() string {
	return dropInProgressMessage
}

func (DropInProgress) Unwrap() error {
	return ErrOperationInProgress
}

// DropOutcome is the final result of a drop the caller stopped waiting for.
type DropOutcome struct {
	Result DropResult
	Err    error
}

// DropUnfinished means DROP DATABASE is still running on the server. It cannot
// be undone. Final delivers exactly one outcome when it is over.
type DropUnfinished struct {
	Final <-chan DropOutcome
}

func (DropUnfinished) Error() string {
	return dropUnfinishedMessage
}

func (DropUnfinished) Unwrap() error {
	return ErrOperationInProgress
}

// MutationInProgress is a 409 for a running create or row delete.
type MutationInProgress struct{}

func (MutationInProgress) Error() string {
	return mutationInProgressMessage
}

func (MutationInProgress) Unwrap() error {
	return ErrOperationInProgress
}

// MutationBlocked is a 409 for a statement PostgreSQL rolled back because of
// other data or sessions. Message is one of the fixed messages above.
type MutationBlocked struct {
	Message string
}

func (e MutationBlocked) Error() string {
	return e.Message
}

func (MutationBlocked) Unwrap() error {
	return ErrConflict
}

// RoleDropFailed is a 503 after DROP DATABASE succeeded but DROP ROLE failed.
type RoleDropFailed struct{}

func (RoleDropFailed) Error() string {
	return roleDropFailedMessage
}

func (RoleDropFailed) Unwrap() error {
	return ErrUnavailable
}

// VaultDeleteFailed is a 503 after DROP ROLE succeeded but vault DELETE failed.
type VaultDeleteFailed struct{}

func (VaultDeleteFailed) Error() string {
	return vaultDeleteFailedMessage
}

func (VaultDeleteFailed) Unwrap() error {
	return ErrUnavailable
}

// TableListTruncated is a 409 conflict when GET-tables would be truncated.
type TableListTruncated struct{}

func (TableListTruncated) Error() string {
	return tableListTruncatedMessage
}

func (TableListTruncated) Unwrap() error {
	return ErrConflict
}

// IsolationChanged is a 503 after the clone is rolled back.
type IsolationChanged struct{}

func (IsolationChanged) Error() string {
	return isolationChangedMessage
}

func (IsolationChanged) Unwrap() error {
	return ErrUnavailable
}

// FieldError is a 400 with fields.database or fields.owner.
type FieldError struct {
	Field   string
	Message string
}

func (e FieldError) Error() string {
	if e.Message != "" {
		return e.Message
	}
	return "validation error"
}

// VaultUnsynced is a 503 after ALTER succeeded but vault upsert failed.
type VaultUnsynced struct {
	Database string
	Owner    string
}

func (VaultUnsynced) Error() string {
	return vaultUnsyncedMessage
}

func (VaultUnsynced) Unwrap() error {
	return ErrVaultUnsynced
}

const (
	conflictFieldDatabase = "database"
	conflictFieldOwner    = "owner"
)

// Conflict is a 409 with fields.database or fields.owner.
type Conflict struct {
	Field string
}

func (c Conflict) Error() string {
	switch c.Field {
	case conflictFieldDatabase:
		return "A PostgreSQL database with this name already exists"
	case conflictFieldOwner:
		return "A PostgreSQL role with this name already exists"
	default:
		return "conflict"
	}
}

func (c Conflict) Unwrap() error {
	return ErrConflict
}
