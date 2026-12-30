/**
 * Authenticated shell viewport and responsive behavior tests.
 *
 * These tests verify the shell chrome (sidebar, icon rail, mobile drawer,
 * topbar, search, owner menu) at all documented viewports from
 * UI_DESIGN_SYSTEM.md §4/§8 without requiring a real Go backend.
 */
import type { Locator, Page } from "@playwright/test";
import { CSRF_CANARY, linesOf, test, expect } from "./e2e-fixtures";
import { statusWith } from "./alerts-data";
import { backup, calmBackups } from "./backups-data";
import { calmHistory, calmStats } from "./server-data";

// ---------------------------------------------------------------------------
// Documented review viewports (UI_DESIGN_SYSTEM.md §8)
// ---------------------------------------------------------------------------

/** Everything the menu shows, from top to bottom. */
const pages = [
  "Overview",
  "Databases",
  "Activity",
  "Security overview",
  "Extensions",
  "pgAdmin",
  "Keys",
  "ACL users",
  "Permission presets",
  "Redis Insight",
  "Live stats",
  "Backup and restore",
  "Updates and clean-up",
  "Logs",
  "Audit",
  "Terminal",
  "Domain & Network",
  "API and MCP",
  "Settings",
  "Documentation",
];

/** How far two colours of the browser, written as rgb(), are apart. */
function contrast(one: string, other: string): number {
  const light = (color: string) => {
    const [r, g, b] = color
      .match(/[\d.]+/g)!
      .map((part) => Number(part) / 255)
      .map((part) => (part <= 0.04045 ? part / 12.92 : ((part + 0.055) / 1.055) ** 2.4));
    return 0.2126 * r + 0.7152 * g + 0.0722 * b + 0.05;
  };
  const [low, high] = [light(one), light(other)].sort((a, b) => a - b);
  return high / low;
}

const viewports = [
  { name: "320x800", width: 320, height: 800 },
  { name: "360x800", width: 360, height: 800 },
  { name: "768x1024", width: 768, height: 1024 },
  { name: "1280x800", width: 1280, height: 800 },
  { name: "1600x1000", width: 1600, height: 1000 },
] as const;

// ---------------------------------------------------------------------------
// No horizontal overflow at any documented viewport
// ---------------------------------------------------------------------------

test.describe("authenticated shell viewports", () => {
  for (const vp of viewports) {
    test(`shell fits ${vp.name} without horizontal overflow`, async ({ shellPage }) => {
      await shellPage.setViewportSize({ width: vp.width, height: vp.height });
      const overflow = await shellPage.evaluate(() => {
        return document.documentElement.scrollWidth - window.innerWidth;
      });
      expect(overflow).toBeLessThanOrEqual(0);
    });
  }

  test("nothing crosses the edge while the window gets narrower", async ({ shellPage: page }) => {
    // The words beside the health mark become a tooltip. Without an answer they are the longest.
    await page.route("**/api/v1/status**", () => {});
    await page.reload();
    await expect(page.locator(".aggregate-health-copy")).toHaveText("Checking");
    await page.addStyleTag({ content: ".aggregate-health-copy { transition-duration: 20s !important; }" });
    for (const width of [640, 1280, 360, 1280, 1000]) {
      await page.setViewportSize({ width, height: 720 });
      await page.waitForTimeout(100);
      const outside = await page.evaluate(() =>
        document.documentElement.scrollWidth > window.innerWidth
          ? [...document.querySelectorAll("body *")].filter((node) => node.getBoundingClientRect().right > window.innerWidth).map((node) => node.className)
          : [],
      );
      expect(outside, `${width}px`).toEqual([]);
    }
  });

  test("shell fits a 640x400 CSS viewport proxy without horizontal overflow", async ({ shellPage }) => {
    await shellPage.setViewportSize({ width: 640, height: 400 });
    const overflow = await shellPage.evaluate(() => {
      return document.documentElement.scrollWidth - window.innerWidth;
    });
    expect(overflow).toBeLessThanOrEqual(0);
  });
});

// ---------------------------------------------------------------------------
// Responsive navigation modes
// ---------------------------------------------------------------------------

test.describe("responsive navigation", () => {
  test("mobile (360x800): sidebar hidden, drawer opens from hamburger menu", { tag: "@browsers" }, async ({ shellPage }) => {
    await shellPage.setViewportSize({ width: 360, height: 800 });

    // Sidebar should be hidden at mobile widths
    const sidebar = shellPage.locator(".app-sidebar");
    await expect(sidebar).not.toBeVisible();

    // Hamburger menu button should be visible
    const menuButton = shellPage.getByRole("button", { name: "Open menu" });
    await expect(menuButton).toBeVisible();

    // Open the drawer
    await menuButton.click();

    // Drawer dialog should appear with navigation items
    const drawer = shellPage.getByRole("dialog", { name: "Navigation" });
    await expect(drawer).toBeVisible();

    // Navigation inside drawer should have items
    const nav = drawer.getByRole("navigation", { name: "Primary" });
    await expect(nav).toBeVisible();
    const firstItem = nav.getByRole("link", { name: "Overview", exact: true });
    await expect(firstItem).toBeVisible();
    await expect(firstItem).toBeFocused();
    await expect(nav.getByRole("link")).toHaveText(pages);

    // Close menu button should be present
    const closeButton = drawer.getByRole("button", { name: "Close menu" });
    await expect(closeButton).toBeVisible();

    // A list that scrolls is a stop of its own in Firefox, between the two.
    const press = async (keys: string) => {
      await shellPage.keyboard.press(keys);
      if (await nav.evaluate((list) => list === document.activeElement)) {
        await shellPage.keyboard.press(keys);
      }
    };
    await press("Shift+Tab");
    await expect(closeButton).toBeFocused();
    await press("Tab");
    await expect(firstItem).toBeFocused();

    // Close the drawer
    await closeButton.click();
    await expect(drawer).not.toBeVisible();
    await expect(menuButton).toBeFocused();
  });

  test("mobile (360x800): drawer closes on Escape", async ({ shellPage }) => {
    await shellPage.setViewportSize({ width: 360, height: 800 });

    const menuButton = shellPage.getByRole("button", { name: "Open menu" });
    await menuButton.click();

    const drawer = shellPage.getByRole("dialog", { name: "Navigation" });
    await expect(drawer).toBeVisible();

    // Press Escape to close
    await shellPage.keyboard.press("Escape");
    await expect(drawer).not.toBeVisible();
    await expect(menuButton).toBeFocused();
  });

  test("tablet (768x1024): icon rail visible, no full sidebar labels", async ({ shellPage }) => {
    await shellPage.setViewportSize({ width: 768, height: 1024 });

    // Sidebar element should be visible (as icon rail)
    const sidebar = shellPage.locator(".app-sidebar");
    await expect(sidebar).toBeVisible();

    // The sidebar should have the narrow rail width, not the full sidebar
    const width = await sidebar.evaluate((el) => el.getBoundingClientRect().width);
    // var(--rail-width)
    expect(width).toBeLessThanOrEqual(80);
    expect(width).toBeGreaterThanOrEqual(60);

    // The rail shows only the emblem part of the wordmark.
    const brandLogo = shellPage.locator(".app-sidebar .brand-logo");
    await expect(brandLogo).toBeVisible();
    const brandWidth = await brandLogo.evaluate((el) => el.getBoundingClientRect().width);
    expect(brandWidth).toBeLessThanOrEqual(40);
    expect(brandWidth).toBeGreaterThanOrEqual(28);

    // Navigation items should exist and be accessible
    const nav = shellPage.getByRole("navigation", { name: "Primary" });
    await expect(nav).toBeVisible();

    // Hamburger menu should be hidden (CSS display: none for drawer-toggle at >= 768px)
    const menuButton = shellPage.locator(".drawer-toggle");
    await expect(menuButton).not.toBeVisible();
  });

  test("desktop (1280x800): full sidebar with labels visible", async ({ shellPage }) => {
    await shellPage.setViewportSize({ width: 1280, height: 800 });

    // Sidebar should be visible
    const sidebar = shellPage.locator(".app-sidebar");
    await expect(sidebar).toBeVisible();

    // The sidebar should have the desktop width (256px)
    const width = await sidebar.evaluate((el) => el.getBoundingClientRect().width);
    expect(width).toBeGreaterThanOrEqual(240);
    expect(width).toBeLessThanOrEqual(280);

    // Navigation labels should be visible (not sr-only)
    const nav = shellPage.getByRole("navigation", { name: "Primary" });
    await expect(nav).toBeVisible();

    // Nav item labels should be visible at desktop
    await expect(nav.getByRole("link")).toHaveText(pages);
    for (const name of pages) {
      await expect(nav.getByRole("link", { name, exact: true })).toBeVisible();
    }

    // The full wordmark should be visible without a separate text label.
    const brandLogo = shellPage.locator(".app-sidebar .brand-logo");
    await expect(brandLogo).toBeVisible();
    const brandWidth = await brandLogo.evaluate((el) => el.getBoundingClientRect().width);
    expect(brandWidth).toBeGreaterThanOrEqual(104);
    expect(brandWidth).toBeLessThanOrEqual(120);

    // Hamburger menu should be hidden
    const menuButton = shellPage.locator(".drawer-toggle");
    await expect(menuButton).not.toBeVisible();
  });

  test("wide desktop (2560x1000): the sidebar keeps its width and the page keeps its measure", async ({ shellPage }) => {
    await shellPage.setViewportSize({ width: 2560, height: 1000 });

    const sidebar = shellPage.locator(".app-sidebar");
    await expect(sidebar).toBeVisible();

    const width = await sidebar.evaluate((el) => el.getBoundingClientRect().width);
    expect(Math.round(width)).toBe(256);
    const page = await shellPage.locator("main article").evaluate((el) => el.getBoundingClientRect().width);
    expect(page).toBe(1720);
  });

  test("the status stays in the top bar, with its word at every width", async ({ shellPage }) => {
    const topbarHealth = shellPage.locator("header").getByRole("button", { name: "Health: Healthy. Open Overview" });
    const word = topbarHealth.getByText("Healthy");
    await expect(shellPage.locator(".app-sidebar").getByText("Healthy")).toHaveCount(0);

    await shellPage.setViewportSize({ width: 1280, height: 800 });
    await expect(topbarHealth).toBeVisible();
    await expect(word).toBeInViewport({ ratio: 1 });

    // The ground of the sidebar reaches the end of the page, also where the page is longer than the window.
    const ground = await shellPage.locator(".shell-content").evaluate((shell) => ({
      painted: getComputedStyle(shell).backgroundImage.startsWith("linear-gradient"),
      rest: document.documentElement.scrollHeight - shell.getBoundingClientRect().height,
    }));
    expect(ground).toEqual({ painted: true, rest: 0 });

    await shellPage.setViewportSize({ width: 768, height: 1024 });
    await expect(topbarHealth).toBeVisible();
    await expect(word).toBeInViewport({ ratio: 1 });

    await shellPage.setViewportSize({ width: 360, height: 800 });
    await expect(topbarHealth).toBeVisible();
    await expect(word).toBeInViewport({ ratio: 1 });
    await expect(shellPage.locator(".help-button")).not.toBeVisible();
    await expect(shellPage.getByRole("button", { name: "Search" })).toBeVisible();
    await expect(shellPage.getByRole("button", { name: "owner" })).toBeVisible();
  });
});

test("the figures of the services stand below each other and inside the page, also the largest", async ({ shellPage: page }) => {
  const state = ["redgres_state", "postgres_direct", "pgbouncer", "redis", "tool_links"].map((id) => ({ id, state: "ok" }));
  await page.route("**/api/v1/status", (route) => route.fulfill({ json: { components: state, request_id: "0".repeat(32) } }));
  const TB = 1024 ** 4;
  for (const large of [false, true]) {
    const pick = <T>(usual: T, most: T) => (large ? most : usual);
    await page.route("**/api/v1/postgres/status", (route) =>
      route.fulfill({
        json: {
          state: "ok",
          metrics: {
            version: "19.0",
            uptime_seconds: pick(3_600, 86_400 * 2_000),
            connections: pick(23, 10_086),
            max_connections: pick(100, 20_000),
            latency_ms: pick(0.4, 12_845.523),
            cache_hit_percent: 99.42,
          },
          pooled: {
            state: "ok",
            metrics: {
              version: "1.26.2",
              pool_mode: "transaction",
              clients: pick(86, 11_086),
              max_clients: pick(200, 20_000),
              server_connections: pick(11, 11_000),
              waiting_clients: pick(0, 10_000),
              queries_per_second: pick(412, 1_284_412),
              latency_ms: 0.12,
            },
          },
        },
      }),
    );
    await page.route("**/api/v1/redis/status", (route) =>
      route.fulfill({
        json: {
          state: "ok",
          metrics: {
            version: "8.12.2",
            uptime_seconds: 3_600,
            connected_clients: 14,
            used_memory_bytes: pick(2 ** 21, 1.0234 * TB),
            max_memory_bytes: pick(2 ** 30, 1.9234 * TB),
            ops_per_sec: 42,
            db_size: pick(128, 1_234_567_890),
            latency_ms: 0.85,
          },
        },
      }),
    );
    for (const width of [360, 600, 768, 1024, 1050, 1120, 1229, 1280, 1440, 1920]) {
      await page.setViewportSize({ width, height: 900 });
      await page.goto("/");
      await expect(page.locator(".service-facts").last().getByText("8.12.2")).toBeVisible();
      await expect(page.locator(".service-facts .loading-line")).toHaveCount(0);
      const found = await page.evaluate(() => {
        const lists = [...document.querySelectorAll(".service-facts")];
        const edge = document.querySelector(".status-map")!.getBoundingClientRect().right;
        return {
          columns: lists.map((list) => [...new Set([...list.children].map((fact) => Math.round(fact.getBoundingClientRect().left)))].join(" ")),
          outside: lists.flatMap((list) =>
            [...list.querySelectorAll("dt, dd")]
              .filter((text) => {
                const range = document.createRange();
                range.selectNodeContents(text);
                const box = range.getBoundingClientRect();
                return box.right > Math.min(edge, text.parentElement!.getBoundingClientRect().right) + 0.5;
              })
              .map((text) => text.textContent),
          ),
          scrolls: document.documentElement.scrollWidth - innerWidth,
        };
      });
      expect(new Set(found.columns).size, `${width} ${found.columns.join(" | ")}`).toBe(1);
      expect(found.columns[0].split(" ").length, `${width}`).toBeGreaterThanOrEqual(width < 1024 ? 2 : 3);
      expect(found.outside, `${width}`).toEqual([]);
      expect(found.scrolls, `${width}`).toBeLessThanOrEqual(0);
    }
  }
});

test("the word of the health fits beside everything in the bar, and each state has a mark of its own shape", async ({ shellPage: page }) => {
  await page.route("**/api/v1/session", (route) =>
    route.fulfill({ json: { owner: { username: "owner-of-the-whole-console" }, csrf_token: CSRF_CANARY, request_id: "a".repeat(32), tool_links: {} } }),
  );
  const shapes: string[] = [];
  // As many as there can be: every check at once.
  const all = Array.from({ length: 20 }, (_, index) => ({ id: `check_${index}`, level: "look" as const, since: "2026-12-28T12:00:00Z", params: {} }));
  for (const state of ["ok", "unavailable", "counted", "silent", "asked"]) {
    await page.route(/\/api\/v1\/status(\?.*)?$/, (route) => {
      if (state === "asked") {
        return;
      }
      if (state === "counted") {
        return route.fulfill({ json: statusWith(all) });
      }
      return state === "silent"
        ? route.abort("connectionrefused")
        : route.fulfill({
            json: {
              components: ["redgres_state", "postgres_direct", "pgbouncer", "redis", "tool_links"].map((id) =>
                id === "redis" && state !== "ok" ? { id, state, reason: "unreachable" } : { id, state: "ok" },
              ),
              request_id: "a".repeat(32),
            },
          });
    });
    await page.goto("/audit");
    const button = page.getByRole("button", { name: /Open Overview$/ });
    await expect(button).toHaveText(
      { ok: "Healthy", unavailable: "Needs a look", counted: "Needs a look (20)", silent: "No answer", asked: "Checking" }[state]!,
    );
    shapes.push(
      await button.locator(".health-mark").evaluate((mark) => {
        const { borderRadius, transform, backgroundColor } = getComputedStyle(mark);
        return [borderRadius, transform === "none" ? "straight" : "turned", backgroundColor === "rgba(0, 0, 0, 0)" ? "open" : "full"].join(" ");
      }),
    );
    // From wide to narrow, as a window is dragged.
    for (const width of [1280, 1024, 1023, 768, 767, 600, 480, 414, 360, 320]) {
      await page.setViewportSize({ width, height: 700 });
      const bar = await page.evaluate(() => {
        const items = [...document.querySelectorAll<HTMLElement>(".topbar > button, .topbar-end > :not(.visually-hidden)")]
          .map((item) => item.getBoundingClientRect())
          .filter((box) => box.width > 0);
        const word = document.querySelector<HTMLElement>(".aggregate-health-copy")!;
        return {
          page: document.documentElement.scrollWidth - document.documentElement.clientWidth,
          right: Math.max(...items.map((box) => box.right)) - document.documentElement.clientWidth,
          over: Math.max(...items.slice(1).map((box, index) => items[index].right - box.left)),
          cut: word.scrollWidth - word.clientWidth,
        };
      });
      expect(bar.page, `${state} at ${width}px`).toBeLessThanOrEqual(0);
      expect(bar.right, `${state} at ${width}px`).toBeLessThanOrEqual(0);
      expect(bar.over, `${state} at ${width}px`).toBeLessThan(0.01);
      expect(bar.cut, `${state} at ${width}px`).toBeLessThanOrEqual(0);
    }
  }
  expect(new Set(shapes).size, shapes.join(", ")).toBe(4);
});

test("the mark follows what Live stats sees, and is not green when the server is silent", async ({ shellPage: page }) => {
  const server = { redis: true, away: false };
  await page.route("**/api/v1/server/stats**", (route) =>
    server.away
      ? route.abort("connectionrefused")
      : route.fulfill({
          json: { ...calmStats, services: calmStats.services.map((service) => (service.id === "redis" ? { ...service, running: server.redis } : service)) },
        }),
  );
  await page.route("**/api/v1/server/stats/history", (route) => (server.away ? route.abort("connectionrefused") : route.fulfill({ json: calmHistory })));
  const asked: string[] = [];
  await page.route(/\/api\/v1\/status(\?.*)?$/, (route) => {
    asked.push(new URL(route.request().url()).search);
    return server.away
      ? route.abort("connectionrefused")
      : route.fulfill({
          json: {
            components: [
              { id: "redgres_state", state: "ok" },
              { id: "postgres_direct", state: "ok" },
              { id: "pgbouncer", state: "ok" },
              server.redis ? { id: "redis", state: "ok" } : { id: "redis", state: "unavailable", reason: "unreachable" },
              { id: "tool_links", state: "ok" },
            ],
            request_id: "a".repeat(32),
          },
        });
  });
  await page.setViewportSize({ width: 1280, height: 800 });
  await page.goto("/stats");
  const mark = page.locator(".topbar-health");
  await expect(mark).toHaveText("Healthy");
  server.redis = false;
  await expect(page.getByText("Redis is not running.")).toBeVisible();
  await expect(mark).toHaveText("Needs a look");
  server.redis = true;
  await expect(mark).toHaveText("Healthy");
  server.away = true;
  await expect(mark).toHaveText("No answer");
  server.away = false;
  await expect(mark).toHaveText("Healthy", { timeout: 8_000 });
  // Four changes, four questions, and none of them counts as use of the session.
  expect(asked.filter((search) => search === "?live=1").length).toBeLessThanOrEqual(7);
});

// ---------------------------------------------------------------------------
// Topbar and owner menu
// ---------------------------------------------------------------------------

test.describe("topbar", () => {
  test("topbar is sticky, holds search and owner, and keeps the edges of the page", async ({ shellPage }) => {
    await shellPage.setViewportSize({ width: 1280, height: 800 });

    const topbar = shellPage.locator(".topbar");
    await expect(topbar).toBeVisible();
    await expect(topbar).toHaveCSS("position", "sticky");
    await expect(topbar).toHaveCSS("top", "0px");

    // Search button
    const searchButton = shellPage.getByRole("button", { name: "Search" });
    await expect(searchButton).toBeVisible();

    // Owner button
    const ownerButton = shellPage.getByRole("button", { name: "owner" });
    await expect(ownerButton).toBeVisible();

    for (const width of [1280, 1600, 1920]) {
      await shellPage.setViewportSize({ width, height: 900 });
      const title = await shellPage.locator("main h1").boundingBox();
      const search = await searchButton.boundingBox();
      const action = await shellPage.locator("main").getByRole("button", { name: "Refresh" }).boundingBox();
      const arrow = await ownerButton.locator("svg").boundingBox();
      expect(search!.x, `left edge at ${width}px`).toBe(title!.x);
      expect(arrow!.x + arrow!.width, `right edge at ${width}px`).toBe(action!.x + action!.width);
    }
  });

  test("a page opens in a new tab with Ctrl", async ({ shellPage, context }) => {
    await shellPage.setViewportSize({ width: 1280, height: 800 });
    const opened = context.waitForEvent("page");
    await shellPage
      .getByRole("navigation", { name: "Primary" })
      .getByRole("link", { name: "Audit" })
      .click({ modifiers: ["Control"] });
    await expect(await opened).toHaveURL(/\/audit$/);
    await expect(shellPage.locator("main h1")).toHaveText("Overview");
  });

  test("owner menu opens and shows Sign out", async ({ shellPage }) => {
    await shellPage.setViewportSize({ width: 1280, height: 800 });

    const ownerButton = shellPage.getByRole("button", { name: "owner" });
    await ownerButton.click();

    // Owner dropdown menu should appear
    const menu = shellPage.getByRole("menu");
    await expect(menu).toBeVisible();

    // Sign out menu item
    const logoutItem = menu.getByRole("menuitem", { name: "Sign out" });
    await expect(logoutItem).toBeVisible();
    // It can be pressed beside its words as well.
    const width = (one: Locator) => one.evaluate((node) => (node as HTMLElement).offsetWidth);
    expect(await width(logoutItem)).toBe(await width(menu));

    // Close by pressing Escape
    await shellPage.keyboard.press("Escape");
    await expect(menu).not.toBeVisible();
  });

  test("owner button visible at mobile (360x800)", async ({ shellPage }) => {
    await shellPage.setViewportSize({ width: 360, height: 800 });

    const ownerButton = shellPage.getByRole("button", { name: "owner" });
    await expect(ownerButton).toBeVisible();
  });
});

// ---------------------------------------------------------------------------
// Global search
// ---------------------------------------------------------------------------

test.describe("global search", () => {
  test("search opens with Ctrl+K and closes with Escape", async ({ shellPage }) => {
    await shellPage.setViewportSize({ width: 1280, height: 800 });

    // Open search with Ctrl+K
    await shellPage.keyboard.press("Control+k");

    // Search dialog should appear
    const searchDialog = shellPage.getByRole("dialog", { name: "Search" });
    const searchInput = shellPage.locator(".search-input");
    await expect(searchInput).toBeVisible({ timeout: 5_000 });
    await expect(searchInput).toBeFocused();
    await expect(searchDialog.getByRole("status")).toBeAttached();

    // Close with Escape
    await shellPage.keyboard.press("Escape");
    await expect(searchInput).not.toBeVisible();
    await expect(shellPage.getByRole("button", { name: "Search" })).toBeFocused();
  });

  test("search opens with / key", async ({ shellPage }) => {
    await shellPage.setViewportSize({ width: 1280, height: 800 });

    await shellPage.keyboard.press("/");

    const searchInput = shellPage.locator(".search-input");
    await expect(searchInput).toBeVisible({ timeout: 5_000 });
    await expect(searchInput).toBeFocused();

    await searchInput.fill("docs");
    await shellPage.keyboard.press("/");
    await expect(searchInput).toHaveValue("docs/");

    await shellPage.keyboard.press("Escape");
    await expect(searchInput).not.toBeVisible();
  });

  test("search opens from search button", async ({ shellPage }) => {
    await shellPage.setViewportSize({ width: 1280, height: 800 });

    const searchButton = shellPage.getByRole("button", { name: "Search" });
    await searchButton.click();

    const searchInput = shellPage.locator(".search-input");
    await expect(searchInput).toBeVisible({ timeout: 5_000 });

    await shellPage.keyboard.press("Escape");
  });

  test("the names of the groups are readable at every width", async ({ shellPage }) => {
    for (const width of [360, 800, 1280]) {
      await shellPage.setViewportSize({ width, height: 800 });
      await shellPage.keyboard.press("/");
      await shellPage.keyboard.type("audit");
      const name = shellPage.getByRole("dialog", { name: "Search" }).getByText("Navigation", { exact: true });
      const box = await name.boundingBox();
      expect(box!.height, `${width}px`).toBeGreaterThan(14);
      await shellPage.keyboard.press("Escape");
    }
  });

  test("the hint of the search is not cut on a phone", async ({ shellPage }) => {
    await shellPage.setViewportSize({ width: 320, height: 700 });
    await shellPage.getByRole("button", { name: "Search", exact: true }).click();
    const field = shellPage.getByLabel("Search pages, databases, and ACL users");
    await expect(field).toBeFocused();
    const spare = await field.evaluate((node: HTMLInputElement) => {
      const { fontWeight, fontSize, fontFamily } = getComputedStyle(node);
      const pen = document.createElement("canvas").getContext("2d")!;
      pen.font = `${fontWeight} ${fontSize} ${fontFamily}`;
      return node.clientWidth - pen.measureText(node.placeholder).width;
    });
    expect(spare).toBeGreaterThanOrEqual(0);
  });

  test("mobile search opens full-screen", async ({ shellPage }) => {
    await shellPage.setViewportSize({ width: 360, height: 800 });

    const searchButton = shellPage.getByRole("button", { name: "Search" });
    await searchButton.click();

    const searchDialog = shellPage.locator(".search-dialog");
    await expect(searchDialog).toBeVisible({ timeout: 5_000 });

    const bounds = await searchDialog.boundingBox();
    expect(bounds).not.toBeNull();
    expect(bounds?.x).toBe(0);
    expect(bounds?.y).toBe(0);
    expect(bounds?.width).toBe(360);
    expect(bounds?.height).toBe(800);
    await expect(searchDialog).toHaveCSS("border-radius", "0px");

    await shellPage.keyboard.press("Escape");
  });
});

// ---------------------------------------------------------------------------
// Page navigation via sidebar
// ---------------------------------------------------------------------------

test.describe("page navigation", () => {
  test("clicking nav items changes the page context", async ({ shellPage }) => {
    await shellPage.setViewportSize({ width: 1280, height: 800 });

    const nav = shellPage.getByRole("navigation", { name: "Primary" });
    const context = shellPage.getByRole("main").getByRole("heading", { level: 1 });

    // Start on Overview
    await expect(context).toHaveText("Overview");

    // Navigate to Databases
    await nav.getByRole("link", { name: "Databases" }).click();
    await expect(context).toHaveText("Databases");

    // Navigate to Keys
    await nav.getByRole("link", { name: "Keys" }).click();
    await expect(context).toHaveText("Keys");

    // Navigate to ACL users
    await nav.getByRole("link", { name: "ACL users" }).click();
    await expect(context).toHaveText("ACL users");

    // Navigate to Audit
    await nav.getByRole("link", { name: "Audit" }).click();
    await expect(context).toHaveText("Audit");

    // Navigate to the backups. The browser tab has the names of the menu.
    await nav.getByRole("link", { name: "Backup and restore" }).click();
    await expect(shellPage).toHaveTitle("Server \u00b7 Backup and restore \u2014 Redgres");

    // Navigate to the tools
    await nav.getByRole("link", { name: "pgAdmin" }).click();
    await expect(context).toHaveText("pgAdmin");
    await nav.getByRole("link", { name: "Redis Insight" }).click();
    await expect(context).toHaveText("Redis Insight");

    // Navigate to Domain & Network
    await nav.getByRole("link", { name: "Domain & Network" }).click();
    await expect(context).toHaveText("Domain & Network");

    // Navigate to Documentation
    await nav.getByRole("link", { name: "Documentation" }).click();
    await expect(context).toHaveText("Documentation");

    // Navigate back to Overview
    await nav.getByRole("link", { name: "Overview", exact: true }).click();
    await expect(context).toHaveText("Overview");
  });

  test("an engine folds its pages away, and opens when one of them does", async ({ shellPage }) => {
    await shellPage.setViewportSize({ width: 1280, height: 800 });
    const nav = shellPage.getByRole("navigation", { name: "Primary" });
    const redis = nav.getByRole("button", { name: "Redis" });
    const keys = nav.getByRole("link", { name: "Keys" });
    const server = nav.getByRole("button", { name: "Server" });
    await expect(redis).toHaveAttribute("aria-expanded", "true");
    const before = await server.boundingBox();

    await redis.click();
    await expect(redis).toHaveAttribute("aria-expanded", "false");
    await expect(keys).toBeHidden();
    await expect(nav.getByRole("link", { name: "Databases" })).toBeVisible();
    // Four rows of 28px, each with 2px above it.
    await expect.poll(async () => before!.y - (await server.boundingBox())!.y).toBe(120);
    // What is folded away is no stop for the keyboard.
    await redis.press("Tab");
    await expect(server).toBeFocused();

    await shellPage.keyboard.press("/");
    await shellPage.keyboard.type("presets");
    await shellPage.keyboard.press("ArrowDown");
    await shellPage.keyboard.press("Enter");
    await expect(shellPage.locator("main h1")).toHaveText("Permission presets");
    await expect(redis).toHaveAttribute("aria-expanded", "true");
    await expect(nav.getByRole("link", { name: "Permission presets" })).toBeVisible();

    // Folded around the open page, the name of the engine stands for it.
    await redis.click();
    await expect(redis).toHaveAttribute("aria-current", "true");
    await expect(keys).toBeHidden();

    // The rail has no names to fold and shows every page.
    await shellPage.setViewportSize({ width: 900, height: 900 });
    await expect(redis).toBeHidden();
    await expect(keys).toBeInViewport({ ratio: 1 });
    await expect(nav.getByRole("link", { name: "Permission presets" })).toHaveAttribute("aria-current", "page");

    // The drawer starts where the reader is, which is the engine as long as it is folded.
    await shellPage.setViewportSize({ width: 360, height: 800 });
    await shellPage.getByRole("button", { name: "Open menu" }).click();
    const drawer = shellPage.getByRole("dialog", { name: "Navigation" });
    await expect(drawer.getByRole("button", { name: "Redis" })).toBeFocused();
    await expect(drawer.getByRole("link", { name: "Keys" })).toBeHidden();
    await shellPage.keyboard.press("Enter");
    await expect(drawer.getByRole("link", { name: "Keys" })).toBeVisible();
  });

  test("the arrows of the engines and the plus of Databases stand below each other", async ({ shellPage }) => {
    const middle = async (locator: Locator) => {
      const box = await locator.boundingBox();
      return box!.x + box!.width / 2;
    };
    // One height for each height of the rows.
    for (const [width, height] of [
      [1280, 1000],
      [1280, 900],
      [1280, 800],
      [1280, 760],
      [1280, 720],
      [1280, 640],
      [360, 800],
    ]) {
      await shellPage.setViewportSize({ width, height });
      await shellPage.goto("/postgres");
      if (width < 768) {
        await shellPage.getByRole("button", { name: "Open menu" }).click();
      }
      const nav = shellPage.getByRole("navigation", { name: "Primary" });
      const plus = nav.getByRole("button", { name: "Create database" });
      const row = nav.getByRole("link", { name: "Databases" });
      // The drawer slides in first.
      await expect
        .poll(async () => (await middle(plus)) - (await middle(nav.getByRole("button", { name: "Redis" }).locator("svg").last())), `${width}x${height}`)
        .toBe(0);
      const [button, link] = [await plus.boundingBox(), await row.boundingBox()];
      expect(button!.y, `${width}x${height}`).toBeGreaterThanOrEqual(link!.y);
      expect(button!.y + button!.height, `${width}x${height}`).toBeLessThanOrEqual(link!.y + link!.height);
    }
  });

  test("the server folds like the engines, and its name stands for the page inside", async ({ shellPage }) => {
    await shellPage.setViewportSize({ width: 1280, height: 800 });
    await shellPage.goto("/logs");
    const nav = shellPage.getByRole("navigation", { name: "Primary" });
    const server = nav.getByRole("button", { name: "Server" });
    await expect(server).not.toHaveAttribute("aria-current");
    await server.focus();
    await shellPage.keyboard.press("Space");
    await expect(server).toHaveAttribute("aria-expanded", "false");
    await expect(server).toHaveAttribute("aria-current", "true");
    for (const name of pages.slice(10, 17)) {
      await expect(nav.getByRole("link", { name, exact: true })).toBeHidden();
    }
    await expect(shellPage.locator("main h1")).toHaveText("Logs");
    await shellPage.keyboard.press("Enter");
    await expect(nav.getByRole("link", { name: "Logs" })).toHaveAttribute("aria-current", "page");
    await shellPage.keyboard.press("Tab");
    await expect(nav.getByRole("link", { name: "Live stats" })).toBeFocused();

    // Nothing about it is remembered.
    await server.click();
    await expect(nav.getByRole("link", { name: "Logs" })).toBeHidden();
    await shellPage.reload();
    await expect(nav.getByRole("link", { name: "Logs" })).toBeVisible();
  });

  const overflowing = (page: Page) => page.locator(".app-sidebar .app-nav").evaluate((nav) => nav.scrollHeight - nav.clientHeight);

  test("the whole menu stands in the window, every row on one line", async ({ shellPage }) => {
    const nav = shellPage.getByRole("navigation", { name: "Primary" });
    for (const [width, height, row] of [
      [1600, 1000, 34],
      [1440, 900, 30],
      [1280, 800, 28],
      [1280, 760, 26],
      [1280, 720, 24],
      [1280, 640, 22],
    ]) {
      await shellPage.setViewportSize({ width, height });
      expect(await overflowing(shellPage), `${width}x${height}`).toBe(0);
      const rows = await nav.locator("a, .nav-tree-name").evaluateAll((all) => all.map((one) => (one as HTMLElement).offsetHeight));
      expect(new Set(rows), `${width}x${height}`).toEqual(new Set([row]));
      expect(rows).toHaveLength(23);
    }
    // The name of the open page is bold, and the longest one still fits.
    await nav.getByRole("link", { name: "Updates and clean-up" }).click();
    await expect(nav.getByRole("link", { name: "Updates and clean-up" })).toHaveCSS("height", "22px");
  });

  /** Where the rows of the menu stand in the window. */
  const rowsOf = (page: Page, menu: string) =>
    page.locator(`${menu} .app-nav`).evaluate((nav) => {
      const rows = [...nav.querySelectorAll<HTMLElement>("a, .nav-tree-name")].filter((row) => row.offsetHeight > 0).map((row) => row.getBoundingClientRect());
      const own = [...nav.querySelectorAll<HTMLElement>(".nav-group:not(.nav-tree) a")].map((row) => row.getBoundingClientRect());
      return {
        first: rows[0].top,
        below: window.innerHeight - rows.at(-1)!.bottom,
        beside: rows[0].left,
        // Between the end of the last tree and the pages that end the menu, and between those.
        room: own[1].top - rows[rows.length - 4].bottom,
        close: own[2].top - own[1].bottom,
      };
    });

  test("the menu begins at the top and ends at the lower edge of every window", async ({ shellPage }) => {
    for (const [width, height] of [
      // The lowest window of every step, where nothing is to spare, and the highest one before it.
      [1280, 638],
      [1280, 645],
      [1280, 646],
      [1280, 691],
      [1280, 692],
      [1280, 745],
      [1280, 746],
      [1280, 791],
      [1280, 792],
      [1280, 800],
      [1280, 807],
      [1280, 808],
      [1024, 768],
      [1280, 861],
      [1280, 862],
      [1280, 953],
      [1280, 954],
      [1600, 1000],
      [1920, 1080],
      [2560, 1440],
      [900, 756],
      [900, 784],
      [900, 800],
      [900, 834],
      [900, 918],
      [768, 1023],
      [768, 1024],
      [768, 1067],
      [768, 1068],
      [768, 1099],
      [768, 1100],
      [820, 1180],
    ]) {
      await shellPage.setViewportSize({ width, height });
      const at = await rowsOf(shellPage, ".app-sidebar");
      const size = `${width}x${height}`;
      expect(await overflowing(shellPage), size).toBe(0);
      expect(at.first, size).toBe(68);
      // As far from the lower edge as from the left one.
      expect(at.below, size).toBeCloseTo(12, 1);
      expect(at.beside, size).toBe(12);
      // On a tablet of 768x1024 the squares touch, so that all of them fit.
      expect(at.close, size).toBe(width < 1024 && height >= 1024 && height < 1068 ? 0 : 2);
      expect(at.room, size).toBeGreaterThanOrEqual(4);
    }
  });

  test("a tree opens into the free room, and the end of the menu stands still", async ({ shellPage }) => {
    await shellPage.setViewportSize({ width: 1600, height: 1000 });
    const nav = shellPage.getByRole("navigation", { name: "Primary" });
    for (const name of ["Server", "Redis"]) {
      for (const open of ["false", "true"]) {
        const button = nav.getByRole("button", { name });
        const seen = await button.evaluate(async (tree) => {
          const nav = tree.closest(".app-nav")!;
          const last = [...nav.querySelectorAll("a")].at(-1)!;
          const first = nav.querySelector("a")!;
          const pages = tree.parentElement!.querySelector(".nav-tree-pages")!;
          const ends = [last.getBoundingClientRect().bottom];
          const starts = [first.getBoundingClientRect().top];
          const heights = [pages.getBoundingClientRect().height];
          (tree as HTMLElement).click();
          await new Promise((done) => setTimeout(done));
          const steady = pages.getAnimations().some((one) => one instanceof CSSTransition && one.transitionProperty === "grid-template-rows");
          for (const start = performance.now(); performance.now() - start < 400;) {
            await new Promise(requestAnimationFrame);
            ends.push(last.getBoundingClientRect().bottom);
            starts.push(first.getBoundingClientRect().top);
            heights.push(pages.getBoundingClientRect().height);
          }
          const span = (all: number[]) => Math.max(...all) - Math.min(...all);
          return { end: span(ends), start: span(starts), moved: span(heights), steady };
        });
        await expect(button).toHaveAttribute("aria-expanded", open);
        expect(seen.end, `${name} ${open}`).toBeLessThan(0.1);
        expect(seen.start, `${name} ${open}`).toBe(0);
        // It moves and does not jump. How many frames of that are drawn depends on the computer.
        expect(seen.moved, `${name} ${open}`).toBeGreaterThan(100);
        expect(seen.steady, `${name} ${open}`).toBe(true);
      }
    }
  });

  test("nothing stands behind the camera of a phone that lies on its side", async ({ shellPage, browserName }) => {
    test.skip(browserName !== "chromium", "only Chromium can play a phone with a notch");
    // The second is an iPhone with larger text: as narrow as that, the menu is a drawer.
    const [wide, narrow] = [
      { width: 852, height: 393 },
      { width: 693, height: 320 },
    ];
    await shellPage.setViewportSize(wide);
    const phone = await shellPage.context().newCDPSession(shellPage);
    await phone.send("Emulation.setSafeAreaInsetsOverride", { insets: { left: 59, right: 59 } });
    await shellPage.goto("/settings");
    await expect(shellPage.getByRole("button", { name: "Open access" })).toBeVisible();
    const outside = () =>
      shellPage.evaluate(() =>
        [...document.querySelectorAll<HTMLElement>("body :is(a, button, h1, h2, p)")]
          .filter((item) => item.checkVisibility({ visibilityProperty: true }) && !item.matches(".visually-hidden, .skip-link"))
          .map((item) => ({ name: item.textContent, box: item.getBoundingClientRect() }))
          .filter(({ box }) => box.width > 0 && (box.left < 59 || box.right > window.innerWidth - 59))
          .map(({ name }) => name),
      );
    expect(await outside()).toEqual([]);
    expect(await shellPage.evaluate(() => document.documentElement.scrollWidth - window.innerWidth)).toBeLessThanOrEqual(0);
    await shellPage.getByRole("button", { name: "Open access" }).click();
    await expect(shellPage.getByRole("dialog")).toBeVisible();
    expect(await outside()).toEqual([]);

    await shellPage.setViewportSize(narrow);
    await shellPage.goto("/");
    await shellPage.getByRole("button", { name: "Open menu" }).click();
    await expect(shellPage.getByRole("dialog", { name: "Navigation" })).toBeVisible();
    await expect.poll(outside).toEqual([]);

    await shellPage.route("**/api/v1/session", (route) => route.fulfill({ status: 401, json: { error: { code: "unauthorized", message: "" } } }));
    for (const size of [narrow, wide]) {
      await shellPage.setViewportSize(size);
      await shellPage.goto("/");
      await expect(shellPage.getByRole("button", { name: "Sign in" })).toBeVisible();
      expect(await outside()).toEqual([]);
    }
  });

  test("the drawer ends at the lower edge of a high window", async ({ shellPage }) => {
    await shellPage.setViewportSize({ width: 414, height: 1300 });
    await shellPage.getByRole("button", { name: "Open menu" }).click();
    await expect.poll(async () => (await rowsOf(shellPage, ".nav-drawer")).beside).toBe(12);
    const at = await rowsOf(shellPage, ".nav-drawer");
    expect(at.below).toBeCloseTo(12, 1);
    expect(at.room).toBeGreaterThan(100);
  });

  test("the row under the mouse is weaker than the open page, in both themes", async ({ shellPage }) => {
    await shellPage.setViewportSize({ width: 1280, height: 800 });
    const nav = shellPage.getByRole("navigation", { name: "Primary" });
    for (const colorScheme of ["light", "dark"] as const) {
      await shellPage.emulateMedia({ colorScheme, reducedMotion: "reduce" });
      const row = nav.getByRole("link", { name: "Keys" });
      await row.hover();
      const [ground, hover, open] = await Promise.all([
        shellPage.evaluate(() => {
          const probe = document.body.appendChild(document.createElement("i"));
          probe.style.color = "var(--canvas)";
          const { color } = getComputedStyle(probe);
          probe.remove();
          return color;
        }),
        row.evaluate((node) => getComputedStyle(node).backgroundColor),
        nav.getByRole("link", { name: "Overview", exact: true }).evaluate((node) => getComputedStyle(node).backgroundColor),
      ]);
      expect(contrast(hover, ground), colorScheme).toBeGreaterThan(1.04);
      expect(contrast(open, ground), colorScheme).toBeGreaterThan(contrast(hover, ground));
    }
  });

  test("a menu that is higher than the window scrolls to its end, and the health stays in view", async ({ shellPage }) => {
    await shellPage.setViewportSize({ width: 1280, height: 560 });
    const nav = shellPage.getByRole("navigation", { name: "Primary" });
    expect(await overflowing(shellPage)).toBeGreaterThan(0);
    const last = nav.getByRole("link", { name: "Documentation" });
    await expect(last).not.toBeInViewport();
    await nav.hover();
    await shellPage.mouse.wheel(0, 600);
    await expect(last).toBeInViewport({ ratio: 1 });
    await expect(shellPage.locator("header").getByRole("button", { name: /^Health: Healthy/ })).toBeInViewport({ ratio: 1 });
    expect(await shellPage.evaluate(() => document.documentElement.scrollWidth - innerWidth)).toBeLessThanOrEqual(0);
  });

  test("the rail shows every page and the mark of every tree", async ({ shellPage }) => {
    const nav = shellPage.getByRole("navigation", { name: "Primary" });
    for (const [width, height, row] of [
      [768, 1024, 44],
      [900, 800, 28],
    ]) {
      await shellPage.setViewportSize({ width, height });
      for (const name of pages) {
        const link = nav.getByRole("link", { name, exact: true });
        await expect(link).toBeInViewport({ ratio: 1 });
        expect((await link.boundingBox())!.height, `${name} at ${width}x${height}`).toBe(row);
      }
      await expect(nav.locator(".nav-tree-mark").filter({ visible: true })).toHaveCount(3);
    }
  });

  test("the ring of a focused row in the menu is drawn in full", async ({ shellPage }) => {
    // The outline reaches 4px past the row. What scrolls or folds cuts off everything beyond its padding.
    for (const [width, height] of [
      [1280, 800],
      [1280, 480],
      [900, 480],
    ]) {
      await shellPage.setViewportSize({ width, height });
      const room = await shellPage.locator(".app-sidebar .app-nav").evaluate((nav) => {
        const box = nav.getBoundingClientRect();
        const rows = [...nav.querySelectorAll<HTMLElement>("a, button")].filter((row) => row.offsetWidth > 0);
        return Math.min(
          ...rows.flatMap((row) => {
            const at = row.getBoundingClientRect();
            return [at.left - box.left, box.left + nav.clientWidth - at.right];
          }),
        );
      });
      expect(room, `${width}x${height}`).toBeGreaterThanOrEqual(4);
    }
  });

  test("every page ends at the same right edge", async ({ shellPage }) => {
    await shellPage.route("**/api/v1/backups", (route) => route.fulfill({ json: calmBackups }));
    for (const width of [1280, 1920]) {
      await shellPage.setViewportSize({ width, height: 1000 });
      for (const [path, line] of [
        ["/audit", ".audit-grid-wrap"],
        ["/settings", ".setting-rows > li"],
        ["/docs", ".docs-group"],
        ["/backups", ".backup-list"],
      ]) {
        await shellPage.goto(path);
        await expect(shellPage.locator(line).first()).toBeVisible();
        const gap = await shellPage
          .locator(line)
          .first()
          .evaluate((node) => {
            const main = node.closest("main")!;
            return main.getBoundingClientRect().right - parseFloat(getComputedStyle(main).paddingRight) - node.getBoundingClientRect().right;
          });
        expect(gap, `${path} at ${width}px`).toBeCloseTo(0, 1);
      }
    }
  });

  test("a tool without an address says so and leads to where it gets one", async ({ shellPage }) => {
    for (const [path, name] of [
      ["/postgres/pgadmin", "pgAdmin"],
      ["/redis/insight", "Redis Insight"],
    ]) {
      await shellPage.setViewportSize({ width: 1280, height: 800 });
      await shellPage.goto(path);
      await expect(shellPage.locator("main h1")).toHaveText(name);
      await expect(shellPage.getByRole("heading", { name: `${name} has no address yet` })).toBeVisible();
      await expect(shellPage.getByRole("button", { name: `Open ${name}` })).toHaveCount(0);
      await shellPage.getByRole("button", { name: "Set up Domain & Network" }).click();
      await expect(shellPage.locator("main h1")).toHaveText("Domain & Network");
    }
  });

  test("a tool with an address opens in a tab of its own, and its page fits every width", async ({ shellPage, context }) => {
    await shellPage.route("**/api/v1/session", (route) =>
      route.fulfill({
        json: {
          owner: { username: "owner" },
          csrf_token: CSRF_CANARY,
          request_id: "a".repeat(32),
          tool_links: { pgadmin: "https://pgadmin.example.com", redisinsight: "https://redis.example.com" },
          expert_tools: { pgadmin_login: true },
        },
      }),
    );
    await shellPage.route("**/api/v1/tools/pgadmin/launch", (route) =>
      route.fulfill({ json: { launch_url: "https://pgadmin.example.com/__redgres/launch?ticket=launch-ticket-canary-32-characters" } }),
    );
    await context.route("https://pgadmin.example.com/**", (route) => route.fulfill({ contentType: "text/html", body: "<title>tool</title>" }));
    for (const path of ["/postgres/pgadmin", "/redis/insight"]) {
      for (const { width, height } of [...viewports, { width: 640, height: 400 }]) {
        await shellPage.setViewportSize({ width, height });
        await shellPage.goto(path);
        await expect(shellPage.getByRole("heading", { name: "Recent activity" })).toBeVisible();
        const overflow = await shellPage.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth);
        expect(overflow, `${path} at ${width}px`).toBeLessThanOrEqual(0);
      }
    }
    await expect(shellPage.getByRole("button", { name: "Reveal login" })).toHaveCount(0);
    await shellPage.goto("/postgres/pgadmin");
    await expect(shellPage.getByRole("button", { name: "Reveal login" })).toBeVisible();
    const opened = context.waitForEvent("page");
    await shellPage.getByRole("button", { name: "Open pgAdmin" }).click();
    await expect(await opened).toHaveTitle("tool");
    await expect(shellPage.locator("main h1")).toHaveText("pgAdmin");
    expect(await shellPage.content()).not.toContain("ticket-canary");
  });

  test("audit rows with missing values never widen the page", async ({ shellPage }) => {
    const events = Array.from({ length: 30 }, (_, id) => ({
      id,
      actor: "",
      action: "postgres.database.duplicate",
      target: "",
      outcome: "rate_limited",
      request_id: "a".repeat(32),
      client_ip: "",
      created_at: "2026-08-25T12:00:00.123456789Z",
    }));
    await shellPage.route("**/api/v1/audit**", (route) => route.fulfill({ json: { events, has_more: false, limit: 50, request_id: "b".repeat(32) } }));
    for (const width of [360, 768, 900, 1024, 1280]) {
      await shellPage.setViewportSize({ width, height: 800 });
      await shellPage.goto("/audit");
      await expect(shellPage.getByText("postgres.database.duplicate").filter({ visible: true }).first()).toBeVisible();
      const overflow = await shellPage.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth);
      expect(overflow, `at ${width}px`).toBeLessThanOrEqual(0);
    }
  });

  test("audit entries of two lines are whole and keep their distance to the lines between them", async ({ shellPage }) => {
    const entries = [
      ["settings.change", "postgres_row_edit", "owner", "198.51.100.4"],
      ["redis.user.create", "checkout", "key claude on the laptop of the owner", "2001:db8:85a3:8d3:1319:8a2e:370:7348"],
      ["postgres.database.create", "customer_portal_reporting_archive_production_europe_west", "owner", "198.51.100.4"],
      ["tools.launch", "pgadmin", "owner", "2001:db8:85a3:8d3:1319:8a2e:370:7348"],
    ];
    const events = entries.map(([action, target, actor, client_ip], id) => ({
      id,
      actor,
      action,
      target,
      outcome: "success",
      request_id: "a".repeat(32),
      client_ip,
      created_at: "2026-08-25T12:00:00Z",
    }));
    await shellPage.route("**/api/v1/audit**", (route) => route.fulfill({ json: { events, has_more: false, limit: 8 } }));
    for (const [width, path] of [
      [768, "/"],
      [1280, "/"],
      [768, "/postgres/pgadmin"],
      [360, "/"],
    ] as const) {
      await shellPage.setViewportSize({ width, height: 1024 });
      await shellPage.goto(path);
      await expect(shellPage.locator(".recent-audit-target").first()).toBeVisible();
      const rows = await shellPage.locator(".recent-audit-item").evaluateAll((items) =>
        items.map((item) => {
          const row = item.getBoundingClientRect();
          const parts = Array.from(item.children).map((part) => {
            const range = document.createRange();
            range.selectNodeContents(part.querySelector(".action-name") ?? part);
            return { box: range.getBoundingClientRect(), cut: part.scrollWidth > part.clientWidth && getComputedStyle(part).overflow !== "visible" };
          });
          return {
            height: row.height,
            above: Math.min(...parts.map((part) => part.box.top)) - row.top,
            below: row.bottom - Math.max(...parts.map((part) => part.box.bottom)),
            cut: parts.some((part) => part.cut),
          };
        }),
      );
      const where = `${path} at ${width}px`;
      expect(
        rows.filter((row) => row.cut),
        where,
      ).toEqual([]);
      expect(Math.min(...rows.map((row) => Math.min(row.above, row.below))), where).toBeGreaterThanOrEqual(7);
      if (width === 768 && path === "/") {
        expect(Math.max(...rows.map((row) => row.height)), where).toBeGreaterThan(50);
      }
    }
  });

  test("a time and its UTC stay on one line", async ({ shellPage }) => {
    await shellPage.route("**/api/v1/backups", (route) =>
      route.fulfill({ json: { ...calmBackups, backups: [backup(1, "2024-08-24T02:15:09Z", { by: "owner", databases: [] })] } }),
    );
    await shellPage.setViewportSize({ width: 768, height: 1024 });
    await shellPage.goto("/backups");
    const first = shellPage.locator(".backup-made h3").first();
    await expect(first).toBeVisible();
    await first.evaluate((heading) => (heading.style.width = "12ch"));
    const lines = await linesOf(first);
    expect(lines).toHaveLength(2);
    expect(lines[1]).toMatch(/02:15\u00A0UTC$/);
  });

  test("reload keeps the page and Back returns to the previous one", async ({ shellPage }) => {
    await shellPage.setViewportSize({ width: 1280, height: 800 });
    const nav = shellPage.getByRole("navigation", { name: "Primary" });
    const context = shellPage.getByRole("main").getByRole("heading", { level: 1 });

    await nav.getByRole("link", { name: "Audit" }).click();
    await expect(shellPage).toHaveURL(/\/audit$/);
    await shellPage.reload();
    await expect(context).toHaveText("Audit");
    await shellPage.goBack();
    await expect(context).toHaveText("Overview");
  });

  test("mobile drawer navigation changes page and closes drawer", async ({ shellPage }) => {
    await shellPage.setViewportSize({ width: 360, height: 800 });

    // Open drawer
    await shellPage.getByRole("button", { name: "Open menu" }).click();
    const drawer = shellPage.getByRole("dialog", { name: "Navigation" });
    await expect(drawer).toBeVisible();

    // Navigate to Databases via drawer
    await drawer.getByRole("link", { name: "Databases" }).click();

    // Drawer should close after navigation
    await expect(drawer).not.toBeVisible();

    // Context should update
    const context = shellPage.getByRole("main").getByRole("heading", { level: 1 });
    await expect(context).toHaveText("Databases");
  });

  test("Overview quick create opens the existing Databases dialog and restores focus", async ({ shellPage }) => {
    await shellPage.setViewportSize({ width: 1280, height: 800 });
    const quickCreate = shellPage.getByRole("region", { name: "Quick create" });
    await quickCreate.getByRole("button", { name: "Create database" }).click();

    const dialog = shellPage.getByRole("dialog", { name: "Create database" });
    await expect(dialog).toBeVisible();
    await expect(shellPage.locator("main h1")).toHaveText("Databases");
    await expect(dialog.getByLabel("Database name")).toBeFocused();

    await dialog.press("Escape");
    await expect(dialog).not.toBeVisible();
    const header = shellPage.getByRole("main").locator(".page-header");
    await expect(header.getByRole("button", { name: "Create database" })).toBeFocused();
  });
});

test.describe("with a finger", () => {
  test.use({ hasTouch: true, isMobile: true });

  test("a press that takes a moment does not mark the words of a button", async ({ shellPage: page }) => {
    await page.goto("/settings");
    await expect(page.getByRole("button", { name: "Change password" })).toBeVisible();
    const marked = await page
      .locator("button, summary")
      .evaluateAll((all) => all.filter((one) => getComputedStyle(one).userSelect !== "none").map((one) => one.textContent));
    expect(marked).toEqual([]);
  });

  test("every row of the menu is high enough", async ({ shellPage }) => {
    for (const [width, height] of [
      [360, 800],
      [768, 1024],
      [1280, 800],
    ]) {
      await shellPage.setViewportSize({ width, height });
      if (width < 768) {
        await shellPage.getByRole("button", { name: "Open menu" }).click();
      }
      const nav = shellPage.getByRole("navigation", { name: "Primary" });
      const rows = await nav
        .locator("a, button")
        .evaluateAll((all) => all.map((one) => (one as HTMLElement).offsetHeight).filter((rowHeight) => rowHeight > 0));
      expect(Math.min(...rows), `${width}x${height}`).toBeGreaterThanOrEqual(44);
      const last = nav.getByRole("link", { name: "Documentation" });
      await last.scrollIntoViewIfNeeded();
      await expect(last).toBeInViewport({ ratio: 1 });
      if (width < 768) {
        await shellPage.keyboard.press("Escape");
        await expect(nav).toBeHidden();
      }
    }
  });
});

// ---------------------------------------------------------------------------
// Secret persistence guard
// ---------------------------------------------------------------------------

test("shell does not persist its session CSRF value in browser storage", async ({ shellPage }) => {
  await shellPage.setViewportSize({ width: 1280, height: 800 });

  // Navigate through several pages to exercise the app
  const nav = shellPage.getByRole("navigation", { name: "Primary" });
  await nav.getByRole("link", { name: "Databases" }).click();
  await nav.getByRole("link", { name: "ACL users" }).click();
  await nav.getByRole("link", { name: "Overview", exact: true }).click();

  // The session response supplies this exact canary to page JavaScript.
  const stored = await shellPage.evaluate(() => {
    const keys = [...Object.keys(localStorage), ...Object.keys(sessionStorage)];
    const values = [...Object.values(localStorage), ...Object.values(sessionStorage)];
    return { keys, values };
  });
  for (const key of stored.keys) {
    expect(key.toLowerCase()).not.toMatch(/password|session|csrf|token|secret/);
  }
  for (const value of stored.values) {
    expect(value).not.toContain(CSRF_CANARY);
  }
});
