import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { ActivityReader } from "./ActivityReader";

const settle = (time = 0) => vi.advanceTimersByTimeAsync(time);
const body = () => ({
  at: new Date().toISOString(),
  sees_all: true,
  connections: { used: 3, max: 100, kept: 3, databases: null },
  sessions: null,
  more: false,
});

let answer: () => Response | Promise<Response>;
let asked: string[];
let hidden = false;
let reader: ActivityReader;

beforeEach(() => {
  vi.useFakeTimers({ now: Date.parse("2026-12-28T10:00:00Z") });
  answer = () => Response.json(body());
  asked = [];
  hidden = false;
  vi.spyOn(document, "hidden", "get").mockImplementation(() => hidden);
  vi.stubGlobal("fetch", async (input: RequestInfo | URL) => {
    asked.push(String(input).replace("/api/v1/postgres/", ""));
    return answer();
  });
  reader = new ActivityReader();
});
afterEach(() => {
  reader.stop();
  vi.useRealTimers();
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
});

it("asks every three seconds, and only the first question counts as use", async () => {
  reader.start();
  await settle();
  expect(asked).toEqual(["activity"]);
  expect(reader.snapshot()).toMatchObject({ live: "on", problem: "", now: { connections: { used: 3, databases: [] }, sessions: [] } });
  await settle(6000);
  expect(asked.slice(1)).toEqual(["activity?live=1", "activity?live=1"]);
});

it("says why nothing comes, keeps what it had and goes on by itself", async () => {
  reader.start();
  await settle();
  answer = () => Response.json({ error: { code: "dependency_unavailable", message: "All connections are in use." } }, { status: 503 });
  await settle(3000);
  expect(reader.snapshot()).toMatchObject({ live: "retrying", problem: "All connections are in use.", now: { sees_all: true } });
  answer = () => Promise.reject(new TypeError("Failed to fetch"));
  await settle(5000);
  expect(reader.snapshot().problem).toBe("Redgres did not answer, so there is nothing new to show.");
  answer = () => Response.json(body());
  await settle(5000);
  expect(reader.snapshot()).toMatchObject({ live: "on", problem: "" });
});

it("takes an answer of another shape for none", async () => {
  answer = () => Response.json({ sessions: [] });
  reader.start();
  await settle();
  expect(reader.snapshot()).toMatchObject({ now: null, live: "retrying", problem: "Redgres did not answer, so there is nothing to show." });
});

it("rests while nobody looks or the owner paused it, and still looks once after something was stopped", async () => {
  reader.start();
  await settle();
  hidden = true;
  reader.onVisibility();
  await settle(60_000);
  expect(asked).toHaveLength(1);
  hidden = false;
  reader.onVisibility();
  await settle();
  expect(asked).toHaveLength(2);

  reader.follow(false);
  await settle(60_000);
  expect(asked).toHaveLength(2);
  expect(reader.snapshot().live).toBe("off");
  reader.look();
  await settle(60_000);
  expect(asked).toHaveLength(3);
  expect(reader.snapshot().live).toBe("off");
});
