import { describe, expect, it } from "vitest";
import type { ActivitySession } from "../../api/activity";
import { arrange, shortened, type ActivityRow } from "./activityRows";
import { almostFull, connectionsFor, detail, matter, situation, took } from "./activityText";

function session(pid: number, more: Partial<ActivitySession> = {}): ActivitySession {
  return {
    id: `${pid}-1-1`, pid, who: "project", database: "shop", user: `user_${pid}`, program: "", client: "local", state: "running", seconds: 5,
    transaction_seconds: 5, waits: "", blocked_by: [], blocks: false, query: "SELECT 1", cut: false, may_end: true, ...more,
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
        session(3, { state: "open", seconds: 60, blocks: true }),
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
    expect(rows.map(detail).slice(0, 2)).toEqual(["Its transaction has been open for 5 seconds, and nothing has run in it for 1 minute.", "Its query began 20 seconds ago."]);
    expect(situation(rows)).toBe("1 connection keeps 3 others waiting.");
  });

  it("loses nobody: not two that wait for each other, nor one whose holder is not there", () => {
    expect(pids(arrange([waiting(1, [2], { blocks: true }), waiting(2, [1], { blocks: true }), waiting(3, [99]), waiting(4, [0])], [], false)).sort()).toEqual([">2", "1", "3", "4"]);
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

  it("takes another query of the same connection for another row", () => {
    const first = arrange([session(1)], [], false);
    expect(pids(arrange([session(1, { id: "1-1-2" })], first, false))).toEqual(["1x", "1"]);
  });

  it("starts short: some of a crowd that waits for one, and then the others", () => {
    const crowd = arrange([session(1, { blocks: true, state: "open" }), ...Array.from({ length: 40 }, (_, index) => waiting(10 + index, [1])), session(2, { seconds: 3 })], [], false);
    expect(crowd).toHaveLength(42);
    expect(pids(shortened(crowd))).toEqual(["1", ">10", ">11", ">12", "2"]);
    const few = arrange([session(1), session(2)], [], false);
    expect(shortened(few)).toBe(few);
  });
});

it("says how things stand", () => {
  expect(situation([])).toBe("No query runs for longer than a second, and nothing waits.");
  expect(situation(arrange([session(1), session(2, { state: "open" })], [], false))).toBe("1 query has been running for longer than a second, and 1 transaction was left open.");
});

it("counts the connections that websites can get", () => {
  const now = (used: number) => ({ connections: { used, max: 100, kept: 3, databases: [] } });
  expect(connectionsFor(now(1))).toBe(97);
  expect([almostFull(now(87)), almostFull(now(88))]).toEqual([false, true]);
});

it("writes a time as exactly as one can compare it", () => {
  expect([0.004, 0.31, 9.96, 18.7, 999.4, 1300, 41_283, 86_601, 17_008_760, 200_000_000].map((ms) => took(ms).replace("\u00a0", " "))).toEqual([
    "<0.01 ms", "0.31 ms", "10.0 ms", "19 ms", "999 ms", "1.3 s", "41 s", "1.4 min", "4.7 h", "2.3 days",
  ]);
});
