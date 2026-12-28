//go:build !unix

package copies

import "io/fs"

func OfTheConsole(fs.FileInfo) error { return nil }

func HandedOver(fs.FileInfo) error { return nil }
