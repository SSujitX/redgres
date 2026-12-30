import { apiRequest, errorMessage, type ApiErrorBody } from "./client";

export type StatusComponent = {
  id: "redgres_state" | "postgres_direct" | "pgbouncer" | "redis" | "tool_links";
  /** `set_up` is about tools that this server cannot ask, so nobody knows whether they answer. */
  state: "ok" | "unavailable" | "not_configured" | "set_up";
  /** Why it is unavailable. Only `unreachable` says that nobody answered. A later version can send one that is not known here. */
  reason?: string;
};

/** One thing that needs the owner. A field of `params` that says nothing is not there. */
export type Finding = {
  id: string;
  /** `note` is something that happened and is no fault. */
  level: "serious" | "look" | "note";
  since: string;
  params: {
    percent?: number;
    bytes?: number;
    holds?: string[];
    used?: number;
    most?: number;
    count?: number;
    security?: number;
    reason?: string;
    /** Of this server, whose program has the port of a service. */
    account?: string;
    address?: string;
    /** Whose locks these are. A message to another place does not name them. */
    database?: string;
    user?: string;
    /** So far back nobody signed in from the address. */
    days?: number;
    at?: string;
    ways?: string[];
  };
};

export type StatusPayload = {
  components: StatusComponent[];
  /** The most important first. A server before 1.6.0 says nothing about them. */
  findings?: Finding[];
  request_id: string;
};

/** With `live` nobody has asked, but the console itself. Such a question does not keep the session alive. */
export async function fetchStatus(live: boolean, init: RequestInit = {}) {
  return apiRequest<StatusPayload & ApiErrorBody>(`/api/v1/status${live ? "?live=1" : ""}`, init);
}

const componentIDs = ["redgres_state", "postgres_direct", "pgbouncer", "redis", "tool_links"] as const;
const componentStates = {
  redgres_state: new Set(["ok", "unavailable"]),
  postgres_direct: new Set(["ok", "unavailable", "not_configured"]),
  pgbouncer: new Set(["ok", "unavailable", "not_configured"]),
  redis: new Set(["ok", "unavailable", "not_configured"]),
  tool_links: new Set(["ok", "unavailable", "not_configured", "set_up"]),
} as const;
const requestIDPattern = /^[0-9a-f]{32}$/;

function isStatusComponents(value: unknown): value is StatusComponent[] {
  if (!Array.isArray(value) || value.length !== componentIDs.length) {
    return false;
  }
  return value.every((component, index) => {
    if (component === null || typeof component !== "object" || Array.isArray(component)) {
      return false;
    }
    const record = component as Record<string, unknown>;
    const expectedID = componentIDs[index];
    if (record.id !== expectedID || typeof record.state !== "string" || !componentStates[expectedID].has(record.state)) {
      return false;
    }
    return record.state === "unavailable" ? typeof record.reason === "string" && record.reason !== "" : record.reason === undefined;
  });
}

const levels = new Set(["serious", "look", "note"]);

/** One that this version of the page does not know is no reason to say nothing about the rest. */
function isFindings(value: unknown): value is Finding[] {
  return (
    Array.isArray(value) &&
    value.every(
      (finding) =>
        finding !== null &&
        typeof finding === "object" &&
        typeof finding.id === "string" &&
        levels.has(finding.level) &&
        !Number.isNaN(Date.parse(finding.since)) &&
        finding.params !== null &&
        typeof finding.params === "object",
    )
  );
}

/**
 * What this page needs has to be right. A page that stays open while the server is updated also gets what a later
 * version adds, such as a new reason or field, and that is no reason to show nothing.
 */
export function isStatusPayload(value: unknown): value is StatusPayload {
  if (value === null || typeof value !== "object" || Array.isArray(value)) {
    return false;
  }
  const record = value as Record<string, unknown>;
  return (
    typeof record.request_id === "string" &&
    requestIDPattern.test(record.request_id) &&
    isStatusComponents(record.components) &&
    (record.findings === undefined || isFindings(record.findings))
  );
}

export { errorMessage };
