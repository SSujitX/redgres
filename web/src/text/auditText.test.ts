import { describe, expect, it, vi } from "vitest";
import { auditActionName, auditOutcomeName, formatDay, formatUtc, keyOfActor } from "./auditText";

describe("formatUtc", () => {
  it("shortens a stored timestamp without changing the time", () => {
    expect(formatUtc("2026-12-02T05:09:07.391236716Z")).toBe("2 Dec 2026, 05:09:07");
    expect(formatUtc("2026-08-24T00:00:00Z")).toBe("24 Aug 2026, 00:00:00");
  });

  it("returns anything else unchanged", () => {
    for (const value of ["", "yesterday", "2026-13-01T00:00:00Z", "2026-08-24T00:00:00+06:00"]) {
      expect(formatUtc(value)).toBe(value);
    }
  });
});

describe("auditActionName", () => {
  it("has words for every action the server records", async () => {
    const files = await vi.importActual<{ readFileSync(path: string, encoding: "utf8"): string }>("node:fs");
    const source = files.readFileSync("../internal/audit/audit.go", "utf8");
    const recorded = [...source.matchAll(/^\t"([a-z_.]+)": +keySet\(/gm)].map((match) => match[1]);
    expect(recorded.length).toBeGreaterThan(80);
    expect(recorded.filter((action) => auditActionName(action) === null)).toEqual([]);
  });

  it("says what was done to an extension of PostgreSQL", () => {
    expect(auditActionName("postgres.extension.install")).toBe("Install an extension");
    expect(auditActionName("postgres.extension.on")).toBe("Turn on an extension");
    expect(auditActionName("postgres.extension.off")).toBe("Turn off an extension");
    expect(auditActionName("postgres.extension.load")).toBe("Load an extension at the start of PostgreSQL");
    expect(auditActionName("postgres.extension.update")).toBe("Update an extension in its databases");
  });

  it("does not invent words for an unknown or inherited name", () => {
    expect(auditActionName("future.action")).toBeNull();
    expect(auditActionName("constructor")).toBeNull();
  });
});

it("auditOutcomeName reads like words", () => {
  // Sentence case, as everywhere: only the first letter is large.
  expect(auditOutcomeName("no_answer")).toBe("No answer");
  expect(auditOutcomeName("rate_limited")).toBe("Rate limited");
  expect(auditOutcomeName("success")).toBe("Success");
});

describe("keyOfActor", () => {
  it("names the API key, and never takes a typed user name for one", () => {
    expect(keyOfActor("key claude laptop", "postgres.rows.delete")).toBe("claude laptop");
    expect(keyOfActor("admin", "postgres.rows.delete")).toBeNull();
    expect(keyOfActor("key claude laptop", "owner.login")).toBeNull();
  });
});

it("formatDay leaves out the time", () => {
  expect(formatDay("2026-12-02T05:09:07.391236716Z")).toBe("2 Dec 2026");
});
