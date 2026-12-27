import { expect, it, vi } from "vitest";
import { backupsNow, everyDay } from "../../../e2e/backups-data";
import type { Day } from "../../api/backups";
import { daysText, halfHours, hereText, nextText, offText, often, scheduleText, timesOf } from "./scheduleText";

it.each<[string, string]>([
  ["mon tue wed thu fri sat sun", "Every day"],
  ["sun", "Every Sunday"],
  ["sat sun", "Sat, Sun"],
  ["mon tue wed", "Monday to Wednesday"],
  ["mon tue wed thu fri", "Monday to Friday"],
  ["tue wed thu fri sat sun", "Tuesday to Sunday"],
  ["mon tue thu fri sat sun", "Every day except Wednesday"],
  ["mon wed fri", "Mon, Wed, Fri"],
  ["mon tue thu fri", "Mon, Tue, Thu, Fri"],
  // The order is that of the week, also when somebody wrote the file on the server by hand.
  ["fri mon wed", "Mon, Wed, Fri"],
  ["", ""],
])("says the days in words: %s", (days, words) => {
  expect(daysText(days.split(" ") as Day[])).toBe(words);
});

it("says the days and the time together", () => {
  const workdays: Day[] = ["mon", "tue", "wed", "thu", "fri"];
  expect(scheduleText({ days: workdays, time: "02:30", every: 0 })).toBe("Monday to Friday at\u00a002:30");
  expect(scheduleText({ days: workdays, time: "02:30", every: 6 })).toBe("Monday to Friday, every\u00a06\u00a0hours");
  expect(scheduleText({ days: everyDay.days, time: "02:30", every: 6 })).toBe("Every\u00a06\u00a0hours");
  expect(scheduleText({ days: everyDay.days, time: "02:30", every: 1 })).toBe("Every hour");
});

// The same as Clocks in internal/backupwork/schedule.go.
it.each([
  ["02:30", 0, "02:30"],
  ["02:30", 12, "02:30 14:30"],
  ["14:00", 6, "02:00 08:00 14:00 20:00"],
  ["23:30", 4, "03:30 07:30 11:30 15:30 19:30 23:30"],
])("counts the times of a day from the chosen one in both directions: %s, %i", (time, every, times) => {
  expect(timesOf(time, every).join(" ")).toBe(times);
});

it("offers only what divides a day", () => {
  expect(often.map(({ every }) => every)).toEqual([0, 12, 6, 4, 3, 2, 1]);
  expect(timesOf("02:30", 1)).toHaveLength(24);
});

it("offers every half hour of a day", () => {
  expect(halfHours).toHaveLength(48);
  expect(halfHours.slice(0, 3)).toEqual(["00:00", "00:30", "01:00"]);
  expect(halfHours.at(-1)).toBe("23:30");
});

it.each([
  ["02:30", 0, 360, "08:30"],
  ["02:30", 60, 60, ""],
  ["02:30", 0, -240, "22:30 on the day before"],
  ["23:30", 0, 60, "00:30 on the day after"],
  ["00:00", 0, 330, "05:30"],
  // Auckland and Los Angeles
  ["00:00", 780, -480, "03:00 on the day before"],
  ["23:30", -480, 780, "20:30 on the day after"],
])("says what %s of the server is for the owner (%i, %i)", (time, server, here, words) => {
  expect(hereText(time, server, here)).toBe(words);
});

it.each([
  ["2026-12-26T02:30:00Z", "UTC", 0, "tomorrow, 02:30 UTC"],
  ["2026-12-26T01:30:00Z", "Europe/Berlin", 60, "tomorrow, 02:30 (01:30 UTC)"],
  // The day is that of the server: there it is the 26th already.
  ["2026-12-25T23:00:00Z", "Europe/Berlin", 60, "tomorrow, 00:00 (23:00 UTC)"],
  ["2026-12-28T04:30:00Z", "America/New_York", -300, "27 Dec, 23:30 (04:30 UTC)"],
  // Half past two does not exist on the day when summer time begins.
  ["2027-03-28T01:30:00Z", "Europe/Berlin", 60, "28 Mar 2027, 03:30 (01:30 UTC)"],
  ["2027-03-29T00:30:00Z", "Europe/Berlin", 60, "29 Mar 2027, 02:30 (00:30 UTC)"],
  // Without a name that this browser knows, by the clock of now.
  ["2026-12-26T01:30:00Z", "", 60, "tomorrow, 02:30 (01:30 UTC)"],
  ["2026-12-26T01:30:00Z", "Mars/Base", 60, "tomorrow, 02:30 (01:30 UTC)"],
])("says when the next one begins: %s in %s", (next_at, zone, offset_minutes, words) => {
  vi.useFakeTimers({ now: new Date(backupsNow), toFake: ["Date"] });
  expect(nextText({ ...everyDay, next_at, zone, offset_minutes }).replaceAll("\u00a0", " ")).toBe(words);
  vi.useRealTimers();
});

it("tells what the owner turned off from what root stopped", () => {
  expect(offText({ ...everyDay, enabled: false, next_at: null })).toBe("Automatic backups are off");
  expect(offText({ ...everyDay, stopped: true, next_at: null })).toBe("Automatic backups are stopped on the server");
  expect(offText(null)).toBe("Automatic backups do not run");
});
