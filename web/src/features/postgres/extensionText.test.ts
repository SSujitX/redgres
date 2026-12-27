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
  countSentence,
  extensionName,
  groupNames,
  installIntro,
  installLine,
  listed,
  offSentence,
  rowResult,
  rowState,
  turnOffIntro,
  turnOnIntro,
  unaskedSentence,
} from "./extensionText";

const read = (...args: Parameters<typeof extensionsAnswer>): Extensions => parseExtensions(extensionsAnswer(...args))!;
const stateOf = (name: string, answer: Extensions) => rowState(answer.extensions.find((item) => item.name === name)!, answer);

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
    expect(["vector", "postgis", "h3", "hypopg", "pg_trgm", "uuid-ossp"].map(extensionName)).toEqual(["pgvector", "PostGIS", "H3", "HypoPG", "pg_trgm", "uuid-ossp"]);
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
    expect(stateOf("pg_stat_statements", read({ pg_stat_statements: { loaded: true } }, { preload: "elsewhere" }))).toEqual({ kind: "off", unasked: 0, first: 0 });
    expect(stateOf("pg_stat_statements", read({ pg_stat_statements: { loaded: true, databases: ["shop"] } }))).toEqual({
      kind: "on",
      databases: ["shop"],
      unasked: 0,
    });
  });
});

describe("the sentences", () => {
  it("count the packages and what they download, as far as the package manager said it", () => {
    expect(installLine(packages.vector)).toBe("Not installed. 1 package, 312\u00a0KB to download.");
    expect(installLine(packages.postgis)).toBe("Not installed. 38 packages, 54.2\u00a0MB to download.");
    expect(installLine({ ...packages.vector, bytes: 0 })).toBe("Not installed. 1 package.");
    expect(installLine({ ...packages.vector, count: 0, bytes: 0 })).toBe("Not installed.");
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
    for (const text of [turnOnIntro("vector", "shop"), turnOffIntro("vector", "shop"), rowResult({ action: "extension-on", extension: "vector", database: "shop" }, 2)]) {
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
