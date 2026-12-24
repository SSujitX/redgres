import type { Page } from "@playwright/test";
import { STORAGE_BODY, test, expect } from "./e2e-fixtures";

const sizes = [
  { width: 360, height: 800 },
  { width: 768, height: 1024 },
  { width: 1280, height: 800 },
  { width: 1600, height: 1000 },
];

const disk = (page: Page) => page.getByRole("region", { name: "Disk space" });
const records = (page: Page) => page.getByRole("region", { name: "Logs and records" });
const logs = (page: Page) => page.getByRole("combobox", { name: "Server logs" });
const audit = (page: Page) => page.getByRole("combobox", { name: "Audit log" });

/** Keeps what it is told, and refuses less without the right password. */
async function mockStorage(page: Page, change: Partial<typeof STORAGE_BODY> = {}) {
  const state = { ...structuredClone(STORAGE_BODY), ...change };
  const puts: unknown[] = [];
  await page.route("**/api/v1/storage", (route) => route.fulfill({ json: state }));
  await page.route("**/api/v1/storage/*", (route) => {
    const body = route.request().postDataJSON() as { limit_mb?: number; keep_days?: number; owner_password?: string };
    puts.push(body);
    const less = (body.limit_mb ?? Infinity) < state.logs.limit_mb || (body.keep_days ?? Infinity) < state.audit.keep_days;
    if (less && body.owner_password !== "right") {
      return route.fulfill({ status: 403, json: { error: { code: "reauth_required", message: "Owner password is incorrect" } } });
    }
    state.logs.limit_mb = body.limit_mb ?? state.logs.limit_mb;
    state.audit.keep_days = body.keep_days ?? state.audit.keep_days;
    return route.fulfill({ json: { request_id: "r" } });
  });
  return puts;
}

test.describe("disk space", () => {
  for (const theme of ["light", "dark"] as const) {
    test(`lines up and never scrolls sideways, ${theme}`, async ({ shellPage: page }) => {
      await mockStorage(page, { disk: { ...STORAGE_BODY.disk, free_bytes: STORAGE_BODY.disk.total_bytes * 0.06 } });
      await page.emulateMedia({ colorScheme: theme });
      for (const size of sizes) {
        await page.setViewportSize(size);
        await page.goto("/system");
        await expect(page.locator("html")).toHaveAttribute("data-theme", theme);
        await expect(disk(page).getByRole("alert")).toBeVisible();
        expect(await page.evaluate(() => document.documentElement.scrollWidth), `${size.width}`).toBeLessThanOrEqual(size.width);
        const ends = await disk(page).evaluate((element) =>
          [".storage-disk", ".storage-bar"].map((selector) => element.querySelector(selector)?.getBoundingClientRect().right),
        );
        expect(ends[0]).toBe(ends[1]);

        await page.goto("/settings");
        await expect(logs(page)).toHaveValue("1024");
        expect(await page.evaluate(() => document.documentElement.scrollWidth), `${size.width}`).toBeLessThanOrEqual(size.width);
        const boxes = await records(page)
          .locator("select")
          .evaluateAll((items) => items.map((item) => item.getBoundingClientRect()).map(({ left, right }) => [left, right]));
        expect(boxes).toHaveLength(2);
        expect(boxes[1], `${size.width}`).toEqual(boxes[0]);
        // No choice is wider than its field.
        const cut = await records(page)
          .locator("select")
          .evaluateAll((items) => items.filter((item) => item.scrollWidth > item.clientWidth).length);
        expect(cut).toBe(0);
      }
    });
  }

  test("is changed with the keyboard: more at once, less after the password", async ({ shellPage: page }) => {
    const puts = await mockStorage(page);
    await page.goto("/settings");
    await logs(page).focus();
    await logs(page).selectOption("2048");
    await expect.poll(() => puts).toEqual([{ limit_mb: 2048 }]);
    await expect(logs(page)).toBeFocused();

    await page.keyboard.press("Tab");
    await expect(audit(page)).toBeFocused();
    await audit(page).selectOption("90");
    const dialog = page.getByRole("dialog", { name: "Keep the audit log for 90 days?" });
    await expect(dialog.getByLabel("Your Redgres password")).toBeFocused();
    await page.keyboard.press("Escape");
    await expect(dialog).toHaveCount(0);
    await expect(audit(page)).toBeFocused();
    await expect(audit(page)).toHaveValue("365");

    await audit(page).selectOption("90");
    await page.keyboard.type("wrong");
    await page.keyboard.press("Enter");
    await expect(dialog.getByRole("alert")).toHaveText("Your Redgres password is incorrect.");
    await expect(dialog.getByLabel("Your Redgres password")).toBeFocused();
    await page.keyboard.type("right");
    await page.keyboard.press("Enter");
    await expect(dialog).toHaveCount(0);
    await expect(audit(page)).toHaveValue("90");
    await expect(audit(page)).toBeFocused();
    expect(puts.slice(1)).toEqual([
      { keep_days: 90, owner_password: "wrong" },
      { keep_days: 90, owner_password: "right" },
    ]);
  });

  test("leads from a full disk to what helps", async ({ shellPage: page }) => {
    await mockStorage(page, { disk: { ...STORAGE_BODY.disk, free_bytes: 0 } });
    await page.goto("/system");
    await disk(page).getByRole("button", { name: "What to do" }).click();
    await expect(page.getByRole("heading", { level: 1 })).toHaveText("What is kept, and for how long");
    await expect(page.getByRole("heading", { level: 2, name: "If the disk is full" })).toBeInViewport();
  });

  test("leads to the limit of the logs", async ({ shellPage: page }) => {
    await mockStorage(page);
    await page.goto("/system");
    await disk(page).getByRole("button", { name: "Change the limit" }).click();
    await expect(page.getByRole("heading", { name: "Logs and records" })).toBeFocused();
    await expect(logs(page)).toBeInViewport();
  });

  test.describe("on a phone", () => {
    test.use({ hasTouch: true, viewport: { width: 360, height: 800 } });

    test("has choices that are large enough to press", async ({ shellPage: page }) => {
      await page.goto("/settings");
      for (const select of [logs(page), audit(page)]) {
        expect((await select.boundingBox())?.height).toBeGreaterThanOrEqual(44);
      }
    });
  });
});
