import { describe, expect, it } from "vitest";
import { filterDocs, lookupDoc, visibleNavEntries } from "./nav";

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

describe("filterDocs", () => {
  it("returns catalog hits by title or keyword and fail-closes unknown ids", () => {
    expect(filterDocs("palette").map((hit) => hit.id)).toEqual(["using-search"]);
    expect(filterDocs("inspect").map((hit) => hit.id)).toEqual(["postgres-databases"]);
    expect(filterDocs("Using search").map((hit) => hit.title)).toEqual(["Using search"]);
    expect(filterDocs("documentation")).toEqual([]);
    expect(filterDocs("not-an-article-zzzz")).toEqual([]);
    expect(filterDocs("")).toEqual([]);
    expect(lookupDoc("using-search")?.title).toBe("Using search");
    expect(lookupDoc("not-an-article")).toBeUndefined();
    expect(lookupDoc("docs")).toBeUndefined();
  });
});
