package postgresadmin

import (
	"context"
	"slices"
	"sync"
	"time"
)

// What the project databases take on the disk. PostgreSQL looks at every file of a database
// for its size, about 300 at least, so with hundreds of databases the sizes take seconds
// while everything else about them takes a moment. The page therefore does not wait for all
// of them: it shows what is known and asks again.

const (
	// sizesWait is how long ListReady waits for sizes, and sizesAtOnce how many databases one
	// statement measures, so that the first ones are there within that time.
	sizesWait   = 250 * time.Millisecond
	sizesAtOnce = 20
	// sizesRest is how many times as long as a look took the next one waits. A page that asks
	// all the time keeps the disk busy for a tenth of the time at most, and with few
	// databases every answer is measured anew.
	sizesRest = 10
)

// DatabaseRoom is the size of a database, as a number and as PostgreSQL writes it.
type DatabaseRoom struct {
	Bytes  int64
	Pretty string
}

// The names are a parameter. A database that the console may not open is left out, because
// PostgreSQL refuses the whole statement for one of them.
const roomSQL = `
SELECT d.datname::pg_catalog.text, size.bytes, pg_catalog.pg_size_pretty(size.bytes)
FROM pg_catalog.pg_database d
CROSS JOIN LATERAL (
	SELECT CASE
		WHEN pg_catalog.has_database_privilege(d.oid, 'CONNECT') OR pg_catalog.pg_has_role('pg_read_all_stats', 'USAGE')
		THEN pg_catalog.pg_database_size(d.oid)
	END AS bytes
	OFFSET 0
) size
WHERE d.datname = ANY($1::pg_catalog.text[]) AND size.bytes IS NOT NULL
`

func (c PoolCatalog) Rooms(ctx context.Context, names []string) (map[string]DatabaseRoom, error) {
	if c.pool == nil {
		return nil, ErrUnavailable
	}
	rows, err := c.pool.Query(ctx, roomSQL, names)
	if err != nil {
		return nil, unavailable(err)
	}
	defer rows.Close()
	out := make(map[string]DatabaseRoom, len(names))
	for rows.Next() {
		var name string
		var room DatabaseRoom
		if err := rows.Scan(&name, &room.Bytes, &room.Pretty); err != nil {
			return nil, unavailable(err)
		}
		out[name] = room
	}
	if rows.Err() != nil {
		return nil, unavailable(rows.Err())
	}
	return out, nil
}

// roomsOf asks a second time, because a database that is dropped in this moment fails the whole
// statement, and the second one no longer sees it.
func roomsOf(ctx context.Context, catalog Catalog, names []string) (map[string]DatabaseRoom, error) {
	rooms, err := catalog.Rooms(ctx, names)
	if err != nil && ctx.Err() == nil {
		rooms, err = catalog.Rooms(ctx, names)
	}
	return rooms, err
}

// roomLook keeps the sizes of the last look for the requests after it.
type roomLook struct {
	mu      sync.Mutex
	rooms   map[string]*DatabaseRoom // nil for a size that the console may not know
	running chan struct{}            // closed when the look that runs ends
	ended   time.Time
	took    time.Duration
}

// ready returns the sizes that are known now, and whether some are still being measured.
func (l *roomLook) ready(ctx context.Context, catalog Catalog, names []string) (map[string]DatabaseRoom, bool) {
	l.mu.Lock()
	missing := slices.ContainsFunc(names, func(name string) bool { _, known := l.rooms[name]; return !known })
	if l.running == nil && (missing || time.Since(l.ended) > sizesRest*l.took) {
		l.running = make(chan struct{})
		// It goes on when whoever asked is gone: the next one finds what it measured.
		go l.measure(context.WithoutCancel(ctx), catalog, slices.Clone(names))
	}
	running, pending := l.running, false
	l.mu.Unlock()
	if running != nil {
		timer := time.NewTimer(sizesWait)
		defer timer.Stop()
		select {
		case <-running:
		case <-timer.C:
			pending = true
		case <-ctx.Done():
			pending = true
		}
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	known := make(map[string]DatabaseRoom, len(names))
	for _, name := range names {
		if room := l.rooms[name]; room != nil {
			known[name] = *room
		}
	}
	return known, pending
}

func (l *roomLook) measure(ctx context.Context, catalog Catalog, names []string) {
	ctx, cancel := context.WithTimeout(ctx, readTimeout)
	defer cancel()
	began, all, failed := time.Now(), make(map[string]*DatabaseRoom, len(names)), false
	for part := range slices.Chunk(names, sizesAtOnce) {
		rooms, err := roomsOf(ctx, catalog, part)
		if ctx.Err() != nil {
			failed = true
			break
		}
		if err != nil {
			failed = true // for these only
			continue
		}
		l.mu.Lock()
		if l.rooms == nil {
			l.rooms = map[string]*DatabaseRoom{}
		}
		for _, name := range part {
			all[name] = nil
			if room, known := rooms[name]; known {
				all[name] = &room
			}
			l.rooms[name] = all[name]
		}
		l.mu.Unlock()
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if !failed {
		l.rooms = all // without the databases that are gone
	}
	l.ended, l.took = time.Now(), time.Since(began)
	close(l.running)
	l.running = nil
}
