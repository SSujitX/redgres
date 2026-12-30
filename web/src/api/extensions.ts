import { apiRequest, loadMessage, pause, type ApiErrorBody } from "./client";

/** Where an extension stands on the page. */
export type ExtensionGroup = "search" | "places" | "types" | "speed" | "tools";

/** The order on the page. */
export const extensionGroups: readonly ExtensionGroup[] = ["search", "places", "types", "speed", "tools"];

/** What an installation would bring, as the last look of the server found it. */
export type ExtensionPackage = {
  /** The first package that is asked for. */
  name: string;
  version: string;
  /** How many packages come in all, and what they download. 0 when the package manager does not say. */
  count: number;
  bytes: number;
  /** Changes with every package or version. An installation names the plan the owner saw. */
  plan: string;
};

/** A newer package of an extension that is installed. It comes with the updates of this server. */
export type ExtensionNewer = {
  /** As the package manager writes it. Empty when only `held` is known. */
  version: string;
  /** Somebody holds it back, or it could come only when other packages go. */
  held: boolean;
};

/** A project database in which an extension is on, and the version that is on there. */
export type ExtensionUse = { name: string; version: string };

export type Extension = {
  /** What PostgreSQL calls it, as in CREATE EXTENSION. */
  name: string;
  /** Empty for a group that this version of the page does not know. */
  group: ExtensionGroup | "";
  /** It comes with PostgreSQL itself. */
  bundled: boolean;
  /** Its files are on this server. */
  installed: boolean;
  /** The version that PostgreSQL would turn on now. A database can still have an older one. */
  version: string;
  /** Null when the newest one that the package sources offer is installed, and for what comes with PostgreSQL. */
  update: ExtensionNewer | null;
  /** Null when it is installed, or when it cannot be installed from here. */
  package: ExtensionPackage | null;
  /** Why it cannot be installed from here: the package sources do not offer it, or it needs a newer PostgreSQL. */
  why: "" | "sources" | "update";
  /** The library that PostgreSQL has to load at its start, or empty. */
  preload: string;
  loaded: boolean;
  /** The project databases in which it is on, sorted by name. */
  databases: ExtensionUse[];
};

export type ExtensionDatabase = {
  name: string;
  /** False when PostgreSQL could not be asked about this database. */
  known: boolean;
  /** What is on in it and not on the list. Redgres never changes those. */
  others: string[];
};

export type Extensions = {
  /** False when nothing can be changed from here. `reason` says why. */
  available: boolean;
  reason: "" | "job_missing" | "not_managed";
  /** The major version of PostgreSQL, or 0. */
  major: number;
  /** When the server looked last at what an installation would bring. Null when it never did. */
  lookedAt: string | null;
  /** Who set shared_preload_libraries. Empty when nobody asked. */
  preload: "" | "free" | "redgres" | "elsewhere" | "unknown";
  /** False when PostgreSQL did not answer. Then nobody knows where anything is on. */
  postgres: boolean;
  extensions: Extension[];
  /** The project databases. */
  databases: ExtensionDatabase[];
  /** There are more databases than the list holds. */
  databasesCut: boolean;
  /** The databases are still being asked, and this is what they said the last time. */
  pending: boolean;
};

function record(raw: unknown): Record<string, unknown> | null {
  return typeof raw === "object" && raw !== null && !Array.isArray(raw) ? (raw as Record<string, unknown>) : null;
}

const text = (value: unknown) => (typeof value === "string" ? value : "");
const count = (value: unknown) => (typeof value === "number" && Number.isFinite(value) && value > 0 ? value : 0);
const names = (value: unknown) => (Array.isArray(value) ? value.filter((item): item is string => typeof item === "string" && item !== "") : []);
const oneOf = <Value extends string>(value: unknown, values: readonly Value[]) => values.find((item) => item === value) ?? "";

/** Go writes an empty list as null. Anything else that is no list is no answer. */
function list(raw: unknown): unknown[] | null {
  return raw === null || raw === undefined ? [] : Array.isArray(raw) ? raw : null;
}

function parsePackage(raw: unknown): ExtensionPackage | null {
  const from = record(raw);
  // Without its number nobody could agree to the installation.
  if (!from || typeof from.plan !== "string" || from.plan === "") {
    return null;
  }
  return { name: text(from.name), version: text(from.version), count: count(from.count), bytes: count(from.bytes), plan: from.plan };
}

function parseNewer(raw: unknown): ExtensionNewer | null {
  const from = record(raw);
  return from ? { version: text(from.version), held: from.held === true } : null;
}

function parseUse(raw: unknown): ExtensionUse | null {
  const from = record(raw);
  return from && typeof from.name === "string" && from.name !== "" && typeof from.version === "string" ? { name: from.name, version: from.version } : null;
}

function parseExtension(raw: unknown): Extension | null {
  const from = record(raw);
  const group = oneOf(from?.group, extensionGroups);
  const databases = list(from?.databases)?.map(parseUse);
  if (!from || typeof from.name !== "string" || from.name === "" || typeof from.installed !== "boolean") {
    return null;
  }
  // Where it is on is never told in part: a database that is left out would look as if it were off there.
  if (!databases || databases.includes(null)) {
    return null;
  }
  return {
    name: from.name,
    group,
    bundled: from.bundled === true,
    installed: from.installed,
    version: text(from.version),
    update: parseNewer(from.update),
    package: parsePackage(from.package),
    why: oneOf(from.why, ["sources", "update"]),
    preload: text(from.preload),
    loaded: from.loaded === true,
    databases: databases.flatMap((item) => item ?? []),
  };
}

function parseDatabase(raw: unknown): ExtensionDatabase | null {
  const from = record(raw);
  if (!from || typeof from.name !== "string" || from.name === "" || typeof from.known !== "boolean") {
    return null;
  }
  return { name: from.name, known: from.known, others: names(from.others) };
}

/** The answer in its full shape. Null when it is none: one entry of the wrong shape is enough. */
export function parseExtensions(raw: unknown): Extensions | null {
  const from = record(raw);
  const extensions = list(from?.extensions)?.map(parseExtension);
  const databases = list(from?.databases)?.map(parseDatabase);
  if (!from || typeof from.available !== "boolean" || typeof from.postgres !== "boolean" || !extensions || !databases) {
    return null;
  }
  if (extensions.includes(null) || databases.includes(null)) {
    return null;
  }
  return {
    available: from.available,
    reason: oneOf(from.reason, ["job_missing", "not_managed"]),
    major: count(from.major),
    lookedAt: typeof from.looked_at === "string" && Date.parse(from.looked_at) > 0 ? from.looked_at : null,
    preload: oneOf(from.preload, ["free", "redgres", "elsewhere", "unknown"]),
    postgres: from.postgres,
    extensions: extensions.flatMap((item) => item ?? []),
    databases: databases.flatMap((item) => item ?? []),
    databasesCut: from.databases_cut === true,
    pending: from.pending === true,
  };
}

export type ExtensionsAnswer = { extensions: Extensions } | { extensions: null; problem: string };

/**
 * The extensions of the fixed list and where each is on. A page that asks by itself asks with `live`, which keeps
 * no session alive. `missing` ends the sentence about what cannot be shown.
 *
 * Hundreds of databases take seconds to ask. Until they have answered, `early` gets what they said the last time.
 */
export async function fetchExtensions(
  live: boolean,
  signal?: AbortSignal,
  missing = "the extensions cannot be listed",
  early?: (extensions: Extensions) => void,
): Promise<ExtensionsAnswer> {
  for (;;) {
    const result = await apiRequest<ApiErrorBody>(`/api/v1/postgres/extensions${live ? "?live=1" : ""}`, { signal });
    const extensions = result.status === 200 ? parseExtensions(result.body) : null;
    if (!extensions) {
      return { extensions: null, problem: loadMessage(result, missing) };
    }
    if (!extensions.pending) {
      return { extensions };
    }
    if (extensions.postgres && !signal?.aborted) {
      early?.(extensions);
    }
    await pause(1_000, signal);
  }
}
