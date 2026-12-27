import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { apiRequest } from "../../api/client";
import * as leaveGuard from "../leaveGuard";
import { HealthReader, toLookAt } from "./HealthReader";

const server = { redis: "ok" as "ok" | "unavailable", findings: [] as object[], away: "" as "" | "refused" | "tunnel" | "silent", failing: false };
let asked: string[] = [];
let reader: HealthReader;

function answer(url: string, init?: RequestInit): Response | Promise<Response> {
  if (server.away === "refused") {
    throw new TypeError("Failed to fetch");
  }
  if (server.away === "tunnel") {
    return new Response("<h1>502</h1>", { status: 502 });
  }
  if (server.away === "silent") {
    return new Promise((_, reject) => init?.signal?.addEventListener("abort", () => reject(new DOMException("", "AbortError"))));
  }
  if (!url.startsWith("/api/v1/status")) {
    return Response.json({});
  }
  if (server.failing) {
    return Response.json({ error: { code: "dependency_unavailable", message: "Storage is gone" } }, { status: 503 });
  }
  const redis = server.redis === "ok" ? { id: "redis", state: "ok" } : { id: "redis", state: "unavailable", reason: "unreachable" };
  return Response.json({
    components: [
      { id: "redgres_state", state: "ok" },
      { id: "postgres_direct", state: "ok" },
      { id: "pgbouncer", state: "not_configured" },
      redis,
      { id: "tool_links", state: "not_configured" },
    ],
    findings: server.findings,
    request_id: "a".repeat(32),
  });
}

const seconds = (count: number) => vi.advanceTimersByTimeAsync(count * 1000);
const state = () => reader.snapshot().state;

function show(visible: boolean) {
  Object.defineProperty(document, "hidden", { configurable: true, get: () => !visible });
  document.dispatchEvent(new Event("visibilitychange"));
}

beforeEach(() => {
  vi.useFakeTimers();
  Object.assign(server, { redis: "ok", findings: [], away: "", failing: false });
  asked = [];
  vi.stubGlobal(
    "fetch",
    vi.fn(async (url: string, init?: RequestInit) => {
      if (url.startsWith("/api/v1/status")) {
        asked.push(url);
      }
      return answer(url, init);
    }),
  );
  reader = new HealthReader();
  reader.start();
});

afterEach(() => {
  reader.stop();
  Reflect.deleteProperty(document, "hidden");
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
  vi.useRealTimers();
});

it("reads the health when it starts, and not again while all is well and the owner reads", async () => {
  expect(new HealthReader().snapshot().state).toBe("loading");
  await seconds(0);
  expect(state()).toBe("healthy");
  await seconds(299);
  expect(asked).toEqual(["/api/v1/status"]);
  await seconds(2);
  expect(asked).toEqual(["/api/v1/status", "/api/v1/status?live=1"]);
});

it("reads it again when a page saw something, and keeps the last answer until then", async () => {
  await seconds(0);
  server.redis = "unavailable";
  const seen: string[] = [];
  reader.subscribe(() => seen.push(state()));
  reader.look();
  expect(state()).toBe("healthy");
  await seconds(0);
  expect(seen).toEqual(["degraded"]);

  // The service comes back by itself, and so does the green mark.
  server.redis = "ok";
  await seconds(16);
  expect(state()).toBe("healthy");
  expect(seen).toEqual(["degraded", "healthy"]);
});

it.each(["refused", "tunnel"] as const)("is not green when a request finds nobody (%s), and looks again when one is answered", async (away) => {
  await seconds(0);
  server.away = away;
  await apiRequest("/api/v1/audit").catch(() => {});
  await seconds(0);
  expect(state()).toBe("unavailable");
  expect(reader.snapshot().components).toBeNull();
  const before = asked.length;
  await apiRequest("/api/v1/audit").catch(() => {});
  await seconds(0);
  expect(asked).toHaveLength(before);

  server.away = "";
  await apiRequest("/api/v1/audit");
  await seconds(0);
  expect(state()).toBe("healthy");
});

it("does not wait for ever for an answer", async () => {
  await seconds(0);
  server.away = "silent";
  reader.look();
  await seconds(9);
  expect(state()).toBe("healthy");
  await seconds(2);
  expect(state()).toBe("unavailable");
});

it("does not ask in a circle when the server answers everything but this", async () => {
  await seconds(0);
  server.failing = true;
  reader.look();
  await seconds(0);
  expect(reader.snapshot()).toMatchObject({ state: "unavailable", error: "Storage is gone." });
  const before = asked.length;
  for (let count = 0; count < 5; count++) {
    await apiRequest("/api/v1/audit");
  }
  await seconds(1);
  expect(asked).toHaveLength(before);
});

it("asks nothing while nobody looks, and at once when the window is back after a while", async () => {
  await seconds(0);
  show(false);
  await seconds(3600);
  expect(asked).toHaveLength(1);
  server.redis = "unavailable";
  show(true);
  await seconds(0);
  expect(state()).toBe("degraded");

  server.redis = "ok";
  await seconds(16);
  const before = asked.length;
  show(false);
  await seconds(5);
  show(true);
  await seconds(0);
  expect(asked).toHaveLength(before);
});

it("waits with its own questions while something is open that would be lost", async () => {
  await seconds(0);
  const open = vi.spyOn(leaveGuard, "leaveNeedsAnswer").mockReturnValue(true);
  await seconds(900);
  expect(asked).toHaveLength(1);
  open.mockReturnValue(false);
  await seconds(301);
  expect(asked).toHaveLength(2);
});

it("lets the answer to the owner come first, and stops with the console", async () => {
  await seconds(0);
  reader.refresh();
  reader.look();
  expect(reader.snapshot().loading).toBe(true);
  await seconds(0);
  expect(asked).toEqual(["/api/v1/status", "/api/v1/status"]);
  reader.stop();
  await seconds(3600);
  expect(asked).toHaveLength(2);
});

it("is green only when nothing needs a look, and then asks once a minute whether that is over", async () => {
  const finding = { level: "look", since: "2026-12-28T09:00:00Z", params: {} };
  server.findings = [
    { ...finding, id: "backup" },
    { ...finding, id: "new_address", level: "note" },
  ];
  reader.look();
  await seconds(0);
  expect(state()).toBe("degraded");
  expect(toLookAt(reader.snapshot().findings)).toBe(1);

  const before = asked.length;
  await seconds(59);
  expect(asked).toHaveLength(before);
  // What only happened is no fault, so the mark is green beside it.
  server.findings = [{ ...finding, id: "new_address", level: "note" }];
  await seconds(2);
  expect(asked).toHaveLength(before + 1);
  expect(state()).toBe("healthy");
  expect(reader.snapshot().findings).toHaveLength(1);
});
