import type { Locator, Page, Route } from "@playwright/test";
import { test, expect } from "./e2e-fixtures";
import {
  extensionsAnswer,
  foreignExtensions,
  helperlessExtensions,
  installed,
  mockExtensions,
  onIn,
  packages,
  silentExtensions,
  usedExtensions,
  type ExtensionsBody,
} from "./extensions-data";
import { careRun, mockCare, quietState, running } from "./server-data";

const sizes = [
  { width: 360, height: 800 },
  { width: 640, height: 400 },
  { width: 768, height: 1024 },
  { width: 1280, height: 800 },
  { width: 1600, height: 1000 },
];

const password = "a password only for the server";
const pageWidth = (page: Page) => page.evaluate(() => document.documentElement.scrollWidth);
const edges = (items: Locator) =>
  items.evaluateAll((all) => all.map((item) => item.getBoundingClientRect()).map(({ left, right }) => [Math.round(left), Math.round(right)]));
/** The row of one extension, by the name people know. */
const row = (page: Page, name: string | RegExp) => page.locator(".ext-row").filter({ has: page.getByRole("heading", { level: 3, name }) });

/** Names as long as PostgreSQL allows them, and more databases than fit on a line. */
const long = "customer_relationship_management_and_billing_of_the_year_2026";
const many = ["accounting", "analytics", "bookings", long, "mailing", "shop", "wiki"];

const states: [string, ExtensionsBody, object | null][] = [
  ["used", usedExtensions, null],
  ["nothing on", extensionsAnswer(), null],
  ["never looked", extensionsAnswer({}, { looked_at: null }), null],
  ["foreign", foreignExtensions, null],
  ["no helper", helperlessExtensions, null],
  ["silent", silentExtensions, null],
  [
    "long names",
    extensionsAnswer(
      { vector: installed([long]), pg_trgm: onIn(...many), citext: onIn(long, "shop"), postgis: { why: "update" }, h3: { package: null, why: "sources" } },
      {
        preload: "elsewhere",
        databases: [
          ...many.slice(0, 5).map((name) => ({ name, known: true, others: name === long ? ["timescaledb", "pg_cron", "pgaudit"] : [] })),
          { name: "shop", known: true, others: ["timescaledb"] },
          { name: "wiki", known: false, others: [] },
        ],
        databases_cut: true,
      },
    ),
    null,
  ],
  ["installing", usedExtensions, running({ action: "extension-install", extension: "postgis", step: "downloading", done: 9, total: 76 })],
  ["turning on", usedExtensions, running({ action: "extension-on", extension: "vector", database: long, step: "database" })],
  ["refused", usedExtensions, careRun({ action: "extension-off", extension: "vector", database: "shop", failed: "in_use", ended_at: new Date().toISOString() })],
  ["long ago", usedExtensions, careRun({ action: "extension-on", extension: "vector", database: "shop", ended_at: "2026-12-20T08:00:00Z" })],
];

for (const theme of ["light", "dark"] as const) {
  test(`line up and never scroll sideways, ${theme}`, async ({ shellPage: page }) => {
    test.slow();
    await page.emulateMedia({ colorScheme: theme });
    for (const [name, answer, run] of states) {
      await mockCare(page, quietState, run);
      await mockExtensions(page, answer);
      await page.goto("/postgres/extensions");
      await expect(page.locator("html")).toHaveAttribute("data-theme", theme);
      await expect(page.getByRole("heading", { level: 3 })).toHaveCount(27);
      await expect(page.locator(".ext-page .loading-line")).toHaveCount(0);
      // The databases of one extension, where there is one that has them.
      const opener = page.locator('.ext-act[aria-expanded="false"]').first();
      if ((await opener.count()) > 0) {
        await opener.click();
        await expect(page.locator(".ext-databases, .ext-none")).toHaveCount(1);
      }
      for (const size of sizes) {
        await page.setViewportSize(size);
        const label = `${name} ${size.width}`;
        expect(await pageWidth(page), label).toBeLessThanOrEqual(size.width);
        const [main] = await edges(page.locator(".ext-page"));
        for (const [left, right] of await edges(page.locator(".ext-page").locator(".page-header, .care-head, .service-list, .ext-row, .care-run, .ext-lead, .load-problem"))) {
          expect([left, right], label).toEqual(main);
        }
        // Every name and every sentence begins at the same edge, and every button ends at the other.
        for (const [left] of await edges(page.locator(".ext-row > h3, .ext-for, .ext-state, .ext-others > p"))) {
          expect(left, label).toBe(main[0]);
        }
        for (const [, right] of await edges(page.locator(".ext-row > .ext-act, .ext-databases > li > button, .ext-none > button"))) {
          expect(right, label).toBe(main[1]);
        }
        // Buttons with few letters are as wide as each other, so that they begin on one line too.
        const short = await edges(page.locator(".ext-row > .ext-act").filter({ hasText: /^(Install|Databases)$/ }));
        expect(new Set(short.map(([left]) => left)).size, label).toBeLessThanOrEqual(1);
        const inRow = await edges(page.locator(".ext-databases > li > button"));
        expect(new Set(inRow.map(([left]) => left)).size, label).toBeLessThanOrEqual(1);
        // Nothing is cut off, and no name runs below its button.
        const cut = await page
          .locator(".ext-row > h3, .ext-for, .ext-state, .ext-databases > li > span, .ext-others > p, .care-run-title, .care-run-step")
          .evaluateAll((all) => all.filter((item) => item.scrollWidth > item.clientWidth + 1).map((item) => item.textContent));
        expect(cut, label).toEqual([]);
        const under = await page.locator(".ext-row").evaluateAll((all) =>
          all
            .map((item) => [item.querySelector("h3")!.getBoundingClientRect(), item.querySelector(":scope > .ext-act")?.getBoundingClientRect()] as const)
            .filter(([name, act]) => act && name.right > act.left + 0.5 && name.bottom > act.top && name.top < act.bottom)
            .map(([name]) => name.width),
        );
        expect(under, label).toEqual([]);
      }
    }
  });
}

test("nothing moves when the first answer arrives", async ({ shellPage: page }) => {
  for (const answer of [usedExtensions, extensionsAnswer()]) {
    for (const size of sizes) {
      await page.setViewportSize(size);
      await mockCare(page, quietState);
      await mockExtensions(page, answer);
      let give = () => {};
      const waits = new Promise<void>((resolve) => (give = resolve));
      const held = /\/api\/v1\/(postgres\/extensions|server\/care)(\?.*)?$/;
      const hold = async (route: Route) => {
        await waits;
        await route.fallback();
      };
      await page.route(held, hold);
      await page.goto("/postgres/extensions");
      const places = () =>
        page
          .locator(".ext-page")
          .locator(".page-header, .page-header button, .care-head, .ext-row, .ext-row > h3, .ext-for, .ext-state")
          .evaluateAll((all) =>
            all.map((part) => {
              const { top, left } = part.getBoundingClientRect();
              const row = part.closest(".ext-row")?.querySelector("h3")?.textContent ?? "";
              return `${part.tagName.toLowerCase()}.${part.classList[0] ?? ""} ${row}: ${Math.round(top + window.scrollY)}, ${Math.round(left)}`;
            }),
          );
      await expect(page.getByRole("heading", { level: 3 })).toHaveCount(27);
      await expect(page.locator(".ext-state > .loading-line")).toHaveCount(27);
      await page.evaluate(() => document.fonts.ready);
      // Nothing turns or pulses while the page waits.
      expect(await page.locator(".ext-page *").evaluateAll((all) => all.filter((item) => getComputedStyle(item).animationName !== "none").length)).toBe(0);
      const before = await places();
      expect(before.length).toBeGreaterThan(100);
      give();
      await expect(page.locator(".ext-page .loading-line")).toHaveCount(0);
      await expect(page.locator(".ext-row > .ext-act").first()).toBeVisible();
      await expect(page.locator(".ext-act[aria-disabled]")).toHaveCount(0);
      const after = await places();
      // Only the first that moved is worth a line: everything below it moved with it.
      const moved = after.findIndex((place, index) => place !== before[index]);
      expect(moved < 0 ? "" : `${before[moved]} is now ${after[moved]}`, `${size.width}`).toBe("");
      expect(after.length).toBe(before.length);
      await page.unroute(held, hold);
    }
  }
});

test("install an extension, choose a database and turn it on, with the keyboard, and leave no password behind", async ({ shellPage: page }) => {
  const care = await mockCare(page, quietState);
  const list = await mockExtensions(page, extensionsAnswer());
  await page.goto("/postgres/extensions");
  await expect(page.locator(".page-header")).toContainText("None is on in a database yet.");
  const install = page.getByRole("button", { name: "Install pgvector" });
  await install.focus();
  await page.keyboard.press("Enter");
  const dialog = page.getByRole("dialog", { name: "Install pgvector?" });
  await expect(dialog).toContainText("Downloads 1 package (312\u00a0KB) from the package sources of this server and installs it. PostgreSQL keeps running.");
  await expect(dialog.getByLabel("Your Redgres password")).toBeFocused();
  await page.keyboard.press("Escape");
  await expect(dialog).toHaveCount(0);
  await expect(install).toBeFocused();

  await page.keyboard.press("Enter");
  care.refuse = { status: 403, json: { error: { code: "reauth_required", message: "Owner password is incorrect" } } };
  await page.keyboard.type("wrong");
  await page.keyboard.press("Enter");
  await expect(dialog.getByRole("alert")).toHaveText("Your Redgres password is incorrect.");
  await expect(dialog.getByLabel("Your Redgres password")).toBeFocused();
  await expect(dialog.getByLabel("Your Redgres password")).toHaveValue("");
  care.refuse = null;
  await page.keyboard.type(password);
  await page.keyboard.press("Enter");
  await expect(dialog).toHaveCount(0);
  expect(care.sent.at(-1)).toEqual({ action: "extension-install", body: { extension: "vector", plan: packages.vector.plan, owner_password: password } });

  // What happens is told at the top, and reading goes on there.
  const now = page.getByRole("region", { name: "What the server does now" });
  await expect(now).toBeInViewport();
  await expect(now).toContainText("Installing pgvector");
  await expect(page.locator(".ext-page")).toBeFocused();
  await expect(page.getByRole("button", { name: "Install PostGIS" })).toHaveAttribute("aria-disabled", "true");
  care.care.run = running({ action: "extension-install", extension: "vector", step: "downloading", done: 1, total: 2 });
  await expect(now.getByRole("progressbar", { name: "Packages" })).toHaveAttribute("aria-valuetext", "Downloaded 1 of 1");
  await expect(now).toContainText("Loading the packages.");
  // The bar ends where the panel's words end.
  const [bar] = await edges(now.getByRole("progressbar"));
  const [words] = await edges(now.locator(".care-run-title"));
  expect(bar[1]).toBe(words[1]);

  list.answer = extensionsAnswer({ vector: installed() });
  care.care.run = careRun({ action: "extension-install", extension: "vector", ended_at: new Date().toISOString() });
  await expect(page.getByRole("region", { name: "Last action" })).toContainText("pgvector is installed. Choose Databases in its row on the page Extensions to turn it on.");
  await expect(row(page, /^pgvector/).locator(".ext-state")).toHaveText("Not on in a database.");
  // The page asked for the new list by itself, without keeping the session alive.
  expect(list.asked.at(-1)).toBe("extensions?live=1");

  const databases = page.getByRole("button", { name: "Databases of pgvector" });
  await databases.focus();
  await page.keyboard.press("Enter");
  await expect(databases).toHaveAttribute("aria-expanded", "true");
  const choice = page.getByRole("list", { name: "Databases of pgvector" });
  await expect(choice.getByRole("listitem")).toHaveText(["blogoffTurn on", "shopoffTurn on"]);
  await expect(page.getByRole("dialog")).toHaveCount(0);
  // The next stop of the keyboard is the first database.
  await page.keyboard.press("Tab");
  await expect(page.getByRole("button", { name: "Turn on pgvector in blog" })).toBeFocused();
  await page.keyboard.press("Enter");
  const turnOn = page.getByRole("dialog", { name: "Turn on pgvector in blog?" });
  await expect(turnOn).toContainText("Adds its types and functions to the database blog. Nothing that is there changes.");
  await page.keyboard.type(password);
  await page.keyboard.press("Enter");
  await expect(turnOn).toHaveCount(0);
  expect(care.sent.at(-1)).toEqual({ action: "extension-on", body: { extension: "vector", database: "blog", owner_password: password } });
  await expect(page.getByRole("region", { name: "What the server does now" })).toContainText("Turning on pgvector in blog");

  list.answer = extensionsAnswer({ vector: installed(["blog"]) });
  care.care.run = careRun({ action: "extension-on", extension: "vector", database: "blog", ended_at: new Date().toISOString() });
  await expect(page.getByRole("region", { name: "Last action" })).toContainText("pgvector is on in blog.");
  await expect(row(page, /^pgvector/).locator(".ext-state")).toHaveText("On in blog.");
  await expect(page.locator(".page-header")).toContainText("1 is on in your databases.");
  // The list of the row stayed open and shows the new answer.
  await expect(choice.getByRole("listitem").first()).toHaveText("blogon, version 0.8.1Turn off");

  const kept = await page.evaluate(
    (secret) =>
      document.documentElement.outerHTML.includes(secret) ||
      JSON.stringify({ ...localStorage, ...sessionStorage }).includes(secret) ||
      /vector|blog/.test(JSON.stringify({ ...localStorage, ...sessionStorage })) ||
      location.href.includes(secret),
    password,
  );
  expect(kept).toBe(false);
  expect(page.url()).toMatch(/\/postgres\/extensions$/);
});

test("restart PostgreSQL to load a library only with the box checked, and say when PostgreSQL does not come back", async ({ shellPage: page }) => {
  const care = await mockCare(page, quietState);
  await mockExtensions(page);
  await page.goto("/postgres/extensions");
  const line = row(page, "pg_stat_statements").locator(".ext-state");
  await expect(line).toHaveText("PostgreSQL has to load it when it starts. That takes one restart.");
  await page.getByRole("button", { name: "Restart PostgreSQL to load pg_stat_statements" }).click();
  const dialog = page.getByRole("dialog", { name: "Restart PostgreSQL to load pg_stat_statements?" });
  await expect(dialog).toContainText("All databases are away for some seconds, also through PgBouncer.");
  await dialog.getByLabel("Your Redgres password").fill(password);
  await expect(dialog.getByRole("button", { name: "Restart PostgreSQL" })).toBeDisabled();
  await dialog.getByRole("checkbox", { name: "Restart PostgreSQL and break the open connections" }).check();
  await dialog.getByRole("button", { name: "Restart PostgreSQL" }).click();
  await expect(dialog).toHaveCount(0);
  expect(care.sent.at(-1)).toEqual({ action: "extension-load", body: { extension: "pg_stat_statements", owner_password: password } });

  care.care.run = careRun({ action: "extension-load", extension: "pg_stat_statements", failed: "preload_failed", ended_at: new Date().toISOString() });
  const last = page.getByRole("region", { name: "Last action" });
  await expect(last.getByRole("alert")).toHaveText("Restarting PostgreSQL to load pg_stat_statements did not work");
  await expect(last).toContainText("PostgreSQL did not start with pg_stat_statements, so the setting was taken back. PostgreSQL runs again as before, without it.");
  await last.getByRole("button", { name: "Show the output" }).click();
  await expect(last.getByLabel("Output")).toBeVisible();
  // Everything is as before, so the same button is there again.
  await expect(page.getByRole("button", { name: "Restart PostgreSQL to load pg_stat_statements" })).not.toHaveAttribute("aria-disabled");
});

test("lead to the documentation, to the updates and to a new database", async ({ shellPage: page }) => {
  await mockCare(page, quietState);
  const list = await mockExtensions(page, extensionsAnswer({ postgis: { why: "update" }, h3: { package: null, why: "sources" } }, { databases: [] }));
  await page.goto("/postgres/extensions");
  await page.getByRole("button", { name: "Databases of pg_trgm" }).click();
  await expect(row(page, "pg_trgm")).toContainText("There is no project database yet.");
  await row(page, "pg_trgm").getByRole("button", { name: "Create database" }).click();
  await expect(page.getByRole("dialog", { name: "Create database" })).toBeVisible();
  await page.keyboard.press("Escape");

  await page.goto("/postgres/extensions");
  await expect(row(page, /^PostGIS/).locator(".ext-state")).toHaveText("Its package needs the newest PostgreSQL first.");
  await row(page, /^PostGIS/).getByRole("button", { name: "Open updates" }).click();
  await expect(page.getByRole("heading", { level: 1, name: "Updates and clean-up" })).toBeVisible();

  list.answer = foreignExtensions;
  await page.goto("/postgres/extensions");
  await expect(page.locator(".page-header")).toContainText("This PostgreSQL was not set up by the Redgres installer, so extensions are added by hand.");
  await expect(page.locator(".ext-page").getByRole("button")).toHaveText(["How to do that"]);
});

test.describe("on a phone", () => {
  test.use({ hasTouch: true, viewport: { width: 360, height: 800 } });

  test("have everything within reach, and large enough to press", async ({ shellPage: page }) => {
    await mockCare(page, quietState);
    await mockExtensions(page, extensionsAnswer({ vector: installed(["shop"]), pg_trgm: onIn("blog", "shop"), h3: { package: null, why: "sources" } }));
    await page.goto("/postgres/extensions");
    await expect(page.locator(".ext-page .loading-line")).toHaveCount(0);
    const largeEnough = async (buttons: Locator, atLeast: number) => {
      const all = await buttons.all();
      expect(all.length).toBeGreaterThanOrEqual(atLeast);
      for (const button of all) {
        const box = await button.boundingBox();
        const name = (await button.getAttribute("aria-label")) ?? (await button.textContent()) ?? "";
        expect(box?.height, name).toBeGreaterThanOrEqual(44);
        expect(box?.width, name).toBeGreaterThanOrEqual(44);
      }
    };
    await largeEnough(page.locator(".ext-page :is(.primary-button, .text-button)"), 20);
    await page.getByRole("button", { name: "Databases of pgvector" }).tap();
    await expect(page.getByRole("list", { name: "Databases of pgvector" })).toBeInViewport();
    await largeEnough(page.locator(".ext-databases button"), 2);
    // A link within a sentence is as high as its text, and the finger gets the room around it.
    const reach = await page.locator(".ext-page .doc-link").evaluateAll((all) => all.map((link) => parseFloat(getComputedStyle(link, "::before").height)));
    expect(reach.length).toBeGreaterThan(0);
    expect(reach.every((height) => height >= 44)).toBe(true);
    await page.getByRole("button", { name: "Turn off pgvector in shop" }).tap();
    await expect(page.getByRole("dialog", { name: "Turn off pgvector in shop?" })).toBeInViewport();
    await expect(page.getByRole("dialog")).toContainText("While a column, an index or a view still uses it, PostgreSQL refuses and nothing changes.");
  });
});
