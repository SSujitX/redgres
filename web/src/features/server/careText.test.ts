import { describe, expect, it } from "vitest";
import type { CareAction, CarePackage, CareRun, CareService, CareState } from "../../api/server";
import {
  chosenPackages,
  lookFailure,
  memoryWait,
  restartedBy,
  runFailure,
  runFailureTitle,
  runNote,
  runResult,
  runStep,
  runTitle,
  sameStart,
  takesConsoleAway,
  unmarkedNames,
  updatesSentence,
} from "./careText";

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
  expect(updatesSentence({ ...unknown, release: { newer: false } } as CareState)).toBe(
    "The system is up to date. Whether Redis needs an update is not known.",
  );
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
    updatesSentence({ package_count: names.length, security_count: 0, packages: names.map((name) => (pack(name, false))) } as unknown as CareState);
  expect(say("postgresql-18")).toBe("1 update is waiting.");
  expect(say("tzdata", "docker-ce")).toBe("2 updates are waiting. None of them is marked as a security update.");
  const names = (...all: string[]) => unmarkedNames(all.map((name) => (pack(name, false))));
  expect(names("cloudflared", "containerd.io", "docker-ce", "libpq5", "postgresql-18", "tzdata")).toEqual(["PostgreSQL", "Docker", "cloudflared"]);
  expect(unmarkedNames([pack("postgresql-18", true)])).toEqual([]);
});

it("knows when silence is what everybody expects", () => {
  expect([run({ action: "reboot" }), run({ action: "upgrade" }), run({ action: "restart", service: "tunnel" })].map(takesConsoleAway)).toEqual([true, true, true]);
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
  expect(runStep(run({ running: true, step: "backup" }))).toBe("A backup is running. Redis is updated when it is done.");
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
        expect(text, failed).not.toMatch(/nothing was|undefined|  |\.\./);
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
  for (const [updated, begin] of [[3, "3 updates are installed, but Redis could"], [0, "Redis could"]] as const) {
    expect(tell("redis_down", updated)).toEqual({
      text: `${begin} not be updated, and the version from before did not come back as it should. Applications may get no answer from Redis. Its data is still on the disk. The output says why. Read it first, then choose Look again: the server tries once more to bring Redis back.`,
      next: "output",
    });
  }
  expect(tell("redis_busy", 1).text).toMatch(/^1 update is installed, but Redis was not updated, because a backup or a restore was running\. Try again when it is done\./);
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
      expect(text).not.toMatch(/undefined|_|  /);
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
