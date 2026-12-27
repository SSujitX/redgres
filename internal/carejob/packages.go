package carejob

import (
	"context"
	"errors"
	"regexp"

	"github.com/SSujitX/redgres/internal/servercare"
)

// packages is the package manager of the system: apt.go for Ubuntu and Debian,
// dnf.go for AlmaLinux.
//
// An update is a list of packages in exact versions. A package that is new has no
// From. One whose installation was cut short has the same From and To: every
// installation finishes it.
type packages interface {
	// Refresh fetches the lists of the package servers.
	Refresh(ctx context.Context) error
	// Updates says what these lists offer for this server. It changes nothing.
	Updates(ctx context.Context) (updates, error)
	// Unused lists what nothing needs any more, without anything that the services
	// here or the start of the server depend on.
	Unused(ctx context.Context) ([]unused, error)
	// Automatic reports whether the system installs security updates by itself.
	Automatic(ctx context.Context) bool
	// Reboot reports whether an update waits for a restart of the server, and which
	// packages do.
	Reboot(ctx context.Context) (needed bool, names []string)

	// Offer says what installing these packages, which are not here, would do in all,
	// in the newest versions that the lists have: every package of it, with Restarts for
	// one that takes a service down, and how much there is to download, or 0 when the
	// package manager does not say. It changes nothing and fetches nothing. It fails
	// with errNotOffered when the lists do not have a package, or not all that it needs.
	Offer(ctx context.Context, names []string) (all []servercare.Package, download int64, err error)

	// Resolve says what an installation of these packages would do in all. chosen
	// names, here and below, the new packages that the owner asked for by name
	// (ADR-028). An update names none.
	Resolve(ctx context.Context, want []servercare.Package, chosen ...string) ([]servercare.Package, error)
	// Fits fails when there is not enough room on the disk.
	Fits(ctx context.Context, all []servercare.Package, chosen ...string) error
	Download(ctx context.Context, all []servercare.Package, chosen ...string) error
	// Install takes what Resolve said, and only what was downloaded. After every wait
	// for another program it makes sure that nothing else would happen, and otherwise
	// fails with FailedChanged. It never removes a package. The new ones count as
	// installed automatically, so that a clean-up finds them when nothing needs them
	// any more. Only the chosen ones count as chosen by hand.
	Install(ctx context.Context, all []servercare.Package, chosen ...string) error
	// Counted are the lines that the package manager prints once for every package
	// that it has fetched, and once for every package that it has set up.
	Counted() (fetched, setUp *regexp.Regexp)
	// Done counts the packages that are installed in the wanted version.
	Done(ctx context.Context, want []servercare.Package) (int, error)
	// Tidy removes the files that Download fetched.
	Tidy()

	// Remove removes these packages and no others. It keeps other installations out,
	// and once it does, it fails with FailedChanged when Unused does not list all of
	// them any more.
	Remove(ctx context.Context, list []unused) error
	// Downloads lists installation files that were left behind.
	Downloads() ([]File, error)
	RemoveDownloads(ctx context.Context, files []File) (int, int64, error)

	// Idle waits until no other program installs packages.
	Idle(ctx context.Context) error
}

// errNotOffered is the answer of Offer when the package sources of this server cannot
// give what was asked for. A look tells the owner so. Anywhere else it is a failure
// of the packages.
var errNotOffered = fail(servercare.FailedPackages, errors.New("the package sources do not offer it, or not all that it needs"))

type updates struct {
	Packages []servercare.Package // sorted by name
	HeldBack []string
	// These are never set by a package manager.
	RedisUnknown, RedisUsers bool
}

type unused struct {
	Name    string
	Version string
	Bytes   int64
}
