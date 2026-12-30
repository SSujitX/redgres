import { describe, expect, it } from "vitest";
import { isStatusPayload } from "./status";

function validComponents(): unknown[] {
  return [
    { id: "redgres_state", state: "ok" },
    { id: "postgres_direct", state: "unavailable", reason: "unreachable" },
    { id: "pgbouncer", state: "not_configured" },
    { id: "redis", state: "ok" },
    { id: "tool_links", state: "not_configured" },
  ];
}

function validPayload(): Record<string, unknown> {
  return {
    components: validComponents(),
    request_id: "0123456789abcdef0123456789abcdef",
  };
}

describe("isStatusPayload", () => {
  it("accepts the fixed complete status contract", () => {
    expect(isStatusPayload(validPayload())).toBe(true);
  });

  it.each(["too_many_connections", "locks_full", "starting", "auth_failed", "permission_denied", "wrong_version", "busy", "other_program"])(
    "accepts the reason %s",
    (reason) => {
      const refused = validComponents().map((item, index) => (index === 1 ? { id: "postgres_direct", state: "unavailable", reason } : item));
      expect(isStatusPayload({ ...validPayload(), components: refused })).toBe(true);
    },
  );

  it("knows a tool that cannot be asked, and one that does not answer", () => {
    for (const tool of [{ state: "set_up" }, { state: "unavailable", reason: "unreachable" }]) {
      const components = [...validComponents().slice(0, 4), { id: "tool_links", ...tool }];
      expect(isStatusPayload({ ...validPayload(), components })).toBe(true);
    }
  });

  it("takes findings, also one that this version of the page does not know", () => {
    const finding = { id: "something_new", level: "look", since: "2026-12-28T12:00:00Z", params: {} };
    expect(isStatusPayload({ ...validPayload(), findings: [] })).toBe(true);
    expect(isStatusPayload({ ...validPayload(), findings: [finding] })).toBe(true);
    for (const wrong of [{ level: "loud" }, { since: "yesterday" }, { params: null }, { id: 7 }]) {
      expect(isStatusPayload({ ...validPayload(), findings: [{ ...finding, ...wrong }] })).toBe(false);
    }
    expect(isStatusPayload({ ...validPayload(), findings: null })).toBe(false);
  });

  it("takes what a later version adds, for the page that stays open while the server is updated", () => {
    const later = validComponents().map((item, index) =>
      index === 1 ? { id: "postgres_direct", state: "unavailable", reason: "tired", since: "today" } : item,
    );
    expect(isStatusPayload({ ...validPayload(), components: later, advice: [] })).toBe(true);
  });

  it.each([
    ["empty component list", { ...validPayload(), components: [] }],
    ["missing component", { ...validPayload(), components: validComponents().slice(0, 4) }],
    ["duplicate component", { ...validPayload(), components: validComponents().map((item, index) => (index === 1 ? validComponents()[0] : item)) }],
    ["wrong component order", { ...validPayload(), components: [validComponents()[1], validComponents()[0], ...validComponents().slice(2)] }],
    [
      "unknown state",
      { ...validPayload(), components: validComponents().map((item, index) => (index === 0 ? { id: "redgres_state", state: "mystery" } : item)) },
    ],
    [
      "redgres not configured",
      { ...validPayload(), components: validComponents().map((item, index) => (index === 0 ? { id: "redgres_state", state: "not_configured" } : item)) },
    ],
    [
      "PgBouncer not implemented",
      { ...validPayload(), components: validComponents().map((item, index) => (index === 2 ? { id: "pgbouncer", state: "not_implemented" } : item)) },
    ],
    [
      "missing unavailable reason",
      { ...validPayload(), components: validComponents().map((item, index) => (index === 1 ? { id: "postgres_direct", state: "unavailable" } : item)) },
    ],
    [
      "empty unavailable reason",
      {
        ...validPayload(),
        components: validComponents().map((item, index) => (index === 1 ? { id: "postgres_direct", state: "unavailable", reason: "" } : item)),
      },
    ],
    [
      "reason of a part that works",
      {
        ...validPayload(),
        components: validComponents().map((item, index) => (index === 1 ? { id: "postgres_direct", state: "ok", reason: "unreachable" } : item)),
      },
    ],
    ["missing request ID", { components: validComponents() }],
    ["invalid request ID", { ...validPayload(), request_id: "not-lowercase-hex" }],
  ])("rejects a malformed %s envelope", (_name, payload) => {
    expect(isStatusPayload(payload)).toBe(false);
  });
});
