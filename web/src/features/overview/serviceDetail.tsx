import type { DatabaseListPayload, PostgresStatusPayload } from "../../api/postgres";
import type { RedisStatusPayload } from "../../api/redis";
import type { Tone } from "../../components/serviceStatus";
import { displayText } from "../../text/displayText";
import { formatBytes } from "../../text/formatBytes";

/** The text of one figure, or null while it is still on its way. */
type Fact = string | null;

/** What a service says about itself, below its name on Overview. */
export type ServiceDetail =
  { kind: "none" } | { kind: "not_configured" } | { kind: "ok"; facts: Fact[]; warning?: string } | { kind: "degraded"; reasonCopy: string | null };

export type DetailedService = "postgres_direct" | "pgbouncer" | "redis";

// Seven each, the version first and the latency last, so that they stand below
// each other.
const FACTS: Record<DetailedService, readonly string[]> = {
  postgres_direct: ["Version", "Uptime", "Connections / max", "Cache hits", "Databases", "Size", "Latency"],
  pgbouncer: ["Version", "Pool mode", "Clients / max", "Server connections", "Queries/s", "Waiting clients", "Latency"],
  redis: ["Version", "Uptime", "Clients", "Used / max memory", "Ops/s", "Keys", "Latency"],
};

export function hasDetail(id: string): id is DetailedService {
  return id in FACTS;
}

export const noAnswer: ServiceDetail = { kind: "degraded", reasonCopy: null };

export function postgresDetail(payload: PostgresStatusPayload | undefined): ServiceDetail {
  return read(payload, (raw) => {
    const { version, uptime_seconds: uptime, connections, max_connections: most, latency_ms: latency } = raw;
    if (typeof version !== "string" || !finite(uptime) || !finite(connections) || !finite(most) || !finite(latency)) {
      return null;
    }
    // Rounded down: 99.96 is not all of them.
    const hits = finite(raw.cache_hit_percent) ? `${Math.floor(raw.cache_hit_percent * 10) / 10}%` : "Unknown";
    return [displayText(version), formatUptime(uptime), `${count(connections)} / ${count(most)}`, hits, null, null, milliseconds(latency)];
  });
}

/** Number and size of the databases, from the list that the Databases page shows. */
export type DatabaseTotals = { count: string; size: string };

export const unknownTotals: DatabaseTotals = { count: "Unknown", size: "Unknown" };

export function databaseTotals({ databases, truncated }: DatabaseListPayload): DatabaseTotals {
  if (!Array.isArray(databases)) {
    return unknownTotals;
  }
  const more = truncated ? "+" : "";
  const sizes = databases.map((database) => database.size_bytes).filter(finite);
  // A database that the console may not open tells nobody its size. The others still count.
  const atLeast = more !== "" || sizes.length < databases.length ? "+" : "";
  return {
    count: `${count(databases.length)}${more}`,
    size: sizes.length > 0 || databases.length === 0 ? `${size(sizes.reduce((sum, bytes) => sum + bytes, 0))}${atLeast}` : "Unknown",
  };
}

export function withTotals(detail: ServiceDetail, totals: DatabaseTotals | null): ServiceDetail {
  if (detail.kind !== "ok" || totals === null) {
    return detail;
  }
  const facts = [...detail.facts];
  facts[FACTS.postgres_direct.indexOf("Databases")] = totals.count;
  facts[FACTS.postgres_direct.indexOf("Size")] = totals.size;
  return { ...detail, facts };
}

export function poolerDetail(payload: PostgresStatusPayload["pooled"]): ServiceDetail {
  return read(payload, (raw) => {
    const { version, pool_mode: mode, clients, max_clients: most, server_connections: servers } = raw;
    const { queries_per_second: queries, waiting_clients: waiting, latency_ms: latency } = raw;
    if (
      typeof version !== "string" ||
      typeof mode !== "string" ||
      !finite(clients) ||
      !finite(most) ||
      !finite(servers) ||
      !finite(queries) ||
      !finite(waiting) ||
      !finite(latency)
    ) {
      return null;
    }
    return [
      displayText(version),
      displayText(mode.charAt(0).toUpperCase() + mode.slice(1)),
      `${count(clients)} / ${count(most)}`,
      count(servers),
      count(queries),
      count(waiting),
      milliseconds(latency),
    ];
  });
}

export function redisDetail(payload: RedisStatusPayload): ServiceDetail {
  const detail = read(payload, (raw) => {
    const { version, uptime_seconds: uptime, connected_clients: clients, used_memory_bytes: used } = raw;
    const { max_memory_bytes: most, ops_per_sec: ops, db_size: keys, latency_ms: latency } = raw;
    if (
      typeof version !== "string" ||
      !finite(uptime) ||
      !finite(clients) ||
      !finite(used) ||
      !finite(most) ||
      !finite(ops) ||
      !finite(keys) ||
      !finite(latency)
    ) {
      return null;
    }
    return [
      displayText(version),
      formatUptime(uptime),
      count(clients),
      `${size(used)} / ${most === 0 ? "Unlimited" : size(most)}`,
      count(ops),
      count(keys),
      milliseconds(latency),
    ];
  });
  if (detail.kind !== "ok") {
    return detail;
  }
  const warnings = [fullRedis(payload.metrics)];
  if (payload.acl_persistence === "memory") {
    warnings.push("Redis has no ACL file, so users created here are lost when Redis restarts.");
  }
  return { ...detail, warning: warnings.filter(Boolean).join(" ") || undefined };
}

/** What a Redis does next that is nearly full, or null. One that refuses to store more needs the owner, so that is a finding. */
function fullRedis(metrics: RedisStatusPayload["metrics"]): string | null {
  const policy = metrics?.max_memory_policy;
  if (!metrics || !policy || policy === "noeviction" || metrics.max_memory_bytes <= 0 || metrics.used_memory_bytes < metrics.max_memory_bytes * 0.9) {
    return null;
  }
  const percent = Math.min(100, Math.floor((metrics.used_memory_bytes / metrics.max_memory_bytes) * 100));
  return `Redis is ${percent}% full. When it is full, it deletes keys to make room.`;
}

/** An answer that is not complete is no answer: a missing number is never a zero. */
function read(
  payload: { state?: string; reason?: string; limit?: number; metrics?: unknown } | undefined,
  facts: (raw: Record<string, unknown>) => Fact[] | null,
): ServiceDetail {
  if (payload?.state === "not_configured") {
    return { kind: "not_configured" };
  }
  if (payload?.state === "unavailable") {
    return { kind: "degraded", reasonCopy: reasonCopy(payload.reason, payload.limit) };
  }
  if (payload?.state === "ok" && payload.metrics !== null && typeof payload.metrics === "object") {
    const found = facts(payload.metrics as Record<string, unknown>);
    if (found) {
      return { kind: "ok", facts: found };
    }
  }
  return noAnswer;
}

const unreachable = "Unreachable";

function reasonCopy(reason: string | undefined, limit: number | undefined): string | null {
  switch (reason) {
    case "too_many_connections":
      return `${finite(limit) ? `All ${count(limit)} connections` : "All connections"} are in use. Stop a program that holds too many, then refresh.`;
    case "locks_full":
      return "It has no room for locks left. The page Activity shows who holds them.";
    case "starting":
      return "It is starting or stopping. This takes a moment.";
    case "auth_failed":
      return "Authentication failed";
    case "permission_denied":
      return "Permission denied";
    case "wrong_version":
      return "Another version runs than Redgres expects.";
    case "busy":
      return "A script of one application keeps it busy.";
    case "other_program":
      return "Another program has its port.";
    case "unreachable":
      return unreachable;
    default:
      return null;
  }
}

function finite(value: unknown): value is number {
  return typeof value === "number" && Number.isFinite(value);
}

const count = (value: number) => value.toLocaleString("en-US");

const milliseconds = (value: number) => `${value.toLocaleString("en-US", { maximumFractionDigits: 3 })} ms`;

// Break only at a slash, never between a number and its unit.
const size = (bytes: number) => formatBytes(bytes).replace(" ", "\u00a0");

function formatUptime(seconds: number): string {
  const total = Math.floor(seconds);
  if (total < 60) {
    return `${total}s`;
  }
  const days = Math.floor(total / 86400);
  const hours = Math.floor((total % 86400) / 3600);
  const minutes = Math.floor((total % 3600) / 60);
  if (days > 0) {
    return `${days}d ${hours}h`;
  }
  if (hours > 0) {
    return `${hours}h ${minutes}m`;
  }
  return `${minutes}m ${total % 60}s`;
}

export function ServiceFacts({ id, headlineTone, detail }: { id: DetailedService; headlineTone: Tone; detail: ServiceDetail }) {
  if (detail.kind === "not_configured") {
    return null;
  }
  if (detail.kind === "degraded") {
    const down = headlineTone !== "ok";
    if (down && detail.reasonCopy === unreachable) {
      // The state beside the name says it already.
      return null;
    }
    return (
      <div className="service-facts-note">
        {!down || detail.reasonCopy === null ? <p className="muted-copy">Metrics unavailable</p> : null}
        {detail.reasonCopy ? <p className="muted-copy">{detail.reasonCopy}</p> : null}
      </div>
    );
  }
  const facts = detail.kind === "ok" ? detail.facts : null;
  return (
    <>
      <dl className="service-facts" aria-hidden={facts ? undefined : true}>
        {FACTS[id].map((label, index) => {
          const fact = facts?.[index] ?? null;
          return (
            <div key={label}>
              <dt>{label}</dt>
              <dd className={fact === null ? undefined : label === "Version" ? "bidi-isolate identifier" : "metric"}>
                {fact ?? <span className="loading-line" />}
              </dd>
            </div>
          );
        })}
      </dl>
      {detail.kind === "ok" && detail.warning ? <p className="form-warning">{detail.warning}</p> : null}
    </>
  );
}
