import { expect, it } from "vitest";
import type { Stats } from "../../api/server";
import type { Point } from "./series";
import {
  clock,
  duration,
  fineShare,
  listOf,
  plainSize,
  plainText,
  problemsOf,
  rate,
  roundRate,
  serviceName,
  share,
  size,
  sizeOf,
  someOf,
  stopwatch,
} from "./words";

const KIB = 1024;
const MIB = 1024 ** 2;
const GIB = 1024 ** 3;
const plain = (text: string) => text.replaceAll("\u00a0", " ");

it("reads a sentence with names in it as text, without what could hide in a name", () => {
  expect(plainText("Cleaning up")).toBe("Cleaning up");
  expect(plainText(["Turn on pgvector in ", ["sh\u202eop"], "?"])).toBe("Turn on pgvector in sh\ufffdop?");
  expect(plainText([["blog", "shop", "wiki"], " are here."])).toBe("blog, shop and wiki are here.");
});

it("writes sizes so that they stay with their unit and hold no useless digit", () => {
  expect(size(3.1 * GIB)).toBe("3.1\u00a0GB");
  expect(plain(size(312 * MIB))).toBe("312 MB");
  expect(plain(size(1012.4 * MIB))).toBe("1012 MB");
  expect(plain(size(4 * GIB))).toBe("4.0 GB");
  expect(plain(plainSize(4 * GIB))).toBe("4 GB");
  expect(plain(sizeOf(3.1 * GIB, 7.75 * GIB))).toBe("3.1 of 7.8 GB");
  expect(plain(sizeOf(120 * MIB, 2 * GIB))).toBe("120 MB of 2.0 GB");
});

it("writes shares without a digit that would only flicker, and never rounds to nothing or to all", () => {
  expect([0, 0.2, 1.4, 12.5, 99.4, 99.7, 100].map(share)).toEqual(["0%", "<1%", "1%", "13%", "99%", "99%", "100%"]);
  expect(fineShare(0.04)).toBe("0.0%");
});

it("writes rates, with nothing below a kilobyte", () => {
  expect([0, 12, 340.2 * KIB, 1023 * KIB, 1.24 * MIB, 214 * MIB].map(rate).map(plain)).toEqual([
    "0 KB/s",
    "<1 KB/s",
    "340 KB/s",
    "1.0 MB/s",
    "1.2 MB/s",
    "214 MB/s",
  ]);
  expect(plain(roundRate(5 * MIB))).toBe("5 MB/s");
});

it("writes times and lists", () => {
  expect(clock(Date.parse("2026-12-24T09:05:07.900Z"))).toBe("09:05:07");
  expect([-5, 1000, 59_000, 60_000, 3_540_000, 3_600_000, 170_000_000, 200_000_000].map(duration)).toEqual([
    "0 seconds",
    "1 second",
    "59 seconds",
    "1 minute",
    "59 minutes",
    "1 hour",
    "47 hours",
    "2 days",
  ]);
  expect([0, 84_000, 3_725_000].map(stopwatch)).toEqual(["0:00", "1:24", "1:02:05"]);
  expect([[], ["a"], ["a", "b"], ["a", "b", "c"]].map(listOf)).toEqual(["", "a", "a and b", "a, b and c"]);
  expect(someOf(["a", "b", "c", "d"])).toBe("a, b, c and d");
  expect(someOf(["a", "b", "c", "d", "e"])).toBe("a, b, c and 2 more");
  expect(serviceName("redis_insight")).toBe("Redis Insight");
  // A name that this version does not know, and one that every object has.
  expect(serviceName("constructor")).toBe("constructor");
});

const disk = (free: number, more = {}) => ({ mount: "/", type: "ext4", total_bytes: 100, used_bytes: 100 - free, free_bytes: free, files_percent: 3, ...more });
const stats = (more: Partial<Stats>): Stats => ({
  at: "2026-12-24T10:00:00Z",
  system: null,
  cpu: null,
  memory: null,
  disks: [],
  disk_activity: null,
  network: null,
  services: [],
  processes: [],
  ...more,
});
const service = (id: string, running: boolean) => ({ id, running, cpu_percent: null, memory_bytes: null, processes: null });
const points = (seconds: number, cpu: number, memory: number): Point[] =>
  Array.from({ length: seconds / 10 + 1 }, (_, index) => ({ t: index * 10_000, cpu, memory, received: null, sent: null, read: null, written: null }));

it("says nothing about a server that is fine or hides what it does", () => {
  expect(problemsOf(stats({}), [])).toEqual([]);
  expect(problemsOf(stats({ disks: [disk(10)], services: [service("redis", true), service("other", false)] }), points(300, 89, 89))).toEqual([]);
});

it("knows the disk with the databases on every system", () => {
  const holds = ["/", "/var/lib", "/var/lib/postgresql", "/var/lib/postgresql/18", "/var/lib/pgsql", "/var/lib/pgsql/18/data"];
  for (const mount of [...holds, "/var/lib/pg", "/var/lib/pgsql-old", "/var/lib/docker"]) {
    const [problem] = problemsOf(stats({ disks: [disk(4, { mount })] }), []);
    expect([mount, problem.text.endsWith("PostgreSQL stops when its disk is full.")]).toEqual([mount, holds.includes(mount)]);
  }
});

it("names what is not running and what runs out", () => {
  const found = problemsOf(
    stats({
      disks: [disk(4), disk(7, { mount: "/boot" }), disk(0.4, { mount: "/data" }), disk(50, { mount: "/mail", files_percent: 97 })],
      services: [service("postgresql", true), service("pgbouncer", false), service("redis", false)],
    }),
    points(300, 97, 93),
  );
  expect(found.map(({ text }) => text)).toEqual([
    "PgBouncer and Redis are not running.",
    "Only 4% of the disk is free. PostgreSQL stops when its disk is full.",
    "Only 7% of the disk at /boot is free. What writes there fails when it is full.",
    "Less than 1% of the disk at /data is free. What writes there fails when it is full.",
    "Almost no more files fit on the disk at /mail, although it has space left. New files are refused at the limit.",
    "The memory is almost used up. When it is, Linux ends a program, and often that is PostgreSQL.",
    "The processor has been busy for five minutes without a break.",
  ]);
  expect(found.map(({ way }) => way)).toEqual(["restart", "clean", "clean", "disk", "disk", "memory", "processor"]);
});

it("does not cry over a peak", () => {
  expect(problemsOf(stats({}), points(60, 99, 20))).toEqual([]);
});
