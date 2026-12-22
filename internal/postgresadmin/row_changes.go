package postgresadmin

import (
	"context"
	"errors"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// An application may hold a lock on the rows or the table. Every change gives
// up early and says so instead of hanging until the request ends.
const (
	changeLockTimeout      = "3s"
	changeStatementTimeout = "60s"
)

func boundChange(ctx context.Context, tx pgx.Tx) error {
	_, err := tx.Exec(ctx, "SELECT pg_catalog.set_config('lock_timeout', $1, true), pg_catalog.set_config('statement_timeout', $2, true)", changeLockTimeout, changeStatementTimeout)
	return err
}

// openChangeTable connects for changing one table. Rows of a table an extension
// owns are its configuration, not project data.
func (c PoolCatalog) openChangeTable(ctx context.Context, login ProjectLogin, schema, table string) (*pgx.Conn, error) {
	if err := validateTablePath(login.Database, schema, table); err != nil {
		return nil, err
	}
	conn, err := c.connectProject(ctx, login)
	if err != nil {
		return nil, err
	}
	var extension bool
	err = conn.QueryRow(ctx, extensionTableSQL, schema, table).Scan(&extension)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		err = ErrNotFound
	case err != nil:
		err = ErrUnavailable
	case extension:
		err = ErrProtected
	default:
		return conn, nil
	}
	closeConn(conn)
	return nil, err
}

// InsertRow adds one row and returns the names of the columns it set.
func (c PoolCatalog) InsertRow(ctx context.Context, login ProjectLogin, schema, table string, values map[string]*string) ([]string, error) {
	return c.saveRows(ctx, login, schema, table, []RowChange{{Set: values}}, func(relation string, columns []string, args []any, _ RowRef) (string, []any) {
		if len(columns) == 0 {
			return "INSERT INTO " + relation + " DEFAULT VALUES", nil
		}
		params := make([]string, len(columns))
		for i := range columns {
			params[i] = "$" + strconv.Itoa(i+1)
		}
		return "INSERT INTO " + relation + " (" + strings.Join(columns, ", ") + ") VALUES (" + strings.Join(params, ", ") + ")", args
	}, false)
}

// UpdateRows saves every change or none and returns the names of the columns
// that were set.
func (c PoolCatalog) UpdateRows(ctx context.Context, login ProjectLogin, schema, table string, changes []RowChange) ([]string, error) {
	return c.saveRows(ctx, login, schema, table, changes, func(relation string, columns []string, args []any, ref RowRef) (string, []any) {
		sets := make([]string, len(columns))
		for i, column := range columns {
			sets[i] = column + " = $" + strconv.Itoa(i+1)
		}
		where, args := rowRefCondition([]RowRef{ref}, args)
		return "UPDATE " + relation + " SET " + strings.Join(sets, ", ") + " WHERE " + where, args
	}, true)
}

// saveRows runs one statement per change. A value is a parameter without a cast:
// PostgreSQL gives it the type of its column and refuses what does not fit. An
// explicit cast would silently shorten a text to the length of the column.
func (c PoolCatalog) saveRows(ctx context.Context, login ProjectLogin, schema, table string, changes []RowChange, statement func(relation string, columns []string, args []any, ref RowRef) (string, []any), versioned bool) ([]string, error) {
	conn, err := c.openChangeTable(ctx, login, schema, table)
	if err != nil {
		return nil, err
	}
	defer closeConn(conn)
	columns, err := tableColumns(ctx, conn, schema, table)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			return nil, ErrNotFound
		}
		return nil, ErrUnavailable
	}
	touched, err := changedColumns(columns, changes)
	if err != nil {
		return nil, err
	}
	relation := pgx.Identifier{schema, table}.Sanitize()
	current := -1
	err = c.runTx(ctx, conn, func(tx pgx.Tx) error {
		if err := boundChange(ctx, tx); err != nil {
			return err
		}
		for i, change := range changes {
			current = i
			var names []string
			var args []any
			for _, col := range columns {
				if value, ok := change.Set[col.Name]; ok {
					names = append(names, pgx.Identifier{col.Name}.Sanitize())
					args = append(args, value)
				}
			}
			sql, args := statement(relation, names, args, change.Ref)
			tag, err := tx.Exec(ctx, sql, args...)
			if err != nil {
				return err
			}
			if tag.RowsAffected() == 1 {
				continue
			}
			if !versioned {
				return MutationBlocked{Message: changeSkippedMessage}
			}
			return missedRows(ctx, tx, relation, []RowRef{change.Ref}, tag.RowsAffected(), rowChangedMessage, changeSkippedMessage)
		}
		current = -1 // a refusal from here on comes from a deferred constraint
		return nil
	})
	if err != nil {
		return nil, refusal{conn: conn, schema: schema, table: table, columns: columns, changes: changes, current: current}.explain(ctx, err)
	}
	return touched, nil
}

// changedColumns checks every column of a request against the catalog and
// returns the ones it names, in table order.
func changedColumns(columns []ColumnDetail, changes []RowChange) ([]string, error) {
	used := map[string]struct{}{}
	for i, change := range changes {
		for name := range change.Set {
			col, ok := columnNamed(columns, name)
			if !ok {
				return nil, newRowRefusal(i, []string{name}, reasonNotEditable, "This table has no column named "+name+". "+nothingSaved)
			}
			if !col.Editable {
				return nil, newRowRefusal(i, []string{name}, reasonNotEditable, name+" is filled in by PostgreSQL and cannot be set. "+nothingSaved)
			}
			used[name] = struct{}{}
		}
	}
	names := make([]string, 0, len(used))
	for _, col := range columns {
		if _, ok := used[col.Name]; ok {
			names = append(names, col.Name)
		}
	}
	return names, nil
}

// missedRows explains a statement that did not reach every row it named. Rows
// that are still there in the same version were held back by a trigger.
func missedRows(ctx context.Context, tx pgx.Tx, relation string, refs []RowRef, affected int64, changed, skipped string) error {
	where, args := rowRefCondition(refs, nil)
	var left int64
	if err := tx.QueryRow(ctx, "SELECT pg_catalog.count(*) FROM "+relation+" WHERE "+where, args...).Scan(&left); err != nil {
		return err
	}
	if left > 0 && left+affected >= int64(len(refs)) {
		return MutationBlocked{Message: skipped}
	}
	return MutationBlocked{Message: changed}
}

// DeleteRowVersions deletes exactly the given rows or none. One statement, so
// that rows which reference each other can leave together.
func (c PoolCatalog) DeleteRowVersions(ctx context.Context, login ProjectLogin, schema, table string, refs []RowRef) (int64, error) {
	conn, err := c.openChangeTable(ctx, login, schema, table)
	if err != nil {
		return 0, err
	}
	defer closeConn(conn)
	relation := pgx.Identifier{schema, table}.Sanitize()
	where, args := rowRefCondition(refs, nil)
	err = c.runTx(ctx, conn, func(tx pgx.Tx) error {
		if err := boundChange(ctx, tx); err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, "DELETE FROM "+relation+" WHERE "+where, args...)
		if err != nil {
			return err
		}
		if tag.RowsAffected() != int64(len(refs)) {
			return missedRows(ctx, tx, relation, refs, tag.RowsAffected(), rowsChangedMessage, deleteSkippedMessage)
		}
		return nil
	})
	if err != nil {
		err = mapDeleteRowsError(err)
		var field FieldError
		if errors.As(err, &field) {
			// The request held no values, so a trigger failed on its own.
			err = MutationBlocked{Message: deleteSkippedMessage}
		}
		return 0, err
	}
	return int64(len(refs)), nil
}

// inheritedSQL is true for an ordinary table that other tables inherit from.
// TRUNCATE would empty those too, and nothing on the page names them.
// The partitions of a partitioned table are part of it.
const inheritedSQL = `
SELECT EXISTS (
	SELECT 1
	FROM pg_catalog.pg_inherits i
	JOIN pg_catalog.pg_class c ON c.oid = i.inhparent
	JOIN pg_catalog.pg_namespace n ON n.oid = c.relnamespace
	WHERE n.nspname = $1 AND c.relname = $2 AND c.relkind = 'r'
)`

// TruncateTable empties one table.
func (c PoolCatalog) TruncateTable(ctx context.Context, login ProjectLogin, schema, table string) error {
	sql, err := formatTruncateSQL([]TableItem{{Schema: schema, Name: table}})
	if err != nil {
		return err
	}
	conn, err := c.openChangeTable(ctx, login, schema, table)
	if err != nil {
		return err
	}
	defer closeConn(conn)
	err = c.runTx(ctx, conn, func(tx pgx.Tx) error {
		if err := boundChange(ctx, tx); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, sql); err != nil {
			return err
		}
		// Now nobody can add a child before the commit.
		var inherited bool
		if err := tx.QueryRow(ctx, inheritedSQL, schema, table).Scan(&inherited); err != nil {
			return err
		}
		if inherited {
			return MutationBlocked{Message: tableInheritedMessage}
		}
		return nil
	})
	var blocked MutationBlocked
	if errors.As(err, &blocked) {
		return blocked
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		switch pgErr.Code {
		case "0A000":
			return MutationBlocked{Message: tableReferencedMessage}
		case "55P03", "40P01":
			return MutationBlocked{Message: tableBusyMessage}
		case "42501":
			return MutationBlocked{Message: truncateNotAllowedMessage}
		case "57014":
			return MutationBlocked{Message: deleteTooSlowMessage}
		}
	}
	if err != nil {
		return ErrUnavailable
	}
	return nil
}
