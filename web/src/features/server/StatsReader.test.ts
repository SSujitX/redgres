import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { StatsReader } from "./StatsReader";

const start = Date.parse("2026-12-24T10:00:00Z");
const iso = (t: number) => new Date(t).toISOString();
const settle = (time = 0) => vi.advanceTimersByTimeAsync(time);

type Server = { cpu: number; away: boolean; slow: boolean; history: "kept" | "missing" };
let server: Server;
let asked: string[];
let hidden = false;
let reader: StatsReader;

beforeEach(() => {
  vi.useFakeTimers({ now: start });
  server = { cpu: 10, away: false, slow: false, history: "kept" };
  asked = [];
  hidden = false;
  vi.spyOn(document, "hidden", "get").mockImplementation(() => hidden);
  vi.stubGlobal("fetch", async (input: RequestInfo | URL, init?: RequestInit) => {
    const url = String(input);
    asked.push(url.replace("/api/v1/server/", ""));
    if (server.slow) {
      await new Promise((_, reject) => init?.signal?.addEventListener("abort", () => reject(new DOMException("", "AbortError"))));
    }
    if (server.away) {
      throw new TypeError("Failed to fetch");
    }
    if (url.endsWith("/history")) {
      return server.history === "missing"
        ? Response.json({ error: { code: "dependency_unavailable" } }, { status: 503 })
        : Response.json({
            every_seconds: 10,
            points: Array.from({ length: 30 }, (_, index) => ({ at: iso(Date.now() - (30 - index) * 10_000), cpu_percent: 1 })),
          });
    }
    return Response.json({ at: iso(Date.now()), cpu: { percent: server.cpu, cores: 2, load: null }, services: null });
  });
  reader = new StatsReader();
});
afterEach(() => {
  reader.stop();
  vi.useRealTimers();
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
});

it("reads the last hour once, then the present every two seconds, and only the first question counts as use", async () => {
  reader.start();
  await settle();
  expect(asked).toEqual(["stats", "stats/history"]);
  expect(reader.snapshot()).toMatchObject({ live: "on", complete: true, everyMs: 10_000 });
  expect(reader.snapshot().points).toHaveLength(31);
  await settle(4000);
  expect(asked.slice(2)).toEqual(["stats?live=1", "stats?live=1"]);
});

it("keeps one point for ten seconds, with the newest number at the end", async () => {
  reader.start();
  await settle();
  server.cpu = 50;
  await settle(20_000);
  const { points } = reader.snapshot();
  // 30 kept by the server, one or two since then, and the present.
  expect(points.length).toBeGreaterThanOrEqual(32);
  expect(points.length).toBeLessThanOrEqual(33);
  expect(points.at(-1)).toMatchObject({ t: Date.now(), cpu: 50 });
  expect(points.map(({ t }) => t)).toEqual([...points.map(({ t }) => t)].sort((a, b) => a - b));
});

it("says that the server is gone, keeps the numbers, goes on by itself and fills the gap", async () => {
  reader.start();
  await settle();
  server.away = true;
  await settle(2000);
  expect(reader.snapshot().live).toBe("retrying");
  expect(reader.snapshot().stats?.cpu?.percent).toBe(10);
  await settle(60_000);
  server.away = false;
  asked = [];
  await settle(5000);
  expect(asked.slice(0, 2)).toEqual(["stats?live=1", "stats/history"]);
  expect(reader.snapshot().live).toBe("on");
});

it("gives up on an answer that does not come", async () => {
  reader.start();
  await settle();
  server.slow = true;
  await settle(2000);
  expect(reader.snapshot().live).toBe("on");
  await settle(10_000);
  expect(reader.snapshot().live).toBe("retrying");
});

it("asks for nothing while it is paused or while nobody sees the page", async () => {
  reader.start();
  await settle();
  asked = [];
  reader.follow(false);
  await settle(30_000);
  expect(asked).toEqual([]);
  expect(reader.snapshot().live).toBe("off");

  reader.follow(true);
  await settle();
  // It catches up with what the server kept meanwhile.
  expect(asked).toEqual(["stats?live=1", "stats/history"]);

  hidden = true;
  reader.onVisibility();
  asked = [];
  await settle(30_000);
  expect(asked).toEqual([]);
  hidden = false;
  reader.onVisibility();
  await settle();
  expect(asked[0]).toBe("stats?live=1");
});

it("shows the present also without the last hour, and asks for it again now and then", async () => {
  server.history = "missing";
  reader.start();
  await settle();
  expect(reader.snapshot()).toMatchObject({ complete: false, live: "on" });
  expect(reader.snapshot().points).toHaveLength(1);
  await settle(20_000);
  expect(asked.filter((path) => path === "stats/history")).toHaveLength(2);
  server.history = "kept";
  await settle(16_000);
  expect(reader.snapshot().complete).toBe(true);
});

it("says nothing after it was stopped", async () => {
  reader.start();
  await settle();
  const told = vi.fn();
  reader.subscribe(told);
  reader.stop();
  await settle(30_000);
  expect(told).not.toHaveBeenCalled();
});
