import type { Stats } from "../../api/server";

export type ProcessOrder = "cpu" | "memory";

type Process = Stats["processes"][number];

const shownProcesses = 10;

/**
 * The ten busiest, the busiest first. What the page shows as equal keeps the order it had, so
 * that quiet processes do not change places all the time. `still` keeps the whole list as it
 * was, as far as its processes are still there.
 */
export function arrange(processes: Process[], order: ProcessOrder, before: number[], still: boolean): Process[] {
  const place = new Map(before.map((pid, index) => [pid, index]));
  const rank = ({ pid }: Process) => place.get(pid) ?? before.length;
  // As exact as the numbers on the page: a tenth of a percent, a megabyte.
  const amount = (process: Process) =>
    order === "cpu" ? Math.round((process.cpu_percent ?? 0) * 10) : Math.round((process.memory_bytes ?? 0) / 1024 ** 2);
  return [...processes]
    .sort((a, b) => (still ? rank(a) - rank(b) : 0) || amount(b) - amount(a) || rank(a) - rank(b) || a.pid - b.pid)
    .slice(0, shownProcesses);
}
