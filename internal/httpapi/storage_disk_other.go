//go:build !linux

package httpapi

func diskOf(string) *storageDisk { return nil }
