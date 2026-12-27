package carejob

import (
	"context"
	"errors"
	"slices"
	"strconv"

	"github.com/SSujitX/redgres/internal/pgextensions"
	"github.com/SSujitX/redgres/internal/release"
	"github.com/SSujitX/redgres/internal/servercare"
)

// cluster is the PostgreSQL that the installer set up here.
type cluster struct {
	major   int
	version string // the major as the paths and units spell it
	name    string
}

// cluster reads the record of the installer, which only root can change. Without
// it this PostgreSQL is not ours, and the job does nothing about extensions
// (ADR-028, point 15). A setting of the application is never asked: its account can
// write that.
func (j *Job) cluster() (cluster, bool) {
	body, err := j.sys.Read(clusterRecord)
	m := clusterLine.FindSubmatch(body)
	if err != nil || m == nil {
		return cluster{}, false
	}
	major, err := strconv.Atoi(string(m[1]))
	if err != nil || !slices.Contains(release.PostgreSQLMajors, major) {
		return cluster{}, false
	}
	return cluster{major: major, version: string(m[1]), name: string(m[2])}, true
}

// extension does one of the five actions of ADR-028. The request names an entry
// of the fixed list; everything else the job finds out itself.
func (j *Job) extension(ctx context.Context, boot Boot) error {
	pg, ours := j.cluster()
	if !ours {
		return fail(servercare.FailedUnsupported, errors.New("the installer did not set up PostgreSQL on this server"))
	}
	entry, listed := pgextensions.Find(j.run.Extension)
	if !listed {
		return fail(servercare.FailedInvalid, servercare.ErrInvalid)
	}
	switch j.run.Action {
	case servercare.ExtensionInstall:
		return j.extensionInstall(ctx, boot, pg, entry)
	case servercare.ExtensionOn:
		return j.extensionOn(ctx, pg, entry)
	case servercare.ExtensionOff:
		return j.extensionOff(ctx, pg, entry)
	case servercare.ExtensionLoad:
		return j.extensionLoad(ctx, boot, pg, entry)
	case servercare.ExtensionUpdate:
		return j.extensionUpdate(ctx, pg, entry)
	}
	return fail(servercare.FailedInvalid, servercare.ErrInvalid)
}

// extensions is the part of a look about the extensions of the fixed list: one
// entry for each, who set shared_preload_libraries, and the number of every
// installation that the owner can agree to.
func (j *Job) extensions(ctx context.Context) (major int, found []servercare.Extension, preload string, plans map[string]string) {
	pg, ours := j.cluster()
	if !ours {
		return 0, nil, "", nil
	}
	found, plans = j.offers(ctx, pg)
	preload, loaded := j.preloaded(ctx, pg)
	for i := range found {
		entry, _ := pgextensions.Find(found[i].Name)
		found[i].Loaded = entry.Preload != "" && slices.Contains(loaded, entry.Preload)
	}
	return pg.major, found, preload, plans
}
