//go:build !linux

package termui

import (
	"errors"
	"os"
)

// Redgres runs on Linux.
func quietTerminal(int) (func(), error) { return nil, errors.ErrUnsupported }

func sizeOf(*os.File) func() (cols, rows int) { return nil }
