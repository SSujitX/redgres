/** Answers about the extensions of PostgreSQL that look like those of a real server, by the contract of docs/API.md. */
import type { Page } from "@playwright/test";
import { serverNow } from "./server-data";

const KIB = 1024;
const MIB = 1024 ** 2;

type Group = "search" | "places" | "types" | "speed" | "tools";

export type ExtensionPackage = { name: string; version: string; count: number; bytes: number; plan: string };

/** A project database in which an extension is on, and the version that is on there. */
export type ExtensionUse = { name: string; version: string };

export type ExtensionRow = {
  name: string;
  group: Group;
  bundled: boolean;
  installed: boolean;
  version: string;
  /** A newer package that waits in the updates of the server. */
  update: { version: string; held: boolean } | null;
  package: ExtensionPackage | null;
  why: "" | "sources" | "update";
  preload: string;
  loaded: boolean;
  databases: ExtensionUse[];
};

export type ExtensionsBody = {
  available: boolean;
  reason: "" | "job_missing" | "not_managed";
  major: number;
  looked_at: string | null;
  preload: "" | "free" | "redgres" | "elsewhere" | "unknown";
  postgres: boolean;
  extensions: ExtensionRow[];
  databases: { name: string; known: boolean; others: string[] }[];
  databases_cut: boolean;
  request_id: string;
};

/** The fixed list of internal/pgextensions, in its order, with the version that PostgreSQL 18 or its package source has. */
const list: [name: string, group: Group, version: string][] = [
  ["vector", "search", "0.8.1"],
  ["pg_trgm", "search", "1.6"],
  ["fuzzystrmatch", "search", "1.2"],
  ["unaccent", "search", "1.1"],
  ["dict_int", "search", "1.0"],
  ["postgis", "places", "3.6.1"],
  ["h3", "places", "4.2.3"],
  ["cube", "places", "1.5"],
  ["citext", "types", "1.8"],
  ["hstore", "types", "1.8"],
  ["ltree", "types", "1.3"],
  ["intarray", "types", "1.5"],
  ["ip4r", "types", "2.4"],
  ["isn", "types", "1.3"],
  ["seg", "types", "1.4"],
  ["uuid-ossp", "types", "1.1"],
  ["lo", "types", "1.2"],
  ["btree_gin", "speed", "1.3"],
  ["btree_gist", "speed", "1.8"],
  ["bloom", "speed", "1.0"],
  ["hypopg", "speed", "1.4.2"],
  ["pg_stat_statements", "speed", "1.12"],
  ["pgcrypto", "tools", "1.4"],
  ["tablefunc", "tools", "1.0"],
  ["tcn", "tools", "1.0"],
  ["tsm_system_rows", "tools", "1.0"],
  ["tsm_system_time", "tools", "1.0"],
];

/** What an installation brings on Ubuntu 24.04, as its package manager counts it. The others come with PostgreSQL. */
export const packages: Record<string, ExtensionPackage> = {
  vector: { name: "postgresql-18-pgvector", version: "0.8.1-2.pgdg24.04+1", count: 1, bytes: 312 * KIB, plan: "a1".repeat(16) },
  postgis: { name: "postgresql-18-postgis-3", version: "3.6.1+dfsg-1.pgdg24.04+1", count: 38, bytes: 54.2 * MIB, plan: "b2".repeat(16) },
  h3: { name: "postgresql-18-h3", version: "4.2.3-1.pgdg24.04+1", count: 2, bytes: 1.4 * MIB, plan: "c3".repeat(16) },
  ip4r: { name: "postgresql-18-ip4r", version: "2.4.2-3.pgdg24.04+1", count: 1, bytes: 118 * KIB, plan: "d4".repeat(16) },
  hypopg: { name: "postgresql-18-hypopg", version: "1.4.2-1.pgdg24.04+1", count: 1, bytes: 61 * KIB, plan: "e5".repeat(16) },
};

/** A database by its name alone has the version that PostgreSQL offers. */
type Row = Partial<Omit<ExtensionRow, "databases">> & { databases?: readonly (string | ExtensionUse)[] };
type Rows = Record<string, Row>;
type Top = Partial<Omit<ExtensionsBody, "extensions" | "databases">> & { databases?: (string | ExtensionsBody["databases"][number])[] };

/** Its package was installed. */
export const installed = (databases: readonly (string | ExtensionUse)[] = []): Row => ({ installed: true, package: null, databases });
/** It is on in these project databases. */
export const onIn = (...databases: (string | ExtensionUse)[]): Row => ({ databases });

/**
 * A server that the installer set up, with PostgreSQL 18: what comes with PostgreSQL is there, what needs a package
 * is not, and nothing is on anywhere. `rows` changes single extensions, `top` everything else.
 */
export function extensionsAnswer(rows: Rows = {}, top: Top = {}): ExtensionsBody {
  const { databases = ["blog", "shop"], ...rest } = top;
  const managed = (rest.available ?? true) && rest.reason === undefined;
  return {
    available: true,
    reason: "",
    major: 18,
    looked_at: new Date(serverNow - 3.2 * 3_600_000).toISOString(),
    preload: "free",
    postgres: true,
    databases_cut: false,
    request_id: "e".repeat(32),
    ...rest,
    extensions: list.map(([name, group, version]) => {
      const item = packages[name] as ExtensionPackage | undefined;
      const { databases: uses = [], ...changed } = rows[name] ?? {};
      const row: Omit<ExtensionRow, "databases"> = {
        name,
        group,
        bundled: !item,
        installed: !item,
        version: item ? "" : version,
        update: null,
        // Only the helper of an installed server asks the package sources, and only a look says what they have.
        package: item && managed && rest.looked_at !== null ? item : null,
        why: "",
        preload: name === "pg_stat_statements" ? "pg_stat_statements" : "",
        loaded: false,
        ...changed,
      };
      return {
        ...row,
        version: row.installed && row.version === "" ? version : row.version,
        databases: uses.map((use) => (typeof use === "string" ? { name: use, version: row.version || version } : use)),
      };
    }),
    databases: databases.map((database) => (typeof database === "string" ? { name: database, known: true, others: [] } : database)),
  };
}

/** A server in use: some are on, pgvector was installed, and pg_stat_statements waits for the restart of PostgreSQL. */
export const usedExtensions = extensionsAnswer({
  vector: installed(["shop"]),
  pg_trgm: onIn("blog", "shop"),
  unaccent: onIn("blog"),
  citext: onIn("shop"),
  pgcrypto: onIn("blog", "shop"),
});

/** The package of pgvector was updated since: the shop has the new version, and the blog still the one from before. */
export const outdatedExtensions = extensionsAnswer({
  vector: installed([{ name: "blog", version: "0.8.0" }, "shop"]),
  pg_trgm: onIn("blog", "shop"),
});

/** The packages of three were updated since, and most databases still have the version from before. */
export const lateExtensions = extensionsAnswer(
  {
    vector: { ...installed(["blog", "crm", "shop", "wiki"].map((name) => ({ name, version: name === "wiki" ? "1.0.0" : "0.8.1" }))), version: "1.0.0" },
    postgis: { ...installed([{ name: "crm", version: "3.5.3" }]), version: "3.7.1" },
    hypopg: { ...installed(["shop"]), update: { version: "1.4.6-1.pgdg24.04+1", held: false } },
    pg_trgm: onIn("blog", "shop"),
    citext: onIn("shop"),
  },
  { databases: ["blog", { name: "crm", known: true, others: ["postgis_raster"] }, "shop", "wiki"] },
);

/** PostgreSQL has loaded the library, so pg_stat_statements can be turned on like any other. */
export const loadedExtensions = extensionsAnswer({ pg_stat_statements: { loaded: true } }, { preload: "redgres" });

/** An install of the application alone: PostgreSQL is not ours, so the page only shows. */
export const foreignExtensions = extensionsAnswer({}, { available: false, reason: "not_managed", major: 0, looked_at: null, preload: "" });

/** The installer set PostgreSQL up, but the helper that does the work is not there. */
export const helperlessExtensions = extensionsAnswer({}, { available: false, reason: "job_missing", major: 0, looked_at: null, preload: "" });

/** PostgreSQL does not answer: what is installed is known from the files, where anything is on is not. */
export const silentExtensions = extensionsAnswer({ vector: installed() }, { postgres: false, preload: "unknown", databases: [] });

export type ExtensionsMock = {
  answer: ExtensionsBody;
  /** The server does not answer. */
  away: boolean;
  /** Every question, as it was asked. */
  asked: string[];
};

/** The list of the server, changed by the test as the job would change it. */
export async function mockExtensions(page: Page, answer: ExtensionsBody = usedExtensions): Promise<ExtensionsMock> {
  const mock: ExtensionsMock = { answer, away: false, asked: [] };
  await page.route(/\/api\/v1\/postgres\/extensions(\?.*)?$/, (route) => {
    mock.asked.push(route.request().url().split("/postgres/")[1]);
    return mock.away ? route.abort("connectionrefused") : route.fulfill({ json: mock.answer });
  });
  return mock;
}
