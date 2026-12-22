package postgresadmin

import (
	"context"

	"github.com/SSujitX/redgres/internal/operations"
)

type duplicateProbe struct {
	svc *Service
}

// NewDuplicateProbe reports the clone and role only when the marker proves that
// the operation made them. The vault row is checked for existence, never decrypted.
func NewDuplicateProbe(svc *Service) operations.Probe {
	return duplicateProbe{svc: svc}
}

func (p duplicateProbe) DuplicateState(ctx context.Context, op operations.Operation) (operations.ProbeOutcome, error) {
	if p.svc == nil || p.svc.catalog == nil {
		return operations.ProbeOutcome{Indeterminate: true}, nil
	}
	database, owner, _, ok := duplicateTargetNames(op)
	if !ok || op.ID == "" {
		return operations.ProbeOutcome{Indeterminate: true}, nil
	}
	ctx, cancel := context.WithTimeout(ctx, readTimeout)
	defer cancel()
	marker, exists, err := p.svc.catalog.RoleMarker(ctx, owner)
	if err != nil {
		return operations.ProbeOutcome{}, ErrUnavailable
	}
	role := exists && marker == duplicateMarker(op.ID)
	databaseOwner, exists, err := p.svc.catalog.DatabaseOwner(ctx, database)
	if err != nil {
		return operations.ProbeOutcome{}, ErrUnavailable
	}
	saved, err := p.svc.catalog.SavedRoleNames(ctx, []string{owner})
	if err != nil {
		return operations.ProbeOutcome{}, ErrUnavailable
	}
	_, vault := saved[owner]
	return operations.ProbeOutcome{
		CloneExists:    role && exists && databaseOwner == owner,
		RoleExists:     role,
		VaultRowExists: vault,
	}, nil
}

func duplicateTargetNames(op operations.Operation) (database, owner, source string, ok bool) {
	if op.Result != nil {
		database = op.Result.Database
		owner = op.Result.Owner
		source = op.Result.Source
	}
	if database == "" {
		database = op.Target
	}
	if database == "" || owner == "" {
		return "", "", "", false
	}
	return database, owner, source, true
}
