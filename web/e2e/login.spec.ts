import { expect, test, type Page } from "@playwright/test";

const viewports = [
  { name: "360x800", width: 360, height: 800 },
  { name: "768x1024", width: 768, height: 1024 },
  { name: "1280x800", width: 1280, height: 800 },
  { name: "1600x1000", width: 1600, height: 1000 },
] as const;

async function waitForLogin(page: Page) {
  await page.goto("/");
    await expect(page.getByRole("heading", { name: "Redgres" })).toBeAttached();
    await expect(page.locator(".brand-logo-login .brand-logo-light")).toBeVisible();
  await expect(page.getByLabel("Username")).toBeVisible();
  await expect(page.getByLabel("Password", { exact: true })).toBeVisible();
  await expect(page.getByRole("button", { name: "Sign in" })).toBeVisible();
  await expect(page.getByRole("navigation")).toHaveCount(0);
}

test.describe("login viewports", () => {
  for (const vp of viewports) {
    test(`login fits ${vp.name}`, async ({ page }) => {
      await page.setViewportSize({ width: vp.width, height: vp.height });
      await waitForLogin(page);
      const overflow = await page.evaluate(() => {
        return document.documentElement.scrollWidth - window.innerWidth;
      });
      expect(overflow).toBeLessThanOrEqual(0);
    });
  }

  test("login fits 1280x800 at 200% zoom", async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 800 });
    await waitForLogin(page);
    await page.evaluate(() => {
      document.documentElement.style.zoom = "2";
    });
    const overflow = await page.evaluate(() => {
      return document.documentElement.scrollWidth - window.innerWidth;
    });
    expect(overflow).toBeLessThanOrEqual(0);
  });
});

test("nothing stands beside the sign-in page, and the logo and the button of the theme stand on its edges", async ({ page }) => {
  for (const [width, height] of [[768, 1024], [1024, 768], [1280, 800], [1600, 1000]]) {
    await page.setViewportSize({ width, height });
    await waitForLogin(page);
    const right = await page.locator(".login-page").evaluate((node) => node.getBoundingClientRect().right);
    expect(right, `${width}px`).toBe(width);
  }
  // A low window scrolls, and its bar stands on the ground of the drawing.
  const grounds = await page.evaluate(() =>
    [document.documentElement, document.querySelector(".login-art")!].map((node) => getComputedStyle(node).backgroundColor),
  );
  expect(grounds[0]).toBe(grounds[1]);

  await page.setViewportSize({ width: 360, height: 800 });
  await waitForLogin(page);
  const edges = await page.evaluate(() => {
    const field = document.querySelector("#username")!.getBoundingClientRect();
    const logo = document.querySelector(".brand-logo-login")!.getBoundingClientRect();
    const icon = document.querySelector(".theme-toggle svg")!.getBoundingClientRect();
    // The picture begins with 6px of nothing, and the drawing of the icon ends 1px before its box.
    return { left: logo.left + 6 - field.left, right: icon.right - 1 - field.right };
  });
  expect(edges).toEqual({ left: 0, right: 0 });
  expect(await page.evaluate(() => document.documentElement.scrollWidth - window.innerWidth)).toBeLessThanOrEqual(0);
});

test("login does not persist credentials", async ({ page }) => {
  await waitForLogin(page);
  await page.getByLabel("Username").fill("owner");
  await page.getByLabel("Password", { exact: true }).fill("not-a-real-password");
  await page.getByRole("button", { name: "Sign in" }).click();
  await expect(page.getByRole("alert")).toBeVisible({ timeout: 10_000 });
  expect(page.url()).not.toMatch(/password=/i);
  const stored = await page.evaluate(() => {
    const keys = [...Object.keys(localStorage), ...Object.keys(sessionStorage)];
    const values = [
      ...Object.values(localStorage),
      ...Object.values(sessionStorage),
    ];
    return { keys, values };
  });
  for (const key of stored.keys) {
    expect(key.toLowerCase()).not.toMatch(/password|session|csrf|token|secret/);
  }
  for (const value of stored.values) {
    expect(value.toLowerCase()).not.toContain("not-a-real-password");
    expect(value.toLowerCase()).not.toMatch(/csrf/);
  }
});
