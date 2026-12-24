import { describe, expect, it } from "vitest";
import { countOf, formatCount } from "./formatCount";
import { formatTtl } from "./formatTtl";
import { isLongType, isNumericType, isTextType, shortType } from "./shortType";

describe("counts", () => {
  it.each([
    [0, "0"],
    [12873, "12,873"],
    [999_999, "999,999"],
    [18_412_000, "18.4M"],
    [2_500_000_000, "2.5B"],
  ])("writes %d", (value, text) => expect(formatCount(value)).toBe(text));

  it("goes with its noun", () => {
    expect(countOf(1, "row")).toBe("1 row");
    expect(countOf(0, "row")).toBe("0 rows");
    expect(countOf(3, "entry", "entries")).toBe("3 entries");
  });
});

describe("how long a key lives", () => {
  it.each([
    [300, "less than a second"],
    [1000, "1 second"],
    [90_000, "90 seconds"],
    [5_400_000, "90 minutes"],
    [86_400_000, "24 hours"],
    [12 * 86_400_000 + 5, "12 days"],
  ])("writes %d ms", (ms, text) => expect(formatTtl(ms)).toBe(text));
});

describe("types", () => {
  it.each([
    ["timestamp with time zone", "timestamptz"],
    ["timestamp(3) without time zone", "timestamp"],
    ["character varying(255)", "varchar(255)"],
    ["double precision", "float8"],
    ["integer[]", "int4[]"],
    ["numeric(12,2)", "numeric(12,2)"],
    ["order_state", "order_state"],
  ])("shortens %s", (type, text) => expect(shortType(type)).toBe(text));

  it("tells numbers, texts and long values apart", () => {
    expect(isNumericType("numeric(12,2)")).toBe(true);
    expect(isNumericType("integer[]")).toBe(false);
    expect(isTextType("character varying(20)")).toBe(true);
    expect(isTextType("text[]")).toBe(false);
    expect(isLongType("jsonb")).toBe(true);
    expect(isLongType("text[]")).toBe(true);
    expect(isLongType("text")).toBe(false);
  });
});
