package postgresadmin

import (
	"context"

	"github.com/SSujitX/redgres/internal/operations"
)

// OperationLocks reports resources held by a durable operation. operations.Store satisfies it.
type OperationLocks interface {
	LockHeld(ctx context.Context, locks []operations.ResourceLock) (bool, error)
}

// UseOperationLocks makes every mutation respect durable operation locks.
func (s *Service) UseOperationLocks(locks OperationLocks) {
	s.lockMu.Lock()
	defer s.lockMu.Unlock()
	s.operationLocks = locks
}

type mutation int

const (
	mutationCreate mutation = iota
	mutationRotate
	mutationRowDelete
	mutationRowEdit
	mutationTruncate
	mutationDrop
	mutationDuplicate
	mutationLimit
)

func (m mutation) inProgress() error {
	switch m {
	case mutationRotate:
		return ErrOperationInProgress
	case mutationTruncate:
		return TruncateInProgress{}
	case mutationDrop:
		return DropInProgress{}
	case mutationDuplicate:
		return DuplicateInProgress{}
	default:
		return MutationInProgress{}
	}
}

// resource is one lockable name. Shared holders exclude only exclusive ones, so
// two row changes, or a row change and a rotation, can run in one database.
type resource struct {
	operations.ResourceLock
	shared bool
}

func databaseResource(name string) resource {
	return resource{ResourceLock: operations.ResourceLock{Kind: operations.ResourceDatabase, Name: name}}
}

func sharedDatabaseResource(name string) resource {
	res := databaseResource(name)
	res.shared = true
	return res
}

func roleResource(name string) resource {
	return resource{ResourceLock: operations.ResourceLock{Kind: operations.ResourceRole, Name: name}}
}

type heldResource struct {
	by     mutation
	shared bool
	count  int
}

// lock takes every resource or none. The durable lock check happens under the
// same mutex as the in-memory check: EnqueueDuplicate inserts durable locks
// under it too, so a mutation and an enqueue can never both pass.
func (s *Service) lock(ctx context.Context, by mutation, resources ...resource) (func(), error) {
	s.lockMu.Lock()
	defer s.lockMu.Unlock()
	if err := s.conflictLocked(resources); err != nil {
		return nil, err
	}
	// The worker's own duplicate already owns its durable locks.
	if by != mutationDuplicate && s.operationLocks != nil {
		names := make([]operations.ResourceLock, 0, len(resources))
		for _, res := range resources {
			names = append(names, res.ResourceLock)
		}
		held, err := s.operationLocks.LockHeld(ctx, names)
		if err != nil {
			return nil, ErrUnavailable
		}
		if held {
			return nil, DuplicateInProgress{}
		}
	}
	if s.held == nil {
		s.held = map[operations.ResourceLock]*heldResource{}
	}
	for _, res := range resources {
		if current, ok := s.held[res.ResourceLock]; ok {
			current.count++
			continue
		}
		s.held[res.ResourceLock] = &heldResource{by: by, shared: res.shared, count: 1}
	}
	return func() { s.unlock(resources) }, nil
}

func (s *Service) conflictLocked(resources []resource) error {
	for _, res := range resources {
		if current, ok := s.held[res.ResourceLock]; ok && !(current.shared && res.shared) {
			return current.by.inProgress()
		}
	}
	return nil
}

func (s *Service) unlock(resources []resource) {
	s.lockMu.Lock()
	defer s.lockMu.Unlock()
	for _, res := range resources {
		current, ok := s.held[res.ResourceLock]
		if !ok {
			continue
		}
		if current.count--; current.count == 0 {
			delete(s.held, res.ResourceLock)
		}
	}
}

// EnqueueDuplicate runs insert, which must store the durable locks, only while
// no mutation is using the source, the copy, or the new role.
func (s *Service) EnqueueDuplicate(ctx context.Context, source, database, owner string, insert func(context.Context) error) error {
	if s == nil {
		return ErrUnavailable
	}
	s.lockMu.Lock()
	defer s.lockMu.Unlock()
	if err := s.conflictLocked(duplicateResources(source, database, owner)); err != nil {
		return err
	}
	return insert(ctx)
}

func duplicateResources(source, database, owner string) []resource {
	return []resource{databaseResource(source), databaseResource(database), roleResource(owner)}
}
