import { useEffect, useRef, useState, type RefObject } from "react";
import { loadMessage } from "../../api/client";
import { fetchPostgresRow, type ColumnDetail } from "../../api/postgres";
import Dialog from "../../components/Dialog";
import LoadProblem from "../../components/LoadProblem";
import { displayText } from "../../text/displayText";
import { countOf } from "../../text/formatCount";
import ValueField from "../data/ValueField";
import { cellValue } from "./rows";

const missing = "this row cannot be shown";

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
  const [before] = useState<RowValues>(() => Object.fromEntries(drafts ?? []));
  const [values, setValues] = useState(before);
  const [error, setError] = useState("");
  const [attempt, setAttempt] = useState(0);

  useEffect(() => {
    const controller = new AbortController();
    setError("");
    fetchPostgresRow(db, schema, table, rowRef, { signal: controller.signal }).then(
      (result) => {
        if (controller.signal.aborted) {
          return;
        }
        const { row, column_details: details } = result.body;
        if (result.status !== 200 || !row || !details) {
          setError(loadMessage(result, missing));
          return;
        }
        setStored(Object.fromEntries(details.map((column) => [column.name, cellValue(row[column.name])])));
        setCut(result.body.cut ?? []);
        setColumns(details);
      },
      () => {
        if (!controller.signal.aborted) {
          setError(loadMessage(null, missing));
        }
      },
    );
    return () => controller.abort();
  }, [db, schema, table, rowRef, attempt]);

  // The value the reader came for, once it is there.
  useEffect(() => {
    if (columns && focusColumn) {
      const field = document.querySelector<HTMLElement>(`[data-column="${CSS.escape(focusColumn)}"] :is(input, select, textarea)`);
      field?.focus();
      field?.scrollIntoView?.({ block: "nearest" });
    }
  }, [columns, focusColumn]);

  const changed = Object.entries(values).filter(([name, value]) => value !== stored[name]);
  /** What was entered since this row was opened. */
  const entered = (columns ?? []).filter(
    ({ name }) => (values[name] === undefined ? stored[name] : values[name]) !== (before[name] === undefined ? stored[name] : before[name]),
  ).length;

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
      multiline
      incomplete={changed.length === 0 && !drafts?.size}
      submitting={false}
      loading={columns === null && error === ""}
      unsaved={entered > 0 ? `${countOf(entered, "change")} in this row would be lost.` : ""}
      returnFocusRef={returnFocusRef}
      onCancel={onClose}
      onConfirm={() => onKeep(Object.fromEntries(changed), stored)}
    >
      {error ? <LoadProblem text={error} onRetry={() => setAttempt((count) => count + 1)} /> : null}
      {columns === null && error === "" ? (
        <p className="muted-copy" role="status">
          Loading the row.
        </p>
      ) : null}
      {columns ? (
        <div className="value-fields dialog-scroll">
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
                      ? "This value is longer than 256 KB. Only its start is shown, so it cannot be changed here."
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
  const listRef = useRef<HTMLDivElement | null>(null);

  // To the first value that was refused, which can be out of view.
  useEffect(() => {
    listRef.current?.querySelector<HTMLElement>('[aria-invalid="true"]')?.focus();
  }, [error]);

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
      multiline
      incomplete={missing}
      submitting={submitting}
      error={error}
      unsaved={Object.keys(values).length > 0 ? "The new row would be lost." : ""}
      returnFocusRef={returnFocusRef}
      onCancel={onCancel}
      onConfirm={() => onConfirm(values)}
    >
      <div ref={listRef} className="value-fields dialog-scroll">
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
    </Dialog>
  );
}
