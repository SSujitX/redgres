import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { sessionEnd } from "../../api/client";
import { sessionNotice } from "./sessionNotice";

beforeEach(() => {
  vi.useFakeTimers();
  vi.setSystemTime(new Date("2026-12-28T10:00:00Z"));
});
afterEach(() => vi.useRealTimers());

const said = (fields?: Record<string, string>) =>
  sessionNotice(sessionEnd({ error: { code: "unauthorized", message: "x", fields } })).replaceAll("\u00a0", " ");

it("says who ended the session, when and from where", () => {
  const at = "2026-12-27T18:10:02Z";
  expect(said({ reason: "signed_in_elsewhere", at, address: "203.0.113.7" })).toBe(
    "Somebody signed in from 203.0.113.7 and that ended your session, yesterday, 18:10 UTC. If that was not you, sign in and change your password.",
  );
  expect(said({ reason: "signed_in_elsewhere", at, address: "127.0.0.1" })).toContain(
    "signed in from the server itself, as through SSH, and that ended your session, yesterday",
  );
  expect(said({ reason: "signed_in_elsewhere", at })).toContain("Somebody signed in and that ended your session, yesterday");
  expect(said({ reason: "password_changed", at })).toBe("Somebody set a new owner password on the server, yesterday, 18:10 UTC. Sign in with the new one.");
});

it("says that a session expired when nothing else is known", () => {
  const expired = "Your session has expired. Sign in again to continue.";
  expect(said()).toBe(expired);
  expect(said({ reason: "signed_in_elsewhere" })).toBe(expired);
  expect(said({ reason: "something new", at: "2026-12-27T18:10:02Z" })).toBe(expired);
  expect(sessionNotice(sessionEnd(null))).toBe(expired);
});
