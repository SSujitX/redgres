import { expect, it } from "vitest";

const sources = import.meta.glob<string>(["../**/*.{ts,tsx}", "!../**/*.test.{ts,tsx}", "!../test/**"], {
  query: "?raw",
  import: "default",
  eager: true,
});

/** Every line of the console that fits, as `file: line`, without comments. */
function linesWith(pattern: RegExp, except: string[] = []): string[] {
  return Object.entries(sources).flatMap(([path, text]) =>
    except.some((part) => path.includes(part))
      ? []
      : text
          .split("\n")
          .filter((line) => !/^\s*(\/\/|\/?\*)/.test(line) && pattern.test(line))
          .map((line) => `${path}: ${line.trim()}`),
  );
}

it("reads the whole console", () => {
  expect(Object.keys(sources).length).toBeGreaterThan(150);
  expect(sources["../App.tsx"]).toContain("export default");
});

it("leaves “Try again.” to the button", () => {
  // The client takes it out of what the server says.
  expect(linesWith(/[Tt]ry again\./, ["api/client.ts", "features/docs/", "server/careText.ts", "terminal/TerminalGate.tsx"])).toEqual([]);
});

it("says who did not answer, not that something is unavailable", () => {
  // The client turns the words of the server into these.
  expect(linesWith(/\b(is|are) unavailable\b/, ["api/client.ts", "server/StatsPage.tsx"])).toEqual([]);
});

it("empties tables and deletes databases, and leaves the word of SQL to one sentence at each place", () => {
  const old = /\b(Truncat(e[sd]?|ing)|Drop(s|ped|ping)?|TRUNCATE|DROP)\b|\b(be|is|was|were|still|to|never|list) (truncat|dropp?(ed|ing)?\b)/;
  // A command to copy is SQL as it is.
  const found = linesWith(old, ["features/docs/commands"]).filter((line) => !line.includes(": {`"));
  expect(
    found.map((line) => line.replace(/^.*\/(\w+\.tsx?): .*?(TRUNCATE|DROP DATABASE|DROP EXTENSION|DROP SUBSCRIPTION|ON COMMIT DROP).*$/, "$1 $2")),
  ).toEqual([
    "backups.tsx DROP SUBSCRIPTION",
    "help.tsx TRUNCATE",
    "postgres.tsx TRUNCATE",
    "postgres.tsx DROP DATABASE",
    "postgres.tsx ON COMMIT DROP",
    "postgres.tsx DROP EXTENSION",
    "RowSheet.tsx TRUNCATE",
    "TruncateProjectDataDialog.tsx TRUNCATE",
  ]);
});

it("asks a question in the title of every dialog that takes a confirmation", () => {
  const titles = Object.entries(sources)
    .filter(([path]) => !path.includes("components/"))
    .flatMap(([, text]) => [...text.matchAll(/<(?:DestructiveDialog|HostnameConfirmDialog|RotateDialog)\b[^]*?\btitle=(.+)/g)].map((match) => match[1]));
  expect(titles.length).toBeGreaterThan(6);
  for (const title of titles) {
    expect(title).toMatch(/\?["`]/);
  }
});
