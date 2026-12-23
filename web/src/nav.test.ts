import { describe, expect, it } from "vitest";
import { filterDocs, filterNav, lookupDoc, visibleNavEntries } from "./nav";

describe("visibleNavEntries", () => {
  it("shows the same pages everywhere, so nothing moves while navigating", () => {
    const pages = (section: Parameters<typeof visibleNavEntries>[0]) =>
      visibleNavEntries(section)
        .filter((entry) => !entry.nested)
        .map((entry) => entry.id);
    expect(pages("overview")).toEqual(expect.arrayContaining(["postgres", "postgres-security", "redis", "redis-presets"]));
    expect(pages("postgres")).toEqual(pages("overview"));
    expect(pages("redis")).toEqual(pages("overview"));
  });

  it("offers the create action only on PostgreSQL pages", () => {
    const ids = (section: Parameters<typeof visibleNavEntries>[0]) => visibleNavEntries(section).map((entry) => entry.id);
    expect(ids("overview")).not.toContain("postgres-create");
    expect(ids("redis")).not.toContain("postgres-create");
    expect(ids("postgres")).toContain("postgres-create");
    expect(ids("postgres-security")).toContain("postgres-create");
  });

  it("keeps Domain & Network and Expert tools visible in the System group", () => {
    const ids = visibleNavEntries("overview").map((entry) => entry.id);
    expect(ids).toContain("system");
    expect(ids).toContain("domain");
    expect(ids).toContain("tools");
  });
});

describe("filterNav", () => {
  it.each([
    ["key", ["redis-keys", "api-keys"]],
    ["api key", ["api-keys"]],
    ["new key", ["api-keys"]],
    ["token", ["api-keys"]],
    ["backup", ["system"]],
    ["pgadmin", ["tools"]],
    ["ssh", ["terminal"]],
    ["remote", ["postgres-security"]],
    ["ip", ["postgres-security"]],
    ["firewall", ["postgres-security"]],
    ["url", ["postgres"]],
  ])("finds a page by another word for it: %s", (query, ids) => {
    expect(filterNav(query).map((entry) => entry.id)).toEqual(ids);
  });

  it("finds where to let another computer connect", () => {
    expect(filterNav("connect").map((entry) => entry.id)).toContain("postgres-security");
    expect(filterDocs("remote").map((hit) => hit.id)).toContain("postgres-connect");
    expect(filterDocs("firewall").map((hit) => hit.id)).toEqual(expect.arrayContaining(["postgres-connect", "firewall-ports"]));
  });

  it("finds nothing by the middle of such a word", () => {
    expect(filterNav("oken")).toEqual([]);
  });
});

describe("filterDocs", () => {
  it("returns catalog hits by title or keyword and fail-closes unknown ids", () => {
    expect(filterDocs("palette").map((hit) => hit.id)).toEqual(["using-search"]);
    expect(filterDocs("inspect").map((hit) => hit.id)).toEqual(["postgres-databases"]);
    expect(filterDocs("Using search").map((hit) => hit.title)).toEqual(["Using search"]);
    expect(filterDocs("not-an-article-zzzz")).toEqual([]);
    expect(filterDocs("")).toEqual([]);
    expect(lookupDoc("using-search")?.title).toBe("Using search");
    expect(lookupDoc("not-an-article")).toBeUndefined();
    expect(lookupDoc("docs")).toBeUndefined();
  });

  it("finds a heading, and leads to its place in the article", () => {
    expect(filterDocs("forgot password")).toContainEqual({
      id: "your-account",
      title: "If you forgot the password",
      place: "doc-if-you-forgot-the-password",
      within: "Your account",
    });
  });

  it.each(["mcp", "claude", "cursor", "api", "token", "curl"])("finds an article about keys and assistants with %s", (word) => {
    expect(filterDocs(word).some((hit) => hit.id.startsWith("api-"))).toBe(true);
  });

  it("finds a command by its title and by its text, and leads to it in the list of all commands", () => {
    const restart = { id: "commands", title: "Restart Redis", place: "command-redis-restart", within: "Command" };
    expect(filterDocs("restart redis")).toContainEqual(restart);
    expect(filterDocs("docker restart redgres-redis")).toEqual([restart]);
  });

  it("looks at the start of words, and does not take a placeholder for a project", () => {
    const titles = filterDocs("app").map((hit) => hit.title);
    expect(titles).toContain("Connect an application to Redis");
    expect(titles).not.toContain("If keys disappear");
    expect(filterDocs("project")).toEqual([]);
    expect(filterDocs("PROJECT_USER").length).toBeGreaterThan(0);
  });

  it("takes signs as they are, and never shows more than fits beside the other results", () => {
    for (const query of ["(", "\\", "[a", "a-", "/", "*", "--no-pager"]) {
      expect(() => filterDocs(query)).not.toThrow();
    }
    expect(filterDocs("--no-pager").length).toBeGreaterThan(0);
    for (const query of ["a", "s", "redis", "p"]) {
      const hits = filterDocs(query);
      expect(hits.length).toBeLessThanOrEqual(19);
      expect(new Set(hits.map((hit) => `${hit.id} ${hit.place ?? ""}`)).size).toBe(hits.length);
    }
  });
});
