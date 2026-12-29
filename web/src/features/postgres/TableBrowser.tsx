import { useEffect, useRef, useState } from "react";
import { loadMessage } from "../../api/client";
import { fetchPostgresTables, type TableItem } from "../../api/postgres";
import LoadProblem from "../../components/LoadProblem";
import { confirmLeave } from "../../components/leaveGuard";
import NameText from "../../components/NameText";
import IndexList from "../data/IndexList";
import type { ChangePermissions } from "../data/useChangeSwitches";
import { displayText } from "../../text/displayText";
import { headingPlace } from "../docs/places";
import { plainSize } from "../server/words";
import Missing from "../settings/Missing";
import RowSheet, { type ChosenTable } from "./RowSheet";

const missing = "the tables cannot be shown";

function keyOf(table: ChosenTable): string {
  return JSON.stringify([table.schema, table.name]);
}

function ownersOf(tables: TableItem[]): string {
  const owners = new Set(tables.map((table) => table.owner));
  const [first = ""] = owners;
  return owners.size === 1 && first ? `the user ${displayText(first)}` : "other users";
}

/** The tables of one database, and below them the rows of the chosen one. */
export default function TableBrowser({
  csrf,
  db,
  busy,
  refreshKey,
  toldAbove = false,
  permissions,
  owner = "",
  onSelectArticle = () => {},
}: {
  csrf: string;
  db: string;
  busy: boolean;
  /** Grows when something outside changed the data. */
  refreshKey: number;
  /** The page already says above that this database did not load, with the button for all of it. */
  toldAbove?: boolean;
  permissions: ChangePermissions;
  /** The user of the database, or empty while that is not known. */
  owner?: string;
  onSelectArticle?: (id: string, place?: string) => void;
}) {
  const [tables, setTables] = useState<TableItem[] | null>(null);
  const [truncated, setTruncated] = useState(false);
  const [error, setError] = useState("");
  const [chosen, setChosen] = useState<ChosenTable | null>(null);
  const abortRef = useRef<AbortController | null>(null);

  async function load() {
    abortRef.current?.abort();
    const controller = new AbortController();
    abortRef.current = controller;
    setError("");
    try {
      const result = await fetchPostgresTables(db, { signal: controller.signal });
      if (controller.signal.aborted) {
        return;
      }
      if (result.status === 200 && Array.isArray(result.body.tables)) {
        setTables(result.body.tables.filter((table) => table.schema && table.name));
        setTruncated(result.body.truncated === true);
        setError("");
        return;
      }
      setTables(null);
      setError(loadMessage(result, missing));
    } catch {
      if (!controller.signal.aborted) {
        setTables(null);
        setError(loadMessage(null, missing));
      }
    }
  }

  useEffect(() => {
    void load();
    return () => abortRef.current?.abort();
  // eslint-disable-next-line react-hooks/exhaustive-deps -- a database has a list of its own
  }, [refreshKey]);

  const known = (tables ?? []).map((table) => ({ ...table, schema: table.schema ?? "", name: table.name ?? "" }));
  // The usual schema goes without saying.
  const oneSchema = known.every((table) => table.schema === "public");
  const closed = known.filter((table) => table.readable === false);

  return (
    <div className="data-browser">
      {error && toldAbove ? (
        <Missing>The tables are not loaded.</Missing>
      ) : error ? (
        <LoadProblem text={error} onRetry={() => void load()} />
      ) : (
        <>
          {tables === null ? (
            <p className="visually-hidden" role="status">
              Loading tables.
            </p>
          ) : null}
          <IndexList
            title="Tables"
            of={db}
            about={known.some((table) => table.size_bytes != null) ? "rows are estimates, sizes are with indexes" : "row counts are estimates"}
            items={
              tables === null
                ? null
                : known.map((table) => ({
                    key: keyOf(table),
                    name: `${table.schema}.${table.name}`,
                    content: (
                      <>
                        {oneSchema ? null : (
                          <>
                            <span className="table-schema">
                              <NameText value={`${table.schema}.`} />
                            </span>
                            <wbr />
                          </>
                        )}
                        <NameText value={table.name} />
                        {table.owner && owner && table.owner !== owner ? (
                          <span className="table-owner">
                            {" "}
                            <NameText value={table.owner} />
                          </span>
                        ) : null}
                      </>
                    ),
                    // In full, so that the lengths can be compared down the column.
                    count: table.estimated_rows == null ? null : table.estimated_rows.toLocaleString("en-US"),
                    size: table.size_bytes == null ? null : plainSize(table.size_bytes),
                    current: chosen !== null && keyOf(chosen) === keyOf(table),
                    fixed: table.readable === false,
                  }))
            }
            onSelect={(key) => {
              const [schema, name] = JSON.parse(key) as [string, string];
              if (chosen === null || keyOf(chosen) !== key) {
                confirmLeave(() => setChosen({ schema, name }));
              }
            }}
          />
          {truncated ? <p className="form-warning">Only the first 500 tables are listed.</p> : null}
          {closed.length > 0 ? (
            <p className="form-warning">
              {closed.length === 1 ? "1 table belongs" : `${closed.length} tables belong`} to {ownersOf(closed)}, and the
              user of this database has no rights on {closed.length === 1 ? "it" : "them"}. So your application cannot use{" "}
              {closed.length === 1 ? "it" : "them"}.{" "}
              <button
                type="button"
                className="doc-link"
                onClick={() => onSelectArticle("postgres-databases", headingPlace("Tables of another user"))}
              >
                How to repair that
              </button>
            </p>
          ) : null}
          {tables?.length === 0 ? (
            <p className="muted-copy">
              This database has no tables yet. Your app or its migrations create them, or you{" "}
              <button type="button" className="doc-link" onClick={() => onSelectArticle("postgres-move-in")}>
                bring them from another server
              </button>
              .
            </p>
          ) : null}
        </>
      )}
      {chosen ? (
        <div className="sheet-place">
          <RowSheet
            key={keyOf(chosen)}
            csrf={csrf}
            db={db}
            table={chosen}
            tables={known}
            busy={busy}
            expectedRows={known.find((table) => keyOf(table) === keyOf(chosen))?.estimated_rows ?? 8}
            refreshKey={refreshKey}
            permissions={permissions}
            onRowsChanged={() => void load()}
            onSwitch={(table) => confirmLeave(() => setChosen({ schema: table.schema, name: table.name }))}
          />
        </div>
      ) : null}
    </div>
  );
}
