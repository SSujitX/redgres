package carejob

import (
	"context"
	"io"
	"io/fs"
	"time"

	"github.com/SSujitX/redgres/internal/hostsystem"
)

// System is all that the job reads and changes on the server, apart from what the
// programs do that it starts.
type System interface {
	// Lock waits until no other run of the job is left.
	Lock(ctx context.Context) (unlock func(), err error)
	Boot() (Boot, error)

	// Request reads what the console asked for. It refuses anything but a small
	// regular file of the console, and never waits.
	Request() ([]byte, error)
	// DropRequest removes it. It returns fs.ErrNotExist when somebody else did. A
	// folder with something in it is only moved out of the way; kept is where to.
	DropRequest() (kept string, err error)

	// Read refuses a file that others than root can write.
	Read(path string) ([]byte, error)
	// Write replaces a file in one step that also survives a power cut.
	Write(path string, body []byte, mode fs.FileMode) error
	Remove(path string) error
	Exists(path string) bool
	// Output empties the output of the last run and opens it. The console may read
	// it, other accounts may not.
	Output() (OutputFile, error)

	// Files lists the regular files that stand in a directory itself, Folders the
	// directories.
	Files(dir string) ([]File, error)
	Folders(dir string) ([]string, error)
	// Delete removes a file only when it is still the one that was listed.
	Delete(dir string, file File) error
	// Free says how much ordinary programs may still write, and on which device.
	Free(path string) (device uint64, bytes int64, err error)

	// FileCache says how much memory holds copies of files, or -1 where the kernel
	// cannot be asked to give it back.
	FileCache() int64
	// DropFileCache gives it back. What still has to be written to the disk and what
	// programs hold stays, so nothing is lost and no program notices more than reads
	// that take longer for a while.
	DropFileCache() error

	// TryLock takes the lock of a package manager. It returns nil when another
	// program holds it.
	TryLock(path string) (unlock func(), err error)

	// Run starts a program and writes what it says to out. When ctx ends, the
	// program and its children are asked to stop, and killed after a while.
	Run(ctx context.Context, out io.Writer, env []string, program string, args ...string) error
	Family() hostsystem.Family
	// Kernel is the release of the running kernel, such as 6.8.0-51-generic.
	Kernel() string
	// Outdated reports whether a process of this control group runs from files that
	// were replaced or removed.
	Outdated(cgroup string) bool
	// Get fetches a small public document.
	Get(ctx context.Context, url string) ([]byte, error)
	// LeadsTo returns the address that a public page leads to, and does not go there.
	LeadsTo(ctx context.Context, url string) (string, error)
}

// Boot is one start of the server.
type Boot struct {
	ID    string // of the kernel
	Since time.Time
	// Mark differs for every start, also in a container, where the kernel and its
	// ID stay the same.
	Mark string
}

type File struct {
	Name    string
	Bytes   int64
	Changed time.Time
}

// OutputFile is what a run writes while it works.
type OutputFile interface {
	io.WriterAt
	Truncate(size int64) error
	Close() error
}
