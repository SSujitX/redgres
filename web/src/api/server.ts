import { apiRequest, errorMessage, type ApiErrorBody } from "./client";
import { tellNewRelease } from "./newRelease";

export { errorMessage };

export type ServiceId = "postgresql" | "pgbouncer" | "redis" | "redgres" | "tunnel" | "pgadmin" | "redis_insight" | "other";

/** Null stands for what this server does not let Redgres measure. It is never shown as 0. */
export type Measured = number | null;

export type Stats = {
  at: string;
  system: {
    hostname: string | null;
    os: string | null;
    kernel: string | null;
    arch: string;
    cpu_model: string | null;
    started_at: string | null;
    timezone: string | null;
  } | null;
  cpu: { percent: Measured; cores: Measured; load: number[]; waiting_percent: Measured; stolen_percent: Measured } | null;
  memory: { total_bytes: number; used_bytes: number; available_bytes: number; swap_total_bytes: number; swap_used_bytes: number } | null;
  disks: { mount: string; type: string; total_bytes: number; used_bytes: number; free_bytes: number; files_percent: Measured }[];
  disk_activity: { read_bytes_per_second: Measured; written_bytes_per_second: Measured } | null;
  network: { received_bytes_per_second: Measured; sent_bytes_per_second: Measured; received_bytes: Measured; sent_bytes: Measured } | null;
  services: { id: string; running: boolean; cpu_percent: Measured; memory_bytes: Measured; processes: Measured }[];
  processes: { pid: number; name: string; account: string; cpu_percent: Measured; memory_bytes: Measured; service: string }[];
};

/** One moment of the last hour. The last four are bytes per second. */
export type HistoryPoint = {
  at: string;
  cpu_percent: Measured;
  memory_percent: Measured;
  received: Measured;
  sent: Measured;
  read: Measured;
  written: Measured;
};

function number(value: unknown): Measured {
  return typeof value === "number" && Number.isFinite(value) ? value : null;
}

function isTime(value: unknown): value is string {
  return typeof value === "string" && !Number.isNaN(Date.parse(value));
}

/** The answer in its full shape, or null when it is none. */
function parseStats(body: Partial<Stats>): Stats | null {
  if (!isTime(body.at)) {
    return null;
  }
  const { cpu, memory, system } = body;
  return {
    at: body.at,
    // The server always names its architecture. That alone says nothing.
    system: system && (system.os || system.kernel || system.started_at) ? system : null,
    cpu: cpu
      ? {
          percent: number(cpu.percent),
          cores: number(cpu.cores),
          load: Array.isArray(cpu.load) ? cpu.load : [],
          waiting_percent: number(cpu.waiting_percent),
          stolen_percent: number(cpu.stolen_percent),
        }
      : null,
    memory: memory && number(memory.total_bytes) ? memory : null,
    disks: (body.disks ?? []).filter((disk) => number(disk.total_bytes)),
    disk_activity: body.disk_activity ?? null,
    network: body.network ?? null,
    services: body.services ?? [],
    processes: body.processes ?? [],
  };
}

/** A page that stays open asks with `live`. Such a question does not keep the session alive. */
export async function fetchStats(live: boolean, signal?: AbortSignal): Promise<Stats | null> {
  const result = await apiRequest<Partial<Stats>>(`/api/v1/server/stats${live ? "?live=1" : ""}`, { signal });
  return result.status === 200 ? parseStats(result.body) : null;
}

export async function fetchStatsHistory(signal?: AbortSignal): Promise<{ every: number; points: HistoryPoint[] } | null> {
  const { status, body } = await apiRequest<{ every_seconds?: number; points?: HistoryPoint[] }>("/api/v1/server/stats/history", {
    signal,
  });
  if (status !== 200 || !Array.isArray(body.points)) {
    return null;
  }
  return { every: number(body.every_seconds) || 10, points: body.points.filter((point) => isTime(point.at)) };
}

/* ------------------------------------------------- Updates and clean-up */

/** The four about extensions of PostgreSQL each name one of the fixed list (ADR-028). */
export type ExtensionAction = "extension-install" | "extension-on" | "extension-off" | "extension-load" | "extension-update";
export type CareAction = "check" | "update" | "clean" | "restart" | "reboot" | "upgrade" | ExtensionAction;
export type CareScope = "security" | "all";
export type CarePart = "downloads" | "packages" | "images" | "crashes" | "memory";
export type CareService = "postgresql" | "pgbouncer" | "redis" | "tunnel" | "redgres";

export type CarePackage = {
  name: string;
  /** Empty for a package that comes along with another. */
  from: string;
  to: string;
  security: boolean;
  restarts?: CareService[] | null;
  /** The container of Redis, which is no package of the system. */
  image?: boolean;
};

/** A piece of text with one look. A link leads to the repository or the website of Redgres, and nowhere else. */
export type NoteSpan = { text: string; bold?: boolean; code?: boolean; link?: string };
export type NoteKind = "upgrade" | "added" | "changed" | "fixed" | "security" | "removed";
export type NoteSection = { kind: NoteKind; items: NoteSpan[][] };

/** What a release says about itself. Without sections its text is not in the form that Redgres reads. */
export type ReleaseNotes = {
  version: string;
  at?: string;
  summary: NoteSpan[];
  sections: NoteSection[];
  /** There is more on the page of the release. */
  cut: boolean;
};

export type Release = {
  installed: string;
  latest?: string;
  newer: boolean;
  failed?: string;
  /** What ran before, as far as somebody saw the change. */
  from?: string;
  /** The installed release and all that are newer, the newest first. One that could not be read is missing. */
  notes: ReleaseNotes[];
  /** There are older releases between that are not in the notes. */
  notes_cut?: boolean;
};

/** What the last look at the server found. `failed` says why the look after it did not end. */
export type CareState = {
  at: string;
  failed?: string;
  /** Another version of Redgres looked, so a new look can find more. */
  outdated?: boolean;
  plan: string;
  packages: CarePackage[];
  package_count: number;
  security_count: number;
  held_back: string[];
  /** Redis did not answer, or does not run, so nobody knows whether it needs an update. */
  redis_unknown?: boolean;
  /** An installer before 1.3.0 wrote no file for the users of Redis. Its update waits until there is one. */
  redis_users_in_memory?: boolean;
  automatic: boolean;
  reboot_needed: boolean;
  reboot_for: string[];
  restart_needed: CareService[];
  /** PostgreSQL has settings that count from its next restart. */
  settings_wait?: boolean;
  services: CareService[];
  /** `wait_seconds` is only there while a part has to wait. That is the memory, after it was freed. */
  clean: { part: CarePart; bytes: number; count: number; items: string[]; wait_seconds?: number }[];
  release: Release;
};

export type CareRun = {
  id: string;
  action: CareAction;
  running: boolean;
  /** Asked for and not begun yet. */
  waiting: boolean;
  step: string;
  failed: string;
  started_at: string | null;
  ended_at: string | null;
  scope?: string;
  databases?: boolean;
  parts?: CarePart[] | null;
  service?: string;
  version?: string;
  updated?: number;
  removed?: number;
  freed?: number;
  freed_memory?: number;
  /** What was asked for and still had to wait. */
  left_out?: CarePart[] | null;
  /** The extension of PostgreSQL that the action is about, by its name in SQL. */
  extension?: string;
  /** The project database in which it is turned on or off. */
  database?: string;
  /** The project databases that are to get `version` of it. */
  targets?: string[] | null;
  /** Those of them that keep the version they had, and why. */
  refused?: { database: string; failed: string }[] | null;
  /**
   * The work of an installation in parts: every package counts once when it is downloaded and once more when it
   * is installed. Of an update of an extension the databases count. `total` is 0 until the server knows it.
   */
  done?: number;
  total?: number;
};

export type Care = {
  available: boolean;
  /** Null until a look has come to its end once. */
  state: CareState | null;
  /** Why the newest look did not come to its end, or empty. */
  lookFailed: string;
  /** When the memory can be freed again, by the clock of this browser. Null when it need not wait. */
  memoryFrom: number | null;
  run: CareRun | null;
};

function parseRelease(release: CareState["release"] | undefined): Release {
  return {
    installed: "",
    newer: false,
    ...release,
    notes: (release?.notes ?? []).map((one) => ({
      ...one,
      summary: one.summary ?? [],
      sections: (one.sections ?? []).map(({ kind, items }) => ({ kind, items: items ?? [] })),
      cut: one.cut === true,
    })),
  };
}

/** Go writes an empty list as null, and no time as the year 1: then no look has ended yet, and nothing is known. */
function parseState(state: CareState | null | undefined): CareState | null {
  return state && Date.parse(state.at) > 0
    ? {
        ...state,
        packages: state.packages ?? [],
        held_back: state.held_back ?? [],
        reboot_for: state.reboot_for ?? [],
        restart_needed: state.restart_needed ?? [],
        services: state.services ?? [],
        clean: (state.clean ?? []).map((part) => ({ ...part, items: part.items ?? [] })),
        release: parseRelease(state.release),
      }
    : null;
}

export type CareAnswer = { care: Care } | { care: null; error: string };

const careUnavailable = "Redgres could not find out what is waiting on this server.";

export async function fetchCare(live: boolean, signal?: AbortSignal): Promise<CareAnswer> {
  const { status, body } = await apiRequest<Partial<Care> & ApiErrorBody>(`/api/v1/server/care${live ? "?live=1" : ""}`, { signal });
  if (status !== 200 || typeof body.available !== "boolean") {
    return { care: null, error: errorMessage(body, careUnavailable) };
  }
  const state = parseState(body.state);
  tellNewRelease(state?.release.newer ? (state.release.latest ?? "") : "");
  const wait = state?.clean.find(({ part }) => part === "memory")?.wait_seconds;
  return {
    care: {
      available: body.available,
      state,
      lookFailed: body.state?.failed ?? "",
      memoryFrom: wait ? Date.now() + wait * 1000 : null,
      run: body.run ?? null,
    },
  };
}

export async function fetchCareOutput(live: boolean, signal?: AbortSignal) {
  return apiRequest<{ text?: string; cut?: boolean } & ApiErrorBody>(`/api/v1/server/care/output${live ? "?live=1" : ""}`, { signal });
}

/** What each action takes beside the password. A look takes neither. */
export type CareRequest =
  | { action: "check" }
  | { action: "update"; plan: string; scope: CareScope; databases: boolean }
  | { action: "clean"; plan: string; parts: CarePart[] }
  | { action: "restart"; service: CareService }
  | { action: "reboot" }
  | { action: "upgrade"; version: string }
  // `plan` is the installation that the owner saw. The server installs exactly that, or refuses.
  | { action: "extension-install"; extension: string; plan: string }
  | { action: "extension-on" | "extension-off"; extension: string; database: string }
  | { action: "extension-load"; extension: string }
  // `version` is the one that the page showed. The server gives the databases exactly that, or refuses.
  | { action: "extension-update"; extension: string; version: string; targets: string[] };

export async function startCare({ action, ...what }: CareRequest, ownerPassword: string, csrf: string) {
  return apiRequest<{ id?: string } & ApiErrorBody>(`/api/v1/server/care/${action}`, {
    method: "POST",
    csrf,
    body: action === "check" ? undefined : JSON.stringify({ ...what, owner_password: ownerPassword }),
  });
}
