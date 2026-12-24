import type { HistoryPoint, Measured, Stats } from "../../api/server";

/** One moment in the charts. Rates are bytes per second. */
export type Point = {
  t: number;
  cpu: Measured;
  memory: Measured;
  received: Measured;
  sent: Measured;
  read: Measured;
  written: Measured;
};

export type Measure = Exclude<keyof Point, "t">;

const measures: Measure[] = ["cpu", "memory", "received", "sent", "read", "written"];

export const windowMs = 3_600_000;

export function fromHistory(point: HistoryPoint): Point {
  return {
    t: Date.parse(point.at),
    cpu: point.cpu_percent ?? null,
    memory: point.memory_percent ?? null,
    received: point.received ?? null,
    sent: point.sent ?? null,
    read: point.read ?? null,
    written: point.written ?? null,
  };
}

export function fromStats({ at, cpu, memory, network, disk_activity }: Stats): Point {
  return {
    t: Date.parse(at),
    cpu: cpu?.percent ?? null,
    memory: memory ? (memory.used_bytes / memory.total_bytes) * 100 : null,
    received: network?.received_bytes_per_second ?? null,
    sent: network?.sent_bytes_per_second ?? null,
    read: disk_activity?.read_bytes_per_second ?? null,
    written: disk_activity?.written_bytes_per_second ?? null,
  };
}

function mean(points: Point[], measure: Measure): Measured {
  const values = points.map((point) => point[measure]).filter((value) => value !== null);
  return values.length > 0 ? values.reduce((sum, value) => sum + value, 0) / values.length : null;
}

/** Several samples as the one point that the server would have kept of them. */
export function together(points: Point[]): Point {
  const one = { t: points.at(-1)?.t ?? 0 } as Point;
  for (const measure of measures) {
    one[measure] = mean(points, measure);
  }
  return one;
}

/** The mean of the last `ms`, or null while less than most of that time was measured. */
export function lately(points: Point[], measure: Measure, ms: number): Measured {
  const last = points.at(-1);
  if (!last) {
    return null;
  }
  const recent = points.filter((point) => point.t > last.t - ms && point[measure] !== null);
  return recent.length > 1 && last.t - recent[0].t >= ms * 0.8 ? mean(recent, measure) : null;
}

/**
 * The stretches that were measured without a break. A value that is missing, or a time
 * without points, ends one: a line across it would claim what nobody saw.
 */
export function stretches(points: Point[], measure: Measure, everyMs: number): { t: number; value: number }[][] {
  const all: { t: number; value: number }[][] = [];
  let before = -Infinity;
  for (const point of points) {
    const value = point[measure];
    if (value === null) {
      before = -Infinity;
      continue;
    }
    if (point.t - before > everyMs * 2.5) {
      all.push([]);
    }
    all[all.length - 1].push({ t: point.t, value });
    before = point.t;
  }
  return all;
}

/** A line and the ground below it, in a box 1000 wide and `height` high, from `base` up or down. */
export function draw(
  stretch: { t: number; value: number }[],
  from: number,
  most: number,
  base: number,
  reach: number,
): { line: string; area: string } {
  const at = ({ t, value }: { t: number; value: number }) => {
    const x = ((t - from) / windowMs) * 1000;
    const y = base + reach * Math.min(1, Math.max(0, value / most));
    return `${x.toFixed(1)},${y.toFixed(2)}`;
  };
  const corners = stretch.map(at);
  const x = (point: string) => point.split(",")[0];
  // A single point has no length, and would not be seen.
  const line = corners.length === 1 ? `M${corners[0]}h1` : `M${corners.join("L")}`;
  return { line, area: `M${x(corners[0])},${base}L${corners.join("L")}L${x(corners[corners.length - 1])},${base}Z` };
}

const steps = [1, 2, 5, 10, 20, 50, 100, 200, 500];

/** The round rate at the top of a chart. Never below 100 KB/s, so that a quiet hour looks quiet. */
export function roof(highest: number): number {
  for (let unit = 1024; unit <= 1024 ** 5; unit *= 1024) {
    for (const step of steps) {
      if (step * unit >= highest && step * unit >= 100 * 1024) {
        return step * unit;
      }
    }
  }
  return highest;
}

export function highest(points: Point[], ...of: Measure[]): number {
  return Math.max(0, ...points.flatMap((point) => of.map((measure) => point[measure] ?? 0)));
}

/** The place of the point closest to a time, or -1 when there are none. Points are in the order of time. */
export function nearest(points: Point[], t: number): number {
  let low = 0;
  let high = points.length;
  while (low < high) {
    const middle = (low + high) >> 1;
    if (points[middle].t < t) {
      low = middle + 1;
    } else {
      high = middle;
    }
  }
  if (low === points.length || (low > 0 && t - points[low - 1].t <= points[low].t - t)) {
    return low - 1;
  }
  return low;
}

export function withinWindow(points: Point[], end: number): Point[] {
  return points.filter((point) => point.t >= end - windowMs && point.t <= end);
}

/**
 * Whether the label of the moment lies on the label of a time. It is 64 pixels wide, has a
 * clear edge, and stays inside the ruler. The first time begins at the left end, and the
 * others stand in the middle of their line, a quarter of the width apart.
 */
export function covers(moment: number, tick: number, width: number): boolean {
  const half = tick === 0 ? 29 : 18;
  const middle = tick === 0 ? half : (tick * width) / 4;
  const at = Math.min(Math.max(moment * width, 32), width - 32);
  return Math.abs(at - middle) < 32 + half + 6;
}
