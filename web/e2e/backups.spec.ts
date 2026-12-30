import type { Locator, Page } from "@playwright/test";
import { statusWith } from "./alerts-data";
import {
  backup,
  backupRun,
  backups,
  backupsNow,
  everyDay,
  everySixHours,
  keptCopy,
  keptDatabase,
  keptRedis,
  longName,
  mockBackups,
  movedServer,
  nightRun,
  restored,
  restoreRun,
  severalADay,
  withoutRedisRun,
} from "./backups-data";
import { expect, interceptShellAPIs, openSetupAddress, test } from "./e2e-fixtures";

const sizes = [
  { width: 360, height: 800 },
  // A window of 1280 by 800 at 200%.
  { width: 640, height: 400 },
  { width: 768, height: 1024 },
  { width: 1180, height: 800 },
  { width: 1280, height: 800 },
  { width: 1600, height: 1000 },
];

const password = "a password only for the server";
const all = [keptDatabase, keptCopy, keptRedis];
const severalChange = { backups: severalADay, schedule: everySixHours, backup: withoutRedisRun, drop_backup_id: severalADay[2].id };
/** What a disk looks like on which two of them have to go for the next one. */
const tight = {
  free_bytes: 0.9 * 1024 ** 3,
  backups_bytes: 7.1 * 1024 ** 3,
  least_bytes: 1.5 * 1024 ** 3,
  want_bytes: 2.8 * 1024 ** 3,
  goes: [severalADay[4].id, severalADay[3].id],
};
const pageWidth = (page: Page) => page.evaluate(() => document.documentElement.scrollWidth);
const boxes = (items: Locator) =>
  items.evaluateAll((list) =>
    list.map((item) => item.getBoundingClientRect()).map(({ left, right, top, bottom }) => ({ left, right, top, bottom }) as Record<string, number>),
  );
/** How many different places these stand at, to half a pixel. */
const places = async (items: Locator, side: "left" | "right" | "top" | "bottom") =>
  new Set((await boxes(items)).map((box) => Math.round(box[side] * 2) / 2)).size;

/** Where the words themselves begin, whatever box they stand in. */
const wordTops = (items: Locator) =>
  items.evaluateAll((list) => [
    ...new Set(
      list.map((item) => {
        const words = document.createRange();
        words.selectNodeContents(item);
        return Math.round(words.getBoundingClientRect().top);
      }),
    ),
  ]);

const row = (page: Page, when: string) => page.locator(".backup-list > li").filter({ hasText: when });
const now = (page: Page) => page.getByRole("region", { name: "What the server does now" });

test.beforeEach(async ({ page }) => {
  await page.clock.install({ time: new Date(backupsNow) });
});

for (const theme of ["light", "dark"] as const) {
  test(`the page lines up and never scrolls sideways, ${theme}`, async ({ shellPage: page }) => {
    await mockBackups(page, { kept: all, restore: restored });
    await page.emulateMedia({ colorScheme: theme });
    for (const size of sizes) {
      const label = `${size.width}`;
      await page.setViewportSize(size);
      await page.goto("/backups");
      await expect(page.locator("html")).toHaveAttribute("data-theme", theme);
      await expect(page.locator(".backup-list > li")).toHaveCount(backups.length);
      expect(await pageWidth(page), label).toBeLessThanOrEqual(size.width);
      // The parts of the page begin and end on two lines.
      const parts = page.locator(".care-run, .backup-facts, .backup-kept, .backup-list");
      expect([await places(parts, "left"), await places(parts, "right")], label).toEqual([1, 1]);
      // Each button has one place in every row, also where another one is missing.
      for (const name of ["restore", "download", "delete"]) {
        expect(await places(page.locator(`.backup-act-${name}`), "left"), `${name} at ${label}`).toBe(1);
      }
      const facts = page.locator(".backup-facts > div");
      const [columns, lines] = size.width < 768 ? [1, 4] : size.width < 1600 ? [2, 2] : [4, 1];
      expect([await places(facts, "left"), await places(facts, "top")], label).toEqual([columns, lines]);
      // What belongs to one backup stands on one line.
      if (size.width >= 768) {
        for (const item of await page.locator(".backup-list > li").all()) {
          expect(await wordTops(item.locator("h3, .metric > span:last-child")), label).toHaveLength(1);
        }
      }
      // The newest good one cannot be deleted, so the measure is the one after it.
      const ends = await row(page, "Yesterday, 16:20").evaluate((item) => {
        const box = (selector: string, side: "left" | "right") => {
          const words = document.createRange();
          words.selectNodeContents(item.querySelector(selector)!);
          return words.getBoundingClientRect()[side];
        };
        return {
          delete: item.getBoundingClientRect().right - box(".backup-act-delete", "right"),
          restore: box(".backup-act-restore", "left") - box(":scope > p > span:last-child", "left"),
          apart:
            item.querySelector(".backup-act-delete")!.getBoundingClientRect().left - item.querySelector(".backup-act-download")!.getBoundingClientRect().right,
        };
      });
      if (size.width >= 1280) {
        // The words of the last button end where the line above them does.
        expect(ends.delete, label).toBeCloseTo(0, 0);
      } else if (size.width >= 768) {
        // On a line of their own, the words of the first one begin where the words above them do.
        expect(ends.restore, label).toBeCloseTo(0, 0);
      } else {
        // The one that deletes is not beside the others, where a thumb slips.
        expect(ends.apart, label).toBeGreaterThan(24);
      }
    }
  });
}

test("a server with several backups a day says what each one lacks, and still lines up", async ({ shellPage: page }) => {
  await mockBackups(page, severalChange);
  for (const size of sizes) {
    const label = `${size.width}`;
    await page.setViewportSize(size);
    await page.goto("/backups");
    await expect(page.locator(".backup-list > li")).toHaveCount(severalADay.length);
    expect(await pageWidth(page), label).toBeLessThanOrEqual(size.width);
    for (const name of ["restore", "download", "delete"]) {
      expect(await places(page.locator(`.backup-act-${name}`), "left"), `${name} at ${label}`).toBe(1);
    }
    // The note under a value takes nothing from its neighbours.
    const beyond = await page
      .locator(".backup-row p, .backup-row p > span, .backup-row p > span > span")
      .evaluateAll((all) =>
        all.filter((one) => one.getBoundingClientRect().right > one.closest(".backup-row")!.getBoundingClientRect().right + 0.5).map((one) => one.textContent),
      );
    expect(beyond, label).toEqual([]);
    const rows = await boxes(page.locator(".backup-list > li"));
    expect(
      rows.slice(1).every((one, index) => one.top >= rows[index].bottom - 0.5),
      label,
    ).toBe(true);
  }
  const last = page.getByRole("region", { name: "What happened last" });
  await expect(last).toContainText("The backup is done, but without Redis.");
  await expect(last).toContainText("It did not run or did not answer.");
  await expect(row(page, "Today, 14:06")).toContainText("12 databases");
  await expect(row(page, "Today, 14:06")).toContainText("Without Redis");
  await expect(row(page, "Yesterday, 16:20")).toContainText("Not enough room for the test");
  await expect(row(page, "Yesterday, 02:08")).toContainText("Passed for 11 of 12");
  await expect(page.locator(".backup-facts > div").last()).toContainText("Every 6\u00a0hours");
  await expect(page.locator(".backup-outside")).toContainText("legacy_shop was made by hand. A download is without it, so it does not come to a new server.");
});

test("a warning and a panel are one kind of box, and their words begin on one line", async ({ shellPage: page }) => {
  await mockBackups(page, { postgres: null, backup: backupRun });
  for (const width of [360, 768, 1280, 1600]) {
    await page.setViewportSize({ width, height: 800 });
    await page.goto("/backups");
    await expect(page.locator(".backup-page > .form-warning")).toBeVisible();
    const looks = await page.locator(".backup-page > .form-warning, .backup-page > .care-run").evaluateAll((all) =>
      all.map((box) => {
        const words = document.createRange();
        words.selectNodeContents(box.querySelector(".care-run-title > span") ?? box);
        const { left, right } = box.getBoundingClientRect();
        return [left, right, words.getBoundingClientRect().left, getComputedStyle(box).borderRadius].join(" ");
      }),
    );
    expect(looks, `${width}`).toHaveLength(2);
    expect(new Set(looks).size, `${width}: ${looks.join(" / ")}`).toBe(1);
  }
});

const inBerlin = { ...everyDay, zone: "Europe/Berlin", offset_minutes: 60, next_at: "2026-12-26T01:30:00Z" };

for (const [state, schedule] of Object.entries({ on: everyDay, "on in Berlin": inBerlin, off: { ...everyDay, enabled: false, next_at: null } })) {
  test(`nothing moves when the answer of the server comes, automatic backups ${state}`, async ({ shellPage: page }) => {
    await mockBackups(page, { schedule });
    let go = () => {};
    await page.route(/\/api\/v1\/backups(\?.*)?$/, async (route) => {
      await new Promise<void>((resolve) => (go = resolve));
      await route.fallback();
    });
    const facts = page.locator(".backup-facts");
    for (const width of [360, 390, 768, 1280, 1600]) {
      await page.setViewportSize({ width, height: 800 });
      await page.goto("/backups");
      await expect(page.locator(".backup-facts[aria-hidden]")).toBeVisible();
      const before = await facts.boundingBox();
      go();
      await expect(page.locator(".backup-list")).toBeVisible();
      expect(await facts.boundingBox(), `${width}`).toEqual(before);
    }
  });
}

test("the longest words about the schedule stand on one line", async ({ shellPage: page }) => {
  const server = await mockBackups(page);
  const fact = page.locator(".backup-facts > div").last();
  const days = everyDay.days.filter((day) => day !== "wed");
  for (const schedule of [
    { ...everyDay, days },
    { ...inBerlin, days },
    { ...everyDay, enabled: false, next_at: null },
  ]) {
    server.body.schedule = schedule;
    for (const width of [360, 768, 1024, 1280, 1440, 1600]) {
      await page.setViewportSize({ width, height: 800 });
      await page.goto("/backups");
      await expect(fact).toContainText(schedule.enabled ? "Every day except Wednesday at" : "Only when you choose Back up now.");
      for (const words of [fact.locator("dd > span"), fact.locator(".backup-detail")]) {
        const lines = await words.evaluate((node) => node.getBoundingClientRect().height / parseFloat(getComputedStyle(node).lineHeight));
        expect(lines, `${width}: ${await words.textContent()}`).toBeLessThan(1.5);
      }
    }
  }
  // The command has more room to take, and stays inside its place.
  server.body.schedule = { ...everyDay, stopped: true, next_at: null };
  for (const width of [360, 768, 1024, 1600]) {
    await page.setViewportSize({ width, height: 800 });
    await page.goto("/backups");
    await expect(fact.getByRole("button", { name: "Copy the command that turns automatic backups on" })).toBeVisible();
    expect(await pageWidth(page), `${width}`).toBeLessThanOrEqual(width);
    const [place, command] = [await fact.boundingBox(), await fact.locator(".command-line").boundingBox()];
    expect(command!.x + command!.width, `${width}`).toBeLessThanOrEqual(place!.x + place!.width + 0.5);
  }
});

test("the parts of a box about a connection that is not encrypted stand equally far apart", async ({ shellPage: page }) => {
  await mockBackups(page, {});
  await openSetupAddress(page, "/backups");
  await page.getByRole("button", { name: "Upload a backup" }).click();
  const parts = await boxes(page.locator(".backup-refusal > *"));
  expect(parts.length).toBeGreaterThan(3);
  const gaps = parts.slice(1).map((part, index) => Math.round(part.top - parts[index].bottom));
  expect(new Set(gaps).size, gaps.join(", ")).toBe(1);
});

test("the button that deletes a backup has the colour of danger on every width", async ({ shellPage: page }) => {
  await mockBackups(page, { kept: [keptDatabase] });
  await page.goto("/backups");
  const colour = (item: Locator) => item.evaluate((node) => getComputedStyle(node).color);
  const danger = await colour(page.locator(".backup-kept-actions > .danger-button"));
  for (const width of [360, 768, 1280]) {
    await page.setViewportSize({ width, height: 800 });
    expect(await colour(page.locator(".backup-act-delete").first()), `${width}`).toBe(danger);
    expect(await colour(page.locator(".backup-act-download").first()), `${width}`).not.toBe(danger);
  }
});

test("the longest name wraps in everything that says one", async ({ shellPage: page }) => {
  const databases = [
    { name: longName, size_bytes: 1024, test: "failed" as const, restore: "" },
    { name: "crm", size_bytes: 1024, test: "passed" as const, restore: "" },
  ];
  const missing = [{ name: longName, reason: "dump_failed" }];
  const ended = { ...nightRun, started_at: "2026-12-25T14:03:02Z", ended_at: "2026-12-25T14:09:10Z" };
  const cases: Parameters<typeof mockBackups>[1][] = [
    // The warning, the row of the backup, what was kept and what was deleted.
    {
      backups: [{ ...backups[0], missing }],
      kept: [{ ...keptDatabase, of: longName, name: longName }],
      deleted: [{ name: longName, backup_id: backups[0].id, at: backupsNow, until: backupsNow }],
    },
    { backups: [{ ...backups[0], test: "failed", databases }] },
    // The panels.
    {
      backup: ended,
      backups: [{ ...backups[0], missing }],
      restore: { ...restored, database: longName, name: longName, failed: "extension_missing", detail: longName },
    },
    { backup: ended, backups: [{ ...backups[0], test: "failed", databases }], restore: { ...restored, database: longName, name: longName } },
    {
      backups: [backups[0]],
      restore: {
        ...restored,
        left_out: [
          { kind: "ACL", name: `SCHEMA ${longName}` },
          { kind: "EVENT TRIGGER", name: longName },
        ],
        left_count: 2,
      },
    },
    { backups: [backups[0]], restore: { ...restored, action: "delete", kept_name: longName, failed: "in_use", detail: `SUBSCRIPTION ${longName}` } },
  ];
  await page.setViewportSize({ width: 360, height: 800 });
  for (const [index, change] of cases.entries()) {
    await mockBackups(page, change);
    await page.goto("/backups");
    await expect(page.locator(".backup-list > li")).toHaveCount(1);
    expect(await pageWidth(page), `${index}`).toBeLessThanOrEqual(360);
    // Nothing is cut off either.
    const cut = await page
      .locator("main :is(p, h3, dd, span)")
      .evaluateAll((all) =>
        all.filter((one) => one.getBoundingClientRect().width > 2 && one.getBoundingClientRect().right > window.innerWidth).map((one) => one.textContent),
      );
    expect(cut, `${index}`).toEqual([]);
  }
});

test("what did not come back is named, and the page leads to the way to add it", async ({ shellPage: page }) => {
  const left_out = ["audit_ddl", "log_drops", "no_big_locks", "keep_owner", "ask_first"].map((name) => ({ kind: "EVENT TRIGGER", name }));
  await mockBackups(page, { restore: { ...restored, left_out: [...left_out, { kind: "ACL", name: "SCHEMA reports" }], left_count: 6 } });
  for (const width of [360, 1280]) {
    await page.setViewportSize({ width, height: 800 });
    await page.goto("/backups");
    const last = page.getByRole("region", { name: "What happened last" });
    await expect(last).toContainText("Event trigger audit_ddl, event trigger log_drops, event trigger no_big_locks and 2 more did not come back.");
    await last.getByRole("button", { name: "2 more" }).focus();
    await page.keyboard.press("Enter");
    await expect(last).toContainText("event trigger keep_owner and event trigger ask_first did not come back.");
    // The next Tab goes on from there.
    await page.keyboard.press("Tab");
    await expect(last.getByRole("button", { name: "How to add them" })).toBeFocused();
    expect(await pageWidth(page), `${width}`).toBeLessThanOrEqual(width);
    await page.keyboard.press("Enter");
    await expect(page.getByRole("heading", { level: 2, name: "What does not come back" })).toBeInViewport({ ratio: 1 });
  }
});

test("the page stands and says what is missing when PostgreSQL and the disk do not answer", async ({ shellPage: page }) => {
  const server = await mockBackups(page, { postgres: null, room: null, deleted: [], kept: [] });
  const problems: string[] = [];
  page.on("pageerror", (error) => problems.push(error.message));
  await page.goto("/backups");
  await expect(page.locator(".backup-list > li")).toHaveCount(backups.length);
  await expect(page.getByText("PostgreSQL does not answer, so no database can be restored right now. This page keeps asking.")).toBeVisible();
  await page.getByRole("button", { name: /^Restore from the backup of today/ }).click();
  const dialog = page.getByRole("dialog", { name: "Restore from a backup" });
  await dialog.getByLabel("What", { exact: true }).selectOption("database storefront");
  await expect(dialog.getByLabel("Your Redgres password")).toHaveCount(0);
  server.body.postgres = { version: "19.0", ready: true, needed: "19.0" };
  await page.clock.runFor(11_000);
  await expect(dialog.getByLabel("Your Redgres password")).toBeVisible();
  expect(problems).toEqual([]);
});

test("the keyboard stays where the button was that a run takes away", async ({ shellPage: page }) => {
  const server = await mockBackups(page, { backup: backupRun });
  await page.goto("/backups");
  await page.getByRole("button", { name: "Stop the backup" }).focus();
  await page.keyboard.press("Enter");
  await expect(now(page).getByRole("status")).toContainText("Stopping.");
  server.body.backup = { ...backupRun, running: false, ended_at: backupsNow, failed: "cancelled" };
  await page.clock.runFor(4_000);
  await expect(page.getByRole("region", { name: "What happened last" })).toBeFocused();
  // The next Tab goes on from there, and not from the top of the page.
  await page.keyboard.press("Tab");
  await expect(page.getByRole("button", { name: "Download the newest" })).toBeFocused();
});

test.describe("on a phone", () => {
  test.use({ hasTouch: true, viewport: { width: 360, height: 800 } });

  test("every button is large enough to press", async ({ shellPage: page }) => {
    await mockBackups(page, { kept: all });
    await page.goto("/backups");
    await expect(page.locator(".backup-list > li")).toHaveCount(backups.length);
    for (const button of await page.locator("main button:not(.link-button)").all()) {
      expect((await button.boundingBox())!.height, (await button.textContent()) ?? "").toBeGreaterThanOrEqual(44);
    }
    // In both lists the one that deletes stands at the right edge, away from the others.
    for (const actions of await page.locator(".backup-kept-actions, .backup-actions").filter({ hasText: "Delete" }).all()) {
      const [edge, last, before] = [
        await actions.boundingBox(),
        await actions.locator("button").last().boundingBox(),
        await actions.locator("button").nth(-2).boundingBox(),
      ];
      expect(edge!.x + edge!.width).toBeCloseTo(last!.x + last!.width, 0);
      expect(last!.x - before!.x - before!.width).toBeGreaterThan(24);
    }
  });

  test("what was started far below stands in view at the top", async ({ shellPage: page }) => {
    const server = await mockBackups(page);
    server.answer = (path) => ({ json: path.endsWith("/download") ? { ticket: "one-use", name: "a.age", size_bytes: 3 } : { id: "7".repeat(32) } });
    await page.route("**/api/v1/backups/download/one-use", (route) => route.abort());
    await page.goto("/backups");
    const button = row(page, "22 Dec").getByRole("button", { name: /^Download/ });
    await button.click();
    const dialog = page.getByRole("dialog");
    await dialog.getByLabel("Password for the file").fill("correct horse battery");
    await dialog.getByLabel("Your Redgres password").fill(password);
    await page.keyboard.press("Enter");
    await expect(now(page)).toContainText("Your browser saves a.age");
    await expect(now(page)).toBeInViewport({ ratio: 1 });
    await expect(page.getByRole("heading", { level: 1 })).toBeInViewport({ ratio: 1 });
    await expect(page.locator(".backup-page")).toBeFocused();
    // Both ways to a second download show that they are off.
    for (const off of [button, page.getByRole("button", { name: "Download the newest" })]) {
      await expect(off).toHaveAttribute("aria-disabled", "true");
      expect(Number(await off.evaluate((node) => getComputedStyle(node).opacity))).toBeLessThan(0.6);
    }

    await page.getByRole("button", { name: "Bring it back: shop_old" }).click();
    await dialog.getByLabel("Your Redgres password").fill(password);
    await page.keyboard.press("Enter");
    await expect(now(page).filter({ hasText: "Restoring shop_old" })).toBeInViewport({ ratio: 1 });
    await expect(page.getByRole("heading", { level: 1 })).toBeInViewport({ ratio: 1 });
  });
});

test.describe("a backup ends while a restore is chosen, and what comes back is what the lists show", { tag: "@browsers" }, () => {
  /** Opens the dialog with this database chosen. `end` lets a backup end, whose first database stands above all others. */
  async function choose(page: Page) {
    const server = await mockBackups(page, { backup: backupRun });
    await page.goto("/backups");
    await row(page, "Today, 02:41")
      .getByRole("button", { name: /^Restore/ })
      .focus();
    await page.keyboard.press("Enter");
    const dialog = page.getByRole("dialog", { name: "Restore from a backup" });
    const [what, from] = [dialog.getByLabel("What", { exact: true }), dialog.getByLabel("From", { exact: true })];
    await expect(what).toBeFocused();
    await page.keyboard.type("storefront");
    await expect(what).toHaveValue("database storefront");
    const fresh = backup(40, "2026-12-25T14:10:50Z", { by: "owner" });
    fresh.databases = [{ name: "aa_new", size_bytes: 1024, test: "passed", restore: "" }, ...fresh.databases];
    const end = async () => {
      server.body = { ...server.body, backup: { ...backupRun, running: false, ended_at: backupsNow, backup_id: fresh.id }, backups: [fresh, ...backups] };
      await page.clock.runFor(5_000);
      await expect(dialog.getByText("This waits for the backup that is running.")).toHaveCount(0);
      // So that the next letter begins a new word.
      await page.waitForTimeout(1_200);
    };
    const send = async () => {
      const shown = { backup_id: await from.inputValue(), database: (await what.inputValue()).replace("database ", "") };
      await dialog.getByLabel("Your Redgres password").fill(password);
      await page.keyboard.press("Enter");
      await expect.poll(() => server.sent.length).toBe(1);
      expect(server.sent[0].body).toMatchObject(shown);
      return shown;
    };
    return { what, from, fresh, end, send };
  }

  test("in From", async ({ shellPage: page }) => {
    const { from, fresh, end, send } = await choose(page);
    await page.keyboard.press("Tab");
    await expect(from).toBeFocused();
    await end();
    // The entry at this place is still the one that was there.
    await page.keyboard.press("T");
    await expect(from).toHaveValue(backups[0].id);
    // The new one is there for whoever comes back to the list.
    await page.keyboard.press("Tab");
    await expect(from.locator("option").first()).toHaveAttribute("value", fresh.id);
    await expect(from).toHaveValue(backups[0].id);
    await page.keyboard.press("Shift+Tab");
    await expect(from).toBeFocused();
    await page.keyboard.press("T");
    await expect(from).toHaveValue(fresh.id);
    expect(await send()).toEqual({ backup_id: fresh.id, database: "storefront" });
  });

  test("in What", async ({ shellPage: page }) => {
    const { what, from, end, send } = await choose(page);
    await end();
    // The one above storefront, which is only in an older backup.
    await page.keyboard.type("shop");
    await expect(what).toHaveValue("database shop_old");
    await expect(from).toHaveValue(backups[4].id);
    expect(await send()).toEqual({ backup_id: backups[4].id, database: "shop_old" });
  });
});

test("a database is restored with the keyboard alone", { tag: "@browsers" }, async ({ shellPage: page }) => {
  const server = await mockBackups(page);
  await page.goto("/backups");
  const opener = row(page, "Yesterday, 16:20").getByRole("button", { name: /^Restore/ });
  await opener.focus();
  await page.keyboard.press("Enter");
  const dialog = page.getByRole("dialog", { name: "Restore from a backup" });
  await expect(dialog.getByLabel("What", { exact: true })).toBeFocused();
  await page.keyboard.press("Escape");
  await expect(dialog).toHaveCount(0);
  await expect(opener).toBeFocused();

  await page.keyboard.press("Enter");
  await expect(dialog.getByLabel("What", { exact: true })).toBeFocused();
  await page.keyboard.type("storefront");
  await page.keyboard.press("Tab");
  await expect(dialog.getByLabel("From", { exact: true })).toBeFocused();
  await expect(dialog.getByLabel("From", { exact: true })).toHaveValue(backups[1].id);
  await page.keyboard.press("Tab");
  await expect(dialog.getByRole("radio", { name: "Beside the present database" })).toBeFocused();
  await page.keyboard.press("ArrowDown");
  await expect(dialog.getByRole("radio", { name: "In place of the present database" })).toBeChecked();
  await page.keyboard.press("Tab");
  await expect(dialog.getByLabel("Your Redgres password")).toBeFocused();
  await page.keyboard.type(password);
  await page.keyboard.press("Enter");
  await expect(dialog).toHaveCount(0);
  expect(server.sent).toEqual([
    {
      method: "POST",
      path: "/restore",
      body: { backup_id: backups[1].id, what: "database", database: "storefront", way: "replace", owner_password: password },
    },
  ]);
  // On a slow computer the page asks again before the test looks.
  server.body.restore = { ...restoreRun, id: "0".repeat(30) + "32" };
  await expect(now(page)).toContainText("Restoring storefront");
  await expect(now(page)).toBeInViewport({ ratio: 1 });

  // The service restarts meanwhile, and the page goes on by itself.
  server.away = true;
  // On a slow computer the clock runs ahead of the answers, so it goes on until the page knows of the first one.
  await expect(async () => {
    await page.clock.runFor(2_000);
    await expect(now(page)).toContainText("The server does not answer right now", { timeout: 500 });
  }).toPass();
  server.away = false;
  server.body.restore = { ...server.body.restore, step: "exchanging", can_stop: false };
  await page.clock.runFor(4_000);
  await expect(now(page).getByRole("status")).toContainText("Exchanging the databases. Your application is away for some seconds.");
  server.body.kept = [keptDatabase];
  server.body.restore = {
    ...server.body.restore,
    running: false,
    started_at: "2026-12-25T14:11:02Z",
    ended_at: "2026-12-25T14:11:15Z",
    kept_name: keptDatabase.name,
  };
  await page.clock.runFor(2_000);
  await expect(page.getByRole("region", { name: "What happened last" })).toContainText("storefront is back as it was today, 02:41 UTC.");
  // It is there after a reload as well, with the way back.
  await page.reload();
  await expect(page.getByRole("region", { name: "What happened last" })).toContainText("storefront is back");
  await page.getByRole("button", { name: "Undo the restore of storefront" }).click();
  await expect(page.getByRole("dialog", { name: "Undo this restore?" })).toBeVisible();
});

test("the days of the backups are chosen with the keyboard alone, and the page shows them at once", async ({ shellPage: page }) => {
  const server = await mockBackups(page);
  await page.setViewportSize({ width: 390, height: 844 });
  await page.goto("/backups");
  const opener = page.getByRole("button", { name: "Change automatic backups" });
  await opener.focus();
  await page.keyboard.press("Enter");
  const dialog = page.getByRole("dialog", { name: "Automatic backups" });
  await expect(dialog.getByRole("radio", { name: "On" })).toBeFocused();
  // Seven of the same size in one row, and none too small for a thumb.
  const days = dialog.locator(".backup-days label");
  await expect(days).toHaveText(["Mon", "Tue", "Wed", "Thu", "Fri", "Sat", "Sun"]);
  expect([await places(days, "top"), await places(days, "bottom"), await places(days, "left")]).toEqual([1, 1, 7]);
  for (const { left, right, top, bottom } of await boxes(days)) {
    expect(Math.min(right - left, bottom - top)).toBeGreaterThanOrEqual(40);
  }

  await page.keyboard.press("Tab");
  await expect(dialog.getByRole("checkbox", { name: "Monday" })).toBeFocused();
  await expect(days.first()).toHaveCSS("outline-style", "solid");
  for (const name of ["Tuesday", "Wednesday", "Thursday", "Friday", "Saturday", "Sunday"]) {
    await page.keyboard.press("Tab");
    await expect(dialog.getByRole("checkbox", { name })).toBeFocused();
    if (name !== "Wednesday" && name !== "Friday") {
      await page.keyboard.press("Space");
      await expect(dialog.getByRole("checkbox", { name })).not.toBeChecked();
    }
  }
  await expect(dialog.getByText("Mon, Wed, Fri", { exact: true })).toBeVisible();
  await page.keyboard.press("Tab");
  await expect(dialog.getByLabel("How often on such a day")).toBeFocused();
  await page.keyboard.press("Tab");
  await expect(dialog.getByLabel("Time")).toBeFocused();
  await page.keyboard.type("14:00");
  await page.keyboard.press("Tab");
  await expect(dialog.getByLabel("Keep backups for")).toBeFocused();
  await page.keyboard.type("30");
  await page.keyboard.press("Tab");
  await expect(dialog.getByLabel("Your Redgres password")).toBeFocused();
  await page.keyboard.type(password);

  const schedule = { ...everyDay, days: ["mon", "wed", "fri"] as typeof everyDay.days, time: "14:00", next_at: "2026-12-28T14:00:00Z" };
  server.answer = () => {
    Object.assign(server.body, { schedule, keep_days: 30 });
    return { json: { schedule, keep_days: 30 } };
  };
  await page.keyboard.press("Enter");
  await expect(dialog).toHaveCount(0);
  await expect(opener).toBeFocused();
  expect(server.sent).toEqual([
    {
      method: "PUT",
      path: "/schedule",
      body: { enabled: true, days: ["mon", "wed", "fri"], time: "14:00", every: 0, keep_days: 30, owner_password: password },
    },
  ]);
  await expect(page.locator(".backup-facts > div").last()).toContainText(/Mon, Wed, Fri at\s14:00Next: 28 Dec, 14:00\sUTC\. Change/);
  await expect(page.getByText(/one for each of the last 30 days/)).toBeVisible();
});

test("several backups a day are chosen with their times in sight", async ({ shellPage: page }) => {
  const server = await mockBackups(page);
  server.answer = () => {
    Object.assign(server.body, { schedule: everySixHours, keep_days: 7 });
    return { json: { schedule: everySixHours, keep_days: 7 } };
  };
  for (const size of sizes) {
    await page.setViewportSize(size);
    await page.goto("/backups");
    await page.getByRole("button", { name: "Change automatic backups" }).click();
    const dialog = page.getByRole("dialog", { name: "Automatic backups" });
    await dialog.getByLabel("How often on such a day").selectOption({ label: "Every 6 hours" });
    await dialog.getByLabel("Counted from").selectOption("02:00");
    await expect(dialog).toContainText("At 02:00, 08:00, 14:00 and 20:00. The one at 02:00 is also restored as a test.");
    await dialog.getByLabel("How often on such a day").selectOption({ label: "Every hour" });
    await expect(dialog).toContainText("24 a day, the first at 00:00.");
    await dialog.getByLabel("How often on such a day").selectOption({ label: "Every 6 hours" });
    expect(await dialog.evaluate((box) => box.scrollWidth - box.clientWidth), `${size.width}`).toBeLessThanOrEqual(0);
    await dialog.getByLabel("Your Redgres password").fill(password);
    const save = dialog.getByRole("button", { name: "Save" });
    await save.scrollIntoViewIfNeeded();
    await expect(save, `${size.width}`).toBeInViewport({ ratio: 1 });
  }
  await page.keyboard.press("Enter");
  await expect(page.getByRole("dialog")).toHaveCount(0);
  expect(server.sent).toEqual([
    { method: "PUT", path: "/schedule", body: { enabled: true, days: everyDay.days, time: "02:00", every: 6, keep_days: 7, owner_password: password } },
  ]);
  await expect(page.locator(".backup-facts > div").last()).toContainText("Every 6\u00a0hours");
});

test("what goes to make room is read before anything is deleted", async ({ shellPage: page }) => {
  const server = await mockBackups(page, { ...severalChange, room: tight });
  for (const size of sizes) {
    await page.setViewportSize(size);
    await page.goto("/backups");
    await page.getByRole("button", { name: "Back up now" }).click();
    const dialog = page.getByRole("dialog", { name: "Delete backups to make room?" });
    await expect(dialog.getByRole("listitem")).toHaveText([/^Yesterday, 20:05/, /^Yesterday, 16:20/]);
    await expect(dialog).toContainText("The newest one that passed its test stays, and the last good one of each database.");
    expect(await dialog.evaluate((box) => box.scrollWidth - box.clientWidth), `${size.width}`).toBeLessThanOrEqual(0);
    await dialog.getByLabel("Your Redgres password").fill(password);
    const button = dialog.getByRole("button", { name: "Delete and back up" });
    await button.scrollIntoViewIfNeeded();
    await expect(button, `${size.width}`).toBeInViewport({ ratio: 1 });
    // Not even the backup saves without them, so there is no second way.
    await expect(dialog.getByRole("button", { name: "Delete nothing and skip the test" })).toHaveCount(0);
  }
  // Nothing was asked of the server until now.
  expect(server.sent).toEqual([]);
  await page.keyboard.press("Enter");
  await expect(page.getByRole("dialog")).toHaveCount(0);
  expect(server.sent).toEqual([{ method: "POST", path: "/run", body: { remove: [severalADay[3].id, severalADay[4].id], owner_password: password } }]);
});

test("with room for the backup alone, the owner may keep all of them and go without the test", async ({ shellPage: page }) => {
  const server = await mockBackups(page, { ...severalChange, room: { ...tight, free_bytes: 1.9 * 1024 ** 3, goes: [severalADay[4].id] } });
  await page.goto("/backups");
  await page.getByRole("button", { name: "Back up now", disabled: false }).focus();
  await page.keyboard.press("Enter");
  const dialog = page.getByRole("dialog", { name: "Delete a backup to make room?" });
  await expect(dialog.getByRole("listitem")).toHaveCount(1);
  await dialog.getByRole("button", { name: "Delete nothing and skip the test" }).focus();
  await page.keyboard.press("Enter");
  await expect(dialog).toHaveCount(0);
  expect(server.sent.map(({ method, path }) => `${method} ${path}`)).toEqual(["POST /run"]);
  expect(JSON.stringify(server.sent[0].body ?? {})).not.toContain("remove");
});

test("a chosen day is told from the others when the system draws the colours", async ({ shellPage: page }) => {
  await page.emulateMedia({ forcedColors: "active" });
  await mockBackups(page, { schedule: { ...everyDay, days: ["mon"] } });
  await page.goto("/backups");
  await page.getByRole("button", { name: "Change automatic backups" }).click();
  const look = (name: string) =>
    page.locator(".backup-days label", { hasText: name }).evaluate((node) => {
      const { backgroundColor, color } = getComputedStyle(node);
      return [backgroundColor, color].join(" on ");
    });
  expect(await look("Mon")).not.toBe(await look("Tue"));
  // The ring around what has the focus, also when that is chosen.
  const dialog = page.getByRole("dialog", { name: "Automatic backups" });
  const ground = await dialog.evaluate((node) => getComputedStyle(node).backgroundColor);
  await page.keyboard.press("Tab");
  await expect(dialog.getByRole("checkbox", { name: "Monday" })).toBeFocused();
  for (const label of [dialog.locator(".backup-days label").first(), dialog.locator(".backup-switch label").first()]) {
    await label.locator("input").focus();
    await expect(label).toHaveCSS("outline-style", "solid");
    await expect(label).not.toHaveCSS("outline-color", ground);
  }
});

test("off changes no place in the window, and the keyboard goes round to what is chosen", async ({ shellPage: page }) => {
  // Without the movement with which a window opens.
  await page.emulateMedia({ reducedMotion: "reduce" });
  await mockBackups(page);
  for (const width of [390, 1280]) {
    await page.setViewportSize({ width, height: 844 });
    await page.goto("/backups");
    await page.getByRole("button", { name: "Change automatic backups" }).click();
    const dialog = page.getByRole("dialog", { name: "Automatic backups" });
    const places = () => boxes(dialog.locator("label, select, button, p, input[type=password]"));
    const before = await places();
    await dialog.getByText("Off", { exact: true }).click();
    await expect(dialog.getByText("Nothing is backed up by itself. What is there stays.")).toBeVisible();
    await dialog.getByLabel("Keep backups for").selectOption("3");
    await expect(dialog.getByText("Older backups are deleted with the next one.")).toBeVisible();
    // "Turn off" is longer than "Save", so the last button may begin elsewhere on its line.
    const lines = (all: typeof before) => all.map(({ top, bottom }) => [top, bottom].map(Math.round).join(" "));
    expect(lines(await places()), `${width}`).toEqual(lines(before));

    await dialog.getByRole("button", { name: "Cancel" }).focus();
    await page.keyboard.press("Tab");
    await expect(dialog.getByRole("radio", { name: "Off" })).toBeFocused();
    await page.keyboard.press("Shift+Tab");
    await expect(dialog.getByRole("button", { name: "Cancel" })).toBeFocused();
  }
});

for (const size of sizes) {
  test(`every window fits ${size.width} by ${size.height}, with its button in reach`, async ({ shellPage: page }) => {
    await mockBackups(page, { kept: all, backup: backupRun });
    const windows: [string, () => Promise<unknown>][] = [
      [
        "Restore from a backup",
        async () => {
          await page.getByRole("button", { name: /^Restore from the backup of today/ }).click();
          await page.getByRole("dialog").getByLabel("What", { exact: true }).selectOption("database storefront");
        },
      ],
      ["Download this backup?", () => page.getByRole("button", { name: /^Download the backup of today/ }).click()],
      ["Upload a backup", () => page.getByRole("button", { name: "Upload a backup" }).click()],
      ["Undo this restore?", () => page.getByRole("button", { name: "Undo the restore of storefront" }).click()],
      ["Automatic backups", () => page.getByRole("button", { name: "Change automatic backups" }).click()],
      ["Delete the kept database?", () => page.getByRole("button", { name: `Delete ${keptDatabase.name}` }).click()],
    ];
    await page.setViewportSize(size);
    await page.goto("/backups");
    for (const [title, open] of windows) {
      await open();
      const dialog = page.getByRole("dialog", { name: title });
      await expect(dialog, title).toBeVisible();
      expect(await dialog.evaluate((box) => box.scrollWidth - box.clientWidth), title).toBeLessThanOrEqual(0);
      const fields = dialog.locator("input:not([type=radio], [type=checkbox], [type=file]), select");
      // Every field begins and ends where the others do.
      expect([await places(fields, "left"), await places(fields, "right")], title).toEqual([1, 1]);
      await dialog.getByLabel("Your Redgres password").fill(password);
      const buttons = dialog.locator(".form-buttons > button");
      await buttons.last().scrollIntoViewIfNeeded();
      await expect(buttons.last(), title).toBeInViewport({ ratio: 1 });
      await dialog.getByRole("button", { name: "Cancel" }).click();
      await expect(dialog).toHaveCount(0);
    }
  });
}

test("a backup is taken away with one press, and the page learns from the server that it arrived", { tag: "@browsers" }, async ({ shellPage: page }) => {
  const server = await mockBackups(page, { downloaded: null });
  const name = "redgres-db1-2026-12-25.age";
  server.answer = () => ({ json: { ticket: "one-use", name, size_bytes: 1_289_000_000 } });
  await page.route("**/api/v1/backups/download/one-use", (route) =>
    route.fulfill({
      body: "age-encryption.org/v1",
      headers: { "Content-Type": "application/octet-stream", "Content-Disposition": `attachment; filename="${name}"` },
    }),
  );
  await page.goto("/backups");
  await page.getByRole("button", { name: "Download the newest" }).click();
  const dialog = page.getByRole("dialog", { name: "Download this backup?" });
  const field = dialog.getByLabel("Password for the file");
  await expect(field).toBeFocused();
  await expect(dialog.getByRole("button", { name: "Download" })).toBeDisabled();
  await page.keyboard.type("correct horse battery");
  await expect(field).toHaveAttribute("type", "password");
  await dialog.getByRole("button", { name: "Show password" }).click();
  await expect(field).toHaveAttribute("type", "text");
  await dialog.getByLabel("Your Redgres password").fill(password);
  const arrived = page.waitForEvent("download");
  await page.keyboard.press("Enter");
  expect((await arrived).suggestedFilename()).toBe(name);
  expect(server.sent).toEqual([
    { method: "POST", path: `/${backups[0].id}/download`, body: { file_password: "correct horse battery", owner_password: password } },
  ]);
  expect(new URL(page.url()).pathname).toBe("/backups");
  await expect(page.getByText(`Your browser saves ${name}`)).toBeVisible();
  await expect(page.getByText("The file was sent completely.")).toHaveCount(0);
  server.body.downloaded = { backup_id: backups[0].id, at: "2026-12-25T14:12:00Z" };
  await page.clock.runFor(4_000);
  await expect(page.getByText("The file was sent completely.")).toBeVisible();
  // Neither password is kept where the browser keeps things.
  expect(await page.evaluate(() => JSON.stringify([{ ...localStorage }, { ...sessionStorage }, history.state, document.cookie]))).not.toMatch(
    /correct horse|only for the server/,
  );
});

test("a file comes back in pieces, through a lost connection and a reload", { tag: "@browsers" }, async ({ shellPage: page }) => {
  const server = await mockBackups(page);
  const file = { name: "redgres-db1-2026-12-14.age", mimeType: "application/octet-stream", buffer: Buffer.from("0123456789".repeat(3)) };
  const place = { id: "f".repeat(32), received_bytes: 0, piece_bytes: 12 };
  let lose = 1;
  server.answer = (path, method) => {
    if (method === "PUT") {
      const offset = Number(new URL(path, "http://x").searchParams.get("offset"));
      if (offset === 12 && lose > 0) {
        lose -= 1;
        return { status: 502, body: "" };
      }
      place.received_bytes = Math.min(offset + 12, 30);
      return { json: { received_bytes: place.received_bytes } };
    }
    return path === "/file" ? { json: place } : { status: 202, json: {} };
  };
  await page.goto("/backups");
  const choose = async () => {
    const dialog = page.getByRole("dialog");
    await dialog.getByLabel("File", { exact: true }).setInputFiles(file);
    await dialog.getByLabel("Password of the file").fill("correct horse battery");
    await dialog.getByLabel("Your Redgres password").fill(password);
    await page.keyboard.press("Enter");
    await expect(dialog).toHaveCount(0);
  };
  await page.getByRole("button", { name: "Upload a backup" }).click();
  await choose();
  await expect(page.getByText("The connection was lost. This goes on by itself when it is back.")).toBeVisible();
  expect(server.sent.map(({ method, path, body }) => [method, path.split("offset=")[1], body])).toEqual([
    ["POST", undefined, { name: file.name, size_bytes: 30, begins: file.buffer.toString("base64") }],
    ["PUT", "0", 12],
    ["PUT", "12", 12],
  ]);

  // The owner loads the page again. The server still has the first piece.
  server.sent.length = 0;
  server.body.file = {
    id: place.id,
    name: file.name,
    size_bytes: 30,
    received_bytes: 12,
    state: "sending",
    done_bytes: 0,
    failed: "",
    need_bytes: 0,
    free_bytes: 0,
  };
  page.once("dialog", (question) => void question.accept());
  await page.reload();
  await page.getByRole("button", { name: "Choose the file" }).click();
  await choose();
  await expect
    .poll(() => server.sent.map(({ method, path }) => `${method} ${path.replace(place.id, "ID")}`))
    .toEqual(["POST /file", "PUT /file/ID?offset=12", "PUT /file/ID?offset=24", "POST /file/ID/open"]);
  server.body.file = null;
  server.body.backups = [...backups, backup(9, "2026-12-14T14:05:00Z", { by: "file", server: "db1", until: "2027-01-01T14:11:00Z", file_bytes: null })];
  await page.clock.runFor(3_000);
  await expect(page.getByText(/^The file is good: 12 databases and Redis from db1/)).toBeVisible();
});

test("the databases lead to what can come back", async ({ shellPage: page }) => {
  const server = await mockBackups(page, { kept: [keptDatabase, keptCopy] });
  await page.route("**/api/v1/postgres/databases", (route) =>
    route.fulfill({
      json: {
        databases: ["storefront", keptDatabase.name, keptCopy.name].map((name) => ({ name, owner: "app", connection_count: 0, size: "8 MB" })),
        truncated: false,
      },
    }),
  );
  for (const size of sizes) {
    await page.setViewportSize(size);
    await page.goto("/postgres");
    await expect(page.locator(".browse-row").filter({ hasText: keptDatabase.name })).toContainText("kept from before the restore");
    await expect(page.locator(".browse-row").filter({ hasText: keptCopy.name })).toContainText("copy from a backup");
    expect(await pageWidth(page), `${size.width}`).toBeLessThanOrEqual(size.width);
  }
  await page.getByRole("button", { name: "Deleted one by mistake?" }).click();
  const dialog = page.getByRole("dialog", { name: "Restore from a backup" });
  await expect(dialog.getByLabel("What", { exact: true })).toHaveValue("database shop_old");
  await dialog.getByLabel("Your Redgres password").fill(password);
  await page.keyboard.press("Enter");
  await expect(page).toHaveURL(/\/backups$/);
  await expect(page.getByRole("heading", { level: 1 })).toHaveText("Backup and restore");
  expect(server.sent).toEqual([
    { method: "POST", path: "/restore", body: { backup_id: backups[4].id, what: "database", database: "shop_old", way: "back", owner_password: password } },
  ]);
});

test("Overview speaks of backups only when something is wrong, and the health mark leads to it", async ({ shellPage: page }) => {
  let status = statusWith([]);
  await mockBackups(page);
  await page.route(/\/api\/v1\/status(\?.*)?$/, (route) => route.fulfill({ json: status }));
  await page.goto("/system");
  await expect(page).toHaveURL(/\/backups$/);
  await page.getByRole("button", { name: "Health: Healthy. Open Overview" }).click();
  await expect(page.getByRole("heading", { level: 1 })).toHaveText("Overview");
  await expect(page.getByLabel("Redis: Reachable")).toBeVisible();
  await expect(page.getByRole("main").getByText(/backup/i)).toHaveCount(0);
  status = statusWith([{ id: "backup", level: "look", since: "2026-12-24T02:30:00Z", params: { reason: "late", at: "2026-12-22T14:00:00Z" } }]);
  await page.getByRole("button", { name: "Refresh" }).click();
  await expect(page.getByText(/^There has been no backup for 3 days\./)).toBeVisible();
  await expect(page.getByRole("button", { name: "Health: Needs a look (1). Open Overview" })).toBeVisible();
  await page.getByRole("main").getByRole("button", { name: "Backup and restore" }).click();
  await expect(page).toHaveURL(/\/backups$/);
});

test("the marks have shapes of their own when the system draws the colours", async ({ shellPage: page }) => {
  await page.emulateMedia({ forcedColors: "active" });
  await mockBackups(page, { backups: [backups[2]] });
  await page.goto("/backups");
  await expect(page.locator(".backup-facts > .backup-bad")).toHaveCount(1);
  const shape = (selector: string) =>
    page
      .locator(selector)
      .first()
      .evaluate((node) => {
        const { borderRadius, transform, borderTopWidth } = getComputedStyle(node, "::before");
        return [borderRadius, transform === "none" ? "straight" : "turned", borderTopWidth].join(" ");
      });
  const shapes = [await shape(".backup-facts > .backup-bad"), await shape(".backup-facts > .backup-old")];
  expect(new Set(shapes).size).toBe(2);
});

test("Overview says what is left to do after a restore of a server, until it is closed in this browser", async ({ page }) => {
  await page.clock.setFixedTime(new Date(backupsNow));
  await interceptShellAPIs(page);
  const why: Record<string, { failed: string; detail?: string }> = { crm: { failed: "extension_missing", detail: "postgis" }, wiki: { failed: "outside" } };
  const databases = movedServer.databases.map((one) => ({ ...one, ...why[one.name] }));
  const parts = [
    { name: "account", failed: "not_allowed", detail: longName },
    { name: "records", failed: "internal", detail: "" },
  ];
  // A database was restored after it, which takes nothing from the panel.
  await mockBackups(page, { moved: { ...movedServer, databases, parts }, restore: restored });
  await page.goto("/");
  const panel = page.getByRole("region", { name: /Restored from the backup of today/ });
  await expect(panel).toContainText("crm. It needs the extension postgis.");
  await expect(panel).toContainText("wiki. It was made without Redgres or could not be described, so it is only on the old server and not in the file.");
  await expect(panel).toContainText("The audit log of the old server did not come along. The logs say why.");
  await expect(panel.locator(".command-line")).toHaveText("sudo /opt/redgres/current/redgres restore --only=crm");
  for (const [width, height] of [
    [360, 800],
    [768, 1024],
    [1280, 800],
    [1600, 1000],
  ]) {
    await page.setViewportSize({ width, height });
    expect(await page.evaluate(() => document.documentElement.scrollWidth - window.innerWidth), `${width}px`).toBeLessThanOrEqual(0);
  }

  await panel.getByRole("button", { name: "Settings" }).click();
  await expect(page.getByRole("heading", { level: 1, name: "Settings" })).toBeVisible();
  await page.goBack();
  await panel.getByRole("button", { name: "Done" }).focus();
  await page.keyboard.press("Enter");
  await expect(panel).toHaveCount(0);
  await expect(page.getByRole("main")).toBeFocused();
  await page.reload();
  await expect(page.getByRole("heading", { level: 1, name: "Overview" })).toBeVisible();
  await page.waitForLoadState("networkidle");
  await expect(panel).toHaveCount(0);
});
