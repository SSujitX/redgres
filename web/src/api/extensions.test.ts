import { afterEach, describe, expect, it, vi } from "vitest";
import { extensionsAnswer, installed, outdatedExtensions, packages, usedExtensions } from "../../e2e/extensions-data";
import { fetchExtensions, parseExtensions } from "./extensions";

afterEach(() => vi.unstubAllGlobals());

describe("parseExtensions", () => {
  it("reads the answer of the contract", () => {
    const answer = parseExtensions(usedExtensions);
    expect(answer).toMatchObject({
      available: true,
      reason: "",
      major: 18,
      lookedAt: usedExtensions.looked_at,
      preload: "free",
      postgres: true,
      databasesCut: false,
      databases: [
        { name: "blog", known: true, others: [] },
        { name: "shop", known: true, others: [] },
      ],
    });
    expect(answer?.extensions).toHaveLength(27);
    expect(answer?.extensions[0]).toEqual({
      name: "vector",
      group: "search",
      bundled: false,
      installed: true,
      version: "0.8.1",
      update: null,
      package: null,
      why: "",
      preload: "",
      loaded: false,
      databases: [{ name: "shop", version: "0.8.1" }],
    });
    // A database keeps the version it got, so it can differ from the one that PostgreSQL would turn on now.
    expect(parseExtensions(outdatedExtensions)?.extensions[0]).toMatchObject({
      version: "0.8.1",
      databases: [
        { name: "blog", version: "0.8.0" },
        { name: "shop", version: "0.8.1" },
      ],
    });
    expect(answer?.extensions.find(({ name }) => name === "postgis")?.package).toEqual(packages.postgis);
    expect(answer?.extensions.find(({ name }) => name === "pg_stat_statements")).toMatchObject({ preload: "pg_stat_statements", loaded: false });
  });

  it("reads which newer package waits", () => {
    const newer = (update: unknown) => parseExtensions(extensionsAnswer({ vector: { ...installed(["shop"]), update: update as never } }))?.extensions[0].update;
    expect(newer({ version: "1.0.0-1.pgdg24.04+1", held: false })).toEqual({ version: "1.0.0-1.pgdg24.04+1", held: false });
    expect(newer({ version: "", held: true })).toEqual({ version: "", held: true });
    // The console of 1.6 can still talk to a server that does not send it.
    expect([newer(null), newer(undefined), newer("1.0.0")]).toEqual([null, null, null]);
  });

  it("still reads the list when a later version puts an extension into a new group", () => {
    const answer = parseExtensions(extensionsAnswer({ vector: { group: "other" as never } }));
    expect(answer?.extensions).toHaveLength(usedExtensions.extensions.length);
    expect(answer?.extensions.find(({ name }) => name === "vector")?.group).toBe("");
  });

  it("takes the empty lists that Go writes as null", () => {
    const answer = parseExtensions({ available: false, reason: "not_managed", postgres: true, looked_at: null, extensions: null, databases: null });
    expect(answer).toMatchObject({ available: false, reason: "not_managed", lookedAt: null, preload: "", major: 0, extensions: [], databases: [] });
    const without = parseExtensions({ ...usedExtensions, extensions: [{ ...usedExtensions.extensions[0], databases: null }] });
    expect(without?.extensions[0].databases).toEqual([]);
  });

  it.each([
    ["nothing", null],
    ["a list", []],
    ["a word", "ok"],
    ["no word about whether anything can be changed", { ...usedExtensions, available: undefined }],
    ["no word about PostgreSQL", { ...usedExtensions, postgres: "yes" }],
    ["extensions that are no list", { ...usedExtensions, extensions: { vector: {} } }],
    ["databases that are no list", { ...usedExtensions, databases: "shop" }],
    ["an extension without a name", extensionsAnswer({ vector: { name: "" } })],
    ["an extension of which nobody says whether it is installed", extensionsAnswer({ vector: { installed: undefined } })],
    ["an extension that is no record", { ...usedExtensions, extensions: [...usedExtensions.extensions, "vector"] }],
    [
      "the name of a database in the place of the name and its version",
      { ...usedExtensions, extensions: [{ ...usedExtensions.extensions[0], databases: ["shop"] }] },
    ],
    ["a database of which nobody says the version", { ...usedExtensions, extensions: [{ ...usedExtensions.extensions[0], databases: [{ name: "shop" }] }] }],
    ["an extension that is on in a database without a name", extensionsAnswer({ vector: { databases: [{ name: "", version: "0.8.1" }] } })],
    ["databases of an extension that are no list", { ...usedExtensions, extensions: [{ ...usedExtensions.extensions[0], databases: "shop" }] }],
    ["a database without a name", extensionsAnswer({}, { databases: [{ name: "", known: true, others: [] }] })],
    ["a database of which nobody says whether it answered", { ...usedExtensions, databases: [{ name: "shop" }] }],
  ])("is no answer with %s", (_, raw) => {
    expect(parseExtensions(raw)).toBeNull();
  });

  it("keeps only what has the right kind, and offers no installation without its number", () => {
    const answer = parseExtensions({
      ...extensionsAnswer(
        {
          vector: { why: "later" as never, version: 8 as never, preload: null as never, loaded: "yes" as never },
          postgis: { package: { ...packages.postgis, plan: "" } },
          h3: { package: { ...packages.h3, count: -1, bytes: "many" as never } },
        },
        { databases: [{ name: "shop", known: false, others: ["timescaledb", 3] as never }] },
      ),
      reason: "else",
      preload: "mine",
      looked_at: "yesterday",
      major: "18",
      databases_cut: "true",
    });
    expect(answer).toMatchObject({ reason: "", preload: "", lookedAt: null, major: 0, databasesCut: false });
    expect(answer?.databases).toEqual([{ name: "shop", known: false, others: ["timescaledb"] }]);
    const [vector, postgis, h3] = ["vector", "postgis", "h3"].map((name) => answer?.extensions.find((item) => item.name === name));
    expect(vector).toMatchObject({ why: "", databases: [], version: "", preload: "", loaded: false });
    expect(postgis?.package).toBeNull();
    expect(h3?.package).toMatchObject({ count: 0, bytes: 0, plan: packages.h3.plan });
  });
});

describe("fetchExtensions", () => {
  const stub = (answer: () => Response) => {
    const asked: string[] = [];
    vi.stubGlobal("fetch", async (input: RequestInfo | URL) => {
      asked.push(String(input));
      return answer();
    });
    return asked;
  };

  it("asks as the owner or as the page, and never names anything in the address", async () => {
    const asked = stub(() => Response.json(usedExtensions));
    expect((await fetchExtensions(false)).extensions?.databases).toHaveLength(2);
    await fetchExtensions(true);
    expect(asked).toEqual(["/api/v1/postgres/extensions", "/api/v1/postgres/extensions?live=1"]);
  });

  it("shows what was known while hundreds of databases are asked, and then what they said", async () => {
    vi.useFakeTimers();
    const answers = [
      { ...usedExtensions, postgres: false, databases: [], pending: true },
      { ...usedExtensions, databases: usedExtensions.databases.slice(0, 1), pending: true },
      usedExtensions,
    ];
    const asked = stub(() => Response.json(answers.shift()));
    const early = vi.fn();
    const answer = fetchExtensions(false, undefined, undefined, early);
    await vi.advanceTimersByTimeAsync(2_100);
    vi.useRealTimers();
    expect((await answer).extensions?.databases).toHaveLength(2);
    // PostgreSQL that has not answered yet is no PostgreSQL that does not answer.
    expect(early).toHaveBeenCalledTimes(1);
    expect(asked).toHaveLength(3);
  });

  it("says why there is no list", async () => {
    stub(() => Response.json({ error: { code: "dependency_unavailable", message: "PostgreSQL is unavailable." } }, { status: 503 }));
    expect(await fetchExtensions(false)).toEqual({ extensions: null, problem: "PostgreSQL did not answer, so the extensions cannot be listed." });
    stub(() => Response.json({ extensions: "all" }));
    expect(await fetchExtensions(false, undefined, "this list may be out of date")).toEqual({
      extensions: null,
      problem: "Redgres did not answer, so this list may be out of date.",
    });
    stub(() => Response.json({ error: { code: "unauthenticated", message: "Sign in." } }, { status: 401 }));
    expect((await fetchExtensions(true)).extensions).toBeNull();
  });
});
