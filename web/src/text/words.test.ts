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
