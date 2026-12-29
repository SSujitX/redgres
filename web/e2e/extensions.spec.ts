import type { Locator, Page, Route } from "@playwright/test";
import { test, expect } from "./e2e-fixtures";
import {
  extensionsAnswer,
  foreignExtensions,
  helperlessExtensions,
  installed,
  lateExtensions,
  mockExtensions,
  onIn,
  outdatedExtensions,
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
/** Sixty databases, and one of them with a name of 63 characters, which is all that PostgreSQL allows. */
const longest = "z".repeat(63);
const sixty = [...Array.from({ length: 59 }, (_, index) => `project_${String(index + 1).padStart(2, "0")}`), longest];

/** Something else lies over the middle of it, or it is out of sight. */
const covered = (item: Locator) =>
  item.evaluate((one) => {
    const { left, top, width, height } = one.getBoundingClientRect();
    return !one.contains(document.elementFromPoint(left + width / 2, top + height / 2));
  });

const now = (page: Page) => page.getByRole("region", { name: "What the server does now" });
const last = (page: Page) => page.getByRole("region", { name: "Last action" });
const ended = (more: object) => careRun({ ended_at: new Date().toISOString(), ...more });

/** Presses a button of the page and agrees in its dialog, as far as the server takes the request. */
async function start(page: Page, name: string, withKeyboard = false) {
  const opener = page.getByRole("button", { name, exact: true });
  await (withKeyboard ? opener.press("Enter") : opener.click());
  const dialog = page.getByRole("dialog");
  const agree = dialog.getByRole("checkbox");
  if ((await agree.count()) > 0) {
    await (withKeyboard ? agree.press("Space") : agree.check());
  }
  await dialog.getByLabel("Your Redgres password").fill(password);
  await page.keyboard.press("Enter");
  await expect(dialog).toHaveCount(0);
  await expect(now(page)).toBeVisible();
}

/** Where every part of the page stands, from its top, and to which row it belongs. */
const standing = (page: Page) =>
  page
    .locator(".ext-page")
    .locator(
      ".page-header, .page-header button, .care-head, .ext-row > h3, .ext-row > .ext-act, .ext-for, .ext-state, .ext-databases > li, .ext-do > .text-button:last-child",
    )
    .evaluateAll((all) =>
      all.map((part) => {
        const { top, left } = part.getBoundingClientRect();
        const row = part.closest<HTMLElement>("[data-extension]")?.dataset.extension ?? "";
        const database = part.closest<HTMLElement>("[data-database]")?.dataset.database ?? "";
        return {
          part: `${part.tagName.toLowerCase()}.${part.classList[0] ?? ""} ${row} ${database}`,
          database,
          top: Math.round(top + window.scrollY),
          left: Math.round(left),
        };
      }),
    );
type Standing = Awaited<ReturnType<typeof standing>>;

/** How many pixels a button is wider than its words, its mark and its padding need. */
const spare = (buttons: Locator) =>
  buttons.evaluateAll((all) =>
    (all as HTMLElement[]).map((button) => {
      const { width } = button.getBoundingClientRect();
      const { style } = button;
      const was = style.cssText;
      style.cssText = "min-width: 0; width: max-content; justify-self: start";
      const needs = button.getBoundingClientRect().width;
      style.cssText = was;
      return width - needs;
    }),
  );

/** By how much the parts of the page have moved: one entry for each distance, in the order of the page. */
function moves(before: Standing, after: Standing): number[] {
  expect(after.map(({ part }) => part)).toEqual(before.map(({ part }) => part));
  expect(after.map(({ left }) => left)).toEqual(before.map(({ left }) => left));
  return after.map(({ top }, index) => top - before[index].top).filter((by, index, all) => index === 0 || by !== all[index - 1]);
}

/** An update of three databases that worked in one of them. */
const inPart = careRun({
  action: "extension-update",
  extension: "vector",
  version: "1.0.0",
  targets: ["blog", "crm", "shop"],
  refused: [
    { database: "crm", failed: "still_used" },
    { database: "shop", failed: "database_busy" },
  ],
  failed: "some_databases",
  done: 3,
  total: 3,
});

type State = [string, ExtensionsBody, object | null];
const quiet: State[] = [
  ["used", usedExtensions, null],
  ["nothing on", extensionsAnswer(), null],
  ["no database", extensionsAnswer({}, { databases: [] }), null],
  ["another version", outdatedExtensions, null],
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
  [
    "late, long names",
    extensionsAnswer(
      {
        vector: installed([{ name: long, version: "0.7.4" }]),
        citext: onIn(...many.map((name) => ({ name, version: "1.4" }))),
        h3: { ...installed(["shop"]), update: { version: "4.3.0-1.pgdg24.04+1", held: false } },
      },
      { databases: many },
    ),
    null,
  ],
];
const runs: State[] = [
  ["installing", usedExtensions, running({ action: "extension-install", extension: "postgis", step: "downloading", done: 9, total: 76 })],
  ["turning on", usedExtensions, running({ action: "extension-on", extension: "vector", database: long, step: "database" })],
  [
    "refused",
    usedExtensions,
    careRun({ action: "extension-off", extension: "vector", database: "shop", failed: "in_use", ended_at: new Date().toISOString() }),
  ],
  [
    "updating",
    lateExtensions,
    running({ action: "extension-update", extension: "vector", version: "1.0.0", targets: ["blog", "crm", "shop"], step: "database", done: 1, total: 3 }),
  ],
  ["updated in part", lateExtensions, { ...inPart, ended_at: new Date().toISOString() }],
  [
    "updated in part, long names",
    lateExtensions,
    {
      ...inPart,
      targets: many,
      refused: many.map((database) => ({ database, failed: "still_used" })),
      done: many.length,
      total: many.length,
      ended_at: new Date().toISOString(),
    },
  ],
  ["long ago", usedExtensions, careRun({ action: "extension-on", extension: "vector", database: "shop", ended_at: "2026-12-20T08:00:00Z" })],
];

for (const [theme, when, states] of [
  ["light", "with nothing to do", quiet],
  ["light", "around a run", runs],
  ["dark", "with nothing to do", quiet],
  ["dark", "around a run", runs],
] as const) {
  test(`line up and never scroll sideways ${when}, ${theme}`, async ({ shellPage: page }) => {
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
        await expect(page.locator(".ext-databases")).toHaveCount(1);
      }
      for (const size of sizes) {
        await page.setViewportSize(size);
        const label = `${name} ${size.width}`;
        expect(await pageWidth(page), label).toBeLessThanOrEqual(size.width);
        const [main] = await edges(page.locator(".ext-page"));
        for (const [left, right] of await edges(
          page.locator(".ext-page").locator(".page-header, .care-head, .service-list, .ext-row, .ext-late, .care-run, .ext-lead, .load-problem"),
        )) {
          expect([left, right], label).toEqual(main);
        }
        // Every name and every sentence begins at the same edge, and every button ends at the other.
        for (const [left] of await edges(page.locator(".ext-row > h3, .ext-for, .ext-state, .ext-others > p"))) {
          expect(left, label).toBe(main[0]);
        }
        for (const [, right] of await edges(page.locator(".ext-row > .ext-act, .ext-do > .text-button:last-child"))) {
          expect(right, label).toBe(main[1]);
        }
        // An update has its button before the other one, or above it on a phone, and never outside of the line.
        for (const [left, right] of await edges(page.locator(".ext-do, .ext-do > .text-button"))) {
          expect(left, label).toBeGreaterThan(main[0]);
          expect(right, label).toBeLessThanOrEqual(main[1]);
        }
        // Buttons with few letters are as wide as each other, so that they begin on one line too.
        const short = await edges(page.locator(".ext-row > .ext-act").filter({ hasText: /^(Install|Databases)$/ }));
        expect(new Set(short.map(([left]) => left)).size, label).toBeLessThanOrEqual(1);
        const inRow = await edges(page.locator(".ext-do > .text-button:last-child"));
        expect(new Set(inRow.map(([left]) => left)).size, label).toBeLessThanOrEqual(1);
        // Letters are a little wider on other computers, and all of this holds there too: nothing just fits.
        for (const room of await spare(
          page.locator(".ext-row > .ext-act, .ext-do > .text-button:last-child").filter({ hasText: /^(Install|Databases|Turn on|Turn off)$/ }),
        )) {
          expect(room, label).toBeGreaterThanOrEqual(8);
        }
        // Nothing is cut off, and no name runs below its button.
        const cut = await page
          .locator(
            ".ext-row > h3, .ext-for, .ext-state, .ext-late > p, .ext-databases > li > span, .ext-others > p, .care-run-title, .care-run-step, .care-refused > li",
          )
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
  for (const answer of [usedExtensions, extensionsAnswer(), extensionsAnswer({}, { databases: [] })]) {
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
          // A link in the sentence is part of it.
          .locator(".page-header, .page-header button:not(.doc-link), .care-head, .ext-row, .ext-row > h3, .ext-for, .ext-state")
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
  await expect(page.locator(".page-header")).toContainText("No extension is on yet.");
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

  // What happens is told in the row. The page has not moved, and the button that was pressed has the focus.
  const vector = row(page, /^pgvector/);
  await expect(vector.getByRole("region", { name: "What the server does now" })).toBeInViewport();
  await expect(now(page)).toContainText("Installing pgvector");
  await expect(install).toBeFocused();
  await expect(install).toHaveAttribute("aria-disabled", "true");
  await expect(page.getByRole("button", { name: "Install PostGIS" })).toHaveAttribute("aria-disabled", "true");
  care.care.run = running({ action: "extension-install", extension: "vector", step: "downloading", done: 1, total: 2 });
  await expect(now(page).getByRole("progressbar", { name: "Packages" })).toHaveAttribute("aria-valuetext", "Downloaded 1 of 1");
  await expect(now(page)).toContainText("Loading the packages.");
  // The bar ends where the panel's words end.
  const [bar] = await edges(now(page).getByRole("progressbar"));
  const [words] = await edges(now(page).locator(".care-run-title"));
  expect(bar[1]).toBe(words[1]);

  list.answer = extensionsAnswer({ vector: installed() });
  care.care.run = ended({ action: "extension-install", extension: "vector" });
  await expect(vector.getByRole("region", { name: "Last action" })).toHaveText("pgvector is installed. Choose the databases.");
  await expect(vector.locator(".ext-state")).toHaveText("Off in every database. Version 0.8.1, the newest for PostgreSQL 18.");
  // The page asked for the new list by itself, without keeping the session alive.
  expect(list.asked.at(-1)).toBe("extensions?live=1");

  // The databases stand there already, and the button that took the place of Install has the focus.
  const databases = page.getByRole("button", { name: "Databases of pgvector" });
  await expect(databases).toBeFocused();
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
  await expect(vector.getByRole("region", { name: "What the server does now" })).toContainText("Turning on pgvector in blog");
  // What was told before is over.
  await expect(last(page)).toHaveCount(0);
  await expect(page.getByRole("button", { name: "Turn on pgvector in blog" })).toBeFocused();

  list.answer = extensionsAnswer({ vector: installed(["blog"]) });
  care.care.run = ended({ action: "extension-on", extension: "vector", database: "blog" });
  await expect(vector.getByRole("region", { name: "Last action" })).toHaveText("pgvector is on in blog.");
  await expect(vector.locator(".ext-state")).toHaveText("On in blog. Version 0.8.1, the newest for PostgreSQL 18.");
  await expect(page.locator(".page-header")).toContainText("1 extension is on in your databases.");
  // The list of the row stayed open and shows the new answer, and the keyboard is still in the line of that database.
  await expect(choice.getByRole("listitem").first()).toHaveText("blogon, version 0.8.1Turn off");
  await expect(page.getByRole("button", { name: "Turn off pgvector in blog" })).toBeFocused();
  await page.keyboard.press("Tab");
  await expect(page.getByRole("button", { name: "Turn on pgvector in shop" })).toBeFocused();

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

  care.care.run = ended({ action: "extension-load", extension: "pg_stat_statements", failed: "preload_failed" });
  const failed = row(page, "pg_stat_statements").getByRole("region", { name: "Last action" });
  await expect(failed.getByRole("alert")).toHaveText("Restarting PostgreSQL to load pg_stat_statements did not work");
  await expect(failed).toContainText(
    "PostgreSQL did not start with pg_stat_statements, so the setting was taken back. PostgreSQL runs again as before, without it.",
  );
  await failed.getByRole("button", { name: "Show the output" }).click();
  await expect(failed.getByLabel("Output")).toBeVisible();
  // Everything is as before, so the same button is there again.
  await expect(page.getByRole("button", { name: "Restart PostgreSQL to load pg_stat_statements" })).not.toHaveAttribute("aria-disabled");

  // Other settings were in the way: PostgreSQL has to be restarted by itself first, and the way there is in the row.
  await start(page, "Restart PostgreSQL to load pg_stat_statements");
  care.care.run = ended({ action: "extension-load", extension: "pg_stat_statements", failed: "preload_refused" });
  await expect(failed).toContainText("PostgreSQL did not restart, and nothing was changed.");
  await failed.getByRole("button", { name: "Go to Restart" }).click();
  await expect(page.getByRole("heading", { level: 1, name: "Updates and clean-up" })).toBeVisible();
  await expect(page.getByRole("heading", { level: 2, name: "Restart" })).toBeInViewport();
});

for (const size of [
  { width: 1280, height: 800 },
  { width: 360, height: 800 },
]) {
  test(`tell in the row what happens there, and move nothing else, at ${size.width}`, async ({ shellPage: page }) => {
    test.slow();
    await page.setViewportSize(size);
    const care = await mockCare(page, quietState);
    // While it runs this name takes two lines on a phone, and its result takes one.
    const archive = "shop_archive_2025";
    const databases = [archive, "blog"];
    const list = await mockExtensions(page, extensionsAnswer({ pg_trgm: installed(["blog"]) }, { databases }));
    await page.goto("/postgres/extensions");
    await expect(page.locator(".ext-act[aria-disabled]")).toHaveCount(0);
    await expect(page.locator(".ext-act").first()).toBeVisible();
    await page.evaluate(() => document.fonts.ready);
    const scrolled = () => page.evaluate(() => Math.round(window.scrollY));

    // An installation in the middle of the page. The panel is as wide as the row and stands between it and the next one.
    await page.getByRole("button", { name: "Install PostGIS" }).evaluate((button) => button.scrollIntoView({ block: "center" }));
    const at = await scrolled();
    let before = await standing(page);
    await start(page, "Install PostGIS");
    expect(await scrolled()).toBe(at);
    let after = await standing(page);
    let by = moves(before, after);
    expect(by).toHaveLength(2);
    expect(by[0]).toBe(0);
    expect(by[1]).toBeGreaterThan(40);
    expect(await edges(now(page))).toEqual(await edges(row(page, /^PostGIS/)));
    // Exactly the rows behind it have moved.
    const moved = after.findIndex(({ top }, index) => top !== before[index].top);
    expect(after[moved - 1].part).toContain("p.ext-state postgis");
    // The steps and the bar need another line or two, and still nothing above moves.
    care.care.run = running({ action: "extension-install", extension: "postgis", step: "installing", done: 40, total: 76 });
    await expect(now(page).getByRole("progressbar")).toBeVisible();
    expect((await scrolled()) - at).toBe(0);
    by = moves(before, await standing(page));
    expect(by).toHaveLength(2);
    expect(by[0]).toBe(0);
    // A refusal stands in the same place.
    care.care.run = ended({ action: "extension-install", extension: "postgis", failed: "no_space" });
    await expect(row(page, /^PostGIS/).getByRole("alert")).toHaveText("Installing PostGIS did not work");
    expect(await scrolled()).toBe(at);
    expect(moves(before, await standing(page))[0]).toBe(0);
    await expect(page.getByRole("button", { name: "Install PostGIS" })).toBeFocused();
    expect(await edges(last(page))).toEqual(await edges(row(page, /^PostGIS/)));

    // Turning on: the panel, and then the sentence in its place, have the same height, so the list stays where it is.
    await page.getByRole("button", { name: "Databases of pg_trgm" }).click();
    await page.getByRole("button", { name: `Turn on pg_trgm in ${archive}` }).evaluate((button) => button.scrollIntoView({ block: "center" }));
    await start(page, `Turn on pg_trgm in ${archive}`);
    // The panel of PostGIS went away above, and the window holds what is in view.
    before = await standing(page);
    care.care.run = running({ action: "extension-on", extension: "pg_trgm", database: archive, step: "database" });
    list.answer = extensionsAnswer({ pg_trgm: installed([archive, "blog"]) }, { databases });
    await expect(now(page)).toContainText(/0:\d\d/);
    expect(moves(before, await standing(page))).toEqual([0]);
    care.care.run = ended({ action: "extension-on", extension: "pg_trgm", database: archive });
    await expect(row(page, "pg_trgm").getByRole("region", { name: "Last action" })).toHaveText(`pg_trgm is on in ${archive}.`);
    after = await standing(page);
    expect(moves(before, after)).toEqual([0]);
    await expect(page.getByRole("button", { name: `Turn off pg_trgm in ${archive}` })).toBeFocused();

    // The next one replaces it, and has the height of its own sentence. Nothing above it moves. Every run has its own id.
    const id = "8".repeat(32);
    await page.route("**/api/v1/server/care/extension-off", (route) => {
      care.care.run = running({ id, action: "extension-off", extension: "pg_trgm", database: "blog", step: "database" });
      return route.fulfill({ status: 202, json: { id } });
    });
    await start(page, "Turn off pg_trgm in blog");
    await expect(last(page)).toHaveCount(0);
    expect(moves(after, await standing(page))[0]).toBe(0);
    const line = await now(page).evaluate((item) => {
      const { paddingTop, paddingBottom } = getComputedStyle(item);
      return item.getBoundingClientRect().height - parseFloat(paddingTop) - parseFloat(paddingBottom);
    });
    expect(line).toBeLessThan(30);
  });
}

test("keep a name as long as PostgreSQL allows it within the dialog", async ({ shellPage: page }) => {
  const names = [longest, `${long}_x`];
  await mockCare(page, quietState);
  await mockExtensions(page, extensionsAnswer({ postgis: installed([longest]) }, { databases: names }));
  await page.goto("/postgres/extensions");
  await page.getByRole("button", { name: "Databases of PostGIS" }).click();
  for (const width of [320, 360, 1280]) {
    await page.setViewportSize({ width, height: 800 });
    for (const [name, label] of [
      [longest, "Turn off PostGIS in"],
      [`${long}_x`, "Turn on PostGIS in"],
    ]) {
      expect(name).toHaveLength(63);
      await page.getByRole("button", { name: `${label} ${name}`, exact: true }).click();
      const dialog = page.getByRole("dialog", { name: `${label} ${name}?`, exact: true });
      await expect(dialog).toBeVisible();
      const wide = await dialog.evaluate((item) => [
        item.scrollWidth - item.clientWidth,
        ...Array.from(item.querySelectorAll("h2, p"), (part) => part.scrollWidth - part.clientWidth),
      ]);
      expect(Math.max(...wide), `${width} ${name}`).toBe(0);
      // Where a name has places to wrap, no word of it is cut in two.
      if (name !== longest && width === 1280) {
        const lines = await dialog.getByRole("heading").evaluate((title) => {
          const parts = Array.from(title.querySelector(".identifier")!.childNodes).filter((part) => part.nodeType === Node.TEXT_NODE);
          return parts.map((part) => {
            const range = document.createRange();
            range.selectNodeContents(part);
            return range.getClientRects().length;
          });
        });
        expect(new Set(lines)).toEqual(new Set([1]));
      }
      await page.keyboard.press("Escape");
      await expect(dialog).toHaveCount(0);
    }
  }
});

test("close a long list where the reader is, and go back to where it was opened", async ({ shellPage: page }) => {
  await mockCare(page, quietState);
  await mockExtensions(page, extensionsAnswer({}, { databases: sixty }));
  await page.goto("/postgres/extensions");
  for (const size of sizes) {
    await page.setViewportSize(size);
    const label = `${size.width}`;
    const opener = page.getByRole("button", { name: "Databases of citext" });
    await opener.click();
    const list = page.getByRole("list", { name: "Databases of citext" });
    const close = page.getByRole("button", { name: "Close this list, databases of citext" });
    // In the middle of the list it stands at the lower edge of the window, as wide as the list.
    await page.getByRole("button", { name: "Turn on citext in project_30" }).evaluate((item) => item.scrollIntoView({ block: "center" }));
    await expect(close).toBeInViewport({ ratio: 1 });
    const foot = page.locator(".ext-fold");
    expect(await edges(foot), label).toEqual(await edges(list));
    expect(await foot.evaluate((item) => Math.round(window.innerHeight - item.getBoundingClientRect().bottom)), label).toBe(0);
    // The keyboard never stands behind it.
    await page.getByRole("button", { name: "Turn on citext in project_30" }).focus();
    for (let press = 0; press < 12; press++) {
      await page.keyboard.press("Tab");
      // Safari scrolls a moment after the focus has moved.
      await expect.poll(() => covered(page.locator(":focus")), `${label}, ${press + 1} on`).toBe(false);
    }
    await close.click();
    await expect(list).toHaveCount(0);
    await expect(opener).toBeFocused();
    await expect(opener).toBeInViewport({ ratio: 1 });
    expect(await covered(opener), label).toBe(false);
    expect(await covered(row(page, "citext").getByRole("heading")), label).toBe(false);
  }
});

for (const theme of ["light", "dark"] as const) {
  test(`keep the ring of the keyboard strong around a button that waits, ${theme}`, async ({ shellPage: page }) => {
    await page.emulateMedia({ colorScheme: theme, reducedMotion: "reduce" });
    await mockCare(page, quietState);
    await mockExtensions(page, extensionsAnswer({ vector: installed(["shop"]) }));
    await page.goto("/postgres/extensions");
    // All of it with the keyboard: Firefox draws no ring for whoever came with the mouse.
    await page.getByRole("button", { name: "Databases of pgvector" }).press("Enter");
    await start(page, "Turn off pgvector in shop", true);
    // The colors as they are seen: the opacity of the button is in them, on the ground that the list has.
    const looks = (item: Locator) =>
      item.evaluate((one) => {
        const probe = document.createElement("canvas").getContext("2d", { willReadFrequently: true })!;
        const ground = getComputedStyle(document.documentElement).getPropertyValue("--surface");
        const { opacity, color, borderTopColor, outlineColor, outlineStyle } = getComputedStyle(one);
        const seen = (layer: string, strength = Number(opacity)) => {
          for (const [fill, alpha] of [
            [ground, 1],
            [layer, strength],
          ] as const) {
            probe.globalAlpha = alpha;
            probe.fillStyle = fill;
            probe.fillRect(0, 0, 1, 1);
          }
          return [...probe.getImageData(0, 0, 1, 1).data.slice(0, 3)];
        };
        return {
          words: seen(color),
          edge: seen(borderTopColor),
          ring: outlineStyle === "none" ? null : { seen: seen(outlineColor), full: seen(outlineColor, 1) },
        };
      });
    const far = (one: number[], other: number[]) => Math.max(...one.map((part, index) => Math.abs(part - other[index])));
    const pressed = page.getByRole("button", { name: "Turn off pgvector in shop" });
    await expect(pressed).toBeFocused();
    await expect(pressed).toHaveAttribute("aria-disabled", "true");
    const [focused, other] = [await looks(pressed), await looks(page.getByRole("button", { name: "Turn on pgvector in blog" }))];
    expect(focused.ring!.seen).toEqual(focused.ring!.full);
    // Without the ring it looks as the others that wait.
    expect(other.ring).toBeNull();
    expect(far(focused.words, other.words)).toBeLessThanOrEqual(2);
    expect(far(focused.edge, other.edge)).toBeLessThanOrEqual(2);
  });
}

test("end no line within the word e-mail, at any width", async ({ shellPage: page }) => {
  await mockCare(page, quietState);
  await mockExtensions(page, usedExtensions);
  await page.goto("/postgres/extensions");
  const about = row(page, "citext").locator(".ext-for");
  for (let width = 320; width <= 420; width += 4) {
    await page.setViewportSize({ width, height: 800 });
    const lines = await about.evaluate((item) => {
      const text = item.firstChild!;
      const start = text.textContent!.indexOf("e-");
      const range = document.createRange();
      range.setStart(text, start);
      range.setEnd(text, text.textContent!.indexOf("mail") + 4);
      return new Set(Array.from(range.getClientRects(), ({ top }) => Math.round(top))).size;
    });
    expect(lines, `${width}`).toBe(1);
  }
});

test("keep what happens in view in a long list of databases, and the button where it was", { tag: "@browsers" }, async ({ shellPage: page }) => {
  test.slow();
  for (const size of sizes) {
    await page.setViewportSize(size);
    const care = await mockCare(page, quietState);
    const databases = sixty.map((name) => ({ name, known: true, others: [] }));
    const list = await mockExtensions(page, extensionsAnswer({ vector: installed() }, { databases }));
    await page.goto("/postgres/extensions");
    await page.getByRole("button", { name: "Databases of pgvector" }).click();
    const label = `${size.width}`;
    const button = page.getByRole("button", { name: `Turn on pgvector in ${longest}` });
    await button.evaluate((item) => item.scrollIntoView({ block: "center" }));
    const top = async (item: Locator) => Math.round((await item.boundingBox())?.y ?? -1);
    const place = await top(button);
    await start(page, `Turn on pgvector in ${longest}`);
    const bar = await page.locator(".topbar").evaluate((item) => Math.round(item.getBoundingClientRect().bottom));
    // Below the bar at the top, over the list, and the line that was pressed is where it was.
    await expect(now(page)).toBeInViewport({ ratio: 1 });
    expect(await top(now(page)), label).toBe(bar + 8);
    // Nothing of the list shows beside its corners.
    const beside = await now(page).evaluate((item) => {
      const { left, right, top, bottom } = item.getBoundingClientRect();
      const inList = (x: number, y: number) => document.elementFromPoint(x, y)?.closest(".ext-databases") != null;
      return [inList(right - 1, top - 4), inList(right - 1, top + 1), inList(right - 1, bottom + 4), inList(left + 1, bottom - 1)];
    });
    expect(beside, label).toEqual([false, false, false, false]);
    expect(await top(button), label).toBe(place);
    await expect(button).toBeFocused();
    const hidden = await now(page).evaluate((item) => {
      const { left, top, width, height } = item.getBoundingClientRect();
      return !item.contains(document.elementFromPoint(left + width / 2, top + height / 2));
    });
    expect(hidden, label).toBe(false);

    list.answer = extensionsAnswer({ vector: installed([longest]) }, { databases });
    care.care.run = ended({ action: "extension-on", extension: "vector", database: longest });
    const off = page.getByRole("button", { name: `Turn off pgvector in ${longest}` });
    await expect(off).toBeFocused();
    expect(await top(off), label).toBe(place);
    expect(await pageWidth(page), label).toBeLessThanOrEqual(size.width);
    // Back to the first database with the keyboard: a line is never hidden behind a panel.
    await start(page, `Turn off pgvector in ${longest}`);
    care.care.run = ended({ action: "extension-off", extension: "vector", database: longest, failed: "in_use" });
    // A refusal is in view as well, below the bar at the top.
    await expect(row(page, /^pgvector/).getByRole("alert")).toBeInViewport();
    expect(await top(last(page)), label).toBe(bar + 8);
    await expect(off).toBeFocused();
    if (size.height < 600) {
      // It is short in a low window: the button that was pressed is not behind it, and the rest of it scrolls.
      const { height, clientHeight, scrollHeight } = await last(page).evaluate((item) => ({
        height: item.getBoundingClientRect().height,
        clientHeight: item.clientHeight,
        scrollHeight: item.scrollHeight,
      }));
      expect(height).toBeLessThanOrEqual(88);
      expect(scrollHeight).toBeGreaterThan(clientHeight);
      expect(await covered(off)).toBe(false);
      await last(page).getByRole("button", { name: "Show the output" }).click();
      await expect(last(page).getByLabel("Output")).toBeInViewport();
      expect(await top(last(page))).toBe(bar + 8);
      await off.focus();
      expect(await covered(off)).toBe(false);
    }
    for (let press = 0; press < 20; press++) {
      await page.keyboard.press("Shift+Tab");
      await expect.poll(() => covered(page.locator(":focus")), `${label}, ${press + 1} back`).toBe(false);
    }
  }
});

test("never cover the button that was pressed, however near to the top it is", async ({ shellPage: page }) => {
  for (const size of sizes) {
    await page.setViewportSize(size);
    const label = `${size.width}`;
    const care = await mockCare(page, quietState);
    await mockExtensions(page, extensionsAnswer({ vector: installed(sixty) }, { databases: sixty }));
    await page.goto("/postgres/extensions");
    await page.getByRole("button", { name: "Databases of pgvector" }).click();
    const button = page.getByRole("button", { name: "Turn off pgvector in project_30" });
    // Its line begins right below the bar at the top, where the panel comes.
    await button.evaluate((item) => {
      const { top } = item.closest("li")!.getBoundingClientRect();
      window.scrollBy(0, top - document.querySelector(".topbar")!.getBoundingClientRect().bottom);
    });
    expect(await covered(button), label).toBe(false);
    await start(page, "Turn off pgvector in project_30");
    await expect.poll(() => covered(button), label).toBe(false);
    await expect(button).toBeInViewport({ ratio: 1 });
    care.care.run = ended({ action: "extension-off", extension: "vector", database: "project_30", failed: "in_use" });
    await expect(row(page, /^pgvector/).getByRole("alert")).toBeInViewport();
    await expect.poll(() => covered(button), label).toBe(false);
    await expect(button).toBeInViewport({ ratio: 1 });
    await expect(button).toBeFocused();
    // Somebody who reads on is not taken back.
    await page.getByRole("button", { name: "Turn off pgvector in project_50" }).evaluate((item) => item.scrollIntoView({ block: "center" }));
    await last(page)
      .getByRole("button", { name: "Show the output" })
      .evaluate((item: HTMLElement) => item.click());
    await expect(last(page).getByLabel("Output")).toBeVisible();
    await expect(page.getByRole("button", { name: "Turn off pgvector in project_50" })).toBeInViewport();
  }
});

test("line up in the row while something runs there, when it was refused and when it worked", async ({ shellPage: page }) => {
  test.slow();
  const databases = many.map((name) => ({ name, known: true, others: [] }));
  const rest = { databases, databases_cut: true };
  const off = extensionsAnswer({ vector: installed([{ name: long, version: "0.7.4" }]) }, rest);
  const runs: [string, string, object, ExtensionsBody][] = [
    ["installing", "Install PostGIS", running({ action: "extension-install", extension: "postgis", step: "downloading", done: 9, total: 76 }), off],
    ["no room", "Install PostGIS", ended({ action: "extension-install", extension: "postgis", failed: "no_space" }), off],
    ["installed", "Install PostGIS", ended({ action: "extension-install", extension: "postgis" }), extensionsAnswer({ postgis: installed() }, rest)],
    ["turning off", `Turn off pgvector in ${long}`, running({ action: "extension-off", extension: "vector", database: long, step: "database" }), off],
    ["in use", `Turn off pgvector in ${long}`, ended({ action: "extension-off", extension: "vector", database: long, failed: "in_use" }), off],
    [
      "turned off",
      `Turn off pgvector in ${long}`,
      ended({ action: "extension-off", extension: "vector", database: long }),
      extensionsAnswer({ vector: installed() }, rest),
    ],
  ];
  for (const [name, button, run, answer] of runs) {
    const care = await mockCare(page, quietState);
    const list = await mockExtensions(page, off);
    await page.goto("/postgres/extensions");
    if (button.startsWith("Turn")) {
      await page.getByRole("button", { name: "Databases of pgvector" }).click();
    }
    await start(page, button);
    care.care.run = run;
    list.answer = answer;
    await expect((run as { running: boolean }).running ? now(page) : last(page)).toBeVisible();
    await expect(page.locator(".care-run")).toHaveCount(1);
    for (const size of sizes) {
      await page.setViewportSize(size);
      const label = `${name} ${size.width}`;
      expect(await pageWidth(page), label).toBeLessThanOrEqual(size.width);
      const [main] = await edges(page.locator(".ext-page"));
      const [panel] = await edges(page.locator(".ext-row .care-run"));
      expect(panel, label).toEqual(main);
      const cut = await page
        .locator(".care-run-title, .care-run-step, .ext-databases > li > span")
        .evaluateAll((all) => all.filter((item) => item.scrollWidth > item.clientWidth + 1).map((item) => item.textContent));
      expect(cut, label).toEqual([]);
      // As far from the words above it as from the list below it.
      const gaps = await page.locator(".ext-row .care-run").evaluate((item) => {
        const words = document.createRange();
        words.selectNodeContents(item.closest(".ext-row")!.querySelector(".ext-state")!);
        const above = words.getBoundingClientRect().bottom;
        const below = item.closest(".ext-below")!.querySelector(".ext-databases")?.getBoundingClientRect().top;
        const { top, bottom } = item.getBoundingClientRect();
        return [Math.round(top - above), below === undefined ? 12 : Math.round(below - bottom)];
      });
      expect(gaps[0], label).toBeGreaterThanOrEqual(12);
      expect(gaps[0], label).toBeLessThanOrEqual(15);
      expect(gaps[1], label).toBe(12);
    }
  }
});

test("lead to the documentation, to the updates and to a new database", async ({ shellPage: page }) => {
  await mockCare(page, quietState);
  const list = await mockExtensions(page, extensionsAnswer({ postgis: { why: "update" }, h3: { package: null, why: "sources" } }, { databases: [] }));
  await page.goto("/postgres/extensions");
  await expect(page.locator(".page-header")).toContainText("Create a database first.");
  await page.getByRole("button", { name: "Create a database" }).click();
  await expect(page.getByRole("dialog", { name: "Create database" })).toBeVisible();
  await page.keyboard.press("Escape");

  await page.goto("/postgres/extensions");
  await expect(row(page, /^PostGIS/).locator(".ext-state")).toHaveText("It needs the updates of this server first.");
  await row(page, /^PostGIS/)
    .getByRole("button", { name: "Open updates" })
    .click();
  await expect(page.getByRole("heading", { level: 1, name: "Updates and clean-up" })).toBeVisible();

  list.answer = foreignExtensions;
  await page.goto("/postgres/extensions");
  await expect(page.locator(".page-header")).toContainText("This PostgreSQL was not set up by the Redgres installer, so extensions are added by hand.");
  await expect(page.locator(".ext-page").getByRole("button")).toHaveText(["How to do that"]);
  await page.getByRole("button", { name: "How to do that" }).click();
  await expect(page.getByRole("heading", { name: "What is not on the list" })).toBeInViewport();

  // Each refusal leads to its own case, not to the first of them.
  const cases: [ExtensionsBody, string, string][] = [
    [extensionsAnswer({ h3: { package: null, why: "sources" } }), "What to do", "The package sources of this server do not offer it"],
    [extensionsAnswer({}, { preload: "elsewhere" }), "How to do that", "shared_preload_libraries was set by hand on this server"],
    [extensionsAnswer(), "How to add it by hand", "What is not on the list"],
  ];
  for (const [answer, link, heading] of cases) {
    list.answer = answer;
    await page.goto("/postgres/extensions");
    await page.getByRole("button", { name: link }).click();
    await expect(page.getByRole("heading", { level: 1, name: "PostgreSQL extensions" })).toBeVisible();
    await expect(page.getByRole("heading", { name: heading })).toBeInViewport();
  }

  // Without the helper the page can only say how it is done.
  list.answer = { ...outdatedExtensions, available: false, reason: "job_missing" };
  await page.goto("/postgres/extensions");
  await page.getByRole("button", { name: "How to update by hand" }).click();
  await expect(page.getByRole("heading", { level: 1, name: "PostgreSQL extensions" })).toBeVisible();
  await expect(page.getByRole("heading", { name: "Update by hand" })).toBeInViewport();

  // A newer package waits where the other updates of the server are.
  list.answer = extensionsAnswer({ hypopg: { ...installed(["blog"]), update: { version: "1.4.6-1.pgdg24.04+1", held: false } } });
  await page.goto("/postgres/extensions");
  await expect(row(page, /^HypoPG/).locator(".ext-state")).toHaveText(
    "On in blog. Version 1.4.2. Version 1.4.6 waits in the updates of this server. Open updates",
  );
  await row(page, /^HypoPG/)
    .getByRole("button", { name: "Open updates" })
    .click();
  await expect(page.getByRole("heading", { level: 1, name: "Updates and clean-up" })).toBeVisible();
});

test("update an extension in one database and in all of them, with the keyboard, and say which keep their version", async ({ shellPage: page }) => {
  const care = await mockCare(page, quietState);
  const list = await mockExtensions(page, lateExtensions);
  await page.goto("/postgres/extensions");
  const vector = row(page, /^pgvector/);
  await expect(vector.locator(".ext-state")).toHaveText("On in blog, crm, shop and wiki. Version 1.0.0, the newest for PostgreSQL 18.");
  await expect(vector.locator(".ext-late")).toHaveText("3 databases still have an older version.Update in all databases");

  await vector.getByRole("button", { name: "Update in all databases: pgvector to 1.0.0" }).focus();
  await page.keyboard.press("Enter");
  const all = page.getByRole("dialog", { name: "Update pgvector in 3 databases to 1.0.0?" });
  await expect(all).toContainText("Gives blog, crm and shop version 1.0.0, one after the other. Your data stays.");
  await expect(all).toContainText("make sure there is a backup from the last day");
  await expect(all).toContainText("Restart your application afterwards. If it uses port 6432, restart PgBouncer too.");
  await expect(all.getByRole("button", { name: "Go to Restart" })).toBeVisible();
  // The way to the backups stands before the field, and the password still comes first.
  await expect(all.getByLabel("Your Redgres password")).toBeFocused();
  await page.keyboard.type(password);
  await page.keyboard.press("Enter");
  await expect(all).toHaveCount(0);
  expect(care.sent.at(-1)).toEqual({
    action: "extension-update",
    body: { extension: "vector", version: "1.0.0", targets: ["blog", "crm", "shop"], owner_password: password },
  });
  care.care.run = running({
    action: "extension-update",
    extension: "vector",
    version: "1.0.0",
    targets: ["blog", "crm", "shop"],
    step: "database",
    done: 1,
    total: 3,
  });
  await expect(now(page).getByRole("progressbar", { name: "Databases" })).toHaveAttribute("aria-valuetext", "Done with 1 of 3");
  await expect(now(page)).toContainText("Updating pgvector in 3 databases");

  list.answer = extensionsAnswer(
    {
      vector: {
        ...installed(["blog", "crm", "shop", "wiki"].map((name) => ({ name, version: name === "crm" || name === "shop" ? "0.8.1" : "1.0.0" }))),
        version: "1.0.0",
      },
    },
    { databases: ["blog", "crm", "shop", "wiki"] },
  );
  care.care.run = { ...inPart, ended_at: new Date().toISOString() };
  await expect(last(page).getByRole("alert")).toHaveText("Updating pgvector in 3 databases worked only in part");
  await expect(last(page)).toContainText("1 of 3 databases has version 1.0.0 now. The others keep the version they had, and work as before.");
  await expect(last(page).getByRole("listitem")).toHaveText([
    "crm: a view or a function uses a part that the update replaces.",
    "shop: something else was at work in it.",
  ]);
  await expect(vector.locator(".ext-late")).toContainText("2 databases still have an older version.");
  await expect(vector.getByRole("button", { name: "Update in all databases: pgvector to 1.0.0" })).toBeFocused();

  // One of them, in the open list.
  await vector.getByRole("button", { name: "Databases of pgvector" }).click();
  await expect(vector.getByRole("listitem").filter({ hasText: /^crm(?!:)/ })).toHaveText("crmon, version 0.8.1Update to 1.0.0Turn off");
  await start(page, "Update to 1.0.0: pgvector in shop");
  expect(care.sent.at(-1)?.body).toMatchObject({ targets: ["shop"] });
  await expect(now(page)).toContainText("Updating pgvector in shop");
  list.answer = extensionsAnswer(
    { vector: { ...installed(["blog", "crm", "shop", "wiki"].map((name) => ({ name, version: name === "crm" ? "0.8.1" : "1.0.0" }))), version: "1.0.0" } },
    { databases: ["blog", "crm", "shop", "wiki"] },
  );
  care.care.run = ended({ action: "extension-update", extension: "vector", version: "1.0.0", targets: ["shop"], done: 1, total: 1 });
  await expect(last(page)).toHaveText("pgvector has version 1.0.0 in shop now.");
  // The button is gone, and the one beside it has the focus.
  await expect(page.getByRole("button", { name: "Turn off pgvector in shop" })).toBeFocused();
  await expect(vector.locator(".ext-late")).toHaveCount(0);
});

test.describe("on a phone", () => {
  test.use({ hasTouch: true, viewport: { width: 360, height: 800 } });

  test("have everything within reach, and large enough to press", async ({ shellPage: page }) => {
    const care = await mockCare(page, quietState);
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
    await expect(page.getByRole("dialog")).toContainText(
      "While a column, an index, a view or a function still uses it, PostgreSQL refuses and nothing changes.",
    );
    await page.getByRole("dialog").getByLabel("Your Redgres password").fill(password);
    await page.keyboard.press("Enter");
    await expect(page.getByRole("dialog")).toHaveCount(0);
    care.care.run = ended({ action: "extension-off", extension: "vector", database: "shop", failed: "in_use" });
    await expect(last(page)).toBeInViewport();
    const output = last(page).getByRole("button", { name: "Show the output" });
    expect(await output.evaluate((link) => parseFloat(getComputedStyle(link, "::before").height))).toBeGreaterThanOrEqual(44);
  });
});
