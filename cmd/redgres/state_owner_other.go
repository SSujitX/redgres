//go:build !unix

package main

import (
	"context"
	"errors"
)

func runAsService(context.Context, ...string) ([]byte, error) {
	return nil, errors.New("the terminal runs on Linux only")
}
