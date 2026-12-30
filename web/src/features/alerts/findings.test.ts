import { beforeAll, expect, it, vi } from "vitest";
import type { Finding } from "../../api/status";
import { pagePath } from "../../route";
import { holderOf, placeOf, sentenceOf } from "./findings";

type Sentences = { now: string; sentences: { id: string; params: Finding["params"]; text: string }[] };
let shared: Sentences;

beforeAll(async () => {
  const files = await vi.importActual<{ readFileSync(path: string, encoding: "utf8"): string }>("node:fs");
  shared = JSON.parse(files.readFileSync("../internal/watch/testdata/sentences.json", "utf8")) as Sentences;
});

// The same file holds the messages of the server to these sentences, so that both say the same.
it("says every finding in the words of the messages", () => {
  const now = Date.parse(shared.now);
  expect(shared.sentences.length).toBeGreaterThan(30);
  for (const { id, params, text } of shared.sentences) {
    expect(sentenceOf({ id, params }, now).replaceAll("\u00a0", " "), id).toBe(text);
  }
});

it("leads from every finding to a page", () => {
  for (const { id, params } of shared.sentences) {
    const place = placeOf({ id, params });
    expect(place, id).not.toBeNull();
    expect(pagePath(place!.to.page as Parameters<typeof pagePath>[0]), id).toMatch(/^\//);
  }
});

it("sends nobody to restart what a restart does not help, or what the page cannot restart", () => {
  const page = (id: string, reason?: string) => placeOf({ id, params: reason ? { reason } : {} })?.to.page;
  for (const id of ["postgres_down", "pgbouncer_down"]) {
    expect(page(id)).toBe("updates");
    expect(page(id, "unreachable")).toBe("updates");
    expect(page(id, "too_many_connections")).toBe("postgres-activity");
    expect(page(id, "starting")).toBe("logs");
    expect(page(id, "auth_failed")).toBe("logs");
    expect(page(id, "permission_denied")).toBe("logs");
  }
  expect(page("redis_down")).toBe("updates");
  expect(page("redis_down", "too_many_connections")).toBe("updates");
  expect(["starting", "auth_failed", "wrong_version"].map((reason) => page("redis_down", reason))).toEqual(["logs", "logs", "logs"]);
  expect(["postgres_down", "pgbouncer_down", "redis_down"].map((id) => page(id, "other_program"))).toEqual(["docs", "docs", "docs"]);
  expect([page("pgadmin_down"), page("redis_insight_down")]).toEqual(["logs", "logs"]);
  expect([page("postgres_down", "locks_full"), page("locks")]).toEqual(["postgres-activity", "postgres-activity"]);
});

it("names who holds the most locks, when the server knows it", () => {
  expect(holderOf({ id: "locks", params: { percent: 80, database: "shop", user: "app_shop" } })).toBe("The user app_shop holds the most, in shop.");
  expect(holderOf({ id: "locks", params: { percent: 100 } })).toBe("");
  expect(holderOf({ id: "connections", params: { database: "shop", user: "app_shop" } })).toBe("");
});

it("says without a guess that a service has a reason of a later version", () => {
  const services = { postgres_down: "PostgreSQL", pgbouncer_down: "PgBouncer", redis_down: "Redis" };
  for (const [id, service] of Object.entries(services)) {
    for (const reason of ["tired", "constructor"]) {
      const finding = { id, params: { reason } };
      expect(sentenceOf(finding, 0)).toBe(`${service} does not work as it should. Load this page again to see why.`);
      expect(placeOf(finding)?.to.page).toBe("logs");
    }
    expect(sentenceOf({ id, params: { reason: "unreachable" } }, 0)).toContain(`${service} does not answer`);
  }
  expect(sentenceOf({ id: "backup", params: { reason: "incomplete", count: 1, holds: ["redis", "mail"] } }, 0)).toBe(
    "The last backup has no good copy of 1 database, Redis and another part.",
  );
});

it("still says something about one that it does not know", () => {
  expect(sentenceOf({ id: "constructor", params: {} }, 0)).toBe("Something needs a look.");
  expect(placeOf({ id: "constructor", params: {} })).toBeNull();
});
