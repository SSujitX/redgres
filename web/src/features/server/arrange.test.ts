import { expect, it } from "vitest";
import { arrange } from "./arrange";

const process = (pid: number, cpu_percent: number | null, megabytes: number | null) => ({
  pid,
  name: `p${pid}`,
  account: "root",
  cpu_percent,
  memory_bytes: megabytes === null ? null : megabytes * 1024 ** 2,
  service: "other",
});
const pids = (list: { pid: number }[]) => list.map(({ pid }) => pid);

it("puts the busiest first, by processor or by memory, and shows ten", () => {
  const list = Array.from({ length: 14 }, (_, index) => process(index + 1, index, 100 - index));
  expect(pids(arrange(list, "cpu", [], false))).toEqual([14, 13, 12, 11, 10, 9, 8, 7, 6, 5]);
  expect(pids(arrange(list, "memory", [], false))).toEqual([1, 2, 3, 4, 5, 6, 7, 8, 9, 10]);
});

it("does not let processes that look equal change places", () => {
  const before = [3, 1, 2];
  expect(pids(arrange([process(1, 0.11, 5), process(2, 0.14, 5), process(3, 0.09, 5)], "cpu", before, false))).toEqual(before);
  expect(pids(arrange([process(1, 0.11, 5), process(2, 0.24, 5), process(3, 0.09, 5)], "cpu", before, false))).toEqual([2, 3, 1]);
});

it("holds the whole order while somebody reads it, and puts what is new at the end", () => {
  expect(pids(arrange([process(1, 9, 1), process(2, 80, 1), process(4, 99, 1), process(3, 1, 1)], "cpu", [3, 1, 2], true))).toEqual([3, 1, 2, 4]);
});

it("puts what could not be measured last", () => {
  expect(pids(arrange([process(1, null, null), process(2, 0.3, 1)], "cpu", [], false))).toEqual([2, 1]);
});
