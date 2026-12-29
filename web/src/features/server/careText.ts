import type { CareAction, CarePackage, CarePart, CareRun, CareService, CareState, ExtensionAction } from "../../api/server";
import type { ProgressBarProps } from "../../components/ProgressBar";
import { displayText } from "../../text/displayText";
import { countOf, formatCount } from "../../text/formatCount";
import type { Phrase } from "../backups/backupText";
import { extensionName } from "../postgres/extensionText";
import { listOf, plainSize, serviceName } from "./words";

/** What is away while a service restarts, and for how long roughly. */
export const downWith: Record<CareService, string> = {
  postgresql:
    "All databases are away for some seconds, also through PgBouncer. Open connections break, and applications have to connect again.",
  pgbouncer: "Pooled connections, on port 6432, are away for some seconds. Direct ones go on.",
  redis:
    "Redis is away while it starts again and loads its data: some seconds, or longer when it holds many GB. Its keys and users stay, and applications have to connect again.",
  tunnel: "The console and the tools are away on your domain for some seconds. Databases go on. This page waits and comes back by itself.",
  redgres: "This console is away for some seconds, and this page waits for it. Databases go on.",
};

export const parts: Record<CarePart, { name: string; about: string; one: string; many: string }> = {
  downloads: {
    name: "Downloaded packages",
    about: "Installation files of what is installed already. The system loads one again if it needs it.",
    one: "file",
    many: "files",
  },
  packages: {
    name: "Unused packages",
    about: "Old kernels, never the running one, and packages that nothing needs any more.",
    one: "package",
    many: "packages",
  },
  images: {
    name: "Old images",
    about: "Earlier versions of Redis, pgAdmin and Redis Insight that no container uses.",
    one: "image",
    many: "images",
  },
  crashes: {
    name: "Crash reports",
    about: "What the system wrote down about programs that crashed.",
    one: "report",
    many: "reports",
  },
  memory: {
    name: "Memory",
    about:
      "Copies of files, which Linux keeps because reading them again is faster. A program that needs the memory gets it anyway. Right after this, databases read from the disk and are slower for a while.",
    one: "",
    many: "",
  },
};

/** What a clean-up removes from the disk. The memory is given back on Live stats only. */
export const partOrder: CarePart[] = ["downloads", "packages", "images", "crashes"];

/* ------------------------------------------------------------- Versions */

/**
 * Where a new version begins to differ from the one before, at the start of a number or a
 * word, so that only what changed has to be read.
 */
export function sameStart(from: string, to: string): number {
  let at = 0;
  while (at < from.length && at < to.length && from[at] === to[at]) {
    at += 1;
  }
  while (at > 0 && /[\p{L}\p{N}]/u.test(to[at - 1])) {
    at -= 1;
  }
  return at;
}

export function restartsSomething(item: CarePackage): boolean {
  return (item.restarts ?? []).length > 0;
}

/** Which of the updates would be installed. */
export function chosenPackages(packages: CarePackage[], scope: "security" | "all", databases: boolean): CarePackage[] {
  return packages.filter((item) => (scope === "all" || item.security) && (databases || !restartsSomething(item)));
}

/** Their package servers, unlike those of the system, have no list of security updates. */
const unmarked: [RegExp, string][] = [
  [/^(postgresql|libpq)/, "PostgreSQL"],
  [/^pgbouncer/, "PgBouncer"],
  [/^(docker|containerd)/, "Docker"],
  [/^cloudflared/, "cloudflared"],
];

/** Whose updates are waiting without anybody saying whether they are for security. */
export function unmarkedNames(packages: CarePackage[]): string[] {
  return unmarked.filter(([own]) => packages.some((item) => !item.security && own.test(item.name))).map(([, name]) => name);
}

/** The services that go down with these packages, in the order of the console. */
export function restartedBy(packages: CarePackage[]): CareService[] {
  const order = Object.keys(downWith) as CareService[];
  const down = new Set(packages.flatMap((item) => item.restarts ?? []));
  return order.filter((service) => down.has(service));
}

export function namesOf(services: readonly string[]): string {
  return listOf(services.map(serviceName));
}

/* ------------------------------------------------------- The page in words */

/** What stands for the container of Redis among what is held back. A package has no capital letters. */
export const heldRedis = "Redis";

/** What a restart of a Redis without a file for its users does, whatever restarts it. */
export const losesUsers = {
  warning:
    "This Redis keeps its users only in memory. A restart deletes all of them except default, and their applications cannot sign in any more. One command saves them first: see “What to do” at the system updates.",
  agree: "Restart Redis without its users",
};

/** The last look was made by the Redgres from before an upgrade, which did not know the patch that came with it. */
function redisUnseen({ outdated, services, packages }: CareState): boolean {
  return Boolean(outdated && services?.includes("redis") && !packages?.some((item) => item.image));
}

/** Why the list has no update of Redis, when that needs a word. */
export function redisNote(state: CareState, busy: boolean): string | null {
  if (state.redis_unknown) {
    return "Whether Redis needs an update is not known: it did not answer, or it does not run. Look again in a moment.";
  }
  if (state.redis_users_in_memory) {
    return "Redis has a newer version, which has to wait: this Redis keeps its users only in memory, and a restart deletes them. One command puts them into a file first.";
  }
  if (state.held_back.includes(heldRedis)) {
    return "Redis has a newer version, which Redgres does not install: the container is not as the installer made it, and could come back without its data or its users.";
  }
  return redisUnseen(state) && !busy ? "Whether Redis needs an update is not known: no look has worked since Redgres was upgraded." : null;
}

export function updatesSentence(state: CareState): string {
  const { package_count, security_count, packages, held_back, redis_unknown, release } = state;
  if (package_count === 0) {
    if (held_back?.includes(heldRedis)) {
      return "The system is up to date, but Redis is not.";
    }
    const redis = redis_unknown || redisUnseen(state) ? " Whether Redis needs an update is not known." : "";
    const redgres = release.newer && release.latest ? ` Redgres ${release.latest} is out.` : "";
    return redis || redgres ? `The system is up to date.${redis}${redgres}` : "Everything is up to date.";
  }
  const unknown = unmarkedNames(packages ?? []).length > 0;
  if (package_count === 1) {
    return security_count === 1 ? "1 security update is waiting." : `1 update is waiting.${unknown ? "" : " It is not about security."}`;
  }
  const many = `${countOf(package_count, "update")} are waiting`;
  if (security_count === 0) {
    return unknown ? `${many}. None of them is marked as a security update.` : `${many}, none of them for security.`;
  }
  if (security_count === package_count) {
    return `${many}, all for security.`;
  }
  return `${many}, ${security_count} of them for security.`;
}

/* ------------------------------------------------------- Runs in words */

export function isBusy(run: CareRun | null): boolean {
  return run !== null && (run.running || run.waiting);
}

/** The action takes away what this page talks to, so silence is what everybody expects. */
export function takesConsoleAway({ action, service }: CareRun): boolean {
  return action === "reboot" || action === "upgrade" || (action === "restart" && (service === "redgres" || service === "tunnel"));
}

/** The five that are about an extension of PostgreSQL. */
export const extensionActions: readonly CareAction[] = ["extension-install", "extension-on", "extension-off", "extension-load", "extension-update"];

export function isExtensionAction(action: CareAction): action is ExtensionAction {
  return extensionActions.includes(action);
}

/** The extension of a run by the name people know. */
function extensionOf(run: CareRun): string {
  return extensionName(run.extension ?? "") || "an extension";
}

/** The same where a sentence begins with it. */
function subject(run: CareRun): string {
  return extensionName(run.extension ?? "") || "The extension";
}

/** The only database that the run is about, or empty. */
function databaseOf({ database, targets }: CareRun): string {
  return database || (targets?.length === 1 ? targets[0] : "");
}

/** " in shop" or " in 3 databases", or nothing when the run does not name one. */
function inDatabase(run: CareRun): Exclude<Phrase, string> {
  const database = databaseOf(run);
  return database ? [" in ", [database]] : run.targets?.length ? [` in ${countOf(run.targets.length, "database")}`] : [];
}

export function runTitle(run: CareRun): Phrase {
  const extension = extensionOf(run);
  const titles: Record<CareAction, Phrase> = {
    check: "Looking for updates",
    update: "Installing updates",
    clean: "Cleaning up",
    restart: `Restarting ${serviceName(run.service ?? "")}`,
    reboot: "Restarting the server",
    upgrade: `Upgrading Redgres${run.version ? ` to ${run.version}` : ""}`,
    "extension-install": `Installing ${extension}`,
    "extension-on": [`Turning on ${extension}`, ...inDatabase(run)],
    "extension-off": [`Turning off ${extension}`, ...inDatabase(run)],
    "extension-load": `Restarting PostgreSQL to load ${extension}`,
    "extension-update": [`Updating ${extension}`, ...inDatabase(run)],
  };
  return titles[run.action] ?? "Working";
}

const steps: Record<string, string> = {
  waiting: "Another program installs packages right now. This goes on when it is done.",
  looking: "Looking at what there is now.",
  downloading: "Loading the updates.",
  installing: "The updates are being set up. Leave the server on.",
  backup: "A backup is running. The update goes on when it is done.",
  removing: "What nothing needs is being removed.",
  restarting: "Restarting what has to start again.",
  checking: "Checking that everything answers again.",
};

/** The same steps mean something else for an extension: nothing there is an update, and PostgreSQL is what restarts. */
const extensionSteps: Record<ExtensionAction, Record<string, string>> = {
  "extension-install": {
    looking: "Asking the package sources what it brings now.",
    downloading: "Loading the packages.",
    installing: "The packages are being set up. PostgreSQL keeps running.",
    checking: "Checking that PostgreSQL offers it now.",
  },
  "extension-on": {
    looking: "Asking PostgreSQL about the database.",
    database: "Adding its types and functions to the database.",
    checking: "Checking that it is on.",
  },
  "extension-off": {
    looking: "Asking PostgreSQL about the database.",
    database: "Taking its types and functions out of the database.",
    checking: "Checking that it is off.",
  },
  "extension-load": {
    looking: "Checking the setting before anything restarts.",
    backup: "A backup is running. PostgreSQL restarts when it is done.",
    restarting: "PostgreSQL restarts. All databases are away for some seconds.",
    checking: "Asking PostgreSQL whether it has loaded the library.",
  },
  "extension-update": {
    database: "Bringing in the new version of its types and functions.",
    checking: "Checking which version is there now.",
  },
};

export function runStep(run: CareRun): string {
  if (run.waiting) {
    return "The server begins within some seconds.";
  }
  if (run.step === "backup" && (run.action === "restart" || run.action === "reboot")) {
    return `A backup is running. ${run.action === "reboot" ? "The server" : serviceName(run.service ?? "")} restarts when it is done.`;
  }
  const own = isExtensionAction(run.action) ? extensionSteps[run.action][run.step] : undefined;
  return own ?? steps[run.step] ?? "The server is at work.";
}

/**
 * How far an installation is, where the server counts it: every package is one part when it is downloaded and
 * one more when it is installed. An update of an extension counts its databases, where there are several. Nothing
 * else that the server does can be counted, and gets no bar.
 */
export function runShare(run: CareRun): ProgressBarProps | undefined {
  const total = run.total ?? 0;
  if (run.waiting || total <= 0) {
    return undefined;
  }
  const done = Math.min(total, Math.max(0, run.done ?? 0));
  if (run.action === "extension-update" && total > 1) {
    return { label: "Databases", value: done, of: total, text: `Done with ${done} of ${total}` };
  }
  if (run.action !== "extension-install") {
    return undefined;
  }
  const packages = Math.ceil(total / 2);
  const installing = run.step === "installing" || done > packages;
  return {
    label: "Packages",
    value: done,
    of: total,
    text: installing ? `Installed ${Math.max(0, done - packages)} of ${packages}` : `Downloaded ${Math.min(done, packages)} of ${packages}`,
  };
}

export function runResult(run: CareRun, rebootNeeded: boolean, place: RunPlace = "updates"): Phrase {
  switch (run.action) {
    case "update":
      return `${run.updated ? `${countOf(run.updated, "update")} installed.` : "There was nothing left to install."}${
        rebootNeeded ? " The server needs a restart to use all of them." : ""
      }`;
    case "clean":
      if (run.freed_memory) {
        return `${run.freed ? `${plainSize(run.freed)} on the disk and ` : ""}${plainSize(run.freed_memory)} of memory freed.`;
      }
      return run.freed ? `${plainSize(run.freed)} freed.` : run.removed ? "The clean-up is done." : "There was nothing left to remove.";
    case "restart":
      return `${serviceName(run.service ?? "")} was restarted and answers again.`;
    case "reboot":
      return "The server was restarted and is back.";
    case "upgrade":
      return `Redgres ${run.version ?? ""} is installed.`.replace("  ", " ");
    case "extension-install":
      return `${subject(run)} is installed. Choose Databases in its row${place === "extensions" ? "" : " on the page Extensions"} to turn it on.`;
    case "extension-on":
      return [`${subject(run)} is on`, ...inDatabase(run), "."];
    case "extension-off":
      return [`${subject(run)} is off`, ...inDatabase(run), "."];
    case "extension-load":
      return `PostgreSQL was restarted and has loaded ${extensionOf(run)}. It can be turned on in a database now.`;
    case "extension-update":
      return [`${subject(run)} has version ${displayText(run.version ?? "")}`, ...inDatabase(run), " now."];
    default:
      return "The server was looked at.";
  }
}

/** What the result leaves open, or empty. */
export function runNote(run: CareRun): string {
  if (run.left_out?.includes("memory")) {
    return "The memory was left out, because it had been freed less than ten minutes before.";
  }
  return run.action === "clean" && run.freed_memory
    ? "The memory chart does not count these copies of files, so it looks the same as before."
    : "";
}

/** So long the memory has to wait after it was freed. The server decides, this is only for the words. */
const memoryPause = 10;

/** When the memory was freed and when that is possible again. The two always make up the whole pause. */
export function memoryWait(leftMs: number): { ago: string; again: string } {
  const left = Math.min(memoryPause, Math.max(1, Math.ceil(leftMs / 60_000)));
  return { ago: left === memoryPause ? "just now" : `${countOf(memoryPause - left, "minute")} ago`, again: countOf(left, "minute") };
}

export const startHelper = "sudo systemctl enable --now redgres-care.path redgres-care.timer redgres-care.service";

/** Where a failure leads the owner next. */
export type NextStep = "logs" | "output" | "helper" | "clean" | "disk" | "by-hand" | "redis-data" | "restart" | null;
/** The page that tells it. Live stats has no lists, but the window of Free up space. On Extensions the row is there. */
export type RunPlace = "updates" | "stats" | "extensions";

/** "412 MB on the disk and 2 GB of memory were freed.", or empty. */
function freedAnyway({ action, freed, freed_memory }: CareRun): string {
  const what = [freed ? `${plainSize(freed)} on the disk` : "", freed_memory ? `${plainSize(freed_memory)} of memory` : ""].filter(Boolean);
  return action === "clean" && what.length > 0 ? `${listOf(what)} were freed` : "";
}

/** A clean-up goes on after an error, and Redis comes after the packages, so a part of the work can be done. */
function inPart(run: CareRun): boolean {
  const { action, removed, freed, freed_memory, updated } = run;
  return (action === "clean" && Boolean(removed || freed || freed_memory)) || (action === "update" && Boolean(updated)) || updatedIn(run) > 0;
}

/** In how many databases an extension got its new version, although it did not work in all. */
function updatedIn({ action, failed, targets, refused, done }: CareRun): number {
  if (action !== "extension-update" || failed === "") {
    return 0;
  }
  // Where it was cut off, only those count that it came to.
  const reached = failed === "some_databases" ? (targets?.length ?? 0) : Math.min(done ?? 0, targets?.length ?? 0);
  return Math.max(0, reached - (refused?.length ?? 0));
}

/** Why a database keeps the version it had, behind its name. */
const keeps: Record<string, string> = {
  changed: "something changed there since you looked",
  invalid_request: "it is no project database any more",
  still_used: "a view or a function uses a part that the update replaces",
  own_functions: "PostgreSQL could run functions of the project with full rights",
  database_busy: "something else was at work in it",
  no_update_path: "no way leads from its version to the new one",
  restart_first: "PostgreSQL has to restart first",
  postgres_down: "PostgreSQL did not answer",
};

/** The databases that keep the version they had, by reason. Only where there is more than one reason, or a part worked. */
export function refusedDatabases({ failed, refused }: CareRun): { databases: string[]; reason: string }[] {
  if (failed !== "some_databases") {
    return [];
  }
  const by = new Map<string, string[]>();
  for (const one of refused ?? []) {
    const reason = keeps[one.failed] ?? "PostgreSQL refused it";
    by.set(reason, [...(by.get(reason) ?? []), one.database]);
  }
  return Array.from(by, ([reason, databases]) => ({ databases, reason }));
}

export function runFailureTitle(run: CareRun): Phrase {
  const title = runTitle(run);
  const end = inPart(run) ? " worked only in part" : " did not work";
  return typeof title === "string" ? `${title}${end}` : [...title, end];
}

/** The server cannot tell these apart, but its programs print which source it was. */
const noSource = (redis = false) =>
  `The package servers${redis ? " or Docker Hub" : ""} did not answer, or a package source of this server is broken`;

/** What went wrong, what that means for the server, and what to do. */
export function runFailure(run: CareRun, place: RunPlace = "updates"): { text: Phrase; next: NextStep } {
  const { action, failed, service, freed, freed_memory, updated } = run;
  const got = freedAnyway(run);
  const freedToo = got ? ` ${got}.` : "";
  /** Live stats has the window for a second try at the message itself. */
  const again: NextStep = action === "clean" && place === "stats" ? "clean" : null;
  const what = {
    update: "installed",
    upgrade: "installed",
    clean: "removed",
    check: "changed",
    restart: "restarted",
    reboot: "restarted",
    "extension-install": "installed",
    "extension-on": "changed",
    "extension-off": "changed",
    "extension-load": "changed",
    "extension-update": "changed",
  }[action];
  const extension = extensionOf(run);
  const updates = action === "extension-update";
  const database = databaseOf(run);
  const several = (run.targets?.length ?? 0) > 1;
  const ofDatabase: Exclude<Phrase, string> = database ? [" database ", [database]] : [several ? " databases" : " database"];
  const so = `${inPart(run) ? "not everything" : "nothing"} was ${what}`;
  const others = updated ? `${countOf(updated, "update")} ${updated === 1 ? "is" : "are"} installed, but ` : "";
  switch (failed) {
    case "invalid_request":
      return { text: `The server did not accept the request, and nothing was ${what}. Load this page again and try once more.`, next: null };
    case "packages_busy":
      return {
        text: `Something else was being installed on the server the whole time, so ${so}.${freedToo} Wait some minutes and try again.`,
        next: again,
      };
    case "changed":
      if (place === "stats") {
        return {
          text: `Something had changed on the server since the last look, so ${so}.${freedToo} Choose again from what is there now.`,
          next: "clean",
        };
      }
      return {
        text: `Something had changed on the server since you looked, so ${so}.${freedToo} The list on this page is new. Look at it and start again.`,
        next: null,
      };
    case "offline":
      return action === "upgrade"
        ? { text: `GitHub did not answer, so nothing was ${what}. Check the internet connection of this server and try again.`, next: null }
        : { text: `${noSource(run.databases)}, so nothing was ${what}. The output names it.`, next: "output" };
    case "no_space":
      if (action === "clean") {
        // Files go first, because removing packages needs some room itself.
        if (freed) {
          const memory = freed_memory ? `${plainSize(freed_memory)} of memory were freed, and ` : "";
          return {
            text: `The disk was too full to remove the packages. ${memory}${plainSize(freed)} of files are gone, so there is more room for a second try.`,
            next: "clean",
          };
        }
        return {
          text: `The disk is too full even for a clean-up, so ${
            freed_memory ? `only ${plainSize(freed_memory)} of memory were freed, which makes no room on the disk` : "nothing was removed"
          }. Delete something large first.`,
          next: "disk",
        };
      }
      return { text: `The disk has too little room, so nothing was ${what}. Clean up first, then try again.`, next: "clean" };
    case "packages_failed":
      return {
        text: `The package manager of the system reported an error. Some packages may be done and others not.${freedToo} The output names the one that failed.`,
        next: "output",
      };
    case "service_failed":
      return {
        text: `${
          got ? `${got}, but a service` : service ? serviceName(service) : action === "extension-load" ? "PostgreSQL" : "A service"
        } did not come back. Its log says why.`,
        next: "logs",
      };
    case "redis_data":
      return {
        text: `${others}Redis does not start, because it cannot read its data. A power cut or a broken disk can damage it. Until it runs, applications get no answer from it. Restore Redis from a backup under Backup and restore, or repair its data on the server.`,
        next: "redis-data",
      };
    case "redis_failed":
      return {
        text: `${others}Redis could not be updated${others ? "" : ", so nothing was installed"}. It goes on with the version from before, and its keys and users are as they were. The output says why.`,
        next: "output",
      };
    case "redis_down":
      return {
        text: `${others}Redis could not be updated, and the version from before did not come back as it should. Applications may get no answer from Redis. Its data is still on the disk. The output says why. Read it first, then choose Look again: the server tries once more to bring Redis back.`,
        next: "output",
      };
    case "redis_busy":
      return {
        text: `${others}Redis was not updated, because a backup or a restore was running. Try again when it is done. Backup and restore shows how far it is.`,
        next: null,
      };
    case "upgrade_failed":
      return {
        text: "The new version could not be installed, so the one from before runs again. Your data is as it was. The output says why.",
        next: "output",
      };
    case "too_soon":
      if (action === "clean") {
        return { text: "The memory was freed less than ten minutes ago, so it was not freed again. The rest can go at any time.", next: again };
      }
      return { text: "The server started less than ten minutes ago, so it was not restarted again. Wait a little.", next: null };
    case "restore_running":
      return { text: `A restore is running, so ${so}. Try again when it is done. Backup and restore shows how far it is.`, next: null };
    case "interrupted":
      if (updates) {
        const ready = updatedIn(run);
        return {
          text: `It was cut off before its end, because the server or its helper stopped. ${
            several && ready > 0 ? `${countOf(ready, "database")} had the new version by then. ` : ""
          }No database is left in between. Look at the versions in the list and start the rest again.`,
          next: "output",
        };
      }
      return {
        text: `It was cut off before its end, because the server or its helper stopped.${freedToo} Look again to see where things stand.`,
        next: again ?? "output",
      };
    case "not_supported":
      return { text: `This server cannot do that, so nothing was ${what}.`, next: null };
    case "not_started":
      return { text: `The helper on the server did not begin, so nothing was ${what}. This starts it:`, next: "helper" };
    // The extensions of PostgreSQL. After each of these everything is as it was before.
    case "not_installed":
      return {
        text: `The files of ${extension} are not on this server, so nothing was changed. Install it${place === "extensions" ? "" : " on the page Extensions"} first.`,
        next: null,
      };
    case "not_loaded":
      return {
        text: `PostgreSQL has not loaded the library of ${extension}, so it was not turned on. Choose Restart PostgreSQL in its row${place === "extensions" ? "" : " on the page Extensions"} first.`,
        next: null,
      };
    case "in_use":
      return {
        // What uses it can hold data of the project: a column of its type, or a table that somebody put into the extension.
        text: [
          "Something in the",
          ...ofDatabase,
          ` still uses ${extension}, so nothing was changed. The output names what it is. If you need what is in it, leave ${extension} on. If not, change or remove it first, then turn ${extension} off again.`,
        ],
        next: "output",
      };
    case "own_functions":
      if (updates) {
        return {
          text: [
            "The",
            ...ofDatabase,
            ` ${several ? "have" : "has"} functions or types of the project beside ${extension}, or a table of ${extension} belongs to the project. PostgreSQL could run them with full rights during the update, so nothing was changed. The documentation says how to update by hand.`,
          ],
          next: "by-hand",
        };
      }
      return {
        text: [
          "The",
          ...ofDatabase,
          ` has functions or types of its own in the schema public, and PostgreSQL could run them with full rights while it adds ${extension}. So nothing was changed. The documentation says how to add it by hand.`,
        ],
        next: "by-hand",
      };
    case "still_used":
      return {
        text: [
          `A view or a function in the`,
          ...ofDatabase,
          ` uses a part of ${extension} that the update replaces, so nothing was changed. The output names it. Keep its definition, remove it, update ${extension}, and make it again.`,
        ],
        next: "output",
      };
    case "no_update_path":
      return {
        text: [
          `${subject(run)} brings no way from the version in the`,
          ...ofDatabase,
          " to the new one, so nothing was changed. The documentation says what is left to do.",
        ],
        next: "by-hand",
      };
    case "restart_first":
      return {
        text: `PostgreSQL itself was updated and still runs the version from before. The new ${extension} may not fit that one, so nothing was changed. Restart PostgreSQL on Updates and clean-up first, then update ${extension} again.`,
        next: "restart",
      };
    case "some_databases": {
      const ready = updatedIn(run);
      const all = run.targets?.length ?? 0;
      return {
        text:
          ready > 0
            ? `${formatCount(ready)} of ${countOf(all, "database")} ${ready === 1 ? "has" : "have"} version ${displayText(run.version ?? "")} now. The others keep the version they had, and work as before.`
            : "Nothing was changed, for more than one reason.",
        next: run.refused?.some((one) => one.failed === "own_functions" || one.failed === "no_update_path") ? "by-hand" : "output",
      };
    }
    case "database_busy":
      return {
        text: [
          "Something else was still at work in the",
          ...ofDatabase,
          ", for example a long query or a migration, so nothing was changed. Try again when it is done.",
        ],
        next: null,
      };
    case "database_refused":
      return { text: ["PostgreSQL refused it, so nothing was changed in the", ...ofDatabase, ". The output says why."], next: "output" };
    case "postgres_down":
      return { text: "PostgreSQL does not answer, so nothing was changed. Its log says why.", next: "logs" };
    case "preload_elsewhere":
      return {
        text: `shared_preload_libraries was set by hand on this server, and Redgres leaves it alone. So nothing was changed, and PostgreSQL was not restarted. Add ${extension} there yourself: the documentation says how.`,
        next: "by-hand",
      };
    case "preload_refused":
      // With a wrong line PostgreSQL would not start again, whoever restarts it. So that comes first.
      return {
        text: `PostgreSQL did not restart, and nothing was changed. The output says why: other lines of its settings are wrong or wait for a restart, or the settings file could not be written. Correct a wrong line first. Then restart PostgreSQL by itself on Updates and clean-up, and load ${extension} again.`,
        next: "restart",
      };
    case "preload_failed":
      return {
        text: `PostgreSQL did not start with ${extension}, so the setting was taken back. PostgreSQL runs again as before, without it. The output says why.`,
        next: "output",
      };
    case "backup_running":
      return {
        text: `A backup was running the whole time, so ${so}. Try again when it is done. Backup and restore shows how far it is.`,
        next: null,
      };
    default:
      return {
        text: `${inPart(run) ? "Not all of it worked" : "It did not work"}, and the server gave no reason.${freedToo} The output may say more.`,
        next: again ?? "output",
      };
  }
}

/** The last action is the look that failed, so there is an output that says why. */
export function failedLook(run: CareRun | null, lookFailed: string): boolean {
  return run?.action === "check" && lookFailed !== "" && run.failed === lookFailed;
}

/** Why the last look did not end. Below it stands what the look before found. `output` is the way to what it printed. */
export function lookFailure(failed: string, output = ""): string {
  switch (failed) {
    case "offline":
      return `The last look got no answer from the package servers, or a package source of this server is broken. ${output}`.trim();
    case "packages_busy":
      return "The last look had to give up, because another program was installing packages. Look again in some minutes.";
    case "no_space":
      return "The last look failed, because the disk has too little room.";
    case "packages_failed":
      return "The last look failed, because the package manager of the system reported an error.";
    default:
      return "The last look at this server did not come to its end.";
  }
}
