import type { SectionId } from "./nav";

export type PageId = Exclude<SectionId, "postgres-create">;

// Paths name pages only. Database, key and user names and searches never enter
// the URL, so they cannot leak through history, bookmarks or proxy logs.
const PAGE_PATHS: Record<PageId, string> = {
  overview: "/",
  postgres: "/postgres",
  "postgres-security": "/postgres/security",
  pgadmin: "/postgres/pgadmin",
  "redis-keys": "/redis/keys",
  redis: "/redis",
  "redis-presets": "/redis/presets",
  "redis-insight": "/redis/insight",
  audit: "/audit",
  stats: "/stats",
  system: "/system",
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

/** Unknown paths open Overview. */
export function pageFromPath(pathname: string): PageId {
  const path = pathname.replace(/\/+$/, "") || "/";
  const match = (Object.keys(PAGE_PATHS) as PageId[]).find((page) => PAGE_PATHS[page] === path);
  return match ?? "overview";
}
