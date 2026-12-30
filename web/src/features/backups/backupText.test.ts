import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { backup, backupRun, backups, backupsNow, calmBackups, nightRun, severalADay } from "../../../e2e/backups-data";
import type { BackupRun, Backups } from "../../api/backups";
import {
  backupEnd,
  backupStep,
  bestToTake,
  canStillCome,
  contentsOf,
  dayOf,
  freeName,
  isAllSaved,
  lacksOf,
  moment,
  momentIn,
  originOf,
  restoreReason,
  roomText,
  takenWith,
  testOf,
  testOfRedis,
  thingOf,
  warningOf,
  whyGone,
  whyAway,
  whyLeft,
  whyPart,
  type Phrase,
} from "./backupText";

beforeEach(() => {
  vi.useFakeTimers({ now: new Date(backupsNow) });
});
afterEach(() => {
  vi.useRealTimers();
});

const plain = (text: Phrase) =>
  (typeof text === "string" ? text : text.map((part) => (typeof part === "string" ? part : part.join(" and "))).join("")).replaceAll("\u00a0", " ");
const [last, , failed] = backups;
const calm: Backups = { ...calmBackups, file: null, nextFrom: 0 };

it("names a time by its day, in UTC", () => {
  expect(plain(moment("2026-12-25T02:41:07Z"))).toBe("Today, 02:41 UTC");
  expect(plain(moment("2026-12-24T23:59:59Z"))).toBe("Yesterday, 23:59 UTC");
  expect(plain(moment("2026-12-26T02:30:00Z"))).toBe("Tomorrow, 02:30 UTC");
  expect(plain(moment("2026-12-27T00:00:00Z"))).toBe("27 Dec, 00:00 UTC");
  expect(plain(moment("2026-12-22T02:44:01Z"))).toBe("22 Dec, 02:44 UTC");
  expect(plain(moment("2025-12-25T02:41:07Z"))).toBe("25 Dec 2025, 02:41 UTC");
  expect(plain(momentIn("2026-12-25T02:41:07Z"))).toBe("today, 02:41 UTC");
  expect(plain(momentIn("2026-12-26T02:30:00Z"))).toBe("tomorrow, 02:30 UTC");
  expect(plain(momentIn("2026-12-22T02:44:01Z"))).toBe("22 Dec, 02:44 UTC");
  expect(dayOf("2027-01-21T02:44:01Z")).toBe("21 Jan 2027");
  expect(moment("nonsense")).toBe("nonsense");
});

it("says what a backup holds, where it came from and what its test said", () => {
  expect(contentsOf(last)).toBe("12 databases and Redis");
  expect(contentsOf({ databases: last.databases.slice(0, 1), redis: null })).toBe("1 database");
  expect(backups.map((one) => plain(originOf(one)))).toEqual([
    "Automatic",
    "Made by hand",
    "Automatic",
    "Automatic",
    "Automatic",
    "From your computer, made on db1. Stays until 30 Dec",
    "Made before 1.4.0, single databases only",
  ]);
  // Nobody knows yet who made the one that is being tested.
  expect(originOf(backup(8, backupsNow, { by: "", test: "running" }))).toBe("");
  expect(testOf(last)).toEqual({ text: "Passed", mark: "good" });
  expect(testOf(failed)).toEqual({ text: "Failed for 1 database", mark: "bad" });
  expect(testOf(backup(8, backupsNow, { test: "failed", databases: [], missing: [{ name: "crm", reason: "restore_failed" }] })).text).toBe(
    "Failed for 1 database",
  );
  expect(testOf(backup(8, backupsNow, { test: "not_tested" })).mark).toBe("unknown");
});

it("says each step in words, and counts only where the server counts", () => {
  const at = (step: string, more = {}) => backupStep({ ...backupRun, step, ...more });
  expect(at("databases")).toBe("Saving the databases, 3 of 12.");
  expect(at("databases", { total: 0 })).toBe("Saving the databases.");
  expect(at("testing")).toBe("Testing that it can be restored, 3 of 12.");
  expect(at("", { running: false, waiting: true })).toBe("The server begins within some seconds.");
  expect(at("waiting")).toBe("Waiting until the server is done with something else.");
});

it("tells a backup that is there from one that is not", () => {
  const end = (more: object, list = backups) => {
    const { title, ...rest } = backupEnd({ ...nightRun, ...more }, list);
    return { ...rest, title: plain(title) };
  };
  expect(end({}).title).toBe("The backup is done and passed its test.");
  expect(end({ failed: "off_host_failed" })).toMatchObject({ kind: "partly", title: "The backup is done, but it was not copied off this server." });
  expect(end({ failed: "retention_failed" }).kind).toBe("partly");
  expect(end({ failed: "cancelled", backup_id: "" })).toMatchObject({ kind: "stopped", title: "The backup was stopped. Nothing was kept of it." });
  expect(end({ failed: "cancelled" }).title).toContain("It is in the list");
  expect(end({ failed: "postgres_backup_failed" }, [{ ...last, missing: [{ name: "blog", reason: "no_connections" }] }])).toMatchObject({
    kind: "partly",
    title: "The backup is done, but without blog.",
    reason: { text: "It accepts no connections." },
  });
  expect(end({ failed: "restore_test_failed", backup_id: failed.id }).title).toBe("The backup is done, but the restore test failed for crm.");
  const full = end({ failed: "disk_full", backup_id: "", need_bytes: 9 * 1024 ** 3, free_bytes: 4 * 1024 ** 3 });
  expect(full).toMatchObject({ kind: "failed", title: "The backup did not work, and the older ones are still there." });
  expect(plain(full.reason?.text ?? "")).toBe("The disk is full: 9 GB are needed, 4 GB are free.");
  // Something else took the room while it was made. What did fit is a backup.
  expect(end({ failed: "disk_full" }, [{ ...last, missing: [{ name: "blog", reason: "dump_failed" }] }])).toEqual({
    kind: "partly",
    title: "The backup is done, but without blog.",
    reason: { text: "There was not enough room.", way: "room" },
  });
  expect(end({ failed: "something new", backup_id: "" }, []).title).toBe("The backup did not work.");
});

it("says before a deletion when no restore can bring it back", () => {
  const old = { ...backups[0], by: "" as const, databases: [], outside: [] };
  const why = (database: string, list: typeof backups, run: BackupRun | null = null) => whyGone(database, { backup: run, backups: list });
  expect(why("shop", backups)).toBe("");
  expect(why("shop", [])).toBe("");
  expect(why("shop", [old, ...backups])).toBe("The last backup cannot bring it back, as none from before 1.4.0 can. Make a new one first.");
  expect(why("shop", [old, ...backups], backupRun)).toBe(
    "The last backup cannot bring it back, as none from before 1.4.0 can. Wait until the new one is tested.",
  );
  // One that is still being tested opens nothing, and one from a file is not of this server.
  expect(why("shop", [{ ...backups[0], test: "running" }, { ...backups[0], by: "file" }, old])).toContain("from before 1.4.0");
  // While another one is being tested nobody knows what is in that, so the one before it counts.
  const withMetrics = { ...backups[0], outside: [{ kind: "database" as const, name: "metrics" }] };
  const inTest = { ...backups[0], id: "b".repeat(32), by: "" as const, test: "running" as const, databases: [], outside: [], redis: null };
  expect(why("metrics", [withMetrics])).toContain("before Redgres managed this database");
  expect(why("metrics", [inTest, withMetrics])).toContain("before Redgres managed this database");
  const now = { ...calm, backups: [inTest, ...backups], downloaded: { backup_id: backups[0].id, at: backups[0].made_at } };
  expect(takenWith(backups[0].databases[0].name, now)?.id).toBe(backups[0].id);
});

it("has words for every code of the contract", () => {
  const unknown = restoreReason("something new");
  for (const code of [
    "busy no_space postgres_too_old postgres_differs redis_too_old old_strings backup_missing backup_damaged not_allowed database_missing owner_missing old_backup name_taken too_many_kept",
    "extension_missing dump_refused rows_differ redis_failed redis_memory kept_missing postgres_unavailable interrupted not_started",
  ].flatMap((line) => line.split(" "))) {
    expect(restoreReason(code).text, code).not.toBe(unknown.text);
  }
  // The page Extensions installs what it offers, and a restore then makes it itself.
  expect(restoreReason("extension_missing", { detail: "postgis" })).toEqual({
    text: "It needs the extension postgis. Install it on the page Extensions and restore again. If the page does not list it, only an administrator can add it, and the database comes back only by hand.",
    way: "extensions",
  });
  expect(restoreReason("extension_missing")).toEqual({
    text: "It needs the extension. Install it on the page Extensions and restore again. If the page does not list it, only an administrator can add it, and the database comes back only by hand.",
    way: "extensions",
  });
  // Every one that is missing is named at once, so that nobody comes back for the next.
  expect(restoreReason("extension_missing", { detail: "vector", missing_extensions: ["vector", "postgis"] })).toEqual({
    text: "It needs the extensions vector and postgis. Install them on the page Extensions and restore again. If the page does not list one of them, only an administrator can add that one, and the database comes back only by hand.",
    way: "extensions",
  });
  const all = { failed: "extension_missing", detail: "vector", missing_extensions: ["vector", "postgis", "a\u202eb"] };
  expect(whyAway(all).text).toMatch(/^It needs the extensions vector, postgis and a.+b\.$/);
  expect(whyAway(all).text).not.toContain("\u202e");
  expect(whyAway({ failed: "extension_missing", detail: "postgis", missing_extensions: ["postgis"] }).text).toBe("It needs the extension postgis.");
  // A record of 1.6.0 has only the first one.
  expect(whyAway({ failed: "extension_missing", detail: "postgis", missing_extensions: [] }).text).toBe("It needs the extension postgis.");
  // After a restore of a whole server the same page is the way, and the name is text of the file.
  expect(whyAway({ failed: "extension_missing", detail: "postgis" })).toEqual({ text: "It needs the extension postgis.", way: "extensions" });
  expect(whyAway({ failed: "extension_missing", detail: "" })).toEqual({ text: "It needs an extension that this server does not have.", way: "extensions" });
  expect(restoreReason("extension_missing", { detail: "a\u202eb" }).text).not.toContain("\u202e");
  // Redis did nothing wrong when Docker Hub did not deliver the newer one.
  expect(restoreReason("redis_failed")).toEqual({ text: "Redis did not take the data.", way: "logs" });
  expect(restoreReason("redis_failed", { detail: "download" })).toEqual({
    text: "It needs a newer Redis, which could not be downloaded from Docker Hub. Try it again later.",
  });
  expect(plain(restoreReason("redis_memory", { need_bytes: 3 * 1024 ** 3, free_bytes: 2 * 1024 ** 3 }).text)).toBe(
    "The keys need at least 3 GB of memory, and Redis may use 2 GB here.",
  );
  expect(plain(roomText(1024 ** 3, 2.5 * 1024 ** 3))).toBe("1 GB is needed, 2.5 GB are free.");
});

it("says which versions a backup needs, and never that an update of this server helps", () => {
  expect(restoreReason("postgres_differs", { detail: "19.0", here: "18.7" })).toEqual({
    text: "This backup comes from PostgreSQL 19.0, and this server has 18.7. It only comes back on a server with PostgreSQL 19 or newer.",
    way: "move",
  });
  expect(restoreReason("postgres_differs").text).toBe(
    "This backup comes from a newer PostgreSQL, and this server has an older one. It only comes back on a server with that version or newer.",
  );
  // Updates and clean-up stays in the series of Redis, so whoever goes there reads this again.
  expect(restoreReason("redis_too_old", { detail: "8.12.2" })).toEqual({
    text: "This backup comes from Redis 8.12.2, which the Redis of this server cannot read. Redgres changes Redis to a newer series only when it restores everything on a new server, and there this backup comes back.",
    way: "move",
  });
  expect(restoreReason("redis_too_old").text).toContain("This backup comes from a newer Redis, which");
  // The same file ends the same way, whatever changes on this server.
  expect(["postgres_differs", "old_strings"].some((failed) => canStillCome({ failed }))).toBe(false);
});

it("tells a damaged backup from one that PostgreSQL did not accept", () => {
  expect(restoreReason("backup_damaged").text).toBe("This backup is damaged. Choose another one.");
  expect(restoreReason("backup_damaged", { detail: "TABLE DATA checked" })).toEqual({
    text: "PostgreSQL did not accept this from the backup: rows of checked. Choose another backup.",
    way: "logs",
  });
  expect(whyAway({ failed: "backup_damaged", detail: "" })).toEqual({ text: "Its backup is damaged." });
  expect(whyAway({ failed: "backup_damaged", detail: "CONSTRAINT orders orders_pkey" })).toEqual({
    text: "PostgreSQL did not accept this from its backup: constraint orders orders_pkey.",
    way: "logs",
  });
});

it("names what else of the old server did not come along, and why", () => {
  const said = (name: string, failed: string, detail = "") => whyPart({ name, failed, detail });
  const account = "The account of the old server did not come along.";
  expect(said("account", "not_started")).toEqual({ text: `${account} Its password was not typed, or did not fit.` });
  expect(said("account", "backup_missing")).toEqual({ text: `${account} The file has none that this server can use.` });
  expect(said("account", "not_allowed", "bob")).toEqual({ text: `${account} The account bob was made on this server meanwhile.` });
  expect(said("account", "not_allowed")).toEqual({ text: `${account} Another account was made on this server meanwhile.` });
  expect(said("records", "backup_damaged")).toEqual({ text: "The audit log of the old server did not come along. It is damaged in the file." });
  expect(said("records", "no_space")).toEqual({ text: "The audit log of the old server did not come along. There was not enough room.", way: "room" });
  expect(said("records", "backup_missing").text).toBe("The audit log of the old server did not come along. That server could not save it in this backup.");
  expect(said("redis", "backup_missing").text).toBe("Redis did not come along. The old server could not save it in this backup.");
  expect(said("records", "internal")).toEqual({ text: "The audit log of the old server did not come along. The logs say why.", way: "logs" });
});

it("knows a hypertable of TimescaleDB, and leads to the way by hand", () => {
  for (const detail of [
    "TABLE _hyper_1_1_chunk in _timescaledb_internal",
    "TABLE compress_hyper_2_3_chunk in _timescaledb_internal",
    "TABLE _hyper_4_9_chunk in metrics",
  ]) {
    expect(restoreReason("dump_refused", { detail })).toEqual({
      text: "It has hypertables of TimescaleDB, which come back only by hand.",
      way: "hypertables",
    });
  }
  expect(restoreReason("dump_refused", { detail: "SHELL TYPE box in app" })).toEqual({
    text: "The backup holds something that a project cannot have: shell type box in app.",
    way: "by-hand",
  });
  expect(restoreReason("dump_refused", { detail: "TABLE my_hyper_1" }).text).toContain("table my_hyper_1");
});

const admin = "This needs an administrator of PostgreSQL.";
const user = "This is about a user who is not on this server, or does not belong to the project.";
it.each([
  ["EVENT TRIGGER", "audit_ddl", "event trigger audit_ddl", admin],
  ["FUNCTION", "distance(box, box) in app", "function distance(box, box) in app", admin],
  ["CAST", "CAST (text AS app.money)", "cast (text AS app.money)", admin],
  ["COMMENT", "EVENT TRIGGER audit_ddl", "comment on event trigger audit_ddl", admin],
  ["COMMENT", "TABLE ORDERS in app", "comment on table ORDERS in app", admin],
  ["TABLE DATA", "spatial_ref_sys", "rows of spatial_ref_sys", admin],
  ["SEQUENCE SET", "jobid_seq in cron", "last number of jobid_seq in cron", admin],
  ["SETTING", "log_statement", "setting log_statement", admin],
  ["SETTING", "of reporting", "settings of reporting", user],
  ["ACL", "TABLE orders", "rights on table orders", user],
  ["ACL", "DATABASE for reporting", "rights on the database for reporting", user],
  [
    "SETTING",
    "standard_conforming_strings",
    "setting standard_conforming_strings",
    "PostgreSQL 19 does not have this any more. A backslash in quotes is always a plain character now.",
  ],
  ["DEFAULT ACL", "DEFAULT PRIVILEGES FOR TABLES in app", "default rights on tables in app", user],
  ["DEFAULT ACL", "DEFAULT PRIVILEGES FOR TABLES", "default rights on tables", user],
  ["DEFAULT ACL", "SEQUENCES for reporting", "default rights on sequences for reporting", user],
  ["DEFAULT ACL", "TABLES in app", "default rights on tables in app", admin],
  ["DEFAULT ACL", "TABLES in", "default rights on tables", admin],
  ["POLICY", "tenants only_own", "policy tenants only_own", user],
  ["MEMBERSHIP", "reporting", "membership in reporting", user],
  ["ROLE", "root", "user root", "Such a user cannot belong to a project here."],
  ["REDIS USER", "ops", "Redis user ops", "Redgres never gives a user such rules."],
  ["DATABASE", "comment", "comment of the database", "This is too long for Redgres to copy."],
])("says in words what a restore left out, and why: %s %s", (kind, name, words, why) => {
  const thing = thingOf({ kind, name });
  expect(`${thing.words} ${thing.name}`.trim()).toBe(words);
  expect(whyLeft({ kind, name })).toBe(why);
});

it("makes the same names as the server", () => {
  expect(freeName("storefront", "from", "2026-12-25T02:41:07Z", [])).toBe("storefront_from_20261225");
  expect(freeName("storefront", "before", "2026-12-25T02:41:07Z", ["storefront_before_20261225", "storefront_before_20261225_2"])).toBe(
    "storefront_before_20261225_3",
  );
  const long = freeName("ü".repeat(31), "from", "2026-12-25T02:41:07Z", []);
  expect(new TextEncoder().encode(long).length).toBeLessThanOrEqual(63);
  expect(long).toBe(`${"ü".repeat(24)}_from_20261225`);
});

it("shows one warning, the most serious first", () => {
  const of = (more: Partial<Backups>, told = false) => plain(warningOf({ ...calm, ...more }, told)?.text ?? "");
  expect(of({})).toBe("");
  const broken = { backup: { ...nightRun, failed: "redis_unavailable", backup_id: "" } };
  const stale = { overdue: true, backups: [backup(1, "2026-12-22T14:00:00Z")], postgres: { version: "18.6", ready: false, needed: "18.7" } };
  expect(of({ ...broken, ...stale })).toBe("The last backup did not work. Redis did not answer. The older ones are still there.");
  // Its own panel says it while that is news.
  expect(of(broken, true)).toBe("");
  expect(of(stale)).toBe("There is no backup from the last 3 days.");
  // With another schedule the same age can be what the owner wants, and the server knows that.
  expect(of({ ...stale, overdue: false, postgres: calm.postgres })).toBe("");
  expect(of({ ...stale, backup: backupRun, postgres: calm.postgres })).toBe("");
  const without = { ...last, databases: last.databases.slice(1), missing: [{ name: "analytics", reason: "dump_failed" }] };
  expect(of({ backups: [without, ...backups.slice(1)] })).toBe(
    "The last backup is without analytics: it could not be saved. Its last good backup is from yesterday, 16:20 UTC.",
  );
  expect(of({ backups: [without] })).toContain("There is no good backup of it.");
  expect(of({ backups: [failed] })).toBe("The restore test failed for crm. Do not rely on this backup of it.");
  expect(of({ postgres: stale.postgres })).toBe("PostgreSQL 18.6 cannot restore safely. Update it to 18.7 now, so that it is ready when you need it.");
  expect(of({ postgres: { version: "19.1", ready: false, needed: "" } })).toBe("Redgres cannot restore databases into PostgreSQL 19.1.");
  expect(of({ postgres: null })).toBe("PostgreSQL does not answer, so no database can be restored right now. This page keeps asking.");
  const room = { free_bytes: 1024 ** 3, backups_bytes: 0, least_bytes: 1.5 * 1024 ** 3, want_bytes: 0, goes: [] };
  expect(of({ room })).toBe("The next backup needs about 1.5 GB, and only 1 GB is free. It may not fit.");
  expect(of({ room: { ...room, least_bytes: 0 } })).toBe("The next backup needs about 1.2 GB, and only 1 GB is free. It may not fit.");
  // The server makes room itself, with those of the last two days that may go.
  expect(of({ room: { ...room, goes: [backups[1].id] } })).toBe("");
  expect(of({ room: null })).toBe("");
  // A new server has none yet, and an old one should.
  expect(of({ backup: null, backups: [] })).toBe("");
  expect(of({ backup: null, backups: [], overdue: true })).toBe("No backup was ever made, although one was due.");
  // An old file that was opened here is no reason to worry.
  expect(of({ backups: [last, backup(6, "2026-12-01T00:00:00Z", { by: "file", test: "failed" })] })).toBe("");
});

it("says what one failure cost, and that the rest is there", () => {
  const [first, second] = severalADay;
  const both = {
    ...first,
    without: [
      { part: "redis", reason: "redis_backup_failed" },
      { part: "records", reason: "disk_full" },
    ] as typeof first.without,
  };
  expect(plain(lacksOf(last))).toBe("");
  expect(plain(lacksOf(first))).toBe("Redis");
  expect(plain(lacksOf(both))).toBe("Redis and the records of Redgres");
  expect(
    plain(
      lacksOf({
        ...first,
        missing: [
          { name: "wiki", reason: "dump_failed" },
          { name: "crm", reason: "restore_failed" },
        ],
      }),
    ),
  ).toBe("wiki, and without Redis");
  const end = (made: typeof first, failed = "") => {
    const { title, ...rest } = backupEnd({ ...nightRun, failed, backup_id: made.id }, [made, ...backups]);
    return { ...rest, title: plain(title) };
  };
  expect(end(first, "redis_unavailable")).toEqual({
    kind: "partly",
    title: "The backup is done, but without Redis.",
    reason: { text: "It did not run or did not answer.", way: "logs" },
  });
  expect(end(both, "redis_backup_failed")).toEqual({
    kind: "partly",
    title: "The backup is done, but without Redis and the records of Redgres.",
    reason: { text: "They could not be saved.", way: "room" },
  });
  const bad = { ...last, untested: [{ part: "redis", reason: "restore_failed" }] as typeof last.untested };
  expect(end(bad, "restore_test_failed")).toEqual({
    kind: "partly",
    title: "The backup is done, but the restore test failed for Redis.",
    reason: { text: "Do not rely on this backup of it.", way: "logs" },
  });
  expect(testOf(bad)).toEqual({ text: "Failed for Redis", mark: "bad" });
  expect(testOf({ ...failed, untested: bad.untested }).text).toBe("Failed for 1 database and Redis");
  expect(end({ ...failed, untested: bad.untested }, "restore_test_failed").title).toBe(
    "The backup is done, but the restore test failed for crm, and for Redis.",
  );
  // Not one database could be restored, so there is no backup to rely on.
  expect(
    end({ ...last, test: "failed", databases: last.databases.slice(0, 2).map((one) => ({ ...one, test: "failed" as const })) }, "restore_test_failed").kind,
  ).toBe("failed");
  expect([last, second, bad, { ...last, test: "running" as const }].map(testOfRedis)).toEqual(["passed", "not_tested", "failed", "running"]);

  expect(end(second)).toEqual({ kind: "done", title: "The backup is done. One of each day is tested." });
  expect(end(severalADay[5])).toEqual({
    kind: "partly",
    title: "The backup is done, but storefront was not tested.",
    reason: { text: "Not enough room for the test.", way: "room" },
  });
  expect(end(severalADay[4])).toEqual({
    kind: "partly",
    title: "The backup is done, but it was not tested.",
    reason: { text: "Not enough room for the test.", way: "room" },
  });
  expect(end({ ...last, untested: [{ part: "redis", reason: "no_memory" }] })).toEqual({
    kind: "partly",
    title: "The backup is done, but Redis was not tested.",
    reason: { text: "Not enough memory to test Redis.", way: undefined },
  });

  const of = (list: typeof backups) => plain(warningOf({ ...calm, backups: list }, false)?.text ?? "");
  expect(of([first])).toBe("The last backup is without Redis: it did not run or did not answer. All else is saved.");
  expect(of([both, last])).toBe(
    "The last backup is without Redis and the records of Redgres. All else is saved. The last one with Redis is from today, 02:41 UTC.",
  );
  expect(of([severalADay[4]])).toBe("The last backup was not tested: there was not enough room for the test. Nobody knows whether it can be restored.");
  expect(of([severalADay[5]])).toBe(
    "In the last test storefront was left out: there was not enough room for the test. Nobody knows whether it can be restored.",
  );
  // A test that failed stays a warning, also when the ones after it are not tested.
  expect(of([second, failed])).toBe("The restore test failed for crm. That was the backup from yesterday, 02:44 UTC, and none was tested since.");
  expect(isAllSaved({ ...calm, backups: [second, failed] })).toBe(false);
  expect(isAllSaved({ ...calm, backups: [second, last] })).toBe(true);
  expect(isAllSaved({ ...calm, backups: [first, last] })).toBe(false);
  // Nothing proves that it can be restored.
  expect(isAllSaved({ ...calm, backups: [severalADay[4], last] })).toBe(false);
  expect(isAllSaved({ ...calm, backups: [{ ...last, test: "not_tested", untested: [{ part: "databases", reason: "turned_off" }] }] })).toBe(false);
  expect(testOf(severalADay[5])).toEqual({ text: "Passed for 11 of 12", mark: "unknown" });
});

it("claims that everything is saved only as long as that is true", () => {
  const saved = (more: Partial<Backups>) => isAllSaved({ ...calm, ...more });
  expect(saved({})).toBe(true);
  expect(saved({ backup: { ...nightRun, failed: "disk_full", backup_id: "" } })).toBe(false);
  expect(saved({ backup: { ...nightRun, failed: "cancelled", backup_id: "" } })).toBe(true);
  expect(saved({ overdue: true })).toBe(false);
  expect(saved({ backups: [backup(1, "2026-12-22T14:00:00Z")] })).toBe(true);
  expect(saved({ backups: [failed] })).toBe(false);
  expect(saved({ backups: [{ ...last, missing: [{ name: "blog", reason: "dump_failed" }] }] })).toBe(false);
  expect(saved({ backup: null, backups: [] })).toBe(true);
  expect(saved({ backup: null, backups: [], overdue: true })).toBe(false);
});

it("offers the newest good backup to take away, and else the newest that has a file", () => {
  const bad = backup(8, backupsNow, { test: "failed" });
  const none = backup(9, backupsNow, { file_bytes: null });
  expect(bestToTake([none, bad, ...backups])).toBe(last);
  expect(bestToTake([none, bad, backups[3]])).toBe(bad);
  expect(bestToTake([none])).toBeUndefined();
});

it("knows whether the newest backup was taken away with a database in it, whatever day it is", () => {
  const taken = (id: string, database = "storefront", at = "2026-12-24T23:59:00Z") => takenWith(database, { ...calm, downloaded: { backup_id: id, at } });
  expect(taken(last.id)).toBe(last);
  expect(taken(backups[1].id)).toBeUndefined();
  expect(taken(last.id, "metrics")).toBeUndefined();
  expect(takenWith("storefront", { ...calm, downloaded: null })).toBeUndefined();
  // The deletion of a database asks for the one that was tested, and not for one that came later that day.
  const later = { ...calm, backups: [severalADay[1], ...backups], downloaded: { backup_id: last.id, at: backupsNow } };
  expect(takenWith("storefront", later)).toBe(last);
  expect(takenWith("storefront", { ...later, drop_backup_id: "" })).toBeUndefined();
  expect(takenWith("storefront", { ...calm, backups: [], downloaded: null })).toBeUndefined();
});
