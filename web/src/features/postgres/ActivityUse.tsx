import { useCallback, useEffect, useRef, useState, type ReactNode } from "react";
import { fetchLargeTables, fetchSlowQueries, type Activity, type LargeTable, type Read } from "../../api/activity";
import Icon from "../../components/icons";
import LoadProblem from "../../components/LoadProblem";
import NameText from "../../components/NameText";
import type { SectionId } from "../../nav";
import { formatMinute } from "../../text/auditText";
import { displayText } from "../../text/displayText";
import { formatCount } from "../../text/formatCount";
import { plainSize, share, someOf } from "../server/words";
import { almostFull, connectionsFor, queryKey, slowArticle, slowPlace, took } from "./activityText";

type Article = (id: string, place?: string) => void;

/* ---------------------------------------------------------- Connections */

const shownDatabases = 8;

/** How many connections PostgreSQL has left, and which database uses them. */
export function Connections({ now, onSelectDatabase }: { now: Activity; onSelectDatabase: (name: string) => void }) {
  const [whole, setWhole] = useState(false);
  const { used, kept, databases } = now.connections;
  const all = connectionsFor(now);
  const shown = whole ? databases : databases.slice(0, shownDatabases);
  return (
    <section className="activity-part activity-connections" aria-labelledby="activity-connections-title">
      <h2 id="activity-connections-title">Connections</h2>
      <p>
        <b className="metric">{Math.min(used, all)}</b> of {all} in use
        {kept > 0 ? (
          <span className="muted-copy">
            . {kept} more are kept for Redgres and for root{used > all ? `, and ${used - all} of them ${used - all === 1 ? "is" : "are"} in use` : ""}.
          </span>
        ) : null}
      </p>
      <span className={almostFull(now) ? "share-bar share-bar-low" : "share-bar"} aria-hidden="true">
        <span style={{ width: `${Math.min(100, (used / all) * 100)}%` }} />
      </span>
      {databases.length === 0 ? null : (
        <table className="activity-table">
          <thead>
            <tr>
              <th scope="col">Database</th>
              <th scope="col">Connections</th>
              <th scope="col">Running</th>
              <th scope="col">
                <span title="A transaction is open, and nothing runs in it">In a transaction</span>
              </th>
            </tr>
          </thead>
          <tbody>
            {shown.map(({ database, used, running, open, project }) => (
              <tr key={database}>
                <th scope="row">
                  {project ? (
                    <DatabaseLink name={database} onSelect={onSelectDatabase} />
                  ) : (
                    <span className="identifier">
                      <NameText value={database} />
                    </span>
                  )}
                </th>
                <td>{used}</td>
                <td>{running}</td>
                <td>{open}</td>
              </tr>
            ))}
          </tbody>
        </table>
      )}
      <More all={databases.length} shown={shown.length} whole={whole} onChange={setWhole} />
    </section>
  );
}

function DatabaseLink({ name, onSelect }: { name: string; onSelect: (name: string) => void }) {
  return (
    <button type="button" className="doc-link identifier" onClick={() => onSelect(name)}>
      <NameText value={name} />
    </button>
  );
}

function More({ all, shown, whole, onChange }: { all: number; shown: number; whole: boolean; onChange: (whole: boolean) => void }) {
  return all > shown || whole ? (
    <button type="button" className="text-button quiet-button activity-more" aria-expanded={whole} onClick={() => onChange(!whole)}>
      {whole ? "Show fewer" : `Show all ${all}`}
    </button>
  ) : null;
}

/* ------------------------------------------ What is asked for only once */

const answerWithin = 16_000;

/** Reads when the page opens and when the owner asks for it. This costs PostgreSQL more than a look at what runs. */
function useRead<Value>(fetchIt: (signal: AbortSignal) => Promise<Read<Value>>) {
  const [value, setValue] = useState<Value | null>(null);
  const [problem, setProblem] = useState("");
  const [reading, setReading] = useState(true);
  const request = useRef<AbortController | null>(null);

  const read = useCallback(() => {
    request.current?.abort();
    const controller = new AbortController();
    request.current = controller;
    setReading(true);
    setProblem("");
    const limit = window.setTimeout(() => controller.abort(), answerWithin);
    void fetchIt(controller.signal).then((result) => {
      window.clearTimeout(limit);
      if (request.current !== controller) {
        return;
      }
      setReading(false);
      setProblem(result.problem);
      if (result.value) {
        setValue(result.value);
      }
    });
  }, [fetchIt]);

  useEffect(() => {
    read();
    return () => {
      request.current?.abort();
      request.current = null;
    };
  }, [read]);

  return { value, problem, reading, read };
}

type PartProps = {
  id: string;
  title: string;
  /** From when the numbers are, once they are here. */
  about: ReactNode;
  problem: string;
  reading: boolean;
  onRead: () => void;
  /** Null until the first answer. */
  children: ReactNode;
};

function Part({ id, title, about, problem, reading, onRead, children }: PartProps) {
  return (
    <section className="activity-part" aria-labelledby={id} tabIndex={-1} aria-busy={reading}>
      <div className="activity-head">
        <div>
          <h2 id={id}>{title}</h2>
          {about ? <p className="muted-copy">{about}</p> : null}
        </div>
        {children ? (
          <button type="button" className="text-button" aria-disabled={reading || undefined} onClick={() => (reading ? undefined : onRead())}>
            <Icon name={reading ? "spinner" : "refresh"} size={16} className={reading ? "spinner" : undefined} />
            Look again
          </button>
        ) : null}
      </div>
      {problem ? <LoadProblem text={problem} onRetry={onRead} /> : null}
      {children ?? (problem ? null : <span className="loading-line" />)}
    </section>
  );
}

/* --------------------------------------------------------- Slow queries */

const shownQueries = 10;

export function SlowQueries({ onNavigate, onSelectArticle }: { onNavigate: (section: SectionId) => void; onSelectArticle: Article }) {
  const { value, problem, reading, read } = useRead(fetchSlowQueries);
  const [whole, setWhole] = useState(false);
  const title = "Queries that took the most time";

  if (value && value.state !== "on") {
    return (
      <section className="activity-part" aria-labelledby="activity-queries-title">
        <h2 id="activity-queries-title">{title}</h2>
        {value.state === "off" ? (
          <p className="muted-copy">
            PostgreSQL does not count its queries yet. Turn on pg_stat_statements on the page{" "}
            <button type="button" className="doc-link" onClick={() => onNavigate("postgres-extensions")}>
              Extensions
            </button>
            , and this list begins to fill.
          </p>
        ) : (
          <p className="muted-copy">
            PostgreSQL counts its queries, but Redgres may not read the numbers yet.{" "}
            <button type="button" className="doc-link" onClick={() => onSelectArticle(slowArticle, slowPlace("rights"))}>
              How to change that
            </button>
          </p>
        )}
      </section>
    );
  }

  const queries = value ? (whole ? value.queries : value.queries.slice(0, shownQueries)) : [];
  return (
    <Part
      id="activity-queries-title"
      title={title}
      about={
        value
          ? value.since
            ? `Counted since ${formatMinute(value.since)} UTC. The same query with other values counts as one.`
            : "The same query with other values counts as one."
          : null
      }
      problem={problem}
      reading={reading}
      onRead={read}
    >
      {value === null ? null : value.queries.length === 0 ? (
        <p className="muted-copy">None of your projects has asked anything yet.</p>
      ) : (
        <>
          <table className="activity-table activity-queries">
            <thead>
              <tr>
                <th scope="col">Query</th>
                <th scope="col">Runs</th>
                <th scope="col">Rows</th>
                <th scope="col">Average</th>
                <th scope="col">Total</th>
              </tr>
            </thead>
            <tbody>
              {queries.map((query, index) => (
                <tr key={queryKey(query, index)}>
                  <th scope="row">
                    <span className="activity-text identifier bidi-isolate">
                      {query.query === "" ? "The text is hidden" : displayText(query.query)}
                      {query.cut ? " …" : ""}
                    </span>
                    <small>
                      <NameText value={query.database} /> · <NameText value={query.user} />
                    </small>
                  </th>
                  <td data-label="Runs">{formatCount(query.calls)}</td>
                  <td data-label="Rows">{formatCount(query.rows)}</td>
                  <td data-label="Average">{took(query.mean_ms)}</td>
                  <td data-label="Total">
                    <span>{took(query.total_ms)}</span>
                    <small>{share(query.share_percent)}</small>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
          <More all={value.queries.length} shown={queries.length} whole={whole} onChange={setWhole} />
        </>
      )}
    </Part>
  );
}

/* ------------------------------------------------------- Largest tables */

const shownTables = 10;

export function LargestTables({ onSelectArticle, onSelectDatabase }: { onSelectArticle: Article; onSelectDatabase: (name: string) => void }) {
  const { value, problem, reading, read } = useRead(fetchLargeTables);
  const [whole, setWhole] = useState(false);
  const tables = value ? (whole ? value.tables : value.tables.slice(0, shownTables)) : [];
  return (
    <Part
      id="activity-tables-title"
      title="Largest tables"
      about={value && value.tables.length > 0 ? "Of all project databases. The size includes the indexes, and rows are estimates." : null}
      problem={problem}
      reading={reading}
      onRead={read}
    >
      {value === null ? null : (
        <>
          {value.unknown.length > 0 ? (
            <p className="form-warning">
              {someOf(value.unknown.map(displayText))} could not be measured, so a large table of {value.unknown.length === 1 ? "it" : "them"} can be missing
              here. A database that is too slow, has no connection left or is closed to Redgres cannot be measured.
            </p>
          ) : null}
          {value.tables.length === 0 ? (
            value.unknown.length > 0 ? null : (
              <p className="muted-copy">There are no tables with data in your project databases yet.</p>
            )
          ) : (
            <table className="activity-table activity-tables">
              <thead>
                <tr>
                  <th scope="col">Table</th>
                  <th scope="col">Rows</th>
                  <th scope="col">Indexes</th>
                  <th scope="col">Size</th>
                </tr>
              </thead>
              <tbody>
                {tables.map((table) => (
                  <tr key={JSON.stringify([table.database, table.schema, table.name])}>
                    <th scope="row">
                      <span className="identifier">
                        <NameText value={table.schema === "public" ? table.name : `${table.schema}.${table.name}`} />
                      </span>
                      <small>
                        in <DatabaseLink name={table.database} onSelect={onSelectDatabase} />
                      </small>
                      {table.vacuum_late ? <Late table={table} onSelectArticle={onSelectArticle} /> : null}
                    </th>
                    <td data-label="Rows">{table.estimated_rows === null ? "–" : formatCount(table.estimated_rows)}</td>
                    <td data-label="Indexes">{plainSize(table.index_bytes)}</td>
                    <td data-label="Size">{plainSize(table.size_bytes)}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          )}
          {value.more ? <p className="muted-copy activity-aside">There are more databases than this list looks at.</p> : null}
          <More all={value.tables.length} shown={tables.length} whole={whole} onChange={setWhole} />
        </>
      )}
    </Part>
  );
}

/** PostgreSQL clears away replaced rows by itself. When it is far behind, something keeps it from that. */
function Late({ table, onSelectArticle }: { table: LargeTable; onSelectArticle: Article }) {
  return (
    <span className="activity-late">
      {formatCount(table.dead_rows)} deleted rows still take room.{" "}
      <button type="button" className="link-button" onClick={() => onSelectArticle(slowArticle, slowPlace("vacuum"))}>
        What to do
      </button>
    </span>
  );
}
