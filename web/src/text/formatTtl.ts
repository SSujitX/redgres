const steps: Array<[number, string, string]> = [
  [86_400_000, "day", "days"],
  [3_600_000, "hour", "hours"],
  [60_000, "minute", "minutes"],
  [1000, "second", "seconds"],
];

/** How long a key still lives: `23 hours`, `12 days`. */
export function formatTtl(ms: number): string {
  for (const [length, one, many] of steps) {
    // From two on, one unit is precise enough; `90 minutes` says more than `1 hour`.
    if (ms >= length * 2 || (ms >= length && length === 1000)) {
      const count = Math.floor(ms / length);
      return `${count.toLocaleString("en-US")} ${count === 1 ? one : many}`;
    }
  }
  return "less than a second";
}
