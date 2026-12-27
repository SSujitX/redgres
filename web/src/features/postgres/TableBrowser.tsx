import { useEffect, useRef, useState } from "react";
import { loadMessage } from "../../api/client";
import { fetchPostgresTables, type TableItem } from "../../api/postgres";
import LoadProblem from "../../components/LoadProblem";
import { confirmLeave } from "../../components/leaveGuard";
import NameText from "../../components/NameText";
import IndexList from "../data/IndexList";
import type { ChangePermissions } from "../data/useChangeSwitches";
import { plainSize } from "../server/words";
import Missing from "../settings/Missing";
import RowSheet, { type ChosenTable } from "./RowSheet";

const missing = "the tables cannot be shown";

function keyOf(table: ChosenTable): string {
  return JSON.stringify([table.schema, table.name]);
}

/** The tables of one database, and below them the rows of the chosen one. */
export default function TableBrowser({
  csrf,
  db,
  busy,
  refreshKey,
  toldAbove = false,
  permissions,
}: {
  csrf: string;
  db: string;
  busy: boolean;
  /** Grows when something outside changed the data. */
  refreshKey: number;
  /** The page already says above that this database did not load, with the button for all of it. */
  toldAbove?: boolean;
  permissions: ChangePermissions;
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
  }, [refreshKey]);

  const known = (tables ?? []).map((table) => ({ ...table, schema: table.schema ?? "", name: table.name ?? "" }));
  // The usual schema goes without saying.
  const oneSchema = known.every((table) => table.schema === "public");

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
                      </>
                    ),
                    // In full, so that the lengths can be compared down the column.
                    count: table.estimated_rows == null ? null : table.estimated_rows.toLocaleString("en-US"),
                    size: table.size_bytes == null ? null : plainSize(table.size_bytes),
                    current: chosen !== null && keyOf(chosen) === keyOf(table),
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
          {tables?.length === 0 ? (
            <p className="muted-copy">This database has no tables yet. Your app or its migrations create them.</p>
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
