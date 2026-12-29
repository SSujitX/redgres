import {
  memo,
  useEffect,
  useLayoutEffect,
  useRef,
  useState,
  type FocusEvent,
  type KeyboardEvent,
  type MouseEvent,
  type RefObject,
} from "react";
import Icon from "../../components/icons";
import { copyText } from "../../text/copyText";
import { displayText } from "../../text/displayText";

export type GridColumn = {
  id: string;
  label: string;
  /** Shown under the name; `typeTitle` is the full form of it. */
  type?: string;
  typeTitle?: string;
  primaryKey?: boolean;
  numeric?: boolean;
  boolean?: boolean;
  nullable?: boolean;
  /** An emptied cell is empty text here, and NULL in every other column. */
  emptyText?: boolean;
  editable?: boolean;
  /** Changed where there is room for it, not in the cell. */
  long?: boolean;
  sortable?: boolean;
  /** One click on the cell opens the row. */
  opens?: boolean;
  /** Holds names that are only told apart at their end. */
  wide?: boolean;
  /** Its part, in percent, of the room the other columns leave, however long its values are. */
  fill?: number;
  /** Its values are words of the console and not stored data. */
  words?: boolean;
};

export type GridCell = {
  value: string | null;
  /** Repeats in every row, so it stands back: the start of a key name. */
  lead?: string;
  /** Only the start of the value was loaded. */
  cut?: boolean;
  /** Says that there is nothing to say. */
  quiet?: boolean;
};

export type GridRow = {
  id: string;
  /** What the row is called, such as `id 48210`. */
  label: string;
  /** Its place in the result. */
  number?: number;
  cells: GridCell[];
  /** Not stored yet. */
  added?: boolean;
  /** Goes away with the next save. */
  removed?: boolean;
  /** Cannot be selected. */
  fixed?: boolean;
};

/** Values that were typed and not saved: row, then column. */
export type Drafts = ReadonlyMap<string, ReadonlyMap<string, string | null>>;

export type GridSort = { column: string; dir: "asc" | "desc" } | null;

type DataGridProps = {
  caption: string;
  columns: GridColumn[];
  rows: GridRow[];
  busy?: boolean;
  drafts: Drafts;
  /** Without it the cells cannot be changed. */
  onEdit?: (row: GridRow, column: GridColumn, value: string | null) => void;
  /** Opens the row where its values are shown whole. */
  onOpen?: (row: GridRow, column: string | null, opener: HTMLElement) => void;
  chosen?: ReadonlySet<string>;
  onChoose?: (ids: ReadonlySet<string>) => void;
  sort?: GridSort;
  onSort?: (column: string) => void;
  scrollRef?: RefObject<HTMLDivElement | null>;
  /** How many rows there are in all, when that is known and the rows are numbered. */
  rowCount?: number;
  /** The columns are named by the console and not by the data. */
  ownLabels?: boolean;
};

type RowHandlers = { open: (row: GridRow, node: HTMLElement) => void; toggle: (id: string) => void };

/** `typed` is what started the edit, and replaces the old value. */
type Editing = { row: string; column: string; typed?: string };

const shownLength = 240;
/** The longest key name that Redgres shows whole on hover. */
const titleLength = 1024;

function cellSelector(row: number, column: number): string {
  return `[data-cell="${row}:${column}"]`;
}

function position(target: EventTarget | null): { node: HTMLElement; row: number; column: number } | null {
  const node = target instanceof Element ? target.closest<HTMLElement>("[data-cell]") : null;
  const [row, column] = (node?.dataset.cell ?? "").split(":").map(Number);
  return node && Number.isInteger(row) && Number.isInteger(column) ? { node, row, column } : null;
}

/** Where the columns that stay in view end, on the screen. */
function leadEdge(wrap: HTMLElement): number {
  const leads = wrap.querySelectorAll<HTMLElement>("thead .grid-lead");
  return leads.length > 0 ? leads[leads.length - 1].getBoundingClientRect().right : wrap.getBoundingClientRect().left;
}

/** Scrolls sideways until a cell is not behind the columns that stay in view, nor cut off at the end. */
function showBeside(wrap: HTMLElement, cell: HTMLElement) {
  const at = cell.getBoundingClientRect();
  const start = leadEdge(wrap);
  const end = wrap.getBoundingClientRect().left + wrap.clientWidth;
  if (at.left < start) {
    wrap.scrollLeft -= start - at.left;
  } else if (at.right > end) {
    wrap.scrollLeft += Math.min(at.right - end, at.left - start);
  }
}

/**
 * Rows to read and change. One Tab stop: the arrow keys move between cells. Enter,
 * a second click or typing changes the chosen one, Escape leaves it as it was.
 */
export default function DataGrid({
  caption,
  columns,
  rows,
  busy = false,
  drafts,
  onEdit,
  onOpen,
  chosen,
  onChoose,
  sort = null,
  onSort,
  scrollRef,
  rowCount,
  ownLabels = false,
}: DataGridProps) {
  const ownScrollRef = useRef<HTMLDivElement | null>(null);
  const wrapRef = scrollRef ?? ownScrollRef;
  const current = useRef<HTMLElement | null>(null);
  const [editing, setEditing] = useState<Editing | null>(null);

  const chooses = chosen !== undefined && onChoose !== undefined;
  const opens = onOpen !== undefined && !columns.some((column) => column.opens);
  // Columns before the data: the checkbox and the button that opens the row.
  const lead = (chooses ? 1 : 0) + (opens ? 1 : 0);

  const editRow = editing ? rows.findIndex((row) => row.id === editing.row) : -1;
  const editColumn = editing ? columns.findIndex((column) => column.id === editing.column) : -1;

  // Rows compare their props, so what they call stays the same object.
  const handlers = useRef<RowHandlers>({ open: () => {}, toggle: () => {} });
  handlers.current = {
    open: (row, node) => onOpen?.(row, null, node),
    toggle: (id) => {
      const next = new Set(chosen);
      if (!next.delete(id)) {
        next.add(id);
      }
      onChoose?.(next);
    },
  };

  // Exactly one cell can be reached with Tab, whatever was loaded or removed.
  useEffect(() => {
    if (current.current?.isConnected) {
      return;
    }
    const first = wrapRef.current?.querySelector<HTMLElement>("tbody [data-cell]") ?? null;
    if (first) {
      first.tabIndex = 0;
    }
    current.current = first;
  });

  function onFocus(event: FocusEvent) {
    const at = position(event.target);
    if (!at || at.node === current.current) {
      return;
    }
    if (current.current) {
      current.current.tabIndex = -1;
    }
    at.node.tabIndex = 0;
    current.current = at.node;
  }

  /** `step` is the way to go on where a cell holds nothing to focus, as in the head of the open buttons. */
  function focusCell(row: number, column: number, step = 0) {
    const wrap = wrapRef.current;
    const cell = wrap?.querySelector<HTMLElement>(cellSelector(row, column));
    if (wrap && cell) {
      cell.focus();
      if (column >= lead) {
        showBeside(wrap, cell);
      }
    } else if (step !== 0 && column + step >= 0 && column + step < lead + columns.length) {
      focusCell(row, column + step, step);
    }
  }

  function activate(row: number, column: number, node: HTMLElement, typed?: string) {
    const item = rows[row - 1];
    const field = columns[column - lead];
    if (!item || !field) {
      return;
    }
    const cell = item.cells[column - lead];
    const draft = drafts.get(item.id);
    const value = draft?.has(field.id) ? (draft.get(field.id) ?? null) : cell.value;
    const inPlace =
      onEdit && !item.removed && field.editable && !field.long && !cell.cut && !/[\r\n]/.test(value ?? "") && (value ?? "").length <= 200;
    if (inPlace) {
      window.getSelection()?.removeAllRanges();
      if (wrapRef.current) {
        showBeside(wrapRef.current, node);
      }
      setEditing({ row: item.id, column: field.id, typed: field.boolean ? undefined : typed });
      return;
    }
    if (typed === undefined) {
      onOpen?.(item, field.id, node);
    }
  }

  function onKeyDown(event: KeyboardEvent) {
    const at = position(event.target);
    if (!at || event.nativeEvent.isComposing) {
      return;
    }
    const { node, row, column } = at;
    const lastRow = rows.length;
    const lastColumn = lead + columns.length - 1;
    const jump = event.ctrlKey || event.metaKey;
    if (jump && event.key.toLowerCase() === "c") {
      const item = rows[row - 1];
      const cell = item?.cells[column - lead];
      if (cell && !cell.cut && String(window.getSelection() ?? "") === "") {
        event.preventDefault();
        void copyText(cell.value ?? "");
      }
      return;
    }
    const page = 10;
    const target: Record<string, [number, number]> = {
      ArrowUp: [Math.max(0, row - 1), column],
      ArrowDown: [Math.min(lastRow, row + 1), column],
      ArrowLeft: [row, Math.max(0, column - 1)],
      ArrowRight: [row, Math.min(lastColumn, column + 1)],
      Home: jump ? [1, 0] : [row, 0],
      End: jump ? [lastRow, lastColumn] : [row, lastColumn],
      PageUp: [Math.max(1, row - page), column],
      PageDown: [Math.min(lastRow, row + page), column],
    };
    const next = target[event.key];
    if (next) {
      event.preventDefault();
      focusCell(...next, event.key === "ArrowLeft" || event.key === "End" ? -1 : 1);
      return;
    }
    if (row > 0 && column >= lead && (event.key === "Enter" || event.key === "F2")) {
      event.preventDefault();
      activate(row, column, node);
      return;
    }
    // Space would scroll the page away from the cell.
    if (event.key === " " && !(node instanceof HTMLButtonElement || node instanceof HTMLInputElement)) {
      event.preventDefault();
      return;
    }
    // The other keys that write one character start an edit with it.
    if (row > 0 && column >= lead && onEdit && event.key.length === 1 && !jump && !event.altKey) {
      event.preventDefault();
      activate(row, column, node, event.key);
    }
  }

  // The first click chooses a cell and the second one opens it, so a double click works too.
  const wasCurrent = useRef(false);

  function onMouseDown(event: MouseEvent) {
    const at = position(event.target);
    wasCurrent.current = at !== null && at.node === document.activeElement;
  }

  function onClick(event: MouseEvent) {
    const at = position(event.target);
    if (at?.node instanceof HTMLButtonElement) {
      // Safari does not focus a button that is clicked, and the way back leads to it.
      at.node.focus({ preventScroll: true });
    }
    if (!at || at.row === 0 || at.column < lead) {
      return;
    }
    // Text that was selected by dragging is there to copy. A double click selects a word on its own.
    if (event.detail < 2 && String(window.getSelection() ?? "") !== "") {
      return;
    }
    if (!wasCurrent.current && !columns[at.column - lead]?.opens) {
      return;
    }
    activate(at.row, at.column, at.node);
  }

  function finish(value: string | null | undefined) {
    const item = rows[editRow];
    const field = columns[editColumn];
    setEditing(null);
    if (item && field && value !== undefined) {
      onEdit?.(item, field, value);
    }
  }

  const choosable = chooses ? rows.filter((row) => !row.fixed) : [];
  const chosenHere = choosable.filter((row) => chosen?.has(row.id)).length;

  return (
    <div className="grid-frame">
      <div ref={wrapRef} className={busy ? "row-grid-wrap grid-busy" : "row-grid-wrap"}>
        <table
          className="row-grid"
          role="grid"
          aria-readonly={onEdit ? undefined : true}
          aria-multiselectable={chooses || undefined}
          aria-rowcount={rowCount === undefined ? undefined : rowCount + 1}
          onFocus={onFocus}
          onKeyDown={onKeyDown}
          onMouseDown={onMouseDown}
          onClick={onClick}
        >
          <caption className="visually-hidden">{caption}</caption>
          <thead>
            <tr aria-rowindex={rowCount === undefined ? undefined : 1}>
              {chooses ? (
                <th className="grid-lead" scope="col">
                  <label className="grid-check">
                    <input
                      type="checkbox"
                      data-cell="0:0"
                      tabIndex={-1}
                      aria-label="Select all rows on this page"
                      checked={choosable.length > 0 && chosenHere === choosable.length}
                      disabled={choosable.length === 0}
                      ref={(node) => {
                        if (node) {
                          node.indeterminate = chosenHere > 0 && chosenHere < choosable.length;
                        }
                      }}
                      onChange={() =>
                        onChoose(chosenHere === choosable.length ? new Set() : new Set(choosable.map((row) => row.id)))
                      }
                    />
                  </label>
                </th>
              ) : null}
              {opens ? (
                <th className="grid-lead grid-lead-open" scope="col">
                  <span className="visually-hidden">Open</span>
                </th>
              ) : null}
              {columns.map((column, index) => (
                <HeadCell
                  key={column.id}
                  column={column}
                  cell={`0:${lead + index}`}
                  dir={sort?.column === column.id ? sort.dir : null}
                  onSort={onSort}
                  own={ownLabels}
                />
              ))}
            </tr>
          </thead>
          <tbody>
            {rows.map((row, index) => (
              <Row
                key={row.id}
                row={row}
                at={index + 1}
                columns={columns}
                draft={drafts.get(row.id)}
                chooses={chooses}
                chosen={chooses && chosen.has(row.id)}
                opens={opens}
                handlers={handlers}
              />
            ))}
          </tbody>
        </table>
      </div>
      {editing && editRow >= 0 && editColumn >= 0 ? (
        <CellEditor
          key={`${editing.row} ${editing.column}`}
          wrapRef={wrapRef}
          selector={cellSelector(editRow + 1, lead + editColumn)}
          row={rows[editRow]}
          column={columns[editColumn]}
          value={
            drafts.get(editing.row)?.has(editing.column)
              ? (drafts.get(editing.row)?.get(editing.column) ?? null)
              : rows[editRow].cells[editColumn].value
          }
          typed={editing.typed}
          onDone={(value, move) => {
            finish(value);
            focusCell(editRow + 1, lead + Math.min(columns.length - 1, Math.max(0, editColumn + move)));
          }}
          onLeave={finish}
        />
      ) : null}
    </div>
  );
}

function HeadCell({
  column,
  cell,
  dir,
  onSort,
  own,
}: {
  column: GridColumn;
  cell: string;
  dir: "asc" | "desc" | null;
  onSort?: (column: string) => void;
  own: boolean;
}) {
  const content = (
    <>
      <span className="grid-head-name">
        {column.primaryKey ? <Icon name="key" size={13} className="grid-key" /> : null}
        <span className={own ? undefined : "identifier"}>{displayText(column.label)}</span>
        {column.primaryKey ? (
          <>
            {" "}
            <span className="visually-hidden">primary key</span>
          </>
        ) : null}
        {dir ? <Icon name={dir === "asc" ? "arrow-up" : "arrow-down"} size={13} className="grid-sort" /> : null}
      </span>{" "}
      {column.type ? (
        <span className="grid-head-type" title={column.typeTitle}>
          {column.type}
        </span>
      ) : null}
    </>
  );
  const sorts = column.sortable && onSort !== undefined;
  return (
    <th
      scope="col"
      className={column.numeric ? "grid-number" : undefined}
      style={column.fill === undefined ? undefined : { width: `${column.fill}%` }}
      aria-sort={dir === "asc" ? "ascending" : dir === "desc" ? "descending" : undefined}
    >
      {sorts ? (
        <button
          type="button"
          className="grid-head"
          data-cell={cell}
          tabIndex={-1}
          title={`Sort by ${displayText(column.label)}`}
          onClick={() => onSort(column.id)}
        >
          {content}
        </button>
      ) : (
        <span className="grid-head" data-cell={cell} tabIndex={-1}>
          {content}
        </span>
      )}
    </th>
  );
}

const Row = memo(function Row({
  row,
  at,
  columns,
  draft,
  chooses,
  chosen,
  opens,
  handlers,
}: {
  row: GridRow;
  at: number;
  columns: GridColumn[];
  draft: ReadonlyMap<string, string | null> | undefined;
  chooses: boolean;
  chosen: boolean;
  opens: boolean;
  handlers: RefObject<RowHandlers>;
}) {
  const lead = (chooses ? 1 : 0) + (opens ? 1 : 0);
  return (
    <tr
      aria-rowindex={row.number === undefined ? undefined : row.number + 1}
      className={
        [chosen ? "is-chosen" : "", row.removed ? "is-removed" : "", row.added ? "is-added" : ""]
          .filter(Boolean)
          .join(" ") || undefined
      }
      aria-selected={chooses ? chosen : undefined}
    >
      {chooses ? (
        <td className="grid-lead">
          <label className="grid-check">
            <input
              type="checkbox"
              data-cell={`${at}:0`}
              tabIndex={-1}
              checked={chosen}
              disabled={row.fixed}
              onChange={() => handlers.current.toggle(row.id)}
              aria-label={`Select ${displayText(row.label)}`}
            />
          </label>
        </td>
      ) : null}
      {opens ? (
        <td className="grid-lead grid-lead-open">
          <button
            type="button"
            className="grid-open"
            data-cell={`${at}:${lead - 1}`}
            tabIndex={-1}
            aria-label={`Open ${displayText(row.label)}`}
            title="Open row"
            onClick={(event) => handlers.current.open(row, event.currentTarget)}
          >
            {row.number === undefined ? null : <span className="metric">{row.number.toLocaleString("en-US")}</span>}
            <Icon name="open" size={14} />
          </button>
        </td>
      ) : null}
      {columns.map((column, index) => {
        const cell = row.cells[index];
        const drafted = draft?.has(column.id) === true;
        const value = drafted ? (draft?.get(column.id) ?? null) : cell.value;
        const place = { "data-cell": `${at}:${lead + index}`, tabIndex: -1 };
        const content =
          value === null ? (
            <span className="value-none">NULL</span>
          ) : (
            <span className={column.words ? "metric" : "identifier"}>
              {cell.lead ? <span className="cell-lead">{displayText(cell.lead)}</span> : null}
              {displayText(value.slice(0, shownLength).replace(/\s+/g, " "))}
              {cell.cut && !drafted ? "…" : ""}
            </span>
          );
        return (
          <td
            key={column.id}
            {...(column.opens ? {} : place)}
            className={
              [
                column.numeric ? "grid-number" : "",
                column.opens ? "grid-link" : "",
                cell.quiet ? "grid-quiet" : "",
                column.wide ? "grid-wide" : "",
                column.fill === undefined ? "" : "grid-fill",
                drafted ? "is-changed" : "",
              ]
                .filter(Boolean)
                .join(" ") || undefined
            }
            title={
              drafted
                ? `Was: ${cell.value === null ? "NULL" : displayText(cell.value.slice(0, shownLength))}`
                : column.fill !== undefined && value !== null
                  ? displayText(`${cell.lead ?? ""}${value}`.slice(0, titleLength))
                  : undefined
            }
          >
            {column.opens ? (
              <button type="button" {...place}>
                {content}
              </button>
            ) : (
              content
            )}
            {drafted ? <span className="visually-hidden"> not saved</span> : null}
          </td>
        );
      })}
    </tr>
  );
});

/** Lies over the cell, so neither the column nor the row changes its size. */
function CellEditor({
  wrapRef,
  selector,
  row,
  column,
  value,
  typed,
  onDone,
  onLeave,
}: {
  wrapRef: RefObject<HTMLDivElement | null>;
  selector: string;
  row: GridRow;
  column: GridColumn;
  value: string | null;
  typed: string | undefined;
  /** `undefined` keeps the cell as it was; `move` is where Tab goes. */
  onDone: (value: string | null | undefined, move: number) => void;
  onLeave: (value: string | null | undefined) => void;
}) {
  const [text, setText] = useState(typed ?? value ?? "");
  const [touched, setTouched] = useState(typed !== undefined);
  const [box, setBox] = useState<{ left: number; top: number; width: number; height: number; hidden: boolean } | null>(null);
  const fieldRef = useRef<HTMLInputElement & HTMLSelectElement>(null);
  const done = useRef(false);
  const label = `${displayText(column.label)} of ${displayText(row.label)}`;

  useLayoutEffect(() => {
    const wrap = wrapRef.current;
    const frame = wrap?.parentElement;
    function place() {
      const cell = wrap?.querySelector<HTMLElement>(selector);
      if (!wrap || !frame || !cell) {
        return;
      }
      const at = cell.getBoundingClientRect();
      const around = frame.getBoundingClientRect();
      const start = leadEdge(wrap) - around.left;
      const width = Math.min(Math.max(at.width, 260), around.width - start);
      const left = at.left - around.left;
      setBox({
        left: Math.max(start, Math.min(left, around.width - width)),
        top: at.top - around.top,
        width,
        height: at.height,
        hidden:
          at.top < around.top || at.bottom > around.bottom + 1 || left + at.width < start || left > around.width,
      });
    }
    place();
    wrap?.addEventListener("scroll", place, { passive: true });
    window.addEventListener("resize", place);
    return () => {
      wrap?.removeEventListener("scroll", place);
      window.removeEventListener("resize", place);
    };
  }, [wrapRef, selector]);

  useEffect(() => {
    fieldRef.current?.focus({ preventScroll: true });
    if (!column.boolean && typed === undefined) {
      fieldRef.current?.select();
    }
  // eslint-disable-next-line react-hooks/exhaustive-deps -- once, when the field opens
  }, []);

  function result(): string | null | undefined {
    if (!touched) {
      return undefined;
    }
    return text === "" && !column.emptyText && column.nullable ? null : text;
  }

  function end(next: string | null | undefined, move: number) {
    done.current = true;
    onDone(next, move);
  }

  function onKeyDown(event: KeyboardEvent) {
    if (event.nativeEvent.isComposing) {
      return;
    }
    if (event.key === "Enter" || event.key === "Tab") {
      event.preventDefault();
      end(result(), event.key === "Enter" ? 0 : event.shiftKey ? -1 : 1);
    } else if (event.key === "Escape") {
      event.preventDefault();
      event.stopPropagation();
      end(undefined, 0);
    }
  }

  const shared = {
    ref: fieldRef,
    "aria-label": label,
    className: "identifier-input",
    value: text,
    onKeyDown,
    onBlur: () => {
      if (!done.current) {
        done.current = true;
        onLeave(result());
      }
    },
  };

  return (
    <div
      className="cell-editor"
      style={box ? { left: box.left, top: box.top, width: box.width, height: box.height } : undefined}
      data-hidden={box?.hidden || undefined}
    >
      {column.boolean ? (
        <select
          {...shared}
          onChange={(event) => {
            setText(event.target.value);
            setTouched(true);
          }}
        >
          {column.nullable ? <option value="">NULL</option> : null}
          <option value="true">true</option>
          <option value="false">false</option>
        </select>
      ) : (
        <input
          {...shared}
          autoComplete="off"
          autoCapitalize="none"
          spellCheck={false}
          autoCorrect="off"
          placeholder={value === null ? "NULL" : undefined}
          onChange={(event) => {
            setText(event.target.value);
            setTouched(true);
          }}
        />
      )}
      {column.nullable && !column.boolean ? (
        <button
          type="button"
          tabIndex={-1}
          title="No value"
          // Keeps focus in the field, so the click arrives before the editor closes.
          onMouseDown={(event) => event.preventDefault()}
          onClick={() => end(null, 0)}
        >
          NULL
        </button>
      ) : null}
    </div>
  );
}
