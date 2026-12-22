package postgresadmin

import (
	"context"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

// ColumnDetail describes one column. Type is PostgreSQL's own spelling, without
// the schema of a type in "public".
type ColumnDetail struct {
	Name       string `json:"name"`
	Type       string `json:"type"`
	Nullable   bool   `json:"nullable"`
	HasDefault bool   `json:"has_default"`
	PrimaryKey bool   `json:"primary_key"`
	Editable   bool   `json:"editable"`
	Sortable   bool   `json:"sortable"`

	// kind is the type OID below any domain.
	kind uint32
	// typeName is the type with its schema, as only pg_catalog is in the search
	// path when it is read.
	typeName string
}

// tableColumnsSQL follows domains and arrays to the type that decides how a
// value is written and whether it has an order. varchar and cidr have no order
// of their own; they borrow it through a binary cast.
const tableColumnsSQL = `
WITH RECURSIVE col AS (
	SELECT a.*
	FROM pg_catalog.pg_attribute a
	JOIN pg_catalog.pg_class c ON c.oid = a.attrelid
	JOIN pg_catalog.pg_namespace n ON n.oid = c.relnamespace
	WHERE n.nspname = $1
	  AND c.relname = $2
	  AND c.relkind IN ('r', 'p')
	  AND a.attnum > 0
	  AND NOT a.attisdropped
), step AS (
	SELECT attnum, atttypid AS typ, false AS element FROM col
	UNION ALL
	SELECT s.attnum, CASE WHEN t.typtype = 'd' THEN t.typbasetype ELSE t.typelem END, s.element OR t.typtype <> 'd'
	FROM step s
	JOIN pg_catalog.pg_type t ON t.oid = s.typ
	WHERE t.typtype = 'd' OR (t.typcategory = 'A' AND t.typelem <> 0)
)
SELECT
	col.attname::pg_catalog.text,
	pg_catalog.format_type(col.atttypid, col.atttypmod),
	NOT (col.attnotnull OR EXISTS (
		SELECT 1 FROM step s JOIN pg_catalog.pg_type t ON t.oid = s.typ
		WHERE s.attnum = col.attnum AND NOT s.element AND t.typtype = 'd' AND t.typnotnull
	)),
	col.atthasdef OR col.attidentity <> '' OR EXISTS (
		SELECT 1 FROM pg_catalog.pg_type t WHERE t.oid = col.atttypid AND t.typdefault IS NOT NULL
	),
	EXISTS (
		SELECT 1 FROM pg_catalog.pg_constraint k
		WHERE k.conrelid = col.attrelid AND k.contype = 'p' AND col.attnum = ANY (k.conkey)
	),
	col.attgenerated = '' AND col.attidentity <> 'a',
	EXISTS (
		SELECT 1
		FROM step s
		JOIN pg_catalog.pg_type t ON t.oid = s.typ
		WHERE s.attnum = col.attnum
		  AND t.typtype <> 'd'
		  AND NOT (t.typcategory = 'A' AND t.typelem <> 0)
		  AND (t.typtype IN ('e', 'r', 'm') OR EXISTS (
			SELECT 1
			FROM pg_catalog.pg_opclass o
			JOIN pg_catalog.pg_am m ON m.oid = o.opcmethod AND m.amname = 'btree'
			WHERE o.opcdefault
			  AND (o.opcintype = t.oid OR EXISTS (
				SELECT 1 FROM pg_catalog.pg_cast b
				WHERE b.castsource = t.oid AND b.casttarget = o.opcintype AND b.castmethod = 'b' AND b.castcontext = 'i'
			  ))
		  ))
	),
	(SELECT s.typ FROM step s JOIN pg_catalog.pg_type t ON t.oid = s.typ
	 WHERE s.attnum = col.attnum AND NOT s.element AND t.typtype <> 'd')
FROM col
ORDER BY col.attnum
`

func tableColumns(ctx context.Context, conn *projectConn, schema, table string) ([]ColumnDetail, error) {
	rows, err := conn.Query(ctx, tableColumnsSQL, schema, table)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ColumnDetail
	for rows.Next() {
		var col ColumnDetail
		if err := rows.Scan(&col.Name, &col.typeName, &col.Nullable, &col.HasDefault, &col.PrimaryKey, &col.Editable, &col.Sortable, &col.kind); err != nil {
			return nil, err
		}
		col.Type = strings.TrimPrefix(col.typeName, "public.")
		out = append(out, col)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(out) == 0 {
		return nil, ErrNotFound
	}
	return out, nil
}

func columnNamed(columns []ColumnDetail, name string) (ColumnDetail, bool) {
	for _, col := range columns {
		if col.Name == name {
			return col, true
		}
	}
	return ColumnDetail{}, false
}

// textExpression is the text form of a column. A time zone value is taken in
// UTC here, because setting the zone of the session would also change what a
// column default such as now() writes.
func (c ColumnDetail) textExpression() string {
	name := pgx.Identifier{c.Name}.Sanitize()
	if c.kind == pgtype.TimestamptzOID {
		return "(" + name + " AT TIME ZONE 'UTC')::pg_catalog.text"
	}
	return name + "::pg_catalog.text"
}
