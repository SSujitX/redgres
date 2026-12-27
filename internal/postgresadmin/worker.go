package postgresadmin

import (
	"context"
	"errors"
	"time"

	"github.com/SSujitX/redgres/internal/operations"
)

// DuplicateAuditor records secret-safe duplicate outcomes. audit.Store satisfies it.
type DuplicateAuditor interface {
	Record(actor, action, target, outcome, requestID, clientIP string, metadata map[string]any) error
}

type duplicateCompensator struct {
	svc *Service
}

// NewDuplicateCompensator drops leftover clone, role, and vault row before terminal lock release.
func NewDuplicateCompensator(svc *Service) operations.Compensator {
	return duplicateCompensator{svc: svc}
}

func (c duplicateCompensator) CompensateDuplicate(ctx context.Context, op operations.Operation) error {
	if c.svc == nil || c.svc.catalog == nil {
		return ErrUnavailable
	}
	database, owner, _, ok := duplicateTargetNames(op)
	if !ok {
		return ErrUnavailable
	}
	cctx, cancel := detached(ctx, createCompensateTimeout)
	defer cancel()
	return c.svc.removeCreated(cctx, database, owner, duplicateMarker(op.ID), true)
}

// RunQueuedDuplicates claims queued postgres.database.duplicate rows and runs TEMPLATE clone
// under operations.MaxRuntime. Parent ticks this after Open. It never retries interrupted work.
func RunQueuedDuplicates(ctx context.Context, store operations.Store, svc *Service, auditor DuplicateAuditor) error {
	if store == nil || svc == nil {
		return ErrUnavailable
	}
	queued, err := store.ListQueued(ctx)
	if err != nil {
		return err
	}
	compensator := NewDuplicateCompensator(svc)
	for _, op := range queued {
		if op.Action != operations.ActionDuplicate {
			continue
		}
		if err := runQueuedDuplicate(ctx, store, svc, compensator, auditor, op); err != nil {
			return err
		}
	}
	return nil
}

func runQueuedDuplicate(ctx context.Context, store operations.Store, svc *Service, compensator operations.Compensator, auditor DuplicateAuditor, op operations.Operation) error {
	if err := store.Transition(ctx, op.ID, operations.Transition{
		From:  operations.StatusQueued,
		To:    operations.StatusRunning,
		Phase: operations.PhaseCloning,
	}); err != nil {
		if errors.Is(err, operations.ErrIllegalEdge) {
			return nil
		}
		return err
	}

	workCtx, cancel := context.WithTimeout(ctx, operations.MaxRuntime)
	defer cancel()

	database, owner, source, ok := duplicateTargetNames(op)
	if !ok {
		return rejectQueuedDuplicate(ctx, store, op, ErrUnavailable)
	}
	unlock, err := svc.lock(workCtx, mutationDuplicate, duplicateResources(source, database, owner)...)
	if err != nil {
		return rejectQueuedDuplicate(ctx, store, op, err)
	}
	defer unlock()
	if err := svc.PrepareDuplicate(workCtx, source, database, owner); err != nil {
		return rejectQueuedDuplicate(ctx, store, op, err)
	}
	created, err := svc.cloneDatabase(workCtx, source, database, owner, duplicateMarker(op.ID), func(ctx context.Context, phase operations.Phase) error {
		return store.SetPhase(ctx, op.ID, phase)
	})
	if err != nil {
		return failQueuedDuplicate(ctx, store, compensator, op, err)
	}

	// The clone is complete. A failure here leaves the row running, and the next
	// Reconcile proves completion from the vaulting phase.
	result := operations.DuplicateResult{Database: created.Database, Owner: created.Owner, Source: source}
	storeCtx, cancelStore := detached(ctx, duplicateStoreTimeout)
	defer cancelStore()
	if err := store.Transition(storeCtx, op.ID, operations.Transition{
		From:   operations.StatusRunning,
		To:     operations.StatusSucceeded,
		Phase:  operations.PhaseVaulting,
		Result: &result,
	}); err != nil {
		return err
	}
	if auditor == nil {
		return nil
	}
	_ = auditor.Record(op.Actor, "postgres.database.duplicate", created.Database, "success", op.AcceptedRequestID, "", map[string]any{
		"database":     created.Database,
		"owner":        created.Owner,
		"source":       source,
		"operation_id": op.ID,
	})
	return nil
}

const duplicateStoreTimeout = 10 * time.Second

// rejectQueuedDuplicate ends an operation that has not changed PostgreSQL yet.
func rejectQueuedDuplicate(ctx context.Context, store operations.Store, op operations.Operation, cause error) error {
	sctx, cancel := detached(ctx, duplicateStoreTimeout)
	defer cancel()
	return store.Transition(sctx, op.ID, operations.Transition{
		From:  operations.StatusRunning,
		To:    operations.StatusFailed,
		Error: duplicateOperationError(cause),
	})
}

// failQueuedDuplicate always compensates: the compensator removes only objects
// that carry this operation's marker, so it is a no-op when nothing was made.
func failQueuedDuplicate(ctx context.Context, store operations.Store, compensator operations.Compensator, op operations.Operation, cause error) error {
	// A service stop cancels ctx, but the rollback still has to be attempted.
	fctx, cancel := detached(ctx, createCompensateTimeout+2*duplicateStoreTimeout)
	defer cancel()
	if err := store.Transition(fctx, op.ID, operations.Transition{
		From:  operations.StatusRunning,
		To:    operations.StatusCompensating,
		Phase: operations.PhaseCompensating,
	}); err != nil {
		return err
	}
	if err := compensator.CompensateDuplicate(fctx, op); err != nil {
		return store.Transition(fctx, op.ID, operations.Transition{
			From:      operations.StatusCompensating,
			To:        operations.StatusIndeterminate,
			Phase:     operations.PhaseCompensating,
			KeepLocks: true,
			Error: &operations.OperationError{
				Code:    "compensation_incomplete",
				Message: "Compensation did not finish.",
			},
		})
	}
	return store.Transition(fctx, op.ID, operations.Transition{
		From:  operations.StatusCompensating,
		To:    operations.StatusFailed,
		Phase: operations.PhaseCompensating,
		Error: duplicateOperationError(cause),
	})
}

func duplicateOperationError(err error) *operations.OperationError {
	var inProgress DuplicateInProgress
	if errors.As(err, &inProgress) {
		return &operations.OperationError{Code: "operation_in_progress", Message: duplicateInProgressMessage}
	}
	var isolation IsolationChanged
	if errors.As(err, &isolation) {
		return &operations.OperationError{Code: "dependency_unavailable", Message: isolationChangedMessage}
	}
	var field FieldError
	if errors.As(err, &field) {
		msg := field.Message
		if msg == "" {
			msg = "Invalid database name"
		}
		key := field.Field
		if key == "" {
			key = conflictFieldDatabase
		}
		return &operations.OperationError{Code: "validation_error", Message: msg, Fields: map[string]string{key: "invalid"}}
	}
	var conflict Conflict
	if errors.As(err, &conflict) {
		key := conflict.Field
		if key == "" {
			key = conflictFieldDatabase
		}
		return &operations.OperationError{Code: "conflict", Message: conflict.Error(), Fields: map[string]string{key: "exists"}}
	}
	var blocked MutationBlocked
	var foreign NotManaged
	if errors.As(err, &blocked) || errors.As(err, &foreign) {
		return &operations.OperationError{Code: "conflict", Message: err.Error()}
	}
	var refused Unavailable
	if errors.As(err, &refused) {
		return &operations.OperationError{Code: "dependency_unavailable", Message: refused.Message}
	}
	switch {
	case errors.Is(err, ErrProtected):
		return &operations.OperationError{Code: "protected_resource", Message: "This PostgreSQL name is protected"}
	case errors.Is(err, ErrNotFound):
		return &operations.OperationError{Code: "not_found", Message: "Not found"}
	default:
		return &operations.OperationError{Code: "dependency_unavailable", Message: "PostgreSQL is unavailable"}
	}
}
