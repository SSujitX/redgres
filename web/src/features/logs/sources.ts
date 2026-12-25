import type { LogSource } from "../../api/logs";

type SourceText = { name: string; about: string };

/** The logs in words, in the order of the list. The server says which of them exist. */
const groups: { title: string; sources: Record<string, SourceText> }[] = [
  {
    title: "Redgres",
    sources: {
      redgres: { name: "Console", about: "This console and its API" },
      backup: { name: "Backups", about: "Backups, their restore tests, and restores" },
      terminal: { name: "Terminal", about: "When a shell was opened, refused or ended" },
      tunnel: { name: "Cloudflare Tunnel", about: "The way from Cloudflare to this server" },
      certificates: { name: "Certificates", about: "Issue and renewal of certificates" },
    },
  },
  {
    title: "PostgreSQL",
    sources: {
      postgres: { name: "Database server", about: "Errors, slow statements, connections and checkpoints" },
      pgbouncer: { name: "PgBouncer", about: "The connection pooler" },
    },
  },
  {
    title: "Redis",
    sources: { redis: { name: "Redis server", about: "Start, saving to disk and warnings" } },
  },
  {
    title: "Tools",
    sources: {
      pgadmin: { name: "pgAdmin", about: "The pgAdmin container" },
      redisinsight: { name: "Redis Insight", about: "The Redis Insight container" },
    },
  },
  {
    title: "Server",
    sources: {
      system: { name: "Everything", about: "All services of this server in one log" },
      kernel: { name: "Kernel", about: "Hardware, memory and disks" },
      "sign-ins": { name: "Sign-ins", about: "SSH, sudo and sessions" },
      firewall: { name: "Firewall", about: "Connections the firewall blocked" },
      packages: { name: "Packages", about: "Installed, updated and removed packages" },
      docker: { name: "Docker", about: "The container engine" },
    },
  },
];

/** Every log by its name, in the order of the list. The documentation explains them under the same names. */
export const logNames: ReadonlyMap<string, string> = new Map(
  groups.flatMap((group) => Object.entries(group.sources).map(([id, source]) => [id, source.name] as const)),
);

export type NamedSource = LogSource & SourceText;
export type SourceGroup = { title: string; sources: NamedSource[] };

/** What can be read, in its groups, and what this server does not have. */
export function arrangeSources(sources: LogSource[]): { groups: SourceGroup[]; missing: NamedSource[] } {
  const byId = new Map(sources.map((source) => [source.id, source]));
  const missing: NamedSource[] = [];
  const known = groups.map((group) => ({
    title: group.title,
    sources: Object.entries(group.sources).flatMap(([id, text]) => {
      const source = byId.get(id);
      byId.delete(id);
      if (source && !source.available) {
        missing.push({ ...source, ...text });
      }
      return source?.available ? [{ ...source, ...text }] : [];
    }),
  }));
  // A newer server may know a log that this page has no words for.
  const others = [...byId.values()]
    .filter((source) => source.available)
    .map((source) => ({ ...source, name: source.id, about: source.origin }));
  return {
    groups: [...known, { title: "Other", sources: others }].filter((group) => group.sources.length > 0),
    missing,
  };
}
