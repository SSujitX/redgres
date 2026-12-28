import { describe, expect, it } from "vitest";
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

// The keys of allowedMetadataKeys in internal/audit/audit.go.
const recorded = [
  "owner.create",
  "owner.login",
  "owner.login.code",
  "owner.confirm",
  "owner.two_step.on",
  "owner.two_step.off",
  "owner.recovery_codes.new",
  "owner.logout",
  "owner.replace",
  "owner.password_change",
  "redis.user.create",
  "redis.user.update",
  "redis.user.enable",
  "redis.user.disable",
  "redis.user.reveal",
  "redis.user.rotate",
  "redis.user.delete",
  "redis.keys.update",
  "redis.keys.expire",
  "redis.keys.delete",
  "redis.keys.clear",
  "settings.change",
  "settings.storage",
  "postgres.access",
  "postgres.database.create",
  "postgres.credential.reveal",
  "postgres.credential.rotate",
  "postgres.role.limit",
  "postgres.database.duplicate",
  "postgres.rows.insert",
  "postgres.rows.update",
  "postgres.rows.delete",
  "postgres.table.truncate",
  "postgres.database.truncate",
  "postgres.database.drop",
  "postgres.activity.cancel",
  "postgres.activity.end",
  "postgres.extension.install",
  "postgres.extension.on",
  "postgres.extension.off",
  "postgres.extension.load",
  "postgres.extension.update",
  "server.update",
  "server.clean",
  "server.restart",
  "server.reboot",
  "server.upgrade",
  "domain.token.set",
  "domain.apply",
  "domain.access.allow",
  "domain.confirm_reachable",
  "domain.disconnect",
  "domain.oauth.client",
  "domain.oauth.connect",
  "domain.tls.issue",
  "domain.manual.apply",
  "domain.manual.access",
  "apikey.create",
  "apikey.delete",
  "apikey.use",
  "apikey.many_addresses",
  "apikey.refused",
  "terminal.open",
  "terminal.end",
  "terminal.password",
  "backup.copies",
  "backup.copies.test",
  "backup.copies.send",
  "backup.copies.password",
  "tools.launch",
  "tools.pgadmin.reveal",
];

describe("auditActionName", () => {
  it("has words for every action the server records", () => {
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
