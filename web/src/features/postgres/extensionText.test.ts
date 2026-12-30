import { render, screen } from "@testing-library/react";
import { createElement } from "react";
import { describe, expect, it, vi } from "vitest";
import { extensionsAnswer, installed, onIn, packages } from "../../../e2e/extensions-data";
import { extensionGroups, parseExtensions, type Extensions } from "../../api/extensions";
import { PostgresExtensions } from "../docs/articles/postgres";
import { plainText } from "../server/words";
import {
  articleHeadings,
  articlePlace,
  companionsIn,
  countSentence,
  extensionName,
  groupNames,
  installIntro,
  installLine,
  isOlder,
  listed,
  offSentence,
  outdatedSentence,
  outdatedUses,
  plainVersion,
  rowResult,
  rowState,
  turnOffIntro,
  turnOnIntro,
  unaskedSentence,
  updateAdvice,
  updateIntro,
  versionLine,
} from "./extensionText";

const read = (...args: Parameters<typeof extensionsAnswer>): Extensions => parseExtensions(extensionsAnswer(...args))!;
const stateOf = (name: string, answer: Extensions) =>
  rowState(
    answer.extensions.find((item) => item.name === name)!,
    answer,
  );

describe("the list of the console", () => {
  it("is the list of the server, name for name and group for group, in its order", async () => {
    const files = await vi.importActual<{ readFileSync(path: string, encoding: "utf8"): string }>("node:fs");
    const source = files.readFileSync("../internal/pgextensions/pgextensions.go", "utf8");
    const groups: Record<string, string> = { Search: "search", Places: "places", Types: "types", Speed: "speed", Tools: "tools" };
    const ofServer = Array.from(source.matchAll(/\{Name: "([^"]+)", Group: (\w+)/g), ([, name, group]) => `${name} ${groups[group]}`);
    expect(ofServer).toHaveLength(27);
    expect(listed.map(({ name, group }) => `${name} ${group}`)).toEqual(ofServer);
  });

  it("says in one plain sentence what each is for", () => {
    for (const { name, about } of listed) {
      expect(about, name).toMatch(/^[A-Z].{20,}\.$/);
      expect(about, name).not.toMatch(/[—–]|is unavailable|\bDrop\b|\bTruncate\b/);
    }
    expect(new Set(listed.map(({ about }) => about)).size).toBe(listed.length);
  });

  it("never lets a line end within the word e-mail", () => {
    const about = listed.map((one) => one.about).join(" ");
    expect(about).toContain("e-\u2060mail addresses.");
    expect(about).not.toContain("e-mail");
  });

  it("has a heading for every group, in the order of the page", () => {
    expect(extensionGroups.map((group) => groupNames[group])).toEqual(["Search", "Maps and places", "Kinds of values", "Indexes and speed", "Tools for SQL"]);
  });

  it("calls four of them as people do, and the others as SQL does", () => {
    expect(["vector", "postgis", "h3", "hypopg", "pg_trgm", "uuid-ossp"].map(extensionName)).toEqual([
      "pgvector",
      "PostGIS",
      "H3",
      "HypoPG",
      "pg_trgm",
      "uuid-ossp",
    ]);
    expect(listed.filter(({ display }) => display).map(({ name }) => name)).toEqual(["vector", "postgis", "h3", "hypopg"]);
    // A name that the page does not know is shown as written, without what could hide in it.
    expect(extensionName("time\u202escale")).toBe("time\ufffdscale");
    expect(extensionName("")).toBe("");
  });
});

describe("rowState", () => {
  it("tells where it is on, and how many databases could not be asked", () => {
    const answer = read({ pg_trgm: onIn("blog", "shop") }, { databases: ["blog", "shop", { name: "wiki", known: false, others: [] }] });
    expect(stateOf("pg_trgm", answer)).toEqual({ kind: "on", databases: ["blog", "shop"], unasked: 1 });
    expect(stateOf("citext", answer)).toEqual({ kind: "off", unasked: 1, first: 0 });
    expect(stateOf("citext", read())).toEqual({ kind: "off", unasked: 0, first: 0 });
    // The server asks a hundred at most, and nothing is known of the others.
    expect(stateOf("citext", read({}, { databases_cut: true }))).toEqual({ kind: "off", unasked: 0, first: 2 });
  });

  it("does not call it off where there is no database, or none that answered", () => {
    expect(stateOf("citext", read({}, { databases: [] }))).toEqual({ kind: "none" });
    expect(stateOf("citext", read({}, { databases: [{ name: "wiki", known: false, others: [] }] }))).toEqual({ kind: "unasked" });
  });

  it("offers an installation only with what it brings", () => {
    const answer = read({ postgis: { why: "update" }, h3: { package: null, why: "sources" }, ip4r: { package: null } });
    expect(stateOf("vector", answer)).toEqual({ kind: "install", package: packages.vector });
    expect(stateOf("postgis", answer)).toEqual({ kind: "update" });
    expect(stateOf("h3", answer)).toEqual({ kind: "sources" });
    expect(stateOf("ip4r", answer)).toEqual({ kind: "sources" });
  });

  it("does not blame the package sources when nobody asked them", () => {
    expect(stateOf("vector", read({}, { available: false, reason: "not_managed", looked_at: null }))).toEqual({ kind: "absent" });
    expect(stateOf("vector", read({}, { available: false, reason: "job_missing", looked_at: null }))).toEqual({ kind: "absent" });
    expect(stateOf("vector", read({ vector: { package: null } }, { looked_at: null }))).toEqual({ kind: "absent" });
  });

  it("says nothing about databases when PostgreSQL did not answer, but still what is not installed", () => {
    const answer = read({ vector: installed() }, { postgres: false, databases: [] });
    expect(stateOf("vector", answer)).toEqual({ kind: "silent" });
    expect(stateOf("pg_trgm", answer)).toEqual({ kind: "silent" });
    expect(stateOf("postgis", answer)).toEqual({ kind: "install", package: packages.postgis });
  });

  it("knows what PostgreSQL has to load first, and who may set that", () => {
    expect(stateOf("pg_stat_statements", read())).toEqual({ kind: "load" });
    expect(stateOf("pg_stat_statements", read({}, { preload: "redgres" }))).toEqual({ kind: "load" });
    expect(stateOf("pg_stat_statements", read({}, { preload: "elsewhere" }))).toEqual({ kind: "elsewhere", library: "pg_stat_statements" });
    expect(stateOf("pg_stat_statements", read({}, { preload: "unknown" }))).toEqual({ kind: "silent" });
    expect(stateOf("pg_stat_statements", read({ pg_stat_statements: { loaded: true } }, { preload: "elsewhere" }))).toEqual({
      kind: "off",
      unasked: 0,
      first: 0,
    });
    expect(stateOf("pg_stat_statements", read({ pg_stat_statements: { loaded: true, databases: ["shop"] } }))).toEqual({
      kind: "on",
      databases: ["shop"],
      unasked: 0,
    });
  });
});

describe("versions", () => {
  it("tell which is older, number by number", () => {
    const older: [string, string][] = [
      ["0.8.1", "1.0.0"],
      ["0.8.9", "0.8.10"],
      ["1.9", "1.10"],
      ["3.5", "3.5.1"],
      ["3.7.0rc1", "3.7.0"],
      ["3.7.0beta1", "3.7.0rc1"],
    ];
    for (const [one, other] of older) {
      expect([isOlder(one, other), isOlder(other, one)], `${one} and ${other}`).toEqual([true, false]);
    }
    expect([isOlder("1.0", "1.0"), isOlder("1.0", "1.0.0"), isOlder("1.0.0", "1.0")]).toEqual([false, false, false]);
    // Without an offer of the server, and with a version that is none, there is nothing to say.
    expect([isOlder("1.0", ""), isOlder("", "1.0"), isOlder("unpackaged", "1.0")]).toEqual([false, false, false]);
  });

  it("are read from the name that a package has for them", () => {
    expect(["1.4.6-1.pgdg24.04+1", "3.6.1+dfsg-1.pgdg13+1", "2:0.8.1-2PGDG.rhel9.7", "3.7.0~rc1-1", "", "none"].map(plainVersion)).toEqual([
      "1.4.6",
      "3.6.1",
      "0.8.1",
      "3.7.0",
      "",
      "",
    ]);
  });

  const lineOf = (name: string, answer: Extensions) =>
    versionLine(
      answer.extensions.find((item) => item.name === name)!,
      answer,
    );

  it("say whether one is the newest, and for which PostgreSQL", () => {
    expect(lineOf("vector", read({ vector: installed() }))).toEqual({ text: "Version 0.8.1, the newest for PostgreSQL 18.", waits: false });
    expect(lineOf("pg_trgm", read())).toEqual({ text: "Version 1.6, the newest for PostgreSQL 18.", waits: false });
    expect(lineOf("pg_trgm", read({}, { major: 0 })).text).toBe("Version 1.6, the newest for this PostgreSQL.");
    expect(lineOf("vector", read()).text).toBe("");
  });

  it("claim nothing about a newer one that nobody looked for, and name the one that waits", () => {
    expect(lineOf("vector", read({ vector: installed() }, { looked_at: null })).text).toBe("Version 0.8.1, made for PostgreSQL 18.");
    expect(lineOf("vector", read({ vector: installed() }, { available: false, reason: "job_missing", major: 0 })).text).toBe(
      "Version 0.8.1, made for this PostgreSQL.",
    );
    const waits = (version: string, held = false) => lineOf("vector", read({ vector: { ...installed(), update: { version, held } } }));
    expect(waits("1.0.0-1.pgdg24.04+1")).toEqual({ text: "Version 0.8.1. Version 1.0.0 waits in the updates of this server.", waits: true });
    // ip4r calls itself 2.4 in every package 2.4.x.
    expect(lineOf("ip4r", read({ ip4r: { ...installed(), version: "2.4", update: { version: "2.4.4-1.pgdg24.04+1", held: false } } }))).toEqual({
      text: "Version 2.4. A newer package of it waits in the updates of this server.",
      waits: true,
    });
    expect(lineOf("ip4r", read({ ip4r: { ...installed(), version: "2.4", update: { version: "2.41-1", held: false } } })).text).toBe(
      "Version 2.4. Version 2.41 waits in the updates of this server.",
    );
    expect(waits("nightly")).toEqual({ text: "Version 0.8.1. A newer one waits in the updates of this server.", waits: true });
    expect(waits("", true)).toEqual({ text: "Version 0.8.1. A newer one is held back on this server.", waits: false });
    expect(waits("0.8.1-3.pgdg24.04+1")).toEqual({ text: "Version 0.8.1, the newest for PostgreSQL 18.", waits: false });
  });
});

describe("an update", () => {
  const blog = { name: "blog", version: "0.8.0" };
  const shop = { name: "shop", version: "0.8.1" };

  it("is there for the databases with an older version, and for no other", () => {
    const vector = read({ vector: installed([blog, shop, { name: "wiki", version: "1.0.0" }]) }).extensions[0];
    expect(outdatedUses(vector)).toEqual([blog]);
    expect(outdatedUses({ ...vector, version: "" })).toEqual([]);
    expect(outdatedUses({ ...vector, version: "1.0.0" })).toEqual([blog, shop]);
  });

  it("says in the row and in the window what it does", () => {
    expect(plainText(outdatedSentence([blog]))).toBe("blog still has version 0.8.0.");
    expect(outdatedSentence([blog, shop])).toBe("2 databases still have an older version.");
    expect(plainText(updateIntro([blog], "1.0.0"))).toBe(
      "Gives the database blog version 1.0.0 instead of 0.8.0. Your data stays. If something is in the way, nothing changes.",
    );
    expect(updateIntro([blog, shop], "1.0.0")).toContainEqual(["blog", "shop"]);
    expect(plainText(updateIntro([blog, shop], "1.0.0"))).toMatch(/keeps the version it has\.$/);
    expect(plainText(updateIntro([blog, shop], "1.0.0", 1))).toMatch(/1 database more can follow when these are done\.$/);
  });

  it("recommends a backup where a column can hold values of it, and a restart where the library is not of PostgreSQL", () => {
    const advised = listed.filter(({ name }) => updateAdvice(name, true).before !== "").map(({ name }) => name);
    expect(advised).toEqual(["vector", "postgis", "h3", "cube", "citext", "hstore", "ltree", "ip4r", "isn", "seg", "lo"]);
    expect(updateAdvice("hypopg", false)).toEqual({
      before: "",
      after:
        "Restart your application afterwards. If it uses port 6432, restart PgBouncer too. In a connection that stays open, queries that use the extension can fail.",
    });
    expect(updateAdvice("pg_trgm", true)).toEqual({ before: "", after: "" });
  });

  it("names what belongs to it and was added by hand, in these databases only", () => {
    const answer = read(
      {},
      {
        databases: [
          { name: "crm", known: true, others: ["pg_cron", "postgis_topology", "postgis_raster"] },
          { name: "geo", known: true, others: ["postgis_raster", "h3_postgis"] },
          { name: "wiki", known: true, others: ["address_standardizer"] },
        ],
      },
    );
    expect(companionsIn("postgis", ["crm", "geo"], answer)).toEqual(["postgis_raster", "postgis_topology"]);
    expect(companionsIn("postgis", ["wiki"], answer)).toEqual(["address_standardizer"]);
    expect(companionsIn("h3", ["crm", "geo", "wiki"], answer)).toEqual(["h3_postgis"]);
    expect(companionsIn("vector", ["crm", "geo", "wiki"], answer)).toEqual([]);
  });

  it("tells in the row how it ended", () => {
    const run = { action: "extension-update" as const, extension: "vector", version: "1.0.0" };
    expect(plainText(rowResult({ ...run, targets: ["blog"] }, 3))).toBe("pgvector has version 1.0.0 in blog now.");
    expect(plainText(rowResult({ ...run, targets: ["blog", "shop"] }, 3))).toBe("pgvector has version 1.0.0 in 2 databases now.");
    expect(plainText(rowResult({ ...run, targets: ["blog"] }, 3, "list below"))).toBe("pgvector has version 1.0.0 in blog now. The list below is from before.");
  });
});

describe("the sentences", () => {
  it("count the packages and what they download, as far as the package manager said it", () => {
    expect(installLine(packages.vector, 18)).toBe("Not installed. Version 0.8.1 for PostgreSQL 18, 1 package, 312\u00a0KB.");
    expect(installLine(packages.postgis, 18)).toBe("Not installed. Version 3.6.1 for PostgreSQL 18, 38 packages, 54.2\u00a0MB.");
    expect(installLine({ ...packages.vector, bytes: 0 }, 0)).toBe("Not installed. Version 0.8.1, 1 package.");
    expect(installLine({ ...packages.vector, count: 0, bytes: 0 }, 18)).toBe("Not installed. Version 0.8.1 for PostgreSQL 18.");
    expect(installLine({ ...packages.vector, version: "" }, 18)).toBe("Not installed. 1 package, 312\u00a0KB.");
    expect(installLine({ ...packages.vector, version: "", count: 0, bytes: 0 }, 18)).toBe("Not installed.");
  });

  it("say in the window what an installation does", () => {
    expect(installIntro(packages.vector)).toBe(
      "Downloads 1 package (312\u00a0KB) from the package sources of this server and installs it. PostgreSQL keeps running. After that you choose the databases.",
    );
    expect(installIntro(packages.postgis)).toBe(
      "Downloads 38 packages (54.2\u00a0MB) from the package sources of this server and installs them. PostgreSQL keeps running. After that you choose the databases.",
    );
    expect(installIntro({ ...packages.vector, count: 0, bytes: 0 })).toBe(
      "Downloads its packages from the package sources of this server and installs them. PostgreSQL keeps running. After that you choose the databases.",
    );
  });

  it("say in the window what turning on does, and what a project sees of the others", () => {
    expect(plainText(turnOnIntro("vector", "shop"))).toBe("Adds its types and functions to the database shop. Nothing that is there changes.");
    expect(plainText(turnOnIntro("pg_stat_statements", "shop"))).toBe(
      "Adds its types and functions to the database shop. Nothing that is there changes. Its user then also sees how often the statements of other databases ran and how long they took, but not what they say.",
    );
  });

  it("say in the window what turning off takes away, and what keeps it on", () => {
    expect(plainText(turnOffIntro("vector", "shop"))).toBe(
      "Takes out of the database shop what it brought: types and functions. While a column, an index, a view or a function still uses it, PostgreSQL refuses and nothing changes.",
    );
    // PostGIS has a table, and that can hold rows of the project.
    expect(plainText(turnOffIntro("postgis", "shop"))).toBe(
      "Takes out of the database shop what it brought: types, functions and its table spatial_ref_sys. Coordinate systems that somebody added to that table go with it. While a column, an index, a view or a function still uses it, PostgreSQL refuses and nothing changes.",
    );
  });

  it("keep the name of a database apart, so that it wraps where a name may", () => {
    for (const text of [
      turnOnIntro("vector", "shop"),
      turnOffIntro("vector", "shop"),
      rowResult({ action: "extension-on", extension: "vector", database: "shop" }, 2),
    ]) {
      expect(text).toContainEqual(["shop"]);
    }
  });

  const count = (answer: Extensions) => countSentence(answer.extensions, answer);

  it("count what is on, and claim nothing about a database that nobody asked", () => {
    expect(count(read())).toBe("No extension is on yet.");
    expect(count(read({}, { databases: [] }))).toBe("No extension is on yet.");
    expect(count(read({ pg_trgm: onIn("shop") }))).toBe("1 extension is on in your databases.");
    expect(count(read({ pg_trgm: onIn("shop"), citext: onIn("blog", "shop"), vector: installed(["shop"]) }))).toBe("3 extensions are on in your databases.");

    const silent = { databases: ["shop", { name: "wiki", known: false, others: [] }] };
    expect(count(read({}, silent))).toBe("No extension is on in the databases that answered.");
    expect(count(read({ pg_trgm: onIn("shop") }, silent))).toBe("1 extension is on in the databases that answered.");
    expect(count(read({}, { databases: [{ name: "wiki", known: false, others: [] }] }))).toBe("No database could be asked which extensions are on.");

    const hundred = { databases: Array.from({ length: 100 }, (_, index) => `shop_${index}`), databases_cut: true };
    expect(count(read({}, hundred))).toBe("No extension is on in the first 100 databases.");
    expect(count(read({ pg_trgm: onIn("shop_1"), citext: onIn("shop_2") }, hundred))).toBe("2 extensions are on in the first 100 databases.");
  });

  it("say where one is off, and no more than that", () => {
    expect(offSentence(0, 0)).toBe("Off in every database.");
    expect(offSentence(0, 200)).toBe("Off in the first 200 databases.");
    expect(offSentence(1, 0)).toBe("Off in every database that answered. 1 could not be asked.");
    expect(offSentence(2, 200)).toBe("Off in every database that answered. 2 could not be asked.");
  });

  it("say in the row how something ended, and what comes next", () => {
    expect([0, 1, 2].map((choices) => rowResult({ action: "extension-install", extension: "vector" }, choices))).toEqual([
      "pgvector is installed.",
      "pgvector is installed. It can be turned on now.",
      "pgvector is installed. Choose the databases.",
    ]);
    expect(rowResult({ action: "extension-load", extension: "pg_stat_statements" }, 3)).toBe(
      "PostgreSQL was restarted and has loaded pg_stat_statements. Choose the databases.",
    );
    expect(plainText(rowResult({ action: "extension-on", extension: "vector", database: "shop" }, 3))).toBe("pgvector is on in shop.");
    expect(plainText(rowResult({ action: "extension-off", extension: "vector", database: "sh\u202eop" }, 3))).toBe("pgvector is off in sh\ufffdop.");
  });

  it("say in the row which part of it is from before, when the new list did not come", () => {
    expect(plainText(rowResult({ action: "extension-on", extension: "vector", database: "blog" }, 3, "list below"))).toBe(
      "pgvector is on in blog. The list below is from before.",
    );
    expect(rowResult({ action: "extension-install", extension: "vector" }, 0, "line above")).toBe("pgvector is installed. The line above is from before.");
  });

  it("lead to places that the article has", () => {
    render(createElement(PostgresExtensions));
    const places = screen.getAllByRole("heading").map((heading) => heading.id);
    for (const at of Object.keys(articleHeadings) as (keyof typeof articleHeadings)[]) {
      expect(places, at).toContain(articlePlace(at));
    }
  });

  it("count the databases that could not be asked", () => {
    expect([0, 1, 3].map(unaskedSentence)).toEqual(["", "1 database could not be asked.", "3 databases could not be asked."]);
  });
});
