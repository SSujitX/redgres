package postgresadmin

import (
	"context"
	"strconv"
)

// Projects says which databases there are and which of them Redgres manages. It is
// cheap enough to ask every few seconds: List adds up their files.
type Projects struct {
	Version int // server_version_num
	// Databases has the name of every database. It is true for one of a project.
	Databases map[string]bool
}

const projectsSQL = `
SELECT
	d.datname,
	pg_catalog.pg_get_userbyid(d.datdba),
	d.datallowconn,
	d.datistemplate,
	r.rolsuper,
	pg_catalog.current_setting('server_version_num')
FROM pg_catalog.pg_database d
JOIN pg_catalog.pg_roles r ON r.oid = d.datdba
`

func (c PoolCatalog) Projects(ctx context.Context) ([]CatalogRow, int, error) {
	if c.pool == nil {
		return nil, 0, ErrUnavailable
	}
	rows, err := c.pool.Query(ctx, projectsSQL)
	if err != nil {
		return nil, 0, unavailable(err)
	}
	defer rows.Close()
	var out []CatalogRow
	version := 0
	for rows.Next() {
		var row CatalogRow
		var number string
		if err := rows.Scan(&row.Name, &row.Owner, &row.AllowConn, &row.IsTemplate, &row.OwnerIsSuperuser, &number); err != nil {
			return nil, 0, unavailable(err)
		}
		if version, err = strconv.Atoi(number); err != nil {
			return nil, 0, unavailable(err)
		}
		out = append(out, row)
	}
	if rows.Err() != nil || version == 0 {
		return nil, 0, ErrUnavailable
	}
	return out, version, nil
}

func (s *Service) Projects(ctx context.Context) (Projects, error) {
	if s == nil || s.catalog == nil {
		return Projects{}, ErrNotConfigured
	}
	rows, version, err := s.catalog.Projects(ctx)
	if err != nil {
		return Projects{}, mapCatalogError(err)
	}
	out := Projects{Version: version, Databases: make(map[string]bool, len(rows))}
	for _, row := range rows {
		out.Databases[row.Name] = s.policy.Manageable(row)
	}
	return out, nil
}
