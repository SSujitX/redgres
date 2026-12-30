package httpapi

import (
	"context"
	"net/http"
	"strings"
	"sync/atomic"
	"time"

	"github.com/SSujitX/redgres/internal/pgextensions"
	"github.com/SSujitX/redgres/internal/postgresadmin"
	"github.com/SSujitX/redgres/internal/servercare"
)

// The page Extensions of PostgreSQL (ADR-028). The list is fixed. What an
// installation would bring comes from the last look of the root job, and what is
// installed and where it is on from PostgreSQL itself. Changes are five actions of
// the job, see handleServerCareAction.

const (
	extensionsJobMissing = "job_missing"
	extensionsNotManaged = "not_managed"

	// extensionsFresh is for how long one look into PostgreSQL also answers the
	// requests after it, and extensionsQueue how long a request waits for the look
	// of another one.
	extensionsFresh = 2 * time.Second
	extensionsQueue = 14 * time.Second
	// extensionsRest is how many times as long as a look took it answers the requests
	// after it: with hundreds of databases it takes seconds.
	extensionsRest = 5
	// extensionsSoon is how long a request with wait=false waits for the look.
	extensionsSoon = 300 * time.Millisecond
)

type postgresExtensionsBody struct {
	// Available is false where nothing can be changed from the console.
	Available bool   `json:"available"`
	Reason    string `json:"reason"`
	// Major is 0 until a look found the PostgreSQL of the installer.
	Major      int                         `json:"major"`
	LookedAt   *time.Time                  `json:"looked_at"`
	Preload    string                      `json:"preload"` // a Preload constant of servercare, or empty when no look said it
	Postgres   bool                        `json:"postgres"`
	Extensions []postgresExtension         `json:"extensions"`
	Databases  []postgresExtensionDatabase `json:"databases"`
	// DatabasesCut says that there are more project databases than were asked.
	DatabasesCut bool `json:"databases_cut"`
	// Pending is true while the databases are still being asked.
	Pending   bool   `json:"pending,omitempty" jsonschema:"Only with wait=false: the databases are still being asked, and this is what an earlier look found, or nothing yet. Ask again after a second"`
	RequestID string `json:"request_id"`
}

type postgresExtension struct {
	Name    string `json:"name"`
	Group   string `json:"group"`
	Bundled bool   `json:"bundled"`
	// Installed is what PostgreSQL offers now. Only when it did not answer, it is
	// what the last look found.
	Installed bool `json:"installed"`
	// Version is the one that PostgreSQL would turn on now.
	Version string `json:"version"`
	// Update is a newer package of it, as the last look found it. It is null when the
	// newest one is installed, and for what comes with PostgreSQL itself.
	Update    *postgresExtensionUpdate  `json:"update"`
	Package   *postgresExtensionPackage `json:"package"`
	Why       string                    `json:"why"`
	Preload   string                    `json:"preload"`
	Loaded    bool                      `json:"loaded"`
	Databases []postgresExtensionOn     `json:"databases"`
}

// postgresExtensionOn is a project database that an extension is on in, and the
// version it has there. That one stays when the package is updated.
type postgresExtensionOn struct {
	Name    string `json:"name"`
	Version string `json:"version"`
}

// postgresExtensionPackage is what an installation would bring. extension-install
// sends Plan back.
type postgresExtensionPackage struct {
	Name    string `json:"name"`
	Version string `json:"version"`
	Count   int    `json:"count"`
	Bytes   int64  `json:"bytes"`
	Plan    string `json:"plan"`
}

// postgresExtensionUpdate is a newer package of an extension that is installed. It
// comes with the updates of this server. Of one that somebody holds back, or that
// could come only when others go, the version is not known.
type postgresExtensionUpdate struct {
	Version string `json:"version"`
	Held    bool   `json:"held"`
}

type postgresExtensionDatabase struct {
	Name string `json:"name"`
	// Known is false when it could not be asked, or has a name that no request can hold.
	Known bool `json:"known"`
	// Others are extensions that somebody added by hand. The console never changes
	// them.
	Others []string `json:"others"`
}

// upstream is what the makers of a program call its version: "3.5.3+dfsg" of
// 3.5.3+dfsg-1.pgdg13+1. The rest counts how often the package was built.
func upstream(version string) string {
	if _, rest, epoch := strings.Cut(version, ":"); epoch {
		version = rest
	}
	if last := strings.LastIndexByte(version, '-'); last > 0 {
		version = version[:last]
	}
	return version
}

// extensionOffer is the part of PostgreSQL that an update needs to know beforehand.
type extensionOffer interface {
	OfferedExtension(ctx context.Context, name string) (string, error)
}

// extensionCatalog is the part of PostgreSQL that the page needs.
type extensionCatalog interface {
	Extensions(ctx context.Context, names []string) (postgresadmin.Extensions, error)
}

// extensionLooks keeps the last look into PostgreSQL for the requests that come
// with it or right after it. A look signs in to every project database, and
// neither a page that asks every few seconds nor a key that asks all the time may
// multiply that.
type extensionLooks struct {
	slot  chan struct{} // one look at a time
	fresh time.Duration
	rest  time.Duration // how many times as long as it took a look counts
	last  atomic.Pointer[extensionLook]
}

type extensionLook struct {
	live  *postgresadmin.Extensions // nil when PostgreSQL did not answer
	ended time.Time
	took  time.Duration
	job   string // what the root job had done when the look began
}

// recent returns the last look when it still answers.
func (l *extensionLooks) recent(job string) *extensionLook {
	last := l.last.Load()
	if last == nil || last.job != job || time.Since(last.ended) >= max(l.fresh, l.rest*last.took) {
		return nil
	}
	return last
}

// extensionJobMark changes when the root job began or ended something. Only the
// job changes extensions from the console, so a look from before is then no
// answer any more.
func (s *Server) extensionJobMark() string {
	run, _, err := readCareFile[servercare.Run](s.care.run, maxCareRun)
	if err != nil || run == nil {
		return ""
	}
	if run.EndedAt != nil {
		return run.ID + " ended"
	}
	return run.ID
}

// liveExtensions returns nil when PostgreSQL did not answer.
func (s *Server) liveExtensions(ctx context.Context) *postgresadmin.Extensions {
	catalog, ok := s.postgres.(extensionCatalog)
	if !ok {
		return nil
	}
	looks := &s.extensions
	queue, cancel := context.WithTimeout(ctx, extensionsQueue)
	defer cancel()
	select {
	case looks.slot <- struct{}{}:
		defer func() { <-looks.slot }()
	case <-queue.Done():
		return nil
	}
	if last := looks.recent(s.extensionJobMark()); last != nil {
		return last.live
	}
	return s.lookAtExtensions(ctx, catalog)
}

// readyExtensions is liveExtensions for a page that does not wait: pending says that the
// databases are still being asked, and then it gives what the look before found.
func (s *Server) readyExtensions(ctx context.Context) (live *postgresadmin.Extensions, pending bool) {
	catalog, ok := s.postgres.(extensionCatalog)
	if !ok {
		return nil, false
	}
	looks := &s.extensions
	if last := looks.recent(s.extensionJobMark()); last != nil {
		return last.live, false
	}
	select {
	case looks.slot <- struct{}{}:
		// It goes on when whoever asked is gone: the next request finds what it saw.
		look, cancel := context.WithTimeout(context.WithoutCancel(ctx), extensionsQueue)
		go func() {
			defer cancel()
			defer func() { <-looks.slot }()
			s.lookAtExtensions(look, catalog)
		}()
	default:
	}
	soon := time.NewTimer(extensionsSoon)
	defer soon.Stop()
	select {
	case looks.slot <- struct{}{}: // the look has ended
		<-looks.slot
	case <-soon.C:
		pending = true
	case <-ctx.Done():
		pending = true
	}
	if last := looks.last.Load(); last != nil {
		live = last.live
	}
	return live, pending
}

// lookAtExtensions belongs to whoever holds the slot.
func (s *Server) lookAtExtensions(ctx context.Context, catalog extensionCatalog) *postgresadmin.Extensions {
	began, job := time.Now(), s.extensionJobMark()
	names := []string{}
	for _, extension := range pgextensions.All() {
		names = append(names, extension.Name)
	}
	live, err := catalog.Extensions(ctx, names)
	if ctx.Err() != nil {
		// Whoever asked went away in the middle. What was found until then is no
		// answer for the others.
		return nil
	}
	look := extensionLook{ended: time.Now(), took: time.Since(began), job: job}
	if err == nil {
		look.live = &live
	}
	s.extensions.last.Store(&look)
	return look.live
}

func (s *Server) handlePostgresExtensions(w http.ResponseWriter, r *http.Request) {
	body := postgresExtensionsBody{Available: true, Extensions: []postgresExtension{}, Databases: []postgresExtensionDatabase{}, RequestID: requestID(r)}
	var state *servercare.State
	if s.care.available() {
		state = s.readCareState()
	} else {
		body.Available, body.Reason = false, extensionsJobMissing
	}
	// The job of a release before this page said nothing about PostgreSQL. Its look
	// does not mean that this PostgreSQL is not the installer's: it counts as none.
	if state != nil && state.PostgresMajor == 0 && state.Outdated {
		state = nil
	}
	looked, waiting := map[string]servercare.Extension{}, map[string]*postgresExtensionUpdate{}
	if state != nil {
		body.Major, body.Preload = state.PostgresMajor, state.Preload
		if at := state.At.UTC(); !at.IsZero() {
			body.LookedAt = &at
		}
		if state.PostgresMajor == 0 {
			body.Available, body.Reason = false, extensionsNotManaged
		}
		for _, found := range state.Extensions {
			looked[found.Name] = found
		}
		for _, held := range state.HeldBack {
			waiting[held] = &postgresExtensionUpdate{Held: true}
		}
		for _, one := range state.Packages {
			// A package that was only built anew brings nothing newer. The extension in it can
			// have another version than its package: ip4r 2.4 comes in ip4r 2.4.3.
			if one.From == "" || upstream(one.From) != upstream(one.To) {
				waiting[one.Name] = &postgresExtensionUpdate{Version: one.To}
			}
		}
	}

	var live *postgresadmin.Extensions
	if doesNotWait(r) {
		live, body.Pending = s.readyExtensions(r.Context())
	} else {
		live = s.liveExtensions(r.Context())
	}
	on := map[string][]postgresExtensionOn{}
	if live != nil {
		body.Postgres, body.DatabasesCut = true, live.Cut
		for _, database := range live.Databases {
			// One with a name that the job refuses is shown like one that did not answer. A
			// button there could never work, and in a request for every database that one name
			// would be in the way of the others.
			entry := postgresExtensionDatabase{Name: database.Name, Known: database.Known && servercare.ValidDatabase(database.Name), Others: []string{}}
			if !entry.Known {
				database.On = nil
			}
			for _, extension := range database.On {
				if _, listed := pgextensions.Find(extension.Name); listed {
					on[extension.Name] = append(on[extension.Name], postgresExtensionOn{Name: database.Name, Version: extension.Version})
				} else {
					entry.Others = append(entry.Others, extension.Name)
				}
			}
			body.Databases = append(body.Databases, entry)
		}
	}
	for _, extension := range pgextensions.All() {
		found := looked[extension.Name]
		entry := postgresExtension{Name: extension.Name, Group: string(extension.Group), Bundled: extension.Bundled(), Installed: found.Installed,
			Preload: extension.Preload, Loaded: found.Loaded, Databases: orEmpty(on[extension.Name])}
		if live != nil {
			// What is there counts, whoever put it there (ADR-028, point 12).
			entry.Version, entry.Installed = live.Offered[extension.Name]
		}
		if packages := extension.Packages(s.system, body.Major); entry.Installed && len(packages) > 0 {
			// The first one holds the library.
			entry.Update = waiting[packages[0]]
		}
		if !entry.Installed {
			entry.Why = found.Why
			if !entry.Bundled && found.Why == "" && found.Plan != "" {
				entry.Package = &postgresExtensionPackage{Name: found.Package, Version: found.Version, Count: found.Count, Bytes: found.Bytes, Plan: found.Plan}
			}
		}
		body.Extensions = append(body.Extensions, entry)
	}
	s.writeJSON(w, r, http.StatusOK, body)
}
