import type { Backup, BackupRun, Backups, Kept, RestoreRun } from "../../api/backups";
import { formatMinute } from "../../text/auditText";
import { displayText } from "../../text/displayText";
import { countOf } from "../../text/formatCount";
import { duration, listOf, plainSize, someOf } from "../server/words";

const dayMs = 86_400_000;

/* --------------------------------------------------------------- Times */

function iso(at: string): string {
  const time = Date.parse(at);
  return Number.isNaN(time) ? "" : new Date(time).toISOString();
}

/** "Today, 02:41 UTC", "24 Dec, 16:20 UTC", and with the year when it is not this one. In UTC, as everywhere here. */
export function moment(at: string): string {
  const day = iso(at);
  if (day === "") {
    return displayText(at);
  }
  const time = `${day.slice(11, 16)}\u00a0UTC`;
  if (day.slice(0, 10) === new Date().toISOString().slice(0, 10)) {
    return `Today, ${time}`;
  }
  if (day.slice(0, 10) === new Date(Date.now() - dayMs).toISOString().slice(0, 10)) {
    return `Yesterday, ${time}`;
  }
  return `${dayOf(at)}, ${time}`;
}

/** The same inside a sentence. */
export function momentIn(at: string): string {
  return moment(at).replace(/^(Today|Yesterday)/, (word) => word.toLowerCase());
}

/** "22 Dec", with the year when it is not this one. */
export function dayOf(at: string): string {
  const [day] = formatMinute(iso(at)).split(",");
  return day.replace(` ${new Date().getUTCFullYear()}`, "");
}

export function sinceMs(at: string): number {
  return Date.now() - Date.parse(at);
}

/* -------------------------------------------------------------- Backups */

export function contentsOf({ databases, redis }: Pick<Backup, "databases" | "redis">): string {
  const parts = [databases.length > 0 ? countOf(databases.length, "database") : "", redis ? "Redis" : ""];
  return listOf(parts.filter(Boolean)) || "Nothing that can be restored here";
}

const origins: Record<string, string> = {
  timer: "Every night",
  owner: "Made by hand",
  file: "From your computer",
  "": "Made before 1.5.0, single databases only",
};

export function originOf({ by, server, until, test }: Backup): string {
  // Who made it is not known before the test has ended.
  const origin = by === "" && test === "running" ? "" : (origins[by] ?? "");
  if (by !== "file") {
    return origin;
  }
  return `${origin}${server ? `, made on ${displayText(server)}` : ""}${until ? `. Stays until ${dayOf(until)}` : ""}`;
}

/** The databases of which this backup cannot be relied on. */
export function notRestored({ databases, missing }: Backup): string[] {
  const names = [
    ...databases.filter(({ test }) => test === "failed").map(({ name }) => name),
    ...missing.filter(({ reason }) => reason === "restore_failed").map(({ name }) => name),
  ];
  return [...new Set(names)];
}

/** The databases that should be in it and are not. */
export function leftOutOf({ missing }: Backup): Backup["missing"] {
  return missing.filter(({ reason }) => reason !== "restore_failed");
}

export function testOf(backup: Backup): { text: string; mark: "good" | "bad" | "unknown" } {
  switch (backup.test) {
    case "passed":
      return { text: "Passed", mark: "good" };
    case "failed": {
      const names = notRestored(backup);
      return { text: names.length > 0 ? `Failed for ${countOf(names.length, "database")}` : "Failed", mark: "bad" };
    }
    case "running":
      return { text: "Running", mark: "unknown" };
    default:
      return { text: "Not tested", mark: "unknown" };
  }
}

/** Whether it is known what is in it. The one that is being tested still belongs to root. */
export function isKnown({ databases, redis, test }: Backup): boolean {
  return test !== "running" || databases.length > 0 || redis !== null;
}

/** The newest that this server made. */
export function lastOwn(backups: Backup[]): Backup | undefined {
  return backups.find(({ by }) => by !== "file");
}

/** When the newest backup was made, if somebody took it away today. Empty otherwise. */
export function takenToday({ backups, downloaded }: Backups): string {
  const last = lastOwn(backups);
  const today = iso(downloaded?.at ?? "").slice(0, 10) === new Date().toISOString().slice(0, 10);
  return last && today && downloaded?.backup_id === last.id ? last.made_at : "";
}

/** They run every night, so a healthy server never gets this far. */
export const staleAfter = 36 * 3_600_000;

export function isStale({ made_at }: Backup): boolean {
  return sinceMs(made_at) > staleAfter;
}

/** The newest good one before this that holds the database. */
export function lastGoodOf(name: string, backups: Backup[], before: Backup): Backup | undefined {
  return backups
    .slice(backups.indexOf(before) + 1)
    .find(({ by, databases }) => by !== "file" && databases.some((database) => database.name === name && database.test === "passed"));
}

const missingReasons: Record<string, string> = {
  no_connections: "it accepts no connections",
  interrupted_drop: "deleting it was interrupted",
  dump_failed: "it could not be saved",
};

export function whyMissing(reason: string): string {
  return missingReasons[reason] ?? "it could not be saved";
}

/** "a", "a and b", "a, b, c and 4 more", as text that cannot hide what it says. */
export function namesOf(names: string[]): string {
  return someOf(names.map(displayText));
}

/** "9 GB are needed, 1 GB is free." */
export function roomText(need: number, free: number): string {
  const amount = (bytes: number) => {
    const text = plainSize(bytes);
    return `${text} ${text.startsWith("1\u00a0") ? "is" : "are"}`;
  };
  return `${amount(need)} needed, ${amount(free)} free.`;
}

/* ------------------------------------------------------- A backup that runs */

function counted(sentence: string, { done, total }: Pick<BackupRun, "done" | "total">): string {
  return total > 0 ? `${sentence}, ${done} of ${total}.` : `${sentence}.`;
}

/** `there` is the backup itself, as soon as it can be used. */
export function backupStep(run: BackupRun, there: Backup | undefined): string {
  switch (run.step) {
    case "preparing":
      return "Looking at what has to be saved.";
    case "databases":
      return counted("Saving the databases", run);
    case "redis":
      return "Saving Redis.";
    case "records":
      return "Saving the records of Redgres.";
    case "testing":
      return `${counted("Testing that it can be restored", run)}${there?.file_bytes ? " You can download it already." : ""}`;
    case "copying":
      return "Copying it off this server.";
    case "removing":
      return "Removing the oldest backup.";
    default:
      return run.running ? "Waiting until the server is done with something else." : "The server begins within some seconds.";
  }
}

/** Where to go for a problem. */
export type Way = "room" | "updates" | "logs";
export type Reason = { text: string; way?: Way };

export function backupReason({ failed, need_bytes, free_bytes }: BackupRun): Reason {
  switch (failed) {
    case "disk_full":
      return { text: `The disk is full${need_bytes > 0 ? `: ${roomText(need_bytes, free_bytes)}` : "."}`, way: "room" };
    case "not_supported":
      return { text: "There is no PostgreSQL or Redis on this server that Redgres can save.", way: "logs" };
    case "postgres_unavailable":
      return { text: "PostgreSQL did not answer.", way: "logs" };
    case "postgres_backup_failed":
      return { text: "PostgreSQL could not be saved.", way: "logs" };
    case "redis_unavailable":
      return { text: "Redis did not answer.", way: "logs" };
    case "redis_backup_failed":
      return { text: "Redis could not be saved.", way: "logs" };
    case "sqlite_backup_failed":
      return { text: "The records of Redgres could not be saved.", way: "logs" };
    case "storage_failed":
      return { text: "It could not be written to the disk.", way: "logs" };
    case "restore_test_failed":
      return { text: "It could not be restored as a test.", way: "logs" };
    case "timed_out":
      return { text: "It took too long.", way: "logs" };
    case "interrupted":
      return { text: "It was cut off, for example by a restart of the server." };
    case "not_started":
      return { text: "The server did not begin.", way: "logs" };
    default:
      return { text: "The logs say why.", way: "logs" };
  }
}

export type BackupEnd = {
  /** `partly` is there and lacks something, `stopped` was the wish of the owner. */
  kind: "done" | "partly" | "stopped" | "failed";
  title: string;
  reason?: Reason;
};

/** How a backup ended, and what that means for the owner. */
export function backupEnd(run: BackupRun, backups: Backup[]): BackupEnd {
  const made = backups.find(({ id }) => id === run.backup_id);
  switch (run.failed) {
    case "":
      return { kind: "done", title: made?.test === "passed" ? "The backup is done and passed its test." : "The backup is done." };
    case "off_host_failed":
      return { kind: "partly", title: "The backup is done, but it was not copied off this server.", reason: { text: "Your own command for the copy did not work.", way: "logs" } };
    case "retention_failed":
      return { kind: "partly", title: "The backup is done, but older ones could not be removed.", reason: { text: "They take up space until that works.", way: "logs" } };
    case "cancelled":
      return made
        ? { kind: "stopped", title: "The backup was stopped during its test. It is in the list, but nobody knows whether it can be restored." }
        : { kind: "stopped", title: "The backup was stopped. Nothing was kept of it." };
  }
  const without = made ? leftOutOf(made) : [];
  if (without.length > 0) {
    return {
      kind: "partly",
      title: `The backup is done, but without ${namesOf(without.map(({ name }) => name))}.`,
      reason: { text: without.length === 1 ? sentence(whyMissing(without[0].reason)) : "They could not be saved.", way: "logs" },
    };
  }
  const bad = made ? notRestored(made) : [];
  if (made && bad.length > 0 && bad.length < made.databases.length) {
    return {
      kind: "partly",
      title: `The backup is done, but the restore test failed for ${namesOf(bad)}.`,
      reason: { text: `Do not rely on this backup of ${bad.length === 1 ? "it" : "them"}.`, way: "logs" },
    };
  }
  const older = backups.some(({ id, by }) => id !== run.backup_id && by !== "file");
  return {
    kind: "failed",
    title: `The backup did not work${older ? ", and the older ones are still there" : ""}.`,
    reason: backupReason(run),
  };
}

function sentence(text: string): string {
  return `${text.charAt(0).toUpperCase()}${text.slice(1)}.`;
}

/* ------------------------------------------------------ A restore that runs */

type Refused = { detail?: string; need_bytes?: number; free_bytes?: number };

/** Why a restore cannot be done or did not work, by the codes of the contract. */
export function restoreReason(code: string, { detail = "", need_bytes = 0, free_bytes = 0 }: Refused = {}): Reason {
  const named = detail ? ` ${displayText(detail)}` : "";
  switch (code) {
    case "busy":
      return { text: "A backup or an update did not end in time. Try it again." };
    case "no_space":
      return { text: `There is not enough room${need_bytes > 0 ? `: ${roomText(need_bytes, free_bytes)}` : "."}`, way: "room" };
    case "postgres_too_old":
      return { text: "PostgreSQL has to be updated first.", way: "updates" };
    case "redis_too_old":
      return { text: "Redis has to be updated first.", way: "updates" };
    case "backup_missing":
      return { text: "This backup is gone. Choose another one." };
    case "backup_damaged":
      return { text: "This backup is damaged. Choose another one." };
    case "not_allowed":
      return { text: "This database was not made with Redgres, so Redgres does not restore it." };
    case "old_backup":
      return { text: "This backup is from before 1.5.0. It can only restore databases that still exist." };
    case "name_taken":
      return { text: "There is a database with this name again." };
    case "too_many_kept":
      return { text: "Three databases of earlier restores are still there. Delete one of them first." };
    case "extension_missing":
      return { text: `It needs the extension${named}, which is not installed on this server.` };
    case "dump_refused":
      return { text: `The backup holds something that a project cannot have${named ? `:${named}` : ""}.` };
    case "rows_differ":
      return { text: "The restored tables did not have the rows of the backup." };
    case "redis_failed":
      return { text: "Redis did not take the data.", way: "logs" };
    case "redis_memory":
      return { text: "The backup is larger than what Redis may hold on this server." };
    case "kept_missing":
      return { text: "It is gone already." };
    case "postgres_unavailable":
      return { text: "PostgreSQL did not answer.", way: "logs" };
    case "interrupted":
      return { text: "It was cut off, for example by a restart of the server." };
    case "not_started":
      return { text: "The server did not begin.", way: "logs" };
    default:
      return { text: "The logs say why.", way: "logs" };
  }
}

/** The project a run is about, as text. */
export function subjectOf({ what, database, name }: Pick<RestoreRun, "what" | "database" | "name">): string {
  return what === "redis" ? "Redis" : displayText(database || name);
}

export function restoreTitle(run: RestoreRun): string {
  if (run.action === "delete") {
    return run.what === "redis" ? "Deleting the kept Redis data" : "Deleting the kept database";
  }
  return `${run.action === "exchange" ? "Exchanging" : "Restoring"} ${subjectOf(run)}`;
}

export function restoreStep(run: RestoreRun, backup: BackupRun | null): string {
  switch (run.step) {
    case "checking":
      return "Checking the backup.";
    case "restoring":
      return run.way === "back" ? "Putting the data back." : "Putting the data back beside the present database. Your application goes on.";
    case "counting":
      return "Counting the rows.";
    case "exchanging":
      return "Exchanging the databases. Your application is away for some seconds.";
    case "redis":
      return "Exchanging the data. Redis is away for some seconds.";
    case "cleaning":
      return "Cleaning up.";
    default:
      return backup?.running
        ? "It begins when the backup is done."
        : run.running
          ? "Waiting until the server is done with something else."
          : "The server begins within some seconds.";
  }
}

/* ---------------------------------------------------------------- Names */

/** How many bytes PostgreSQL keeps of a name. */
const longestName = 63;

/**
 * The name that the server gives a copy ("from") or the database from before ("before"), so that
 * the owner reads it before he decides. `taken` are the names that are in use.
 */
export function freeName(base: string, word: "from" | "before", at: string, taken: readonly string[]): string {
  const end = `_${word}_${iso(at).slice(0, 10).replaceAll("-", "")}`;
  for (let n = 1; ; n += 1) {
    const tail = n > 1 ? `${end}_${n}` : end;
    const letters = [...base];
    while (new TextEncoder().encode(letters.join("") + tail).length > longestName) {
      letters.pop();
    }
    const name = letters.join("") + tail;
    if (!taken.includes(name)) {
      return name;
    }
  }
}

/** What stands beside a kept database in the list of databases. */
export function keptWords({ state }: Pick<Kept, "state">): string {
  return state === "before" ? "kept from before the restore" : "copy from a backup";
}

/* ------------------------------------------------------------- Warnings */

export type Warning = Reason & { id: string; database?: string };

/**
 * What the owner has to know, the most serious first. The page shows one. What just happened is
 * told by its own panel.
 */
export function warningOf({ backup, backups, postgres }: Backups, told: boolean): Warning | null {
  const last = lastOwn(backups);
  const running = backup !== null && (backup.running || backup.waiting);
  if (backup && !running && !told) {
    const end = backupEnd(backup, backups);
    if (end.kind === "failed") {
      const { text, way } = end.reason ?? { text: "" };
      return { id: "failed", text: `The last backup did not work. ${text}${last ? " The older ones are still there." : ""}`, way };
    }
  }
  if (last && !running && !told) {
    const without = leftOutOf(last);
    if (without.length > 0) {
      const names = without.map(({ name }) => name);
      const good = names.length === 1 ? lastGoodOf(names[0], backups, last) : undefined;
      const why = names.length === 1 ? `: ${whyMissing(without[0].reason)}` : "";
      const instead = names.length > 1 ? "" : good ? ` Its last good backup is from ${momentIn(good.made_at)}.` : " There is no good backup of it.";
      return { id: "without", text: `The last backup is without ${namesOf(names)}${why}.${instead}`, way: "logs" };
    }
  }
  if (last && !running && isStale(last)) {
    return { id: "stale", text: `There is no backup from the last ${duration(sinceMs(last.made_at))}.` };
  }
  if (last && !told) {
    const bad = notRestored(last);
    if (bad.length > 0) {
      return {
        id: "test",
        text: `The restore test failed for ${namesOf(bad)}. Do not rely on this backup of ${bad.length === 1 ? "it" : "them"}.`,
        way: "logs",
      };
    }
  }
  if (!postgres.ready && postgres.needed) {
    return {
      id: "postgres",
      text: `PostgreSQL${postgres.version ? ` ${displayText(postgres.version)}` : ""} cannot restore safely. Update it to ${displayText(postgres.needed)} now, so that it is ready when you need it.`,
      way: "updates",
    };
  }
  return null;
}
