//go:build !linux

package localpeertest

import "errors"

func setAccount(int) error { return errors.ErrUnsupported }
