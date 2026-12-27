import type { Extension, ExtensionGroup, ExtensionPackage, Extensions } from "../../api/extensions";
import type { CareRun } from "../../api/server";
import { displayText } from "../../text/displayText";
import { countOf } from "../../text/formatCount";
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

  { name: "citext", group: "types", about: "Text that ignores upper and lower case when it is compared. For e-mail addresses and user names." },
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
    about: "Counts every kind of query: how often it ran and how long it took. Shows what makes a database slow.",
  },

  { name: "pgcrypto", group: "tools", about: "Hashes and encrypts inside SQL, for example crypt() for passwords." },
  { name: "tablefunc", group: "tools", about: "Turns rows into columns (crosstab), and walks through trees." },
  { name: "tcn", group: "tools", about: "Tells listening applications which row of a table changed." },
  { name: "tsm_system_rows", group: "tools", about: "Picks a fixed number of random rows from a table, fast." },
  { name: "tsm_system_time", group: "tools", about: "Picks random rows from a table for a fixed number of milliseconds." },
];

/** The article that says how to do by hand what the page does not do. */
export const extensionsArticle = "postgres-extensions";

/** The headings of that article that the console leads to. */
export const articleHeadings = {
  /** Why something is refused, one case for each reason. */
  refused: "When the page says no",
  /** A database with an older version than the one that is installed. */
  update: "After an update",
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
  return extension.databases.length > 0
    ? { kind: "on", databases: extension.databases.map(({ name }) => name), unasked }
    : { kind: "off", unasked, first: answer.databasesCut ? answer.databases.length : 0 };
}

function unaskedIn({ databases }: Extensions): number {
  return databases.filter((database) => !database.known).length;
}

/** "1 database could not be asked.", or empty. */
export function unaskedSentence(unasked: number): string {
  return unasked > 0 ? `${countOf(unasked, "database")} could not be asked.` : "";
}

/** Where it is not on, and no more than PostgreSQL said. */
export function offSentence(unasked: number, first: number): string {
  if (unasked > 0) {
    return `Not on in a database that answered. ${unaskedSentence(unasked)}`;
  }
  return first > 0 ? `Not on in the first ${countOf(first, "database")}.` : "Not on in a database.";
}

/** "1 package, 312 KB to download", as far as the package manager said it. */
export function packageSize({ count, bytes }: ExtensionPackage): string {
  return [count > 0 ? countOf(count, "package") : "", bytes > 0 ? `${plainSize(bytes)} to download` : ""].filter(Boolean).join(", ");
}

/** The line of an extension that can be installed. */
export function installLine(item: ExtensionPackage): string {
  const size = packageSize(item);
  return `Not installed.${size ? ` ${size}.` : ""}`;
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
export function turnOnIntro(extension: string, database: string): string {
  const intro = `Adds its types and functions to the database ${database}. Nothing that is there changes.`;
  // PostgreSQL counts for the whole server, and shows a user the text of its own statements only.
  return extension === "pg_stat_statements"
    ? `${intro} Its user then also sees how often the statements of other databases ran and how long they took, but not what they say.`
    : intro;
}

/** How many of these are on, in one sentence. Only what PostgreSQL said counts. */
export function countSentence(extensions: readonly Extension[], answer: Extensions): string {
  const on = extensions.filter((extension) => extension.databases.length > 0).length;
  const many = `${on} ${on === 1 ? "is" : "are"} on in`;
  if (unaskedIn(answer) > 0) {
    return on === 0 ? "None is on in a database that answered." : `${many} the databases that answered.`;
  }
  if (answer.databasesCut) {
    return `${on === 0 ? "None is on in" : many} the first ${countOf(answer.databases.length, "database")}.`;
  }
  return on === 0 ? "None is on in a database yet." : `${many} your databases.`;
}

/**
 * How something ended that was started in the row of its extension, and what comes next there. `choices` is how many
 * databases stand below it.
 */
export function rowResult({ action, extension, database }: Pick<CareRun, "action" | "extension" | "database">, choices: number): string {
  const name = extensionName(extension ?? "");
  // A list of one leaves nothing to choose.
  const next = choices === 0 ? "" : choices === 1 ? " It can be turned on now." : " Choose the databases.";
  const where = ` in ${displayText(database ?? "")}.`;
  switch (action) {
    case "extension-install":
      return `${name} is installed.${next}`;
    case "extension-load":
      return `PostgreSQL was restarted and has loaded ${name}.${next}`;
    case "extension-off":
      return `${name} is off${where}`;
    default:
      return `${name} is on${where}`;
  }
}
