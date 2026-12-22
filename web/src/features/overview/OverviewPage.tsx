import { useEffect, useRef, useState } from "react";
import { fetchAuditEvents, type AuditEvent } from "../../api/audit";
import { fetchRedisStatus, type RedisStatusMetrics, type RedisStatusPayload } from "../../api/redis";
import { errorMessage, type StatusComponent } from "../../api/status";
import type { ToolLinks } from "../../api/auth";
import { displayText } from "../../text/displayText";
import { formatBytes } from "../../text/formatBytes";
import type { SectionId } from "../../nav";
import { ActionText, OutcomeText, RecordedText, WhenStamp } from "../../components/AuditText";
import Icon, { EngineMark } from "../../components/icons";
import ExpertToolsSection from "../system/ExpertToolsSection";
import Wiring, { type WireState } from "./Wiring";

type CardSpec = {
  id: StatusComponent["id"];
  title: string;
  about: string;
  rail?: "postgres" | "redis";
};

const HUB: CardSpec = { id: "redgres_state", title: "Redgres state", about: "This console and its own records" };

const NODES: CardSpec[] = [
  { id: "postgres_direct", title: "PostgreSQL direct", about: "The databases themselves", rail: "postgres" },
  { id: "pgbouncer", title: "PgBouncer", about: "Pooled connections for busy apps" },
  { id: "redis", title: "Redis", about: "Caches, sessions and queues", rail: "redis" },
  { id: "tool_links", title: "Tool links", about: "pgAdmin and Redis Insight" },
];

type Tone = "ok" | "unavailable" | "warning";

type RedisDetail =
  | { kind: "none" }
  | { kind: "not_configured" }
  | { kind: "ok"; metrics: RedisStatusMetrics; usersInMemoryOnly: boolean }
  | { kind: "degraded"; reasonCopy: string | null };

const sessionExpired = "Your session has expired. Sign in again to continue.";
const storageUnavailable = "Control-plane storage is unavailable";
const auditUnavailable = "Audit history is unavailable. Try again.";

function isAbortError(err: unknown): boolean {
  return err instanceof DOMException && err.name === "AbortError";
}

function presentation(state: string | undefined): { text: string; tone: Tone } {
  switch (state) {
    case "ok":
      return { text: "Reachable", tone: "ok" };
    case "unavailable":
      return { text: "Unavailable", tone: "unavailable" };
    case "not_configured":
      return { text: "Not configured", tone: "warning" };
    case "not_implemented":
      return { text: "Not connected", tone: "warning" };
    default:
      return { text: "Unavailable", tone: "unavailable" };
  }
}

function redisReasonCopy(reason: string | undefined): string | null {
  switch (reason) {
    case "auth_failed":
      return "Authentication failed";
    case "permission_denied":
      return "Permission denied";
    case "unreachable":
      return "Unreachable";
    default:
      return null;
  }
}

function finiteNumber(value: unknown): value is number {
  return typeof value === "number" && Number.isFinite(value);
}

function parseRedisMetrics(raw: unknown): RedisStatusMetrics | null {
  if (raw == null || typeof raw !== "object") {
    return null;
  }
  const candidate = raw as Record<string, unknown>;
  if (typeof candidate.version !== "string") {
    return null;
  }
  if (
    !finiteNumber(candidate.uptime_seconds) ||
    !finiteNumber(candidate.connected_clients) ||
    !finiteNumber(candidate.used_memory_bytes) ||
    !finiteNumber(candidate.max_memory_bytes) ||
    !finiteNumber(candidate.ops_per_sec) ||
    !finiteNumber(candidate.db_size) ||
    !finiteNumber(candidate.latency_ms)
  ) {
    return null;
  }
  return {
    version: candidate.version,
    uptime_seconds: candidate.uptime_seconds,
    connected_clients: candidate.connected_clients,
    used_memory_bytes: candidate.used_memory_bytes,
    max_memory_bytes: candidate.max_memory_bytes,
    ops_per_sec: candidate.ops_per_sec,
    db_size: candidate.db_size,
    latency_ms: candidate.latency_ms,
  };
}

function parseRedisDetail(payload: RedisStatusPayload): RedisDetail {
  if (payload.state === "not_configured") {
    return { kind: "not_configured" };
  }
  if (payload.state === "unavailable") {
    return { kind: "degraded", reasonCopy: redisReasonCopy(payload.reason) };
  }
  if (payload.state === "ok") {
    const metrics = parseRedisMetrics(payload.metrics);
    if (metrics) {
      return { kind: "ok", metrics, usersInMemoryOnly: payload.acl_persistence === "memory" };
    }
  }
  return { kind: "degraded", reasonCopy: null };
}

function formatUptime(seconds: number): string {
  const total = Math.floor(seconds);
  if (total < 60) {
    return `${total}s`;
  }
  const days = Math.floor(total / 86400);
  const hours = Math.floor((total % 86400) / 3600);
  const minutes = Math.floor((total % 3600) / 60);
  const secs = total % 60;
  if (days > 0) {
    return `${days}d ${hours}h`;
  }
  if (hours > 0) {
    return `${hours}h ${minutes}m`;
  }
  return `${minutes}m ${secs}s`;
}

function formatMemory(used: number, max: number): string {
  // Break only at the slash, never between a number and its unit.
  const size = (bytes: number) => formatBytes(bytes).replace(" ", "\u00a0");
  return `${size(used)} / ${max === 0 ? "Unlimited" : size(max)}`;
}

function indexById(components: StatusComponent[]): Map<string, StatusComponent> {
  const out = new Map<string, StatusComponent>();
  for (const item of components) {
    out.set(item.id, item);
  }
  return out;
}

function RecentAuditList({ events }: { events: AuditEvent[] }) {
  return (
    <ol className="recent-audit">
      {events.map((event) => (
        <li key={event.id} className="recent-audit-item">
          <ActionText value={event.action ?? ""} />
          <span className="recent-audit-target">
            <RecordedText value={event.target ?? ""} identifier />
          </span>
          <OutcomeText value={event.outcome ?? ""} />
          <WhenStamp value={event.created_at ?? ""} />
        </li>
      ))}
    </ol>
  );
}

function ToolLinkActions({ csrf, links }: { csrf: string; links: ToolLinks }) {
  return <ExpertToolsSection csrf={csrf} toolLinks={links} variant="compact" />;
}

function RedisMetrics({
  headlineTone,
  detail,
}: {
  headlineTone: Tone;
  detail: RedisDetail;
}) {
  if (detail.kind === "none" || detail.kind === "not_configured") {
    return null;
  }
  if (detail.kind === "ok") {
    const { metrics } = detail;
    return (
      <>
        <dl className="redis-metrics">
          <div>
            <dt>Version</dt>
            <dd className="bidi-isolate identifier">{displayText(metrics.version)}</dd>
          </div>
          <div>
            <dt>Uptime</dt>
            <dd className="metric">{formatUptime(metrics.uptime_seconds)}</dd>
          </div>
          <div>
            <dt>Clients</dt>
            <dd className="metric">{metrics.connected_clients.toLocaleString("en-US")}</dd>
          </div>
          <div>
            <dt>Used / max memory</dt>
            <dd className="metric">{formatMemory(metrics.used_memory_bytes, metrics.max_memory_bytes)}</dd>
          </div>
          <div>
            <dt>Ops/s</dt>
            <dd className="metric">{metrics.ops_per_sec.toLocaleString("en-US")}</dd>
          </div>
          <div>
            <dt>DB size</dt>
            <dd className="metric">{metrics.db_size.toLocaleString("en-US")}</dd>
          </div>
          <div>
            <dt>Latency</dt>
            <dd className="metric">{`${metrics.latency_ms} ms`}</dd>
          </div>
        </dl>
        {detail.usersInMemoryOnly ? (
          <p className="form-warning">
            Redis has no ACL file, so users created here are lost when Redis restarts.
          </p>
        ) : null}
      </>
    );
  }
  const showUnavailableLead = headlineTone === "ok" || detail.reasonCopy == null;
  return (
    <div className="redis-metrics-note">
      {showUnavailableLead ? <p className="not-connected">Metrics unavailable</p> : null}
      {detail.reasonCopy ? <p className="not-connected">{detail.reasonCopy}</p> : null}
    </div>
  );
}

export default function OverviewPage({
  csrf = "",
  toolLinks = {},
  onNavigate,
  statusComponents = null,
  statusError = "",
  statusLoading = true,
  onRefreshStatus,
}: {
  csrf?: string;
  toolLinks?: ToolLinks;
  onNavigate?: (section: SectionId) => void;
  statusComponents?: StatusComponent[] | null;
  statusError?: string;
  statusLoading?: boolean;
  onRefreshStatus?: () => void;
}) {
  const [redisDetail, setRedisDetail] = useState<RedisDetail>({ kind: "none" });
  const [auditEvents, setAuditEvents] = useState<AuditEvent[] | null>(null);
  const [auditError, setAuditError] = useState("");
  const [auditLoading, setAuditLoading] = useState(true);
  const abortRef = useRef<AbortController | null>(null);

  useEffect(() => {
    const controller = new AbortController();
    abortRef.current = controller;
    void loadSupplementary(controller);
    return () => {
      controller.abort();
    };
  }, []);

  async function loadAudit(controller: AbortController) {
    setAuditLoading(true);
    setAuditError("");
    setAuditEvents(null);
    try {
      const result = await fetchAuditEvents({ limit: 8 }, { signal: controller.signal });
      if (controller.signal.aborted) {
        return;
      }
      if (result.status === 200 && Array.isArray(result.body.events)) {
        setAuditEvents(result.body.events);
        setAuditError("");
        return;
      }
      if (result.status === 401) {
        setAuditError(sessionExpired);
        return;
      }
      if (result.status === 503) {
        setAuditError(errorMessage(result.body, storageUnavailable));
        return;
      }
      setAuditError(errorMessage(result.body, auditUnavailable));
    } catch (err) {
      if (controller.signal.aborted || isAbortError(err)) {
        return;
      }
      setAuditError(auditUnavailable);
    } finally {
      if (!controller.signal.aborted) {
        setAuditLoading(false);
      }
    }
  }

  async function loadSupplementary(controller: AbortController) {
    setRedisDetail({ kind: "none" });
    void loadAudit(controller);
    try {
      const redis = await fetchRedisStatus({ signal: controller.signal });
      if (controller.signal.aborted) {
        return;
      }
      if (redis.status === 200 && typeof redis.body.state === "string") {
        setRedisDetail(parseRedisDetail(redis.body));
        return;
      }
      setRedisDetail({ kind: "degraded", reasonCopy: null });
    } catch (err) {
      if (controller.signal.aborted || isAbortError(err)) {
        return;
      }
      setRedisDetail({ kind: "degraded", reasonCopy: null });
    }
  }

  function refresh() {
    onRefreshStatus?.();
    abortRef.current?.abort();
    const controller = new AbortController();
    abortRef.current = controller;
    void loadSupplementary(controller);
  }

  const byId = statusComponents ? indexById(statusComponents) : new Map<string, StatusComponent>();
  const showCards = !statusError && statusComponents !== null;
  const showRecentAudit = !statusError;
  const showQuickCreate = showCards && byId.get("postgres_direct")?.state === "ok";

  const toneOf = (id: string) => presentation(byId.get(id)?.state);

  return (
    <article className="overview">
      <header className="page-header">
        <div className="page-header-row">
          <div className="page-header-copy">
            <h1>Overview</h1>
            <p>{showCards ? summary(byId) : "Is everything on this server reachable?"}</p>
          </div>
          <button type="button" className="text-button" onClick={refresh}>
            <Icon name="refresh" size={16} />
            Refresh
          </button>
        </div>
      </header>
      {statusError ? (
        <p className="form-warning" role="alert">
          {statusError}
        </p>
      ) : null}
      {statusLoading && statusComponents === null && !statusError ? (
        <p className="visually-hidden" role="status">
          Loading component status.
        </p>
      ) : null}
      {statusComponents === null && !statusError ? <WiringPlaceholder /> : null}
      {showCards ? (
        <Wiring states={NODES.map((node) => wireState(toneOf(node.id).tone))}>
          <ul className="status-map" aria-busy={statusLoading ? "true" : "false"}>
            <li className="status-hub" aria-label={`${HUB.title}: ${toneOf(HUB.id).text}`}>
              <img
                data-wire-hub=""
                className="status-hub-mark"
                src="/assets/redgres-favicon-light.png"
                alt=""
                width={56}
                height={56}
              />
              <div className="status-hub-copy">
                <h2>{HUB.title}</h2>
                <p className="muted-copy">{HUB.about}</p>
                <StateText {...toneOf(HUB.id)} />
              </div>
            </li>
            {NODES.map((node) => {
              const { text, tone } = toneOf(node.id);
              return (
                <li
                  key={node.id}
                  className={node.rail ? `status-node status-card-${node.rail}` : "status-node"}
                  aria-label={`${node.title}: ${text}`}
                >
                  <div className="status-node-head" data-wire-node="">
                    <span className="status-node-mark">
                      {node.rail ? (
                        <EngineMark service={node.rail} size={20} />
                      ) : (
                        <Icon name={node.id === "pgbouncer" ? "pooler" : "tools"} size={20} />
                      )}
                    </span>
                    <div className="status-node-title">
                      <h2>{node.title}</h2>
                      <p className="muted-copy">{node.about}</p>
                    </div>
                    <StateText text={text} tone={tone} />
                  </div>
                  {node.id === "redis" ? <RedisMetrics headlineTone={tone} detail={redisDetail} /> : null}
                  {node.id === "tool_links" ? <ToolLinkActions csrf={csrf} links={toolLinks} /> : null}
                </li>
              );
            })}
          </ul>
        </Wiring>
      ) : null}
      <div className="overview-lower">
        {showRecentAudit ? (
          <section className="overview-recent-audit">
            <h2>Recent audit</h2>
            {auditError ? (
              <p className="form-warning" role="alert">
                {auditError}
              </p>
            ) : auditLoading && auditEvents === null ? (
              <p className="muted-copy" role="status">
                Loading recent audit.
              </p>
            ) : auditEvents !== null && auditEvents.length === 0 ? (
              <p className="muted-copy" role="status">
                No audit events.
              </p>
            ) : auditEvents !== null && auditEvents.length > 0 ? (
              <RecentAuditList events={auditEvents} />
            ) : null}
          </section>
        ) : null}
        {onNavigate && showQuickCreate ? (
          <section className="overview-quick-create" aria-labelledby="overview-quick-create-title">
            <h2 id="overview-quick-create-title">Quick create</h2>
            <p className="muted-copy">A new database comes with its own user, password and connection URL.</p>
            <button type="button" className="primary-button" onClick={() => onNavigate("postgres-create")}>
              Create database
            </button>
          </section>
        ) : null}
      </div>
    </article>
  );
}

function StateText({ text, tone }: { text: string; tone: Tone }) {
  return (
    <p className={tone === "ok" ? "status-ok" : tone === "unavailable" ? "status-unavailable" : "not-connected"}>
      {text}
    </p>
  );
}

function wireState(tone: Tone): WireState {
  return tone === "ok" ? "ok" : tone === "unavailable" ? "down" : "off";
}

/** Says only what the status check proved. */
function summary(byId: Map<string, StatusComponent>): string {
  const down = [HUB, ...NODES].filter((item) => presentation(byId.get(item.id)?.state).tone === "unavailable");
  if (down.length === 0) {
    return "Everything that is set up answered the last check.";
  }
  const names = down.map((item) => item.title);
  const list = names.length === 1 ? names[0] : `${names.slice(0, -1).join(", ")} and ${names[names.length - 1]}`;
  return `${list} did not answer the last check. The rest keeps working.`;
}

function WiringPlaceholder() {
  return (
    <div className="status-map status-map-loading" aria-hidden="true">
      <span className="loading-line" />
      <span className="loading-line" />
      <span className="loading-line" />
      <span className="loading-line" />
    </div>
  );
}
