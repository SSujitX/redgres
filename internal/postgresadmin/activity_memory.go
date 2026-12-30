package postgresadmin

import (
	"cmp"
	"context"
	"slices"
)

// MemoryActivity is the part of MemoryCatalog behind the page Activity.
type MemoryActivity struct {
	Activity    ActivityFacts
	ActivityErr error
	// Signals are the sessions that were asked to stop, "cancel" or "end" before the id.
	Signals   []string
	SignalErr error
	// Unmoved leaves a session in the list after its signal, like a query that does not
	// look for one.
	Unmoved   bool
	Times     StatementTimes
	TimesErr  error
	Sizes     []DatabaseSize
	SizesErr  error
	Uses      map[string][]TableUse
	UsesErr   map[string]error
	Measured  []string // the databases that were measured, in this order
	BeforeEnd func()   // runs between the question and the signal
	LocksUsed LockUse
	LocksErr  error
}

func (m *MemoryActivity) ActivityNow(context.Context) (ActivityFacts, error) {
	return m.Activity, m.ActivityErr
}

func (m *MemoryActivity) find(id SessionID) int {
	return slices.IndexFunc(m.Activity.Sessions, func(one SessionFacts) bool {
		return one.PID == id.PID && one.BackendStart == id.BackendStart
	})
}

func (m *MemoryActivity) SessionNow(ctx context.Context, id SessionID) (SessionFacts, error) {
	if err := cmp.Or(m.ActivityErr, ctx.Err()); err != nil {
		return SessionFacts{}, err
	}
	at := m.find(id)
	if at < 0 {
		return SessionFacts{}, ErrNotFound
	}
	return m.Activity.Sessions[at], nil
}

func (m *MemoryActivity) CancelQuery(ctx context.Context, id SessionID) (bool, error) {
	return m.signal(ctx, "cancel", id, id.sameQuery)
}

func (m *MemoryActivity) EndSession(ctx context.Context, id SessionID) (bool, error) {
	return m.signal(ctx, "end", id, id.sameTransaction)
}

func (m *MemoryActivity) signal(ctx context.Context, what string, id SessionID, same func(SessionFacts) bool) (bool, error) {
	if m.BeforeEnd != nil {
		m.BeforeEnd()
	}
	if err := cmp.Or(m.SignalErr, ctx.Err()); err != nil {
		return false, err
	}
	at := m.find(id)
	if at < 0 || !same(m.Activity.Sessions[at]) {
		return false, nil
	}
	m.Signals = append(m.Signals, what+" "+id.String())
	if !m.Unmoved {
		m.Activity.Sessions = slices.Delete(slices.Clone(m.Activity.Sessions), at, at+1)
	}
	return true, nil
}

func (m *MemoryActivity) StatementTimes(context.Context) (StatementTimes, error) {
	return m.Times, m.TimesErr
}

func (m *MemoryActivity) DatabaseSizes(context.Context) ([]DatabaseSize, error) {
	return slices.Clone(m.Sizes), m.SizesErr
}

func (m *MemoryActivity) LargestTables(_ context.Context, database string, _ int) ([]TableUse, error) {
	m.Measured = append(m.Measured, database)
	return m.Uses[database], m.UsesErr[database]
}

func (m *MemoryActivity) LockUse(context.Context) (LockUse, error) { return m.LocksUsed, m.LocksErr }
