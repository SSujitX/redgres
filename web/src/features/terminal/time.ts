/** The time of day where the reader is, and the day too when it is not today. */
export function clock(value: string, now = new Date()): string {
  const at = new Date(value);
  if (Number.isNaN(at.getTime())) {
    return "";
  }
  // Every time in the console counts to 24.
  const time = at.toLocaleTimeString(undefined, { hour: "2-digit", minute: "2-digit", hourCycle: "h23" });
  return at.toDateString() === now.toDateString()
    ? time
    : `${time} on ${at.toLocaleDateString(undefined, { day: "numeric", month: "long" })}`;
}
