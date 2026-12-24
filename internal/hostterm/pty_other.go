//go:build !linux

package hostterm

import "errors"

func startShell(int, int) (Shell, error) {
	return nil, errors.New("the terminal runs on Linux only")
}
