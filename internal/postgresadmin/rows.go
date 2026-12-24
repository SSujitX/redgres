package postgresadmin

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
)

// oneTableSQL finds an ordinary or partitioned table. It reads the catalog and
// not information_schema, which hides tables the role has no rights on: those
// are refused with a reason, not reported as missing.
const oneTableSQL = `
FROM pg_catalog.pg_class c
JOIN pg_catalog.pg_namespace n ON n.oid = c.relnamespace
WHERE n.nspname = $1
  AND c.relname = $2
  AND c.relkind IN ('r', 'p')
  AND c.relpersistence <> 't'
  AND n.nspname NOT IN ('pg_catalog', 'information_schema')
`

const confirmBaseTableSQL = "SELECT 1" + oneTableSQL

const (
	// maxCellCharacters is what a page of rows shows of one value.
	maxCellCharacters = 2000
	// maxRowCellBytes is what one opened row shows of one value.
	maxRowCellBytes = 256 * 1024
	// The budgets keep very wide pages and rows from filling the memory. They
	// lower the two limits above from 100 columns by 50 rows, and 64 columns, on.
	maxPageCharacters = 10_000_000
	maxRowBytes       = 16 * 1024 * 1024
	minCellCharacters = 100

	// exactCountLimit is where counting every row starts to take too long.
	exactCountLimit = 1_000_000
)

func mapReadError(ctx context.Context, err error) error {
	if errors.Is(err, ErrNotFound) {
		return ErrNotFound
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		switch pgErr.Code {
		case "55P03":
			return MutationBlocked{Message: tableLockedMessage}
		case "57014":
			return ReadTooSlow{}
		case "42501":
			return MutationBlocked{Message: readNotAllowedMessage}
		}
	}
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return ReadTooSlow{}
	}
	return ErrUnavailable
}

// openTable connects for reading one table and loads its columns.
func (c PoolCatalog) openTable(ctx context.Context, login ProjectLogin, schema, table string) (*projectConn, []ColumnDetail, error) {
	if err := validateTablePath(login.Database, schema, table); err != nil {
		return nil, nil, err
	}
	conn, err := c.connectProject(ctx, login)
	if err != nil {
		return nil, nil, err
	}
	columns, err := func() ([]ColumnDetail, error) {
		var exists int
		if err := conn.QueryRow(ctx, confirmBaseTableSQL, schema, table).Scan(&exists); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return nil, ErrNotFound
			}
			return nil, err
		}
		columns, err := tableColumns(ctx, conn, schema, table)
		if err != nil {
			return nil, err
		}
		return columns, conn.useProjectPath(ctx)
	}()
	if err != nil {
		conn.close()
		return nil, nil, mapReadError(ctx, err)
	}
	return conn, columns, nil
}

func (c PoolCatalog) ListRows(ctx context.Context, login ProjectLogin, schema, table string, query RowQuery) (RowPage, error) {
	conn, columns, err := c.openTable(ctx, login, schema, table)
	if err != nil {
		return RowPage{}, err
	}
	defer conn.close()
	relation := pgx.Identifier{schema, table}.Sanitize()
	where, args, err := rowSearchClause(columns, query)
	if err != nil {
		return RowPage{}, err
	}
	order, err := rowOrderClause(relation, columns, query)
	if err != nil {
		return RowPage{}, err
	}
	page := RowPage{ColumnDetails: columns, Offset: query.Offset, Limit: query.Limit}
	for _, col := range columns {
		page.Columns = append(page.Columns, col.Name)
	}
	if page.Total, page.TotalExact, err = countRows(ctx, conn, relation, where, args); err != nil {
		return RowPage{}, mapReadError(ctx, err)
	}
	limit := cellLimit(maxCellCharacters, maxPageCharacters, query.Limit*len(columns))
	sql := "SELECT " + rowSelectList(columns, limit) + " FROM " + relation + where + order +
		" LIMIT $" + strconv.Itoa(len(args)+1) + " OFFSET $" + strconv.Itoa(len(args)+2)
	data, err := conn.Query(ctx, sql, append(args, query.Limit, query.Offset)...)
	if err != nil {
		return RowPage{}, mapReadError(ctx, err)
	}
	defer data.Close()
	for data.Next() {
		row, ref, cut, err := scanRow(data, columns, func(text string) (string, bool) { return cutCharacters(text, limit) })
		if err != nil {
			return RowPage{}, ErrUnavailable
		}
		page.Rows = append(page.Rows, row)
		page.Refs = append(page.Refs, ref)
		page.Cut = append(page.Cut, cut)
	}
	if err := data.Err(); err != nil {
		return RowPage{}, mapReadError(ctx, err)
	}
	return page, nil
}

func (c PoolCatalog) GetRow(ctx context.Context, login ProjectLogin, schema, table string, ref RowRef) (RowDetail, error) {
	conn, columns, err := c.openTable(ctx, login, schema, table)
	if err != nil {
		return RowDetail{}, err
	}
	defer conn.close()
	limit := cellLimit(maxRowCellBytes, maxRowBytes, len(columns))
	where, args := rowRefCondition([]RowRef{ref}, nil)
	data, err := conn.Query(ctx, "SELECT "+rowSelectList(columns, limit)+" FROM "+pgx.Identifier{schema, table}.Sanitize()+" WHERE "+where, args...)
	if err != nil {
		return RowDetail{}, mapReadError(ctx, err)
	}
	defer data.Close()
	if !data.Next() {
		if err := data.Err(); err != nil {
			return RowDetail{}, mapReadError(ctx, err)
		}
		return RowDetail{}, MutationBlocked{Message: rowGoneMessage}
	}
	row, found, cut, err := scanRow(data, columns, func(text string) (string, bool) { return cutBytes(text, limit) })
	if err != nil {
		return RowDetail{}, ErrUnavailable
	}
	return RowDetail{ColumnDetails: columns, Row: row, Ref: found, Cut: cut}, nil
}

// cellLimit shares a budget among cells. It is even, so that a cut bytea still
// ends on a whole byte.
func cellLimit(limit, budget, cells int) int {
	if cells > 0 {
		limit = min(limit, budget/cells)
	}
	return max(limit, minCellCharacters) &^ 1
}

// rowSelectList asks for one character more than the limit, which tells whether
// a value was cut without loading it.
func rowSelectList(columns []ColumnDetail, limit int) string {
	parts := []string{rowRefExpression}
	for _, col := range columns {
		if col.kind == pgtype.ByteaOID {
			parts = append(parts, "pg_catalog.encode(pg_catalog.substring("+pgx.Identifier{col.Name}.Sanitize()+", 1, "+strconv.Itoa(limit/2)+"), 'hex')")
			continue
		}
		parts = append(parts, "pg_catalog.left("+col.textExpression()+", "+strconv.Itoa(limit+1)+")")
	}
	return strings.Join(parts, ", ")
}

func scanRow(data pgx.Rows, columns []ColumnDetail, shorten func(string) (string, bool)) (map[string]any, string, []string, error) {
	values := make([]*string, len(columns)+1)
	targets := make([]any, len(values))
	for i := range values {
		targets[i] = &values[i]
	}
	if err := data.Scan(targets...); err != nil {
		return nil, "", nil, err
	}
	if values[0] == nil {
		return nil, "", nil, ErrUnavailable
	}
	ref, err := ParseRowRef(*values[0])
	if err != nil {
		return nil, "", nil, err
	}
	row := make(map[string]any, len(columns))
	cut := []string{}
	for i, col := range columns {
		value := values[i+1]
		if value == nil {
			row[col.Name] = nil
			continue
		}
		if !utf8.ValidString(*value) {
			return nil, "", nil, ErrUnavailable
		}
		cell := encodeCell(col.kind, *value)
		if text, ok := cell.(string); ok {
			short, wasCut := shorten(text)
			if wasCut {
				cut = append(cut, col.Name)
			}
			cell = short
		}
		row[col.Name] = cell
	}
	return row, ref.String(), cut, nil
}

// countRows counts, except for a big table without a search: there it returns
// what the planner expects, which follows the size of the table on disk.
func countRows(ctx context.Context, conn *projectConn, relation, where string, args []any) (int64, bool, error) {
	if where == "" {
		var raw []byte
		if err := conn.QueryRow(ctx, "EXPLAIN (FORMAT JSON) SELECT 1 FROM "+relation).Scan(&raw); err != nil {
			return 0, false, err
		}
		estimate, err := plannedRows(raw)
		if err != nil {
			return 0, false, err
		}
		if estimate > exactCountLimit {
			return estimate, false, nil
		}
	}
	var total int64
	err := conn.QueryRow(ctx, "SELECT pg_catalog.count(*) FROM "+relation+where, args...).Scan(&total)
	return total, true, err
}

// maxEstimate is the largest number a browser keeps exactly. The owner of a
// table can store statistics that lead to a far larger one.
const maxEstimate = 1<<53 - 1

func plannedRows(raw []byte) (int64, error) {
	var plans []struct {
		Plan struct {
			Rows float64 `json:"Plan Rows"`
		} `json:"Plan"`
	}
	if err := json.Unmarshal(raw, &plans); err != nil {
		return 0, err
	}
	if len(plans) != 1 {
		return 0, ErrUnavailable
	}
	rows := plans[0].Plan.Rows
	if rows < 0 {
		return 0, ErrUnavailable
	}
	return int64(min(rows, maxEstimate)), nil
}

// rowOrderClause sorts by the chosen column, or by the first one that has an
// order. The table name keeps a column from being read as the output column of
// the same name. Equal values follow the place of the row, so pages never
// repeat or skip one.
func rowOrderClause(relation string, columns []ColumnDetail, query RowQuery) (string, error) {
	var sortBy *ColumnDetail
	for i, col := range columns {
		if col.Sortable && (query.Sort == "" || col.Name == query.Sort) {
			sortBy = &columns[i]
			break
		}
	}
	const place = "tableoid, ctid"
	if sortBy == nil {
		if query.Sort != "" {
			return "", FieldError{Field: "sort", Message: "This table cannot be sorted by that column."}
		}
		return " ORDER BY " + place, nil
	}
	order := " ORDER BY " + relation + "." + pgx.Identifier{sortBy.Name}.Sanitize()
	if query.Sort != "" && query.Descending {
		order += " DESC"
		// Without the condition an index could not serve this order.
		if sortBy.Nullable {
			order += " NULLS LAST"
		}
	}
	return order + ", " + place, nil
}

var likeEscaper = strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)

// rowSearchClause looks for the text in every column except bytea. The default
// collation replaces the one of the column, because ILIKE refuses some. ILIKE is
// written as its operator, so that it cannot be one of the project.
func rowSearchClause(columns []ColumnDetail, query RowQuery) (string, []any, error) {
	searched := make([]ColumnDetail, 0, len(columns))
	for _, col := range columns {
		if col.kind != pgtype.ByteaOID && (query.Column == "" || col.Name == query.Column) {
			searched = append(searched, col)
		}
	}
	if query.Column != "" && len(searched) == 0 {
		return "", nil, FieldError{Field: "column", Message: "This table cannot be searched by that column."}
	}
	if query.Search == "" {
		return "", nil, nil
	}
	if len(searched) == 0 {
		return " WHERE false", nil, nil
	}
	ors := make([]string, len(searched))
	for i, col := range searched {
		ors[i] = "(" + col.textExpression() + ` COLLATE pg_catalog."default") OPERATOR(pg_catalog.~~*) $1`
	}
	return " WHERE (" + strings.Join(ors, " OR ") + ")", []any{"%" + likeEscaper.Replace(query.Search) + "%"}, nil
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

// keyOperatorSQL finds the operator with which the primary key itself compares.
// Written as "=", it could be one that the project put in front. A composite type
// compares as a record, and PostgreSQL cannot read a parameter of that type.
const keyOperatorSQL = `
SELECT pg_catalog.format('OPERATOR(%I.%s)', op.nspname, o.oprname), k.opcintype = 'pg_catalog.record'::pg_catalog.regtype
FROM pg_catalog.pg_index i
JOIN pg_catalog.pg_opclass k ON k.oid = i.indclass[0]
JOIN pg_catalog.pg_amop a ON a.amopfamily = k.opcfamily AND a.amopstrategy = 3
  AND a.amoplefttype = k.opcintype AND a.amoprighttype = k.opcintype
JOIN pg_catalog.pg_operator o ON o.oid = a.amopopr
JOIN pg_catalog.pg_namespace op ON op.oid = o.oprnamespace
WHERE i.indisprimary AND i.indrelid = (SELECT c.oid ` + oneTableSQL + `)`

func (c PoolCatalog) DeleteRows(ctx context.Context, login ProjectLogin, schema, table, pkColumn string, values []any) (int64, error) {
	conn, err := c.openChangeTable(ctx, login, schema, table)
	if err != nil {
		return 0, err
	}
	defer conn.close()
	var equals string
	var composite bool
	if err := conn.QueryRow(ctx, keyOperatorSQL, schema, table).Scan(&equals, &composite); err != nil {
		return 0, ErrUnavailable
	}
	if composite {
		return 0, FieldError{Field: "primary_key", Message: compositeKeyMessage}
	}
	sql, err := formatDeleteRowsSQL(schema, table, pkColumn, equals, len(values))
	if err != nil {
		return 0, err
	}
	var deleted int64
	err = conn.change(ctx, changeLockTimeout, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, sql, values...)
		deleted = tag.RowsAffected()
		return err
	})
	if err != nil {
		return 0, mapDeleteRowsError(err)
	}
	return deleted, nil
}

const extensionTableSQL = `SELECT EXISTS (
	SELECT 1
	FROM pg_catalog.pg_depend d
	WHERE d.classid = 'pg_catalog.pg_class'::pg_catalog.regclass
	  AND d.objid = c.oid
	  AND d.deptype = 'e'
)` + oneTableSQL

func mapDeleteRowsError(err error) error {
	if errors.Is(err, errOutcomeUnknown) {
		return OutcomeUnknown{Message: deleteUnknownMessage}
	}
	var blocked MutationBlocked
	if errors.As(err, &blocked) {
		return blocked
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		switch pgErr.Code {
		case "23503", "23001": // foreign key violation, restrict violation
			return MutationBlocked{Message: rowsReferencedMessage}
		case "55P03", "40P01":
			return MutationBlocked{Message: deleteBusyMessage}
		case "57014":
			return MutationBlocked{Message: deleteTooSlowMessage}
		case "40001":
			return MutationBlocked{Message: rowsChangedMessage}
		case "42501":
			return MutationBlocked{Message: deleteNotAllowedMessage}
		case "25006":
			return MutationBlocked{Message: deleteReadOnlyMessage}
		case "P0001": // raised by a trigger
			return MutationBlocked{Message: deleteSkippedMessage}
		case "22P02", "22003", "22007", "22008", "22021", "22023":
			return FieldError{Field: "primary_key_values", Message: invalidKeyValuesMessage}
		}
	}
	return ErrUnavailable
}

func formatDeleteRowsSQL(schema, table, pkColumn, equals string, n int) (string, error) {
	if n < 1 || n > MaxRowDeleteValues {
		return "", FieldError{Field: "primary_key_values", Message: "Select between 1 and 500 primary key values."}
	}
	quotedPK, err := QuoteCatalogIdentifier(pkColumn)
	if err != nil {
		return "", ErrUnavailable
	}
	matches := make([]string, n)
	for i := range matches {
		matches[i] = quotedPK + " " + equals + " $" + strconv.Itoa(i+1)
	}
	relation := pgx.Identifier{schema, table}.Sanitize()
	return "DELETE FROM " + relation + " WHERE " + strings.Join(matches, " OR "), nil
}
