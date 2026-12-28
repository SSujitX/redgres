import { expect, it } from "vitest";
import { clock } from "./time";

it("says the time in UTC, as the logs and the audit do, and names the day when it is not today", () => {
  const evening = "2026-12-22T21:05:40Z";
  expect(clock(evening, new Date("2026-12-22T21:06:00Z"))).toBe("21:05\u00a0UTC");
  // Another day in UTC, whatever day it is where the browser stands.
  expect(clock(evening, new Date("2026-12-23T00:00:10Z"))).toBe("21:05\u00a0UTC on 22 Dec 2026");
  expect(clock("no time")).toBe("");
});
