package carejob

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"regexp"
	"slices"
	"strings"

	"github.com/SSujitX/redgres/internal/pgextensions"
	"github.com/SSujitX/redgres/internal/servercare"
)

const (
	// What the installer wrote down for a full uninstall (deploy/lib/state.sh): what was
	// on this server before Redgres, with "end" as the last line, and the packages that
	// came since.
	recordBefore  = "/var/lib/redgres-install/before"
	recordBrought = "/var/lib/redgres-install/brought"
	// recordAsked stands before the name of a package that an installation named.
	recordAsked = "asked "
)

// offers says, for every extension of the fixed list, whether its files are here,
// and otherwise what an installation would bring. plans has the number of each such
// installation by the name of the extension.
//
// It asks the package manager once for every extension that can be installed, and
// fetches nothing. When that cannot say it now, the answer of the look before stays.
func (j *Job) offers(ctx context.Context, pg cluster) (found []servercare.Extension, plans map[string]string) {
	family := j.sys.Family()
	plans = map[string]string{}
	var before func(servercare.Extension) servercare.Extension
	warned := false
	for _, entry := range pgextensions.All() {
		e := servercare.Extension{Name: entry.Name, Installed: j.sys.Exists(entry.Control(family, pg.major))}
		names := entry.Packages(family, pg.major)
		switch {
		case e.Installed, j.packages == nil:
		case len(names) == 0:
			// A part of PostgreSQL that the packages of this server leave out.
			e.Why = servercare.WhySources
		case before != nil:
			e = before(e)
		default:
			all, bytes, err := j.packages.Offer(ctx, names)
			// The package with the library is asked for first, and it stands for the rest.
			asked := -1
			for _, name := range names {
				if asked = slices.IndexFunc(all, func(p servercare.Package) bool { return p.Name == name }); asked >= 0 {
					break
				}
			}
			switch {
			case errors.Is(err, errNotOffered):
				e.Why = servercare.WhySources
			case err != nil:
				known := j.offersBefore(pg, plans)
				e = known(e)
				// Another program at work, no lists or no time: the next question would
				// end the same way.
				if reason := reasonOf(err); ctx.Err() != nil || reason == servercare.FailedBusy || reason == servercare.FailedOffline {
					before = known
				} else if !warned {
					// Once for a look: the others would say the same.
					j.log.Warn("what an extension would install is not known", "extension", entry.Name, "error", err)
					warned = true
				}
			case asked < 0:
				// Its packages are here and its files are not. Nothing from the package
				// sources changes that.
				e.Why = servercare.WhySources
			case disturbs(all):
				e.Why = servercare.WhyUpdate
			default:
				e.Package, e.Version = all[asked].Name, all[asked].To
				e.Count, e.Bytes, e.Plan = len(all), bytes, digest(all)
				plans[e.Name] = e.Plan
			}
		}
		found = append(found, e)
	}
	return found, plans
}

// disturbs says that an installation would do more than add packages: it would
// change one that is installed, or take a service down. An update does that, with
// the owner's word for it, and never the installation of an extension (ADR-028).
func disturbs(all []servercare.Package) bool {
	return slices.ContainsFunc(all, func(p servercare.Package) bool { return p.From != "" || len(p.Restarts) > 0 })
}

// offersBefore gives an extension that is not installed what the look before said
// about it. An offer is only kept with its number, so that the owner can still agree
// to exactly that list; the installation asks the package manager again anyway.
func (j *Job) offersBefore(pg cluster, plans map[string]string) func(servercare.Extension) servercare.Extension {
	old, agreed := j.lastState(), j.details().Extensions
	return func(e servercare.Extension) servercare.Extension {
		i := slices.IndexFunc(old.Extensions, func(o servercare.Extension) bool { return o.Name == e.Name })
		if old.PostgresMajor != pg.major || i < 0 || old.Extensions[i].Installed {
			return e
		}
		switch o := old.Extensions[i]; {
		case o.Why != "":
			e.Why = o.Why
		case o.Plan != "" && o.Plan == agreed[e.Name]:
			e.Package, e.Version, e.Count, e.Bytes, e.Plan = o.Package, o.Version, o.Count, o.Bytes, o.Plan
			plans[e.Name] = o.Plan
		}
		return e
	}
}

// extensionInstall installs the packages of one extension exactly as the last look
// found them (ADR-028, points 4 to 6). It adds packages and does nothing else: no
// package that is here changes, no service goes down, and PostgreSQL is not
// restarted.
func (j *Job) extensionInstall(ctx context.Context, boot Boot, pg cluster, entry pgextensions.Extension) error {
	if j.packages == nil {
		return noPackages()
	}
	family := j.sys.Family()
	names, control := entry.Packages(family, pg.major), entry.Control(family, pg.major)
	if len(names) == 0 {
		// It is a part of PostgreSQL, and no package of its own brings it.
		return fail(servercare.FailedInvalid, servercare.ErrInvalid)
	}
	j.step(servercare.StepLooking)
	agreed := j.details().Extensions[entry.Name]
	if agreed == "" || agreed != j.run.Plan || j.sys.Exists(control) {
		return j.changed(ctx, boot)
	}
	all, _, err := j.packages.Offer(ctx, names)
	if err != nil && !errors.Is(err, errNotOffered) {
		return err
	}
	if err != nil || digest(all) != agreed || disturbs(all) {
		return j.changed(ctx, boot)
	}
	if err := j.packages.Fits(ctx, all, names...); err != nil {
		return err
	}
	fetched, setUp := j.packages.Counted()

	j.run.Total = 2 * len(all)
	j.step(servercare.StepDownloading)
	if err := j.fetch(ctx, boot, entry.Name, agreed, fetched, all, names); err != nil {
		return err
	}
	j.forget()
	j.step(servercare.StepInstalling)
	// From here on the package manager must come to its end, also when the job is
	// asked to stop.
	critical := context.WithoutCancel(ctx)
	// Ahead of it, as the installer does: after a run that was cut off nobody would
	// write it any more.
	noted, unknown := j.record(all, names)
	if unknown != nil {
		j.log.Warn("the packages of an extension are not in the record of the installer", "extension", entry.Name, "error", unknown)
		fmt.Fprintln(j.out, "These packages are not in the list of what came with Redgres. An uninstall of Redgres will leave them here.")
	}
	end := j.half(setUp, len(all), len(all))
	err = j.packages.Install(critical, all, names...)
	end(err == nil)
	j.packages.Tidy()
	err = errors.Join(err, j.count(critical, all))
	if err == nil && !j.sys.Exists(control) {
		err = fail(servercare.FailedPackages, fmt.Errorf("the packages are installed, and %s is not there", control))
	}
	if j.run.Updated < len(all) {
		if err := j.unrecord(critical, all, noted); err != nil {
			j.log.Warn("the record of the installer names packages that were not installed", "extension", entry.Name, "error", err)
		}
	}
	j.lookAgain(critical, boot)
	return err
}

// fetch downloads all, and makes sure that installing it still means the same.
func (j *Job) fetch(ctx context.Context, boot Boot, extension, agreed string, fetched *regexp.Regexp, all []servercare.Package, names []string) error {
	end := j.half(fetched, 0, len(all))
	err := j.packages.Download(ctx, all, names...)
	end(err == nil)
	if err != nil {
		j.packages.Tidy()
		if reasonOf(err) != servercare.FailedOffline || ctx.Err() != nil {
			return err
		}
		// Package servers drop old versions. New lists tell that from a server that
		// does not answer.
		if j.look(ctx, boot, true) == nil && j.details().Extensions[extension] != agreed {
			return errChanged
		}
		return err
	}
	// The lists may be new ones by now.
	now, err := j.packages.Resolve(ctx, all, names...)
	if ctx.Err() != nil {
		j.packages.Tidy()
		return ctx.Err()
	}
	if err != nil || !slices.EqualFunc(now, all, same) {
		j.packages.Tidy()
		return errors.Join(j.changed(ctx, boot), err)
	}
	return nil
}

// record adds the packages that are new on this server to the list of what came
// with Redgres, so that a full uninstall takes them along, and "asked NAME" for
// those that the installation named: the package manager has them as chosen by hand,
// and the uninstaller would take that for the owner's choice.
//
// Without a complete list of what was here first there is no record to add to. The
// uninstaller reads the list only as a file of root that nobody else can read, and
// that is how it is written. It returns the lines that are new.
func (j *Job) record(all []servercare.Package, names []string) (added []string, err error) {
	before, err := j.sys.Read(recordBefore)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil // Redgres 1.3 and older, or the application alone
	}
	if err != nil {
		return nil, err
	}
	if last := strings.TrimSuffix(string(before), "\n"); last[strings.LastIndexByte(last, '\n')+1:] != "end" {
		return nil, nil // an installation that was cut off before it knew what was here
	}
	lines, err := j.recorded()
	if err != nil {
		return nil, err
	}
	add := func(line string) {
		if !slices.Contains(lines, line) {
			lines, added = append(lines, line), append(added, line)
		}
	}
	for _, p := range all {
		name := nameForDpkg(p)
		if p.From == "" {
			add(name)
		}
		if slices.Contains(names, p.Name) && slices.Contains(lines, name) {
			add(recordAsked + name)
		}
	}
	if len(added) == 0 {
		return nil, nil
	}
	return added, j.sys.Write(recordBrought, []byte(strings.Join(lines, "\n")+"\n"), 0o600)
}

// unrecord takes back what record wrote about packages that are not here: an
// installation that failed can have set up a part of them.
func (j *Job) unrecord(ctx context.Context, all []servercare.Package, noted []string) error {
	var gone []string
	for _, p := range all {
		if here, err := j.packages.Done(ctx, []servercare.Package{p}); err != nil || here != 1 {
			gone = append(gone, nameForDpkg(p), recordAsked+nameForDpkg(p))
		}
	}
	gone = slices.DeleteFunc(gone, func(line string) bool { return !slices.Contains(noted, line) })
	if len(gone) == 0 {
		return nil
	}
	lines, err := j.recorded()
	if err != nil {
		return err
	}
	lines = slices.DeleteFunc(lines, func(line string) bool { return slices.Contains(gone, line) })
	return j.sys.Write(recordBrought, []byte(strings.Join(append(lines, ""), "\n")), 0o600)
}

// recorded is the record as it is, one entry for each line.
func (j *Job) recorded() ([]string, error) {
	body, err := j.sys.Read(recordBrought)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	return slices.DeleteFunc(strings.Split(string(body), "\n"), func(line string) bool { return line == "" }), nil
}

// nameForDpkg is the name as dpkg prints it, which is what the uninstaller compares.
// apt names a package of another architecture with it.
func nameForDpkg(p servercare.Package) string {
	name, _, _ := strings.Cut(p.Name, ":")
	return name
}
