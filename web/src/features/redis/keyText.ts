import type { KeyItem } from "../../api/redisKeys";
import { formatBytes } from "../../text/formatBytes";
import { countOf } from "../../text/formatCount";

export const typeNames: Record<string, string> = {
  string: "string",
  hash: "hash",
  list: "list",
  set: "set",
  zset: "sorted set",
  stream: "stream",
};

const holds: Record<string, string> = {
  hash: "field",
  list: "item",
  set: "member",
  zset: "member",
  stream: "entry",
};

export function typeName(type: string): string {
  return typeNames[type] ?? type;
}

/** `5 fields`, `2 members`; the length of a string is its size in bytes. */
export function holdsText(key: KeyItem): string {
  if (key.length === null) {
    return "";
  }
  const one = holds[key.type];
  return one ? countOf(key.length, one, one === "entry" ? "entries" : `${one}s`) : formatBytes(key.length);
}
