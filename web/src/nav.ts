import { docArticles, lookupDoc, type DocArticle } from "./features/docs/catalog";
import { commandsFor } from "./features/docs/commands";
import { commandPlace, headingPlace } from "./features/docs/places";
import type { ServerSystem } from "./serverSystem";

export type { DocArticle };

export type DocSearchHit = {
  /** The article to open. */
  id: string;
  title: string;
  /** A heading or a command in the article. */
  place?: string;
  /** What the title belongs to: the documentation, an article, or the list of commands. */
  within: string;
};

/** At most this many of each kind, so that pages and databases stay in sight. */
const docHitLimits = { articles: 8, headings: 5, commands: 6 };

export type SectionId =
  | "overview"
  | "postgres"
  | "postgres-create"
  | "postgres-security"
  | "postgres-activity"
  | "postgres-extensions"
  | "redis-keys"
  | "redis"
  | "redis-presets"
  | "audit"
  | "stats"
  | "backups"
  | "updates"
  | "domain"
  | "logs"
  | "terminal"
  | "api-keys"
  | "api-reference"
  | "pgadmin"
  | "redis-insight"
  | "settings"
  | "docs";

export type ServiceId = "postgres" | "redis";

/** The groups of the menu that fold: the two engines, and the server they run on. */
export type TreeId = ServiceId | "server";

export type NavIconId =
  | "overview"
  | "database"
  | "activity"
  | "plus"
  | "shield"
  | "puzzle"
  | "key"
  | "users"
  | "sliders"
  | "audit"
  | "stats"
  | "backup"
  | "updates"
  | "globe"
  | "logs"
  | "terminal"
  | "plugs"
  | "table"
  | "insight"
  | "settings"
  | "docs";

export type NavEntry = {
  id: SectionId;
  label: string;
  group: string;
  service: ServiceId | null;
  icon: NavIconId;
  /** Belongs to the page above it: Search finds it, and the menu shows it only beside that page or not at all. */
  nested: boolean;
  /** What somebody may call it who does not know the name in the menu. Search finds it by the start of any word. */
  also?: string;
};

export const navEntries: NavEntry[] = [
  { id: "overview", label: "Overview", group: "Overview", service: null, icon: "overview", nested: false, also: "health, status, services" },
  { id: "postgres", label: "Databases", group: "PostgreSQL", service: "postgres", icon: "database", nested: false, also: "tables, rows, connection urls" },
  { id: "postgres-create", label: "Create database", group: "PostgreSQL", service: "postgres", icon: "plus", nested: true },
  {
    id: "postgres-activity",
    label: "Activity",
    group: "PostgreSQL",
    service: "postgres",
    icon: "activity",
    nested: false,
    also: "slow, queries, locks, blocked, stuck, waiting, connections, transactions, sessions, cancel, kill, largest tables, size, vacuum, performance",
  },
  { id: "postgres-security", label: "Security overview", group: "PostgreSQL", service: "postgres", icon: "shield", nested: false },
  {
    id: "postgres-extensions",
    label: "Extensions",
    group: "PostgreSQL",
    service: "postgres",
    icon: "puzzle",
    nested: false,
    also: "pgvector, postgis, vector, modules, plugins, add-ons",
  },
  { id: "pgadmin", label: "pgAdmin", group: "PostgreSQL", service: "postgres", icon: "table", nested: false, also: "expert tools, queries, sql" },
  { id: "redis-keys", label: "Keys", group: "Redis", service: "redis", icon: "key", nested: false, also: "values" },
  { id: "redis", label: "ACL users", group: "Redis", service: "redis", icon: "users", nested: false, also: "passwords, permissions" },
  { id: "redis-presets", label: "Permission presets", group: "Redis", service: "redis", icon: "sliders", nested: false },
  { id: "redis-insight", label: "Redis Insight", group: "Redis", service: "redis", icon: "insight", nested: false, also: "expert tools, live commands" },
  {
    id: "stats",
    label: "Live stats",
    group: "Server",
    service: null,
    icon: "stats",
    nested: false,
    also: "cpu, processor, memory, ram, disk space, network, load, processes, uptime, system information, monitor, free up, purge, clear cache",
  },
  {
    id: "backups",
    label: "Backup and restore",
    group: "Server",
    service: null,
    icon: "backup",
    nested: false,
    also: "backups, bring back, undo, recovery, download, upload, import, export, save, copy, copies, s3, sftp, storage, bucket, schedule, automatic, hourly, disaster, move to another server",
  },
  {
    id: "updates",
    label: "Updates and clean-up",
    group: "Server",
    service: null,
    icon: "updates",
    nested: false,
    also: "upgrade, version, packages, ubuntu, apt, dnf, purge, remove unused, free space, restart, reboot",
  },
  { id: "logs", label: "Logs", group: "Server", service: null, icon: "logs", nested: false, also: "errors" },
  { id: "audit", label: "Audit", group: "Server", service: null, icon: "audit", nested: false, also: "history, records" },
  { id: "terminal", label: "Terminal", group: "Server", service: null, icon: "terminal", nested: false, also: "shell, ssh, console, commands" },
  { id: "domain", label: "Domain & Network", group: "Server", service: null, icon: "globe", nested: false, also: "https, certificates, cloudflare" },
  { id: "api-keys", label: "API and MCP", group: "API and MCP", service: null, icon: "plugs", nested: false, also: "new api keys, tokens, assistants, claude" },
  { id: "api-reference", label: "API reference", group: "API and MCP", service: null, icon: "plugs", nested: true },
  {
    id: "settings",
    label: "Settings",
    group: "Settings",
    service: null,
    icon: "settings",
    nested: false,
    also: "switches, changes, remote access from other computers, ip addresses, firewall, log limit, keep audit, change password, sign-in, second step, two-factor, 2fa, code from an app, recovery codes, alerts, notifications, messages, e-mail, telegram, discord, slack, ntfy, webhook, monitoring",
  },
  { id: "docs", label: "Documentation", group: "Documentation", service: null, icon: "docs", nested: false },
];

/** A part of the Settings page. Others lead straight to it. */
export type SettingsPart = "postgres" | "redis" | "records" | "alerts" | "account";

/** A part of Updates and clean-up. Live stats leads straight to it. */
export type UpdatesPart = "clean" | "restart";

/** A page and the part of it to show first. */
export type PagePart = { page: "settings"; part: SettingsPart } | { page: "updates"; part: UpdatesPart };

/** The engine a page belongs to. */
export function serviceOf(section: SectionId): ServiceId | null {
  return navEntries.find((entry) => entry.id === section)?.service ?? null;
}

const trees: Partial<Record<string, TreeId>> = { PostgreSQL: "postgres", Redis: "redis", Server: "server" };

/** The tree of the menu a page hangs on. Overview, Settings and the like stand alone. */
export function treeOf(section: SectionId): TreeId | null {
  const group = navEntries.find((entry) => entry.id === section)?.group ?? "";
  return trees[group] ?? null;
}

export function visibleNavEntries(section: SectionId): NavEntry[] {
  return navEntries.filter((entry) => {
    if (!entry.nested) {
      return true;
    }
    return entry.service !== null && entry.service === serviceOf(section);
  });
}

export function filterNav(query: string): NavEntry[] {
  const q = query.trim().toLowerCase();
  if (q.length < 1) {
    return [];
  }
  const named = navEntries.filter((entry) => entry.label.toLowerCase().includes(q) || entry.group.toLowerCase().includes(q));
  const starts = wordStarts(q);
  const called = navEntries.filter((entry) => entry.also && !named.includes(entry) && starts.every((start) => start.test(entry.also ?? "")));
  return [...named, ...called];
}

/** Finds a text only where a word begins, so that "app" does not find "happens". */
function atWord(text: string): RegExp {
  return new RegExp(`(?:^|[^\\p{L}\\p{N}])${escapeRegExp(text)}`, "iu");
}

/** One test for each word of the query. */
function wordStarts(query: string): RegExp[] {
  return query.trim().split(/\s+/).filter(Boolean).map(atWord);
}

export function filterDocs(query: string, system: ServerSystem = "debian"): DocSearchHit[] {
  const words = query.trim().split(/\s+/).filter(Boolean);
  if (words.length === 0) {
    return [];
  }
  const starts = wordStarts(query);
  const matches = (...texts: string[]) => {
    const text = texts.join("\n");
    return starts.every((start) => start.test(text));
  };
  // A pasted error has more before and behind it than an article can list, and mostly a name in quotes in the middle.
  const pasted = [query, query.replace(/\\?"[^"]*"/g, " ")].map((text) => text.replace(/\s+/g, " "));
  const holds = (error: string) => pasted.some((text) => atWord(error).test(text));
  /** Commands tell capitals apart, and PROJECT_USER in one is not the project somebody looks for. */
  const isTyped = (text: string) => words.every((word) => text.includes(word));
  const byTitle = docArticles.filter((article) => matches(article.title));
  const byKeyword = docArticles.filter((article) => !byTitle.includes(article) && matches(article.title, ...article.keywords));
  const headings = docArticles
    // The page of all commands has the names of the groups, which its commands stand for.
    .filter((article) => article.id !== "commands")
    .flatMap((article) =>
      article.headings
        .filter((heading) => {
          const errors = article.errors?.[heading] ?? [];
          return matches(heading, ...(article.below?.[heading] ?? []), ...errors) || errors.some(holds);
        })
        .map((heading) => ({ id: article.id, title: heading, place: headingPlace(heading), within: article.title })),
    );
  const serverCommands = commandsFor(system);
  const commandTitles = serverCommands.filter((command) => matches(command.title));
  const commandTexts = serverCommands.filter((command) => !commandTitles.includes(command) && isTyped(command.text));
  return [
    ...[...byTitle, ...byKeyword].slice(0, docHitLimits.articles).map((article) => ({ id: article.id, title: article.title, within: "Documentation" })),
    ...headings.slice(0, docHitLimits.headings),
    ...[...commandTitles, ...commandTexts]
      .slice(0, docHitLimits.commands)
      .map((command) => ({ id: "commands", title: command.title, place: commandPlace(command.id), within: "Command" })),
  ];
}

function escapeRegExp(text: string): string {
  return text.replace(/[\\^$.*+?()[\]{}|]/g, "\\$&");
}

export { lookupDoc };

export function sectionTitle(id: SectionId): string {
  return navEntries.find((entry) => entry.id === id)?.label ?? "Overview";
}
