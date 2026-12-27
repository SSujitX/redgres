import type { Stats } from "../../api/server";
import type { ServiceMark } from "../../components/ServiceRow";
import { displayText } from "../../text/displayText";
import { formatBytes } from "../../text/formatBytes";
import type { Phrase } from "../backups/backupText";
import { lately, type Point } from "./series";

export const notMeasured = "Not measured";

/** The parts of the server, by the names of the contract. The same marks as on Overview. */
export const serviceNames: Record<string, { name: string; mark: ServiceMark }> = {
  postgresql: { name: "PostgreSQL", mark: "postgres" },
  pgbouncer: { name: "PgBouncer", mark: "plugs" },
  redis: { name: "Redis", mark: "redis" },
  redgres: { name: "Redgres", mark: "redgres" },
  tunnel: { name: "Tunnel", mark: "cloud" },
  pgadmin: { name: "pgAdmin", mark: "table" },
  redis_insight: { name: "Redis Insight", mark: "insight" },
  other: { name: "Everything else", mark: "rest" },
};

export function serviceName(id: string): string {
  return Object.hasOwn(serviceNames, id) ? serviceNames[id].name : displayText(id);
}

/** "a", "a and b", "a, b and c". */
export function listOf(words: readonly string[]): string {
  return words.length < 2 ? words.join("") : `${words.slice(0, -1).join(", ")} and ${words[words.length - 1]}`;
}

/** The first few of many names. */
export function someOf(words: readonly string[], total = words.length, most = 3): string {
  return total > most + 1 ? `${words.slice(0, most).join(", ")} and ${total - most} more` : listOf(words);
}

/** A sentence with names in it as text alone, where no element fits: the name of a button, or a part of another text. */
export function plainText(text: Phrase): string {
  return typeof text === "string" ? text : text.map((part) => (typeof part === "string" ? part : listOf(part.map(displayText)))).join("");
}

/* --------------------------------------------------------------- Numbers */

/** A number stays with its unit, and has at most three digits before one behind the point is worth it. */
export function size(bytes: number): string {
  return formatBytes(bytes)
    .replace(/^(\d{3,})\.\d/, "$1")
    .replace(" ", "\u00a0");
}

/** The same for a size that stands still, where ".0" says nothing. */
export function plainSize(bytes: number): string {
  return size(bytes).replace(".0\u00a0", "\u00a0");
}

/** "4.1 of 7.8 GB": the unit once when both have the same. */
export function sizeOf(part: number, whole: number): string {
  const [all, unit] = size(whole).split("\u00a0");
  const [some, its] = size(part).split("\u00a0");
  return `${its === unit ? some : size(part)} of ${all}\u00a0${unit}`;
}

/** Whole numbers, because the digits behind the point would only flicker. */
export function share(percent: number): string {
  if (percent > 0 && percent < 1) {
    return "<1%";
  }
  return `${percent > 99 && percent < 100 ? 99 : Math.round(percent)}%`;
}

/** With one digit behind the point, for a column in which small numbers are compared. */
export function fineShare(percent: number): string {
  return `${percent.toFixed(1)}%`;
}

/** "340 KB/s", "1.2 MB/s". Nothing below a kilobyte, which says no more than "little". */
export function rate(bytes: number): string {
  let value = bytes / 1024;
  if (value < 1) {
    return `${value > 0 ? "<1" : "0"}\u00a0KB/s`;
  }
  const units = ["KB/s", "MB/s", "GB/s"];
  let unit = 0;
  while (value >= 999.5 && unit < units.length - 1) {
    value /= 1024;
    unit += 1;
  }
  return `${value >= 99.95 ? Math.round(value) : value.toFixed(1)}\u00a0${units[unit]}`;
}

/** The rate at the top of a chart, which is a round one. */
export function roundRate(bytes: number): string {
  return `${plainSize(bytes)}/s`;
}

/* ----------------------------------------------------------------- Times */

/** "10:30:10", in UTC like every time in the console. */
export function clock(t: number): string {
  return new Date(t).toISOString().slice(11, 19);
}

function counted(value: number, unit: string): string {
  return `${value} ${unit}${value === 1 ? "" : "s"}`;
}

/** "41 days", "3 hours", "12 minutes". */
export function duration(ms: number): string {
  const seconds = Math.max(0, Math.round(ms / 1000));
  if (seconds < 60) {
    return counted(seconds, "second");
  }
  if (seconds < 3600) {
    return counted(Math.floor(seconds / 60), "minute");
  }
  return seconds < 172_800 ? counted(Math.floor(seconds / 3600), "hour") : counted(Math.floor(seconds / 86_400), "day");
}

/** "just now" or "3 hours ago". */
export function sinceThen(at: string): string {
  const ago = Date.now() - Date.parse(at);
  return ago < 60_000 ? "just now" : `${duration(ago)} ago`;
}

/** "1:24" for a time that runs. */
export function stopwatch(ms: number): string {
  const seconds = Math.max(0, Math.floor(ms / 1000));
  const minutes = Math.floor(seconds / 60);
  const rest = String(seconds % 60).padStart(2, "0");
  return minutes < 60 ? `${minutes}:${rest}` : `${Math.floor(minutes / 60)}:${String(minutes % 60).padStart(2, "0")}:${rest}`;
}

/* ------------------------------------------------------- What needs a look */

export const lowDisk = 0.1;
const busy = 90;

export type Problem = {
  id: string;
  text: string;
  /** Where to go for it. */
  way: "clean" | "restart" | "memory" | "processor" | "disk";
};

export type Disk = Stats["disks"][number];

export function freeShare(disk: Pick<Disk, "free_bytes" | "total_bytes">): number {
  return Math.max(0, disk.free_bytes) / disk.total_bytes;
}

/** The disk of the system has no name that would help. */
export function diskName(disk: Pick<Disk, "mount">): string {
  return disk.mount === "/" ? "Disk" : displayText(disk.mount);
}

/** The disks on which a clean-up makes room: packages, old kernels, images and crash reports are there. */
const cleanable = new Set(["/", "/boot", "/usr", "/var", "/var/cache", "/var/lib", "/var/lib/docker"]);

/** Where the databases are, on Ubuntu and Debian and on AlmaLinux. No server has both. */
const databaseFolders = ["/var/lib/postgresql/", "/var/lib/pgsql/"];

/** The databases of the server are on this disk. */
function holdsDatabases(mount: string): boolean {
  const disk = mount === "/" ? mount : `${mount}/`;
  return databaseFolders.some((folder) => folder.startsWith(disk) || disk.startsWith(folder));
}

/**
 * What is running out, or not running. The sentences hold no number that moves, and the
 * processor and the memory count over some time, so that nothing comes and goes with a peak.
 */
export function problemsOf(stats: Stats, points: Point[]): Problem[] {
  const problems: Problem[] = [];
  const down = stats.services.filter((service) => !service.running && service.id !== "other").map((service) => serviceName(service.id));
  if (down.length > 0) {
    problems.push({ id: "down", text: `${listOf(down)} ${down.length === 1 ? "is" : "are"} not running.`, way: "restart" });
  }
  for (const disk of stats.disks) {
    const which = disk.mount === "/" ? "the disk" : `the disk at ${displayText(disk.mount)}`;
    const way = cleanable.has(disk.mount) ? "clean" : "disk";
    const free = freeShare(disk);
    if (free < lowDisk) {
      problems.push({
        id: `disk ${disk.mount}`,
        text: `${free < 0.01 ? "Less than 1%" : `Only ${Math.floor(free * 100)}%`} of ${which} is free. ${
          holdsDatabases(disk.mount) ? "PostgreSQL stops when its disk is full." : "What writes there fails when it is full."
        }`,
        way,
      });
    } else if ((disk.files_percent ?? 0) > busy) {
      problems.push({
        id: `files ${disk.mount}`,
        text: `Almost no more files fit on ${which}, although it has space left. New files are refused at the limit.`,
        way,
      });
    }
  }
  if ((lately(points, "memory", 60_000) ?? 0) >= busy) {
    problems.push({
      id: "memory",
      text: "The memory is almost used up. When it is, Linux ends a program, and often that is PostgreSQL.",
      way: "memory",
    });
  }
  if ((lately(points, "cpu", 300_000) ?? 0) >= busy) {
    problems.push({ id: "cpu", text: "The processor has been busy for five minutes without a break.", way: "processor" });
  }
  return problems;
}
