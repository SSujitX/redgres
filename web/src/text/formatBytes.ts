const units = ["B", "KB", "MB", "GB", "TB", "PB"];

export function formatBytes(bytes: number): string {
  let value = bytes;
  let unit = 0;
  while (value >= 1024 && unit < units.length - 1) {
    value /= 1024;
    unit += 1;
  }
  return unit === 0 ? `${bytes} B` : `${value.toFixed(1)} ${units[unit]}`;
}

/** As one word that does not break, without a ".0" that says nothing. */
export function formatSize(bytes: number): string {
  return formatBytes(bytes).replace(".0 ", " ").replace(" ", "\u00a0");
}

/** Limits are kept in megabytes. */
export function formatLimit(mb: number): string {
  return formatSize(mb * 1024 * 1024);
}

const prettyUnits = ["bytes", "kB", "MB", "GB", "TB", "PB"];

/**
 * PostgreSQL's pg_size_pretty writes "7894 MB" where the console says "7.7 GB".
 * Anything else is returned unchanged.
 */
export function formatPostgresSize(value: string): string {
  const match = /^(\d+) (\w+)$/.exec(value);
  const power = match ? prettyUnits.indexOf(match[2]) : -1;
  return match && power >= 0 ? formatBytes(Number(match[1]) * 1024 ** power) : value;
}
