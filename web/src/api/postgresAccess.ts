import { apiRequest, type ApiErrorBody } from "./client";

/** From where a connection URL works: from programs on this server, or from other computers too. */
export type UrlReach = "server" | "network";

export function urlReach(value: unknown): UrlReach | undefined {
  return value === "server" || value === "network" ? value : undefined;
}

/** Whether other computers may connect to PostgreSQL and PgBouncer, as it is in force now. */
export type PostgresAccess = {
  /** False when Redgres does not manage the network settings of this PostgreSQL. */
  available: boolean;
  open: boolean;
  /** The server has not answered the last request yet. */
  applying: boolean;
  /** What the last request wanted, also while it is applied. Empty when there was none. */
  asked: "" | "open" | "close";
  /** Why the last request was not carried out. Empty when it was. */
  failed: string;
  /** Why Redgres closed access by itself, or tried to. Empty when it did not. */
  closed_because: string;
  /** When the rules were renewed last, once the server has missed that twice. Empty otherwise. */
  not_renewed_since: string;
  /** What the connection URLs name while it is open. */
  address: string;
  suggested_address: string;
  /** Networks that may connect, such as 203.0.113.7/32. */
  sources: string[];
  direct_port: string;
  /** Empty without PgBouncer. */
  pooled_port: string;
  /** The firewall of the server, `none` without one. Empty when nobody knows. */
  firewall: "" | "on" | "off" | "none";
  /** `trusted` when a domain is connected; the domain then decides the address. */
  certificate: "self_signed" | "trusted";
  /** Where this browser comes from. Empty on the server itself. */
  your_address: string;
};

export type PostgresAccessRequest =
  | { open: true; address: string; sources: string[]; owner_password: string }
  | { open: false };

/** Then PostgreSQL and PgBouncer alone keep out who is not on the list. */
export function withoutFirewall(state: PostgresAccess): boolean {
  return state.firewall === "off" || state.firewall === "none";
}

type AccessPayload = { access?: unknown } & ApiErrorBody;

const path = "/api/v1/postgres/access";

export async function fetchPostgresAccess(init: RequestInit = {}) {
  return apiRequest<AccessPayload>(path, init);
}

export async function setPostgresAccess(request: PostgresAccessRequest, csrf: string, init: RequestInit = {}) {
  return apiRequest<AccessPayload>(path, { ...init, method: "PUT", csrf, body: JSON.stringify(request) });
}

/** Null when the answer does not say what is in force. */
export function parsePostgresAccess(raw: unknown): PostgresAccess | null {
  if (typeof raw !== "object" || raw === null) {
    return null;
  }
  const from = raw as Record<string, unknown>;
  const text = (key: string) => (typeof from[key] === "string" ? from[key] : "");
  const one = <Value extends string>(key: string, values: readonly Value[]) =>
    values.find((value) => value === from[key]) ?? "";
  if (typeof from.available !== "boolean" || typeof from.open !== "boolean") {
    return null;
  }
  return {
    available: from.available,
    open: from.open,
    applying: from.applying === true,
    asked: one("asked", ["open", "close"]),
    failed: text("failed"),
    closed_because: text("closed_because"),
    not_renewed_since: text("not_renewed_since"),
    address: text("address"),
    suggested_address: text("suggested_address"),
    sources: Array.isArray(from.sources) ? from.sources.filter((item) => typeof item === "string") : [],
    direct_port: text("direct_port"),
    pooled_port: text("pooled_port"),
    firewall: one("firewall", ["on", "off", "none"]),
    certificate: from.certificate === "trusted" ? "trusted" : "self_signed",
    your_address: text("your_address"),
  };
}
