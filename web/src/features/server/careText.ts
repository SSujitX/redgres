import type { CareAction, CarePackage, CarePart, CareRun, CareService, CareState } from "../../api/server";
import { countOf } from "../../text/formatCount";
import { listOf, plainSize, serviceName } from "./words";

/** What is away while a service restarts, and for how long roughly. */
export const downWith: Record<CareService, string> = {
  postgresql:
    "All databases are away for some seconds, also through PgBouncer. Open connections break, and applications have to connect again.",
  pgbouncer: "Pooled connections, on port 6432, are away for some seconds. Direct ones go on.",
  redis: "Redis is away for some seconds. Its keys stay, and applications have to connect again.",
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

export function updatesSentence({ package_count, security_count, packages }: CareState): string {
  if (package_count === 0) {
    return "Everything is up to date.";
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

export function runTitle(run: CareRun): string {
  const titles: Record<CareAction, string> = {
    check: "Looking for updates",
    update: "Installing updates",
    clean: "Cleaning up",
    restart: `Restarting ${serviceName(run.service ?? "")}`,
    reboot: "Restarting the server",
    upgrade: `Upgrading Redgres${run.version ? ` to ${run.version}` : ""}`,
  };
  return titles[run.action] ?? "Working";
}

const steps: Record<string, string> = {
  waiting: "Another program installs packages right now. This goes on when it is done.",
  looking: "Looking at what there is now.",
  downloading: "Loading the packages.",
  installing: "The packages are being set up. Leave the server on.",
  removing: "What nothing needs is being removed.",
  restarting: "Restarting what has to start again.",
  checking: "Checking that everything answers again.",
};

export function runStep(run: CareRun): string {
  return run.waiting ? "The server begins within some seconds." : (steps[run.step] ?? "The server is at work.");
}

export function runResult(run: CareRun, rebootNeeded: boolean): string {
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
    default:
      return "The server was looked at.";
  }
}

/** What the result leaves open, or empty. */
export function runNote(run: CareRun): string {
  return run.action === "clean" && run.freed_memory
    ? "The memory chart does not count these copies of files, so it looks the same as before."
    : "";
}

export const startHelper = "sudo systemctl enable --now redgres-care.path redgres-care.timer redgres-care.service";

/** Where a failure leads the owner next. */
export type NextStep = "logs" | "output" | "helper" | "clean" | "disk" | null;
/** The page that tells it. Live stats has no lists, but the window of Free up space. */
export type RunPlace = "updates" | "stats";

/** What went wrong, what that means for the server, and what to do. */
export function runFailure({ action, failed, service, freed }: CareRun, place: RunPlace = "updates"): { text: string; next: NextStep } {
  const what = { update: "installed", upgrade: "installed", clean: "removed", check: "changed", restart: "restarted", reboot: "restarted" }[
    action
  ];
  switch (failed) {
    case "invalid_request":
      return { text: `The server did not accept the request, and nothing was ${what}. Load this page again and try once more.`, next: null };
    case "packages_busy":
      return {
        text: `Something else was being installed on the server the whole time, so nothing was ${what}. Wait some minutes and try again.`,
        next: null,
      };
    case "changed":
      if (place === "stats") {
        return {
          text: `Something had changed on the server since the last look, so nothing was ${what}. Choose again from what is there now.`,
          next: "clean",
        };
      }
      return {
        text: `Something had changed on the server since you looked, so nothing was ${what}. The list on this page is new. Look at it and start again.`,
        next: null,
      };
    case "offline":
      return {
        text: `${action === "upgrade" ? "GitHub did not answer" : "The package servers did not answer"}, so nothing was ${what}. Check the internet connection of this server and try again.`,
        next: null,
      };
    case "no_space":
      if (action === "clean") {
        // Files go first, because removing packages needs some room itself.
        return freed
          ? {
              text: `The disk was too full to remove the packages. ${plainSize(freed)} of files are gone, so there is more room for a second try.`,
              next: "clean",
            }
          : { text: "The disk is too full even for a clean-up, so nothing was removed. Delete something large first.", next: "disk" };
      }
      return { text: `The disk has too little room, so nothing was ${what}. Clean up first, then try again.`, next: "clean" };
    case "packages_failed":
      return {
        text: "The package manager of the system reported an error. Some packages may be done and others not. The output names the one that failed.",
        next: "output",
      };
    case "service_failed":
      return {
        text: `${service ? serviceName(service) : "A service"} did not come back. Its log says why.`,
        next: "logs",
      };
    case "upgrade_failed":
      return {
        text: "The new version could not be installed, so the one from before runs again. Your data is as it was. The output says why.",
        next: "output",
      };
    case "too_soon":
      if (action === "clean") {
        return { text: "The memory was freed less than ten minutes ago, so nothing was removed. Leave it out, or wait a little.", next: null };
      }
      return { text: "The server started less than ten minutes ago, so it was not restarted again. Wait a little.", next: null };
    case "interrupted":
      return {
        text: "It was cut off before its end, because the server or its helper stopped. Look again to see where things stand.",
        next: "output",
      };
    case "not_supported":
      return { text: `This server cannot do that, so nothing was ${what}.`, next: null };
    case "not_started":
      return { text: `The helper on the server did not begin, so nothing was ${what}. This starts it:`, next: "helper" };
    default:
      return { text: "It did not work, and the server gave no reason. The output may say more.", next: "output" };
  }
}

/** Why the last look did not end. Below it stands what the look before found. */
export function lookFailure(failed: string): string {
  switch (failed) {
    case "offline":
      return "The last look got no answer from the package servers. Check the internet connection of this server.";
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
