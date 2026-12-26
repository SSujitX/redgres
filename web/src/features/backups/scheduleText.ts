import type { Day, Schedule } from "../../api/backups";
import { momentIn, utcTime } from "./backupText";

/** The week as the server orders it: the name for a button, and the whole one. */
export const week: readonly { day: Day; short: string; name: string }[] = [
  { day: "mon", short: "Mon", name: "Monday" },
  { day: "tue", short: "Tue", name: "Tuesday" },
  { day: "wed", short: "Wed", name: "Wednesday" },
  { day: "thu", short: "Thu", name: "Thursday" },
  { day: "fri", short: "Fri", name: "Friday" },
  { day: "sat", short: "Sat", name: "Saturday" },
  { day: "sun", short: "Sun", name: "Sunday" },
];

const clock = (minutes: number) => `${String(Math.floor(minutes / 60)).padStart(2, "0")}:${String(minutes % 60).padStart(2, "0")}`;

/** "00:00" to "23:30". The server looks every half hour whether a backup is due. */
export const halfHours: readonly string[] = Array.from({ length: 48 }, (_, index) => clock(index * 30));

/** "Every day", "Monday to Friday", "Every Sunday" or "Mon, Wed, Fri". Empty without any. */
export function daysText(days: readonly Day[]): string {
  const chosen = week.filter(({ day }) => days.includes(day));
  const [first, last] = [chosen[0], chosen[chosen.length - 1]];
  if (chosen.length === week.length) {
    return "Every day";
  }
  if (chosen.length === 1) {
    return `Every ${first.name}`;
  }
  if (chosen.length > 2 && week.indexOf(last) - week.indexOf(first) === chosen.length - 1) {
    return `${first.name} to ${last.name}`;
  }
  if (chosen.length === week.length - 1) {
    return `Every day except ${week.find((one) => !chosen.includes(one))?.name}`;
  }
  return chosen.map(({ short }) => short).join(", ");
}

/** "Monday to Friday at 02:30". The time is that of the server. */
export function scheduleText({ days, time }: Pick<Schedule, "days" | "time">): string {
  return `${daysText(days)} at\u00a0${time}`;
}

const dayMinutes = 24 * 60;

/**
 * What a time of the server is for the owner: "08:30", or "22:30 on the day before". Empty when both have the same
 * time. `offset` and `here` are how much the clocks of the server and of the browser are ahead of UTC.
 */
export function hereText(time: string, offset: number, here = -new Date().getTimezoneOffset()): string {
  if (here === offset) {
    return "";
  }
  const [hours, minutes] = time.split(":").map(Number);
  const at = hours * 60 + minutes + here - offset;
  const day = at < 0 ? " on the day before" : at >= dayMinutes ? " on the day after" : "";
  return `${clock((at + 2 * dayMinutes) % dayMinutes)}${day}`;
}

/** How many minutes the clock of the server is ahead of UTC at `at`. After the next summer time that is not what it is now. */
function aheadAt(at: string, { zone, offset_minutes }: Schedule): number {
  try {
    const there = new Intl.DateTimeFormat("sv-SE", { timeZone: zone, dateStyle: "short", timeStyle: "short" }).format(new Date(at));
    return Math.round((Date.parse(`${there.replace(" ", "T")}Z`) - Date.parse(at)) / 60_000);
  } catch {
    return offset_minutes; // a zone without a name, or one that this browser does not know
  }
}

/** When the next one begins, inside a sentence: "tomorrow, 02:30 UTC", or "tomorrow, 02:30 (01:30 UTC)" on a server with another clock. */
export function nextText(schedule: Schedule): string {
  const at = schedule.next_at ?? "";
  const ahead = aheadAt(at, schedule);
  return ahead === 0 ? momentIn(at) : `${momentIn(at, ahead)} (${utcTime(at)})`;
}

/** Why no backup comes by itself, for what has none yet. */
export function offText(schedule: Schedule | null): string {
  if (schedule === null) {
    return "Automatic backups do not run";
  }
  return schedule.stopped ? "Automatic backups are stopped on the server" : "Automatic backups are off";
}
