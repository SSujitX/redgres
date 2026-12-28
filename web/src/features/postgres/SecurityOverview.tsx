import { useEffect, useRef, useState } from "react";
import { loadMessage } from "../../api/client";
import {
  fetchPostgresSecurity,
  type PostgresSecurityConnection,
  type PostgresSecurityDatabase,
  type PostgresSecuritySummary,
} from "../../api/postgres";
import AddressText from "../../components/AddressText";
import { IsolatedText } from "../../components/AuditText";
import Icon from "../../components/icons";
import LoadProblem from "../../components/LoadProblem";
import NameText from "../../components/NameText";
import type { SettingsPart } from "../../nav";
import { displayText } from "../../text/displayText";
import AccessLine from "./AccessLine";
import { slowArticle, slowPlace } from "./activityText";
import { useServerAccess } from "./useServerAccess";

const missing = "it is not known who can reach the databases";
const retryEvery = 2_000;
/** After a restart PostgreSQL may need a moment more. A refusal then is no news. */
const retriesAfterRestart = 5;
const truncatedCopy = "Only the first 500 databases and connection groups are shown.";

type OverviewData = {
  summary: PostgresSecuritySummary;
  savedCredentialStatus?: string;
  databases: PostgresSecurityDatabase[];
  connections: PostgresSecurityConnection[];
  truncated: boolean;
};

type View =
  | { kind: "loading" }
  | { kind: "unavailable"; copy: string }
  | { kind: "ok"; data: OverviewData };

function isAbortError(err: unknown): boolean {
  return err instanceof DOMException && err.name === "AbortError";
}

function asRecord(value: unknown): Record<string, unknown> | null {
  if (value == null || typeof value !== "object") {
    return null;
  }
  return value as Record<string, unknown>;
}

function finiteNumber(value: unknown): number | undefined {
  return typeof value === "number" && Number.isFinite(value) ? value : undefined;
}

function optionalBoolean(value: unknown): boolean | undefined {
  return typeof value === "boolean" ? value : undefined;
}

function stringField(record: Record<string, unknown>, key: string): string {
  const value = record[key];
  return typeof value === "string" ? value : "";
}

function parseDatabase(raw: unknown): PostgresSecurityDatabase | null {
  const record = asRecord(raw);
  if (!record) {
    return null;
  }
  const name = stringField(record, "name");
  if (name === "") {
    return null;
  }
  return {
    name,
    owner: stringField(record, "owner"),
    protected: record.protected === true,
    public_can_connect: optionalBoolean(record.public_can_connect),
    owner_is_superuser: optionalBoolean(record.owner_is_superuser),
    owner_can_login: optionalBoolean(record.owner_can_login),
    owner_createdb: optionalBoolean(record.owner_createdb),
    owner_createrole: optionalBoolean(record.owner_createrole),
    owner_replication: optionalBoolean(record.owner_replication),
    active_connections: finiteNumber(record.active_connections),
    rotation_eligible: optionalBoolean(record.rotation_eligible),
  };
}

function parseConnection(raw: unknown): PostgresSecurityConnection | null {
  const record = asRecord(raw);
  if (!record) {
    return null;
  }
  return {
    database: stringField(record, "database"),
    user: stringField(record, "user"),
    client: stringField(record, "client"),
    application: stringField(record, "application"),
    state: stringField(record, "state"),
    count: finiteNumber(record.count),
  };
}

function parseSummary(raw: unknown): PostgresSecuritySummary {
  const record = asRecord(raw);
  if (!record) {
    return {};
  }
  return {
    database_count: finiteNumber(record.database_count),
    public_connect_count: finiteNumber(record.public_connect_count),
    active_connection_count: finiteNumber(record.active_connection_count),
    connection_group_count: finiteNumber(record.connection_group_count),
    missing_password_count: finiteNumber(record.missing_password_count),
  };
}

function IsolatedId({ value, title, address = false }: { value: string; title?: string; address?: boolean }) {
  return (
    <span className="bidi-isolate identifier" title={title ?? displayText(value)}>
      {address ? <AddressText value={value} /> : <NameText value={value} />}
    </span>
  );
}

function yesNo(value: boolean | undefined): string {
  if (value === true) {
    return "Yes";
  }
  if (value === false) {
    return "No";
  }
  return "—";
}

function metricText(value: number | undefined): string {
  return value == null ? "—" : String(value);
}

type SecurityOverviewProps = {
  /** Where the owner opens PostgreSQL to other computers. */
  onOpenSettings?: (part: SettingsPart) => void;
  onSelectArticle?: (id: string, place?: string) => void;
};

export default function SecurityOverview({
  onOpenSettings = () => {},
  onSelectArticle = () => {},
}: SecurityOverviewProps) {
  const [view, setView] = useState<View>({ kind: "loading" });
  const access = useServerAccess();
  const { settled } = access;
  const [attempt, setAttempt] = useState(0);
  const restarts = useRef(0);

  useEffect(() => {
    const controller = new AbortController();
    let retries = settled > restarts.current ? retriesAfterRestart : 0;
    restarts.current = settled;
    let timer = 0;
    // What was shown stays until the new answer. An error from before the restart does not.
    setView((now) => (now.kind === "unavailable" ? { kind: "loading" } : now));

    function fail(copy: string) {
      if (retries > 0) {
        retries -= 1;
        timer = window.setTimeout(load, retryEvery);
        return;
      }
      setView({ kind: "unavailable", copy });
    }

    function load() {
      fetchPostgresSecurity({ signal: controller.signal })
        .then((result) => {
          if (controller.signal.aborted) {
            return;
          }
          if (result.status === 200 && Array.isArray(result.body.databases) && Array.isArray(result.body.connections)) {
            setView({
              kind: "ok",
              data: {
                summary: parseSummary(result.body.summary),
                savedCredentialStatus: result.body.saved_credential?.status,
                databases: result.body.databases.flatMap((row) => {
                  const parsed = parseDatabase(row);
                  return parsed ? [parsed] : [];
                }),
                connections: result.body.connections.flatMap((row) => {
                  const parsed = parseConnection(row);
                  return parsed ? [parsed] : [];
                }),
                truncated: result.body.truncated === true,
              },
            });
            return;
          }
          fail(loadMessage(result, missing));
        })
        .catch((err) => {
          if (!controller.signal.aborted && !isAbortError(err)) {
            fail(loadMessage(null, missing));
          }
        });
    }

    load();
    return () => {
      window.clearTimeout(timer);
      controller.abort();
    };
  }, [settled, attempt]);

  // While PostgreSQL restarts it cannot answer, which the line above says already.
  const restarting = access.state?.applying === true && view.kind === "unavailable";
  const problem = view.kind === "unavailable" && !restarting ? view.copy : "";

  return (
    <article>
      <header className="page-header">
        <h1>Security overview</h1>
        <p>
          Who can reach each database, and which project users can do more than they need. Marked answers are worth a
          look.
        </p>
      </header>
      {/* Below a page that did not load, a line that still loads or did not either says nothing more. */}
      {problem && access.state === null ? null : (
        <AccessLine access={access} onOpenSettings={onOpenSettings} onSelectArticle={onSelectArticle} />
      )}
      {problem ? <LoadProblem text={problem} onRetry={() => setAttempt((count) => count + 1)} /> : null}
      {view.kind === "loading" || restarting ? (
        <>
          <p className="visually-hidden" role="status">
            Loading security overview.
          </p>
          <OverviewSkeleton />
        </>
      ) : null}
      {view.kind === "ok" ? <OverviewBody data={view.data} onSelectArticle={onSelectArticle} /> : null}
    </article>
  );
}

/** What the server says in place of an address that PostgreSQL does not show to it. */
const hiddenClient = "(hidden)";

function OverviewBody({ data, onSelectArticle }: { data: OverviewData; onSelectArticle: (id: string, place?: string) => void }) {
  const open = data.summary.public_connect_count;
  const missing = data.summary.missing_password_count;
  return (
    <>
      <dl className="stat-strip">
        <Fact label="Databases" value={metricText(data.summary.database_count)} />
        <Fact label="Anyone can connect" value={metricText(open)} attention={typeof open === "number" && open > 0} />
        <Fact label="Active connections" value={metricText(data.summary.active_connection_count)} />
        <Fact label="Connection groups" value={metricText(data.summary.connection_group_count)} />
        {data.savedCredentialStatus === "ok" ? (
          <Fact label="Missing vault entries" value={metricText(missing)} />
        ) : (
          <Fact label="Saved credential" value="Not available" />
        )}
      </dl>
      {data.truncated ? (
        <p className="form-warning" role="alert">
          {truncatedCopy}
        </p>
      ) : null}
      <section className="security-section">
        <h2>Databases</h2>
        {data.databases.length === 0 ? (
          <p className="muted-copy">No databases.</p>
        ) : (
          <DatabaseLedger rows={data.databases} />
        )}
      </section>
      <section className="security-section">
        <h2>Connection groups</h2>
        {data.connections.some((row) => row.client === hiddenClient) ? (
          <p className="form-warning">
            PostgreSQL does not show Redgres where some connections come from.{" "}
            <button type="button" className="link-button" onClick={() => onSelectArticle(slowArticle, slowPlace("rights"))}>
              How to change that
            </button>
          </p>
        ) : null}
        {data.connections.length === 0 ? (
          <p className="muted-copy">No connection groups.</p>
        ) : (
          <ConnectionLedger rows={data.connections} />
        )}
      </section>
    </>
  );
}

function Fact({ label, value, attention }: { label: string; value: string; attention?: boolean }) {
  return (
    <div className={attention ? "stat-attention" : undefined}>
      <dt>{label}</dt>
      <dd className="metric">{value}</dd>
    </div>
  );
}

/** risk: a "Yes" here gives a project more reach than it needs. */
function Answer({ value, risk }: { value: boolean | undefined; risk?: boolean }) {
  const text = yesNo(value);
  if (text === "Yes") {
    return <span className={risk ? "answer-risk" : undefined}>{text}</span>;
  }
  return <span className="answer-no">{text}</span>;
}

/** The name, and whether Redgres leaves this database alone. A table has room for the lock only. */
function DatabaseName({ row, compact = false }: { row: PostgresSecurityDatabase; compact?: boolean }) {
  return (
    <span className="security-name">
      <span>
        <IsolatedId
          value={row.name ?? ""}
          title={row.protected ? `${displayText(row.name ?? "")} (protected)` : undefined}
        />
      </span>
      {row.protected && compact ? (
        <>
          <Icon name="lock" size={14} />
          <span className="visually-hidden">Protected</span>
        </>
      ) : null}
      {row.protected && !compact ? <span className="badge">Protected</span> : null}
    </span>
  );
}

/**
 * What the owner role may do in the whole cluster; a project needs "Log in" and
 * nothing else. PostgreSQL lets a superuser do the rest too, so that says it all.
 */
function Privileges({ row }: { row: PostgresSecurityDatabase }) {
  const login = { label: "Log in", value: row.owner_can_login, risk: false };
  const superuser = { label: "Superuser", value: row.owner_is_superuser, risk: true };
  const flags = [
    login,
    superuser,
    { label: "Create databases", value: row.owner_createdb, risk: true },
    { label: "Create roles", value: row.owner_createrole, risk: true },
    { label: "Replicate", value: row.owner_replication, risk: true },
  ];
  const granted = (superuser.value === true ? [login, superuser] : flags).filter((flag) => flag.value === true);
  if (granted.length === 0) {
    const known = flags.every((flag) => flag.value === false);
    return <span className="answer-no">{known ? "—" : "Not available"}</span>;
  }
  return (
    <span className="privileges">
      {granted.map((flag, index) => (
        <span key={flag.label} className={flag.risk && !row.protected ? "answer-risk" : undefined}>
          {flag.label}
          {index < granted.length - 1 ? <span className="visually-hidden">, </span> : null}
        </span>
      ))}
    </span>
  );
}

function OverviewSkeleton() {
  return (
    <div className="security-loading" aria-hidden="true">
      <div className="stat-strip">
        {["a", "b", "c", "d", "e"].map((key) => (
          <div key={key}>
            <span className="loading-line" />
            <span className="loading-line" />
          </div>
        ))}
      </div>
      <div className="security-section">
        <span className="loading-line" />
        <div className="security-loading-rows">
          {["a", "b", "c", "d", "e", "f"].map((key) => (
            <div key={key}>
              <span className="loading-line" />
              <span className="loading-line" />
              <span className="loading-line" />
            </div>
          ))}
        </div>
      </div>
    </div>
  );
}

function DatabaseLedger({ rows }: { rows: PostgresSecurityDatabase[] }) {
  return (
    <>
      <div className="table-wrap" role="region" aria-label="Database security table" tabIndex={0}>
        <table className="data-table table-pinned security-table">
          <caption className="visually-hidden">Database security</caption>
          <thead>
            <tr>
              <th scope="col">Database</th>
              <th scope="col">Owner</th>
              <th scope="col">Anyone can connect</th>
              <th scope="col">Owner privileges</th>
              <th scope="col" className="cell-number">
                Connections
              </th>
              <th scope="col">Rotation eligible</th>
            </tr>
          </thead>
          <tbody>
            {rows.map((row, index) => (
              <tr key={row.name || index}>
                <td>
                  <DatabaseName row={row} compact />
                </td>
                <td>
                  <IsolatedId value={row.owner ?? ""} />
                </td>
                <td>
                  <Answer value={row.public_can_connect} risk={!row.protected} />
                </td>
                <td className="cell-privileges">
                  <Privileges row={row} />
                </td>
                <td className="metric cell-number">{metricText(row.active_connections)}</td>
                <td>
                  <Answer value={row.rotation_eligible} />
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
      <ol className="stack-list" aria-label="Database security">
        {rows.map((row, index) => (
          <li key={row.name || index}>
            <dl>
              <div className="stack-wide">
                <dt>Database</dt>
                <dd>
                  <DatabaseName row={row} />
                </dd>
              </div>
              <div className="stack-wide">
                <dt>Owner</dt>
                <dd>
                  <IsolatedId value={row.owner ?? ""} />
                </dd>
              </div>
              <div className="stack-wide">
                <dt>Owner privileges</dt>
                <dd>
                  <Privileges row={row} />
                </dd>
              </div>
              <div>
                <dt>Anyone can connect</dt>
                <dd>
                  <Answer value={row.public_can_connect} risk={!row.protected} />
                </dd>
              </div>
              <div>
                <dt>Connections</dt>
                <dd className="metric">{metricText(row.active_connections)}</dd>
              </div>
              <div>
                <dt>Rotation eligible</dt>
                <dd>
                  <Answer value={row.rotation_eligible} />
                </dd>
              </div>
            </dl>
          </li>
        ))}
      </ol>
    </>
  );
}

/** What the connections are doing: a word to read, not a name to copy. */
function ConnectionState({ value }: { value?: string }) {
  return value ? <IsolatedText value={value} /> : <span className="answer-no">—</span>;
}

function ConnectionLedger({ rows }: { rows: PostgresSecurityConnection[] }) {
  const cells = (row: PostgresSecurityConnection) =>
    [
      ["Database", row.database],
      ["Role", row.user],
      ["Client", row.client],
      ["Application", row.application],
    ] as const;
  const key = (row: PostgresSecurityConnection, index: number) =>
    `${row.database}-${row.user}-${row.client}-${row.application}-${row.state}-${index}`;
  return (
    <>
      <div className="table-wrap" role="region" aria-label="Connection groups table" tabIndex={0}>
        <table className="data-table connection-table">
          <caption className="visually-hidden">Connection groups</caption>
          <thead>
            <tr>
              <th scope="col">Database</th>
              <th scope="col">Role</th>
              <th scope="col">Client</th>
              <th scope="col">Application</th>
              <th scope="col">State</th>
              <th scope="col" className="cell-number">
                Count
              </th>
            </tr>
          </thead>
          <tbody>
            {rows.map((row, index) => (
              <tr key={key(row, index)}>
                {cells(row).map(([label, value]) => (
                  <td key={label}>
                    {value ? <IsolatedId value={value} address={label === "Client"} /> : <span className="answer-no">—</span>}
                  </td>
                ))}
                <td>
                  <ConnectionState value={row.state} />
                </td>
                <td className="metric cell-number">{metricText(row.count)}</td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
      <ol className="stack-list" aria-label="Connection groups">
        {rows.map((row, index) => (
          <li key={key(row, index)}>
            <dl>
              {cells(row).map(([label, value]) => (
                <div key={label}>
                  <dt>{label}</dt>
                  <dd>
                    {value ? <IsolatedId value={value} address={label === "Client"} /> : <span className="answer-no">—</span>}
                  </dd>
                </div>
              ))}
              <div>
                <dt>State</dt>
                <dd>
                  <ConnectionState value={row.state} />
                </dd>
              </div>
              <div>
                <dt>Count</dt>
                <dd className="metric">{metricText(row.count)}</dd>
              </div>
            </dl>
          </li>
        ))}
      </ol>
    </>
  );
}
