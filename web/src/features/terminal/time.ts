import { formatDay } from "../../text/auditText";

/** The time of day in UTC, like every time of the console, and the day too when it is not today. */
export function clock(value: string, now = new Date()): string {
  const at = new Date(value);
  if (Number.isNaN(at.getTime())) {
    return "";
  }
  const stored = at.toISOString();
  const time = `${stored.slice(11, 16)}\u00a0UTC`;
  return stored.slice(0, 10) === now.toISOString().slice(0, 10) ? time : `${time} on ${formatDay(stored)}`;
}
