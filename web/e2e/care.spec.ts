import { readFileSync } from "node:fs";
import type { Locator, Page } from "@playwright/test";
import { test, expect } from "./e2e-fixtures";
import {
  calmHistory,
  calmStats,
  careRun,
  changedState,
  emptyHistory,
  foreignState,
  freshHistory,
  hiddenStats,
  mockCare,
  mockStats,
  quietState,
  redisAndMoreState,
  redisState,
  redisUnknownState,
  redisUsersState,
  running,
  serverNow,
  smallHistory,
  smallStats,
  unseenState,
  waitingState,
} from "./server-data";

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
const same = (boxes: number[][]) => new Set(boxes.map(String)).size;

/** The console's own policy: charts are drawn with styles that are set by the program. */
const policy = /contentSecurityPolicy = "([^"]+)"/.exec(readFileSync(new URL("../../internal/httpapi/middleware.go", import.meta.url), "utf8"))?.[1];

/** How far the item begins below the bar at the top. */
const clearOfBar = (item: Locator) =>
  item.evaluate((node) => node.getBoundingClientRect().top - (document.querySelector(".topbar")?.getBoundingClientRect().bottom ?? 0));

/** The page counts as hidden, as behind another tab. */
async function hide(page: Page, hidden: boolean) {
  await page.evaluate((value) => {
    Object.defineProperty(document, "hidden", { configurable: true, get: () => value });
    document.dispatchEvent(new Event("visibilitychange"));
  }, hidden);
}

test.describe("live stats", () => {
  test("frees memory and disk from one window, at every size", async ({ shellPage: page }) => {
    const care = await mockCare(page, waitingState);
    for (const size of sizes) {
      await page.setViewportSize(size);
      await page.goto("/stats");
      const live = page.getByRole("button", { name: /^Live\. / });
      const opener = page.getByRole("button", { name: "Free up space" });
      const label = `${size.width}x${size.height}`;
      // Two buttons of one height on one line, with room between them.
      const [a, b] = await Promise.all([opener.boundingBox(), live.boundingBox()]);
      expect([a!.y, a!.height], label).toEqual([b!.y, b!.height]);
      expect(b!.x - a!.x - a!.width, label).toBeCloseTo(8, 0);
      await opener.click();
      const dialog = page.getByRole("dialog", { name: "Free up memory and disk?" });
      expect(same(await edges(dialog.locator(".care-part")))).toBe(1);
      await dialog.getByLabel("Your Redgres password").fill(password);
      const confirm = dialog.getByRole("button", { name: "Free up", exact: true });
      await confirm.scrollIntoViewIfNeeded();
      await expect(confirm, label).toBeInViewport({ ratio: 1 });
      expect(await pageWidth(page), label).toBeLessThanOrEqual(size.width);
      await dialog.getByRole("button", { name: "Cancel" }).click();
      await expect(dialog).toHaveCount(0);
      await expect(opener).toBeFocused();
    }
    await page.getByRole("button", { name: "Free up space" }).click();
    await page.getByLabel("Your Redgres password").fill(password);
    await page.keyboard.press("Enter");
    await expect(page.locator(".care-run-on")).toContainText("Cleaning up");
    expect(care.sent).toEqual([{ action: "clean", body: { plan: waitingState.plan, parts: ["memory", "downloads", "packages"], owner_password: password } }]);
    care.care.run = careRun({ action: "clean", freed: 412 * 1024 ** 2, freed_memory: 2 * 1024 ** 3 });
    await expect(page.locator(".care-run-done")).toContainText("412 MB on the disk and 2 GB of memory freed.");
    await expect(page.locator(".care-run-done")).toContainText("The memory chart does not count these copies of files");
  });

  test("shows the new sizes in the window when the server has changed, at every size", async ({ shellPage: page }) => {
    for (const size of sizes) {
      const label = `${size.width}x${size.height}`;
      const care = await mockCare(page, waitingState);
      await page.setViewportSize(size);
      await page.goto("/stats");
      await page.getByRole("button", { name: "Free up space" }).click();
      const dialog = page.getByRole("dialog", { name: "Free up memory and disk?" });
      await dialog.getByLabel("Your Redgres password").fill(password);
      care.refuse = { status: 409, json: { error: { code: "conflict", message: "Changed" } } };
      care.care.state = changedState;
      await page.keyboard.press("Enter");
      await expect(dialog.getByRole("alert")).toHaveText("Something changed on the server. Look at the sizes again and confirm once more.");
      await expect(dialog.locator(".care-part").filter({ hasText: "Downloaded packages" })).toContainText("Nothing was 412 MB");
      await expect(dialog.locator(".care-part").filter({ hasText: "Unused packages" })).toContainText("was 1.3 GB");
      // The sizes still end on one line, and nothing is wider than the window.
      expect(new Set((await edges(dialog.locator(".care-size"))).map(([, right]) => right)).size, label).toBe(1);
      expect(await dialog.evaluate((box) => box.scrollWidth - box.clientWidth), label).toBeLessThanOrEqual(0);
      // The message asks to look at the sizes, so the list begins in view, above the buttons.
      const list = dialog.getByRole("list", { name: "What can be freed" });
      await expect(list, label).toBeFocused();
      const first = dialog.locator(".care-part").first();
      await expect(first.locator("label"), label).toBeInViewport({ ratio: 1 });
      const clear = (item: Locator) =>
        item.evaluate((node) => {
          const box = node.getBoundingClientRect();
          const around = node.closest('[role="dialog"]')!;
          return Math.floor(
            Math.min(box.top - around.getBoundingClientRect().top, around.querySelector(".form-actions")!.getBoundingClientRect().top - box.bottom),
          );
        });
      expect(await clear(first), label).toBeGreaterThanOrEqual(0);
      // From there the keyboard leads to the password, which is then in view.
      const field = dialog.getByLabel("Your Redgres password");
      for (let step = 0; step < 12 && !(await field.evaluate((node) => node === document.activeElement)); step += 1) {
        await page.keyboard.press("Tab");
      }
      await expect(field, label).toBeFocused();
      await expect.poll(() => clear(field), label).toBeGreaterThanOrEqual(0);
      care.refuse = null;
      await page.keyboard.type(password);
      await page.keyboard.press("Enter");
      await expect(dialog, label).toHaveCount(0);
      expect(care.sent.at(-1)?.body, label).toEqual({ plan: changedState.plan, parts: ["memory", "packages", "crashes"], owner_password: password });
    }
  });

  test("leaves out memory that was freed a moment ago, until it can go again", async ({ shellPage: page }) => {
    const waiting = (seconds: number) => ({
      ...waitingState,
      clean: waitingState.clean.map((part) => (part.part === "memory" ? { ...part, wait_seconds: seconds } : part)),
    });
    const care = await mockCare(page, waiting(400));
    const dialog = page.getByRole("dialog", { name: "Free up memory and disk?" });
    const memory = dialog.getByRole("checkbox", { name: "Memory" });
    for (const size of sizes) {
      const label = `${size.width}x${size.height}`;
      await page.setViewportSize(size);
      await page.goto("/stats");
      await page.getByRole("button", { name: "Free up space" }).click();
      await expect(memory, label).toBeDisabled();
      await expect(memory, label).not.toBeChecked();
      await expect(dialog, label).toContainText("Freed 3 minutes ago. Possible again in 7 minutes.");
      expect(new Set((await edges(dialog.locator(".care-size"))).map(([, right]) => right)).size, label).toBe(1);
      expect(await dialog.evaluate((box) => box.scrollWidth - box.clientWidth), label).toBeLessThanOrEqual(0);
    }
    care.care.state = waiting(2);
    await page.reload();
    await page.getByRole("button", { name: "Free up space" }).click();
    await expect(memory).toBeDisabled();
    care.care.state = waitingState;
    await expect(memory).toBeEnabled({ timeout: 6000 });
    await expect(memory).not.toBeChecked();
  });

  test("the mark of a result stands beside its first line", async ({ shellPage: page }) => {
    const ended_at = new Date().toISOString();
    for (const run of [
      { freed: 412 * 1024 ** 2, freed_memory: 2 * 1024 ** 3 },
      { failed: "no_space", removed: 38, freed: 412 * 1024 ** 2 },
    ]) {
      await mockCare(page, waitingState, careRun({ action: "clean", ended_at, ...run }));
      for (const width of [320, 360, 1280]) {
        await page.setViewportSize({ width, height: 800 });
        await page.goto("/stats");
        const off = await page.locator(".care-run-title").evaluate((title) => {
          const mark = title.querySelector("svg")!.getBoundingClientRect();
          const words = document.createRange();
          words.selectNodeContents(title.lastChild!);
          const line = words.getClientRects()[0];
          return Math.abs(mark.top + mark.height / 2 - line.top - line.height / 2);
        });
        expect(off, `${width}`).toBeLessThanOrEqual(1);
      }
    }
  });

  test("nothing moves when the first answer arrives, here and on Updates and clean-up", async ({ shellPage: page }) => {
    const pages = [
      ["/stats", ".timeline, .timeline-when, .track h2, .track-plot, .stats-columns", ".track-value"],
      ["/updates", ".care-page > .page-header, .care-section:first-of-type, .care-section:first-of-type h2", ".care-scope"],
    ] as const;
    for (const size of sizes) {
      await page.setViewportSize(size);
      for (const [path, parts, known] of pages) {
        await mockStats(page);
        await mockCare(page, { ...waitingState, reboot_needed: false });
        let answer = () => {};
        const waits = new Promise<void>((resolve) => (answer = resolve));
        await page.route("**/api/v1/server/**", async (route) => {
          await waits;
          await route.fallback();
        });
        await page.goto(path);
        const tops = () => page.locator(parts).evaluateAll((all) => all.map((part) => Math.round(part.getBoundingClientRect().top + window.scrollY)));
        await expect(page.locator("main h1")).toBeVisible();
        await page.evaluate(() => document.fonts.ready);
        const before = await tops();
        expect(before.length).toBeGreaterThan(1);
        if (path === "/updates") {
          // How long the notes of a newer Redgres are is not known yet, so nothing stands below them that would move.
          await expect(page.locator(".care-section")).toHaveCount(1);
        }
        answer();
        await expect(page.locator(known).first()).toBeVisible();
        expect(await tops(), `${path} ${size.width}`).toEqual(before);
      }
    }
  });

  test("leads to the restart below the bar, with the focus on it, and back", async ({ shellPage: page }) => {
    await mockStats(page, smallStats, smallHistory);
    await mockCare(page);
    for (const size of sizes) {
      const label = `${size.width}x${size.height}`;
      await page.setViewportSize(size);
      await page.goto("/stats");
      await page.getByRole("button", { name: "Restart it" }).click();
      const heading = page.getByRole("heading", { level: 2, name: "Restart", exact: true });
      await expect(heading, label).toBeFocused();
      await expect(heading, label).toBeInViewport({ ratio: 1 });
      await expect.poll(() => clearOfBar(heading), label).toBeGreaterThanOrEqual(0);
      await page.goBack();
      await expect(page.getByRole("heading", { level: 1, name: "Live stats" }), label).toBeVisible();
    }
  });

  for (const theme of ["light", "dark"] as const) {
    test(`line up and never scroll sideways, ${theme}`, async ({ shellPage: page }) => {
      test.slow();
      await page.emulateMedia({ colorScheme: theme });
      const cases = [
        [calmStats, calmHistory],
        [smallStats, smallHistory],
        [{ ...calmStats, network: null }, freshHistory],
        [hiddenStats, emptyHistory],
      ] as const;
      for (const [stats, history] of cases) {
        await mockStats(page, stats, history);
        await page.setViewportSize(sizes[0]);
        await page.goto("/stats");
        await expect(page.locator("html")).toHaveAttribute("data-theme", theme);
        await expect(page.locator(".page-header")).toContainText(/running for|does not let/);
        for (const size of sizes) {
          await page.setViewportSize(size);
          const label = `${size.width} ${stats.system?.hostname}`;
          expect(await pageWidth(page), label).toBeLessThanOrEqual(size.width);
          if (stats === hiddenStats) {
            await expect(page.locator(".timeline")).toHaveCount(0);
            continue;
          }
          // One time for all: the ruler and the charts share both edges, and the numbers theirs.
          expect(same(await edges(page.locator(".timeline-ruler, .track-plot"))), label).toBe(1);
          expect(same(await edges(page.locator(".track-reading"))), label).toBe(1);
          const cut = await page
            .locator(".track-reading *, .service-use :is(th, td), .disks :not(.link-button), .this-server *")
            .evaluateAll((items) =>
              items
                .filter((item) => item.scrollWidth > item.clientWidth + 1 && getComputedStyle(item).display !== "inline")
                .map((item) => item.className || item.textContent),
            );
          expect(cut, label).toEqual([]);
        }
      }
    });
  }

  test("show one moment in all charts, with the pointer and with the keyboard", async ({ shellPage: page }) => {
    await mockStats(page);
    await page.goto("/stats");
    const slider = page.getByRole("slider", { name: "Moment" });
    const lines = page.locator(".track-moment");
    await expect(slider).toHaveAttribute("aria-valuetext", "Now");
    const plot = await page.locator(".track-plot").nth(2).boundingBox();
    if (!plot) throw new Error("no chart");
    // A mouse goes on moving, also when the first of it came before the page was ready.
    await expect(async () => {
      await page.mouse.move(plot.x + plot.width / 2, plot.y + 9);
      await page.mouse.move(plot.x + plot.width / 2, plot.y + 10);
      await expect(lines).toHaveCount(4, { timeout: 500 });
    }).toPass();
    await expect(page.locator(".timeline-when")).toHaveText(/^(29|30) minutes ago$/);
    expect(same(await edges(lines))).toBe(1);
    const [[left]] = await edges(lines);
    expect(Math.abs(left - (plot.x + plot.width / 2))).toBeLessThan(4);
    // At the ends the time stays inside the ruler.
    for (const x of [1, plot.width - 12]) {
      await page.mouse.move(plot.x + x, plot.y + 10);
      const [[from, to]] = await edges(page.locator(".timeline-playhead"));
      expect(from).toBeGreaterThanOrEqual(Math.floor(plot.x));
      expect(to).toBeLessThanOrEqual(Math.ceil(plot.x + plot.width));
    }
    await page.mouse.move(plot.x, 4);
    await expect(lines).toHaveCount(0);

    await slider.focus();
    await page.keyboard.press("PageDown");
    await expect(slider).toHaveAttribute("aria-valuetext", /UTC\. Processor \d+% busy\. Memory/);
    await page.keyboard.press("Escape");
    await expect(slider).toHaveAttribute("aria-valuetext", "Now");
  });

  test("go on by themselves without moving anything, and pause", async ({ shellPage: page }) => {
    const asked = await mockStats(page);
    await page.goto("/stats");
    await expect(page.locator(".service-use tbody tr")).toHaveCount(8);
    const cells = page.locator(".service-use td, .processes thead th, .track-reading, .log-live");
    const before = await edges(cells);
    const later = await mockStats(page, {
      ...calmStats,
      cpu: { ...calmStats.cpu, percent: 100 },
      network: { ...calmStats.network, received_bytes_per_second: 812 * 1024 ** 2 },
      services: calmStats.services.map((service) => ({ ...service, cpu_percent: 88.8, memory_bytes: 987 * 1024 ** 2 })),
    });
    await expect(page.locator(".track-value").first()).toHaveText("100%");
    expect(await edges(cells)).toEqual(before);
    // The first question is the owner's, and so is that for the last hour. The line on Overview,
    // where every test begins, may still have asked before them.
    const hour = asked.indexOf("/api/v1/server/stats/history");
    expect(asked[hour - 1]).toBe("/api/v1/server/stats");
    // From then on the page asks by itself, which keeps no session alive.
    const byItself = [...asked.slice(hour + 1), ...later];
    expect(byItself.length).toBeGreaterThan(0);
    expect(new Set(byItself)).toEqual(new Set(["/api/v1/server/stats?live=1"]));

    await page.getByRole("button", { name: /^Live/ }).click();
    const paused = await mockStats(page);
    await page.waitForTimeout(2500);
    expect(paused).toEqual([]);
    await page.getByRole("button", { name: /^Paused/ }).click();
    await expect.poll(() => paused.length).toBeGreaterThan(0);

    await hide(page, true);
    const hidden = await mockStats(page);
    await page.waitForTimeout(2500);
    expect(hidden).toEqual([]);
    await hide(page, false);
    await expect.poll(() => hidden.length).toBeGreaterThan(0);
  });

  test("say when the server is gone, keep the numbers, and come back", async ({ shellPage: page }) => {
    await mockStats(page);
    await page.goto("/stats");
    await expect(page.locator(".track-value").first()).toHaveText("12%");
    await page.route("**/api/v1/server/stats**", (route) => route.abort("connectionrefused"));
    await expect(page.getByRole("button", { name: /^Trying again/ })).toBeVisible();
    await expect(page.locator(".page-header")).toContainText("No answer from the server since 10:42:");
    await expect(page.locator(".track-value").first()).toHaveText("12%");
    await mockStats(page);
    await expect(page.getByRole("button", { name: /^Live/ })).toBeVisible({ timeout: 8000 });
  });

  test("lead to what helps when the disk is nearly full", async ({ shellPage: page }) => {
    await mockStats(page, smallStats, smallHistory);
    await mockCare(page);
    await page.goto("/stats");
    await expect(page.locator(".stats-problems p")).toHaveCount(4);
    await page.locator(".stats-problems").getByRole("button", { name: "Make room" }).first().click();
    const dialog = page.getByRole("dialog", { name: "Free up memory and disk?" });
    await expect(dialog.getByRole("checkbox", { name: "Memory" })).not.toBeChecked();
    await expect(dialog.getByRole("checkbox", { name: "Unused packages" })).toBeChecked();
    await expect(page).toHaveURL(/\/stats$/);
  });

  test("are drawn under the policy of the console, and in the colours of the system", async ({ shellPage: page }) => {
    expect(policy).toContain("script-src 'self'");
    await page.route("**/stats", async (route) => {
      if (route.request().resourceType() !== "document") {
        return route.fallback();
      }
      const response = await route.fetch();
      return route.fulfill({ response, headers: { ...response.headers(), "content-security-policy": policy ?? "" } });
    });
    const refused: string[] = [];
    page.on("console", (message) => {
      if (/Content Security Policy/.test(message.text()) && /style/.test(message.text())) {
        refused.push(message.text());
      }
    });
    await mockStats(page);
    await page.emulateMedia({ forcedColors: "active", colorScheme: "dark" });
    await page.goto("/stats");
    await expect(page.locator(".service-use tbody tr")).toHaveCount(8);
    expect(
      await page
        .locator(".share-bar > span")
        .first()
        .evaluate((bar) => bar.getBoundingClientRect().width),
    ).toBeGreaterThan(1);
    const [line, ground] = await page.evaluate(() => [
      getComputedStyle(document.querySelector(".track-line") as Element).stroke,
      getComputedStyle(document.body).backgroundColor,
    ]);
    expect(line).not.toBe(ground);
    expect(refused).toEqual([]);
  });

  test.describe("on a phone", () => {
    test.use({ hasTouch: true, viewport: { width: 360, height: 800 } });

    test("hold the moment that a finger chose until it is sent away", async ({ shellPage: page }) => {
      await mockStats(page);
      await page.goto("/stats");
      await expect(page.getByRole("slider")).toHaveAttribute("aria-valuetext", "Now");
      await page
        .locator(".track-plot")
        .first()
        .tap({ position: { x: 100, y: 30 } });
      await expect(page.locator(".track-moment")).toHaveCount(4);
      await page.getByRole("button", { name: "Back to now" }).tap();
      await expect(page.locator(".track-moment")).toHaveCount(0);
      // Every process keeps all it has to say.
      await expect(page.locator(".processes tbody tr").first()).toContainText("postgrespostgresPostgreSQL812773.9%212");
      // What is not measured ends where the numbers end.
      await mockStats(page, { ...calmStats, network: null }, freshHistory);
      await expect(page.locator(".track-reading > .muted-copy")).toHaveText("Not measured");
      const [[, word]] = await edges(page.locator(".track-reading > .muted-copy"));
      const [[, number]] = await edges(page.locator(".track-detail").first());
      expect(word).toBe(number);
      for (const button of [page.getByRole("button", { name: /^Live/ }), page.locator(".processes label").first()]) {
        expect((await button.boundingBox())?.height).toBeGreaterThanOrEqual(38);
      }
    });
  });
});

test.describe("updates and clean-up", () => {
  const states: [string, object | null, object | null, boolean][] = [
    ["waiting", waitingState, null, true],
    ["redis", redisState, null, true],
    ["redis and more", redisAndMoreState, null, true],
    ["redis held", { ...quietState, held_back: ["Redis"] }, null, true],
    ["redis unknown", redisUnknownState, careRun({ databases: true, failed: "redis_down" }), true],
    ["redis users", redisUsersState, null, true],
    ["quiet", quietState, careRun({ action: "clean", freed: 5e8 }), true],
    ["settings wait", { ...quietState, settings_wait: true }, null, true],
    ["never", null, null, true],
    ["unseen", unseenState, null, true],
    ["missing", null, null, false],
    ["foreign", foreignState, null, true],
    ["running", waitingState, running({ action: "update" }), true],
    ["failed", waitingState, careRun({ action: "restart", service: "redis", failed: "not_started" }), true],
  ];

  for (const theme of ["light", "dark"] as const) {
    test(`line up and never scroll sideways, ${theme}`, async ({ shellPage: page }) => {
      test.slow();
      await page.emulateMedia({ colorScheme: theme });
      for (const [name, state, run, available] of states) {
        await mockCare(page, state, run, available);
        await page.goto("/updates");
        await expect(page.locator("html")).toHaveAttribute("data-theme", theme);
        await expect(page.locator(".care-page .loading-line")).toHaveCount(0);
        for (const size of sizes) {
          await page.setViewportSize(size);
          const label = `${name} ${size.width}`;
          expect(await pageWidth(page), label).toBeLessThanOrEqual(size.width);
          const main = await edges(page.locator(".care-page"));
          for (const [left, right] of await edges(page.locator(".care-head, .care-rows, .service-list, .care-run"))) {
            expect([left, right], label).toEqual(main[0]);
          }
          // The actions end where the lines end.
          for (const [, right] of await edges(page.locator(".service-row > button, .care-size"))) {
            expect(right, label).toBe(main[0][1]);
          }
        }
      }
    });
  }

  test("install what was chosen, with the keyboard, and leave no password behind", async ({ shellPage: page }) => {
    const mock = await mockCare(page);
    await page.goto("/updates");
    const databases = page.getByRole("checkbox", { name: /the 3 that restart PostgreSQL and Redis/ });
    await expect(databases).not.toBeChecked();
    await page.getByRole("button", { name: "Install 11 updates" }).focus();
    await page.keyboard.press("Enter");
    const dialog = page.getByRole("dialog", { name: "Install 11 updates?" });
    await expect(dialog.getByLabel("Your Redgres password")).toBeFocused();
    await page.keyboard.press("Escape");
    await expect(dialog).toHaveCount(0);
    await expect(page.getByRole("button", { name: "Install 11 updates" })).toBeFocused();

    await databases.focus();
    await page.keyboard.press("Space");
    await page.getByRole("button", { name: "Install 14 updates" }).press("Enter");
    mock.refuse = { status: 403, json: { error: { code: "reauth_required", message: "Owner password is incorrect" } } };
    await page.keyboard.type("wrong");
    await page.keyboard.press("Enter");
    const next = page.getByRole("dialog", { name: "Install 14 updates?" });
    await expect(next.getByRole("alert")).toHaveText("Your Redgres password is incorrect.");
    await expect(next.getByLabel("Your Redgres password")).toBeFocused();
    mock.refuse = null;
    await page.keyboard.type(password);
    await page.keyboard.press("Enter");
    await expect(next).toHaveCount(0);
    expect(mock.sent.at(-1)).toEqual({
      action: "update",
      body: { plan: waitingState.plan, scope: "all", databases: true, owner_password: password },
    });

    const now = page.getByRole("region", { name: "What the server does now" });
    await expect(now).toBeInViewport();
    await expect(page.locator(".care-page")).toBeFocused();
    await expect(page.getByRole("button", { name: "Restart the server" })).toBeDisabled();
    mock.care.run = running({ action: "update", step: "installing" });
    await expect(now).toContainText("Leave the server on.");
    await now.getByRole("button", { name: "Show the output" }).click();
    await expect(now.getByLabel("Output")).toContainText("Setting up libssl3t64");
    mock.care = { available: true, state: quietState, run: careRun({ updated: 14, ended_at: new Date().toISOString() }) };
    await expect(page.getByRole("region", { name: "Last action" })).toContainText("14 updates installed.");
    await expect(page.locator(".page-header")).toContainText("Everything is up to date.");

    const kept = await page.evaluate(
      (secret) =>
        document.documentElement.outerHTML.includes(secret) ||
        JSON.stringify({ ...localStorage, ...sessionStorage }).includes(secret) ||
        location.href.includes(secret),
      password,
    );
    expect(kept).toBe(false);
  });

  test("install the patch of Redis, which lines up with the packages", async ({ shellPage: page }) => {
    const mock = await mockCare(page, redisAndMoreState);
    for (const size of sizes) {
      const label = `${size.width}`;
      await page.setViewportSize(size);
      await page.goto("/updates");
      const rows = page.getByRole("list", { name: "Updates that restart PostgreSQL and Redis" }).getByRole("listitem");
      await expect(rows.first(), label).toHaveText("Redis8.2.9 to →8.2.13Security");
      // Name, version and mark each begin where those of the packages below begin.
      const columns = await rows.evaluateAll((all) =>
        all.map((row) => [...row.children].slice(0, 2).map((cell) => Math.round(cell.getBoundingClientRect().left))),
      );
      expect(same(columns), label).toBe(1);
      const text = page.getByText(/Redis gets the patch that this Redgres was tested with/);
      const [box, list] = [await text.boundingBox(), await rows.first().boundingBox()];
      expect(box!.y + box!.height, label).toBeLessThanOrEqual(list!.y);
    }
    mock.care.state = redisState;
    await page.setViewportSize(sizes[0]);
    await page.goto("/updates");
    await page.getByText(/^Also the one that restarts Redis/).click();
    await page.getByRole("button", { name: "Install 1 update" }).click();
    const dialog = page.getByRole("dialog", { name: "Install 1 update?" });
    await expect(dialog).toContainText("Its keys and users stay");
    await dialog.getByLabel("Your Redgres password").fill(password);
    await dialog.getByRole("button", { name: "Install 1 update" }).click();
    await expect(dialog).toHaveCount(0);
    expect(mock.sent.at(-1)?.body).toMatchObject({ plan: redisState.plan, databases: true });
    mock.care.run = running({ databases: true, step: "backup" });
    await expect(page.getByRole("region", { name: "What the server does now" })).toContainText("A backup is running. The update goes on when it is done.");
    mock.care = {
      available: true,
      state: redisState,
      run: careRun({ databases: true, failed: "redis_busy", ended_at: new Date().toISOString() }),
    };
    await expect(page.getByRole("region", { name: "Last action" })).toContainText("a backup or a restore was running");
  });

  test("go to the clean-up from an update that found the disk full, new or old", async ({ shellPage: page }) => {
    for (const ended_at of [new Date().toISOString(), "2026-01-02T10:00:00Z"]) {
      await mockCare(page, waitingState, careRun({ failed: "no_space", ended_at }));
      for (const size of sizes) {
        const label = `${size.width}x${size.height} ${ended_at}`;
        await page.setViewportSize(size);
        await page.goto("/updates");
        await page.getByRole("button", { name: "Go to clean-up" }).click();
        const heading = page.getByRole("heading", { level: 2, name: "Clean-up" });
        await expect(heading, label).toBeFocused();
        await expect(heading, label).toBeInViewport({ ratio: 1 });
        expect(await clearOfBar(heading), label).toBeGreaterThanOrEqual(0);
      }
    }
  });

  test("fold 500 updates again from wherever the reader is", async ({ shellPage: page }) => {
    const packages = Array.from({ length: 500 }, (_, index) => ({ name: `package-${index}`, from: "1.0-1", to: "1.0-2", security: index % 3 === 0 }));
    await mockCare(page, { ...waitingState, packages, package_count: 812, security_count: 270 });
    for (const size of [sizes[0], sizes[1], sizes[3]]) {
      const label = `${size.width}x${size.height}`;
      await page.setViewportSize(size);
      await page.goto("/updates");
      const cut = page.getByText("The list shows the first 500 of 812 updates.");
      expect((await cut.boundingBox())!.y, label).toBeLessThan((await page.getByRole("list", { name: "Updates" }).boundingBox())!.y);
      await page.getByRole("button", { name: "Show 492 more" }).click();
      const fold = page.getByRole("button", { name: "Show fewer" });
      await expect(fold, label).toBeInViewport({ ratio: 1 });
      await page.getByText("package-250", { exact: true }).scrollIntoViewIfNeeded();
      await expect(fold, label).toBeInViewport({ ratio: 1 });
      await fold.click();
      await expect(page.getByRole("button", { name: "Show 492 more" }), label).toBeFocused();
      await expect(page.getByText("package-0", { exact: true }), label).toBeInViewport({ ratio: 1 });
      expect(await clearOfBar(page.getByText("package-0", { exact: true })), label).toBeGreaterThanOrEqual(0);
    }
  });

  test("begin the versions of both lists on one line, and say beside the choice what it leaves out", async ({ shellPage: page }) => {
    await mockCare(page);
    for (const size of sizes) {
      await page.setViewportSize(size);
      await page.goto("/updates");
      const [choice, caveat, list] = await Promise.all([
        page.locator(".care-scope").boundingBox(),
        page.getByText(/so “Security only” leaves those out/).boundingBox(),
        page.getByRole("list", { name: "Updates", exact: true }).boundingBox(),
      ]);
      expect(caveat!.y - choice!.y - choice!.height, `${size.width}`).toBeLessThanOrEqual(24);
      expect(caveat!.y, `${size.width}`).toBeLessThan(list!.y);
      if (size.width >= 1180) {
        expect(new Set((await edges(page.locator(".care-version"))).map(([left]) => left)).size, `${size.width}`).toBe(1);
      }
    }
  });

  test("wait while the server restarts, and come back by themselves", async ({ shellPage: page }) => {
    test.slow();
    const mock = await mockCare(page);
    await page.goto("/updates");
    await page.getByRole("button", { name: "Restart the server" }).click();
    await page.getByRole("dialog").getByLabel("Your Redgres password").fill(password);
    await page.getByRole("dialog").getByRole("button", { name: "Restart the server" }).click();
    await expect(page.getByRole("region", { name: "What the server does now" })).toContainText("Restarting the server");
    mock.away = true;
    await expect(page.getByRole("region", { name: "What the server does now" })).toContainText("The console is away, as expected.", { timeout: 15_000 });
    mock.away = false;
    mock.care = { available: true, state: { ...waitingState, reboot_needed: false }, run: careRun({ action: "reboot", ended_at: new Date().toISOString() }) };
    await expect(page.getByRole("region", { name: "Last action" })).toContainText("The server was restarted and is back.", { timeout: 8000 });
  });

  test("load the new console after an upgrade, and still tell the result", async ({ shellPage: page }) => {
    const mock = await mockCare(page, waitingState, running({ action: "upgrade", version: "1.4.0" }));
    await page.goto("/updates");
    await page.evaluate(() => Object.assign(window, { before: true }));
    await expect(page.getByRole("region", { name: "What the server does now" })).toContainText("Upgrading Redgres to 1.4.0");
    mock.care = { available: true, state: quietState, run: careRun({ action: "upgrade", version: "1.4.0", ended_at: new Date().toISOString() }) };
    await expect.poll(() => page.evaluate(() => "before" in window).catch(() => true)).toBe(false);
    await expect(page.getByRole("region", { name: "Last action" })).toContainText("Redgres 1.4.0 is installed.");
    await expect(page.getByText("1.4.0 is installed, the newest version.")).toBeVisible();
    expect(mock.sent).toEqual([]);
  });

  test("look by themselves after an upgrade for the patch of Redis that came with it", async ({ shellPage: page }) => {
    const upgraded = careRun({ action: "upgrade", version: "1.4.0", ended_at: new Date().toISOString() });
    const mock = await mockCare(page, { ...quietState, outdated: true }, upgraded);
    await page.goto("/updates");
    await expect(page.locator(".page-header")).toContainText("Looking for updates.");
    expect(mock.sent).toEqual([{ action: "check", body: null }]);
    mock.care = { available: true, state: { ...redisState, release: quietState.release }, run: careRun({ id: "8".repeat(32), action: "check" }) };
    await expect(page.locator(".page-header")).toContainText("1 security update is waiting.");
    await expect(page.getByRole("region", { name: "Last action" })).toContainText("Redgres 1.4.0 is installed.");
  });

  test("say the exact article for the commands", async ({ shellPage: page }) => {
    await mockCare(page, null, null, false);
    await page.goto("/updates");
    await page.getByRole("button", { name: "with commands on the server" }).click();
    await expect(page.getByRole("heading", { level: 2, name: "The same with commands" })).toBeInViewport();
  });

  test.describe("on a phone", () => {
    test.use({ hasTouch: true, viewport: { width: 360, height: 800 } });

    test("have everything within reach, and large enough to press", async ({ shellPage: page }) => {
      await mockCare(page);
      await page.goto("/updates");
      await expect(page.getByRole("button", { name: "Install 11 updates" })).toBeVisible();
      for (const button of await page.locator(".care-page :is(.primary-button, .text-button)").all()) {
        expect((await button.boundingBox())?.height).toBeGreaterThanOrEqual(44);
      }
      // The links below the notes are a row of their own, so a finger gets the room around them.
      for (const name of ["Changelog", "1.4.0 on GitHub"]) {
        const reached = await page.getByRole("link", { name }).evaluate((link) => {
          link.scrollIntoView({ block: "center" });
          const box = link.getBoundingClientRect();
          const middle = (box.top + box.bottom) / 2;
          return [middle - 20, middle + 20].map((y) => document.elementFromPoint(box.left + 6, y) === link);
        });
        expect(reached, name).toEqual([true, true]);
      }
      // The name of a part checks its box.
      await page.getByText("Downloaded packages", { exact: true }).tap();
      await expect(page.getByRole("checkbox", { name: "Downloaded packages" })).not.toBeChecked();
      await expect(page.getByRole("button", { name: /^Clean up 1\.3/ })).toBeVisible();
      await page.getByRole("button", { name: "Restart Redis" }).tap();
      await expect(page.getByRole("dialog", { name: "Restart Redis?" })).toBeInViewport();
    });
  });
});

test("Overview has the server in one line that leads on, and nothing moves when it is read", async ({ shellPage: page }) => {
  let answer = () => {};
  const waits = new Promise<void>((resolve) => (answer = resolve));
  await page.route("**/api/v1/server/stats", async (route) => {
    await waits;
    await route.fulfill({ json: calmStats });
  });
  await mockCare(page);
  for (const size of [sizes[3], sizes[0]]) {
    await page.setViewportSize(size);
    await page.goto("/");
    const line = page.getByRole("region", { name: "This server" });
    await expect(line).toBeVisible();
    if (size === sizes[3]) {
      const below = await page.locator(".overview-lower").boundingBox();
      answer();
      await expect(line).toContainText("Processor12%Memory40%Disk41.3");
      expect(await page.locator(".overview-lower").boundingBox()).toEqual(below);
    }
    await expect(line).toContainText("Processor12%");
    expect(await pageWidth(page)).toBeLessThanOrEqual(size.width);
  }
  await page.getByRole("button", { name: "7 security updates" }).click();
  await expect(page).toHaveURL(/\/updates$/);
  await page.goBack();
  await page.getByRole("region", { name: "This server" }).getByRole("button", { name: "Live stats" }).click();
  await expect(page).toHaveURL(/\/stats$/);
});

test("the time of a run counts from when the server began", async ({ shellPage: page }) => {
  await page.clock.setFixedTime(serverNow);
  await mockCare(page, waitingState, running({ action: "clean", step: "removing" }));
  await page.goto("/updates");
  await expect(page.locator(".care-run-time")).toHaveText("1:24");
});
