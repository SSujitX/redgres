/**
 * Authenticated shell viewport and responsive behavior tests.
 *
 * These tests verify the shell chrome (sidebar, icon rail, mobile drawer,
 * topbar, search, owner menu) at all documented viewports from
 * UI_DESIGN_SYSTEM.md §4/§8 without requiring a real Go backend.
 */
import type { Locator } from "@playwright/test";
import { CSRF_CANARY, test, expect } from "./e2e-fixtures";

// ---------------------------------------------------------------------------
// Documented review viewports (UI_DESIGN_SYSTEM.md §8)
// ---------------------------------------------------------------------------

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
  test("mobile (360x800): sidebar hidden, drawer opens from hamburger menu", async ({ shellPage }) => {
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
    await expect(nav.getByRole("link", { name: "Databases" })).toBeVisible();
    await expect(nav.getByRole("link", { name: "Keys" })).toBeVisible();
    await expect(nav.getByRole("link", { name: "ACL users" })).toBeVisible();
    await expect(nav.getByRole("link", { name: "Audit" })).toBeVisible();
    await expect(nav.getByRole("link", { name: "System" })).toBeVisible();
    await expect(nav.getByRole("link", { name: "Domain & Network" })).toBeVisible();
    await expect(nav.getByRole("link", { name: "Documentation" })).toBeVisible();

    // Close menu button should be present
    const closeButton = drawer.getByRole("button", { name: "Close menu" });
    await expect(closeButton).toBeVisible();

    await firstItem.press("Shift+Tab");
    await expect(closeButton).toBeFocused();
    await closeButton.press("Tab");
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

    // The sidebar should have the desktop width (248px)
    const width = await sidebar.evaluate((el) => el.getBoundingClientRect().width);
    expect(width).toBeGreaterThanOrEqual(240);
    expect(width).toBeLessThanOrEqual(280);

    // Navigation labels should be visible (not sr-only)
    const nav = shellPage.getByRole("navigation", { name: "Primary" });
    await expect(nav).toBeVisible();

    // Nav item labels should be visible at desktop
    await expect(nav.getByRole("link", { name: "Overview", exact: true })).toBeVisible();
    await expect(nav.getByRole("link", { name: "Databases" })).toBeVisible();
    await expect(nav.getByRole("link", { name: "Keys" })).toBeVisible();
    await expect(nav.getByRole("link", { name: "ACL users" })).toBeVisible();
    await expect(nav.getByRole("link", { name: "Audit" })).toBeVisible();
    await expect(nav.getByRole("link", { name: "System" })).toBeVisible();
    await expect(nav.getByRole("link", { name: "Domain & Network" })).toBeVisible();
    await expect(nav.getByRole("link", { name: "Documentation" })).toBeVisible();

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
    expect(Math.round(width)).toBe(248);
    const page = await shellPage.locator("main article").evaluate((el) => el.getBoundingClientRect().width);
    expect(page).toBe(1720);
  });

  test("aggregate health moves between the desktop footer and responsive topbar", async ({ shellPage }) => {
    const sidebarHealth = shellPage.locator(".app-sidebar").getByLabel("Aggregate health: Healthy");
    const topbarHealth = shellPage.locator(".topbar-health").getByLabel("Aggregate health: Healthy");

    await shellPage.setViewportSize({ width: 1280, height: 800 });
    await expect(sidebarHealth).toBeVisible();
    await expect(topbarHealth).not.toBeVisible();
    const desktopHealthBox = await sidebarHealth.boundingBox();
    expect(desktopHealthBox).not.toBeNull();
    expect(desktopHealthBox?.y).toBeGreaterThanOrEqual(0);
    expect((desktopHealthBox?.y ?? 800) + (desktopHealthBox?.height ?? 1)).toBeLessThanOrEqual(800);

    await shellPage.setViewportSize({ width: 768, height: 1024 });
    await expect(sidebarHealth).not.toBeVisible();
    await expect(topbarHealth).toBeVisible();

    await shellPage.setViewportSize({ width: 360, height: 800 });
    await expect(sidebarHealth).not.toBeVisible();
    await expect(topbarHealth).toBeVisible();
    await expect(topbarHealth).toHaveAttribute("aria-label", "Aggregate health: Healthy");
    await expect(shellPage.locator(".help-button")).not.toBeVisible();
    await expect(shellPage.getByRole("button", { name: "Search" })).toBeVisible();
    await expect(shellPage.getByRole("button", { name: "owner" })).toBeVisible();
  });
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
    await shellPage.getByRole("navigation", { name: "Primary" }).getByRole("link", { name: "Audit" }).click({ modifiers: ["Control"] });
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

    // Navigate to System
    await nav.getByRole("link", { name: "System" }).click();
    await expect(context).toHaveText("System");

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
    const audit = nav.getByRole("link", { name: "Audit" });
    await expect(redis).toHaveAttribute("aria-expanded", "true");
    const before = await audit.boundingBox();

    await redis.click();
    await expect(redis).toHaveAttribute("aria-expanded", "false");
    await expect(keys).toBeHidden();
    await expect(nav.getByRole("link", { name: "Databases" })).toBeVisible();
    // Three rows of 34px, each with 2px above it.
    await expect.poll(async () => before!.y - (await audit.boundingBox())!.y).toBe(108);
    // What is folded away is no stop for the keyboard.
    await redis.press("Tab");
    await expect(audit).toBeFocused();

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
    for (const [width, height] of [[1280, 800], [1280, 700], [360, 800]]) {
      await shellPage.setViewportSize({ width, height });
      await shellPage.goto("/postgres");
      if (width < 768) {
        await shellPage.getByRole("button", { name: "Open menu" }).click();
      }
      const nav = shellPage.getByRole("navigation", { name: "Primary" });
      const plus = nav.getByRole("button", { name: "Create database" });
      const row = nav.getByRole("link", { name: "Databases" });
      // The drawer slides in first.
      await expect.poll(async () => (await middle(plus)) - (await middle(nav.getByRole("button", { name: "Redis" }).locator("svg").last())), `${width}x${height}`).toBe(0);
      const [button, link] = [await plus.boundingBox(), await row.boundingBox()];
      expect(button!.y, `${width}x${height}`).toBeGreaterThanOrEqual(link!.y);
      expect(button!.y + button!.height, `${width}x${height}`).toBeLessThanOrEqual(link!.y + link!.height);
    }
  });

  test("the ring of a focused row in the menu is drawn in full", async ({ shellPage }) => {
    // The outline reaches 4px past the row. What scrolls or folds cuts off everything beyond its padding.
    for (const [width, height] of [[1280, 800], [1280, 480], [900, 480]]) {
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
    await shellPage.route("**/api/v1/audit**", (route) =>
      route.fulfill({ json: { events, has_more: false, limit: 50, request_id: "b".repeat(32) } }),
    );
    for (const width of [360, 768, 900, 1024, 1280]) {
      await shellPage.setViewportSize({ width, height: 800 });
      await shellPage.goto("/audit");
      await expect(shellPage.getByText("postgres.database.duplicate").filter({ visible: true }).first()).toBeVisible();
      const overflow = await shellPage.evaluate(
        () => document.documentElement.scrollWidth - document.documentElement.clientWidth,
      );
      expect(overflow, `at ${width}px`).toBeLessThanOrEqual(0);
    }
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
