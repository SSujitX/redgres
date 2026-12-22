import { useEffect, useState, type RefObject } from "react";
import { errorMessage, fetchPostgresRow, type ColumnDetail } from "../../api/postgres";
import Dialog, { DialogError } from "../../components/Dialog";
import { displayText } from "../../text/displayText";
import ValueField from "../data/ValueField";
import { cellValue } from "./rows";

export type RowValues = Record<string, string | null>;

/** A row with its values whole, to read or to change. Changes go to the review, not to the database. */
export function OpenRowDialog({
  db,
  schema,
  table,
  label,
  rowRef,
  focusColumn,
  editable,
  drafts,
  returnFocusRef,
  onClose,
  onKeep,
}: {
  db: string;
  schema: string;
  table: string;
  label: string;
  rowRef: string;
  focusColumn: string | null;
  editable: boolean;
  /** Values of this row that were already changed. */
  drafts: ReadonlyMap<string, string | null> | undefined;
  returnFocusRef: RefObject<HTMLElement | null>;
  onClose: () => void;
  onKeep: (values: RowValues, stored: RowValues) => void;
}) {
  const [columns, setColumns] = useState<ColumnDetail[] | null>(null);
  const [stored, setStored] = useState<RowValues>({});
  const [cut, setCut] = useState<string[]>([]);
  const [values, setValues] = useState<RowValues>(() => Object.fromEntries(drafts ?? []));
  const [error, setError] = useState("");

  useEffect(() => {
    const controller = new AbortController();
    fetchPostgresRow(db, schema, table, rowRef, { signal: controller.signal }).then(
      (result) => {
        if (controller.signal.aborted) {
          return;
        }
        const { row, column_details: details } = result.body;
        if (result.status !== 200 || !row || !details) {
          setError(
            result.status === 409
              ? "This row changed or was deleted since you loaded it. Load the rows again."
              : errorMessage(result.body, "This row could not be loaded. Try again."),
          );
          return;
        }
        setStored(Object.fromEntries(details.map((column) => [column.name, cellValue(row[column.name])])));
        setCut(result.body.cut ?? []);
        setColumns(details);
      },
      () => {
        if (!controller.signal.aborted) {
          setError("This row could not be loaded. Try again.");
        }
      },
    );
    return () => controller.abort();
  }, [db, schema, table, rowRef]);

  // The value the reader came for, once it is there.
  useEffect(() => {
    if (columns && focusColumn) {
      const field = document.querySelector<HTMLElement>(`[data-column="${CSS.escape(focusColumn)}"] :is(input, select, textarea)`);
      field?.focus();
      field?.scrollIntoView?.({ block: "nearest" });
    }
  }, [columns, focusColumn]);

  const changed = Object.entries(values).filter(([name, value]) => value !== stored[name]);

  return (
    <Dialog
      title={label}
      intro={
        <span className="identifier">
          {displayText(schema)}.{displayText(table)}
        </span>
      }
      cancelLabel={editable ? "Cancel" : "Close"}
      confirmLabel={editable && columns ? "Review changes" : undefined}
      wide
      incomplete={changed.length === 0 && !drafts?.size}
      submitting={false}
      loading={columns === null && error === ""}
      returnFocusRef={returnFocusRef}
      onCancel={onClose}
      onConfirm={() => onKeep(Object.fromEntries(changed), stored)}
    >
      <DialogError>{error}</DialogError>
      {columns === null && error === "" ? (
        <p className="muted-copy" role="status">
          Loading the row.
        </p>
      ) : null}
      {columns ? (
        <div className="value-fields">
          {columns.map((column) => {
            const partial = cut.includes(column.name);
            return (
              <div key={column.name} data-column={column.name}>
                <ValueField
                  name={column.name}
                  type={column.type}
                  nullable={column.nullable}
                  stored={stored[column.name]}
                  value={values[column.name]}
                  readOnly={!editable || !column.editable || partial}
                  hint={
                    partial
                      ? "This value is longer than 256 KiB. Only its start is shown, so it cannot be changed here."
                      : editable && !column.editable
                        ? "PostgreSQL fills this column itself."
                        : ""
                  }
                  onChange={(value) =>
                    setValues((current) => {
                      const next = { ...current };
                      if (value === undefined) {
                        delete next[column.name];
                      } else {
                        next[column.name] = value;
                      }
                      return next;
                    })
                  }
                />
              </div>
            );
          })}
        </div>
      ) : null}
    </Dialog>
  );
}

/** Adding a row overwrites nothing, so it needs no password. */
export function AddRowDialog({
  schema,
  table,
  columns,
  error,
  problems,
  submitting,
  returnFocusRef,
  onCancel,
  onConfirm,
}: {
  schema: string;
  table: string;
  columns: ColumnDetail[];
  error: string;
  /** By column name. */
  problems: Record<string, string>;
  submitting: boolean;
  returnFocusRef: RefObject<HTMLElement | null>;
  onCancel: () => void;
  onConfirm: (values: RowValues) => void;
}) {
  const [values, setValues] = useState<RowValues>({});
  const fields = columns.filter((column) => column.editable);
  const missing = fields.some((column) => !column.nullable && !column.has_default && values[column.name] === undefined);
  return (
    <Dialog
      title="Add a row"
      intro={
        <>
          To{" "}
          <span className="identifier">
            {displayText(schema)}.{displayText(table)}
          </span>
          . A column you leave empty gets the value shown in it.
        </>
      }
      confirmLabel="Add row"
      wide
      incomplete={missing}
      submitting={submitting}
      returnFocusRef={returnFocusRef}
      onCancel={onCancel}
      onConfirm={() => onConfirm(values)}
    >
      <div className="value-fields">
        {fields.map((column) => (
          <ValueField
            key={column.name}
            name={column.name}
            type={column.type}
            nullable={column.nullable}
            value={values[column.name]}
            placeholder={column.has_default ? "Default" : column.nullable ? "NULL" : "Needs a value"}
            problem={problems[column.name]}
            readOnly={submitting}
            onChange={(value) =>
              setValues((current) => {
                const next = { ...current };
                if (value === undefined) {
                  delete next[column.name];
                } else {
                  next[column.name] = value;
                }
                return next;
              })
            }
          />
        ))}
      </div>
      <DialogError>{error}</DialogError>
    </Dialog>
  );
}
