import type { Activity, ActivitySession, SlowQuery } from "../../api/activity";
import { displayText } from "../../text/displayText";
import { countOf, formatCount } from "../../text/formatCount";
import { headingPlace } from "../docs/places";
import { duration } from "../server/words";
import type { ActivityRow } from "./activityRows";

/** The article that says what to do when PostgreSQL is slow. */
export const slowArticle = "postgres-slow";

/** The headings of that article that the page leads to, word for word. */
export const slowHeadings = {
  connections: "All connections are used",
  locks: "The room for locks is used up",
  vacuum: "Deleted rows take room",
  rights: "The page does not show everything",
};

export function slowPlace(at: keyof typeof slowHeadings): string {
  return headingPlace(slowHeadings[at]);
}

/** What one can do about a user that was made by hand. */
export const byHand = { article: "postgres-databases", heading: "A database that was made by hand" };

const lasted = (seconds: number) => duration(seconds * 1000);

/** From this share on, somebody should do something about the connections. */
const almostAll = 0.9;

/** Without the ones that only administrators get. */
export function connectionsFor({ connections }: Pick<Activity, "connections">): number {
  return Math.max(1, connections.max - connections.kept);
}

export function almostFull(now: Pick<Activity, "connections">): boolean {
  return now.connections.used >= connectionsFor(now) * almostAll;
}

/** From here on the server warns too (internal/watch/checks.go). */
const manyLocks = 75;

export function fewLocksLeft(now: Pick<Activity, "locks">): boolean {
  return now.locks.percent >= manyLocks;
}

/** How things stand, in one sentence for the top of the page. It names no time, which would only flicker. */
export function situation(rows: ActivityRow[]): string {
  const here = rows.filter((row) => row.ended === 0);
  const holders = here.filter((row) => row.toBlame);
  if (holders.length > 0) {
    const held = holders.reduce((sum, row) => sum + row.waiting, 0);
    return `${countOf(holders.length, "connection")} ${holders.length === 1 ? "keeps" : "keep"} ${countOf(held, "other")} waiting.`;
  }
  const crowd = here.filter((row) => row.session.locks > 0).length;
  if (crowd > 0) {
    return `${countOf(crowd, "connection")} ${crowd === 1 ? "holds" : "hold"} many locks.`;
  }
  const open = here.filter((row) => row.session.state === "open").length;
  const running = here.length - open;
  const parts = [
    running > 0 ? `${countOf(running, "query", "queries")} ${running === 1 ? "has" : "have"} been running for longer than a second` : "",
    open > 0 ? `${countOf(open, "transaction")} ${open === 1 ? "was" : "were"} left open` : "",
  ].filter(Boolean);
  return parts.length === 0 ? "No query runs for longer than a second, and nothing waits." : `${parts.join(", and ")}.`;
}

type Named = (pid: number) => ActivitySession | undefined;

/** What runs for less has mostly ended before anybody can say so. */
export function runsNow(session: ActivitySession): boolean {
  return session.state === "running" && session.seconds > 0;
}

/** What is the matter with it, for the first line of its row. */
export function matter({ session, waiting, ended }: ActivityRow, named: Named): string {
  if (ended > 0) {
    return "Has ended";
  }
  const time = lasted(session.seconds);
  const others = `${countOf(waiting, "other")} waiting`;
  if (session.waits === "lock") {
    return `Waits for ${heldBy(session.blocked_by, named)}${waiting > 0 ? `, and keeps ${others}` : ""}`;
  }
  if (waiting > 0 || session.blocks) {
    return `Keeps ${waiting > 0 ? others : "others waiting"}`;
  }
  if (session.locks > 0) {
    return `Holds ${countOf(session.locks, "lock")}`;
  }
  if (session.state === "open") {
    return `Transaction left open for ${time}`;
  }
  return session.state === "running" ? `Has been running for ${time}` : "Another connection";
}

const reasons: Partial<Record<ActivitySession["waits"], string>> = {
  disk: "It is waiting for the disk.",
  client: "Its program does not take the answer.",
  timer: "It was told to wait, for example with pg_sleep().",
};

/** What one has to know about it besides, in whole sentences. */
export function detail(row: ActivityRow): string {
  const { session, waiting, ended } = row;
  if (ended > 0) {
    return "";
  }
  if (session.locks > 0) {
    // Its first line says it already when nobody waits.
    const holds = session.waits === "lock" || waiting > 0 || session.blocks ? `It holds ${countOf(session.locks, "lock")}.` : "";
    const does = runsNow(session) ? `Its query has been running for ${lasted(session.seconds)}.` : session.state === "idle" ? "Nothing runs in it." : "";
    // An open transaction is here also when its program only thinks between two queries. So it says for how long, as below.
    const rest = detail({ ...row, session: { ...session, locks: 0, blocks: session.blocks || session.state === "open" } });
    return [holds, rest || does].filter(Boolean).join(" ");
  }
  const time = lasted(session.seconds);
  if (session.waits === "lock") {
    return `Its query began ${time} ago.`;
  }
  if (waiting > 0 || session.blocks) {
    const whole = session.transaction_seconds;
    if (whole === null) {
      return session.state === "idle" ? "It holds a lock for its whole connection, outside of a transaction." : "";
    }
    // One that works has just ended a query, or has just begun one.
    const doing = session.seconds < 2 ? "it goes on working" : session.state === "open" ? `nothing has run in it for ${time}` : "";
    if (doing === "" && whole - session.seconds < 2) {
      return `Its query has been running for ${time}.`;
    }
    return `Its transaction has been open for ${lasted(whole)}, and ${doing || `its query has been running for ${time}`}.`;
  }
  if (session.state === "open") {
    return "Nothing runs in it. Its program did not end it.";
  }
  return reasons[session.waits] ?? "";
}

function heldBy(pids: number[], named: Named): string {
  if (pids.length === 0) {
    return "a lock";
  }
  if (pids[0] === 0) {
    return "a prepared transaction that nobody finished";
  }
  const user = named(pids[0])?.user;
  return `process ${pids[0]}${user ? ` of ${displayText(user)}` : ""}${pids.length > 1 ? ` and ${countOf(pids.length - 1, "other")}` : ""}`;
}

/** Why this page does not stop it, for a connection that is not one of a project. */
export const keptWords: Record<ActivitySession["who"], string> = {
  project: "",
  redgres: "Redgres itself",
  administrator: "An administrator",
  vacuum: "PostgreSQL tidies up",
  restore: "A backup is brought back",
  replication: "A copy of this server",
  system: "PostgreSQL itself",
  by_hand: "Its user was made by hand",
  other: "Not a project",
};

/** For how long, for the question: what its row says, and the whole transaction when that is longer. And how many locks. */
export function lengths(session: ActivitySession): [string, string][] {
  const whole = session.transaction_seconds;
  const all: [string, string][] = [];
  if (session.state === "open" || runsNow(session)) {
    all.push([session.state === "open" ? "Nothing has run for" : "Running for", lasted(session.seconds)]);
  }
  if (whole !== null && (all.length === 0 || (whole > session.seconds && lasted(whole) !== all[0][1]))) {
    all.push(["Transaction open for", lasted(whole)]);
  }
  if (session.locks > 0) {
    all.push(["Locks", formatCount(session.locks)]);
  }
  return all;
}

/** "0.42 ms", "18 ms", "1.3 seconds", "12 minutes": as exact as one can compare. */
export function took(ms: number): string {
  if (ms < 1) {
    return `${ms < 0.01 ? "<0.01" : ms.toFixed(2)}\u00a0ms`;
  }
  if (ms < 1000) {
    return `${ms < 10 ? ms.toFixed(1) : Math.round(ms)}\u00a0ms`;
  }
  const units: [number, string][] = [
    [86_400_000, "days"],
    [3_600_000, "h"],
    [60_000, "min"],
    [1000, "s"],
  ];
  const [size, unit] = units.find(([size]) => ms >= size * (size === 86_400_000 ? 2 : 1)) ?? units[3];
  const value = ms / size;
  return `${value < 10 ? value.toFixed(1) : Math.round(value)}\u00a0${unit}`;
}

/** What tells two kinds of query apart, also after the list was read again. */
export function queryKey(query: SlowQuery, index: number): string {
  return `${query.database}\n${query.user}\n${query.query}\n${index}`;
}
