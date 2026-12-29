import { describe, expect, it } from "vitest";
import type { CareAction, CarePackage, CareRun, CareService, CareState } from "../../api/server";
import {
  chosenPackages,
  lookFailure,
  memoryWait,
  isBusy,
  isExtensionAction,
  refusedDatabases,
  restartedBy,
  runFailure,
  runFailureTitle,
  runNote,
  runResult,
  runShare,
  runStep,
  runTitle,
  sameStart,
  takesConsoleAway,
  unmarkedNames,
  updatesSentence,
} from "./careText";
import { plainText } from "./words";

const run = (more: Partial<CareRun>): CareRun => ({
  id: "1",
  action: "update",
  running: false,
  waiting: false,
  step: "",
  failed: "",
  started_at: null,
  ended_at: null,
  ...more,
});
const pack = (name: string, security: boolean, ...restarts: CareService[]): CarePackage => ({ name, from: "1", to: "2", security, restarts });

it("finds what is different in a new version, from the start of the number that changed", () => {
  const changed = (from: string, to: string) => to.slice(sameStart(from, to));
  expect(changed("3.0.13-0ubuntu3.5", "3.0.13-0ubuntu3.6")).toBe("6");
  expect(changed("18.0-1.pgdg24.04+3", "18.1-1.pgdg24.04+2")).toBe("1-1.pgdg24.04+2");
  expect(changed("2.9", "2.10")).toBe("10");
  expect(changed("2.10", "2.11")).toBe("11");
  expect(changed("2024a-3", "2024b-0")).toBe("2024b-0");
  expect(changed("1:2.3", "1:2.3.1")).toBe("3.1");
  expect(changed("9", "10")).toBe("10");
});

it("leaves out what was not chosen, and names what would go down in the order of the console", () => {
  const packages = [pack("curl", true), pack("tzdata", false), pack("containerd.io", false, "redis"), pack("postgresql-18", true, "postgresql")];
  const names = (...choice: ["all" | "security", boolean]) => chosenPackages(packages, ...choice).map(({ name }) => name);
  expect(names("all", false)).toEqual(["curl", "tzdata"]);
  expect(names("security", false)).toEqual(["curl"]);
  expect(names("security", true)).toEqual(["curl", "postgresql-18"]);
  expect(names("all", true)).toHaveLength(4);
  expect(restartedBy(packages)).toEqual(["postgresql", "redis"]);
  expect(restartedBy([{ ...packages[0], restarts: null }])).toEqual([]);
});

it("counts the updates in one sentence", () => {
  const say = (package_count: number, security_count: number) => updatesSentence({ package_count, security_count, release: { newer: false } } as CareState);
  expect(say(0, 0)).toBe("Everything is up to date.");
  expect(updatesSentence({ package_count: 0, security_count: 0, release: { newer: true, latest: "1.4.0" } } as CareState)).toBe(
    "The system is up to date. Redgres 1.4.0 is out.",
  );
  // Nobody may take the patch of Redis as done when Redis did not answer.
  const unknown = { package_count: 0, security_count: 0, redis_unknown: true } as CareState;
  expect(updatesSentence({ ...unknown, release: { newer: false } } as CareState)).toBe("The system is up to date. Whether Redis needs an update is not known.");
  expect(updatesSentence({ ...unknown, release: { newer: true, latest: "1.4.0" } } as CareState)).toBe(
    "The system is up to date. Whether Redis needs an update is not known. Redgres 1.4.0 is out.",
  );
  // Nor when the last look was made by the Redgres from before an upgrade.
  const old = { package_count: 0, security_count: 0, outdated: true, services: ["redis"], release: { newer: false } } as unknown as CareState;
  expect(updatesSentence(old)).toBe("The system is up to date. Whether Redis needs an update is not known.");
  expect(updatesSentence({ ...old, services: ["postgresql"] })).toBe("Everything is up to date.");
  expect(say(1, 1)).toBe("1 security update is waiting.");
  expect(say(1, 0)).toBe("1 update is waiting. It is not about security.");
  expect(say(3, 0)).toBe("3 updates are waiting, none of them for security.");
  expect(say(14, 7)).toBe("14 updates are waiting, 7 of them for security.");
  expect(say(4, 4)).toBe("4 updates are waiting, all for security.");
});

it("does not call an update harmless when nobody says what it is for", () => {
  const say = (...names: string[]) =>
    updatesSentence({ package_count: names.length, security_count: 0, packages: names.map((name) => pack(name, false)) } as unknown as CareState);
  expect(say("postgresql-18")).toBe("1 update is waiting.");
  expect(say("tzdata", "docker-ce")).toBe("2 updates are waiting. None of them is marked as a security update.");
  const names = (...all: string[]) => unmarkedNames(all.map((name) => pack(name, false)));
  expect(names("cloudflared", "containerd.io", "docker-ce", "libpq5", "postgresql-18", "tzdata")).toEqual(["PostgreSQL", "Docker", "cloudflared"]);
  expect(unmarkedNames([pack("postgresql-18", true)])).toEqual([]);
});

it("knows when silence is what everybody expects", () => {
  expect([run({ action: "reboot" }), run({ action: "upgrade" }), run({ action: "restart", service: "tunnel" })].map(takesConsoleAway)).toEqual([
    true,
    true,
    true,
  ]);
  expect([run({}), run({ action: "restart", service: "redis" })].map(takesConsoleAway)).toEqual([false, false]);
});

it("tells how an action went", () => {
  expect(runResult(run({ updated: 12 }), true)).toBe("12 updates installed. The server needs a restart to use all of them.");
  expect(runResult(run({ updated: 0 }), false)).toBe("There was nothing left to install.");
  expect(runResult(run({ action: "clean", freed: 1.5 * 1024 ** 3 }), false)).toBe("1.5\u00a0GB freed.");
  expect(runResult(run({ action: "clean", freed_memory: 2 * 1024 ** 3 }), false)).toBe("2\u00a0GB of memory freed.");
  expect(runResult(run({ action: "clean", freed: 1024 ** 3, freed_memory: 2 * 1024 ** 3 }), false)).toBe(
    "1\u00a0GB on the disk and 2\u00a0GB of memory freed.",
  );
  expect(runResult(run({ action: "clean", removed: 1 }), false)).toBe("The clean-up is done.");
  expect(runResult(run({ action: "clean" }), false)).toBe("There was nothing left to remove.");
  expect(runResult(run({ action: "restart", service: "redis" }), false)).toBe("Redis was restarted and answers again.");
  expect(runResult(run({ action: "reboot" }), false)).toBe("The server was restarted and is back.");
  expect(runResult(run({ action: "upgrade", version: "1.4.0" }), false)).toBe("Redgres 1.4.0 is installed.");
  expect(runStep(run({ waiting: true }))).toBe("The server begins within some seconds.");
  const waits = (extra: Partial<CareRun>) => runStep(run({ running: true, step: "backup", ...extra }));
  expect(waits({})).toBe("A backup is running. The update goes on when it is done.");
  expect(waits({ action: "restart", service: "postgresql" })).toBe("A backup is running. PostgreSQL restarts when it is done.");
  expect(waits({ action: "restart", service: "redis" })).toBe("A backup is running. Redis restarts when it is done.");
  expect(waits({ action: "reboot" })).toBe("A backup is running. The server restarts when it is done.");
  expect(runStep(run({ running: true, step: "a step of tomorrow" }))).toBe("The server is at work.");
  expect(runTitle(run({ action: "a thing of tomorrow" as CareAction }))).toBe("Working");
});

const reasons = [
  "invalid_request",
  "packages_busy",
  "changed",
  "offline",
  "no_space",
  "packages_failed",
  "service_failed",
  "redis_failed",
  "redis_data",
  "redis_down",
  "redis_busy",
  "upgrade_failed",
  "too_soon",
  "restore_running",
  "interrupted",
  "not_supported",
  "internal",
  "not_started",
];

describe("a clean-up that did not do all of it", () => {
  const some = { action: "clean", removed: 3, freed: 412 * 1024 ** 2, freed_memory: 2 * 1024 ** 3 } as const;

  it("says what was freed all the same, the memory too, whatever went wrong", () => {
    for (const failed of ["packages_busy", "changed", "no_space", "packages_failed", "service_failed", "interrupted", "internal"]) {
      for (const place of ["stats", "updates"] as const) {
        const { text } = runFailure(run({ ...some, failed }), place);
        expect(text, failed).toContain("412\u00a0MB");
        expect(text, failed).toContain("2\u00a0GB of memory");
        expect(text, failed).not.toMatch(/nothing was|undefined| {2}|\.\./);
      }
      expect(runFailureTitle(run({ ...some, failed }))).toBe("Cleaning up worked only in part");
      expect(runFailureTitle(run({ action: "clean", failed }))).toBe("Cleaning up did not work");
    }
    expect(runFailure(run({ ...some, failed: "packages_busy" }), "stats").text).toBe(
      "Something else was being installed on the server the whole time, so not everything was removed. 412\u00a0MB on the disk and 2\u00a0GB of memory were freed. Wait some minutes and try again.",
    );
    expect(runFailure(run({ ...some, failed: "no_space" })).text).toBe(
      "The disk was too full to remove the packages. 2\u00a0GB of memory were freed, and 412\u00a0MB of files are gone, so there is more room for a second try.",
    );
    expect(runFailure(run({ action: "clean", failed: "no_space", freed_memory: 2 * 1024 ** 3 }))).toEqual({
      text: "The disk is too full even for a clean-up, so only 2\u00a0GB of memory were freed, which makes no room on the disk. Delete something large first.",
      next: "disk",
    });
  });

  it("offers a second try on Live stats where one makes sense", () => {
    const next = (failed: string, more = {}) => runFailure(run({ action: "clean", failed, ...more }), "stats").next;
    expect(["too_soon", "changed", "packages_busy", "interrupted", "internal"].map((failed) => next(failed))).toEqual(Array(5).fill("clean"));
    expect(next("no_space", { freed: 1 })).toBe("clean");
    // The same would happen again, or the way leads elsewhere.
    expect(["no_space", "packages_failed", "service_failed", "not_started", "not_supported"].map((failed) => next(failed))).toEqual([
      "disk",
      "output",
      "logs",
      "helper",
      null,
    ]);
    // Updates and clean-up has its list on the same page, and the memory is not in it.
    expect(runFailure(run({ action: "clean", failed: "too_soon" })).next).toBeNull();
  });

  it("says that the memory was left out", () => {
    const left = run({ action: "clean", freed: 412 * 1024 ** 2, left_out: ["memory"] });
    expect(runResult(left, false)).toBe("412\u00a0MB freed.");
    expect(runNote(left)).toBe("The memory was left out, because it had been freed less than ten minutes before.");
  });
});

it("says what was installed all the same when Redis was not", () => {
  const tell = (failed: string, updated: number) => runFailure(run({ failed, updated, databases: true }));
  expect(tell("redis_failed", 3)).toEqual({
    text: "3 updates are installed, but Redis could not be updated. It goes on with the version from before, and its keys and users are as they were. The output says why.",
    next: "output",
  });
  expect(tell("redis_failed", 0).text).toMatch(/^Redis could not be updated, so nothing was installed\. It goes on with the version from before/);
  // Then the version from before is no help, and nobody may read that it is.
  for (const [updated, begin] of [
    [3, "3 updates are installed, but Redis could"],
    [0, "Redis could"],
  ] as const) {
    expect(tell("redis_down", updated)).toEqual({
      text: `${begin} not be updated, and the version from before did not come back as it should. Applications may get no answer from Redis. Its data is still on the disk. The output says why. Read it first, then choose Look again: the server tries once more to bring Redis back.`,
      next: "output",
    });
  }
  const data =
    "Redis does not start, because it cannot read its data. A power cut or a broken disk can damage it. Until it runs, applications get no answer from it. Restore Redis from a backup under Backup and restore, or repair its data on the server.";
  expect(runFailure(run({ action: "restart", service: "redis", failed: "redis_data" }))).toEqual({ text: data, next: "redis-data" });
  expect(tell("redis_data", 2).text).toBe(`2 updates are installed, but ${data}`);
  expect(tell("redis_busy", 1).text).toMatch(
    /^1 update is installed, but Redis was not updated, because a backup or a restore was running\. Try again when it is done\./,
  );
  expect(tell("redis_busy", 0).text).toMatch(/^Redis was not updated, because/);
  expect(runFailureTitle(run({ failed: "redis_busy", updated: 1 }))).toBe("Installing updates worked only in part");
  expect(runFailureTitle(run({ failed: "redis_busy" }))).toBe("Installing updates did not work");
  expect(tell("offline", 0).text).toMatch(/^The package servers or Docker Hub did not answer, or a package source/);
});

it("counts the pause of the memory in minutes that make up the whole of it", () => {
  const minute = 60_000;
  expect([10 * minute, 9 * minute + 1, 9 * minute, 6.4 * minute, minute, 1, 0].map(memoryWait)).toEqual([
    { ago: "just now", again: "10 minutes" },
    { ago: "just now", again: "10 minutes" },
    { ago: "1 minute ago", again: "9 minutes" },
    { ago: "3 minutes ago", again: "7 minutes" },
    { ago: "9 minutes ago", again: "1 minute" },
    { ago: "9 minutes ago", again: "1 minute" },
    { ago: "9 minutes ago", again: "1 minute" },
  ]);
});

it("says why the chart stays the same after memory was freed", () => {
  expect(runNote(run({ action: "clean", freed_memory: 1024 }))).toBe("The memory chart does not count these copies of files, so it looks the same as before.");
  expect(runNote(run({ action: "clean", freed: 1024 }))).toBe("");
});

it("has its own words and a next step for every reason, whatever the action was", () => {
  const actions: CareAction[] = ["check", "update", "clean", "restart", "reboot", "upgrade"];
  for (const action of actions) {
    const texts = reasons.map((failed) => runFailure(run({ action, failed, service: action === "restart" ? "redis" : "" })).text);
    expect(new Set(texts).size).toBe(reasons.length);
    for (const text of texts) {
      expect(text).not.toMatch(/undefined|_| {2}/);
      expect(text).toMatch(/[.:]$/);
    }
  }
  expect(runFailure(run({ failed: "no_space" })).next).toBe("clean");
  // A clean-up cannot be told to clean up first.
  expect(runFailure(run({ action: "clean", failed: "no_space" }))).toEqual({
    text: "The disk is too full even for a clean-up, so nothing was removed. Delete something large first.",
    next: "disk",
  });
  expect(runFailure(run({ action: "clean", failed: "no_space", freed: 412 * 1024 ** 2 }))).toEqual({
    text: "The disk was too full to remove the packages. 412\u00a0MB of files are gone, so there is more room for a second try.",
    next: "clean",
  });
  expect(runFailure(run({ action: "clean", failed: "changed" })).text).toContain("The list on this page is new.");
  expect(runFailure(run({ action: "clean", failed: "changed" }), "stats")).toEqual({
    text: "Something had changed on the server since the last look, so nothing was removed. Choose again from what is there now.",
    next: "clean",
  });
  expect(runFailure(run({ action: "clean", failed: "too_soon" })).text).toMatch(/^The memory was freed less than ten minutes ago/);
  // The program that says "offline" cannot tell a silent server from a source without its key.
  expect(runFailure(run({ failed: "offline" }))).toEqual({
    text: "The package servers did not answer, or a package source of this server is broken, so nothing was installed. The output names it.",
    next: "output",
  });
  expect(runFailure(run({ action: "upgrade", failed: "offline" })).text).toMatch(/^GitHub did not answer, .* Check the internet connection/);
  expect(runFailure(run({ failed: "not_started" })).next).toBe("helper");
  expect(runFailure(run({ action: "restart", service: "postgresql", failed: "service_failed" }))).toEqual({
    text: "PostgreSQL did not come back. Its log says why.",
    next: "logs",
  });
  expect(runFailure(run({ failed: "a reason of tomorrow" })).text).toContain("gave no reason");
  expect(new Set(["offline", "packages_busy", "no_space", "packages_failed", "internal"].map((failed) => lookFailure(failed))).size).toBe(5);
});

describe("the extensions of PostgreSQL", () => {
  /** As text: the name of a database is apart in them. */
  const title = (run: CareRun) => plainText(runTitle(run));
  const result = (...args: Parameters<typeof runResult>) => plainText(runResult(...args));
  const failure = (...args: Parameters<typeof runFailure>) => ({ ...runFailure(...args), text: plainText(runFailure(...args).text) });
  const install = (more: Partial<CareRun> = {}) => run({ action: "extension-install", extension: "vector", ...more });
  const turnOn = (more: Partial<CareRun> = {}) => run({ action: "extension-on", extension: "vector", database: "shop", ...more });
  const turnOff = (more: Partial<CareRun> = {}) => turnOn({ action: "extension-off", ...more });
  const load = (more: Partial<CareRun> = {}) => run({ action: "extension-load", extension: "pg_stat_statements", ...more });

  const update = (targets: string[], more: Partial<CareRun> = {}) =>
    run({ action: "extension-update", extension: "vector", version: "1.0.0", targets, total: targets.length, ...more });

  it("are five actions of their own", () => {
    const own: CareAction[] = ["extension-install", "extension-on", "extension-off", "extension-load", "extension-update"];
    const all: CareAction[] = ["check", "update", "clean", "restart", "reboot", "upgrade", ...own];
    expect(all.filter(isExtensionAction)).toEqual(own);
  });

  it("name the databases of an update, or how many there are, and count them", () => {
    expect(title(update(["shop"]))).toBe("Updating pgvector in shop");
    expect(title(update(["blog", "crm", "shop"]))).toBe("Updating pgvector in 3 databases");
    expect(result(update(["shop"]), false)).toBe("pgvector has version 1.0.0 in shop now.");
    expect(result(update(["blog", "crm", "shop"]), false)).toBe("pgvector has version 1.0.0 in 3 databases now.");
    // A record without names still reads as a sentence.
    expect(title(run({ action: "extension-update" }))).toBe("Updating an extension");

    expect(runShare(update(["blog", "crm", "shop"], { running: true, step: "database", done: 1 }))).toEqual({
      label: "Databases",
      value: 1,
      of: 3,
      text: "Done with 1 of 3",
    });
    // Of a single one there is nothing to count.
    expect(runShare(update(["shop"], { running: true, step: "database" }))).toBeUndefined();
    expect(runShare(update(["blog", "shop"], { waiting: true }))).toBeUndefined();
    expect(runStep(update(["shop"], { running: true, step: "database" }))).toBe("Bringing in the new version of its types and functions.");
  });

  it("say why an update did not work, and what to do", () => {
    expect(failure(update(["shop"], { failed: "still_used" }))).toEqual({
      text: "A view or a function in the database shop uses a part of pgvector that the update replaces, so nothing was changed. The output names it. Keep its definition, remove it, update pgvector, and make it again.",
      next: "output",
    });
    expect(failure(update(["shop"], { failed: "no_update_path" }))).toEqual({
      text: "pgvector brings no way from the version in the database shop to the new one, so nothing was changed. The documentation says what is left to do.",
      next: "by-hand",
    });
    expect(failure(update(["shop"], { failed: "restart_first" }))).toEqual({
      text: "PostgreSQL itself was updated and still runs the version from before. The new pgvector may not fit that one, so nothing was changed. Restart PostgreSQL on Updates and clean-up first, then update pgvector again.",
      next: "restart",
    });
    expect(failure(update(["shop"], { failed: "own_functions" }))).toEqual({
      text: "The database shop has functions or types of the project beside pgvector, or a table of pgvector belongs to the project. PostgreSQL could run them with full rights during the update, so nothing was changed. The documentation says how to update by hand.",
      next: "by-hand",
    });
    // One reason for all of them.
    expect(failure(update(["blog", "shop"], { failed: "own_functions" })).text).toMatch(
      /^The databases have functions or types of the project beside pgvector,/,
    );
    expect(failure(update(["blog", "shop"], { failed: "database_busy" })).text).toMatch(/^Something else was still at work in the databases,/);
    expect(
      refusedDatabases(
        update(["blog", "shop"], { failed: "database_busy", refused: ["blog", "shop"].map((database) => ({ database, failed: "database_busy" })) }),
      ),
    ).toEqual([]);
  });

  it("say which databases keep their version when an update worked in some", () => {
    const some = update(["blog", "crm", "geo", "shop", "wiki"], {
      failed: "some_databases",
      done: 5,
      refused: [
        { database: "crm", failed: "still_used" },
        { database: "geo", failed: "database_busy" },
        { database: "wiki", failed: "still_used" },
      ],
    });
    expect(plainText(runFailureTitle(some))).toBe("Updating pgvector in 5 databases worked only in part");
    expect(failure(some)).toEqual({
      text: "2 of 5 databases have version 1.0.0 now. The others keep the version they had, and work as before.",
      next: "output",
    });
    expect(refusedDatabases(some)).toEqual([
      { databases: ["crm", "wiki"], reason: "a view or a function uses a part that the update replaces" },
      { databases: ["geo"], reason: "something else was at work in it" },
    ]);

    const none = { ...some, targets: ["crm", "geo", "wiki"], refused: [...some.refused!.slice(0, 2), { database: "wiki", failed: "no_update_path" }] };
    expect(plainText(runFailureTitle(none))).toBe("Updating pgvector in 3 databases did not work");
    expect(failure(none)).toEqual({ text: "Nothing was changed, for more than one reason.", next: "by-hand" });
    // A reason of tomorrow still gives a sentence.
    expect(refusedDatabases({ ...some, refused: [{ database: "crm", failed: "else" }] })).toEqual([{ databases: ["crm"], reason: "PostgreSQL refused it" }]);
  });

  it("say how far an update came that was cut off", () => {
    const cut = update(["blog", "crm", "shop"], { failed: "interrupted", done: 2, refused: [{ database: "crm", failed: "still_used" }] });
    expect(plainText(runFailureTitle(cut))).toBe("Updating pgvector in 3 databases worked only in part");
    expect(failure(cut).text).toBe(
      "It was cut off before its end, because the server or its helper stopped. 1 database had the new version by then. No database is left in between. Look at the versions in the list and start the rest again.",
    );
    expect(failure(update(["shop"], { failed: "interrupted" })).text).toBe(
      "It was cut off before its end, because the server or its helper stopped. No database is left in between. Look at the versions in the list and start the rest again.",
    );
  });

  it("name the extension as people do, and the database as the server wrote it", () => {
    expect(title(install())).toBe("Installing pgvector");
    expect(title(turnOn())).toBe("Turning on pgvector in shop");
    expect(title(turnOff())).toBe("Turning off pgvector in shop");
    expect(title(load())).toBe("Restarting PostgreSQL to load pg_stat_statements");
    expect(title(run({ action: "extension-install", extension: "postgis" }))).toBe("Installing PostGIS");
    // A name that could turn the line around is shown without that power.
    expect(title(turnOn({ database: "sh\u202eop" }))).toBe("Turning on pgvector in sh\ufffdop");
    // A record without names still reads as a sentence.
    expect(title(run({ action: "extension-on" }))).toBe("Turning on an extension");
    expect(result(run({ action: "extension-off" }), false)).toBe("The extension is off.");
  });

  it("keep the name of the database apart from the words, so that it wraps where a name may", () => {
    const long = "customer_relationship_management_and_billing_of_the_year_2026";
    expect(runTitle(turnOn({ database: long }))).toEqual(["Turning on pgvector", " in ", [long]]);
    expect(runResult(turnOff({ database: long }), false)).toEqual(["pgvector is off", " in ", [long], "."]);
    for (const failed of ["in_use", "own_functions", "database_busy", "database_refused"]) {
      expect(runFailure(turnOff({ database: long, failed })).text, failed).toContainEqual([long]);
      expect(runFailureTitle(turnOff({ database: long, failed })), failed).toContainEqual([long]);
    }
  });

  it("say at every step what happens to PostgreSQL, and never speak of updates", () => {
    const stepsOf = (base: CareRun, ...steps: string[]) => steps.map((step) => runStep({ ...base, running: true, step }));
    expect(stepsOf(install(), "looking", "downloading", "installing", "checking")).toEqual([
      "Asking the package sources what it brings now.",
      "Loading the packages.",
      "The packages are being set up. PostgreSQL keeps running.",
      "Checking that PostgreSQL offers it now.",
    ]);
    expect(stepsOf(turnOn(), "looking", "database", "checking")).toEqual([
      "Asking PostgreSQL about the database.",
      "Adding its types and functions to the database.",
      "Checking that it is on.",
    ]);
    expect(stepsOf(turnOff(), "database", "checking")).toEqual(["Taking its types and functions out of the database.", "Checking that it is off."]);
    expect(stepsOf(load(), "looking", "backup", "restarting", "checking")).toEqual([
      "Checking the setting before anything restarts.",
      "A backup is running. PostgreSQL restarts when it is done.",
      "PostgreSQL restarts. All databases are away for some seconds.",
      "Asking PostgreSQL whether it has loaded the library.",
    ]);
    // What all actions share keeps its words.
    expect(runStep(install({ running: true, step: "waiting" }))).toBe("Another program installs packages right now. This goes on when it is done.");
    expect(runStep(turnOn({ waiting: true }))).toBe("The server begins within some seconds.");
    expect(runStep(turnOn({ running: true, step: "a step of tomorrow" }))).toBe("The server is at work.");
    expect([install(), turnOn(), turnOff(), load()].map(takesConsoleAway)).toEqual([false, false, false, false]);
    expect(isBusy(turnOn({ waiting: true }))).toBe(true);
  });

  it("tell how each went, and what comes next", () => {
    expect(result(install(), false)).toBe("pgvector is installed. Choose Databases in its row on the page Extensions to turn it on.");
    expect(result(turnOn(), false)).toBe("pgvector is on in shop.");
    expect(result(turnOff(), false)).toBe("pgvector is off in shop.");
    expect(result(load(), true)).toBe("PostgreSQL was restarted and has loaded pg_stat_statements. It can be turned on in a database now.");
    // On the page Extensions itself nobody has to be told where the rows are.
    expect(result(install(), false, "extensions")).toBe("pgvector is installed. Choose Databases in its row to turn it on.");
    expect(failure(turnOn({ failed: "not_installed" }), "extensions").text).toBe(
      "The files of pgvector are not on this server, so nothing was changed. Install it first.",
    );
    expect(failure(run({ action: "extension-on", extension: "pg_stat_statements", failed: "not_loaded" }), "extensions").text).toBe(
      "PostgreSQL has not loaded the library of pg_stat_statements, so it was not turned on. Choose Restart PostgreSQL in its row first.",
    );
  });

  it("count an installation in packages, first what is downloaded and then what is installed", () => {
    const share = (more: Partial<CareRun>) => runShare(install({ running: true, step: "downloading", total: 24, ...more }));
    expect(share({ done: 3 })).toEqual({ label: "Packages", value: 3, of: 24, text: "Downloaded 3 of 12" });
    expect(share({})).toEqual({ label: "Packages", value: 0, of: 24, text: "Downloaded 0 of 12" });
    expect(share({ done: 12 })?.text).toBe("Downloaded 12 of 12");
    expect(share({ done: 12, step: "installing" })).toEqual({ label: "Packages", value: 12, of: 24, text: "Installed 0 of 12" });
    expect(share({ done: 15, step: "installing" })).toEqual({ label: "Packages", value: 15, of: 24, text: "Installed 3 of 12" });
    expect(share({ done: 24, step: "checking" })?.text).toBe("Installed 12 of 12");
    expect(share({ done: 2, total: 2, step: "installing" })?.text).toBe("Installed 1 of 1");
    // More than everything is everything, and less than nothing is nothing.
    expect(share({ done: 99, step: "installing" })).toMatchObject({ value: 24, text: "Installed 12 of 12" });
    expect(share({ done: -4 })).toMatchObject({ value: 0, text: "Downloaded 0 of 12" });
  });

  it("draw no bar for what the server does not count", () => {
    expect(runShare(install({ running: true, step: "looking" }))).toBeUndefined();
    expect(runShare(install({ running: true, total: 0, done: 0 }))).toBeUndefined();
    expect(runShare(install({ waiting: true, total: 24 }))).toBeUndefined();
    expect(runShare(turnOn({ running: true, total: 24, done: 3 }))).toBeUndefined();
    expect(runShare(run({ action: "update", running: true, total: 24, done: 3 }))).toBeUndefined();
  });

  const ownReasons = [
    "not_installed",
    "not_loaded",
    "in_use",
    "own_functions",
    "database_busy",
    "database_refused",
    "postgres_down",
    "preload_elsewhere",
    "preload_failed",
    "preload_refused",
    "backup_running",
  ];

  it("have a sentence for every reason of their own and for every reason of the job", () => {
    for (const base of [install(), turnOn(), turnOff(), load()]) {
      const all = [...reasons, ...ownReasons];
      const texts = all.map((failed) => failure({ ...base, failed }).text);
      expect(new Set(texts).size, base.action).toBe(all.length);
      for (const text of texts) {
        // The one setting of PostgreSQL that is named has underscores of its own.
        expect(text.replaceAll("shared_preload_libraries", "it").replaceAll("pg_stat_statements", "it")).not.toMatch(/undefined|_| {2}|—|–/);
        expect(text).toMatch(/[.:]$/);
        expect(text).not.toMatch(/is unavailable|\bDrop\b|\bTruncate\b/);
      }
      expect(plainText(runFailureTitle({ ...base, failed: "internal" }))).toBe(`${title(base)} did not work`);
    }
  });

  it("say after every refusal that nothing was changed, and lead to what helps", () => {
    expect(failure(turnOn({ failed: "not_installed" }))).toEqual({
      text: "The files of pgvector are not on this server, so nothing was changed. Install it on the page Extensions first.",
      next: null,
    });
    expect(failure(run({ action: "extension-on", extension: "pg_stat_statements", database: "shop", failed: "not_loaded" }))).toEqual({
      text: "PostgreSQL has not loaded the library of pg_stat_statements, so it was not turned on. Choose Restart PostgreSQL in its row on the page Extensions first.",
      next: null,
    });
    expect(failure(turnOff({ failed: "in_use" }))).toEqual({
      text: "Something in the database shop still uses pgvector, so nothing was changed. The output names what it is. If you need what is in it, leave pgvector on. If not, change or remove it first, then turn pgvector off again.",
      next: "output",
    });
    expect(failure(run({ action: "extension-on", extension: "postgis", database: "shop", failed: "own_functions" }))).toEqual({
      text: "The database shop has functions or types of its own in the schema public, and PostgreSQL could run them with full rights while it adds PostGIS. So nothing was changed. The documentation says how to add it by hand.",
      next: "by-hand",
    });
    expect(failure(turnOn({ failed: "database_busy" }))).toEqual({
      text: "Something else was still at work in the database shop, for example a long query or a migration, so nothing was changed. Try again when it is done.",
      next: null,
    });
    expect(failure(turnOn({ failed: "database_refused" }))).toEqual({
      text: "PostgreSQL refused it, so nothing was changed in the database shop. The output says why.",
      next: "output",
    });
    expect(failure(turnOn({ failed: "postgres_down" }))).toEqual({
      text: "PostgreSQL does not answer, so nothing was changed. Its log says why.",
      next: "logs",
    });
    expect(failure(load({ failed: "preload_elsewhere" }))).toEqual({
      text: "shared_preload_libraries was set by hand on this server, and Redgres leaves it alone. So nothing was changed, and PostgreSQL was not restarted. Add pg_stat_statements there yourself: the documentation says how.",
      next: "by-hand",
    });
    // The settings of others are in the way: nothing was tried, and PostgreSQL never stopped.
    expect(failure(load({ failed: "preload_refused" }))).toEqual({
      text: "PostgreSQL did not restart, and nothing was changed. The output says why: other lines of its settings are wrong or wait for a restart, or the settings file could not be written. Correct a wrong line first. Then restart PostgreSQL by itself on Updates and clean-up, and load pg_stat_statements again.",
      next: "restart",
    });
    expect(failure(load({ failed: "preload_failed" }))).toEqual({
      text: "PostgreSQL did not start with pg_stat_statements, so the setting was taken back. PostgreSQL runs again as before, without it. The output says why.",
      next: "output",
    });
    expect(failure(load({ failed: "backup_running" }))).toEqual({
      text: "A backup was running the whole time, so nothing was changed. Try again when it is done. Backup and restore shows how far it is.",
      next: null,
    });
    expect(failure(run({ action: "restart", service: "redis", failed: "backup_running" })).text).toMatch(
      /^A backup was running the whole time, so nothing was restarted\./,
    );
    expect(failure(run({ failed: "backup_running" })).text).toMatch(/^A backup was running the whole time, so nothing was installed\./);
    // One that began during an update stops the part that restarts PostgreSQL.
    expect(failure(run({ failed: "backup_running", updated: 2 })).text).toMatch(/^A backup was running the whole time, so not everything was installed\./);
    expect(failure(run({ failed: "restore_running", updated: 2 })).text).toMatch(/^A restore is running, so not everything was installed\./);
  });

  it("use the words of the job where the reason is one of the job", () => {
    expect(failure(install({ failed: "no_space" }))).toEqual({
      text: "The disk has too little room, so nothing was installed. Clean up first, then try again.",
      next: "clean",
    });
    expect(failure(install({ failed: "offline" })).text).toBe(
      "The package servers did not answer, or a package source of this server is broken, so nothing was installed. The output names it.",
    );
    expect(failure(turnOn({ failed: "restore_running" })).text).toMatch(/^A restore is running, so nothing was changed\./);
    expect(failure(load({ failed: "service_failed" }))).toEqual({ text: "PostgreSQL did not come back. Its log says why.", next: "logs" });
    expect(failure(turnOn({ failed: "not_supported" })).text).toBe("This server cannot do that, so nothing was changed.");
    // A database without a name still gives a sentence.
    expect(failure(run({ action: "extension-off", extension: "vector", failed: "in_use" })).text).toMatch(/^Something in the database still uses pgvector,/);
  });
});
