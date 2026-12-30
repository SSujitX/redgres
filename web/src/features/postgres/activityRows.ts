import type { ActivitySession } from "../../api/activity";

export type ActivityRow = {
  /** Its name in the list, for as long as it goes on. */
  key: string;
  session: ActivitySession;
  /** Another row above it keeps this one waiting. */
  under: boolean;
  /** How many others wait for it, directly or one behind the other. */
  waiting: number;
  /** It keeps others waiting and waits for nobody here, wherever it stands in a list that may not move. */
  toBlame: boolean;
  /** For how many looks it has been over. It keeps its place for a while, so that nothing jumps. 0 while it goes on. */
  ended: number;
};

/**
 * A row stands for a connection with its transaction or its query, as the server compares them. A job that keeps others
 * waiting runs one query after the other in one transaction. A procedure that saves after each part has one transaction
 * after the other in one query. Both stay one row.
 */
function goesOn(before: ActivitySession, now: ActivitySession): boolean {
  const [pid, start, transaction, query] = before.id.split("-");
  const [pidNow, startNow, transactionNow, queryNow] = now.id.split("-");
  return pid === pidNow && start === startNow && (transaction === transactionNow || query === queryNow);
}

/** Above this many rows the page starts with some of them. */
const short = 12;
/** How many of those that wait for one connection are shown at first. */
const shortUnder = 3;

/** For how many looks a row that is over stays: long enough to be read, and longer while the owner is at the list. */
const stays = 1;
const staysWhileStill = 10;

const longestFirst = (a: ActivitySession, b: ActivitySession) => b.seconds - a.seconds || a.pid - b.pid;

/**
 * Who is to blame stands first: those that keep others waiting, each with the ones that wait for it, and those that fill
 * the room for locks. Then the transactions that somebody left open, then what runs for long. The longest first, so new
 * ones come at the end.
 */
function inOrder(sessions: ActivitySession[]): ActivityRow[] {
  const sorted = [...sessions].sort(longestFirst);
  const byPid = new Map(sorted.map((session) => [session.pid, session]));
  const placed = new Set<ActivitySession>();
  const rows: ActivityRow[] = [];

  /** Everybody who waits for it, those that wait for one of them right behind that one. */
  function under(holder: ActivitySession): ActivityRow[] {
    return sorted
      .filter((session) => !placed.has(session) && session.blocked_by.includes(holder.pid))
      .flatMap((session) => {
        if (placed.has(session)) {
          return [];
        }
        placed.add(session);
        const behind = under(session);
        return [{ key: session.id, session, under: true, waiting: behind.length, toBlame: false, ended: 0 }, ...behind];
      });
  }
  function add(session: ActivitySession) {
    if (!placed.has(session)) {
      placed.add(session);
      const waiting = under(session);
      rows.push({ key: session.id, session, under: false, waiting: waiting.length, toBlame: waiting.length > 0, ended: 0 }, ...waiting);
    }
  }

  const isHeld = (session: ActivitySession) => session.blocked_by.some((pid) => byPid.has(pid));
  sorted.filter((session) => session.blocks && !isHeld(session)).forEach(add);
  // Two that wait for each other have no beginning. PostgreSQL ends one of them after a second.
  sorted.filter((session) => session.blocks || isHeld(session)).forEach(add);
  sorted
    .filter((session) => session.locks > 0)
    .sort((a, b) => b.locks - a.locks)
    .forEach(add);
  sorted.filter((session) => session.state === "open").forEach(add);
  sorted.forEach(add);
  return rows;
}

/**
 * The rows of this look. What is over stays for a moment. `still` is while the owner points at the list or is in it
 * with the keyboard: then every row stays where it is, and new ones come below.
 */
export function arrange(sessions: ActivitySession[], before: ActivityRow[], still: boolean): ActivityRow[] {
  const now = inOrder(sessions);
  const added = new Map(now.map((row) => [row.session.pid, row]));
  const next = before.map((row) => {
    const current = added.get(row.session.pid);
    if (!current || !goesOn(row.session, current.session)) {
      return null;
    }
    added.delete(row.session.pid);
    current.key = row.key;
    return current;
  });
  const ended = (row: ActivityRow) => ({ ...row, waiting: 0, toBlame: false, ended: row.ended + 1 });
  if (still) {
    return [
      ...before.flatMap((row, index) => {
        const current = next[index];
        return current ? { ...current, under: row.under } : row.ended < staysWhileStill ? ended(row) : [];
      }),
      ...[...added.values()].map((row) => ({ ...row, under: false })),
    ];
  }
  const rows = [...now];
  before.forEach((row, index) => {
    if (row.ended < stays && !next[index]) {
      rows.splice(Math.min(index, rows.length), 0, ended(row));
    }
  });
  return rows;
}

/**
 * What is shown before the owner asks for all: some of those that wait for the same one, and a page full of the rest.
 * Whoever keeps others waiting is always there: a new one comes below while the owner is at the list.
 */
export function shortened(rows: ActivityRow[]): ActivityRow[] {
  if (rows.length <= short) {
    return rows;
  }
  let run = 0;
  let blamed = 0;
  return rows
    .filter((row) => {
      run = row.under ? run + 1 : 0;
      return run <= shortUnder || row.toBlame;
    })
    .filter((row, index) => index < short || (row.toBlame && (blamed += 1) <= short));
}
