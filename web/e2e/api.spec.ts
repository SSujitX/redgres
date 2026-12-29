import type { Page } from "@playwright/test";
import { leaveAboveKeyboard, pasted, test, expect } from "./e2e-fixtures";

const secret = "rgk_Ab3dE009QwErTyUiOpAsDfGhJkLzXcVbNm123456789";
const inDays = (days: number) => new Date(Date.now() + days * 24 * 60 * 60 * 1000).toISOString();

const sizes = [
  { width: 360, height: 800 },
  { width: 640, height: 400 },
  { width: 768, height: 1024 },
  { width: 1280, height: 640 },
  { width: 1600, height: 1000 },
];

function key(name: string, days: number) {
  return {
    id: name.replaceAll(" ", "-"),
    name,
    prefix: secret.slice(0, 12),
    capabilities: ["platform.read", "postgres.read", "postgres.credentials", "redis.destructive", "platform.logs"],
    created_at: inDays(-20),
    expires_at: inDays(days),
    last_used_at: inDays(-1),
    last_used_from: "2001:db8:85a3:8d3:1319:8a2e:370:7348",
    expired: days < 0,
  };
}

async function mockKeys(page: Page) {
  const keys = [key("Backup.check-script_for the reporting job of the shop in Oslo", 6), key("old", -4)];
  await page.route("**/api/v1/settings/changes", (route) => route.fulfill({ json: { switches: [] } }));
  await page.route("**/api/v1/api-keys", (route) => {
    if (route.request().method() === "POST") {
      const made = key((route.request().postDataJSON() as { name: string }).name, 90);
      keys.unshift(made);
      return route.fulfill({ status: 201, json: { key: made, secret } });
    }
    return route.fulfill({
      json: { keys, limit: 50, endpoint: { https: "https://redgres.example.com", loopback: "http://127.0.0.1:8790" }, secure: true },
    });
  });
  await page.route("**/api/v1/api-keys/*", (route) => {
    keys.splice(0, 1);
    return route.fulfill({ json: { ok: true } });
  });
  await page.route("**/api/v1/openapi.json", (route) =>
    route.fulfill({
      json: {
        servers: [{ url: "https://redgres.example.com" }],
        paths: Object.fromEntries(
          Array.from({ length: 70 }, (_, index) => [
            `/api/v1/postgres/databases/{db}/tables/{schema}/{table}/part-${index}`,
            {
              get: {
                summary: `Call number ${index}`,
                tags: ["PostgreSQL"],
                parameters: [{ name: "db", in: "path", required: true, schema: { type: "string", description: "Name of the database" } }],
                "x-redgres": { capabilities: ["postgres.credentials"], tool: `redgres_call_${index}` },
              },
            },
          ]),
        ),
      },
    }),
  );
}

const pageWidth = (page: Page) => page.evaluate(() => document.documentElement.scrollWidth);

test.describe("API and MCP", () => {
  for (const size of sizes) {
    test(`the keys arrive without moving the page at ${size.width}x${size.height}`, async ({ shellPage: page }) => {
      await page.setViewportSize(size);
      await mockKeys(page);
      let answer = () => {};
      const waiting = new Promise<void>((done) => (answer = done));
      await page.route("**/api/v1/api-keys", async (route) => {
        await waiting;
        await route.fallback();
      });
      await page.goto("/api-keys");
      const heading = page.getByRole("heading", { name: "Keys", exact: true });
      const newKey = page.getByRole("button", { name: "New key" });
      await expect(page.getByText("Loading the keys.")).toBeAttached();
      await expect(newKey).toBeDisabled();
      const before = (await heading.boundingBox())!.y;
      answer();
      await expect(newKey).toBeEnabled();
      expect((await heading.boundingBox())!.y).toBe(before);
    });
  }

  test("above the keyboard of a phone the whole form scrolls, and not a strip of it", { tag: "@browsers" }, async ({ shellPage: page }) => {
    await page.setViewportSize({ width: 393, height: 659 });
    await mockKeys(page);
    await page.goto("/api-keys");
    await page.getByRole("button", { name: "New key", disabled: false }).click();
    const dialog = page.getByRole("dialog");
    const strip = dialog.locator(".dialog-scroll");
    await expect(strip).toHaveCSS("overflow-y", "auto");
    await dialog.getByLabel("Your Redgres password").focus();
    await leaveAboveKeyboard(page, 330);
    await expect(strip).toHaveCSS("overflow-y", "visible");
    const bar = dialog.locator(".form-actions");
    // It has moved up all the way when its buttons end where the keyboard begins.
    await expect.poll(async () => Math.round(await bar.evaluate((node) => node.getBoundingClientRect().bottom))).toBe(330);
    const [box, field, buttons] = [
      (await dialog.boundingBox())!,
      (await dialog.getByLabel("Your Redgres password").boundingBox())!,
      (await bar.boundingBox())!,
    ];
    expect(buttons.y - box.y).toBeGreaterThan(200);
    expect(field.y).toBeGreaterThan(box.y);
    expect(field.y + field.height).toBeLessThanOrEqual(buttons.y);
    await leaveAboveKeyboard(page, 659);
    await expect(strip).toHaveCSS("overflow-y", "auto");
  });

  test("a key is made, copied and deleted with the keyboard alone", { tag: "@browsers" }, async ({ shellPage: page }) => {
    await mockKeys(page);
    await page.goto("/api-keys");
    await page.getByRole("button", { name: "New key", disabled: false }).focus();
    await page.keyboard.press("Enter");
    await expect(page.getByLabel("Name", { exact: true })).toBeFocused();
    await page.keyboard.type("claude laptop");
    await page.keyboard.press("Tab");
    await expect(page.getByRole("checkbox", { name: "Read, PostgreSQL" })).toBeFocused();
    await page.keyboard.press("Tab");
    await page.keyboard.press("Tab");
    await page.keyboard.press("Space");
    await expect(page.getByRole("checkbox", { name: "Create and set up, PostgreSQL" })).toBeChecked();
    await expect(page.getByText(/^It receives passwords in plain text\./)).toBeVisible();
    for (let step = 0; step < 8; step++) {
      await page.keyboard.press("Tab");
    }
    await expect(page.getByRole("radio", { name: "90 days" })).toBeFocused();
    await page.keyboard.press("ArrowLeft");
    await expect(page.getByRole("radio", { name: "30 days" })).toBeChecked();
    await page.keyboard.press("Tab");
    await expect(page.getByLabel("Your Redgres password")).toBeFocused();
    await page.keyboard.type("the owner password");
    await page.keyboard.press("Enter");

    await expect(page.getByRole("heading", { name: "This key is shown once. Copy it now." })).toBeFocused();
    await page.keyboard.press("Tab");
    await page.keyboard.press("Enter");
    expect(await pasted(page)).toBe(secret);
    await page.keyboard.press("Tab");
    await page.keyboard.press("Enter");
    await expect(page.getByRole("alertdialog")).toHaveCount(0);
    expect(await page.content()).not.toContain(secret);

    await page.getByRole("button", { name: "Delete claude laptop" }).focus();
    await page.keyboard.press("Enter");
    await expect(page.getByRole("dialog", { name: "Delete this key?" })).toBeVisible();
    await page.keyboard.press("Escape");
    await expect(page.getByRole("button", { name: "Delete claude laptop" })).toBeFocused();
    await page.keyboard.press("Enter");
    await page.getByRole("button", { name: "Delete", exact: true }).focus();
    await page.keyboard.press("Enter");
    await expect(page.getByRole("heading", { name: "claude laptop" })).toHaveCount(0);
  });

  test("Back asks before the key is lost", async ({ shellPage: page }) => {
    await mockKeys(page);
    await page.goto("/");
    await page.goto("/api-keys");
    await page.getByRole("button", { name: "New key" }).click();
    await page.getByLabel("Name", { exact: true }).fill("claude laptop");
    await page.getByLabel("Your Redgres password").fill("x");
    await page.getByRole("button", { name: "Make the key" }).click();
    await page.getByRole("link", { name: "Reference" }).click();
    await page.getByRole("button", { name: "Stay" }).click();
    await expect(page.getByText(secret)).toBeVisible();
    await expect(page).toHaveURL(/\/api-keys$/);
    await page.getByRole("link", { name: "Reference" }).click();
    await page.getByRole("button", { name: "Leave", exact: true }).click();
    await expect(page).toHaveURL(/\/api-keys\/reference$/);
    await page.goBack();
    await expect(page.getByRole("heading", { name: "Keys", exact: true })).toBeVisible();
    expect(await page.content()).not.toContain(secret);
  });

  for (const size of sizes) {
    test(`fits ${size.width} by ${size.height}`, async ({ shellPage: page }) => {
      await page.setViewportSize(size);
      await mockKeys(page);
      await page.goto("/api-keys");
      await expect(page.getByText("Ends soon, in 6 days")).toBeVisible();
      expect(await pageWidth(page)).toBeLessThanOrEqual(size.width);

      await page.getByRole("button", { name: "New key" }).click();
      const make = page.getByRole("button", { name: "Make the key" });
      await expect(make).toBeInViewport({ ratio: 1 });
      await page.getByLabel("Name", { exact: true }).fill("claude laptop");
      await page.getByLabel("Your Redgres password").fill("x");
      await expect(page.getByLabel("Your Redgres password")).toBeInViewport({ ratio: 0.95 });
      await make.click();
      await expect(page.getByRole("heading", { name: "This key is shown once. Copy it now." })).toBeInViewport();
      expect(await pageWidth(page)).toBeLessThanOrEqual(size.width);
      await page.getByRole("button", { name: "I have copied it" }).click();

      await page.goto("/api-keys/reference");
      await page.getByRole("button", { name: /Call number 0/ }).click();
      await expect(page.getByText("redgres_call_0")).toBeVisible();
      expect(await pageWidth(page)).toBeLessThanOrEqual(size.width);
      const search = page.getByRole("searchbox", { name: "Search the reference" });
      await search.fill("number 69");
      await expect(page.getByText("1 call", { exact: true })).toBeVisible();
    });
  }

  test("every page of the menu is reachable in a low window", async ({ shellPage: page }) => {
    await page.setViewportSize({ width: 1280, height: 640 });
    await mockKeys(page);
    await page.goto("/api-keys");
    const entries = page.getByRole("navigation", { name: "Primary" }).getByRole("link");
    await expect(entries.filter({ hasText: "API and MCP" })).toHaveAttribute("aria-current", "page");
    for (const entry of await entries.all()) {
      await entry.scrollIntoViewIfNeeded();
      await expect(entry).toBeInViewport({ ratio: 1 });
    }
  });
});
