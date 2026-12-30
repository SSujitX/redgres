import type { Backup, BackupRun, Backups, Gap, Kept, Left, MissingPart, RestoredDatabase, RestoreRun } from "../../api/backups";
import { formatMinute } from "../../text/auditText";
import { displayText } from "../../text/displayText";
import { countOf } from "../../text/formatCount";
import { duration, listOf, plainSize, sinceThen } from "../server/words";

const dayMs = 86_400_000;

/** A sentence. The names of databases in it are apart, because they wrap where a name may. */
export type Phrase = string | readonly (string | readonly string[])[];

/* --------------------------------------------------------------- Times */

function iso(at: string, ahead = 0): string {
  const time = Date.parse(at) + ahead * 60_000;
  return Number.isNaN(time) ? "" : new Date(time).toISOString();
}

/** "02:41 UTC" */
export function utcTime(at: string): string {
  return `${iso(at).slice(11, 16)}\u00a0UTC`;
}

/**
 * "Today, 02:41 UTC", "24 Dec, 16:20 UTC", and with the year when it is not this one. In UTC, as everywhere here. With
 * `ahead`, the minutes that a clock is ahead of it, this is what that clock shows, without "UTC".
 */
export function moment(at: string, ahead = 0): string {
  const day = iso(at, ahead);
  if (day === "") {
    return displayText(at);
  }
  const time = ahead === 0 ? utcTime(at) : day.slice(11, 16);
  const near = ["Yesterday", "Today", "Tomorrow"].find(
    (_, index) => day.slice(0, 10) === new Date(Date.now() + ahead * 60_000 + (index - 1) * dayMs).toISOString().slice(0, 10),
  );
  return `${near ?? dayOf(day)}, ${time}`;
}

/** The same inside a sentence. */
export function momentIn(at: string, ahead = 0): string {
  return moment(at, ahead).replace(/^(Yesterday|Today|Tomorrow)/, (word) => word.toLowerCase());
}

/** "22 Dec", with the year when it is not this one. */
export function dayOf(at: string): string {
  const [day] = formatMinute(iso(at)).split(",");
  return day.replace(` ${new Date().getUTCFullYear()}`, "");
}

export function sinceMs(at: string): number {
  return Date.now() - Date.parse(at);
}

/** A file can say any date. The clocks of two computers are never an hour apart. */
export function isToCome(at: string): boolean {
  return sinceMs(at) < -3_600_000;
}

/* -------------------------------------------------------------- Backups */

export function contentsOf({ databases, redis }: Pick<Backup, "databases" | "redis">): string {
  const parts = [databases.length > 0 ? countOf(databases.length, "database") : "", redis ? "Redis" : ""];
  return listOf(parts.filter(Boolean)) || "Nothing that can be restored here";
}

const origins: Record<string, string> = {
  timer: "Automatic",
  owner: "Made by hand",
  file: "From your computer",
  "": "Made before 1.4.0, single databases only",
};

export function originOf({ by, server, until, test }: Backup): Phrase {
  // Who made it is not known before the test has ended.
  const origin = by === "" && test === "running" ? "" : (origins[by] ?? "");
  if (by !== "file") {
    return origin;
  }
  const stays = until ? `. Stays until ${dayOf(until)}` : "";
  return server ? [`${origin}, made on `, [server], stays] : `${origin}${stays}`;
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

const partNames: Record<string, string> = { redis: "Redis", records: "the records of Redgres" };

/** The parts beside the databases that it is without, such as "Redis and the records of Redgres". */
function partsLeftOut(gaps: readonly Gap[]): string {
  return listOf(gaps.map(({ part }) => partNames[part] ?? "").filter(Boolean));
}

/** Everything that should be in it and is not, to stand behind "without". Empty when it is whole. */
export function lacksOf(backup: Backup): Phrase {
  const names = leftOutOf(backup).map(({ name }) => name);
  const parts = partsLeftOut(backup.without);
  return names.length === 0 ? parts : parts === "" ? [names] : [names, `, and without ${parts}`];
}

/** Why Redis or the records are not in a backup, inside a sentence. */
export function whyWithout({ part, reason }: Gap): string {
  if (reason === "disk_full") {
    return "there was not enough room";
  }
  if (part === "records") {
    return "they could not be read";
  }
  return reason === "redis_unavailable" ? "it did not run or did not answer" : "it could not be saved";
}

/** Its data did not load in the test. Of the databases `test` says that itself. */
function isRedisBad({ untested }: Backup): boolean {
  return untested.some(({ part, reason }) => part === "redis" && reason === "restore_failed");
}

/** One backup of a day is tested, and this is another one of that day. */
export function isTestedLater({ test, untested }: Backup): boolean {
  return test === "not_tested" && untested.some(({ part, reason }) => part === "databases" && reason === "once_a_day");
}

/** Which databases nobody tried, although the test ran. */
export function untriedOf({ untested }: Backup): string[] {
  return untested.flatMap(({ part, name = "", reason }) => (part === "database" && reason === "no_room" ? [name] : []));
}

/** Why something was not tested, when the owner can do something about it. */
export function whyUntested({ test, untested }: Backup): string {
  if (test === "running" || test === "failed") {
    return "";
  }
  if (untested.some(({ reason }) => reason === "no_room")) {
    return "Not enough room for the test";
  }
  return untested.some(({ part, reason }) => part === "redis" && reason === "no_memory") ? "Not enough memory to test Redis" : "";
}

/** The mark of a good test is for a test on this server. What a file says about itself nobody has checked. */
export function testOf(backup: Backup): { text: string; mark: "good" | "bad" | "unknown" } {
  const bad = [backup.test === "failed" ? notRestored(backup).length : 0].filter(Boolean).map((n) => countOf(n, "database"));
  if (isRedisBad(backup)) {
    bad.push("Redis");
  }
  if (backup.test === "failed" || bad.length > 0) {
    return { text: bad.length > 0 ? `Failed for ${listOf(bad)}` : "Failed", mark: "bad" };
  }
  switch (backup.test) {
    case "passed": {
      const untried = untriedOf(backup).length;
      if (untried > 0) {
        return { text: `Passed for ${backup.databases.length - untried} of ${backup.databases.length}`, mark: "unknown" };
      }
      return backup.by === "file" ? { text: "Passed, says the file", mark: "unknown" } : { text: "Passed", mark: "good" };
    }
    case "running":
      return { text: "Running", mark: "unknown" };
    default:
      return { text: "Not tested", mark: "unknown" };
  }
}

/** What the test said about Redis in it. */
export function testOfRedis(backup: Backup): Backup["test"] {
  if (backup.test === "running") {
    return "running";
  }
  return isRedisBad(backup) ? "failed" : backup.redis === null || backup.untested.some(({ part }) => part === "redis") ? "not_tested" : "passed";
}

/** Whether it is known what is in it. The one that is being tested still belongs to root. */
export function isKnown({ databases, redis, test }: Backup): boolean {
  return test !== "running" || databases.length > 0 || redis !== null;
}

/** "Today, 02:41 UTC, 11 hours ago", and what has to be known before it is chosen. */
export function choiceOf({ made_at, by, server }: Backup, test: Backup["test"]): string {
  const from = by !== "file" ? "" : server ? `from a file of ${displayText(server)}` : "from a file";
  const note = test === "failed" ? "test failed" : test === "passed" ? "" : "not tested";
  return [moment(made_at), isToCome(made_at) ? "" : sinceThen(made_at), from, note].filter(Boolean).join(", ");
}

/** The newest that this server made. */
export function lastOwn(backups: Backup[]): Backup | undefined {
  return backups.find(({ by }) => by !== "file");
}

/** The newest of them that is through. Nobody knows yet what is in one that is being tested, and no deletion goes by it. */
export function lastThrough(backups: Backup[]): Backup | undefined {
  return backups.find(({ by, test }) => by !== "file" && test !== "running");
}

/** The newest that the test is about: one a day is tested, and the others wait for no test of their own. */
export function lastTested(backups: Backup[]): Backup | undefined {
  const last = lastOwn(backups);
  return last && isTestedLater(last) ? (backups.find((one) => one.by !== "file" && !isTestedLater(one)) ?? last) : last;
}

/** The databases that the newest backup has for root only, because nobody made them with Redgres. */
export function outsideOf(backups: Backup[]): string[] {
  return (
    lastThrough(backups)
      ?.outside.filter(({ kind }) => kind === "database")
      .map(({ name }) => name) ?? []
  );
}

/** The backup that the deletion of a database asks for, if somebody took it away and its file has this database. */
export function takenWith(database: string, { backups, downloaded, drop_backup_id: asked }: Backups): Backup | undefined {
  const last = backups.find(({ id }) => id === asked) ?? lastThrough(backups);
  return last?.id === downloaded?.backup_id && last?.databases.some(({ name }) => name === database) ? last : undefined;
}

/** Not managed by Redgres at the time: the backup has it for root only, and neither a restore nor a download knows it. */
export function isForeign(database: string, backups: Backup[]): boolean {
  return outsideOf(backups).includes(database);
}

/** The one that Copy now sends, and no older one. */
export function newestToSend(backups: Backup[]): Backup | undefined {
  return backups.find(({ by, file_bytes }) => by !== "file" && file_bytes !== null);
}

/** Why a database that is deleted now does not come back, or empty when it does. */
export function whyGone(database: string, { backup, backups }: Pick<Backups, "backup" | "backups">): string {
  if (isForeign(database, backups)) {
    return "The last backup is from before Redgres managed this database, so the page Backup and restore cannot bring it back. Make a new one first.";
  }
  if (lastThrough(backups)?.by !== "") {
    return "";
  }
  const next = backup && (backup.running || backup.waiting) ? "Wait until the new one is tested." : "Make a new one first.";
  return `The last backup cannot bring it back, as none from before 1.4.0 can. ${next}`;
}

/** The one that is worth a download: the newest that passed its test, or else the newest that can be taken away. */
export function bestToTake(backups: Backup[]): Backup | undefined {
  const files = backups.filter(({ file_bytes }) => file_bytes !== null);
  return files.find(({ newest_good }) => newest_good) ?? files[0];
}

/** The newest good one before this that holds the database. */
function lastGoodOf(name: string, backups: Backup[], before: Backup): Backup | undefined {
  return backups
    .slice(backups.indexOf(before) + 1)
    .find(({ by, databases }) => by !== "file" && databases.some((database) => database.name === name && database.test === "passed"));
}

const missingReasons: Record<string, string> = {
  no_connections: "it accepts no connections",
  interrupted_drop: "deleting it was interrupted",
  dump_failed: "it could not be saved",
};

/** Inside a sentence: why a database is not in a backup. */
export function whyMissing(reason: string): string {
  return missingReasons[reason] ?? "it could not be saved";
}

/** "9 GB are", "1 GB is". */
export function amountIs(bytes: number): string {
  const text = plainSize(bytes);
  return `${text} ${text.startsWith("1\u00a0") ? "is" : "are"}`;
}

/** "9 GB are needed, 1 GB is free." */
export function roomText(need: number, free: number): string {
  return `${amountIs(need)} needed, ${amountIs(free)} free.`;
}

/* ------------------------------------------------------- A backup that runs */

function counted(sentence: string, { done, total }: Pick<BackupRun, "done" | "total">): string {
  return total > 0 ? `${sentence}, ${done} of ${total}.` : `${sentence}.`;
}

export function backupStep(run: BackupRun): string {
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
      return counted("Testing that it can be restored", run);
    case "copying":
      return "Copying it off this server.";
    case "removing":
      return "Removing the oldest backup.";
    default:
      return run.running ? "Waiting until the server is done with something else." : "The server begins within some seconds.";
  }
}

/** Where to go for a problem. */
export type Way = "room" | "updates" | "logs" | "memory" | "move" | "strings" | "by-hand" | "hypertables" | "extensions";
export type Reason = { text: string; way?: Way };

function backupReason({ failed, need_bytes, free_bytes }: BackupRun): Reason {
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
  title: Phrase;
  reason?: Reason;
};

/** How a backup ended, and what that means for the owner. */
export function backupEnd(run: BackupRun, backups: Backup[]): BackupEnd {
  const made = backups.find(({ id }) => id === run.backup_id);
  switch (run.failed) {
    case "off_host_failed":
      return {
        kind: "partly",
        title: "The backup is done, but it was not copied off this server.",
        reason: { text: "Your own command for the copy did not work.", way: "logs" },
      };
    case "retention_failed":
      return {
        kind: "partly",
        title: "The backup is done, but older ones could not be removed.",
        reason: { text: "They take up space until that works.", way: "logs" },
      };
    case "cancelled":
      return made
        ? { kind: "stopped", title: "The backup was stopped during its test. It is in the list, but nobody knows whether it can be restored." }
        : { kind: "stopped", title: "The backup was stopped. Nothing was kept of it." };
  }
  const without = made ? lacksOf(made) : "";
  if (made && without.length > 0) {
    const reasons = [...leftOutOf(made).map(({ reason }) => whyMissing(reason)), ...made.without.map(whyWithout)];
    const full = run.failed === "disk_full";
    return {
      kind: "partly",
      title: ["The backup is done, but without ", ...(typeof without === "string" ? [without] : without), "."],
      reason: {
        text: reasons.length > 1 ? "They could not be saved." : full ? "There was not enough room." : sentence(reasons[0]),
        way: full || made.without.some(({ reason }) => reason === "disk_full") ? "room" : "logs",
      },
    };
  }
  const bad = made ? badOf(made) : null;
  if (made && bad && notRestored(made).length < Math.max(1, made.databases.length)) {
    return {
      kind: "partly",
      title: ["The backup is done, but the restore test failed for ", ...bad.words, "."],
      reason: { text: `Do not rely on this backup of ${bad.length === 1 ? "it" : "them"}.`, way: "logs" },
    };
  }
  const why = made ? whyUntested(made) : "";
  if (made && run.failed === "" && why !== "") {
    const untried = untriedOf(made);
    const redis = made.untested.some(({ reason }) => reason === "no_room") ? "" : "Redis";
    return {
      kind: "partly",
      title:
        untried.length > 0
          ? ["The backup is done, but ", untried, ` ${untried.length === 1 ? "was" : "were"} not tested.`]
          : `The backup is done, but ${redis || "it"} was not tested.`,
      reason: { text: `${why}.`, way: redis ? undefined : "room" },
    };
  }
  if (run.failed === "" && made?.test !== "failed") {
    return {
      kind: "done",
      title:
        made?.test === "passed"
          ? "The backup is done and passed its test."
          : made && isTestedLater(made)
            ? "The backup is done. One of each day is tested."
            : "The backup is done.",
    };
  }
  const older = backups.some(({ id, by }) => id !== run.backup_id && by !== "file");
  return {
    kind: "failed",
    title: `The backup did not work${older ? ", and the older ones are still there" : ""}.`,
    reason: backupReason(run),
  };
}

/** What did not pass the test, by name and with Redis, or null. */
function badOf(backup: Backup): { words: (string | string[])[]; length: number } | null {
  const names = notRestored(backup);
  const redis = isRedisBad(backup);
  if (names.length === 0) {
    return redis ? { words: ["Redis"], length: 1 } : null;
  }
  return { words: redis ? [names, ", and for Redis"] : [names], length: names.length + (redis ? 1 : 0) };
}

export function sentence(text: string): string {
  return `${text.charAt(0).toUpperCase()}${text.slice(1)}.`;
}

/* -------------------------------------------------- What did not come back */

type Thing = { words: string; name: string };

/** The kinds of PostgreSQL that have more than one word. A name can be in capitals too. */
const kinds =
  /^(EVENT TRIGGER|SECURITY LABEL|DEFAULT ACL|TABLE (?:DATA|ATTACH)|INDEX ATTACH|SEQUENCE (?:SET|OWNED BY)|MATERIALIZED VIEW(?: DATA)?|(?:FK|CHECK) CONSTRAINT|FOREIGN (?:DATA WRAPPER|TABLE)|USER MAPPING|PROCEDURAL LANGUAGE|OPERATOR (?:CLASS|FAMILY)|SHELL TYPE|ACCESS METHOD|TEXT SEARCH [A-Z]+|[A-Z]+) (.+)$/;

/** What stands before the name of something that has rights or a comment, such as "TABLE ". */
const objectWord = /^(?:(?:EVENT|FOREIGN DATA|FOREIGN|LARGE|MATERIALIZED|OPERATOR|TEXT SEARCH) )?[A-Z]+ /;

/** A thing in a database, from the words of PostgreSQL to those of the page: "rights on table" and "orders". */
export function thingOf({ kind, name }: Pick<Left, "kind" | "name">): Thing {
  const on = (words: string): Thing => {
    const object = objectWord.exec(name)?.[0] ?? "";
    return { words: `${words} ${object.toLowerCase()}`.trim(), name: name.slice(object.length) };
  };
  switch (kind) {
    case "ACL":
      return name.startsWith("DATABASE for ") ? { words: "rights on the database for", name: name.slice(13) } : on("rights on");
    case "DEFAULT ACL": {
      const [, objects = "", at = "", of = ""] = /^(?:DEFAULT PRIVILEGES FOR )?(LARGE OBJECTS|[A-Z]+)( in| for)?(?: (.*))?$/.exec(name) ?? [];
      return objects ? { words: `default rights on ${objects.toLowerCase()}${of ? at : ""}`, name: of } : { words: "default rights on", name };
    }
    case "COMMENT":
      return on("comment on");
    case "SECURITY LABEL":
      return on("security label on");
    case "TABLE DATA":
      return { words: "rows of", name };
    case "SEQUENCE SET":
      return { words: "last number of", name };
    case "MATERIALIZED VIEW DATA":
      return { words: "content of", name };
    case "CAST":
      return { words: "cast", name: name.replace(/^CAST /, "") };
    case "SETTING":
      return name.startsWith("of ") ? { words: "settings of", name: name.slice(3) } : { words: "setting", name };
    case "DATABASE":
      return { words: `${name} of the database`, name: "" };
    case "MEMBERSHIP":
      return { words: "membership in", name };
    case "ROLE":
      return { words: "user", name };
    case "REDIS USER":
      return { words: "Redis user", name };
    default:
      return { words: displayText(kind.toLowerCase()), name };
  }
}

const needsAdmin = "This needs an administrator of PostgreSQL.";
/** What a database or a user could set until PostgreSQL 18. */
const goneSettings = ["standard_conforming_strings", "escape_string_warning"];
const aboutUser = "This is about a user who is not on this server, or does not belong to the project.";

/** Why a restore left something out. The article has what to do for each of these. */
export function whyLeft({ kind, name }: Pick<Left, "kind" | "name">): string {
  switch (kind) {
    case "ACL":
    case "POLICY":
    case "MEMBERSHIP":
      return aboutUser;
    case "DEFAULT ACL":
      return /^DEFAULT PRIVILEGES FOR | for /.test(name) ? aboutUser : needsAdmin;
    case "SETTING":
      if (goneSettings.includes(name)) {
        return "PostgreSQL 19 does not have this any more. A backslash in quotes is always a plain character now.";
      }
      return name.startsWith("of ") ? aboutUser : needsAdmin;
    case "ROLE":
      return "Such a user cannot belong to a project here.";
    case "REDIS USER":
      return "Redgres never gives a user such rules.";
    case "DATABASE":
      return "This is too long for Redgres to copy.";
    default:
      return needsAdmin;
  }
}

/** The same from the detail of a failure, which has both in one text. */
function thingIn(detail: string): string {
  const [, kind = "", name = ""] = kinds.exec(detail) ?? [];
  if (!kind) {
    return displayText(detail);
  }
  const thing = thingOf({ kind, name });
  return `${thing.words} ${displayText(thing.name)}`;
}

/* ------------------------------------------------------ A restore that runs */

type Refused = {
  detail?: string;
  missing_extensions?: string[];
  need_bytes?: number;
  free_bytes?: number;
  /** The version of PostgreSQL on this server. */
  here?: string;
};

/** Whether it is one of the tables in which TimescaleDB keeps the rows of a hypertable. */
function isHypertable(detail: string): boolean {
  return /\b_timescaledb_|\b_hyper_\d/.test(detail);
}

/** All extensions that are missing, as in "the extensions vector and postgis". A record of 1.6.0 has the first one only. */
function extensionsOf(detail: string, missing: readonly string[] = []): { many: boolean; words: string } {
  const names = (missing.length > 0 ? missing : [detail].filter(Boolean)).map(displayText);
  return { many: names.length > 1, words: `the extension${names.length > 1 ? "s" : ""}${names.length > 0 ? ` ${listOf(names)}` : ""}` };
}

/** Why a restore cannot be done or did not work, by the codes of the contract. */
export function restoreReason(code: string, { detail = "", missing_extensions, need_bytes = 0, free_bytes = 0, here = "" }: Refused = {}): Reason {
  switch (code) {
    case "busy":
      return { text: "A backup or an update did not end in time. Try it again." };
    case "no_space":
      return { text: `There is not enough room${need_bytes > 0 ? `: ${roomText(need_bytes, free_bytes)}` : "."}`, way: "room" };
    case "postgres_too_old":
      return { text: "PostgreSQL has to be updated first.", way: "updates" };
    case "postgres_differs":
      return {
        text: `This backup comes from ${detail ? `PostgreSQL ${displayText(detail)}` : "a newer PostgreSQL"}, and this server has ${here ? displayText(here) : "an older one"}. It only comes back on a server with ${detail ? `PostgreSQL ${displayText(detail.split(".")[0])}` : "that version"} or newer.`,
        way: "move",
      };
    case "redis_too_old":
      // An update of Redis on this server stays in its series, so it does not help.
      return {
        text: `This backup comes from ${detail ? `Redis ${displayText(detail)}` : "a newer Redis"}, which the Redis of this server cannot read. Redgres changes Redis to a newer series only when it restores everything on a new server, and there this backup comes back.`,
        way: "move",
      };
    case "old_strings":
      return {
        text: "This database has the old setting standard_conforming_strings off, which PostgreSQL 19 does not have any more. Turn it on where the backup comes from, and make a new backup there.",
        way: "strings",
      };
    case "backup_missing":
      return { text: "This backup is gone. Choose another one." };
    case "backup_damaged":
      // The files are whole when there is something that PostgreSQL did not take from them.
      return detail
        ? { text: `PostgreSQL did not accept this from the backup: ${thingIn(detail)}. Choose another backup.`, way: "logs" }
        : { text: "This backup is damaged. Choose another one." };
    case "not_allowed":
      return { text: "This backup is from before Redgres managed this database, so Redgres cannot restore it. Choose a newer one, or make one." };
    case "database_missing":
      return { text: "This database is not on this server any more. Choose Restore again, and it comes back under its name." };
    case "owner_missing":
      return { text: `The user ${detail ? `${displayText(detail)}, ` : ""}to whom it belonged${detail ? "," : ""} is not on this server any more.` };
    case "old_backup":
      return { text: "This backup is from before 1.4.0. It can only restore databases that still exist." };
    case "name_taken":
      return { text: "There is a database with this name again." };
    case "too_many_kept":
      return { text: "Three earlier states are still kept. Delete one of them first." };
    case "extension_missing": {
      // A restore makes what the page Extensions offers itself, once it is installed. The job does not say whether this is such a one.
      const { many, words } = extensionsOf(detail, missing_extensions);
      const next = many
        ? "Install them on the page Extensions and restore again. If the page does not list one of them, only an administrator can add that one"
        : "Install it on the page Extensions and restore again. If the page does not list it, only an administrator can add it";
      return { text: `It needs ${words}. ${next}, and the database comes back only by hand.`, way: "extensions" };
    }
    case "dump_refused":
      return isHypertable(detail)
        ? { text: "It has hypertables of TimescaleDB, which come back only by hand.", way: "hypertables" }
        : { text: `The backup holds something that a project cannot have${detail ? `: ${thingIn(detail)}` : ""}.`, way: "by-hand" };
    case "rows_differ":
      return { text: "The restored tables did not have the rows of the backup." };
    case "redis_failed":
      return detail === "download"
        ? { text: "It needs a newer Redis, which could not be downloaded from Docker Hub. Try it again later." }
        : { text: "Redis did not take the data.", way: "logs" };
    case "redis_memory":
      return {
        text:
          need_bytes > 0
            ? `The keys need at least ${plainSize(need_bytes)} of memory, and Redis may use ${plainSize(free_bytes)} here.`
            : "The keys need more memory than Redis may use here.",
        way: "memory",
      };
    case "kept_missing":
      return { text: "It is gone already." };
    case "differs":
      return { text: "This server has that backup already, and the file holds something else. The one that is here stays." };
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

/* ------------------------------------------- A restore of a whole server */

export function everythingStep(run: Pick<RestoreRun, "step" | "done" | "total">): string {
  switch (run.step) {
    case "waiting":
      return "Waiting until the server is done with something else.";
    case "checking":
      return "Checking the file.";
    case "redis":
      return "Restoring Redis.";
    case "passwords":
      return "Restoring the saved passwords.";
    case "users":
      return counted("Restoring the users", run);
    case "databases":
      return counted("Restoring the databases", run);
    case "records":
      return "Restoring the records.";
    case "account":
      return "Restoring your account.";
    case "cleaning":
      return "Cleaning up.";
    default:
      return "Preparing.";
  }
}

/** Why one database is not back after a restore of a whole server. */
export function whyAway({ failed, detail, missing_extensions }: Pick<RestoredDatabase, "failed" | "detail" | "missing_extensions">): Reason {
  switch (failed) {
    case "extension_missing":
      // The page Extensions installs it. Then the command or the file adds the database.
      return {
        text: detail ? `It needs ${extensionsOf(detail, missing_extensions).words}.` : "It needs an extension that this server does not have.",
        way: "extensions",
      };
    case "not_started":
      return { text: "You left it out." };
    case "not_supported":
      return { text: `This server does not have ${detail ? `the language ${displayText(detail)}` : "what it needs"}.` };
    case "not_allowed":
      return { text: "Its name or its user cannot be one of a project here." };
    case "name_taken":
      return { text: "There is a database with this name already." };
    case "backup_missing":
      return { text: "The old server could not save it in this backup." };
    case "outside":
      return { text: "It was made without Redgres or could not be described, so it is only on the old server and not in the file." };
    case "backup_damaged":
      return detail ? { text: `PostgreSQL did not accept this from its backup: ${thingIn(detail)}.`, way: "logs" } : { text: "Its backup is damaged." };
    default:
      return restoreReason(failed, { detail });
  }
}

const neverComes = [
  "backup_damaged",
  "backup_missing",
  "outside",
  "not_allowed",
  "dump_refused",
  "old_strings",
  "postgres_differs",
  "rows_differ",
  "name_taken",
];

/** Whether another try can end better when something on the server has changed. */
export function canStillCome({ failed }: Pick<RestoredDatabase, "failed">): boolean {
  return failed !== "" && !neverComes.includes(failed);
}

/** What else than a database did not come along, and why. */
export function whyPart({ name, failed, detail }: MissingPart): Reason {
  if (failed === "backup_missing" && name !== "account") {
    const what =
      name === "redis"
        ? "Redis did not come along. The old server could not save it"
        : "The audit log of the old server did not come along. That server could not save it";
    return { text: `${what} in this backup.` };
  }
  const without = `${name === "account" ? "The account" : "The audit log"} of the old server did not come along.`;
  switch (failed) {
    case "not_started":
      return { text: `${without} Its password was not typed, or did not fit.` };
    case "backup_missing":
      return { text: `${without} The file has none that this server can use.` };
    case "not_allowed":
      return { text: `${without} ${detail ? `The account ${displayText(detail)}` : "Another account"} was made on this server meanwhile.` };
    case "backup_damaged":
      return { text: `${without} It is damaged in the file.` };
    case "no_space":
      return { text: `${without} There was not enough room.`, way: "room" };
    default:
      return { text: `${without} The logs say why.`, way: "logs" };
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

/** Whether it is true that all of this server is saved, and that a test proves it. A new one may still wait for its first backup. */
export function isAllSaved({ backup, backups, overdue }: Pick<Backups, "backup" | "backups" | "overdue">): boolean {
  const last = lastOwn(backups);
  if (overdue) {
    return false;
  }
  if (backup && !backup.running && !backup.waiting && backupEnd(backup, backups).kind === "failed") {
    return false;
  }
  const tested = lastTested(backups);
  const proved = !tested || (testOf(tested).mark !== "bad" && !tested.untested.some(({ reason }) => reason === "no_room" || reason === "turned_off"));
  return !last || (last.missing.length === 0 && last.without.length === 0 && proved);
}

type Warning = { text: Phrase; way?: Way };

/**
 * What the owner has to know, the most serious first. The page shows one. What just happened is
 * told by its own panel.
 */
export function warningOf({ backup, backups, overdue, postgres, room }: Backups, told: boolean): Warning | null {
  const last = lastOwn(backups);
  const running = backup !== null && (backup.running || backup.waiting);
  if (backup && !running && !told) {
    const end = backupEnd(backup, backups);
    if (end.kind === "failed") {
      const { text, way } = end.reason ?? { text: "" };
      return { text: `The last backup did not work. ${text}${last ? " The older ones are still there." : ""}`, way };
    }
  }
  if (last && !running && !told) {
    const without = leftOutOf(last);
    if (last.without.length > 0) {
      return withoutPart(last, backups);
    }
    if (without.length > 0) {
      const names = without.map(({ name }) => name);
      const good = names.length === 1 ? lastGoodOf(names[0], backups, last) : undefined;
      const why = names.length === 1 ? `: ${whyMissing(without[0].reason)}` : "";
      const instead = names.length > 1 ? "" : good ? ` Its last good backup is from ${momentIn(good.made_at)}.` : " There is no good backup of it.";
      return { text: ["The last backup is without ", names, `${why}.${instead}`], way: "logs" };
    }
  }
  if (overdue && !running) {
    return {
      text: last ? `There is no backup from the last ${duration(sinceMs(last.made_at))}.` : "No backup was ever made, although one was due.",
      way: "logs",
    };
  }
  const tested = lastTested(backups);
  if (last && tested && !told) {
    const bad = badOf(tested);
    if (bad) {
      const then =
        tested === last
          ? `Do not rely on this backup of ${bad.length === 1 ? "it" : "them"}.`
          : `That was the backup from ${momentIn(tested.made_at)}, and none was tested since.`;
      return { text: ["The restore test failed for ", ...bad.words, `. ${then}`], way: "logs" };
    }
    if (tested.untested.some(({ reason }) => reason === "no_room")) {
      const untried = untriedOf(tested);
      const what: Phrase =
        untried.length > 0 ? ["In the last test ", untried, ` ${untried.length === 1 ? "was" : "were"} left out`] : ["The last backup was not tested"];
      return { text: [...what, ": there was not enough room for the test. Nobody knows whether it can be restored."], way: "room" };
    }
  }
  if (last && room && !running) {
    // The server makes room itself with what may go.
    const need = room.least_bytes || last.size_bytes;
    if (room.free_bytes < need && room.goes.length === 0) {
      return { text: `The next backup needs about ${plainSize(need)}, and only ${amountIs(room.free_bytes)} free. It may not fit.`, way: "room" };
    }
  }
  if (postgres === null) {
    return { text: "PostgreSQL does not answer, so no database can be restored right now. This page keeps asking.", way: "logs" };
  }
  return postgres.ready ? null : versionReason(postgres, " now, so that it is ready when you need it.");
}

/** The last backup has no Redis, or not the records of Redgres. */
function withoutPart(last: Backup, backups: Backup[]): Warning {
  const lacks = lacksOf(last);
  const [first, ...more] = last.without;
  const why = more.length > 0 || leftOutOf(last).length > 0 ? "" : `: ${whyWithout(first)}`;
  const older = first.part === "redis" ? backups.find(({ by, redis }) => by !== "file" && redis !== null) : undefined;
  const good = older ? ` The last one with Redis is from ${momentIn(older.made_at)}.` : "";
  return {
    text: ["The last backup is without ", ...(typeof lacks === "string" ? [lacks] : lacks), `${why}. All else is saved.${good}`],
    way: last.without.some(({ reason }) => reason === "disk_full") ? "room" : "logs",
  };
}

/** Why this PostgreSQL restores nothing. `end` follows the version that would. */
export function versionReason({ version, needed }: NonNullable<Backups["postgres"]>, end = " first."): Reason {
  const name = `PostgreSQL${version ? ` ${displayText(version)}` : ""}`;
  return needed
    ? { text: `${name} cannot restore safely. Update it to ${displayText(needed)}${end}`, way: "updates" }
    : { text: `Redgres cannot restore databases into ${name}.` };
}
