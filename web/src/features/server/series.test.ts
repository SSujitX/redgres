import { expect, it } from "vitest";
import type { Stats } from "../../api/server";
import { covers, draw, fromHistory, fromStats, highest, lately, nearest, roof, stretches, together, windowMs, withinWindow, type Point } from "./series";

const point = (t: number, more: Partial<Point> = {}): Point => ({
  t,
  cpu: null,
  memory: null,
  received: null,
  sent: null,
  read: null,
  written: null,
  ...more,
});

it("reads both answers of the server as the same kind of point, and keeps what was not measured", () => {
  const at = "2026-12-24T10:00:00Z";
  expect(fromHistory({ at, cpu_percent: 12, memory_percent: 40, received: 5, sent: null, read: 0, written: 7 })).toEqual(
    point(Date.parse(at), { cpu: 12, memory: 40, received: 5, read: 0, written: 7 }),
  );
  const stats = {
    at,
    cpu: { percent: 12, cores: 4, load: [], waiting_percent: null, stolen_percent: null },
    memory: { total_bytes: 200, used_bytes: 50, available_bytes: 150, swap_total_bytes: 0, swap_used_bytes: 0 },
    disk_activity: null,
    network: { received_bytes_per_second: 5, sent_bytes_per_second: 0, received_bytes: 1, sent_bytes: 1 },
  } as unknown as Stats;
  expect(fromStats(stats)).toEqual(point(Date.parse(at), { cpu: 12, memory: 25, received: 5, sent: 0 }));
});

it("keeps several samples as their mean, and nothing as nothing", () => {
  expect(together([point(1, { cpu: 10 }), point(2, { cpu: 20 }), point(3)])).toEqual(point(3, { cpu: 15 }));
});

it("speaks of some time only when most of it was measured", () => {
  const minute = Array.from({ length: 31 }, (_, index) => point(index * 10_000, { cpu: 95 }));
  expect(lately(minute, "cpu", 300_000)).toBe(95);
  expect(lately(minute.slice(-12), "cpu", 300_000)).toBeNull();
  expect(lately(minute, "memory", 300_000)).toBeNull();
  expect(lately([], "cpu", 300_000)).toBeNull();
});

it("draws no line across a time in which nothing was measured", () => {
  const points = [
    point(0, { cpu: 1 }),
    point(10_000, { cpu: 2 }),
    point(20_000),
    point(30_000, { cpu: 3 }),
    // Late, but not missing.
    point(52_000, { cpu: 4 }),
    point(90_000, { cpu: 5 }),
  ];
  expect(stretches(points, "cpu", 10_000).map((stretch) => stretch.map(({ value }) => value))).toEqual([[1, 2], [3, 4], [5]]);
  expect(stretches(points, "memory", 10_000)).toEqual([]);
});

it("draws the whole hour into the box, up from the base or down from it, and never beyond", () => {
  const stretch = [
    { t: 0, value: 0 },
    { t: windowMs / 2, value: 50 },
    { t: windowMs, value: 130 },
  ];
  expect(draw(stretch, 0, 100, 100, -100)).toEqual({
    line: "M0.0,100.00L500.0,50.00L1000.0,0.00",
    area: "M0.0,100L0.0,100.00L500.0,50.00L1000.0,0.00L1000.0,100Z",
  });
  expect(draw(stretch, 0, 100, 50, 50).line).toBe("M0.0,50.00L500.0,75.00L1000.0,100.00");
  // One point alone still leaves a mark.
  expect(draw([{ t: 0, value: 50 }], 0, 100, 100, -100).line).toBe("M0.0,50.00h1");
});

it("puts a round rate at the top, and does not make a quiet hour look busy", () => {
  expect(roof(0)).toBe(100 * 1024);
  expect(roof(3)).toBe(100 * 1024);
  expect(roof(100 * 1024 + 1)).toBe(200 * 1024);
  expect(roof(501 * 1024)).toBe(1024 ** 2);
  expect(roof(3.2 * 1024 ** 2)).toBe(5 * 1024 ** 2);
  expect(roof(900 * 1024 ** 5)).toBe(900 * 1024 ** 5);
  expect(highest([point(0, { sent: 4 }), point(1, { received: 9 })], "sent", "received")).toBe(9);
  expect(highest([], "sent")).toBe(0);
});

it("finds the point closest to a time", () => {
  const points = [point(0), point(10), point(20), point(100)];
  expect([-5, 0, 4, 5, 6, 59, 61, 500].map((t) => nearest(points, t))).toEqual([0, 0, 0, 0, 1, 2, 3, 3]);
  expect(nearest([], 5)).toBe(-1);
});

it("keeps one hour", () => {
  const points = [point(-1), point(0), point(windowMs), point(windowMs + 1)];
  expect(withinWindow(points, windowMs).map(({ t }) => t)).toEqual([0, windowMs]);
});

it("clears a time that the moment lies on, and only that one", () => {
  const under = (moment: number, width: number) => [0, 1, 2, 3].filter((tick) => covers(moment, tick, width));
  expect(under(0.58, 608)).toEqual([2]);
  expect(under(0.62, 608)).toEqual([]);
  expect(under(0.5, 1040)).toEqual([2]);
  // At the left end the label is kept inside.
  expect(under(0, 734)).toEqual([0]);
  expect(under(1, 734)).toEqual([]);
});
