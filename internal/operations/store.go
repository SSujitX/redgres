package operations

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	sqlite "modernc.org/sqlite"

	"github.com/SSujitX/redgres/internal/audit"
)

type store struct {
	db *sql.DB
}

func NewStore(db *sql.DB) Store {
	return store{db: db}
}

func NewID() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

func (s store) Get(ctx context.Context, id string) (Operation, error) {
	if !validID(id) {
		return Operation{}, ErrInvalidID
	}
	return scanOperation(s.db.QueryRowContext(ctx, operationSelectSQL, id))
}

const operationSelectSQL = `
SELECT id, action, status, actor, accepted_request_id, target, phase, result_json, error_json,
       created_at, updated_at, started_at, finished_at
  FROM operations
 WHERE id = ?`

func (s store) ListQueued(ctx context.Context) ([]Operation, error) {
	rows, err := s.db.QueryContext(ctx, `
SELECT id, action, status, actor, accepted_request_id, target, phase, result_json, error_json,
       created_at, updated_at, started_at, finished_at
  FROM operations
 WHERE status = ?
 ORDER BY created_at ASC, id ASC`, string(StatusQueued))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Operation
	for rows.Next() {
		op, err := scanOperation(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, op)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if out == nil {
		return []Operation{}, nil
	}
	return out, nil
}

func (s store) InsertQueued(ctx context.Context, op Operation, locks []ResourceLock) error {
	if !validID(op.ID) {
		return ErrInvalidID
	}
	if op.Action != ActionDuplicate {
		return ErrConflict
	}
	if strings.TrimSpace(op.Actor) == "" || strings.TrimSpace(op.AcceptedRequestID) == "" {
		return ErrConflict
	}
	if err := validateLocks(locks); err != nil {
		return err
	}
	if err := validateResult(op.Result); err != nil {
		return err
	}
	if err := validateError(op.Error); err != nil {
		return err
	}
	now := time.Now().UTC()
	created := op.CreatedAt
	if created.IsZero() {
		created = now
	}
	updated := op.UpdatedAt
	if updated.IsZero() {
		updated = created
	}
	phase := op.Phase
	if phase == "" {
		phase = PhaseAccepted
	}
	if unsafeResultValue(op.Actor) || unsafeResultValue(op.Target) || unsafeResultValue(string(phase)) || unsafeResultValue(op.AcceptedRequestID) {
		return ErrUnsafeResult
	}
	var resultJSON any
	if op.Result != nil {
		raw, err := json.Marshal(*op.Result)
		if err != nil {
			return err
		}
		resultJSON = string(raw)
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	_, err = tx.ExecContext(ctx, `
INSERT INTO operations (
    id, action, status, actor, accepted_request_id, target, phase,
    result_json, error_json, created_at, updated_at, started_at, finished_at
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, NULL, ?, ?, NULL, NULL)`,
		op.ID, string(ActionDuplicate), string(StatusQueued), op.Actor, op.AcceptedRequestID,
		nullIfEmpty(op.Target), nullIfEmpty(string(phase)), resultJSON,
		formatTime(created), formatTime(updated),
	)
	if err != nil {
		if isConstraint(err) {
			return ErrConflict
		}
		return err
	}
	for _, lock := range locks {
		_, err := tx.ExecContext(ctx, `
INSERT INTO operation_locks (resource_kind, resource_name, operation_id)
VALUES (?, ?, ?)`, string(lock.Kind), lock.Name, op.ID)
		if err != nil {
			if isConstraint(err) {
				return ErrLockHeld
			}
			return err
		}
	}
	if err := record(tx, op, "started", op.ClientIP); err != nil {
		return err
	}
	return tx.Commit()
}

func record(tx *sql.Tx, op Operation, outcome, clientIP string) error {
	about := map[string]any{"operation_id": op.ID}
	if op.Result != nil {
		about["database"], about["owner"], about["source"] = op.Result.Database, op.Result.Owner, op.Result.Source
	}
	return audit.RecordTx(tx, op.Actor, string(op.Action), op.Target, outcome, op.AcceptedRequestID, clientIP, about)
}

// recordEnd writes how a copy ended. An end that nobody knows is looked at again and again
// and stands there once.
func recordEnd(ctx context.Context, tx *sql.Tx, op Operation, to Status) error {
	outcome := "failure"
	switch to {
	case StatusSucceeded:
		outcome = "success"
	case StatusIndeterminate:
		outcome = audit.NoAnswer
	}
	known, err := hasRow(ctx, tx, `SELECT 1 FROM audit_events WHERE request_id = ? AND action = ? AND outcome = ?`, op.AcceptedRequestID, string(op.Action), outcome)
	if err != nil || known {
		return err
	}
	var client sql.NullString
	err = tx.QueryRowContext(ctx, `SELECT client_ip FROM audit_events WHERE request_id = ? AND action = ? AND outcome = 'started'`, op.AcceptedRequestID, string(op.Action)).Scan(&client)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	return record(tx, op, outcome, client.String)
}

func (s store) Transition(ctx context.Context, id string, change Transition) error {
	return s.transition(ctx, id, change, time.Now().UTC())
}

func (s store) Reconcile(ctx context.Context, probe Probe, compensator Compensator, now time.Time) error {
	if now.IsZero() {
		now = time.Now().UTC()
	} else {
		now = now.UTC()
	}
	// Read first, so an operation that becomes unresolved in this pass waits for the next one.
	unresolved, err := s.unresolvedIDs(ctx)
	if err != nil {
		return err
	}
	running, err := s.idsByStatus(ctx, StatusRunning)
	if err != nil {
		return err
	}
	for _, id := range running {
		if err := s.transition(ctx, id, Transition{
			From: StatusRunning,
			To:   StatusInterrupted,
		}, now); err != nil {
			return err
		}
	}
	compensating, err := s.idsByStatus(ctx, StatusCompensating)
	if err != nil {
		return err
	}
	for _, id := range compensating {
		if err := s.finishCompensation(ctx, id, compensator, now, &OperationError{
			Code:    "compensation_incomplete",
			Message: "Compensation did not finish.",
		}); err != nil {
			return err
		}
	}
	interrupted, err := s.idsByStatus(ctx, StatusInterrupted)
	if err != nil {
		return err
	}
	for _, id := range interrupted {
		if err := s.resolveInterrupted(ctx, id, probe, compensator, now); err != nil {
			return err
		}
	}
	for _, id := range unresolved {
		if err := s.retryUnresolved(ctx, id, probe, compensator, now); err != nil {
			return err
		}
	}
	return s.pruneTerminal(ctx, now)
}

const unresolvedMessage = "Redgres could not confirm the cleanup. Check for a leftover copy database and role."

func (s store) resolveInterrupted(ctx context.Context, id string, probe Probe, compensator Compensator, now time.Time) error {
	op, err := s.Get(ctx, id)
	if err != nil {
		return err
	}
	outcome, known := probeDuplicate(ctx, probe, op)
	if !known {
		return s.transition(ctx, id, Transition{
			From:       StatusInterrupted,
			To:         StatusIndeterminate,
			FinishedAt: firstUnresolved(op, now),
			KeepLocks:  true,
			Error:      &OperationError{Code: "probe_indeterminate", Message: "Probe could not determine duplicate state."},
		}, now)
	}
	return s.applyOutcome(ctx, op, outcome, compensator, now)
}

func probeDuplicate(ctx context.Context, probe Probe, op Operation) (ProbeOutcome, bool) {
	if probe == nil {
		return ProbeOutcome{}, false
	}
	outcome, err := probe.DuplicateState(ctx, op)
	return outcome, err == nil && !outcome.Indeterminate
}

// applyOutcome finishes an interrupted operation. PhaseVaulting is stored last, after
// every check, so that phase plus all three objects proves the duplicate completed.
// Before 1.6.3 the vault row came after it. Every other combination is rolled back.
func (s store) applyOutcome(ctx context.Context, op Operation, outcome ProbeOutcome, compensator Compensator, now time.Time) error {
	if !outcome.CloneExists && !outcome.RoleExists {
		return s.transition(ctx, op.ID, Transition{
			From:       StatusInterrupted,
			To:         StatusFailed,
			FinishedAt: &now,
			Error:      &OperationError{Code: "duplicate_incomplete", Message: "Duplicate did not create a database."},
		}, now)
	}
	if op.Phase == PhaseVaulting && outcome.CloneExists && outcome.RoleExists && outcome.VaultRowExists {
		locks, err := s.locksFor(ctx, op.ID)
		if err != nil {
			return err
		}
		result := resultFrom(op, locks)
		return s.transition(ctx, op.ID, Transition{
			From:       StatusInterrupted,
			To:         StatusSucceeded,
			Phase:      PhaseVaulting,
			Result:     &result,
			FinishedAt: &now,
		}, now)
	}
	if err := s.transition(ctx, op.ID, Transition{
		From:  StatusInterrupted,
		To:    StatusCompensating,
		Phase: PhaseCompensating,
	}, now); err != nil {
		return err
	}
	return s.finishCompensation(ctx, op.ID, compensator, now, &OperationError{
		Code:    "duplicate_incomplete",
		Message: "Duplicate was incomplete.",
	})
}

func (s store) finishCompensation(ctx context.Context, id string, compensator Compensator, now time.Time, fail *OperationError) error {
	if compensator != nil {
		op, err := s.Get(ctx, id)
		if err != nil {
			return err
		}
		if err := compensator.CompensateDuplicate(ctx, op); err != nil {
			return s.transition(ctx, id, Transition{
				From:       StatusCompensating,
				To:         StatusIndeterminate,
				Phase:      PhaseCompensating,
				FinishedAt: firstUnresolved(op, now),
				KeepLocks:  true,
				Error:      &OperationError{Code: "compensation_incomplete", Message: "Compensation did not finish."},
			}, now)
		}
	}
	return s.transition(ctx, id, Transition{
		From:       StatusCompensating,
		To:         StatusFailed,
		Phase:      PhaseCompensating,
		FinishedAt: &now,
		Error:      fail,
	}, now)
}

// retryUnresolved gives an indeterminate operation that still holds locks
// another chance. It only inspects and compensates; it never creates anything.
func (s store) retryUnresolved(ctx context.Context, id string, probe Probe, compensator Compensator, now time.Time) error {
	op, err := s.Get(ctx, id)
	if err != nil {
		return err
	}
	if op.Phase == PhaseCompensating {
		if compensator == nil || compensator.CompensateDuplicate(ctx, op) != nil {
			return s.releaseExpired(ctx, op, now)
		}
		return s.transition(ctx, id, Transition{
			From:       StatusIndeterminate,
			To:         StatusFailed,
			FinishedAt: &now,
			Error:      &OperationError{Code: "duplicate_incomplete", Message: "Duplicate was incomplete."},
		}, now)
	}
	outcome, known := probeDuplicate(ctx, probe, op)
	if !known {
		return s.releaseExpired(ctx, op, now)
	}
	if err := s.transition(ctx, id, Transition{From: StatusIndeterminate, To: StatusInterrupted}, now); err != nil {
		return err
	}
	return s.applyOutcome(ctx, op, outcome, compensator, now)
}

// firstUnresolved keeps the time an operation first became unresolved, so
// retries cannot extend ResolveWindow.
func firstUnresolved(op Operation, now time.Time) *time.Time {
	if op.FinishedAt != nil {
		return op.FinishedAt
	}
	return &now
}

// releaseExpired ends the retries of an operation once ResolveWindow has
// passed. Leftovers stay protected by the existence checks of create and
// duplicate, so holding the source any longer would only block the owner.
func (s store) releaseExpired(ctx context.Context, op Operation, now time.Time) error {
	if op.FinishedAt != nil && now.Sub(*op.FinishedAt) < ResolveWindow {
		return nil
	}
	code := "probe_indeterminate"
	if op.Phase == PhaseCompensating {
		code = "compensation_incomplete"
	}
	errorJSON, err := errorJSONFor(StatusIndeterminate, &OperationError{Code: code, Message: unresolvedMessage}, nil)
	if err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `
UPDATE operations SET error_json = ?, updated_at = ? WHERE id = ? AND status = ?`,
		errorJSON, formatTime(now), op.ID, string(StatusIndeterminate)); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM operation_locks WHERE operation_id = ?`, op.ID); err != nil {
		return err
	}
	return tx.Commit()
}

var runningPhaseOrder = map[Phase]int{
	PhaseCloning:               1,
	PhaseTransferringOwnership: 2,
	PhaseVaulting:              3,
}

func (s store) SetPhase(ctx context.Context, id string, phase Phase) error {
	if !validID(id) {
		return ErrInvalidID
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	current, err := getForUpdate(ctx, tx, id)
	if err != nil {
		return err
	}
	next, known := runningPhaseOrder[phase]
	if current.Status != StatusRunning || !known || next < runningPhaseOrder[current.Phase] {
		return ErrIllegalEdge
	}
	if _, err := tx.ExecContext(ctx, `UPDATE operations SET phase = ?, updated_at = ? WHERE id = ?`,
		string(phase), formatTime(time.Now()), id); err != nil {
		return err
	}
	return tx.Commit()
}

func (s store) LockHeld(ctx context.Context, locks []ResourceLock) (bool, error) {
	for _, lock := range locks {
		held, err := hasRow(ctx, s.db, `
SELECT 1 FROM operation_locks WHERE resource_kind = ? AND resource_name = ?`, string(lock.Kind), lock.Name)
		if err != nil || held {
			return held, err
		}
	}
	return false, nil
}

type rowQuerier interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

func hasRow(ctx context.Context, q rowQuerier, query string, args ...any) (bool, error) {
	var one int
	err := q.QueryRowContext(ctx, query, args...).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return err == nil, err
}

func (s store) pruneTerminal(ctx context.Context, now time.Time) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	cutoff := formatTime(now.Add(-TerminalRetention))
	if _, err := tx.ExecContext(ctx, `
DELETE FROM operations
 WHERE status IN ('succeeded','failed','canceled','indeterminate')
   AND finished_at IS NOT NULL
   AND finished_at < ?
   AND id NOT IN (SELECT operation_id FROM operation_locks)`, cutoff); err != nil {
		return err
	}
	rows, err := tx.QueryContext(ctx, `
SELECT id FROM operations
 WHERE status IN ('succeeded','failed','canceled','indeterminate')
   AND id NOT IN (SELECT operation_id FROM operation_locks)
 ORDER BY finished_at ASC, id ASC`)
	if err != nil {
		return err
	}
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			_ = rows.Close()
			return err
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return err
	}
	if err := rows.Close(); err != nil {
		return err
	}
	if overflow := len(ids) - MaxTerminalOperations; overflow > 0 {
		for _, id := range ids[:overflow] {
			if _, err := tx.ExecContext(ctx, `DELETE FROM operations WHERE id = ?`, id); err != nil {
				return err
			}
		}
	}
	return tx.Commit()
}

func (s store) idsByStatus(ctx context.Context, status Status) ([]string, error) {
	return s.selectIDs(ctx, `SELECT id FROM operations WHERE status = ?`, string(status))
}

func (s store) unresolvedIDs(ctx context.Context) ([]string, error) {
	return s.selectIDs(ctx, `
SELECT id FROM operations
 WHERE status = ? AND id IN (SELECT operation_id FROM operation_locks)`, string(StatusIndeterminate))
}

func (s store) selectIDs(ctx context.Context, query string, args ...any) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

func (s store) locksFor(ctx context.Context, id string) ([]ResourceLock, error) {
	rows, err := s.db.QueryContext(ctx, `
SELECT resource_kind, resource_name
  FROM operation_locks
 WHERE operation_id = ?`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var locks []ResourceLock
	for rows.Next() {
		var kind, name string
		if err := rows.Scan(&kind, &name); err != nil {
			return nil, err
		}
		locks = append(locks, ResourceLock{Kind: ResourceKind(kind), Name: name})
	}
	return locks, rows.Err()
}

func resultFrom(op Operation, locks []ResourceLock) DuplicateResult {
	out := DuplicateResult{Database: op.Target}
	for _, lock := range locks {
		if lock.Kind == ResourceRole && out.Owner == "" {
			out.Owner = lock.Name
		}
		if lock.Kind == ResourceDatabase && lock.Name != op.Target {
			out.Source = lock.Name
		}
	}
	return out
}

func (s store) transition(ctx context.Context, id string, change Transition, now time.Time) error {
	if !validID(id) {
		return ErrInvalidID
	}
	if !legalEdge(change.From, change.To) {
		return ErrIllegalEdge
	}
	if change.KeepLocks && change.To != StatusIndeterminate {
		return ErrIllegalEdge
	}
	if err := validateResult(change.Result); err != nil {
		return err
	}
	if err := validateError(change.Error); err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	current, err := getForUpdate(ctx, tx, id)
	if err != nil {
		return err
	}
	if current.Status == change.To {
		return tx.Commit()
	}
	if current.Status != change.From {
		return ErrIllegalEdge
	}
	if change.From == StatusIndeterminate {
		held, err := hasRow(ctx, tx, `SELECT 1 FROM operation_locks WHERE operation_id = ?`, id)
		if err != nil {
			return err
		}
		if !held {
			return ErrIllegalEdge
		}
	}
	if change.To == StatusSucceeded && change.Result == nil {
		return ErrUnsafeResult
	}

	updated := formatTime(now)
	started := nullTime(current.StartedAt)
	if change.StartedAt != nil {
		started = formatTime(*change.StartedAt)
	} else if change.To == StatusRunning && current.StartedAt == nil {
		started = updated
	}
	finished := nullTime(current.FinishedAt)
	if change.FinishedAt != nil {
		finished = formatTime(*change.FinishedAt)
	} else if terminalStatus(change.To) {
		finished = updated
	}
	phase := current.Phase
	if change.Phase != "" {
		phase = change.Phase
	}
	resultJSON, err := resultJSONFor(change.To, change.Result, current.Result)
	if err != nil {
		return err
	}
	errorJSON, err := errorJSONFor(change.To, change.Error, current.Error)
	if err != nil {
		return err
	}

	res, err := tx.ExecContext(ctx, `
UPDATE operations
   SET status = ?, phase = ?, result_json = ?, error_json = ?,
       updated_at = ?, started_at = ?, finished_at = ?
 WHERE id = ? AND status = ?`,
		string(change.To), nullIfEmpty(string(phase)), resultJSON, errorJSON,
		updated, started, finished, id, string(change.From),
	)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return ErrIllegalEdge
	}
	if terminalStatus(change.To) && !change.KeepLocks {
		if _, err := tx.ExecContext(ctx, `DELETE FROM operation_locks WHERE operation_id = ?`, id); err != nil {
			return err
		}
	}
	if terminalStatus(change.To) {
		if change.Result != nil {
			current.Result = change.Result
		}
		if err := recordEnd(ctx, tx, current, change.To); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func getForUpdate(ctx context.Context, tx *sql.Tx, id string) (Operation, error) {
	return scanOperation(tx.QueryRowContext(ctx, operationSelectSQL, id))
}

type rowScanner interface {
	Scan(dest ...any) error
}

func scanOperation(row rowScanner) (Operation, error) {
	var (
		op         Operation
		phase      sql.NullString
		target     sql.NullString
		resultJSON sql.NullString
		errorJSON  sql.NullString
		createdAt  string
		updatedAt  string
		startedAt  sql.NullString
		finishedAt sql.NullString
		action     string
		status     string
	)
	err := row.Scan(
		&op.ID, &action, &status, &op.Actor, &op.AcceptedRequestID, &target, &phase,
		&resultJSON, &errorJSON, &createdAt, &updatedAt, &startedAt, &finishedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return Operation{}, ErrNotFound
	}
	if err != nil {
		return Operation{}, err
	}
	op.Action = Action(action)
	op.Status = Status(status)
	op.Target = target.String
	op.Phase = Phase(phase.String)
	created, err := parseTime(createdAt)
	if err != nil {
		return Operation{}, err
	}
	op.CreatedAt = created
	updated, err := parseTime(updatedAt)
	if err != nil {
		return Operation{}, err
	}
	op.UpdatedAt = updated
	if startedAt.Valid {
		t, err := parseTime(startedAt.String)
		if err != nil {
			return Operation{}, err
		}
		op.StartedAt = &t
	}
	if finishedAt.Valid {
		t, err := parseTime(finishedAt.String)
		if err != nil {
			return Operation{}, err
		}
		op.FinishedAt = &t
	}
	if resultJSON.Valid && resultJSON.String != "" {
		var result DuplicateResult
		if err := json.Unmarshal([]byte(resultJSON.String), &result); err != nil {
			return Operation{}, err
		}
		if err := checkResult(result); err != nil {
			return Operation{}, err
		}
		op.Result = &result
	}
	if errorJSON.Valid && errorJSON.String != "" && (op.Status == StatusFailed || op.Status == StatusIndeterminate) {
		var opErr OperationError
		if err := json.Unmarshal([]byte(errorJSON.String), &opErr); err != nil {
			return Operation{}, err
		}
		if err := checkError(opErr); err != nil {
			return Operation{}, err
		}
		op.Error = &opErr
	}
	return op, nil
}

func legalEdge(from, to Status) bool {
	switch from {
	case StatusQueued:
		return to == StatusRunning || to == StatusCanceled
	case StatusRunning:
		return to == StatusSucceeded || to == StatusFailed || to == StatusCompensating || to == StatusInterrupted
	case StatusCompensating:
		return to == StatusFailed || to == StatusIndeterminate
	case StatusInterrupted:
		return to == StatusSucceeded || to == StatusFailed || to == StatusCompensating || to == StatusIndeterminate
	case StatusIndeterminate:
		// Only while the operation still holds its locks; see transition.
		return to == StatusInterrupted || to == StatusFailed
	default:
		return false
	}
}

func terminalStatus(status Status) bool {
	switch status {
	case StatusSucceeded, StatusFailed, StatusCanceled, StatusIndeterminate:
		return true
	default:
		return false
	}
}

func resultJSONFor(to Status, next *DuplicateResult, current *DuplicateResult) (any, error) {
	chosen := next
	if chosen == nil {
		chosen = current
	}
	if to == StatusSucceeded && chosen == nil {
		return nil, ErrUnsafeResult
	}
	if chosen == nil {
		return nil, nil
	}
	if err := checkResult(*chosen); err != nil {
		return nil, err
	}
	raw, err := json.Marshal(*chosen)
	if err != nil {
		return nil, err
	}
	return string(raw), nil
}

func errorJSONFor(to Status, next *OperationError, current *OperationError) (any, error) {
	chosen := next
	if chosen == nil {
		chosen = current
	}
	if to != StatusFailed && to != StatusIndeterminate {
		return nil, nil
	}
	if chosen == nil {
		return nil, nil
	}
	if err := checkError(*chosen); err != nil {
		return nil, err
	}
	raw, err := json.Marshal(*chosen)
	if err != nil {
		return nil, err
	}
	return string(raw), nil
}

func nullTime(t *time.Time) any {
	if t == nil {
		return nil
	}
	return formatTime(*t)
}

func validID(id string) bool {
	if len(id) != 32 {
		return false
	}
	for _, c := range id {
		if c >= '0' && c <= '9' || c >= 'a' && c <= 'f' {
			continue
		}
		return false
	}
	return true
}

func validateLocks(locks []ResourceLock) error {
	for _, lock := range locks {
		switch lock.Kind {
		case ResourceDatabase, ResourceRole, ResourceRedisUser:
		default:
			return ErrConflict
		}
		if strings.TrimSpace(lock.Name) == "" {
			return ErrConflict
		}
	}
	return nil
}

func validateResult(result *DuplicateResult) error {
	if result == nil {
		return nil
	}
	return checkResult(*result)
}

func validateError(opErr *OperationError) error {
	if opErr == nil {
		return nil
	}
	return checkError(*opErr)
}

func checkResult(result DuplicateResult) error {
	raw, err := json.Marshal(result)
	if err != nil {
		return err
	}
	return checkResultJSON(raw)
}

func checkResultJSON(raw []byte) error {
	keys, err := jsonObjectKeys(raw)
	if err != nil {
		return ErrUnsafeResult
	}
	if len(keys) != 3 || !keys["database"] || !keys["owner"] || !keys["source"] {
		return ErrUnsafeResult
	}
	for key := range keys {
		if unsafeJSONKey(key) {
			return ErrUnsafeResult
		}
	}
	var result DuplicateResult
	if err := json.Unmarshal(raw, &result); err != nil {
		return ErrUnsafeResult
	}
	if unsafeResultValue(result.Database) || unsafeResultValue(result.Owner) || unsafeResultValue(result.Source) {
		return ErrUnsafeResult
	}
	return nil
}

func checkError(opErr OperationError) error {
	raw, err := json.Marshal(opErr)
	if err != nil {
		return err
	}
	keys, err := jsonObjectKeys(raw)
	if err != nil {
		return err
	}
	for key := range keys {
		if key != "code" && key != "message" && key != "fields" {
			return ErrUnsafeError
		}
		if unsafeJSONKey(key) {
			return ErrUnsafeError
		}
	}
	if unsafeResultValue(opErr.Code) || unsafeResultValue(opErr.Message) || looksLikeRawErrorDump(opErr.Message) {
		return ErrUnsafeError
	}
	for key, value := range opErr.Fields {
		if unsafeJSONKey(key) || unsafeResultValue(value) || looksLikeRawErrorDump(value) {
			return ErrUnsafeError
		}
	}
	return nil
}

func jsonObjectKeys(raw []byte) (map[string]bool, error) {
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(raw, &obj); err != nil {
		return nil, err
	}
	keys := make(map[string]bool, len(obj))
	for key := range obj {
		keys[key] = true
	}
	return keys, nil
}

func unsafeJSONKey(key string) bool {
	lower := strings.ToLower(key)
	for _, needle := range []string{
		"password", "token", "csrf", "secret", "cookie", "authorization",
		"credential", "url", "session", "tunnel", "private", "cipher",
	} {
		if strings.Contains(lower, needle) {
			return true
		}
	}
	return false
}

func unsafeResultValue(value string) bool {
	lower := strings.ToLower(value)
	if strings.Contains(lower, "postgres://") ||
		strings.Contains(lower, "postgresql://") ||
		strings.Contains(lower, "redis://") ||
		strings.Contains(lower, "rediss://") ||
		strings.Contains(lower, "canary-secret") {
		return true
	}
	if looksLikeCiphertext(value) || looksLikePrivateKey(value) || looksLikeSQLWithValues(value) {
		return true
	}
	return false
}

func looksLikeCiphertext(value string) bool {
	if strings.HasPrefix(value, "gAAAA") && len(value) >= 80 {
		return true
	}
	if len(value) < 80 {
		return false
	}
	for _, c := range value {
		if (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '+' || c == '/' || c == '-' || c == '_' || c == '=' {
			continue
		}
		return false
	}
	return true
}

func looksLikePrivateKey(value string) bool {
	upper := strings.ToUpper(value)
	return strings.Contains(upper, "BEGIN") && strings.Contains(upper, "PRIVATE KEY")
}

func looksLikeSQLWithValues(value string) bool {
	lower := strings.ToLower(value)
	hasSQL := strings.Contains(lower, "insert ") ||
		strings.Contains(lower, "update ") ||
		strings.Contains(lower, "delete ") ||
		strings.Contains(lower, "select ")
	return hasSQL && (strings.Contains(value, "'") || strings.Contains(value, "\""))
}

func looksLikeRawErrorDump(value string) bool {
	lower := strings.ToLower(value)
	return strings.Contains(lower, "sqlstate") ||
		strings.Contains(lower, "pq: ") ||
		strings.Contains(lower, "goroutine ") ||
		strings.Contains(value, "\n")
}

func isConstraint(err error) bool {
	var se *sqlite.Error
	if errors.As(err, &se) && se.Code()&0xff == 19 {
		return true
	}
	return strings.Contains(strings.ToLower(err.Error()), "constraint failed")
}

func parseTime(value string) (time.Time, error) {
	t, err := time.Parse(time.RFC3339Nano, value)
	if err != nil {
		return time.Time{}, fmt.Errorf("parse operation time: %w", err)
	}
	return t.UTC(), nil
}

func formatTime(t time.Time) string {
	return t.UTC().Format(time.RFC3339Nano)
}

func nullIfEmpty(v string) any {
	if v == "" {
		return nil
	}
	return v
}
