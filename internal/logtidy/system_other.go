//go:build !linux

package logtidy

import (
	"errors"
	"io/fs"
	"os"
	"time"
)

// The job runs only on Linux; these keep the packages that use this one
// buildable and testable elsewhere.

const openSafely = 0

var errNotLinux = errors.New("only on Linux")

func links(fs.FileInfo) uint64 { return 1 }

func allocated(info fs.FileInfo) int64 { return info.Size() }

func changed(info fs.FileInfo) time.Time { return info.ModTime() }

func tryLock(*os.File) (bool, error) { return false, errNotLinux }

func dress(*os.File, fs.FileInfo, time.Time) error { return errNotLinux }

func release(*os.File, int64, int64) error { return errNotLinux }

func setAttribute(*os.File, string, []byte) error { return errNotLinux }

func attribute(*os.File, string, []byte) (int, error) { return 0, errNotLinux }
