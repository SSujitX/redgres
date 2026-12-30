import type { Extension, ExtensionGroup, ExtensionPackage, Extensions, ExtensionUse } from "../../api/extensions";
import type { CareRun } from "../../api/server";
import { displayText } from "../../text/displayText";
import { countOf, formatCount } from "../../text/formatCount";
import type { Phrase } from "../backups/backupText";
import { headingPlace } from "../docs/places";
import { plainSize } from "../server/words";

export const groupNames: Record<ExtensionGroup, string> = {
  search: "Search",
  places: "Maps and places",
  types: "Kinds of values",
  speed: "Indexes and speed",
  tools: "Tools for SQL",
};

export type ListedExtension = {
  /** What PostgreSQL calls it, as in CREATE EXTENSION. */
  name: string;
  group: ExtensionGroup;
  /** What people call it, where that is not its name in SQL. */
  display?: string;
  /** What it is for. */
  about: string;
};

/**
 * The fixed list of the server (internal/pgextensions), in its order, with the words of the console. The page
 * knows all of it before the server has answered.
 */
export const listed: readonly ListedExtension[] = [
  {
    name: "vector",
    group: "search",
    display: "pgvector",
    about: "Stores vectors and finds the nearest ones. For search by meaning, with embeddings from an AI model.",
  },
  { name: "pg_trgm", group: "search", about: "Finds text that is nearly the same, and makes LIKE '%word%' fast with an index." },
  {
    name: "fuzzystrmatch",
    group: "search",
    about: "Compares words by how they sound and by how many letters differ. For names that are spelled in several ways.",
  },
  { name: "unaccent", group: "search", about: "Takes the accents off letters, so that a search for cafe also finds café." },
  { name: "dict_int", group: "search", about: "A dictionary for full-text search that shortens long numbers." },

  {
    name: "postgis",
    group: "places",
    display: "PostGIS",
    about: "Points, lines and areas on a map: distances, what lies inside what, and indexes for it.",
  },
  {
    name: "h3",
    group: "places",
    display: "H3",
    about: "The H3 grid: turns a place into the number of a six-sided cell, to group and count by area.",
  },
  { name: "cube", group: "places", about: "Points and boxes with several dimensions, and the distance between them." },

  {
    name: "citext",
    group: "types",
    // The sign after the hyphen has no width, and no line ends there.
    about: "Text that ignores upper and lower case when it is compared. For user names and e-\u2060mail addresses.",
  },
  { name: "hstore", group: "types", about: "Pairs of key and value in one column." },
  { name: "ltree", group: "types", about: "Paths in a tree, such as top.science.physics, with search for everything below a branch." },
  { name: "intarray", group: "types", about: "Fast search in arrays of whole numbers." },
  { name: "ip4r", group: "types", about: "IP addresses and ranges of them, with an index that finds the range an address lies in." },
  { name: "isn", group: "types", about: "Checked numbers of products and books: EAN13, ISBN, ISSN, UPC." },
  { name: "seg", group: "types", about: "Measurements with their precision, such as 5.0 to 5.5." },
  {
    name: "uuid-ossp",
    group: "types",
    about: "Makes UUIDs of versions 1, 3 and 5. Random ones need no extension: gen_random_uuid() is part of PostgreSQL.",
  },
  { name: "lo", group: "types", about: "A trigger that removes a large object when the row that points to it is deleted or changed." },

  {
    name: "btree_gin",
    group: "speed",
    about: "Lets a GIN index hold ordinary columns too, so one index serves a search over text and a number together.",
  },
  {
    name: "btree_gist",
    group: "speed",
    about: "Lets a GiST index hold ordinary columns too. Needed for rules such as: no two bookings of one room at the same time.",
  },
  { name: "bloom", group: "speed", about: "One small index for searches with = over many different columns of a table." },
  { name: "hypopg", group: "speed", display: "HypoPG", about: "Tries an index without building it: shows whether a query would use it." },
  {
    name: "pg_stat_statements",
    group: "speed",
    about: "Counts every kind of query: how often it ran and how long it took. The page Activity shows which ones take the most time.",
  },

  { name: "pgcrypto", group: "tools", about: "Hashes and encrypts inside SQL, for example crypt() for passwords." },
  { name: "tablefunc", group: "tools", about: "Turns rows into columns (crosstab), and walks through trees." },
  { name: "tcn", group: "tools", about: "Tells listening applications which row of a table changed." },
  { name: "tsm_system_rows", group: "tools", about: "Picks a fixed number of random rows from a table, fast." },
  { name: "tsm_system_time", group: "tools", about: "Picks random rows from a table for a fixed number of milliseconds." },
];

/** The article that says how to do by hand what the page does not do. */
export const extensionsArticle = "postgres-extensions";

/** The headings of that article that the console leads to, word for word. */
export const articleHeadings = {
  /** No package source has it. */
  sources: "The package sources of this server do not offer it",
  /** PostgreSQL could run what a project wrote with full rights. */
  ownFunctions: "The database has functions or types of its own in the schema public",
  /** Somebody else decides what PostgreSQL loads when it starts. */
  preload: "shared_preload_libraries was set by hand on this server",
  /** A database with an older version than the one that is installed, where the page does not update it. */
  update: "Update by hand",
  /** Why a database keeps the version it has, case by case. */
  updateCases: "When an update does not work",
  noWay: "No way leads from its version to the new one",
  /** The commands that do it without this page. */
  byHand: "What is not on the list",
};

export function articlePlace(at: keyof typeof articleHeadings): string {
  return headingPlace(articleHeadings[at]);
}

/** The name people know it by: pgvector for vector. A name that is not on the list is shown as the server wrote it. */
export function extensionName(name: string): string {
  const entry = listed.find((one) => one.name === name);
  return entry ? (entry.display ?? entry.name) : displayText(name);
}

/** How one extension stands on this server, as far as anybody knows. */
export type RowState =
  /** In these project databases. `unasked` are the databases that PostgreSQL could not be asked about. */
  | { kind: "on"; databases: string[]; unasked: number }
  /** In none that answered. `first` is how many the server asked, where there are more, and otherwise 0. */
  | { kind: "off"; unasked: number; first: number }
  /** There is no project database in which it could be on. */
  | { kind: "none" }
  /** There are some, and PostgreSQL could be asked about none of them. */
  | { kind: "unasked" }
  /** Not here, and the package sources have it. */
  | { kind: "install"; package: ExtensionPackage }
  /** Its package needs a newer PostgreSQL than the one that runs. */
  | { kind: "update" }
  | { kind: "sources" }
  /** Not here, and nobody asked the package sources. */
  | { kind: "absent" }
  /** PostgreSQL has to load its library at the start first. */
  | { kind: "load" }
  /** The same, where somebody set shared_preload_libraries by hand. */
  | { kind: "elsewhere"; library: string }
  /** PostgreSQL did not answer, so nothing is known about the databases. */
  | { kind: "silent" };

export function rowState(extension: Extension, answer: Extensions): RowState {
  if (!extension.installed) {
    if (extension.why === "update") {
      return { kind: "update" };
    }
    if (extension.package && extension.why === "") {
      return { kind: "install", package: extension.package };
    }
    // Only a look of the helper asks the package sources. Without one nothing is known about them.
    return answer.available && answer.lookedAt !== null ? { kind: "sources" } : { kind: "absent" };
  }
  if (!answer.postgres) {
    return { kind: "silent" };
  }
  if (extension.preload !== "" && !extension.loaded) {
    if (answer.preload === "elsewhere") {
      return { kind: "elsewhere", library: extension.preload };
    }
    return answer.preload === "unknown" ? { kind: "silent" } : { kind: "load" };
  }
  const unasked = unaskedIn(answer);
  if (extension.databases.length > 0) {
    return { kind: "on", databases: extension.databases.map(({ name }) => name), unasked };
  }
  if (answer.databases.length === 0) {
    return { kind: "none" };
  }
  return unasked === answer.databases.length ? { kind: "unasked" } : { kind: "off", unasked, first: answer.databasesCut ? answer.databases.length : 0 };
}

function unaskedIn({ databases }: Extensions): number {
  return databases.filter((database) => !database.known).length;
}

/** "1.4.6" of 1.4.6-1.pgdg24.04+1: what the package of an extension calls the version of the extension. */
export function plainVersion(version: string): string {
  return /^(?:\d+:)?(\d+(?:\.\d+)*)/.exec(version)?.[1] ?? "";
}

/** The first version is older than the second. False too where nobody can tell from the two. */
export function isOlder(version: string, than: string): boolean {
  const [one, other] = [version, than].map((text) => /^(\d+(?:\.\d+)*)(.*)$/.exec(text));
  if (!one || !other) {
    return false;
  }
  const [mine, theirs] = [one, other].map(([, numbers]) => numbers.split(".").map(Number));
  for (let at = 0; at < Math.max(mine.length, theirs.length); at += 1) {
    const [a, b] = [mine[at] ?? 0, theirs[at] ?? 0];
    if (a !== b) {
      return a < b;
    }
  }
  // 3.7.0rc1 comes before 3.7.0.
  return one[2] !== "" && (other[2] === "" || one[2] < other[2]);
}

/** The project databases that still have an older version than the one that is installed. */
export function outdatedUses({ databases, version }: Extension): ExtensionUse[] {
  return databases.filter((use) => isOlder(use.version, version));
}

/** The installed version in one sentence, and whether anything newer is there for this PostgreSQL. */
export function versionLine({ installed, version, bundled, update }: Extension, { available, lookedAt, major }: Extensions): { text: string; waits: boolean } {
  if (!installed || version === "") {
    return { text: "", waits: false };
  }
  const is = `Version ${displayText(version)}`;
  const postgres = major > 0 ? `PostgreSQL ${major}` : "this PostgreSQL";
  if (update?.held) {
    return { text: `${is}. A newer one is held back on this server.`, waits: false };
  }
  // The server leaves out a package that was only built anew. A newer one can still bring the same version of the
  // extension: ip4r calls itself 2.4 in every package 2.4.x.
  const newer = plainVersion(update?.version ?? "");
  if (newer.startsWith(`${version}.`)) {
    return { text: `${is}. A newer package of it waits in the updates of this server.`, waits: true };
  }
  if (update && newer !== version) {
    return { text: `${is}. ${newer ? `Version ${newer}` : "A newer one"} waits in the updates of this server.`, waits: true };
  }
  // Without a look at the package sources nobody knows whether they have a newer one.
  return { text: bundled || (available && lookedAt !== null) ? `${is}, the newest for ${postgres}.` : `${is}, made for ${postgres}.`, waits: false };
}

/** The extensions of the list with a kind of value of their own, which a column of the project can hold. */
const holdValues: ReadonlySet<string> = new Set(["vector", "postgis", "h3", "cube", "citext", "hstore", "ltree", "ip4r", "isn", "seg", "lo"]);

/** Extensions that belong to one of the list and are not on it: postgis_raster, h3_postgis. */
const companions: Record<string, RegExp> = { postgis: /^(postgis_|address_standardizer)/, h3: /^h3_/ };

/** What of it was added by hand in these databases, and keeps its version. */
export function companionsIn(extension: string, names: readonly string[], { databases }: Extensions): string[] {
  const own = companions[extension];
  const found = databases.filter(({ name }) => names.includes(name)).flatMap(({ others }) => others.filter((other) => own?.test(other)));
  return Array.from(new Set(found)).sort();
}

/** One update names no more databases than this. The server refuses a longer list (servercare.MaxTargets). */
export const databasesInOneUpdate = 100;

/** What the window says that an update does in these databases. `left` have an older version, too, and wait for the next one. */
export function updateIntro(uses: readonly ExtensionUse[], version: string, left = 0): Phrase {
  const names = uses.map(({ name }) => name);
  const to = displayText(version);
  return uses.length === 1
    ? ["Gives the database ", names, ` version ${to} instead of ${displayText(uses[0].version)}. Your data stays. If something is in the way, nothing changes.`]
    : [
        "Gives ",
        names,
        ` version ${to}, one after the other. Your data stays. A database where something is in the way keeps the version it has.${
          left > 0 ? ` ${countOf(left, "database")} more can follow when these are done.` : ""
        }`,
      ];
}

/** What to think of before an update, and after it. */
export function updateAdvice(extension: string, bundled: boolean): { before: string; after: string } {
  return {
    before: holdValues.has(extension) ? "Your tables can hold values of its types, so make sure there is a backup from the last day." : "",
    // What comes with PostgreSQL itself is new only after PostgreSQL has restarted, and every connection with it.
    // PgBouncer keeps its connections for up to an hour, also when the application has restarted.
    after: bundled
      ? ""
      : "Restart your application afterwards. If it uses port 6432, restart PgBouncer too. In a connection that stays open, queries that use the extension can fail.",
  };
}

/** Which databases have an older version than the one that is installed. */
export function outdatedSentence(uses: readonly ExtensionUse[]): Phrase {
  const [first] = uses;
  return uses.length === 1
    ? [[first.name], ` still has version ${displayText(first.version)}.`]
    : `${countOf(uses.length, "database")} still have an older version.`;
}

/** "1 database could not be asked.", or empty. */
export function unaskedSentence(unasked: number): string {
  return unasked > 0 ? `${countOf(unasked, "database")} could not be asked.` : "";
}

/** Where it is off, and no more than PostgreSQL said. */
export function offSentence(unasked: number, first: number): string {
  if (unasked > 0) {
    return `Off in every database that answered. ${formatCount(unasked)} could not be asked.`;
  }
  return first > 0 ? `Off in the first ${countOf(first, "database")}.` : "Off in every database.";
}

/** "1 package, 312 KB", as far as the package manager said it. */
export function packageSize({ count, bytes }: ExtensionPackage): string {
  return [count > 0 ? countOf(count, "package") : "", bytes > 0 ? plainSize(bytes) : ""].filter(Boolean).join(", ");
}

/** The line of an extension that can be installed: which version comes, for which PostgreSQL, and how much that is. */
export function installLine(item: ExtensionPackage, major: number): string {
  const version = plainVersion(item.version);
  const what = [version ? `Version ${version}${major > 0 ? ` for PostgreSQL ${major}` : ""}` : "", packageSize(item)].filter(Boolean).join(", ");
  return `Not installed.${what ? ` ${what}.` : ""}`;
}

/** What the window says an installation does. */
export function installIntro({ count, bytes }: ExtensionPackage): string {
  const size = bytes > 0 ? ` (${plainSize(bytes)})` : "";
  const what =
    count === 1
      ? `Downloads 1 package${size} from the package sources of this server and installs it.`
      : `Downloads ${count > 0 ? countOf(count, "package") : "its packages"}${size} from the package sources of this server and installs them.`;
  return `${what} PostgreSQL keeps running. After that you choose the databases.`;
}

/** What the window says that turning one on does in this database. */
export function turnOnIntro(extension: string, database: string): Phrase {
  // PostgreSQL counts for the whole server, and shows a user the text of its own statements only.
  const others =
    extension === "pg_stat_statements"
      ? " Its user then also sees how often the statements of other databases ran and how long they took, but not what they say."
      : "";
  return ["Adds its types and functions to the database ", [database], `. Nothing that is there changes.${others}`];
}

/** What the window says that turning one off takes away, and what keeps it on. */
export function turnOffIntro(extension: string, database: string): Phrase {
  // The only one of the list with a table of its own. PostgreSQL removes it with every row that somebody added.
  const what =
    extension === "postgis"
      ? "types, functions and its table spatial_ref_sys. Coordinate systems that somebody added to that table go with it."
      : "types and functions.";
  return [
    "Takes out of the database ",
    [database],
    ` what it brought: ${what} While a column, an index, a view or a function still uses it, PostgreSQL refuses and nothing changes.`,
  ];
}

/** How many of these are on, in one sentence. Only what PostgreSQL said counts. */
export function countSentence(extensions: readonly Extension[], answer: Extensions): string {
  const on = extensions.filter((extension) => extension.databases.length > 0).length;
  const many = `${on === 0 ? "No extension" : countOf(on, "extension")} ${on < 2 ? "is" : "are"} on`;
  const unasked = unaskedIn(answer);
  if (unasked > 0) {
    return unasked === answer.databases.length ? "No database could be asked which extensions are on." : `${many} in the databases that answered.`;
  }
  if (answer.databasesCut) {
    return `${many} in the first ${countOf(answer.databases.length, "database")}.`;
  }
  return on === 0 ? `${many} yet.` : `${many} in your databases.`;
}

/**
 * How something ended that was started in the row of its extension, and what comes next there. `choices` is how many
 * databases there are to choose from. `before` names what the row still shows from before it, when the new list did
 * not come: the line above, or the list of databases below.
 */
export function rowResult(
  { action, extension, database, version, targets }: Pick<CareRun, "action" | "extension" | "database" | "version" | "targets">,
  choices: number,
  before: "" | "line above" | "list below" = "",
): Phrase {
  const name = extensionName(extension ?? "");
  // A list of one leaves nothing to choose, and an old one has nothing to choose from.
  const next = before ? ` The ${before} is from before.` : choices === 0 ? "" : choices === 1 ? " It can be turned on now." : " Choose the databases.";
  switch (action) {
    case "extension-install":
      return `${name} is installed.${next}`;
    case "extension-load":
      return `PostgreSQL was restarted and has loaded ${name}.${next}`;
    case "extension-update": {
      const names = targets ?? [];
      return [
        `${name} has version ${displayText(version ?? "")} in `,
        names.length === 1 ? names : countOf(names.length, "database"),
        ` now.${before ? next : ""}`,
      ];
    }
    default:
      return [`${name} is ${action === "extension-off" ? "off" : "on"} in `, [database ?? ""], before ? `.${next}` : "."];
  }
}
