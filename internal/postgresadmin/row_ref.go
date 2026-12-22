package postgresadmin

import (
	"errors"
	"strconv"
	"strings"
)

var errInvalidRowRef = errors.New("invalid row reference")

// RowRef is one version of one row: the database, the table (or partition) and
// the file that hold it, its place there, and the transaction that wrote it. Any
// change to the row gives it another version, so a stale reference finds
// nothing. The file is part of it because CLUSTER and VACUUM FULL move rows to a
// new file and leave the writing transaction as it was.
type RowRef struct {
	database uint32
	table    uint32
	file     uint32
	block    uint32
	offset   uint16
	xmin     uint32
}

// equals cannot be an operator of the project, whatever its search path says.
const equals = " OPERATOR(pg_catalog.=) "

const currentDatabaseSQL = "(SELECT d.oid FROM pg_catalog.pg_database d WHERE d.datname" + equals + "pg_catalog.current_database())"

// rowRefExpression prints the reference of a row; a ctid looks like "(0,1)".
const rowRefExpression = "pg_catalog.concat_ws('.', " + currentDatabaseSQL +
	", tableoid, pg_catalog.pg_relation_filenode(tableoid), pg_catalog.translate(ctid::pg_catalog.text, ',()', '.'), xmin)"

// String is the opaque text the API hands out. ParseRowRef reads it.
func (r RowRef) String() string {
	return strings.Join([]string{
		oidText(r.database),
		oidText(r.table),
		oidText(r.file),
		oidText(r.block),
		strconv.FormatUint(uint64(r.offset), 10),
		oidText(r.xmin),
	}, ".")
}

func oidText(value uint32) string {
	return strconv.FormatUint(uint64(value), 10)
}

// ParseRowRef accepts exactly what String writes.
func ParseRowRef(raw string) (RowRef, error) {
	parts := strings.Split(raw, ".")
	if len(parts) != 6 {
		return RowRef{}, errInvalidRowRef
	}
	var values [6]uint64
	for i, bits := range [6]int{32, 32, 32, 32, 16, 32} {
		value, err := strconv.ParseUint(parts[i], 10, bits)
		if err != nil {
			return RowRef{}, errInvalidRowRef
		}
		values[i] = value
	}
	ref := RowRef{
		database: uint32(values[0]), table: uint32(values[1]), file: uint32(values[2]),
		block: uint32(values[3]), offset: uint16(values[4]), xmin: uint32(values[5]),
	}
	if ref.String() != raw {
		return RowRef{}, errInvalidRowRef
	}
	return ref, nil
}

func (r RowRef) ctid() string {
	return "(" + oidText(r.block) + "," + strconv.FormatUint(uint64(r.offset), 10) + ")"
}

// rowRefCondition matches the given versions. PostgreSQL only looks inside the
// relation of the statement, its partitions and its children, so the tableoid
// test cannot reach another table.
func rowRefCondition(refs []RowRef, args []any) (string, []any) {
	for _, ref := range refs {
		if ref.database != refs[0].database {
			return "false", args
		}
	}
	param := func(value, kind string) string {
		args = append(args, value)
		return "$" + strconv.Itoa(len(args)) + "::pg_catalog." + kind
	}
	ors := make([]string, len(refs))
	for i, ref := range refs {
		ors[i] = "(tableoid" + equals + param(oidText(ref.table), "oid") +
			" AND ctid" + equals + param(ref.ctid(), "tid") +
			" AND xmin" + equals + param(oidText(ref.xmin), "xid") +
			" AND pg_catalog.pg_relation_filenode(tableoid)" + equals + param(oidText(ref.file), "oid") + ")"
	}
	return currentDatabaseSQL + equals + param(oidText(refs[0].database), "oid") + " AND (" + strings.Join(ors, " OR ") + ")", args
}
