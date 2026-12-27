import { describe, expect, it, vi } from "vitest";
import { extensionsAnswer, installed, onIn, packages } from "../../../e2e/extensions-data";
import { extensionGroups, parseExtensions, type Extensions } from "../../api/extensions";
import { countSentence, extensionName, groupNames, installIntro, installLine, listed, rowState, unaskedSentence } from "./extensionText";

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
    expect(stateOf("citext", answer)).toEqual({ kind: "off", unasked: 1 });
    expect(stateOf("citext", read())).toEqual({ kind: "off", unasked: 0 });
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
    expect(stateOf("pg_stat_statements", read({ pg_stat_statements: { loaded: true } }, { preload: "elsewhere" }))).toEqual({ kind: "off", unasked: 0 });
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

  it("count what is on", () => {
    expect(countSentence(read().extensions)).toBe("None is on in a database yet.");
    expect(countSentence(read({ pg_trgm: onIn("shop") }).extensions)).toBe("1 is on in your databases.");
    expect(countSentence(read({ pg_trgm: onIn("shop"), citext: onIn("blog", "shop"), vector: installed(["shop"]) }).extensions)).toBe(
      "3 are on in your databases.",
    );
  });

  it("count the databases that could not be asked", () => {
    expect([0, 1, 3].map(unaskedSentence)).toEqual(["", "1 database could not be asked.", "3 databases could not be asked."]);
  });
});
