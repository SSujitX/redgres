package postgresadmin

import (
	"errors"
	"strconv"
	"strings"
)

var errInvalidRowRef = errors.New("invalid row reference")

// RowRef is one version of one row: the table (or partition) that holds it, its
// place there, and the transaction that wrote it. Any change to the row gives it
// another version, so a stale reference finds nothing.
type RowRef struct {
	table  uint32
	block  uint32
	offset uint16
	xmin   uint32
}

// String is the opaque text the API hands out. ParseRowRef reads it.
func (r RowRef) String() string {
	return strings.Join([]string{
		strconv.FormatUint(uint64(r.table), 10),
		strconv.FormatUint(uint64(r.block), 10),
		strconv.FormatUint(uint64(r.offset), 10),
		strconv.FormatUint(uint64(r.xmin), 10),
	}, ".")
}

// ParseRowRef accepts exactly what String writes.
func ParseRowRef(raw string) (RowRef, error) {
	parts := strings.Split(raw, ".")
	if len(parts) != 4 {
		return RowRef{}, errInvalidRowRef
	}
	var values [4]uint64
	for i, bits := range [4]int{32, 32, 16, 32} {
		value, err := strconv.ParseUint(parts[i], 10, bits)
		if err != nil {
			return RowRef{}, errInvalidRowRef
		}
		values[i] = value
	}
	ref := RowRef{table: uint32(values[0]), block: uint32(values[1]), offset: uint16(values[2]), xmin: uint32(values[3])}
	if ref.String() != raw {
		return RowRef{}, errInvalidRowRef
	}
	return ref, nil
}

// scannedRowRef builds a reference from the system columns as PostgreSQL prints
// them; a ctid looks like "(0,1)".
func scannedRowRef(tableoid, ctid, xmin string) (RowRef, error) {
	place, ok := strings.CutPrefix(ctid, "(")
	place, closed := strings.CutSuffix(place, ")")
	if !ok || !closed {
		return RowRef{}, errInvalidRowRef
	}
	return ParseRowRef(tableoid + "." + strings.Replace(place, ",", ".", 1) + "." + xmin)
}

func (r RowRef) ctid() string {
	return "(" + strconv.FormatUint(uint64(r.block), 10) + "," + strconv.FormatUint(uint64(r.offset), 10) + ")"
}

// rowRefCondition matches the given versions. PostgreSQL only looks inside the
// relation of the statement and its partitions, so the tableoid test cannot
// reach another table.
func rowRefCondition(refs []RowRef, args []any) (string, []any) {
	ors := make([]string, len(refs))
	for i, ref := range refs {
		n := len(args)
		ors[i] = "(tableoid = $" + strconv.Itoa(n+1) + "::pg_catalog.oid AND ctid = $" + strconv.Itoa(n+2) +
			"::pg_catalog.tid AND xmin = $" + strconv.Itoa(n+3) + "::pg_catalog.xid)"
		args = append(args, strconv.FormatUint(uint64(ref.table), 10), ref.ctid(), strconv.FormatUint(uint64(ref.xmin), 10))
	}
	return strings.Join(ors, " OR "), args
}
