package postgresadmin

import (
	"context"
	"errors"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

const confirmBaseTableSQL = `
SELECT 1
FROM information_schema.tables
WHERE table_type = 'BASE TABLE'
  AND table_schema = $1
  AND table_name = $2
  AND table_schema NOT IN ('pg_catalog', 'information_schema')
`

const listColumnsSQL = `
SELECT column_name, data_type
FROM information_schema.columns
WHERE table_schema = $1 AND table_name = $2
ORDER BY ordinal_position
`

type columnMeta struct {
	Name     string
	DataType string
}

func (c PoolCatalog) ListRows(ctx context.Context, database, schema, table, q string, offset, limit int) (RowPage, error) {
	if err := ValidateIdentifier(database); err != nil {
		return RowPage{}, err
	}
	if err := ValidateIdentifier(schema); err != nil {
		return RowPage{}, err
	}
	if err := ValidateIdentifier(table); err != nil {
		return RowPage{}, err
	}
	if catalogSchemaDenied(schema) {
		return RowPage{}, ErrNotFound
	}
	conn, err := c.connectTarget(ctx, database)
	if err != nil {
		return RowPage{}, err
	}
	defer closeConn(conn)
	var exists int
	if err := conn.QueryRow(ctx, confirmBaseTableSQL, schema, table).Scan(&exists); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return RowPage{}, ErrNotFound
		}
		return RowPage{}, ErrUnavailable
	}
	cols, err := conn.Query(ctx, listColumnsSQL, schema, table)
	if err != nil {
		return RowPage{}, ErrUnavailable
	}
	var columns []columnMeta
	for cols.Next() {
		var col columnMeta
		if err := cols.Scan(&col.Name, &col.DataType); err != nil {
			cols.Close()
			return RowPage{}, ErrUnavailable
		}
		columns = append(columns, col)
	}
	if err := cols.Err(); err != nil {
		cols.Close()
		return RowPage{}, ErrUnavailable
	}
	cols.Close()
	if len(columns) == 0 {
		return RowPage{}, ErrNotFound
	}
	relation := pgx.Identifier{schema, table}.Sanitize()
	selected := make([]string, len(columns))
	names := make([]string, len(columns))
	for i, col := range columns {
		selected[i] = rowSelectExpression(col)
		names[i] = col.Name
	}
	whereSQL, args := rowSearchClause(columns, q)
	countSQL := "SELECT count(*) FROM " + relation + whereSQL
	var total int64
	if err := conn.QueryRow(ctx, countSQL, args...).Scan(&total); err != nil {
		return RowPage{}, ErrUnavailable
	}
	limitArg := len(args) + 1
	offsetArg := len(args) + 2
	dataSQL := "SELECT " + strings.Join(selected, ", ") + " FROM " + relation + whereSQL +
		rowOrderClause(relation, columns) + " LIMIT $" + strconv.Itoa(limitArg) + " OFFSET $" + strconv.Itoa(offsetArg)
	dataArgs := append(append([]any{}, args...), limit, offset)
	data, err := conn.Query(ctx, dataSQL, dataArgs...)
	if err != nil {
		return RowPage{}, ErrUnavailable
	}
	defer data.Close()
	outRows := make([]map[string]any, 0)
	for data.Next() {
		vals := make([]any, len(columns))
		ptrs := make([]any, len(columns))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		if err := data.Scan(ptrs...); err != nil {
			return RowPage{}, ErrUnavailable
		}
		row := make(map[string]any, len(columns))
		for i, col := range columns {
			cell, err := encodeCell(col.DataType, vals[i])
			if err != nil {
				return RowPage{}, ErrUnavailable
			}
			row[col.Name] = cell
		}
		outRows = append(outRows, row)
	}
	if data.Err() != nil {
		return RowPage{}, ErrUnavailable
	}
	return RowPage{Columns: names, Rows: outRows, Total: total, Offset: offset, Limit: limit}, nil
}

// nativeRowKinds are decoded by pgx without losing anything. Every other type is
// rendered by PostgreSQL itself, so the text can be sent back as a key and
// matches the same value again.
var nativeRowKinds = map[string]struct{}{
	"smallint":                    {},
	"integer":                     {},
	"bigint":                      {},
	"boolean":                     {},
	"real":                        {},
	"double precision":            {},
	"bytea":                       {},
	"text":                        {},
	"character varying":           {},
	"timestamp with time zone":    {},
	"timestamp without time zone": {},
}

func rowSelectExpression(col columnMeta) string {
	name := pgx.Identifier{col.Name}.Sanitize()
	if _, ok := nativeRowKinds[strings.ToLower(col.DataType)]; ok {
		return name
	}
	return name + "::pg_catalog.text"
}

// unorderedRowKinds have no default ordering, so ORDER BY would fail.
var unorderedRowKinds = map[string]struct{}{
	"json": {}, "xml": {}, "point": {}, "line": {}, "lseg": {}, "box": {}, "path": {}, "polygon": {}, "circle": {},
}

// rowOrderClause sorts by the first sortable column. The table name keeps the
// column from being read as the text output column of the same name.
func rowOrderClause(relation string, columns []columnMeta) string {
	for _, col := range columns {
		if _, skip := unorderedRowKinds[strings.ToLower(col.DataType)]; !skip {
			return " ORDER BY " + relation + "." + pgx.Identifier{col.Name}.Sanitize()
		}
	}
	return ""
}

func rowSearchClause(columns []columnMeta, q string) (string, []any) {
	if q == "" {
		return "", nil
	}
	var ors []string
	var args []any
	for _, col := range columns {
		kind := strings.ToLower(col.DataType)
		if !strings.Contains(kind, "text") && !strings.Contains(kind, "character") && !strings.Contains(kind, "citext") {
			continue
		}
		args = append(args, "%"+q+"%")
		ors = append(ors, pgx.Identifier{col.Name}.Sanitize()+" ILIKE $"+strconv.Itoa(len(args)))
	}
	if len(ors) == 0 {
		return "", nil
	}
	return " WHERE (" + strings.Join(ors, " OR ") + ")", args
}

const primaryKeySQL = `
SELECT kcu.column_name
FROM information_schema.table_constraints AS tc
JOIN information_schema.key_column_usage AS kcu
  ON tc.constraint_catalog = kcu.constraint_catalog
 AND tc.constraint_schema = kcu.constraint_schema
 AND tc.constraint_name = kcu.constraint_name
 AND tc.table_schema = kcu.table_schema
 AND tc.table_name = kcu.table_name
WHERE tc.constraint_type = 'PRIMARY KEY'
  AND tc.table_schema = $1
  AND tc.table_name = $2
ORDER BY kcu.ordinal_position
`

const missingSingleColumnPKMessage = "This table does not have a single-column primary key."

func (c PoolCatalog) PrimaryKey(ctx context.Context, database, schema, table string) ([]string, error) {
	if err := ValidateIdentifier(database); err != nil {
		return nil, err
	}
	if err := ValidateIdentifier(schema); err != nil {
		return nil, err
	}
	if err := ValidateIdentifier(table); err != nil {
		return nil, err
	}
	if catalogSchemaDenied(schema) {
		return nil, ErrNotFound
	}
	conn, err := c.connectTarget(ctx, database)
	if err != nil {
		return nil, err
	}
	defer closeConn(conn)
	var exists int
	if err := conn.QueryRow(ctx, confirmBaseTableSQL, schema, table).Scan(&exists); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, ErrUnavailable
	}
	rows, err := conn.Query(ctx, primaryKeySQL, schema, table)
	if err != nil {
		return nil, ErrUnavailable
	}
	defer rows.Close()
	out := make([]string, 0)
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, ErrUnavailable
		}
		if _, err := QuoteCatalogIdentifier(name); err != nil {
			return nil, ErrUnavailable
		}
		out = append(out, name)
	}
	if err := rows.Err(); err != nil {
		return nil, ErrUnavailable
	}
	return out, nil
}

func (c PoolCatalog) DeleteRows(ctx context.Context, database, schema, table, pkColumn string, values []any) (int64, error) {
	if err := ValidateIdentifier(database); err != nil {
		return 0, err
	}
	if err := ValidateIdentifier(schema); err != nil {
		return 0, err
	}
	if err := ValidateIdentifier(table); err != nil {
		return 0, err
	}
	if catalogSchemaDenied(schema) {
		return 0, ErrNotFound
	}
	sql, err := formatDeleteRowsSQL(schema, table, pkColumn, len(values))
	if err != nil {
		return 0, err
	}
	conn, err := c.connectTarget(ctx, database)
	if err != nil {
		return 0, err
	}
	defer closeConn(conn)
	var extension bool
	if err := conn.QueryRow(ctx, extensionTableSQL, schema, table).Scan(&extension); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return 0, ErrNotFound
		}
		return 0, ErrUnavailable
	}
	if extension {
		return 0, ErrProtected
	}
	var deleted int64
	err = c.runTx(ctx, conn, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, sql, values...)
		deleted = tag.RowsAffected()
		return err
	})
	if err != nil {
		return 0, mapDeleteRowsError(err)
	}
	return deleted, nil
}

const extensionTableSQL = `
SELECT ` + extensionMemberSQL + `
FROM information_schema.tables t
WHERE table_type = 'BASE TABLE'
  AND table_schema = $1
  AND table_name = $2
`

func mapDeleteRowsError(err error) error {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		switch pgErr.Code {
		case "23503", "23001": // foreign key violation, restrict violation
			return MutationBlocked{Message: rowsReferencedMessage}
		case "22P02", "22003", "22007", "22008", "22021", "22023":
			return FieldError{Field: "primary_key_values", Message: invalidKeyValuesMessage}
		}
	}
	return ErrUnavailable
}

func formatDeleteRowsSQL(schema, table, pkColumn string, n int) (string, error) {
	if n < 1 || n > MaxRowDeleteValues {
		return "", FieldError{Field: "primary_key_values", Message: "Select between 1 and 500 primary key values."}
	}
	quotedPK, err := QuoteCatalogIdentifier(pkColumn)
	if err != nil {
		return "", ErrUnavailable
	}
	placeholders := make([]string, n)
	for i := 0; i < n; i++ {
		placeholders[i] = "$" + strconv.Itoa(i+1)
	}
	relation := pgx.Identifier{schema, table}.Sanitize()
	return "DELETE FROM " + relation + " WHERE " + quotedPK + " IN (" + strings.Join(placeholders, ", ") + ")", nil
}
