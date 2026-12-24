import { expect, it } from "vitest";
import type { LogEntry, LogQuery } from "../../api/logs";
import { asFile, folderAndFile, logText, nothingFound, originBeside, splitMatches } from "./lines";
import { arrangeSources } from "./sources";

const entry: LogEntry = {
  id: "1",
  time: "2026-12-23T10:00:00.123456Z",
  level: "warning",
  origin: "redgres.service",
  text: "first\n\tsecond \u001b[31mred\u202e",
  cut: false,
};

it("shows control characters instead of obeying them, and keeps lines and tabs", () => {
  const text = logText(entry.text);
  expect(text.split("\n")).toHaveLength(2);
  expect(text).toContain("    second ");
  expect(text).not.toMatch(/[\u001b\u202e\t]/);
});

it("splits a text where the searched one stands", () => {
  expect(splitMatches("Error: no error", "ERROR")).toEqual(["", "Error", ": no ", "error", ""]);
  expect(splitMatches("abc", "")).toEqual(["abc"]);
  expect(splitMatches("a.c", ".")).toEqual(["a", ".", "c"]);
  // This capital has a longer small letter, so places would be off.
  expect(splitMatches("İ error", "error")).toEqual(["İ error"]);
});

it("writes each entry to the file with its whole time", () => {
  const [first, ...rest] = asFile([entry, { ...entry, level: "error", text: "x" }]).split("\n");
  expect(first).toBe("2026-12-23T10:00:00.123456Z WARNING redgres.service: first");
  expect(rest.at(-2)).toBe("2026-12-23T10:00:00.123456Z ERROR   redgres.service: x");
  expect(rest.at(-1)).toBe("");
});

it.each<[Partial<LogQuery>, string]>([
  [{ level: "error", since: "1h" }, "No errors in the last hour."],
  [{ level: "warning" }, "No warnings or errors in this log."],
  [{ text: "timeout", since: "7d" }, "No lines with “timeout” in the last 7 days."],
])("names the filter when nothing is found: %o", (query, text) => {
  expect(nothingFound({ source: "redis", level: "", since: "", text: "", ...query })).toBe(text);
});

it("groups what can be read, and keeps apart what this server does not have", () => {
  const { groups, missing } = arrangeSources([
    { id: "redis", available: true, origin: "redgres-redis" },
    { id: "docker", available: false, origin: "docker.service" },
    { id: "redgres", available: true, origin: "redgres.service" },
    { id: "something-new", available: true, origin: "new.service" },
    { id: "also-new", available: false, origin: "x" },
  ]);
  expect(groups.map((group) => [group.title, group.sources.map((source) => source.name)])).toEqual([
    ["Redgres", ["Console"]],
    ["Redis", ["Redis server"]],
    ["Other", ["something-new"]],
  ]);
  expect(missing.map((source) => source.name)).toEqual(["Docker"]);
});

it("parts a path into the folder and the file, and nothing else", () => {
  expect(folderAndFile("/var/log/postgresql/postgresql-18-main.log")).toEqual(["/var/log/postgresql/", "postgresql-18-main.log"]);
  expect(folderAndFile("redgres.service, systemd")).toEqual(["redgres.service, systemd"]);
  expect(folderAndFile("a/b, c")).toEqual(["a/b, c"]);
});

it("says where a log comes from, and its one origin when that says more", () => {
  expect(originBeside("redgres.service", "redgres")).toBe("redgres.service");
  expect(originBeside("redgres.service", "systemd")).toBe("redgres.service, systemd");
  expect(originBeside("journal", "")).toBe("");
  expect(originBeside("journal", "sshd")).toBe("sshd");
  expect(originBeside("redgres-tls-issue.service, certbot.service", "certbot")).toBe("certbot");
  expect(originBeside("redgres-tls-issue.service, certbot.service", "")).toBe("redgres-tls-issue.service, certbot.service");
});
