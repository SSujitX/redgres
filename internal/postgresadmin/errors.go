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

const truncateInProgressMessage = "The tables are already being emptied."

const dropInProgressMessage = "The database is already being deleted."

const dropUnfinishedMessage = "PostgreSQL is still deleting this database and will finish on its own."

const mutationInProgressMessage = "Another change to this database or role is in progress."

const truncateBlockedMessage = "Another table that Redgres does not empty references these tables. No rows were removed."

const truncateBusyMessage = "The tables are in use. No rows were removed. Try again."

const rowsReferencedMessage = "Other rows reference the selected rows. No rows were deleted."

const rowChangedMessage = "A row changed or was deleted since you loaded it. Nothing was saved. Discard your changes to see the rows as they are now."

const rowsChangedMessage = "A row changed or was deleted since you loaded it. No rows were deleted. Refresh the rows and select them again."

const rowGoneMessage = "This row changed or was deleted since you loaded it. Refresh the rows."

const rowsBusyMessage = "Another session is using these rows. Nothing was saved. Try again."

const deleteBusyMessage = "Another session is using these rows. No rows were deleted. Try again."

const changeTooSlowMessage = "The change took too long and was stopped. Nothing was saved."

const deleteTooSlowMessage = "This took too long and was stopped. No rows were deleted."

const changeSkippedMessage = "A trigger in the database held the change back. Nothing was saved."

const deleteSkippedMessage = "A trigger in the database held the change back. No rows were deleted."

const refusedMessage = "PostgreSQL did not accept the change. Nothing was saved."

const tableLockedMessage = "Another session has locked this table. Try again."

const tableReferencedMessage = "Another table references this table. No rows were removed."

const tableInheritedMessage = "Other tables inherit from this table and would be emptied with it. No rows were removed."

const readNotAllowedMessage = "The role of this database may not read this table."

const changeNotAllowedMessage = "The role of this database may not change this table. Nothing was saved."

const deleteNotAllowedMessage = "The role of this database may not delete from this table. No rows were deleted."

const truncateNotAllowedMessage = "The role of this database is not allowed to do this. No rows were removed."

const changeReadOnlyMessage = "This database or its role is set to read only. Nothing was saved."

const deleteReadOnlyMessage = "This database or its role is set to read only. No rows were deleted."

const truncateReadOnlyMessage = "This database or its role is set to read only. No rows were removed."

const truncateTooSlowMessage = "This took too long and was stopped. No rows were removed."

const tableBusyMessage = "The table is in use. No rows were removed. Try again."

const readTooSlowMessage = "This table is too big for that. Search or sort by one column that has an index."

const changeUnknownMessage = "PostgreSQL did not answer in time. The change may have been saved. Load the rows again before you repeat it."

const deleteUnknownMessage = "PostgreSQL did not answer in time. The rows may have been deleted. Load the rows again before you repeat it."

const truncateUnknownMessage = "PostgreSQL did not answer in time. The rows may have been removed. Load the rows again before you repeat it."

const compositeKeyMessage = "The primary key of this table is a composite type, so rows cannot be deleted by its value. No rows were deleted."

const invalidKeyValuesMessage = "A primary key value does not match the column type. No rows were deleted."

const roleDropFailedMessage = "The database was deleted, but its user could not be removed."

const vaultDeleteFailedMessage = "The database and its user were deleted, but the saved password could not be removed."

const tableListTruncatedMessage = "This database has more tables than Redgres can list, so it cannot empty them all at once."

const isolationChangedMessage = "The source database ownership or CONNECT ACL changed during duplicate. The clone was rolled back."

const databaseInUseMessage = "The database is still in use, so nothing was changed. An application came back, a backup is running, or somebody has it open in psql or pgAdmin. End that, then try again."

const sourceInUseMessage = "The original is still in use, so nothing was copied. An application came back, a backup is running, or somebody has it open in psql or pgAdmin. End that, then try again."

// foreignPartMessage names the command as the documentation does.
func foreignPartMessage(role string) string {
	return "A part of this database belongs to the user " + role + ", on which Redgres has no rights, so nothing was copied. The documentation has the command for that: Give everything in a database to its user."
}

const truncateForeignMessage = "Some tables belong to another user, so they cannot be emptied from here. No rows were removed."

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

// MutationInProgress is a 409 for a running create, row change or row delete.
type MutationInProgress struct{}

func (MutationInProgress) Error() string {
	return mutationInProgressMessage
}

func (MutationInProgress) Unwrap() error {
	return ErrOperationInProgress
}

// MutationBlocked is a 409 for a statement PostgreSQL rolled back because of
// other data, rights or sessions. Message is one of the messages above.
type MutationBlocked struct {
	Message string
}

func (e MutationBlocked) Error() string {
	return e.Message
}

func (MutationBlocked) Unwrap() error {
	return ErrConflict
}

// OutcomeUnknown is a 503 for a change that PostgreSQL may have saved although its
// answer was lost. Message is one of the fixed messages above.
type OutcomeUnknown struct {
	Message string
}

func (e OutcomeUnknown) Error() string {
	return e.Message
}

func (OutcomeUnknown) Unwrap() error {
	return ErrUnavailable
}

// ReadTooSlow is a 503 for a read PostgreSQL could not finish in time.
type ReadTooSlow struct{}

func (ReadTooSlow) Error() string {
	return readTooSlowMessage
}

func (ReadTooSlow) Unwrap() error {
	return ErrUnavailable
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
