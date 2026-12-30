import { describe, expect, it } from "vitest";
import type { ActivitySession } from "../../api/activity";
import { arrange, shortened, type ActivityRow } from "./activityRows";
import { almostFull, connectionsFor, detail, fewLocksLeft, lengths, matter, runsNow, situation, took } from "./activityText";

function session(pid: number, more: Partial<ActivitySession> = {}): ActivitySession {
  return {
    id: `${pid}-1-1-1`,
    pid,
    who: "project",
    database: "shop",
    user: `user_${pid}`,
    program: "",
    client: "local",
    state: "running",
    seconds: 5,
    transaction_seconds: 5,
    waits: "",
    blocked_by: [],
    blocks: false,
    locks: 0,
    query: "SELECT 1",
    cut: false,
    may_end: true,
    ...more,
  };
}
const waiting = (pid: number, by: number[], more: Partial<ActivitySession> = {}) => session(pid, { waits: "lock", blocked_by: by, ...more });
const pids = (rows: ActivityRow[]) => rows.map(({ session, under, ended }) => `${under ? ">" : ""}${session.pid}${ended ? "x" : ""}`);
const named = (rows: ActivityRow[]) => (pid: number) => rows.find((row) => row.session.pid === pid)?.session;

describe("the order", () => {
  it("puts who keeps others waiting first, with those behind it, then what was left open, then what runs", () => {
    const rows = arrange(
      [
        session(1, { seconds: 900 }),
        session(2, { state: "open", seconds: 80 }),
        waiting(5, [4], { seconds: 3 }),
        waiting(4, [3], { seconds: 9, blocks: true }),
        waiting(6, [3], { seconds: 20 }),
        session(3, { state: "open", seconds: 60, transaction_seconds: 130, blocks: true }),
      ],
      [],
      false,
    );
    expect(pids(rows)).toEqual(["3", ">6", ">4", ">5", "2", "1"]);
    expect(rows.map((row) => row.waiting)).toEqual([3, 0, 1, 0, 0, 0]);
    expect(rows.map((row) => matter(row, named(rows)))).toEqual([
      "Keeps 3 others waiting",
      "Waits for process 3 of user_3",
      "Waits for process 3 of user_3, and keeps 1 other waiting",
      "Waits for process 4 of user_4",
      "Transaction left open for 1 minute",
      "Has been running for 15 minutes",
    ]);
    expect(rows.map(detail).slice(0, 2)).toEqual([
      "Its transaction has been open for 2 minutes, and nothing has run in it for 1 minute.",
      "Its query began 20 seconds ago.",
    ]);
    expect(situation(rows)).toBe("1 connection keeps 3 others waiting.");
  });

  it("puts who fills the room for locks right behind them, the one with the most first", () => {
    const rows = arrange(
      [
        session(1, { state: "open", seconds: 80 }),
        session(2, { id: "2-1-0-1", state: "idle", seconds: 700, transaction_seconds: null, locks: 300 }),
        session(3, { id: "3-1-0-1", seconds: 90, locks: 9000 }),
        waiting(5, [4]),
        session(4, { id: "4-1-0-1", state: "idle", transaction_seconds: null, blocks: true, locks: 400 }),
      ],
      [],
      false,
    );
    expect(pids(rows)).toEqual(["4", ">5", "3", "2", "1"]);
    expect(rows.map((row) => [matter(row, named(rows)), detail(row)])).toEqual([
      ["Keeps 1 other waiting", "It holds 400 locks. It holds a lock for its whole connection, outside of a transaction."],
      ["Waits for process 4 of user_4", "Its query began 5 seconds ago."],
      ["Holds 9,000 locks", "Its query has been running for 1 minute."],
      ["Holds 300 locks", "Nothing runs in it."],
      ["Transaction left open for 1 minute", "Nothing runs in it. Its program did not end it."],
    ]);
    expect(situation(rows)).toBe("1 connection keeps 1 other waiting.");
    expect(situation(rows.slice(2))).toBe("2 connections hold many locks.");
    expect(lengths(rows[3].session)).toEqual([["Locks", "300"]]);
    // A program that is between two queries did not leave its transaction open.
    const open = (more: Partial<ActivitySession>) => detail({ ...rows[3], session: session(2, { state: "open", locks: 300, ...more }) });
    expect([open({ seconds: 0, transaction_seconds: 40 }), open({ seconds: 80, transaction_seconds: 200 })]).toEqual([
      "Its transaction has been open for 40 seconds, and it goes on working.",
      "Its transaction has been open for 3 minutes, and nothing has run in it for 1 minute.",
    ]);
    // It runs one query after the other, and stays the same row.
    expect(pids(arrange([session(2, { id: "2-1-0-7", locks: 300 })], rows.slice(3, 4), false))).toEqual(["2"]);
  });

  it("loses nobody: not two that wait for each other, nor one whose holder is not there", () => {
    expect(pids(arrange([waiting(1, [2], { blocks: true }), waiting(2, [1], { blocks: true }), waiting(3, [99]), waiting(4, [0])], [], false)).sort()).toEqual([
      "1",
      "3",
      "4",
      ">2",
    ]);
    const [gone, prepared] = [waiting(3, [99, 98]), waiting(4, [0])].map((one) => arrange([one], [], false)[0]);
    expect(matter(gone, () => undefined)).toBe("Waits for process 99 and 1 other");
    expect(matter(prepared, () => undefined)).toBe("Waits for a prepared transaction that nobody finished");
  });

  it("keeps what is over for one more look, and then lets it go", () => {
    const first = arrange([session(1, { seconds: 9 }), session(2, { seconds: 8 }), session(3, { seconds: 7 })], [], false);
    const second = arrange([session(1, { seconds: 12 }), session(3, { seconds: 10 })], first, false);
    expect(pids(second)).toEqual(["1", "2x", "3"]);
    expect(matter(second[1], () => undefined)).toBe("Has ended");
    expect(situation(second)).toBe("2 queries have been running for longer than a second.");
    expect(pids(arrange([session(3)], second, false))).toEqual(["1x", "3"]);
  });

  it("moves nothing while the owner is at the list, and shows new ones below", () => {
    const first = arrange([session(1, { seconds: 9 }), session(2, { seconds: 8 })], [], false);
    let rows = arrange([session(2, { seconds: 11 }), session(7, { seconds: 300, blocks: true }), waiting(8, [7])], first, true);
    expect(pids(rows)).toEqual(["1x", "2", "7", "8"]);
    expect(rows[1].session.seconds).toBe(11);
    // Not for ever: a pointer that rests on the list would collect them all.
    for (let look = 0; look < 10; look += 1) {
      rows = arrange([session(2)], rows, true);
    }
    expect(pids(rows)).toEqual(["2", "7x", "8x"]);
  });

  it("takes another transaction of the same connection for another row", () => {
    const first = arrange([session(1)], [], false);
    expect(pids(arrange([session(1, { id: "1-1-2-2" })], first, false))).toEqual(["1x", "1"]);
  });

  it("keeps one row for a job that runs one query after the other, also under the pointer", () => {
    const look = (query: number) => [
      session(1, { id: `1-1-1-${query}`, seconds: 0, transaction_seconds: 60 + query, blocks: true, state: query % 2 ? "open" : "running" }),
      waiting(2, [1]),
    ];
    for (const still of [false, true]) {
      let rows = arrange(look(1), [], false);
      for (let query = 2; query < 9; query += 1) {
        rows = arrange(look(query), rows, still);
        expect(pids(rows)).toEqual(["1", ">2"]);
        // The page sends the newest ID with "End connection", and says the same of every look.
        expect(rows[0].session.id).toBe(`1-1-1-${query}`);
        expect(detail(rows[0])).toBe("Its transaction has been open for 1 minute, and it goes on working.");
        expect(runsNow(rows[0].session)).toBe(false);
      }
    }
  });

  it("keeps one row for a procedure that saves after each part, which is one query with many transactions", () => {
    const look = (part: number) => [session(1, { id: `1-1-${part}-1`, seconds: part })];
    for (const still of [false, true]) {
      const first = arrange(look(2), [], false);
      const rows = arrange(look(4), arrange(look(3), first, still), still);
      expect(pids(rows)).toEqual(["1"]);
      expect([rows[0].key, rows[0].session.id]).toEqual([first[0].key, "1-1-4-1"]);
    }
  });

  it("says who is to blame now, also in a list that may not move", () => {
    const crowd = (holder: number, from: number) => Array.from({ length: 20 }, (_, index) => waiting(from + index, [holder], { seconds: 50 - index }));
    // The one in the way ends, and one that waited far down the list is in the way now.
    const before = arrange([session(7, { state: "open", blocks: true }), ...crowd(7, 100)], [], false);
    const after = arrange([session(110, { seconds: 60, blocks: true }), ...crowd(110, 100).filter(({ pid }) => pid !== 110)], before, true);
    expect(situation(after)).toBe("1 connection keeps 19 others waiting.");
    expect(pids(shortened(after))).toContain(">110");
    // Three new ones in one row behind each other have one beginning.
    const chain = [session(1, { blocks: true }), waiting(2, [1], { blocks: true }), waiting(3, [2])];
    expect(situation(arrange(chain, arrange([session(9)], [], false), true))).toBe("1 connection keeps 2 others waiting.");
  });

  it("starts short: some of a crowd that waits for one, and then the others", () => {
    const crowd = arrange(
      [session(1, { blocks: true, state: "open" }), ...Array.from({ length: 40 }, (_, index) => waiting(10 + index, [1])), session(2, { seconds: 3 })],
      [],
      false,
    );
    expect(crowd).toHaveLength(42);
    expect(pids(shortened(crowd))).toEqual(["1", ">10", ">11", ">12", "2"]);
    const few = arrange([session(1), session(2)], [], false);
    expect(shortened(few)).toBe(few);
  });

  it("always shows who is to blame, also below a list that may not move", () => {
    const busy = Array.from({ length: 30 }, (_, index) => session(100 + index, { seconds: 60 - index }));
    const before = arrange(busy, [], false);
    const rows = arrange(
      [session(7, { state: "open", blocks: true }), ...busy.map((one) => ({ ...one, waits: "lock" as const, blocked_by: [7] }))],
      before,
      true,
    );
    expect(situation(rows)).toBe("1 connection keeps 30 others waiting.");
    expect(pids(shortened(rows))).toEqual([...busy.slice(0, 12).map(({ pid }) => `${pid}`), "7"]);
    // Not without end.
    expect(
      shortened(
        arrange(Array.from({ length: 90 }, (_, index) => [session(200 + index, { blocks: true }), waiting(400 + index, [200 + index])]).flat(), [], false),
      ).length,
    ).toBeLessThan(25);
  });
});

it("says what a connection that keeps others waiting does", () => {
  const says = (more: Partial<ActivitySession>) =>
    detail({ key: "1", session: session(1, { blocks: true, ...more }), under: false, waiting: 1, toBlame: true, ended: 0 });
  expect(says({ state: "open", seconds: 120, transaction_seconds: 3600 })).toBe(
    "Its transaction has been open for 1 hour, and nothing has run in it for 2 minutes.",
  );
  expect(says({ seconds: 30, transaction_seconds: 3600 })).toBe("Its transaction has been open for 1 hour, and its query has been running for 30 seconds.");
  expect(says({ seconds: 30, transaction_seconds: 31 })).toBe("Its query has been running for 30 seconds.");
  expect(says({ state: "idle", transaction_seconds: null })).toBe("It holds a lock for its whole connection, outside of a transaction.");
  expect(says({ state: "unknown", transaction_seconds: null })).toBe("");
});

it("asks with the same time that the row says, and with that of the transaction", () => {
  expect(lengths(session(1, { seconds: 2, transaction_seconds: 7_300 }))).toEqual([
    ["Running for", "2 seconds"],
    ["Transaction open for", "2 hours"],
  ]);
  expect(lengths(session(1, { seconds: 90, transaction_seconds: 95 }))).toEqual([["Running for", "1 minute"]]);
  expect(lengths(session(1, { state: "open", seconds: 120, transaction_seconds: 3_700 }))).toEqual([
    ["Nothing has run for", "2 minutes"],
    ["Transaction open for", "1 hour"],
  ]);
  expect(lengths(session(1, { seconds: 0, transaction_seconds: 60 }))).toEqual([["Transaction open for", "1 minute"]]);
  expect(lengths(session(1, { state: "idle", transaction_seconds: null }))).toEqual([]);
  // A procedure that saves after each part has just begun another transaction.
  expect(lengths(session(1, { seconds: 300, transaction_seconds: 0 }))).toEqual([["Running for", "5 minutes"]]);
});

it("says how things stand", () => {
  expect(situation([])).toBe("No query runs for longer than a second, and nothing waits.");
  expect(situation(arrange([session(1), session(2, { state: "open" })], [], false))).toBe(
    "1 query has been running for longer than a second, and 1 transaction was left open.",
  );
});

it("counts the connections that websites can get", () => {
  const now = (used: number) => ({ connections: { used, max: 100, kept: 3, databases: [] } });
  expect(connectionsFor(now(1))).toBe(97);
  expect([almostFull(now(87)), almostFull(now(88))]).toEqual([false, true]);
  expect([74, 75].map((percent) => fewLocksLeft({ locks: { percent } }))).toEqual([false, true]);
});

it("writes a time as exactly as one can compare it", () => {
  expect([0.004, 0.31, 9.96, 18.7, 999.4, 1300, 41_283, 86_601, 17_008_760, 200_000_000].map((ms) => took(ms).replace("\u00a0", " "))).toEqual([
    "<0.01 ms",
    "0.31 ms",
    "10.0 ms",
    "19 ms",
    "999 ms",
    "1.3 s",
    "41 s",
    "1.4 min",
    "4.7 h",
    "2.3 days",
  ]);
});
