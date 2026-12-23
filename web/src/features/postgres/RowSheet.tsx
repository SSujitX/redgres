import { Fragment, useEffect, useMemo, useRef, useState } from "react";
import {
  deletePostgresRows,
  errorMessage,
  fetchPostgresRows,
  insertPostgresRow,
  truncatePostgresTable,
  updatePostgresRows,
  type RowPage,
  type RowQuery,
} from "../../api/postgres";
import DestructiveDialog, { wrongOwnerPassword } from "../../components/DestructiveDialog";
import Icon from "../../components/icons";
import { displayText } from "../../text/displayText";
import { countOf, formatCount } from "../../text/formatCount";
import ChangeBar from "../data/ChangeBar";
import DataGrid, { type GridColumn, type GridRow } from "../data/DataGrid";
import { editHint } from "../data/editHint";
import ReviewDialog from "../data/ReviewDialog";
import UnsavedQuestion from "../data/UnsavedQuestion";
import type { ChangePermissions } from "../data/useChangeSwitches";
import { AddRowDialog, OpenRowDialog, type RowValues } from "./RowDialog";
import { columnDetails, gridColumns, gridRows, refusalsByField } from "./rows";
import { cannotBeUndone } from "../../text/cannotBeUndone";

const unavailable = "PostgreSQL is unavailable.";
const sessionExpired = "Your session has expired. Sign in again to continue.";
const queryLimit = 128;
const rowsPerSave = 100;
const pageSizes = [25, 50, 100, 200];

export type ChosenTable = { schema: string; name: string };

type RowDraft = {
  label: string;
  stored: ReadonlyMap<string, string | null>;
  values: ReadonlyMap<string, string | null>;
};

type Ask =
  | { kind: "open"; row: GridRow; column: string | null }
  | { kind: "add" }
  | { kind: "review" }
  | { kind: "delete" }
  | { kind: "empty" };

/** The rows of one table: read, search, sort and change them. */
export default function RowSheet({
  csrf,
  db,
  table,
  tables,
  busy,
  expectedRows,
  refreshKey,
  permissions,
  onRowsChanged,
  onSwitch,
}: {
  csrf: string;
  db: string;
  table: ChosenTable;
  /** Every table of the database, to go to the next one without the way back up. */
  tables: ReadonlyArray<ChosenTable>;
  /** Something else on the page is running, or a password is on screen. */
  busy: boolean;
  /** So the sheet has its height before the rows are here. */
  expectedRows: number;
  refreshKey: number;
  permissions: ChangePermissions;
  /** The number of rows is no longer what the index of tables says. */
  onRowsChanged: () => void;
  onSwitch: (table: ChosenTable) => void;
}) {
  const { schema, name } = table;
  const [query, setQuery] = useState<RowQuery>({ offset: 0, limit: 50 });
  const [page, setPage] = useState<RowPage | null>(null);
  /** The search that `page` answers, which is not the new one while that loads. */
  const [searched, setSearched] = useState("");
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState("");
  const [searchText, setSearchText] = useState("");
  const [searchColumn, setSearchColumn] = useState("");
  const [searchError, setSearchError] = useState("");
  const [chosen, setChosen] = useState<ReadonlySet<string>>(new Set());
  const [drafts, setDrafts] = useState<ReadonlyMap<string, RowDraft>>(new Map());
  const [refusals, setRefusals] = useState<ReadonlyMap<string, string>>(new Map());
  const [ask, setAsk] = useState<Ask | null>(null);
  const [confirmation, setConfirmation] = useState("");
  const [password, setPassword] = useState("");
  const [askError, setAskError] = useState("");
  const [submitting, setSubmitting] = useState(false);
  const [note, setNote] = useState("");
  const rowsAbort = useRef<AbortController | null>(null);
  const changeAbort = useRef<AbortController | null>(null);
  const regionRef = useRef<HTMLElement | null>(null);
  const gridRef = useRef<HTMLDivElement | null>(null);
  const reviewRef = useRef<HTMLButtonElement | null>(null);
  const openerRef = useRef<HTMLElement | null>(null);

  const details = useMemo(() => (page ? columnDetails(page) : []), [page]);
  const columns = useMemo(() => gridColumns(details), [details]);
  const rows = useMemo(() => (page ? gridRows(page, details) : []), [page, details]);
  const draftValues = useMemo(() => new Map(Array.from(drafts, ([ref, draft]) => [ref, draft.values])), [drafts]);
  const changeCount = Array.from(drafts.values()).reduce((sum, draft) => sum + draft.values.size, 0);
  const editState = permissions.state("postgres_row_edit");
  const mayEdit = editState === "on" || editState === "unknown";

  async function load(next: RowQuery) {
    rowsAbort.current?.abort();
    const controller = new AbortController();
    rowsAbort.current = controller;
    setQuery(next);
    setChosen(new Set());
    setLoading(true);
    setError("");
    try {
      const result = await fetchPostgresRows(db, schema, name, next, { signal: controller.signal });
      if (controller.signal.aborted) {
        return;
      }
      if (result.status === 200 && Array.isArray(result.body.columns) && Array.isArray(result.body.rows)) {
        setPage(result.body);
        setSearched(next.q ?? "");
        gridRef.current?.scrollTo?.(0, 0);
      } else if (result.status === 400 && result.body.error?.fields?.q) {
        setSearchError(errorMessage(result.body, "This search is too long."));
      } else {
        setPage(null);
        setError(result.status === 401 ? sessionExpired : errorMessage(result.body, unavailable));
      }
    } catch {
      if (controller.signal.aborted) {
        return;
      }
      setPage(null);
      setError(unavailable);
    }
    setLoading(false);
  }

  useEffect(() => {
    void load(query);
    return () => {
      rowsAbort.current?.abort();
      changeAbort.current?.abort();
    };
  }, [refreshKey]);

  useEffect(() => {
    // The reader chose a table, so focus and the page go to its rows.
    const region = regionRef.current;
    region?.focus({ preventScroll: true });
    const still = window.matchMedia?.("(prefers-reduced-motion: reduce)").matches;
    region?.scrollIntoView?.({ block: "nearest", behavior: still ? "auto" : "smooth" });
  }, []);

  function applySearch() {
    if (Array.from(searchText).length > queryLimit) {
      setSearchError(`Use ${queryLimit} characters or fewer.`);
      return;
    }
    setSearchError("");
    setNote("");
    void load({ ...query, q: searchText, column: searchColumn, offset: 0 });
  }

  function sortBy(column: string) {
    const next: Pick<RowQuery, "sort" | "dir"> =
      query.sort !== column
        ? { sort: column, dir: "asc" }
        : query.dir === "asc"
          ? { sort: column, dir: "desc" }
          : { sort: undefined, dir: undefined };
    void load({ ...query, ...next, offset: 0 });
  }

  /** Replaces what was typed for one row. A value that is the stored one again is no change. */
  function draftRow(ref: string, label: string, stored: ReadonlyMap<string, string | null>, values: RowValues) {
    const kept = Object.entries(values).filter(([column, value]) => stored.get(column) !== value);
    setRefusals(new Map());
    if (kept.length > 0 && !drafts.has(ref) && drafts.size >= rowsPerSave) {
      setNote(`One save takes up to ${rowsPerSave} rows. Save or discard these first.`);
      return 0;
    }
    setNote("");
    const next = new Map(drafts);
    if (kept.length === 0) {
      next.delete(ref);
    } else {
      next.set(ref, { label, stored, values: new Map(kept) });
    }
    setDrafts(next);
    return next.size;
  }

  function editCell(row: GridRow, column: GridColumn, value: string | null) {
    const draft = drafts.get(row.id);
    const stored = new Map(draft?.stored);
    if (!stored.has(column.id)) {
      stored.set(column.id, row.cells[columns.findIndex((item) => item.id === column.id)].value);
    }
    draftRow(row.id, row.label, stored, { ...Object.fromEntries(draft?.values ?? []), [column.id]: value });
  }

  function open(next: Ask, opener: HTMLElement | null) {
    openerRef.current = opener;
    setConfirmation("");
    setPassword("");
    setAskError("");
    setRefusals(new Map());
    setAsk(next);
  }

  function close() {
    setAsk(null);
    setConfirmation("");
    setPassword("");
    setAskError("");
    setSubmitting(false);
  }

  /** What was opened is done, and what opened it can be gone with the old rows. */
  function done(message: string) {
    openerRef.current = regionRef.current;
    close();
    setNote(message);
    void load(query);
    onRowsChanged();
  }

  /** Sends one change. The answer is either done, or a reason that stays in the dialog. */
  async function send(
    request: (signal: AbortSignal) => Promise<{
      status: number;
      body: { error?: { code?: string; message?: string; fields?: Record<string, string> } };
    }>,
    onDone: () => void,
    fallback: string,
    /** What to say when nobody knows whether it was saved. */
    unsure = "",
  ) {
    changeAbort.current?.abort();
    const controller = new AbortController();
    changeAbort.current = controller;
    setSubmitting(true);
    setAskError("");
    setRefusals(new Map());
    try {
      const result = await request(controller.signal);
      if (controller.signal.aborted) {
        return;
      }
      if (result.status === 200 || result.status === 201) {
        onDone();
        return;
      }
      if (result.body.error?.code === "reauth_required") {
        setPassword("");
        setAskError(wrongOwnerPassword);
      } else {
        setRefusals(refusalsByField(result.body.error?.fields));
        const reason = result.status === 401 ? sessionExpired : errorMessage(result.body, fallback);
        const lost = unsure !== "" && result.status === 503;
        setAskError(lost ? `${reason} ${unsure}` : reason);
        if (lost) {
          void load(query);
        }
      }
    } catch {
      if (controller.signal.aborted) {
        return;
      }
      setAskError(unsure ? `${unavailable} ${unsure}` : unavailable);
      if (unsure) {
        void load(query);
      }
    }
    setSubmitting(false);
  }

  function saveDrafts() {
    const changes = Array.from(drafts, ([ref, draft]) => ({ ref, set: Object.fromEntries(draft.values) }));
    void send(
      (signal) => updatePostgresRows(db, schema, name, changes, password, csrf, { signal }),
      () => {
        setDrafts(new Map());
        done(`${countOf(changes.length, "row")} saved.`);
      },
      "The changes could not be saved. Nothing was changed.",
    );
  }

  function discard() {
    setDrafts(new Map());
    setRefusals(new Map());
    regionRef.current?.focus({ preventScroll: true });
    // Rows that changed elsewhere are the usual reason, so show what is stored now.
    void load(query);
  }

  const offset = page?.offset ?? 0;
  const limit = page?.limit ?? query.limit ?? 50;
  const total = page?.total ?? 0;
  const exact = page?.total_exact !== false;
  const searching = searched !== "";
  const tableLabel = `${displayText(schema)}.${displayText(name)}`;
  const chosenRows = rows.filter((row) => chosen.has(row.id));
  const last = offset + rows.length;
  const oneSchema = tables.every((item) => item.schema === "public");

  return (
    <section
      ref={regionRef}
      className="sheet"
      tabIndex={-1}
      aria-label={`Rows for ${schema}.${name}`}
      aria-busy={loading}
    >
      <UnsavedQuestion count={changeCount} onDiscard={() => setDrafts(new Map())} />
      <header className="sheet-head">
        <div className="sheet-title">
          <div className={tables.length > 1 ? "sheet-switch" : undefined}>
            <h3 className="identifier">{displayText(name)}</h3>
            {tables.length > 1 ? (
              <>
                <Icon name="chevron-down" size={16} />
                <select
                  aria-label="Table"
                  title="Choose another table"
                  value={tables.findIndex((item) => item.schema === schema && item.name === name)}
                  onChange={(event) => onSwitch(tables[Number(event.target.value)])}
                >
                  {tables.map((item, index) => (
                    <option key={`${item.schema}.${item.name}`} value={index}>
                      {oneSchema ? "" : `${displayText(item.schema)}.`}
                      {displayText(item.name)}
                    </option>
                  ))}
                </select>
              </>
            ) : null}
          </div>
          {page ? (
            <p className="muted-copy metric">
              {exact ? "" : "about "}
              {searching ? `${formatCount(total)} found` : countOf(total, "row")}
            </p>
          ) : null}
        </div>
        <div className="form-actions">
          {chosen.size > 0 ? (
            <button
              type="button"
              className="danger-button danger-button-quiet"
              disabled={busy || permissions.state("postgres_row_delete") === "server-off"}
              onClick={(event) => {
                const opener = event.currentTarget;
                permissions.withPermission("postgres_row_delete", opener, () => open({ kind: "delete" }, opener));
              }}
            >
              <Icon name="trash" size={16} />
              Delete {countOf(chosen.size, "row")}
            </button>
          ) : (
            <button
              type="button"
              className="danger-button danger-button-quiet"
              disabled={busy || page === null || (total === 0 && !searching) || permissions.state("postgres_truncate") === "server-off"}
              onClick={(event) => {
                const opener = event.currentTarget;
                permissions.withPermission("postgres_truncate", opener, () => open({ kind: "empty" }, opener));
              }}
            >
              <Icon name="trash" size={16} />
              Empty table
            </button>
          )}
          <button
            type="button"
            className="text-button"
            disabled={busy || page === null || editState === "server-off"}
            onClick={(event) => {
              const opener = event.currentTarget;
              permissions.withPermission("postgres_row_edit", opener, () => open({ kind: "add" }, opener));
            }}
          >
            <Icon name="add" size={16} />
            Add row
          </button>
        </div>
      </header>
      <div className="sheet-tools">
        <form
          className="sheet-search"
          role="search"
          onSubmit={(event) => {
            event.preventDefault();
            applySearch();
          }}
        >
          <Icon name="search" size={16} />
          <input
            type="search"
            aria-label="Search rows"
            placeholder="Search rows"
            autoComplete="off"
            spellCheck={false}
            value={searchText}
            onChange={(event) => {
              setSearchText(event.target.value);
              if (event.target.value === "" && query.q) {
                setSearchError("");
                void load({ ...query, q: "", column: "", offset: 0 });
              }
            }}
            aria-invalid={searchError ? true : undefined}
            aria-describedby={searchError ? "row-search-error" : undefined}
          />
          <select aria-label="Search in" value={searchColumn} onChange={(event) => setSearchColumn(event.target.value)}>
            <option value="">in any column</option>
            {details.map((column) => (
              <option key={column.name} value={column.name}>
                in {displayText(column.name)}
              </option>
            ))}
          </select>
          <button type="submit" className="text-button">
            Search
          </button>
        </form>
        <div className="sheet-pager">
          <label>
            <span>Rows</span>
            <select
              aria-label="Rows per page"
              value={query.limit}
              onChange={(event) => void load({ ...query, limit: Number(event.target.value), offset: 0 })}
            >
              {pageSizes.map((size) => (
                <option key={size} value={size}>
                  {size}
                </option>
              ))}
            </select>
          </label>
          <p className="metric" role="status">
            {rows.length > 0
              ? `${formatCount(offset + 1)}–${formatCount(last)} of ${exact ? "" : "about "}${formatCount(total)}`
              : ""}
          </p>
          <button
            type="button"
            className="icon-button"
            aria-label="Refresh rows"
            title="Refresh rows"
            onClick={() => {
              setNote("");
              void load(query);
            }}
          >
            <Icon name="refresh" size={16} />
          </button>
          <button
            type="button"
            className="icon-button"
            aria-label="Previous rows"
            title="Previous rows"
            disabled={loading || offset === 0}
            onClick={() => void load({ ...query, offset: Math.max(0, offset - limit) })}
          >
            <Icon name="chevron-left" size={16} />
          </button>
          <button
            type="button"
            className="icon-button"
            aria-label="Next rows"
            title="Next rows"
            disabled={loading || page === null || (exact ? last >= total : rows.length < limit)}
            onClick={() => void load({ ...query, offset: offset + limit })}
          >
            <Icon name="chevron-right" size={16} />
          </button>
        </div>
      </div>
      {searchError ? (
        <p id="row-search-error" className="form-error sheet-message" role="alert">
          {searchError}
        </p>
      ) : null}
      {loading ? (
        <p className="visually-hidden" role="status">
          Loading rows.
        </p>
      ) : null}
      {error ? (
        <p className="form-warning sheet-message" role="alert">
          {error}{" "}
          <button
            type="button"
            className="link-button"
            onClick={() => {
              // The button goes away, so focus goes to where the rows will be.
              regionRef.current?.focus({ preventScroll: true });
              void load(query);
            }}
          >
            Try again
          </button>
        </p>
      ) : page === null ? (
        <SheetPlaceholder rows={Math.min(expectedRows, query.limit ?? 50)} />
      ) : (
        <DataGrid
          caption={`Rows for ${schema}.${name}`}
          columns={columns}
          rows={rows}
          busy={loading}
          drafts={draftValues}
          onEdit={mayEdit && !busy ? editCell : undefined}
          onOpen={(row, column, opener) => open({ kind: "open", row, column }, opener)}
          chosen={chosen}
          onChoose={setChosen}
          sort={query.sort ? { column: query.sort, dir: query.dir ?? "asc" } : null}
          onSort={sortBy}
          scrollRef={gridRef}
          rowCount={exact ? total : undefined}
        />
      )}
      {page && rows.length === 0 && !error ? (
        <p className="sheet-none muted-copy" role="status">
          {searching ? `No row contains “${displayText(searched)}”.` : "This table has no rows."}
        </p>
      ) : null}
      {page && !error ? (
        <ChangeBar
          changes={changeCount}
          about={`in ${countOf(drafts.size, "row")}`}
          permission={editState}
          hint={rows.length > 0 ? editHint("cell") : ""}
          note={note}
          reviewRef={reviewRef}
          onAllow={(opener) => permissions.withPermission("postgres_row_edit", opener, () => {})}
          onDiscard={discard}
          onReview={() => open({ kind: "review" }, reviewRef.current)}
        />
      ) : null}

      {ask?.kind === "open" ? (
        <OpenRowDialog
          db={db}
          schema={schema}
          table={name}
          label={ask.row.label}
          rowRef={ask.row.id}
          focusColumn={ask.column}
          editable={mayEdit && !busy}
          drafts={drafts.get(ask.row.id)?.values}
          returnFocusRef={openerRef}
          onClose={close}
          onKeep={(values, stored) => {
            const waiting = draftRow(ask.row.id, ask.row.label, new Map(Object.entries(stored)), values);
            if (waiting > 0) {
              open({ kind: "review" }, openerRef.current);
            } else {
              close();
            }
          }}
        />
      ) : null}
      {ask?.kind === "add" ? (
        <AddRowDialog
          schema={schema}
          table={name}
          columns={details}
          error={askError}
          problems={Object.fromEntries(Array.from(refusals, ([field, reason]) => [field.replace(/^0\./, ""), reason]))}
          submitting={submitting}
          returnFocusRef={openerRef}
          onCancel={close}
          onConfirm={(values) =>
            void send(
              (signal) => insertPostgresRow(db, schema, name, values, csrf, { signal }),
              () => done("Row added."),
              "The row could not be added.",
              "It may have been saved. Look at the rows before you add it again.",
            )
          }
        />
      ) : null}
      {ask?.kind === "review" ? (
        <ReviewDialog
          target={`${schema}.${name}`}
          groups={Array.from(drafts, ([ref, draft], index) => ({
            key: ref,
            label: draft.label,
            items: Array.from(draft.values, ([column, value]) => ({
              key: column,
              name: column,
              kind: "change" as const,
              from: draft.stored.get(column) ?? null,
              to: value,
              problem: refusals.get(`${index}.${column}`),
            })),
          }))}
          password={password}
          error={askError}
          submitting={submitting}
          returnFocusRef={openerRef}
          onPasswordChange={setPassword}
          onCancel={close}
          onConfirm={saveDrafts}
        />
      ) : null}
      {ask?.kind === "delete" ? (
        <DestructiveDialog
          title={`Delete ${countOf(chosenRows.length, "row")}?`}
          intro={
            <>
              From <span className="identifier">{tableLabel}</span>:{" "}
              {chosenRows.slice(0, 5).map((row, index, named) => (
                <Fragment key={row.id}>
                  <span className="whole-name">
                    <span className="identifier">{displayText(row.label)}</span>
                    {index < named.length - 1 ? ";" : ""}
                  </span>
                  {index < named.length - 1 ? " " : ""}
                </Fragment>
              ))}
              {chosenRows.length > 5 ? ` and ${countOf(chosenRows.length - 5, "more", "more")}` : ""}. {cannotBeUndone}
            </>
          }
          nameLabel="Confirm table name"
          name={name}
          confirmLabel={`Delete ${countOf(chosenRows.length, "row")}`}
          confirmation={confirmation}
          password={password}
          error={askError}
          submitting={submitting}
          returnFocusRef={openerRef}
          onConfirmationChange={setConfirmation}
          onPasswordChange={setPassword}
          onCancel={close}
          onConfirm={() =>
            void send(
              (signal) =>
                deletePostgresRows(db, schema, name, chosenRows.map((row) => row.id), confirmation, password, csrf, { signal }),
              () => {
                const gone = new Set(chosenRows.map((row) => row.id));
                setDrafts((current) => new Map(Array.from(current).filter(([ref]) => !gone.has(ref))));
                done(`${countOf(gone.size, "row")} deleted.`);
              },
              "The rows could not be deleted.",
            )
          }
        />
      ) : null}
      {ask?.kind === "empty" ? (
        <DestructiveDialog
          title={`Empty ${displayText(name)}?`}
          intro={
            <>
              {searching ? "All rows" : `${exact ? "All" : "About"} ${countOf(total, "row")}`} of{" "}
              <span className="identifier">{tableLabel}</span> are deleted, not only the ones you see. The table itself
              stays. {cannotBeUndone}
            </>
          }
          nameLabel="Confirm table name"
          name={name}
          confirmLabel="Empty table"
          confirmation={confirmation}
          password={password}
          error={askError}
          submitting={submitting}
          returnFocusRef={openerRef}
          onConfirmationChange={setConfirmation}
          onPasswordChange={setPassword}
          onCancel={close}
          onConfirm={() =>
            void send(
              (signal) => truncatePostgresTable(db, schema, name, confirmation, password, csrf, { signal }),
              () => {
                setDrafts(new Map());
                done("The table is empty.");
              },
              "The table could not be emptied.",
            )
          }
        />
      ) : null}
    </section>
  );
}

function SheetPlaceholder({ rows }: { rows: number }) {
  return (
    <div className="sheet-loading" aria-hidden="true">
      {Array.from({ length: Math.max(1, rows) }, (_, index) => (
        <span key={index} className="loading-line" />
      ))}
    </div>
  );
}
