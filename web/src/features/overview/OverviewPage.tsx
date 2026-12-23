import { useEffect, useRef, useState } from "react";
import { fetchAuditEvents, type AuditEvent } from "../../api/audit";
import { fetchRedisStatus, type RedisStatusMetrics, type RedisStatusPayload } from "../../api/redis";
import { errorMessage, type StatusComponent } from "../../api/status";
import type { ToolLinks } from "../../api/auth";
import { displayText } from "../../text/displayText";
import { formatBytes } from "../../text/formatBytes";
import type { SectionId } from "../../nav";
import { RedgresMark } from "../../components/BrandLogo";
import Icon from "../../components/icons";
import RecentAudit, { RecentAuditSkeleton } from "../../components/RecentAudit";
import { ServiceMarkIcon } from "../../components/ServiceRow";
import { indexById, presentation, SERVICES, StateText, type Tone } from "../../components/serviceStatus";
import ServerLine from "../server/ServerLine";
import ExpertToolsSection from "../system/ExpertToolsSection";
import Wiring, { type WireState } from "./Wiring";

const [HUB, ...NODES] = SERVICES;

type RedisDetail =
  | { kind: "none" }
  | { kind: "not_configured" }
  | { kind: "ok"; metrics: RedisStatusMetrics; usersInMemoryOnly: boolean }
  | { kind: "degraded"; reasonCopy: string | null };

const sessionExpired = "Your session has expired. Sign in again to continue.";
const storageUnavailable = "Control-plane storage is unavailable.";
const auditUnavailable = "Audit history is unavailable. Try again.";

function isAbortError(err: unknown): boolean {
  return err instanceof DOMException && err.name === "AbortError";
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

function ToolLinkActions({ csrf, links }: { csrf: string; links: ToolLinks }) {
  return <ExpertToolsSection csrf={csrf} toolLinks={links} variant="compact" />;
}

const REDIS_FACTS = ["Version", "Uptime", "Clients", "Used / max memory", "Ops/s", "DB size", "Latency"];

function RedisMetrics({
  headlineTone,
  detail,
}: {
  headlineTone: Tone;
  detail: RedisDetail;
}) {
  if (detail.kind === "not_configured") {
    return null;
  }
  if (detail.kind === "none") {
    return (
      <dl className="redis-metrics" aria-hidden="true">
        {REDIS_FACTS.map((fact) => (
          <div key={fact}>
            <dt>{fact}</dt>
            <dd>
              <span className="loading-line" />
            </dd>
          </div>
        ))}
      </dl>
    );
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
  const [redisLoading, setRedisLoading] = useState(true);
  const [serverAsked, setServerAsked] = useState(0);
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
    // As with the status above, the rows stay until the next answer arrives.
    setAuditLoading(true);
    setAuditError("");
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
        setAuditEvents(null);
        setAuditError(sessionExpired);
        return;
      }
      setAuditEvents(null);
      if (result.status === 503) {
        setAuditError(errorMessage(result.body, storageUnavailable));
        return;
      }
      setAuditError(errorMessage(result.body, auditUnavailable));
    } catch (err) {
      if (controller.signal.aborted || isAbortError(err)) {
        return;
      }
      setAuditEvents(null);
      setAuditError(auditUnavailable);
    } finally {
      if (!controller.signal.aborted) {
        setAuditLoading(false);
      }
    }
  }

  async function loadSupplementary(controller: AbortController) {
    setRedisLoading(true);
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
    } finally {
      if (!controller.signal.aborted) {
        setRedisLoading(false);
      }
    }
  }

  function refresh() {
    onRefreshStatus?.();
    setServerAsked((count) => count + 1);
    abortRef.current?.abort();
    const controller = new AbortController();
    abortRef.current = controller;
    void loadSupplementary(controller);
  }

  const byId = indexById(statusComponents);
  const showCards = !statusError && statusComponents !== null;
  const showRecentAudit = !statusError;
  const waiting = statusComponents === null && !statusError;
  const showQuickCreate = waiting || (showCards && byId.get("postgres_direct")?.state === "ok");

  const toneOf = (id: string) => presentation(byId.get(id)?.state);

  return (
    <article className="overview">
      <header className="page-header">
        <div className="page-header-row">
          <div className="page-header-copy">
            <h1>Overview</h1>
            <p>{showCards ? summary(byId) : waiting ? "Checking everything that is set up on this server." : "Is everything on this server reachable?"}</p>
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
      {waiting ? (
        <p className="visually-hidden" role="status">
          Loading component status.
        </p>
      ) : null}
      {waiting || showCards ? (
        // Everything but the answers is known, so nothing moves when they arrive.
        <Wiring states={waiting ? null : NODES.map((node) => wireState(toneOf(node.id).tone))}>
          <ul className="status-map" aria-busy={!waiting && (statusLoading || redisLoading)} inert={waiting}>
            <li className="status-hub" aria-label={waiting ? undefined : `${HUB.title}: ${toneOf(HUB.id).text}`}>
              <span data-wire-hub="" className="status-hub-mark">
                <RedgresMark size={31} />
              </span>
              <div className="status-hub-copy">
                <h2>{HUB.title}</h2>
                <p className="muted-copy">{HUB.about}</p>
                {waiting ? <StateLoading /> : <StateText {...toneOf(HUB.id)} />}
              </div>
            </li>
            {NODES.map((node) => {
              const { text, tone } = toneOf(node.id);
              return (
                <li
                  key={node.id}
                  className={node.mark === "postgres" || node.mark === "redis" ? `status-node status-card-${node.mark}` : "status-node"}
                  aria-label={waiting ? undefined : `${node.title}: ${text}`}
                >
                  <div className="status-node-head" data-wire-node="">
                    <span className="status-node-mark">
                      <ServiceMarkIcon mark={node.mark} />
                    </span>
                    <div className="status-node-title">
                      <h2>{node.title}</h2>
                      <p className="muted-copy">{node.about}</p>
                    </div>
                    {waiting ? <StateLoading /> : <StateText text={text} tone={tone} />}
                  </div>
                  {node.id === "redis" && (redisDetail.kind !== "none" || waiting || tone === "ok") ? (
                    <RedisMetrics headlineTone={tone} detail={redisDetail} />
                  ) : null}
                  {node.id === "tool_links" ? <ToolLinkActions csrf={csrf} links={toolLinks} /> : null}
                </li>
              );
            })}
          </ul>
        </Wiring>
      ) : null}
      {onNavigate && (waiting || showCards) ? <ServerLine asked={serverAsked} onNavigate={onNavigate} /> : null}
      <div className="overview-lower">
        {showRecentAudit ? (
          <section className="overview-recent-audit">
            <h2>Recent audit</h2>
            {auditError ? (
              <p className="form-warning" role="alert">
                {auditError}
              </p>
            ) : auditLoading && auditEvents === null ? (
              <RecentAuditSkeleton rows={8} label="Loading recent audit." />
            ) : auditEvents !== null && auditEvents.length === 0 ? (
              <p className="muted-copy" role="status">
                No audit events.
              </p>
            ) : auditEvents !== null && auditEvents.length > 0 ? (
              <RecentAudit events={auditEvents} busy={auditLoading} />
            ) : null}
          </section>
        ) : null}
        {onNavigate && showQuickCreate ? (
          <section
            className="overview-quick-create"
            // Its place is kept, but nothing is offered before PostgreSQL has answered.
            style={waiting ? { visibility: "hidden" } : undefined}
            aria-labelledby="overview-quick-create-title"
          >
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

function StateLoading() {
  return <span className="loading-line state-loading" />;
}
