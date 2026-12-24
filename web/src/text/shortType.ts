const shorter: Array<[RegExp, string]> = [
  [/^timestamp(\(\d\))? with time zone/, "timestamptz"],
  [/^timestamp(\(\d\))? without time zone/, "timestamp"],
  [/^time(\(\d\))? with time zone/, "timetz"],
  [/^time(\(\d\))? without time zone/, "time"],
  [/^character varying/, "varchar"],
  [/^character/, "char"],
  [/^double precision/, "float8"],
  [/^real/, "float4"],
  [/^bigint/, "int8"],
  [/^integer/, "int4"],
  [/^smallint/, "int2"],
  [/^boolean/, "bool"],
];

/** PostgreSQL's own short names, so a type fits under its column name. */
export function shortType(type: string): string {
  for (const [long, short] of shorter) {
    if (long.test(type)) {
      return type.replace(long, short);
    }
  }
  return type;
}

export function isNumericType(type: string): boolean {
  return /^(bigint|integer|smallint|numeric|decimal|real|double precision|money|oid)(\([\d,]+\))?$/.test(type);
}

export function isBooleanType(type: string): boolean {
  return type === "boolean";
}

/** Only these can hold an empty text. For the others an emptied field means NULL. */
export function isTextType(type: string): boolean {
  return /^(text|character|citext|name|bpchar)/.test(type) && !type.endsWith("[]");
}

/** Types whose values are long or have lines, so they are changed in the row and not in the cell. */
export function isLongType(type: string): boolean {
  return /^(json|jsonb|xml)$/.test(type) || type.endsWith("[]");
}
