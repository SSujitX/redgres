import type { ColumnDetail, RowPage } from "../../api/postgres";
import { isBooleanType, isLongType, isNumericType, isTextType, shortType } from "../../text/shortType";
import type { GridColumn, GridRow } from "../data/DataGrid";

/** A cell of the answer as the text PostgreSQL accepts back. */
export function cellValue(value: unknown): string | null {
  if (value === null || value === undefined) {
    return null;
  }
  if (typeof value === "string") {
    return value;
  }
  return typeof value === "object" ? JSON.stringify(value) : String(value);
}

export function columnDetails(page: RowPage): ColumnDetail[] {
  if (page.column_details && page.column_details.length > 0) {
    return page.column_details;
  }
  return (page.columns ?? []).map((name) => ({
    name,
    type: "",
    nullable: true,
    has_default: false,
    primary_key: false,
    editable: false,
    sortable: false,
  }));
}

export function gridColumns(details: ColumnDetail[]): GridColumn[] {
  return details.map((column) => ({
    id: column.name,
    label: column.name,
    type: shortType(column.type),
    typeTitle: column.type,
    primaryKey: column.primary_key,
    numeric: isNumericType(column.type),
    boolean: isBooleanType(column.type),
    long: isLongType(column.type),
    emptyText: isTextType(column.type),
    nullable: column.nullable,
    editable: column.editable,
    sortable: column.sortable,
  }));
}

export function gridRows(page: RowPage, details: ColumnDetail[]): GridRow[] {
  const keys = details.filter((column) => column.primary_key);
  return (page.rows ?? []).map((row, index) => {
    const cut = page.cut?.[index] ?? [];
    return {
      id: page.refs?.[index] ?? String(index),
      number: (page.offset ?? 0) + index + 1,
      label:
        keys.length > 0
          ? keys.map((column) => `${column.name} ${cellValue(row[column.name]) ?? "NULL"}`).join(", ")
          : `row ${(page.offset ?? 0) + index + 1}`,
      cells: details.map((column) => ({ value: cellValue(row[column.name]), cut: cut.includes(column.name) })),
    };
  });
}

const refusals: Record<string, string> = {
  invalid: "This is not a valid value for this column.",
  required: "This column needs a value.",
  unique: "Another row already has this value.",
  foreign_key: "This does not match a row in the table it points to, or other rows point to the old value.",
  check: "A rule of this table does not allow this value.",
  too_long: "This value is too long for this column.",
  not_editable: "PostgreSQL fills this column itself.",
};

/** `{"0.email":"unique"}` by change and column. A new row names only the column. */
export function refusalsByField(fields: Record<string, string> | undefined): Map<string, string> {
  return new Map(
    Object.entries(fields ?? {}).map(([name, reason]) => [name, refusals[reason] ?? "PostgreSQL refused this value."]),
  );
}
