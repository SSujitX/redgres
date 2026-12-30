import { apiRequest, loadMessage, type ApiErrorBody } from "./client";

/** What a connection belongs to. Only those of a project can be ended here. */
export const owners = ["project", "redgres", "administrator", "vacuum", "restore", "replication", "system", "by_hand", "other"] as const;
export type SessionOwner = (typeof owners)[number];

/** `open`: a transaction is open, and nothing runs in it. */
const states = ["running", "open", "idle", "unknown"] as const;
const waits = ["lock", "disk", "client", "timer", "internal"] as const;

/** A connection that runs a query for longer than a second, forgot its transaction, keeps another one waiting, or fills the room for locks. */
export type ActivitySession = {
  /** Names this connection, its transaction and its query, in this order. A process ID alone is given to another one later. */
  id: string;
  pid: number;
  who: SessionOwner;
  database: string;
  user: string;
  program: string;
  /** Where it comes from: an address, or "local". */
  client: string;
  state: (typeof states)[number];
  /** For how long that has been so. */
  seconds: number;
  transaction_seconds: number | null;
  waits: (typeof waits)[number] | "";
  /** The processes that hold it back. 0 is a prepared transaction, which has none. */
  blocked_by: number[];
  blocks: boolean;
  /** How many locks it holds while the room for them gets short. 0 while there is enough, and when these are few. */
  locks: number;
  /** The start of the query that runs, or of the last one. The server leaves out the texts in it. */
  query: string;
  cut: boolean;
  may_end: boolean;
};

export type ConnectionsOfDatabase = {
  database: string;
  used: number;
  running: number;
  open: number;
  /** One of the projects, so the page Databases has it. */
  project: boolean;
};

export type Activity = {
  at: string;
  /** False when PostgreSQL shows Redgres only the connections of the projects. */
  sees_all: boolean;
  connections: { used: number; max: number; kept: number; databases: ConnectionsOfDatabase[] };
  /** How much is taken of the room for the locks of all databases together. */
  locks: { percent: number };
  sessions: ActivitySession[];
  more: boolean;
};

export type SlowQuery = {
  database: string;
  user: string;
  calls: number;
  mean_ms: number;
  total_ms: number;
  share_percent: number;
  rows: number;
  query: string;
  cut: boolean;
};

export type SlowQueries = {
  /** `off`: PostgreSQL does not count. `hidden`: it does, and Redgres may not read it yet. */
  state: "on" | "off" | "hidden";
  since: string | null;
  sees_all: boolean;
  queries: SlowQuery[];
};

export type LargeTable = {
  database: string;
  schema: string;
  name: string;
  /** With the indexes, and with what PostgreSQL keeps of long values. */
  size_bytes: number;
  index_bytes: number;
  estimated_rows: number | null;
  dead_rows: number;
  vacuum_late: boolean;
};

export type LargeTables = {
  at: string;
  tables: LargeTable[];
  /** The databases that could not be measured. */
  unknown: string[];
  more: boolean;
};

/** What PostgreSQL has none left of, so that it gives no answer. */
export type Lack = "" | "connections" | "locks";
const lacks: Record<string, Lack> = { too_many_connections: "connections", locks_full: "locks" };

/** An answer, or why there is none. */
export type Read<Value> = { value: Value; problem: ""; lack: "" } | { value: null; problem: string; lack: Lack };

type Raw = Record<string, unknown>;

const record = (raw: unknown): Raw => (typeof raw === "object" && raw !== null && !Array.isArray(raw) ? (raw as Raw) : {});
const list = (raw: unknown): unknown[] => (Array.isArray(raw) ? raw : []);
const text = (value: unknown) => (typeof value === "string" ? value : "");
const number = (value: unknown) => (typeof value === "number" && Number.isFinite(value) && value > 0 ? value : 0);
const numberOrNull = (value: unknown) => (typeof value === "number" && Number.isFinite(value) && value >= 0 ? value : null);
const isTime = (value: unknown): value is string => typeof value === "string" && !Number.isNaN(Date.parse(value));
const oneOf = <Value extends string, Other extends string>(value: unknown, values: readonly Value[], other: Other): Value | Other =>
  values.find((item) => item === value) ?? other;

function parseSession(raw: unknown): ActivitySession | null {
  const from = record(raw);
  if (text(from.id) === "" || number(from.pid) === 0) {
    return null;
  }
  return {
    id: text(from.id),
    pid: number(from.pid),
    who: oneOf(from.who, owners, "other"),
    database: text(from.database),
    user: text(from.user),
    program: text(from.program),
    client: text(from.client),
    state: oneOf(from.state, states, "unknown"),
    seconds: number(from.seconds),
    transaction_seconds: numberOrNull(from.transaction_seconds),
    waits: oneOf(from.waits, waits, ""),
    blocked_by: list(from.blocked_by).filter((pid): pid is number => typeof pid === "number"),
    blocks: from.blocks === true,
    locks: number(from.locks),
    query: text(from.query),
    cut: from.cut === true,
    may_end: from.may_end === true,
  };
}

function parseActivity(raw: unknown): Activity | null {
  const from = record(raw);
  const connections = record(from.connections);
  if (!isTime(from.at) || number(connections.max) === 0) {
    return null;
  }
  return {
    at: from.at,
    sees_all: from.sees_all === true,
    connections: {
      used: number(connections.used),
      max: number(connections.max),
      kept: number(connections.kept),
      databases: list(connections.databases)
        .map(record)
        .filter((one) => text(one.database) !== "")
        .map((one) => ({
          database: text(one.database),
          used: number(one.used),
          running: number(one.running),
          open: number(one.open),
          project: one.project === true,
        })),
    },
    locks: { percent: number(record(from.locks).percent) },
    sessions: list(from.sessions).flatMap((one) => parseSession(one) ?? []),
    more: from.more === true,
  };
}

function parseSlowQueries(raw: unknown): SlowQueries | null {
  const from = record(raw);
  const state = oneOf(from.state, ["on", "off", "hidden"] as const, "");
  if (state === "") {
    return null;
  }
  return {
    state,
    since: isTime(from.since) ? from.since : null,
    sees_all: from.sees_all === true,
    queries: list(from.queries)
      .map(record)
      .map((one) => ({
        database: text(one.database),
        user: text(one.user),
        calls: number(one.calls),
        mean_ms: number(one.mean_ms),
        total_ms: number(one.total_ms),
        share_percent: number(one.share_percent),
        rows: number(one.rows),
        query: text(one.query),
        cut: one.cut === true,
      })),
  };
}

function parseLargeTables(raw: unknown): LargeTables | null {
  const from = record(raw);
  if (!isTime(from.at) || !Array.isArray(from.tables)) {
    return null;
  }
  return {
    at: from.at,
    tables: list(from.tables)
      .map(record)
      .filter((one) => text(one.database) !== "" && text(one.name) !== "")
      .map((one) => ({
        database: text(one.database),
        schema: text(one.schema),
        name: text(one.name),
        size_bytes: number(one.size_bytes),
        index_bytes: number(one.index_bytes),
        estimated_rows: numberOrNull(one.estimated_rows),
        dead_rows: number(one.dead_rows),
        vacuum_late: one.vacuum_late === true,
      })),
    unknown: list(from.unknown).filter((name): name is string => typeof name === "string" && name !== ""),
    more: from.more === true,
  };
}

/** Never throws: without an answer there is a sentence that says so. `missing` ends it, such as "nobody knows". */
async function read<Value>(path: string, parse: (raw: unknown) => Value | null, missing: string, signal: AbortSignal): Promise<Read<Value>> {
  const result = await apiRequest<ApiErrorBody>(path, { signal }).catch(() => null);
  const value = result?.status === 200 ? parse(result.body) : null;
  if (value) {
    return { value, problem: "", lack: "" };
  }
  const lack = lacks[result?.body?.error?.fields?.reason ?? ""] ?? "";
  return { value: null, problem: loadMessage(result?.status === 200 ? null : result, missing), lack };
}

/** A page that stays open asks with `live`. Such a question does not keep the session alive. */
export function fetchActivity(live: boolean, signal: AbortSignal): Promise<Read<Activity>> {
  return read(`/api/v1/postgres/activity${live ? "?live=1" : ""}`, parseActivity, live ? "there is nothing new to show" : "there is nothing to show", signal);
}

export function fetchSlowQueries(signal: AbortSignal): Promise<Read<SlowQueries>> {
  return read("/api/v1/postgres/activity/queries", parseSlowQueries, "the queries that took the most time are not shown", signal);
}

export function fetchLargeTables(signal: AbortSignal): Promise<Read<LargeTables>> {
  return read("/api/v1/postgres/activity/tables", parseLargeTables, "the largest tables are not shown", signal);
}

/** Cancels the query, or ends the whole connection. The server looks first whether it is still the same one. */
export function stopSession(what: "cancel" | "end", id: string, csrf: string) {
  return apiRequest<{ stopped?: boolean } & ApiErrorBody>(`/api/v1/postgres/activity/${what}`, {
    method: "POST",
    csrf,
    body: JSON.stringify({ id }),
  });
}
