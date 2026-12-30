import type { Finding } from "../../api/status";
import type { PagePart, SectionId } from "../../nav";
import { displayText } from "../../text/displayText";
import { formatSize } from "../../text/formatBytes";
import { countOf } from "../../text/formatCount";
import { duration } from "../server/words";

type Params = Finding["params"];

function disk({ percent = 0, bytes = 0, holds = [] }: Params): string {
  const databases = holds.includes("databases");
  const which = databases
    ? `the disk with the databases${holds.includes("backups") ? " and the backups" : ""}`
    : holds.includes("backups")
      ? "the disk with the backups"
      : "the disk of the system";
  const what = databases
    ? "PostgreSQL stops when its disk is full."
    : holds.includes("backups")
      ? "When it is full, no new backup can be made."
      : "When it is full, programs on the server fail.";
  return `${percent < 1 ? "Less than 1%" : `Only ${percent}%`} of ${which} is free, ${formatSize(bytes)}. ${what}`;
}

const lackOf: Record<string, string> = { redis: "Redis", records: "the records of Redgres" };

function lacking({ count = 0, holds = [] }: Params): string {
  const lacks = [...(count > 0 ? [countOf(count, "database")] : []), ...holds.map((one) => lackOf[one] ?? "another part")];
  return lacks.length < 2 ? lacks.join("") : `${lacks.slice(0, -1).join(", ")} and ${lacks.at(-1)}`;
}

function backup(params: Params, now: number): string {
  const { reason, at } = params;
  if (reason === "none") {
    return "There is no backup yet.";
  }
  if (reason === "late" && at) {
    return `There has been no backup for ${duration(now - Date.parse(at))}.`;
  }
  if (reason === "incomplete") {
    return `The last backup has no good copy of ${lacking(params)}.`;
  }
  if (reason === "test_failed") {
    return "The last restore test of a backup failed.";
  }
  return reason === "untested"
    ? "The last backup was not tested, because the server had too little room or memory for the test."
    : "The last backup did not work.";
}

const postgresKeepsOut = "PostgreSQL does not let Redgres in. Applications with a pooled connection may get an error too.";
const pgBouncerKeepsOut = "PgBouncer does not let Redgres in. Applications with a pooled connection may get an error too.";
const redisKeepsOut = "Redis does not let Redgres in, so the console cannot manage it. Applications have their own users and may still work.";

/** Another program has the port of a service, which then cannot start. */
const taken = (service: string, account: string, then: string) =>
  `Another program of this server has the port of ${service}. It runs as the account ${displayText(account)}. Until it is gone, ${then}.`;

/** It runs, and lets nobody in or not the console. */
const postgresRefuses: Record<string, string> = {
  too_many_connections: "All connections of PostgreSQL are in use, so websites get an error.",
  locks_full: "PostgreSQL has no room for locks left, so websites get errors.",
  starting: "PostgreSQL is starting or stopping. Until that is over, no website can reach its database.",
  auth_failed: postgresKeepsOut,
  permission_denied: postgresKeepsOut,
  wrong_version: "Another version of PostgreSQL runs than Redgres expects, so Redgres does not use it.",
};

const pgBouncerRefuses: Record<string, string> = {
  too_many_connections: "All connections of PgBouncer are in use, so applications with a pooled connection get an error.",
  auth_failed: pgBouncerKeepsOut,
  permission_denied: pgBouncerKeepsOut,
};

const redisRefuses: Record<string, string> = {
  too_many_connections: "All connections of Redis are in use, so a website that opens a new one gets an error.",
  busy: "Redis is busy with the script of one application. Until that is over, caches, sessions and queues do not work.",
  starting: "Redis is starting and reads its data. Until that is over, caches, sessions and queues do not work.",
  auth_failed: redisKeepsOut,
  permission_denied: redisKeepsOut,
  wrong_version: "Another version of Redis runs than Redgres expects, so Redgres does not use it.",
};

/** The sentence for a service that is down. A page that stays open while the server is updated can get a reason that it does not know. */
function down(service: string, reason: string, refuses: Record<string, string>, silent: string): string {
  if (Object.hasOwn(refuses, reason)) {
    return refuses[reason];
  }
  return reason === "" || Object.hasOwn(refusalPlaces, reason) ? silent : `${service} does not work as it should. Load this page again to see why.`;
}

const wrongCertificate: Record<string, string> = {
  other: "The databases show a certificate that is not made for your domain. Programs that check it cannot connect.",
  no_tls: "The databases do not encrypt connections. Programs that ask for encryption cannot connect.",
};

function certificate({ reason = "", at, count = 0 }: Params, now: number): string {
  if (wrongCertificate[reason]) {
    return wrongCertificate[reason];
  }
  return at && Date.parse(at) <= now
    ? "The certificate of the databases has run out. Programs that check it refuse to connect."
    : `The certificate of the databases runs out in ${countOf(count, "day")}, and no newer one is in use. Programs that check it then refuse to connect.`;
}

function updates({ count = 0, security = 0 }: Params): string {
  if (count === 1) {
    return `${countOf(1, security > 0 ? "security update" : "update")} is waiting.`;
  }
  return `${countOf(count, "update")} are waiting${security > 0 ? `, ${security} of them for security` : ""}.`;
}

function newAddress({ address = "", count = 1, days = 90 }: Params): string {
  const others = count > 1 ? ` and ${countOf(count - 1, "other address", "other addresses")}` : "";
  return `Somebody signed in to the console from ${displayText(address)}${others}, which ${count > 1 ? "were" : "was"} not seen in the last ${countOf(days, "day")}.`;
}

const copies: Record<string, string> = {
  failed: "The last copy of the backups to a place outside of this server did not work.",
  none: "No copies of the backups leave this server by themselves, and none was downloaded for a week or more. If the server is lost, the newest backups are lost with it.",
};

/**
 * The sentences of `internal/watch/words.go`, which the messages use. `internal/watch/testdata/sentences.json` holds
 * both to each other.
 */
const sentences: Record<string, string | ((params: Params, now: number) => string)> = {
  records_down: "Redgres cannot read its own records, so nobody can sign in to the console.",
  postgres_down: ({ reason = "", account = "" }) =>
    reason === "other_program"
      ? taken("PostgreSQL", account, "no website can reach its database")
      : down("PostgreSQL", reason, postgresRefuses, "PostgreSQL does not answer, so no website can reach its database."),
  pgbouncer_down: ({ reason = "", account = "" }) =>
    reason === "other_program"
      ? taken("PgBouncer", account, "applications with a pooled connection cannot reach their databases")
      : down("PgBouncer", reason, pgBouncerRefuses, "PgBouncer does not answer, so applications with a pooled connection cannot reach their databases."),
  redis_down: ({ reason = "", account = "" }) =>
    reason === "other_program"
      ? taken("Redis", account, "caches, sessions and queues do not work")
      : down("Redis", reason, redisRefuses, "Redis does not answer, so caches, sessions and queues do not work."),
  disk_databases: disk,
  disk_backups: disk,
  disk_system: disk,
  redis_save: "Redis could not save its data to the disk. Until that works, it can refuse to store anything new.",
  redis_full: ({ percent = 0 }) => `Redis is ${percent}% full. When it is full, it refuses to store more.`,
  connections: ({ used = 0, most = 0 }) => `${used} of ${most} connections of PostgreSQL are in use. When all are taken, websites get an error.`,
  locks: ({ percent = 0 }) => `The room for locks in PostgreSQL is ${percent}% used. All databases share it. When it is used up, every website gets errors.`,
  memory: "The memory has been almost full for ten minutes. When it is used up, Linux ends a program, and often that is PostgreSQL.",
  backup,
  copy: ({ reason = "" }) => copies[reason] ?? "The newest backups have no copy outside of this server.",
  certificate,
  domain_token: "Cloudflare does not take the token any more, so the certificate of the databases will not be renewed.",
  console_open: "Everybody can reach the sign-in page of the console. No other sign-in is in front of it.",
  restart: "Updates are installed that work only after a restart of the server.",
  updates,
  pgadmin_down: "pgAdmin does not answer. The databases are not affected.",
  redis_insight_down: "Redis Insight does not answer. Redis itself is not affected.",
  messages: ({ ways = [], reason }) =>
    reason === "settings"
      ? "The file with the settings of the alerts is damaged, so nobody is told anything."
      : ways.length === 1 && ways[0] === "life"
        ? "The watch service does not get the sign of life."
        : "Messages about this server do not arrive everywhere.",
  password_known: "Somebody typed your right password and did not get past the code.",
  sign_ins_refused: ({ count = 0 }) => `${count} sign-ins to the console were refused within one hour.`,
  backup_outside: ({ count = 0 }) => `${countOf(count, "database")} that somebody made by hand ${count === 1 ? "is" : "are"} not in the file for a new server.`,
  new_address: newAddress,
};

export function sentenceOf({ id, params }: Pick<Finding, "id" | "params">, now: number): string {
  const sentence = Object.hasOwn(sentences, id) ? sentences[id] : "Something needs a look.";
  return typeof sentence === "string" ? sentence : sentence(params, now);
}

/** Who holds the most locks. Only the console says it: a message names no database (ADR-031). */
export function holderOf({ id, params: { database = "", user = "" } }: Pick<Finding, "id" | "params">): string {
  return id === "locks" && database !== "" && user !== "" ? `The user ${displayText(user)} holds the most, in ${displayText(database)}.` : "";
}

/** The page that helps, with its name in the menu. */
export type Place = { label: string; to: { page: SectionId } | PagePart };

const restart: Place = { label: "Updates and clean-up", to: { page: "updates", part: "restart" } };
const clean: Place = { label: "Updates and clean-up", to: { page: "updates", part: "clean" } };

const backups: Place = { label: "Backup and restore", to: { page: "backups" } };
const domain: Place = { label: "Domain & Network", to: { page: "domain" } };
const logs: Place = { label: "Logs", to: { page: "logs" } };
const activity: Place = { label: "Activity", to: { page: "postgres-activity" } };

/** By the reason why a service is down. A restart helps only where nobody answers. */
const refusalPlaces: Record<string, Place> = {
  unreachable: restart,
  too_many_connections: activity,
  locks_full: activity,
  starting: logs,
  auth_failed: logs,
  permission_denied: logs,
  wrong_version: logs,
  busy: { label: "Documentation", to: { page: "docs" } },
  other_program: { label: "Documentation", to: { page: "docs" } },
};
const service = ({ reason = "unreachable" }: Params) => (Object.hasOwn(refusalPlaces, reason) ? refusalPlaces[reason] : logs);

const places: Record<string, Place | ((params: Params) => Place)> = {
  records_down: logs,
  postgres_down: service,
  pgbouncer_down: service,
  // The page Activity is that of PostgreSQL. A restart closes the connections of Redis.
  redis_down: (params) => (params.reason === "too_many_connections" ? restart : service(params)),
  disk_databases: clean,
  disk_backups: clean,
  disk_system: clean,
  redis_save: logs,
  redis_full: { label: "Keys", to: { page: "redis-keys" } },
  connections: activity,
  locks: activity,
  memory: { label: "Live stats", to: { page: "stats" } },
  backup: backups,
  backup_outside: backups,
  copy: backups,
  certificate: domain,
  domain_token: domain,
  console_open: domain,
  restart,
  updates: { label: "Updates and clean-up", to: { page: "updates" } },
  pgadmin_down: logs,
  redis_insight_down: logs,
  messages: { label: "Settings", to: { page: "settings", part: "alerts" } },
  password_known: { label: "Settings", to: { page: "settings", part: "account" } },
  sign_ins_refused: { label: "Audit", to: { page: "audit" } },
  new_address: { label: "Settings", to: { page: "settings", part: "account" } },
};

export function placeOf({ id, params }: Pick<Finding, "id" | "params">): Place | null {
  const place = Object.hasOwn(places, id) ? places[id] : null;
  return typeof place === "function" ? place(params) : place;
}
