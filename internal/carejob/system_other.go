//go:build !linux

package carejob

import (
	"context"
	"errors"
)

// Host exists on Linux only.
type Host struct{ System }

func (Host) Exists(string) bool { return false }

func (Host) Lock(context.Context) (func(), error) {
	return nil, errors.New("this job runs on Linux only")
}
