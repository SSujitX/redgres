//go:build !unix

package hostterm

import "io/fs"

func private(fs.FileInfo) error { return nil }
