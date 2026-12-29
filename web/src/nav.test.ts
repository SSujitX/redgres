import { describe, expect, it } from "vitest";
import { headingPlace } from "./features/docs/places";
import { filterDocs, filterNav, lookupDoc, navEntries, treeOf, visibleNavEntries, type SectionId, type TreeId } from "./nav";

const pages = (section: SectionId) =>
  visibleNavEntries(section)
    .filter((entry) => !entry.nested)
    .map((entry) => entry.id);

describe("visibleNavEntries", () => {
  it("lists the pages in the order of the menu, each group in one piece", () => {
    const groups: [string, string[]][] = [];
    for (const entry of navEntries.filter((item) => !item.nested)) {
      if (groups.at(-1)?.[0] !== entry.group) {
        groups.push([entry.group, []]);
      }
      groups.at(-1)?.[1].push(entry.label);
    }
    expect(groups).toEqual([
      ["Overview", ["Overview"]],
      ["PostgreSQL", ["Databases", "Activity", "Security overview", "Extensions", "pgAdmin"]],
      ["Redis", ["Keys", "ACL users", "Permission presets", "Redis Insight"]],
      ["Server", ["Live stats", "Backup and restore", "Updates and clean-up", "Logs", "Audit", "Terminal", "Domain & Network"]],
      ["API and MCP", ["API and MCP"]],
      ["Settings", ["Settings"]],
      ["Documentation", ["Documentation"]],
    ]);
  });

  it("gives every page an icon of its own", () => {
    const icons = navEntries.filter((entry) => !entry.nested).map((entry) => entry.icon);
    expect(new Set(icons).size).toBe(icons.length);
  });

  it("shows the same pages everywhere, so nothing moves while navigating", () => {
    for (const { id } of navEntries) {
      expect(pages(id)).toEqual(pages("overview"));
    }
  });

  it("offers the create action only on PostgreSQL pages", () => {
    const ids = (section: SectionId) => visibleNavEntries(section).map((entry) => entry.id);
    expect(ids("overview")).not.toContain("postgres-create");
    expect(ids("redis")).not.toContain("postgres-create");
    expect(ids("postgres")).toContain("postgres-create");
    expect(ids("postgres-security")).toContain("postgres-create");
    expect(ids("postgres-extensions")).toContain("postgres-create");
    expect(ids("pgadmin")).toContain("postgres-create");
  });
});

describe("treeOf", () => {
  it.each<[SectionId, TreeId | null]>([
    ["postgres-create", "postgres"],
    ["postgres-extensions", "postgres"],
    ["pgadmin", "postgres"],
    ["redis-insight", "redis"],
    ["backups", "server"],
    ["domain", "server"],
    ["overview", null],
    ["api-reference", null],
    ["settings", null],
    ["docs", null],
  ])("hangs %s on %s", (section, tree) => {
    expect(treeOf(section)).toBe(tree);
  });
});

describe("filterNav", () => {
  it.each([
    ["key", ["redis-keys", "api-keys"]],
    ["api key", ["api-keys"]],
    ["new key", ["api-keys"]],
    ["token", ["api-keys"]],
    ["backup", ["backups"]],
    ["restore", ["backups"]],
    ["pgadmin", ["pgadmin"]],
    ["pgvector", ["postgres-extensions"]],
    ["postgis", ["postgres-extensions"]],
    ["vector", ["postgres-extensions"]],
    ["module", ["postgres-extensions"]],
    ["plugin", ["postgres-extensions"]],
    ["add-on", ["postgres-extensions"]],
    ["insight", ["redis-insight"]],
    ["expert tools", ["pgadmin", "redis-insight"]],
    ["ssh", ["terminal"]],
    ["remote", ["settings"]],
    ["ip", ["settings"]],
    ["firewall", ["settings"]],
    ["switches", ["settings"]],
    ["change password", ["settings"]],
    ["url", ["postgres"]],
    ["2fa", ["settings"]],
    ["second step", ["settings"]],
    ["recovery code", ["settings"]],
    ["sign-in", ["settings"]],
    ["s3", ["backups"]],
    ["sftp", ["backups"]],
    ["copies", ["backups"]],
    ["automatic", ["backups"]],
  ])("finds a page by another word for it: %s", (query, ids) => {
    expect(filterNav(query).map((entry) => entry.id)).toEqual(ids);
  });

  it("finds all pages of a group by its name", () => {
    expect(filterNav("server").map((entry) => entry.id)).toEqual(["stats", "backups", "updates", "logs", "audit", "terminal", "domain"]);
  });

  it("finds where to let another computer connect", () => {
    expect(filterNav("other computers").map((entry) => entry.id)).toEqual(["settings"]);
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
    // Two of the commands have the word.
    expect(filterDocs("inspect").map((hit) => hit.id)).toEqual(["postgres-databases", "commands", "commands"]);
    // Who knows SQL looks for its words, which no button has.
    expect(filterDocs("drop").map((hit) => hit.id)).toContain("postgres-databases");
    expect(filterDocs("truncate").map((hit) => hit.id)).toEqual(["postgres-databases", "postgres-rows"]);
    expect(filterDocs("Using search").map((hit) => hit.title)).toEqual(["Using search"]);
    expect(filterDocs("not-an-article-zzzz")).toEqual([]);
    expect(filterDocs("")).toEqual([]);
    expect(lookupDoc("using-search")?.title).toBe("Using search");
    expect(lookupDoc("not-an-article")).toBeUndefined();
    expect(lookupDoc("docs")).toBeUndefined();
  });

  it("puts the way through the console before the one by hand", () => {
    const articles = (query: string) =>
      filterDocs(query)
        .filter((hit) => hit.within === "Documentation")
        .map((hit) => hit.id);
    expect(articles("restore").slice(0, 2)).toEqual(["restore", "restore-by-hand"]);
    expect(articles("bring back")).toEqual(["restore", "table-deleted"]);
  });

  it("finds a heading, and leads to its place in the article", () => {
    expect(filterDocs("forgot password")).toContainEqual({
      id: "your-account",
      title: "If you forgot the password",
      place: "doc-if-you-forgot-the-password",
      within: "Your account",
    });
  });

  it.each([
    ["laravel", "PHP, Laravel and Go with lib/pq"],
    ["php", "PHP, Laravel and Go with lib/pq"],
    ["lib/pq", "PHP, Laravel and Go with lib/pq"],
    ["gitea", "PHP, Laravel and Go with lib/pq"],
    ["25P02", "PHP, Laravel and Go with lib/pq"],
    ["emulate prepares", "PHP, Laravel and Go with lib/pq"],
    ["current transaction is aborted", "If it does not connect"],
    ["unnamed prepared statement does not exist", "If it does not connect"],
    ["sasl", "If it does not connect"],
    ["no such user", "If it does not connect"],
    ["advisory lock", "If it does not connect"],
    ["uselibpqcompat", "Node.js and Prisma"],
    ["npgsql", "The URLs in the console"],
  ])("leads from the name of a program or an error to the place that explains it: %s", (query, heading) => {
    expect(filterDocs(query)).toContainEqual({
      id: "postgres-connect",
      title: heading,
      place: headingPlace(heading),
      within: "Connect an application to PostgreSQL",
    });
  });

  it.each(["grafana", "miniflux", "dex", "mattermost"])("finds the setting of %s, whose owner need not know what it is written in", (name) => {
    expect(filterDocs(name).map((hit) => hit.title)).toContain("PHP, Laravel and Go with lib/pq");
  });

  const setting = "PHP, Laravel and Go with lib/pq";
  const list = "If it does not connect";
  // As measured on a server, with what the program put before and behind it.
  it.each([
    ["pq: unnamed prepared statement does not exist", [setting, list]],
    ["pq: invalid input syntax for type integer (22P02)", [setting]],
    [String.raw`level=error msg="pq: prepared statement \"\" does not exist"`, [setting]],
    ['bind message supplies 1 parameters, but prepared statement "" requires 4', [list]],
    ['ERROR:  prepared statement "pdo_stmt_00000047" does not exist', [setting, list]],
    ["SQLSTATE[25P02]: In failed sql transaction: 7 ERROR:  current transaction is aborted, commands ignored until end of transaction block", [setting, list]],
    ['connection to server at "127.0.0.1", port 6432 failed: FATAL:  SASL authentication failed', [list]],
    ['FATAL:  password authentication failed for user "app_shop"', [list]],
    ['cursor "_django_curs_140_sync_1" does not exist', [list]],
    ['prepared statement "PGBOUNCER_12" already exists', [list]],
    ["08P01 unsupported startup parameter: uselibpqcompat", [list]],
    ['FATAL: unrecognized configuration parameter "binary_parameters"', [list]],
  ])("leads from an error to its place as it was copied: %s", (query, places) => {
    const found = filterDocs(query).filter((hit) => hit.within === "Connect an application to PostgreSQL");
    expect(found.map((hit) => hit.title)).toEqual(places);
  });

  it("does not take every longer text for an error", () => {
    expect(filterDocs("my prepared lunch does not exist")).toEqual([]);
    expect(filterDocs("lib/pqx: something else")).toEqual([]);
  });

  it("finds n8n beside the other programs that use Redis", () => {
    expect(filterDocs("n8n").map((hit) => hit.id)).toEqual(["redis-connect"]);
  });

  it.each(["mcp", "claude", "cursor", "api", "token", "curl"])("finds an article about keys and assistants with %s", (word) => {
    expect(filterDocs(word).some((hit) => hit.id.startsWith("api-"))).toBe(true);
  });

  it("finds a command by its title and by its text, and leads to it in the list of all commands", () => {
    const restart = { id: "commands", title: "Restart Redis", place: "command-redis-restart", within: "Command" };
    expect(filterDocs("restart redis")).toContainEqual(restart);
    expect(filterDocs("docker restart redgres-redis")).toContainEqual(restart);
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
