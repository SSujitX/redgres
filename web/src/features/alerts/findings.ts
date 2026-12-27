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

function backup({ reason, at, count = 0 }: Params, now: number): string {
  if (reason === "none") {
    return "There is no backup yet.";
  }
  if (reason === "late" && at) {
    return `There has been no backup for ${duration(now - Date.parse(at))}.`;
  }
  return reason === "incomplete" ? `The last backup has no good copy of ${countOf(count, "database")}.` : "The last backup did not work.";
}

function certificate({ at, count = 0 }: Params, now: number): string {
  return at && Date.parse(at) <= now
    ? "The certificate of the databases has run out. Programs that check it refuse to connect."
    : `The certificate of the databases runs out in ${countOf(count, "day")} and was not renewed. Programs that check it then refuse to connect.`;
}

function updates({ count = 0, security = 0 }: Params): string {
  const waiting = `${count === 1 ? "has" : "have"} been waiting for more than two weeks`;
  if (count === 1) {
    return `${countOf(1, security > 0 ? "security update" : "update")} ${waiting}.`;
  }
  return `${countOf(count, "update")} ${waiting}${security > 0 ? `, ${security} of them for security` : ""}.`;
}

function newAddress({ address = "", count = 1 }: Params): string {
  const others = count > 1 ? ` and ${countOf(count - 1, "other address", "other addresses")}` : "";
  return `Somebody signed in to the console from ${displayText(address)}${others}, which ${count > 1 ? "were" : "was"} not seen in the last 90 days.`;
}

/**
 * The sentences of `internal/watch/words.go`, which the messages use. `internal/watch/testdata/sentences.json` holds
 * both to each other.
 */
const sentences: Record<string, string | ((params: Params, now: number) => string)> = {
  records_down: "Redgres cannot read its own records, so nobody can sign in to the console.",
  postgres_down: "PostgreSQL does not answer, so no website can reach its database.",
  pgbouncer_down: "PgBouncer does not answer, so applications with a pooled connection cannot reach their databases.",
  redis_down: "Redis does not answer, so caches, sessions and queues do not work.",
  disk_databases: disk,
  disk_backups: disk,
  disk_system: disk,
  redis_save: "Redis could not save its data to the disk. Until that works, it can refuse to store anything new.",
  redis_full: ({ percent = 0 }) => `Redis is ${percent}% full. When it is full, it refuses to store more.`,
  connections: ({ used = 0, most = 0 }) =>
    `${used} of ${most} connections of PostgreSQL are in use. When all are taken, websites get an error.`,
  memory:
    "The memory has been almost full for ten minutes. When it is used up, Linux ends a program, and often that is PostgreSQL.",
  backup,
  copy: ({ reason }) =>
    reason === "failed"
      ? "The last copy of the backups to a place outside of this server did not work."
      : "The newest backups have no copy outside of this server.",
  certificate,
  restart: "Updates are installed that work only after a restart of the server.",
  updates,
  pgadmin_down: "pgAdmin does not answer. The databases are not affected.",
  redis_insight_down: "Redis Insight does not answer. Redis itself is not affected.",
  messages: ({ ways = [] }) =>
    ways.length === 1 && ways[0] === "life"
      ? "The watch service does not get the sign of life."
      : "Messages about this server do not arrive everywhere.",
  sign_ins_refused: ({ count = 0 }) => `${count} sign-ins to the console were refused within one hour.`,
  new_address: newAddress,
};

export function sentenceOf({ id, params }: Pick<Finding, "id" | "params">, now: number): string {
  const sentence = Object.hasOwn(sentences, id) ? sentences[id] : "Something needs a look.";
  return typeof sentence === "string" ? sentence : sentence(params, now);
}

/** The page that helps, with its name in the menu. */
export type Place = { label: string; to: { page: SectionId } | PagePart };

const restart: Place = { label: "Updates and clean-up", to: { page: "updates", part: "restart" } };
const clean: Place = { label: "Updates and clean-up", to: { page: "updates", part: "clean" } };

const places: Record<string, Place> = {
  records_down: { label: "Logs", to: { page: "logs" } },
  postgres_down: restart,
  pgbouncer_down: restart,
  redis_down: restart,
  disk_databases: clean,
  disk_backups: clean,
  disk_system: clean,
  redis_save: { label: "Logs", to: { page: "logs" } },
  redis_full: { label: "Keys", to: { page: "redis-keys" } },
  connections: { label: "Security overview", to: { page: "postgres-security" } },
  memory: { label: "Live stats", to: { page: "stats" } },
  backup: { label: "Backup and restore", to: { page: "backups" } },
  copy: { label: "Backup and restore", to: { page: "backups" } },
  certificate: { label: "Domain & Network", to: { page: "domain" } },
  restart,
  updates: { label: "Updates and clean-up", to: { page: "updates" } },
  pgadmin_down: restart,
  redis_insight_down: restart,
  messages: { label: "Settings", to: { page: "settings", part: "alerts" } },
  sign_ins_refused: { label: "Audit", to: { page: "audit" } },
  new_address: { label: "Settings", to: { page: "settings", part: "account" } },
};

export function placeOf(id: string): Place | null {
  return Object.hasOwn(places, id) ? places[id] : null;
}
