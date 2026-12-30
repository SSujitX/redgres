//go:build !linux

package backupops

import (
	"errors"
	"io/fs"
	"math"
	"os"
	"os/exec"
)

// The backup command runs only on Linux; these keep the package buildable and
// its platform-independent tests runnable elsewhere.

const openNoFollow = 0

var errLocked = errors.New("lock is held")

var imagesToDisk = func(string) {}

func lockFile(*os.File) error                     { return nil }
func ownerOf(fs.FileInfo) int                     { return -1 }
func linksOf(fs.FileInfo) uint64                  { return 1 }
func ownLike(*os.File, fs.FileInfo, string) error { return nil }
func diskFree(string) (int64, uint64, error)      { return math.MaxInt64, 0, nil }
func availableMemory() (int64, error)             { return math.MaxInt64, nil }
func confine(*exec.Cmd, *account)                 {}
func killGroup(*exec.Cmd)                         {}
func isolate(*exec.Cmd)                           {}
func killAccount(int) error                       { return nil }

// RunSandbox exists only on Linux.
func RunSandbox([]string) error { return errors.New("sandbox: only available on Linux") }
