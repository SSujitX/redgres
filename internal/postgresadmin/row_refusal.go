package postgresadmin

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5/pgconn"
)

const (
	reasonInvalid     = "invalid"
	reasonRequired    = "required"
	reasonUnique      = "unique"
	reasonForeignKey  = "foreign_key"
	reasonCheck       = "check"
	reasonTooLong     = "too_long"
	reasonNotEditable = "not_editable"
)

const nothingSaved = "Nothing was saved."

// RowRefusal is a 400 for a change PostgreSQL does not accept. The message and
// Fields name columns and never repeat a value or the server's own text.
type RowRefusal struct {
	Message string
	Fields  map[string]string
}

func (e RowRefusal) Error() string {
	return e.Message
}

func newRowRefusal(index int, columns []string, reason, message string) RowRefusal {
	fields := make(map[string]string, len(columns))
	for _, column := range columns {
		fields[strconv.Itoa(index)+"."+column] = reason
	}
	return RowRefusal{Message: message, Fields: fields}
}

// refusal finds out which column a failed change is about. PostgreSQL names
// only a constraint, or nothing at all when a value does not fit its type.
type refusal struct {
	conn    *projectConn
	schema  string
	table   string
	columns []ColumnDetail
	changes []RowChange
	// current is the change that failed, or -1 when the whole batch did.
	current int
}

func (r refusal) explain(ctx context.Context, err error) error {
	if errors.Is(err, errOutcomeUnknown) {
		return OutcomeUnknown{Message: changeUnknownMessage}
	}
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) {
		var blocked MutationBlocked
		if errors.As(err, &blocked) {
			return blocked
		}
		return ErrUnavailable
	}
	switch pgErr.Code {
	case "55P03", "40P01":
		return MutationBlocked{Message: rowsBusyMessage}
	case "57014":
		return MutationBlocked{Message: changeTooSlowMessage}
	case "40001":
		return MutationBlocked{Message: rowChangedMessage}
	case "42501":
		return MutationBlocked{Message: changeNotAllowedMessage}
	case "25006":
		return MutationBlocked{Message: changeReadOnlyMessage}
	case "23502":
		return r.missing(ctx, pgErr)
	case "23505", "23P01", "23503", "23001", "23514":
		return r.constraint(ctx, pgErr)
	}
	switch pgErr.Code[:2] {
	case "22":
		return r.value(ctx)
	case "23", "44", "54", "P0", "42":
		return RowRefusal{Message: refusedMessage}
	}
	return ErrUnavailable
}

func (r refusal) missing(ctx context.Context, pgErr *pgconn.PgError) error {
	if pgErr.ColumnName != "" {
		if _, ok := columnNamed(r.columns, pgErr.ColumnName); ok && r.ownTable(ctx, pgErr) {
			return newRowRefusal(max(r.current, 0), []string{pgErr.ColumnName}, reasonRequired, pgErr.ColumnName+" needs a value. "+nothingSaved)
		}
		return RowRefusal{Message: refusedMessage}
	}
	// A domain that forbids NULL does not say which column it stands for.
	if r.current >= 0 {
		for _, col := range r.columns {
			if value, ok := r.changes[r.current].Set[col.Name]; ok && value == nil && !col.Nullable {
				return newRowRefusal(r.current, []string{col.Name}, reasonRequired, col.Name+" needs a value. "+nothingSaved)
			}
		}
	}
	return RowRefusal{Message: refusedMessage}
}

// value asks PostgreSQL about each value of the failed change on its own.
func (r refusal) value(ctx context.Context) error {
	if r.current < 0 {
		return RowRefusal{Message: refusedMessage}
	}
	for _, col := range r.columns {
		value, ok := r.changes[r.current].Set[col.Name]
		if !ok || value == nil {
			continue
		}
		var code *string
		err := r.conn.QueryRow(ctx, "SELECT sql_error_code FROM pg_catalog.pg_input_error_info($1, $2)", *value, col.typeName).Scan(&code)
		if err != nil {
			var pgErr *pgconn.PgError
			if !errors.As(err, &pgErr) {
				return ErrUnavailable
			}
			code = &pgErr.Code
		}
		if code == nil {
			continue
		}
		switch *code {
		case "22001":
			return newRowRefusal(r.current, []string{col.Name}, reasonTooLong, "The value for "+col.Name+" is too long. "+nothingSaved)
		case "23514":
			return newRowRefusal(r.current, []string{col.Name}, reasonCheck, "The database does not allow this value for "+col.Name+". "+nothingSaved)
		default:
			return newRowRefusal(r.current, []string{col.Name}, reasonInvalid, "The value for "+col.Name+" does not fit its type, "+col.Type+". "+nothingSaved)
		}
	}
	return RowRefusal{Message: refusedMessage}
}

// ownTablesSQL lists the table with its partitions and children, because an
// error names the partition that holds the row.
const ownTablesSQL = `
WITH RECURSIVE own AS (
	SELECT c.oid
	FROM pg_catalog.pg_class c
	JOIN pg_catalog.pg_namespace n ON n.oid = c.relnamespace
	WHERE n.nspname = $1 AND c.relname = $2
	UNION
	SELECT i.inhrelid FROM pg_catalog.pg_inherits i JOIN own ON own.oid = i.inhparent
), failed AS (
	SELECT c.oid
	FROM pg_catalog.pg_class c
	JOIN pg_catalog.pg_namespace n ON n.oid = c.relnamespace
	WHERE n.nspname = $3 AND c.relname = $4
)`

func (r refusal) ownTable(ctx context.Context, pgErr *pgconn.PgError) bool {
	var own bool
	err := r.conn.QueryRow(ctx, ownTablesSQL+` SELECT EXISTS (SELECT 1 FROM own JOIN failed USING (oid))`,
		r.schema, r.table, pgErr.SchemaName, pgErr.TableName).Scan(&own)
	return err == nil && own
}

// constraintColumnsSQL returns the columns of this table that a constraint or
// unique index is about. "referenced" marks a foreign key of another table that
// points here. Without a constraint name a partitioned table found no partition.
const constraintColumnsSQL = ownTablesSQL + `
SELECT a.attname::pg_catalog.text, found.referenced
FROM (
	SELECT k.conrelid AS relation, u.attnum, u.place, false AS referenced
	FROM pg_catalog.pg_constraint k
	JOIN own ON own.oid = k.conrelid
	JOIN failed ON failed.oid = k.conrelid
	CROSS JOIN LATERAL pg_catalog.unnest(k.conkey) WITH ORDINALITY AS u(attnum, place)
	WHERE k.conname = $5
	UNION ALL
	SELECT k.confrelid, u.attnum, u.place, true
	FROM pg_catalog.pg_constraint k
	JOIN own ON own.oid = k.confrelid
	JOIN failed ON failed.oid = k.conrelid
	CROSS JOIN LATERAL pg_catalog.unnest(k.confkey) WITH ORDINALITY AS u(attnum, place)
	WHERE k.conname = $5 AND k.contype = 'f'
	UNION ALL
	SELECT DISTINCT x.indrelid, d.refobjsubid::pg_catalog.int2, d.refobjsubid::pg_catalog.int8, false
	FROM pg_catalog.pg_index x
	JOIN own ON own.oid = x.indrelid
	JOIN failed ON failed.oid = x.indrelid
	JOIN pg_catalog.pg_class i ON i.oid = x.indexrelid AND i.relname = $5
	JOIN pg_catalog.pg_depend d ON d.classid = 'pg_catalog.pg_class'::pg_catalog.regclass AND d.objid = i.oid
		AND d.refclassid = 'pg_catalog.pg_class'::pg_catalog.regclass AND d.refobjid = x.indrelid AND d.refobjsubid > 0
	UNION ALL
	SELECT p.partrelid, u.attnum, u.place, false
	FROM pg_catalog.pg_partitioned_table p
	JOIN own ON own.oid = p.partrelid
	JOIN failed ON failed.oid = p.partrelid
	CROSS JOIN LATERAL pg_catalog.unnest(p.partattrs::pg_catalog.int2[]) WITH ORDINALITY AS u(attnum, place)
	WHERE $5 = ''
) found
JOIN pg_catalog.pg_attribute a ON a.attrelid = found.relation AND a.attnum = found.attnum AND a.attnum > 0
ORDER BY found.referenced, found.place
`

func (r refusal) constraint(ctx context.Context, pgErr *pgconn.PgError) error {
	if pgErr.TableName == "" {
		// A domain check belongs to a type, not to a table.
		return r.value(ctx)
	}
	rows, err := r.conn.Query(ctx, constraintColumnsSQL, r.schema, r.table, pgErr.SchemaName, pgErr.TableName, pgErr.ConstraintName)
	if err != nil {
		return RowRefusal{Message: refusedMessage}
	}
	defer rows.Close()
	var own, referenced []string
	for rows.Next() {
		var name string
		var other bool
		if err := rows.Scan(&name, &other); err != nil {
			return RowRefusal{Message: refusedMessage}
		}
		list := &own
		if other {
			list = &referenced
		}
		if !slices.Contains(*list, name) {
			*list = append(*list, name)
		}
	}
	if rows.Err() != nil {
		return RowRefusal{Message: refusedMessage}
	}
	index := r.current
	if index < 0 {
		index = max(slices.IndexFunc(r.changes, func(change RowChange) bool {
			return setsAny(change, own) || setsAny(change, referenced)
		}), 0)
	}
	change := r.changes[index]
	if len(own) == 0 || (len(referenced) > 0 && !setsAny(change, own)) {
		if len(referenced) == 0 {
			return RowRefusal{Message: refusedMessage}
		}
		return newRowRefusal(index, referenced, reasonForeignKey, "Other rows still use the old value of "+joinNames(referenced)+". "+nothingSaved)
	}
	names := joinNames(own)
	switch {
	case pgErr.Code == "23505":
		return newRowRefusal(index, own, reasonUnique, "Another row already has this value for "+names+". "+nothingSaved)
	case pgErr.Code == "23P01":
		return newRowRefusal(index, own, reasonUnique, "The value for "+names+" overlaps with another row. "+nothingSaved)
	case pgErr.Code == "23503" || pgErr.Code == "23001":
		return newRowRefusal(index, own, reasonForeignKey, "The value for "+names+" points to a row that does not exist. "+nothingSaved)
	case pgErr.ConstraintName == "":
		return newRowRefusal(index, own, reasonCheck, "The table has no partition for this value of "+names+". "+nothingSaved)
	default:
		return newRowRefusal(index, own, reasonCheck, "The database does not allow this value for "+names+". "+nothingSaved)
	}
}

func setsAny(change RowChange, columns []string) bool {
	return slices.ContainsFunc(columns, func(name string) bool {
		_, ok := change.Set[name]
		return ok
	})
}

func joinNames(names []string) string {
	if len(names) < 2 {
		return strings.Join(names, "")
	}
	return strings.Join(names[:len(names)-1], ", ") + " and " + names[len(names)-1]
}
