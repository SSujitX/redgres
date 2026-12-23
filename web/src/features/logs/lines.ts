import type { LogEntry, LogQuery, LogSpan } from "../../api/logs";
import { displayText } from "../../text/displayText";

export const spans: Record<LogSpan, string> = {
  "15m": "last 15 minutes",
  "1h": "last hour",
  "24h": "last 24 hours",
  "7d": "last 7 days",
};

/** Control characters become visible. Line ends and tabs stay what they are. */
export function logText(text: string): string {
  return text.split("\n").map((line) => displayText(line.replace(/\r$/, "").replaceAll("\t", "    "))).join("\n");
}

/** The parts of a text, every second one a place where `query` was found. */
export function splitMatches(text: string, query: string): string[] {
  if (query === "") {
    return [text];
  }
  // Some capitals are longer in small letters. Then the places would be wrong, so none is marked.
  const small = text.toLowerCase();
  const wanted = query.toLowerCase();
  if (small.length !== text.length) {
    return [text];
  }
  const parts: string[] = [];
  let from = 0;
  for (let at = small.indexOf(wanted); at >= 0; at = small.indexOf(wanted, from)) {
    parts.push(text.slice(from, at), text.slice(at, at + wanted.length));
    from = at + wanted.length;
  }
  return [...parts, text.slice(from)];
}

/** Lines as a file: one entry after the other, each with its full time. */
export function asFile(entries: LogEntry[]): string {
  return entries
    .map((entry) => `${entry.time} ${entry.level.toUpperCase().padEnd(7)} ${logText(entry.origin)}: ${logText(entry.text)}\n`)
    .join("");
}

export function isFiltered({ level, since, text }: LogQuery): boolean {
  return level !== "" || since !== "" || text !== "";
}

/** Says what is not there, in the words of the filter that is in use. */
export function nothingFound({ level, since, text }: LogQuery): string {
  const what = level === "error" ? "errors" : level === "warning" ? "warnings or errors" : "lines";
  const having = text ? ` with “${text}”` : "";
  const when = since ? ` in the ${spans[since]}` : " in this log";
  return `No ${what}${having}${when}.`;
}
