import type { SectionId } from "./nav";

export type PageId = Exclude<SectionId, "postgres-create">;

// Paths name pages only. Database, key and user names and searches never enter
// the URL, so they cannot leak through history, bookmarks or proxy logs.
const PAGE_PATHS: Record<PageId, string> = {
  overview: "/",
  postgres: "/postgres",
  "postgres-activity": "/postgres/activity",
  "postgres-security": "/postgres/security",
  "postgres-extensions": "/postgres/extensions",
  pgadmin: "/postgres/pgadmin",
  "redis-keys": "/redis/keys",
  redis: "/redis",
  "redis-presets": "/redis/presets",
  "redis-insight": "/redis/insight",
  audit: "/audit",
  stats: "/stats",
  backups: "/backups",
  updates: "/updates",
  domain: "/domain",
  logs: "/logs",
  terminal: "/terminal",
  "api-keys": "/api-keys",
  "api-reference": "/api-keys/reference",
  settings: "/settings",
  docs: "/docs",
};

export function pagePath(page: PageId): string {
  return PAGE_PATHS[page];
}

/** A page that had another name before, so that old links still lead to it. */
const OLD_PATHS: Partial<Record<string, PageId>> = { "/system": "backups" };

/** Unknown paths open Overview. */
export function pageFromPath(pathname: string): PageId {
  const path = pathname.replace(/\/+$/, "") || "/";
  const match = (Object.keys(PAGE_PATHS) as PageId[]).find((page) => PAGE_PATHS[page] === path);
  return match ?? OLD_PATHS[path] ?? "overview";
}
