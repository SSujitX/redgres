package postgresadmin

import (
	"context"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// What PostgreSQL offers as extensions, and in which project databases each is on
// (ADR-028). The console only reads this: the root job installs an extension and
// turns it on and off.

const (
	// ExtensionDatabases is how many project databases one look asks.
	ExtensionDatabases = 500
	// extensionsAtOnce is how many of them are asked at the same time. Each needs a
	// connection of its own, and PostgreSQL has about 100 for all projects together.
	extensionsAtOnce = 4

	// extensionsWait bounds a whole look, extensionsFirstWait what the connection of
	// the administrator answers, and ExtensionWait one database. A server with one
	// processor asks about 50 databases in a second.
	extensionsWait      = 12 * time.Second
	extensionsFirstWait = 3 * time.Second
	ExtensionWait       = 1500 * time.Millisecond
)

// Extensions is what PostgreSQL said about the extensions that were asked for.
type Extensions struct {
	// Offered has the version that PostgreSQL would make of every extension whose
	// files are on the server. One that is missing here is not installed.
	Offered map[string]string
	// Databases are the project databases, sorted by name.
	Databases []DatabaseExtensions
	// Cut says that there are more project databases than were asked.
	Cut bool
}

// DatabaseExtensions is what is on in one project database.
type DatabaseExtensions struct {
	Name string
	// Known is false when the database did not answer in time.
	Known bool
	// On are its extensions, sorted by name. plpgsql is left out: it is in every
	// database and nobody chose it.
	On []ExtensionOn
}

// ExtensionOn is one extension of a database. Version is the one it has there: an
// update of its package changes what PostgreSQL offers, and a database keeps what
// it has until somebody updates the extension in it.
type ExtensionOn struct {
	Name, Version string
}

// The names are a parameter. No name of an extension or of a database is ever
// part of the text of a statement.
const offeredExtensionsSQL = `
SELECT name::pg_catalog.text, COALESCE(default_version, '')
FROM pg_catalog.pg_available_extensions
WHERE name::pg_catalog.text = ANY($1::pg_catalog.text[])
`

// PostgreSQL itself brings about fifty extensions, so the limit only keeps a
// catalogue that somebody filled from filling the answer.
const extensionsInSQL = `
SELECT extname::pg_catalog.text, extversion
FROM pg_catalog.pg_extension
WHERE extname <> 'plpgsql'
ORDER BY extname
LIMIT 500
`

func (c PoolCatalog) OfferedExtensions(ctx context.Context, names []string) (map[string]string, error) {
	if c.pool == nil {
		return nil, ErrUnavailable
	}
	rows, err := c.pool.Query(ctx, offeredExtensionsSQL, names)
	if err != nil {
		return nil, unavailable(err)
	}
	defer rows.Close()
	out := make(map[string]string, len(names))
	for rows.Next() {
		var name, version string
		if err := rows.Scan(&name, &version); err != nil {
			return nil, unavailable(err)
		}
		out[name] = version
	}
	if rows.Err() != nil {
		return nil, unavailable(rows.Err())
	}
	return out, nil
}

// ExtensionsIn reads the catalogue of one database as the administrator, and
// nothing else there: see connectTarget. The name of the database goes into the
// sign-in, not into a statement, so one that was made by hand with other
// characters can be asked too.
func (c PoolCatalog) ExtensionsIn(ctx context.Context, database string) ([]ExtensionOn, error) {
	conn, err := c.connectTarget(ctx, database)
	if err != nil {
		return nil, err
	}
	defer closeConn(conn)
	rows, err := conn.Query(ctx, extensionsInSQL)
	if err != nil {
		return nil, unavailable(err)
	}
	defer rows.Close()
	out := []ExtensionOn{}
	for rows.Next() {
		var on ExtensionOn
		if err := rows.Scan(&on.Name, &on.Version); err != nil {
			return nil, unavailable(err)
		}
		out = append(out, on)
	}
	if rows.Err() != nil {
		return nil, unavailable(rows.Err())
	}
	return out, nil
}

// OfferedExtension is the version of one extension that PostgreSQL would turn on now,
// and empty when its files are not on the server.
func (s *Service) OfferedExtension(ctx context.Context, name string) (string, error) {
	if s == nil || s.catalog == nil {
		return "", ErrNotConfigured
	}
	ctx, cancel := context.WithTimeout(ctx, extensionsFirstWait)
	defer cancel()
	offered, err := s.catalog.OfferedExtensions(ctx, []string{name})
	if err != nil {
		return "", mapCatalogError(err)
	}
	return offered[name], nil
}

// Extensions asks PostgreSQL which of the named extensions it offers, and every
// project database which extensions are on there and in which version. Each has a
// short time to answer: one that is busy or locked must not keep the others from
// being shown, and stays unknown.
func (s *Service) Extensions(ctx context.Context, names []string) (Extensions, error) {
	if s == nil || s.catalog == nil {
		return Extensions{}, ErrNotConfigured
	}
	ctx, cancel := context.WithTimeout(ctx, extensionsWait)
	defer cancel()
	first, done := context.WithTimeout(ctx, extensionsFirstWait)
	offered, err := s.catalog.OfferedExtensions(first, names)
	var rows []CatalogRow
	if err == nil {
		rows, _, err = s.catalog.Projects(first)
	}
	done()
	if err != nil {
		return Extensions{}, mapCatalogError(err)
	}
	out := Extensions{Offered: offered, Databases: []DatabaseExtensions{}}
	for _, row := range rows {
		if s.policy.Manageable(row) {
			out.Databases = append(out.Databases, DatabaseExtensions{Name: row.Name})
		}
	}
	slices.SortFunc(out.Databases, func(a, b DatabaseExtensions) int { return strings.Compare(a.Name, b.Name) })
	if len(out.Databases) > ExtensionDatabases {
		out.Databases, out.Cut = out.Databases[:ExtensionDatabases], true
	}
	var next atomic.Int64
	var all sync.WaitGroup
	for range min(extensionsAtOnce, len(out.Databases)) {
		all.Go(func() {
			// When the time of the look is over, the rest stays unknown.
			for i := int(next.Add(1)) - 1; i < len(out.Databases) && ctx.Err() == nil; i = int(next.Add(1)) - 1 {
				one, done := context.WithTimeout(ctx, s.extensionWait)
				on, err := s.catalog.ExtensionsIn(one, out.Databases[i].Name)
				done()
				if err != nil {
					continue
				}
				slices.SortFunc(on, func(a, b ExtensionOn) int { return strings.Compare(a.Name, b.Name) })
				out.Databases[i].Known, out.Databases[i].On = true, append([]ExtensionOn{}, on...)
			}
		})
	}
	all.Wait()
	return out, nil
}
