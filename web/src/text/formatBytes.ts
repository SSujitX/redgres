const units = ["B", "KiB", "MiB", "GiB", "TiB", "PiB"];

export function formatBytes(bytes: number): string {
  let value = bytes;
  let unit = 0;
  while (value >= 1024 && unit < units.length - 1) {
    value /= 1024;
    unit += 1;
  }
  return unit === 0 ? `${bytes} B` : `${value.toFixed(1)} ${units[unit]}`;
}

const prettyUnits = ["bytes", "kB", "MB", "GB", "TB", "PB"];

/**
 * PostgreSQL's pg_size_pretty counts in steps of 1024 but writes "MB", so its
 * "7894 MB" is the "7.7 GiB" used elsewhere. Anything else is returned unchanged.
 */
export function formatPostgresSize(value: string): string {
  const match = /^(\d+) (\w+)$/.exec(value);
  const power = match ? prettyUnits.indexOf(match[2]) : -1;
  return match && power >= 0 ? formatBytes(Number(match[1]) * 1024 ** power) : value;
}
