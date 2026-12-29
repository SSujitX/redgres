import type { Page } from "@playwright/test";
import { test, expect } from "./e2e-fixtures";
import { careRun, foreignState, mockCare, notes140, notes141, quietState, severalReleases, waitingState } from "./server-data";

const sizes = [
  { width: 320, height: 640 },
  { width: 390, height: 844 },
  { width: 768, height: 1024 },
  { width: 1280, height: 800 },
  { width: 1600, height: 1000 },
];
const password = "a password only for the server";
const several = { ...waitingState, release: severalReleases };
const plain = { ...waitingState, release: { installed: "1.4.0", latest: "1.4.1", newer: true, notes: [notes141, notes140] } };
const hoursAgo = (hours: number) => new Date(Date.now() - hours * 3_600_000).toISOString();
const section = (page: Page) => page.getByRole("region", { name: "Redgres", exact: true });
const pageWidth = (page: Page) => page.evaluate(() => document.documentElement.scrollWidth);

async function mockBackup(page: Page, body: object = { configured: true, last_backup: { completed_at: hoursAgo(8), database_count: 3 } }) {
  await page.route("**/api/v1/backup", (route) => route.fulfill({ json: body }));
}

for (const theme of ["light", "dark"] as const) {
  test(`the notes of a newer Redgres stand in line at every size, ${theme}`, async ({ shellPage: page }) => {
    test.slow();
    await page.emulateMedia({ colorScheme: theme });
    await mockBackup(page);
    for (const [name, state] of [
      ["one", waitingState],
      ["several", several],
      ["plain", plain],
      ["unread", foreignState],
      ["quiet", quietState],
    ] as const) {
      await mockCare(page, state);
      await page.goto("/updates");
      await expect(page.locator("html")).toHaveAttribute("data-theme", theme);
      await expect(page.locator(".care-page .loading-line")).toHaveCount(0);
      if (name === "quiet") {
        await section(page).getByRole("button", { name: "What came with it" }).click();
      }
      for (const size of sizes) {
        await page.setViewportSize(size);
        const label = `${name} ${size.width}`;
        expect(await pageWidth(page), label).toBeLessThanOrEqual(size.width);
        // Every heading and every text of the notes begins on the line of the section.
        const lefts = await section(page).evaluate((node) =>
          Array.from(node.querySelectorAll("h2, .release-before > *, .release-new > *, .release-came > *, .release-items"))
            .filter((item) => item.checkVisibility())
            .map((item) => Math.round(item.getBoundingClientRect().left)),
        );
        expect(new Set(lefts).size, label).toBe(1);
        const effects = page.locator(".release-effects");
        if (name !== "quiet" && size.width >= 1180) {
          const [notes, beside] = [await page.locator(".release-before").boundingBox(), await effects.boundingBox()];
          expect(beside!.y, label).toBe(notes!.y);
          expect(beside!.x, label).toBeGreaterThan(notes!.x + notes!.width);
        }
      }
    }
  });
}

test("an upgrade needs the box and the password, with the keyboard alone, and tells what came with it", async ({ shellPage: page }) => {
  await mockBackup(page);
  const mock = await mockCare(page, several);
  await page.goto("/updates");
  const opener = page.getByRole("button", { name: "Upgrade to 1.5.0" });
  await opener.focus();
  await page.keyboard.press("Enter");
  const dialog = page.getByRole("dialog", { name: "Upgrade Redgres to 1.5.0?" });
  const box = dialog.getByRole("checkbox", { name: "I have read the notes" });
  await expect(box).toBeFocused();
  // Before the box stand the notes, and they can be scrolled with the keys.
  await page.keyboard.press("Shift+Tab");
  await expect(dialog.getByRole("group", { name: "Before you upgrade, in short" })).toBeFocused();
  await page.keyboard.press("Tab");
  await page.keyboard.press("Tab");
  await expect(dialog.getByLabel("Your Redgres password")).toBeFocused();
  await page.keyboard.type(password);
  await expect(dialog.getByRole("button", { name: "Upgrade Redgres" })).toBeDisabled();
  await page.keyboard.press("Enter");
  expect(mock.sent).toEqual([]);
  await page.keyboard.press("Shift+Tab");
  await page.keyboard.press("Space");
  await page.keyboard.press("Tab");
  await page.keyboard.press("Enter");
  await expect(dialog).toHaveCount(0);
  expect(mock.sent).toEqual([{ action: "upgrade", body: { version: "1.5.0", owner_password: password } }]);
  await expect(page.getByRole("region", { name: "What the server does now" })).toContainText("Upgrading Redgres to 1.5.0");
  await expect(opener).toBeDisabled();

  mock.away = true;
  await page.waitForTimeout(300);
  mock.away = false;
  const notes = severalReleases.notes.slice(0, 3);
  mock.care = {
    available: true,
    state: { ...quietState, release: { installed: "1.5.0", latest: "1.5.0", newer: false, from: "1.3.0", notes } },
    run: careRun({ action: "upgrade", version: "1.5.0", ended_at: new Date().toISOString() }),
  };
  await expect(page.getByRole("region", { name: "Last action" })).toContainText("Redgres 1.5.0 is installed.", { timeout: 15_000 });
  await expect(section(page)).toContainText("1.5.0 is installed, the newest version");
  await expect(section(page).getByRole("heading", { name: "What is new" })).toBeVisible();
  await expect(section(page).getByRole("heading", { name: "1.4.1" })).toBeVisible();
  await expect(page.getByRole("link", { name: "Updates and clean-up", exact: true })).toBeVisible();
});

test("the window stays usable in a low window and with long notes", async ({ shellPage: page }) => {
  await mockBackup(page);
  const long = {
    ...notes140,
    sections: [
      {
        kind: "upgrade",
        items: Array.from({ length: 24 }, (_, index) => [{ text: `Note ${index + 1}: ${"what behaves differently ".repeat(4)}now. And more.` }]),
      },
    ],
  };
  await mockCare(page, { ...waitingState, release: { installed: "1.3.0", latest: "1.4.0", newer: true, notes: [long] } });
  for (const size of [
    { width: 390, height: 844 },
    { width: 640, height: 400 },
    { width: 1280, height: 800 },
  ]) {
    const label = `${size.width}x${size.height}`;
    await page.setViewportSize(size);
    await page.goto("/updates");
    await page.getByRole("button", { name: "Upgrade to 1.4.0" }).click();
    const dialog = page.getByRole("dialog");
    await expect(dialog.getByRole("button", { name: "Upgrade Redgres" }), label).toBeInViewport({ ratio: 1 });
    await expect(dialog.getByRole("listitem"), label).toHaveCount(24);
    await dialog.getByRole("checkbox").check();
    await dialog.getByLabel("Your Redgres password").fill(password);
    await expect(dialog.getByRole("button", { name: "Upgrade Redgres" }), label).toBeEnabled();
    expect(await pageWidth(page), label).toBeLessThanOrEqual(size.width);
    await page.keyboard.press("Escape");
  }
});

test("a newer Redgres is told quietly in the menu, below the owner menu and on Overview", async ({ shellPage: page }) => {
  await mockCare(page, waitingState);
  for (const size of [sizes[1], sizes[2], sizes[3]]) {
    const label = `${size.width}`;
    await page.setViewportSize(size);
    await page.goto("/audit");
    if (size.width < 768) {
      await page.getByRole("button", { name: "Open menu" }).click();
    }
    const entry = page.getByRole("link", { name: /^Updates and clean-up ?, Redgres 1\.4\.0 is out$/ });
    await expect(entry, label).toBeVisible();
    // The mark takes no room: the row is as high as its neighbour, and its name stays on one line.
    // Measured at one moment, because the menu of a phone still slides in.
    const [row, mark, neighbour] = await entry.evaluate((node) =>
      [node, node.querySelector(".nav-item-new")!, node.nextElementSibling!].map((one) => {
        const { left, right, height } = one.getBoundingClientRect();
        return { left, right, height };
      }),
    );
    expect(row.height, label).toBe(neighbour.height);
    expect(mark.left, label).toBeGreaterThanOrEqual(row.left);
    expect(mark.right, label).toBeLessThanOrEqual(row.right);
    await expect(page.getByRole("alert"), label).toHaveCount(0);
    if (size.width >= 768) {
      await page.getByRole("button", { name: "owner" }).click();
    }
  }
  await page.setViewportSize(sizes[3]);
  await page.goto("/");
  await page.getByRole("region", { name: "This server" }).getByRole("button", { name: "Redgres 1.4.0 is out" }).click();
  await expect(page).toHaveURL(/\/updates$/);
  // Its name is bold now, and the longest of the menu.
  const nav = page.getByRole("navigation", { name: "Primary" });
  const rows = await nav.locator(".nav-tree-pages .nav-item:not(.nav-item-action)").evaluateAll((all) => all.map((one) => one.getBoundingClientRect().height));
  expect(new Set(rows).size).toBe(1);

  await mockCare(page, quietState);
  await page.goto("/audit");
  await expect(page.getByRole("link", { name: "Updates and clean-up", exact: true })).toBeVisible();
  await expect(page.locator(".nav-item-new")).toHaveCount(0);
});

test("the way to the upgrade is large enough for a finger", async ({ browser }) => {
  const context = await browser.newContext({ hasTouch: true, viewport: { width: 390, height: 844 } });
  const page = await context.newPage();
  await page.route("**/api/v1/**", (route) => route.fulfill({ status: 404, json: {} }));
  await page.route("**/api/v1/session", (route) =>
    route.fulfill({
      json: {
        owner: { username: "owner" },
        csrf_token: "c".repeat(64),
        capabilities: ["platform.read"],
        tool_links: {},
        version: "1.3.0",
        request_id: "1".repeat(32),
      },
    }),
  );
  await mockBackup(page);
  await mockCare(page, waitingState);
  await page.goto("/updates");
  const upgrade = page.getByRole("button", { name: "Upgrade to 1.4.0" });
  expect((await upgrade.boundingBox())!.height).toBeGreaterThanOrEqual(44);
  await upgrade.tap();
  const agree = page.getByText("I have read the notes");
  expect((await agree.boundingBox())!.height).toBeGreaterThanOrEqual(44);
  await agree.tap();
  await expect(page.getByRole("checkbox", { name: "I have read the notes" })).toBeChecked();
  await context.close();
});
