import { describe, expect, it } from "vitest";
import { formatBytes, formatPostgresSize } from "./formatBytes";

describe("sizes", () => {
  it.each([
    [0, "0 B"],
    [1023, "1023 B"],
    [1024, "1.0 KB"],
    [6871947673, "6.4 GB"],
  ])("formats %d bytes", (bytes, text) => expect(formatBytes(bytes)).toBe(text));

  it.each([
    ["7894 MB", "7.7 GB"],
    ["8192 bytes", "8.0 KB"],
    ["18 GB", "18.0 GB"],
    ["about 3 MB", "about 3 MB"],
    ["3 parsecs", "3 parsecs"],
  ])("reads PostgreSQL's %s", (value, text) => expect(formatPostgresSize(value)).toBe(text));
});
