/**
 * Shared Playwright fixtures that intercept API routes to provide an
 * authenticated shell without a real Go backend. Every test that imports
 * `test` and `expect` from this file gets a `shellPage` fixture with
 * session/status/audit mocked and the authenticated shell rendered.
 */
import { test as base, expect, type Locator, type Page, type Route } from "@playwright/test";
import { noAlerts } from "./alerts-data";
import { mockActivity } from "./activity-data";
import { noBackups } from "./backups-data";
import { foreignExtensions } from "./extensions-data";
import { calmHistory, calmStats, quietState } from "./server-data";

// ---------------------------------------------------------------------------
// Mock API response payloads
// ---------------------------------------------------------------------------

export const CSRF_CANARY = "c".repeat(64);

const SESSION_BODY = {
  owner: { username: "owner" },
  csrf_token: CSRF_CANARY,
  capabilities: [
    "platform.read",
    "platform.network",
    "platform.settings",
    "platform.terminal",
    "platform.logs",
    "audit.read",
    "postgres.read",
    "postgres.provision",
    "postgres.credentials",
    "postgres.destructive",
    "redis.read",
    "redis.provision",
    "redis.credentials",
    "redis.destructive",
  ],
  tool_links: {},
  request_id: "00000000000000000000000000000001",
};

/** The answer to who is signed in, with something else in it. */
export const sessionWith = (more: object) => ({ ...SESSION_BODY, ...more });

const STATUS_BODY = {
  components: [
    { id: "redgres_state", state: "ok" },
    { id: "postgres_direct", state: "ok" },
    { id: "pgbouncer", state: "not_configured" },
    { id: "redis", state: "ok" },
    { id: "tool_links", state: "not_configured" },
  ],
  findings: [],
  request_id: "00000000000000000000000000000002",
};

const POSTGRES_STATUS_BODY = {
  state: "ok",
  metrics: {
    version: "19.0",
    uptime_seconds: 3600,
    connections: 4,
    max_connections: 100,
    latency_ms: 0.42,
    cache_hit_percent: 99.42,
  },
  pooled: { state: "not_configured" },
  request_id: "00000000000000000000000000000004",
};

const REDIS_STATUS_BODY = {
  state: "ok",
  metrics: {
    version: "8.12.2",
    uptime_seconds: 3600,
    connected_clients: 3,
    used_memory_bytes: 2097152,
    max_memory_bytes: 0,
    ops_per_sec: 42,
    db_size: 128,
    latency_ms: 0.85,
  },
  request_id: "00000000000000000000000000000003",
};

const AUDIT_BODY = {
  events: [
    {
      id: 1,
      actor: "owner",
      action: "owner.login",
      target: "owner",
      outcome: "success",
      request_id: "00000000000000000000000000000004",
      client_ip: "127.0.0.1",
      created_at: "2026-08-25T12:00:00Z",
    },
  ],
  has_more: false,
  limit: 8,
  request_id: "00000000000000000000000000000005",
};

const SEARCH_BODY = {
  groups: [
    {
      id: "postgres_databases",
      label: "PostgreSQL databases",
      service: "postgres",
      status: "ok",
      truncated: false,
      hits: [],
    },
    {
      id: "redis_acl_users",
      label: "Redis ACL users",
      service: "redis",
      status: "ok",
      truncated: false,
      hits: [],
    },
  ],
  limit: 20,
  request_id: "00000000000000000000000000000006",
};

const POSTGRES_DATABASES_BODY = {
  databases: [],
  truncated: false,
  request_id: "00000000000000000000000000000007",
};

const POSTGRES_SECURITY_BODY = {
  summary: {
    database_count: 0,
    public_connect_count: 0,
    active_connection_count: 0,
    connection_group_count: 0,
    missing_password_count: 0,
  },
  databases: [],
  connections: [],
  saved_credential: { status: "ok", reason: "" },
  truncated: false,
  request_id: "00000000000000000000000000000008",
};

const POSTGRES_ACCESS_BODY = {
  access: {
    available: true,
    open: false,
    applying: false,
    asked: "",
    failed: "",
    closed_because: "",
    not_renewed_since: "",
    address: "",
    suggested_address: "203.0.113.7",
    sources: [],
    direct_port: "5432",
    pooled_port: "6432",
    firewall: "on",
    certificate: "self_signed",
    your_address: "198.51.100.4",
  },
  request_id: "00000000000000000000000000000010",
};

const REDIS_USERS_BODY = {
  state: "ok",
  users: [],
  truncated: false,
  request_id: "00000000000000000000000000000009",
};

const REDIS_PRESETS_BODY = {
  presets: [
    { preset: "app", commands: ["del", "eval", "evalsha", "get", "set", "zrevrangebyscore"] },
    { preset: "cache-read-write", commands: ["get", "set", "del"] },
    { preset: "read-only", commands: ["get", "exists"] },
    { preset: "queue-worker", queue_kind: "lists", commands: ["lpush", "rpush"] },
    { preset: "queue-worker", queue_kind: "streams", commands: ["xadd", "xread"] },
    { preset: "queue-worker", queue_kind: "sorted-sets", commands: ["zadd", "zrange"] },
  ],
  request_id: "0000000000000000000000000000000a",
};

const CHANGE_SWITCHES_BODY = {
  switches: [
    "postgres_row_edit",
    "postgres_row_delete",
    "postgres_truncate",
    "postgres_drop",
    "redis_key_edit",
    "redis_key_delete",
  ].map((name) => ({ name, allowed: false, set_by: "console" })),
  request_id: "0000000000000000000000000000000d",
};

const GIB = 1024 ** 3;

const STORAGE_BODY = {
  disk: { total_bytes: 78.2 * GIB, free_bytes: 41.3 * GIB },
  logs: {
    limit_mb: 1024,
    choices_mb: [256, 512, 1024, 2048, 5120],
    used: { system_bytes: 0.41 * GIB, database_bytes: 0.093 * GIB },
  },
  audit: {
    keep_days: 365,
    choices_days: [30, 90, 180, 365],
    max_events: 100000,
    events: 12480,
    oldest_at: "2026-02-03T08:15:00Z",
  },
  request_id: "00000000000000000000000000000010",
};

const REDIS_KEYS_BODY = { keys: [], cursor: "", request_id: "0000000000000000000000000000000e" };

const REDIS_KEY_GROUPS_BODY = {
  prefix: "",
  groups: [],
  single: 0,
  scanned: 0,
  db_size: 0,
  complete: true,
  request_id: "0000000000000000000000000000000f",
};

function jsonRoute(route: Route, method: string, body: unknown) {
  if (route.request().method() !== method) {
    return route.fulfill({
      status: 405,
      contentType: "application/json",
      body: JSON.stringify({ error: { code: "method_not_allowed", message: "Method not allowed" } }),
    });
  }
  return route.fulfill({ status: 200, contentType: "application/json", body: JSON.stringify(body) });
}

// ---------------------------------------------------------------------------
// Route interception helper
// ---------------------------------------------------------------------------

async function interceptShellAPIs(page: Page) {
  // Session — establishes authentication
  await page.route("**/api/v1/session", (route) =>
    jsonRoute(route, "GET", SESSION_BODY),
  );

  // Platform status
  await page.route(/\/api\/v1\/status(\?.*)?$/, (route) =>
    jsonRoute(route, "GET", STATUS_BODY),
  );

  // What PostgreSQL and PgBouncer say about themselves
  await page.route("**/api/v1/postgres/status", (route) =>
    jsonRoute(route, "GET", POSTGRES_STATUS_BODY),
  );

  // Redis status/metrics
  await page.route("**/api/v1/redis/status", (route) =>
    jsonRoute(route, "GET", REDIS_STATUS_BODY),
  );

  // Audit (compact for Overview + paginated)
  await page.route("**/api/v1/audit**", (route) => {
    const requested = new URL(route.request().url()).searchParams.get("limit");
    const limit = requested === null ? 50 : Number(requested);
    return jsonRoute(route, "GET", { ...AUDIT_BODY, limit });
  });

  // Search
  await page.route("**/api/v1/search**", (route) =>
    jsonRoute(route, "GET", SEARCH_BODY),
  );

  // PostgreSQL databases list
  await page.route("**/api/v1/postgres/databases", (route) => jsonRoute(route, "GET", POSTGRES_DATABASES_BODY));

  // PostgreSQL security
  await page.route("**/api/v1/postgres/security", (route) =>
    jsonRoute(route, "GET", POSTGRES_SECURITY_BODY),
  );

  // Access to PostgreSQL from other computers: closed, as on a new install
  await page.route("**/api/v1/postgres/access", (route) => jsonRoute(route, "GET", POSTGRES_ACCESS_BODY));

  await mockActivity(page);

  // Extensions of PostgreSQL: as on an install of the application alone, where the page only shows
  await page.route(/\/api\/v1\/postgres\/extensions(\?.*)?$/, (route) => jsonRoute(route, "GET", foreignExtensions));

  // Redis users
  await page.route("**/api/v1/redis/users**", (route) =>
    jsonRoute(route, "GET", REDIS_USERS_BODY),
  );
  await page.route("**/api/v1/redis/users/*/refused", (route) => jsonRoute(route, "GET", { refused: [] }));
  await page.route("**/api/v1/redis/users/*/keys", (route) =>
    jsonRoute(route, "GET", { prefix: "shop:", keys: 0, bytes: 0, complete: true, databases: [], others: [] }),
  );

  // Redis presets
  await page.route("**/api/v1/redis/presets", (route) =>
    jsonRoute(route, "GET", REDIS_PRESETS_BODY),
  );

  // Redis commands
  await page.route("**/api/v1/redis/commands", (route) =>
    jsonRoute(route, "GET", {
      commands: ["del", "eval", "evalsha", "get", "set", "zrevrangebyscore"],
      groups: [
        { id: "keys", commands: ["del"] },
        { id: "strings", commands: ["get", "set"] },
        { id: "sorted-sets", commands: ["zrevrangebyscore"] },
        { id: "scripts", commands: ["eval", "evalsha"] },
      ],
      request_id: "0000000000000000000000000000000b",
    }),
  );

  // Changes to data: everything turned off, as on a new install
  await page.route("**/api/v1/settings/changes", (route) => jsonRoute(route, "GET", CHANGE_SWITCHES_BODY));

  // Alerts: nobody is told anything, as on a new install
  await page.route("**/api/v1/alerts", (route) => jsonRoute(route, "GET", noAlerts));

  // Backups: none, as on an install of the application alone
  await page.route("**/api/v1/backup", (route) => jsonRoute(route, "GET", { configured: false, overdue: false }));
  await page.route(/\/api\/v1\/backups(\?.*)?$/, (route) => jsonRoute(route, "GET", { ...noBackups, available: false, problem: "app_only", schedule: null }));

  // The second step at sign-in: off, as on a new install
  await page.route("**/api/v1/auth/two-step", (route) => jsonRoute(route, "GET", { on: false, since: null, recovery_codes_left: 0 }));

  // Disk space, logs and audit log
  await page.route("**/api/v1/storage", (route) => jsonRoute(route, "GET", STORAGE_BODY));

  // The server itself: calm, and with nothing to install
  await page.route("**/api/v1/server/stats**", (route) => jsonRoute(route, "GET", calmStats));
  await page.route("**/api/v1/server/stats/history", (route) => jsonRoute(route, "GET", calmHistory));
  await page.route(/\/api\/v1\/server\/care(\?.*)?$/, (route) => jsonRoute(route, "GET", { available: true, state: quietState, run: null }));

  // Redis keys
  await page.route("**/api/v1/redis/keys**", (route) => jsonRoute(route, "GET", REDIS_KEYS_BODY));
  await page.route("**/api/v1/redis/keys/groups**", (route) => jsonRoute(route, "GET", REDIS_KEY_GROUPS_BODY));

  // Logout
  await page.route("**/api/v1/auth/logout", (route) =>
    jsonRoute(route, "POST", { ok: true, request_id: "0000000000000000000000000000000c" }),
  );
}

// ---------------------------------------------------------------------------
// Custom fixture: shellPage
// ---------------------------------------------------------------------------

type ShellFixtures = {
  /** A Page with all shell API routes intercepted and the authenticated shell rendered. */
  shellPage: Page;
};

export const test = base.extend<ShellFixtures>({
  shellPage: async ({ page }, use) => {
    await interceptShellAPIs(page);
    await page.goto("/");
    // Wait for the authenticated shell to appear (owner button proves session 200 worked)
    await expect(page.getByRole("button", { name: "owner" })).toBeVisible({ timeout: 15_000 });
    await use(page);
  },
});

/** What stands above a part of the page and is cut by the lower edge of the top bar, even if by a single pixel. */
export async function cutByTheBar(part: Locator): Promise<string[]> {
  await part.waitFor({ state: "attached" });
  return cutAbove(part, false);
}

/** The same for each of many places, after the page went there as a link does. All in one go: there can be hundreds. */
export function cutWhereLinksLead(targets: Locator): Promise<string[]> {
  return cutAbove(targets, true);
}

function cutAbove(parts: Locator, go: boolean): Promise<string[]> {
  return parts.evaluateAll(
    (nodes, go) =>
      nodes.flatMap((node) => {
        if (go) {
          node.scrollIntoView({ block: "start" });
          // One of the last cannot come up to the bar.
          if (window.scrollY >= document.documentElement.scrollHeight - window.innerHeight - 1) {
            return [];
          }
        }
        const bar = document.querySelector(".topbar")!.getBoundingClientRect().bottom;
        // The places first: they leave a handful of the thousands of elements for the slow questions.
        return Array.from(document.querySelectorAll(".workspace *"), (item) => ({ item, box: item.getBoundingClientRect() }))
          .filter(({ box }) => box.height > 0 && box.top < bar - 0.01 && box.bottom > bar + 0.01)
          .filter(({ item }) => item.compareDocumentPosition(node) === Node.DOCUMENT_POSITION_FOLLOWING)
          .filter(({ item }) => item.checkVisibility({ visibilityProperty: true }) && !item.closest(".visually-hidden, .docs-index"))
          .map(({ item, box }) => `above ${node.id}: ${item.tagName} ${item.className}: ${box.top} to ${box.bottom}, the bar ends at ${bar}`);
      }),
    go,
  );
}

/** The text of an element, cut where the browser goes to the next line. */
export function linesOf(element: Locator): Promise<string[]> {
  return element.evaluate((node) => {
    const lines: string[] = [];
    const texts = document.createTreeWalker(node, NodeFilter.SHOW_TEXT);
    const range = document.createRange();
    let top = Number.NEGATIVE_INFINITY;
    for (let text = texts.nextNode(); text; text = texts.nextNode()) {
      for (let at = 0; at < (text.textContent ?? "").length; at += 1) {
        range.setStart(text, at);
        range.setEnd(text, at + 1);
        const box = range.getBoundingClientRect();
        if (box.width === 0) {
          continue;
        }
        if (Math.abs(box.top - top) > 8) {
          lines.push("");
          top = box.top;
        }
        lines[lines.length - 1] += range.toString();
      }
    }
    return lines;
  });
}

export { expect };

/** What a phone tells when its keyboard comes: this much of the window is left, from here on. The whole window means that it went. */
export async function leaveAboveKeyboard(page: Page, height: number, offsetTop = 0) {
  await page.evaluate(
    ([height, offsetTop]) => {
      const view = window.visualViewport!;
      Object.defineProperties(view, { height: { value: height, configurable: true }, offsetTop: { value: offsetTop, configurable: true } });
      view.dispatchEvent(new Event("resize"));
    },
    [height, offsetTop],
  );
}
export { interceptShellAPIs, STORAGE_BODY };

/**
 * What somebody gets who pastes now. A person needs no permission for that, and only Chromium knows one for a page that
 * reads the clipboard. The field is beside the console, which leaves the focus there and gets it back.
 */
export async function pasted(page: Page): Promise<string> {
  const field = await page.evaluateHandle(() => {
    const area = document.body.appendChild(document.createElement("textarea"));
    const before = document.activeElement as HTMLElement | null;
    area.addEventListener("done", () => {
      area.remove();
      before?.focus({ preventScroll: true });
    });
    area.focus();
    return area;
  });
  // The page may still be at it, so once more when nothing is there.
  await expect(async () => {
    await field.evaluate((area) => {
      area.value = "";
      area.focus();
    });
    await page.keyboard.press("ControlOrMeta+V");
    await expect.poll(() => field.evaluate((area) => area.value), { message: "nothing was pasted", timeout: 500 }).not.toBe("");
  }).toPass({ timeout: 5_000 });
  const text = await field.evaluate((area) => {
    area.dispatchEvent(new Event("done"));
    return area.value;
  });
  return text.replaceAll("\r\n", "\n");
}

export const SETUP_ADDRESS = "http://203.0.113.10:8989";

/** Opens the console on the setup address. The test gets it from the local server; nothing goes to that address. */
export async function openSetupAddress(page: Page, path = "/") {
  const local = new URL(page.url()).origin;
  await page.route(`${SETUP_ADDRESS}/**`, async (route) => {
    const { pathname, search } = new URL(route.request().url());
    if (pathname.startsWith("/api/")) {
      return route.fallback();
    }
    // Sent on with another address it would be a redirect in Firefox and Safari, and no longer this address.
    return route.fulfill({ response: await route.fetch({ url: `${local}${pathname}${search}` }) });
  });
  await page.goto(`${SETUP_ADDRESS}${path}`);
  await expect(page.getByRole("button", { name: "owner" })).toBeVisible({ timeout: 15_000 });
}
