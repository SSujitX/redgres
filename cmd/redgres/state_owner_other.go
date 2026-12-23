//go:build !unix

package main

import (
	"context"
	"errors"
	"io"
)

const serviceAccount = "redgres"

// Only a Linux server has the account of the service.
func serviceControls(string) (bool, error) { return false, nil }

func runAsService(context.Context, io.Reader, ...string) ([]byte, error) {
	return nil, errors.New("this runs on Linux only")
}
