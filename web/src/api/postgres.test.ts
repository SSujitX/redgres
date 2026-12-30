import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { followPostgresDatabases, type DatabaseListPayload } from "./postgres";

beforeEach(() => void vi.useFakeTimers());
afterEach(() => {
  vi.useRealTimers();
  vi.unstubAllGlobals();
});

it("asks for the databases until all of them are measured", async () => {
  const answers: DatabaseListPayload[] = [{ databases: [{ name: "shop", size: "" }], sizes_pending: true }, { databases: [{ name: "shop", size: "7 MB" }] }];
  const fetch = vi.fn(async () => Response.json(answers.shift()));
  vi.stubGlobal("fetch", fetch);
  const shown: unknown[] = [];
  const done = followPostgresDatabases(new AbortController().signal, ({ body }) => shown.push(body.databases?.[0].size));
  await vi.advanceTimersByTimeAsync(900);
  expect(shown).toEqual([""]);
  await vi.advanceTimersByTimeAsync(200);
  await done;
  expect(shown).toEqual(["", "7 MB"]);
  expect(fetch).toHaveBeenCalledTimes(2);
});

it("does not give up on a slow disk, and asks it less often", async () => {
  let asked = 0;
  vi.stubGlobal(
    "fetch",
    vi.fn(async () => {
      asked += 1;
      return Response.json({ databases: [], sizes_pending: asked < 40 });
    }),
  );
  const done = followPostgresDatabases(new AbortController().signal, () => {});
  await vi.advanceTimersByTimeAsync(60_000);
  expect(asked).toBeGreaterThan(30);
  expect(asked).toBeLessThan(35);
  await vi.advanceTimersByTimeAsync(120_000);
  await done;
  expect(asked).toBe(40);
});

it("stops when the page is left", async () => {
  vi.stubGlobal(
    "fetch",
    vi.fn(async (_input: RequestInfo | URL, init?: RequestInit) => {
      init?.signal?.throwIfAborted();
      return Response.json({ databases: [], sizes_pending: true });
    }),
  );
  const page = new AbortController();
  const shown = vi.fn();
  const done = followPostgresDatabases(page.signal, shown).catch(() => {});
  await vi.advanceTimersByTimeAsync(10);
  page.abort();
  await done;
  expect(shown).toHaveBeenCalledTimes(1);
});
