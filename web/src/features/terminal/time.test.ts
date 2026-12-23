import { expect, it } from "vitest";
import { clock } from "./time";

it("counts the hours to 24, and names the day when it is not today", () => {
  const evening = new Date(2026, 11, 22, 21, 5);
  expect(clock(evening.toISOString(), evening)).toBe("21:05");
  expect(clock(new Date(2026, 11, 22, 0, 5).toISOString(), evening)).toBe("00:05");
  expect(clock(evening.toISOString(), new Date(2026, 11, 23))).toMatch(/^21:05 on .*22/);
  expect(clock("no time")).toBe("");
});
