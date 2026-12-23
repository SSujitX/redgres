import { afterEach, beforeEach, expect, it, vi } from "vitest";
import type { LogEntry, LogPage, LogQuery } from "../../api/logs";
import { LogReader } from "./LogReader";

const query: LogQuery = { source: "redis", level: "", since: "", text: "" };

function entries(from: number, count: number): LogEntry[] {
  return Array.from({ length: count }, (_, index) => ({
    id: `f${from + index}`,
    time: new Date(Date.UTC(2026, 11, 23) + (from + index) * 1000).toISOString(),
    level: "info",
    origin: "redis",
    text: `line ${from + index}`,
    cut: false,
  }));
}

/** A log of `total` lines, with the line number as its position, as the server pages it. */
function serve(log: { total: number; partial?: boolean; fails?: boolean }) {
  const asked: URLSearchParams[] = [];
  vi.stubGlobal("fetch", async (input: RequestInfo | URL, init?: RequestInit) => {
    const values = new URL(String(input), "http://x").searchParams;
    asked.push(values);
    await Promise.resolve();
    init?.signal?.throwIfAborted();
    if (log.fails) {
      return Response.json({ error: { code: "dependency_unavailable", message: "The logs are unavailable" } }, { status: 503 });
    }
    const limit = Number(values.get("limit"));
    const after = values.get("after");
    const start = after === null ? Math.max(0, Number(values.get("before") ?? log.total) - limit) : Number(after);
    const end = after === null ? Number(values.get("before") ?? log.total) : Math.min(log.total, start + limit);
    const page: LogPage = {
      entries: entries(start, end - start),
      older: start === 0 && after === null ? "" : String(start),
      newest: String(end),
      partial: log.partial ?? false,
    };
    return Response.json(page);
  });
  return asked;
}

const numbers = (reader: LogReader) => reader.snapshot().entries.map((entry) => Number(entry.id.slice(1)));
const inOrder = (from: number, count: number) => Array.from({ length: count }, (_, index) => from + index);
const settle = (time = 0) => vi.advanceTimersByTimeAsync(time);

beforeEach(() => {
  vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout"] });
});
afterEach(() => {
  vi.useRealTimers();
  vi.unstubAllGlobals();
});

it("opens at the newest lines, follows new ones and goes back to the first without a gap", async () => {
  const log = { total: 450 };
  serve(log);
  const reader = new LogReader();
  await reader.open(query);
  expect(numbers(reader)).toEqual(inOrder(250, 200));
  expect(reader.snapshot()).toMatchObject({ phase: "ready", older: "more", live: "on", arrived: 0 });

  log.total = 453;
  await settle(2000);
  expect(numbers(reader)).toEqual(inOrder(250, 203));

  await reader.loadOlder();
  await reader.loadOlder();
  expect(numbers(reader)).toEqual(inOrder(0, 453));
  expect(reader.snapshot().older).toBe("none");
  reader.stop();
});

it("counts what arrives below while the reader looks further up", async () => {
  const log = { total: 300 };
  serve(log);
  const reader = new LogReader();
  await reader.open(query);
  reader.look(false);
  log.total = 304;
  await settle(2000);
  log.total = 305;
  await settle(2000);
  expect(reader.snapshot().arrived).toBe(5);
  reader.look(true);
  expect(reader.snapshot().arrived).toBe(0);
  reader.stop();
});

it("lets the oldest lines go only at the end, and finds them again", async () => {
  const log = { total: 1000 };
  serve(log);
  const reader = new LogReader();
  await reader.open(query);
  for (let round = 0; round < 8; round += 1) {
    log.total += 500;
    await settle(2000);
  }
  const kept = numbers(reader);
  expect(kept.length).toBeLessThanOrEqual(1500);
  expect(kept).toEqual(inOrder(5000 - kept.length, kept.length));
  expect(reader.snapshot().older).toBe("more");
  await reader.loadOlder();
  expect(numbers(reader)).toEqual(inOrder(5000 - kept.length - 200, kept.length + 200));

  // Nobody looks at the end: nothing goes, and the page stops asking at some point.
  reader.look(false);
  const asked = serve(log);
  for (let round = 0; round < 20; round += 1) {
    log.total += 500;
    await settle(2000);
  }
  expect(reader.snapshot().arrived).toBe(2000);
  const until = asked.length;
  await settle(60_000);
  expect(asked).toHaveLength(until);
  reader.look(true);
  await settle(5000);
  expect(numbers(reader).at(-1)).toBe(log.total - 1);
  reader.stop();
});

it("never asks twice for the same lines", async () => {
  const log = { total: 10 };
  serve(log);
  const reader = new LogReader();
  await reader.open(query);
  log.total = 12;
  await settle(1999);
  // All of these want new lines at once.
  reader.onVisibility();
  reader.follow(false);
  reader.follow(true);
  reader.onVisibility();
  await settle(1);
  reader.follow(true);
  await settle(1);
  expect(numbers(reader)).toEqual(inOrder(0, 12));
  reader.stop();
});

it("stops while the tab is hidden and when it is paused", async () => {
  const log = { total: 10 };
  const asked = serve(log);
  const reader = new LogReader();
  await reader.open(query);
  const hidden = vi.spyOn(document, "hidden", "get").mockReturnValue(true);
  reader.onVisibility();
  await settle(60_000);
  expect(asked).toHaveLength(1);
  hidden.mockReturnValue(false);
  log.total = 11;
  reader.onVisibility();
  await settle();
  expect(numbers(reader)).toEqual(inOrder(0, 11));
  reader.follow(false);
  await settle(60_000);
  expect(asked).toHaveLength(2);
  expect(reader.snapshot().live).toBe("off");
  reader.stop();
  hidden.mockRestore();
});

it("goes on by itself after the server did not answer", async () => {
  const log = { total: 10, fails: false };
  serve(log);
  const reader = new LogReader();
  await reader.open(query);
  log.fails = true;
  await settle(2000);
  expect(reader.snapshot()).toMatchObject({ phase: "ready", live: "retrying" });
  log.fails = false;
  log.total = 12;
  await settle(5000);
  expect(reader.snapshot().live).toBe("on");
  expect(numbers(reader)).toEqual(inOrder(0, 12));

  log.fails = true;
  await reader.open({ ...query, text: "x" });
  expect(reader.snapshot()).toMatchObject({ phase: "failed", error: "The logs are unavailable.", entries: [], shown: null });
  reader.stop();
});

it("shows only the answer to the last question", async () => {
  serve({ total: 10 });
  const reader = new LogReader();
  const first = reader.open({ ...query, text: "a" });
  const second = reader.open({ ...query, text: "ab" });
  await Promise.all([first, second]);
  expect(reader.snapshot().shown?.text).toBe("ab");
  reader.stop();
});

it("waits for a yes when the server stopped a long search", async () => {
  serve({ total: 500, partial: true });
  const reader = new LogReader();
  await reader.open(query);
  expect(reader.snapshot().older).toBe("stopped");
  reader.stop();
});
