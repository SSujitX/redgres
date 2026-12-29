import type { Page } from "@playwright/test";
import { CSRF_CANARY, expect, interceptShellAPIs, test } from "./e2e-fixtures";

const token = "Abc-_123".padEnd(43, "x");
const password = "a long enough sentence";
const refusal = { error: { code: "setup_link_invalid", message: "This link does not work. It was used already or is too old." } };

/** A server without an account, whose link works, until the page created the account. */
async function newServer(page: Page, { good = true } = {}) {
  const sent: unknown[] = [];
  let signedIn = false;
  await interceptShellAPIs(page);
  await page.route("**/api/v1/session", (route) =>
    signedIn ? route.fallback() : route.fulfill({ status: 401, json: { error: { code: "unauthorized", message: "Authentication required" } } }),
  );
  await page.route("**/api/v1/setup/check", (route) => (good ? route.fulfill({ status: 204 }) : route.fulfill({ status: 403, json: refusal })));
  await page.route("**/api/v1/setup", (route) => {
    sent.push(route.request().postDataJSON());
    signedIn = true;
    return route.fulfill({ json: { owner: { username: "admin" }, csrf_token: CSRF_CANARY } });
  });
  return sent;
}

async function openLink(page: Page, hash = `#${token}`) {
  await page.goto(`/setup${hash}`);
  await expect(page.getByRole("heading", { level: 2 })).toBeVisible();
}

const wide = (page: Page) => page.evaluate(() => document.documentElement.scrollWidth - window.innerWidth);

/** Left and right edge of each part that has to stand on the two lines of the form. */
function edges(page: Page, selectors: string[]) {
  return page.evaluate(
    (all) =>
      all.map((selector) => {
        const box = document.querySelector(selector)!.getBoundingClientRect();
        return [selector, Math.round(box.left * 10) / 10, Math.round(box.right * 10) / 10];
      }),
    selectors,
  );
}

for (const theme of ["light", "dark"] as const) {
  test(`the setup page stands on the lines of the sign-in page, ${theme}`, async ({ page }) => {
    await page.emulateMedia({ colorScheme: theme });
    await newServer(page);
    for (const [width, height] of [
      [360, 800],
      [390, 844],
      [768, 1024],
      [1280, 800],
      [1600, 1000],
    ]) {
      await page.setViewportSize({ width, height });
      await page.goto("/");
      const parts = [".login-panel-heading", "#username", "#password", ".login-form .primary-button", ".theme-toggle", ".brand-logo-login"];
      await expect(page.getByRole("button", { name: "Sign in" })).toBeVisible();
      const signIn = await edges(page, parts);

      await openLink(page);
      await expect(page.locator("html")).toHaveAttribute("data-theme", theme);
      await expect(page.getByRole("button", { name: "Create account" })).toBeVisible();
      expect(await edges(page, parts), `${width}px`).toEqual(signIn);
      expect(await wide(page), `${width}px`).toBeLessThanOrEqual(0);

      // The line below the password is there from the start, so nothing moves while it is typed.
      const button = page.getByRole("button", { name: "Create account" });
      const before = await button.boundingBox();
      await page.getByLabel("Password", { exact: true }).fill(password);
      await expect(page.locator(".password-verdict")).toHaveText("Long enough.");
      expect(await button.boundingBox()).toEqual(before);
    }
  });
}

test("the setup page fits at 200% zoom, with and without a link that works", async ({ page }) => {
  await page.setViewportSize({ width: 1280, height: 800 });
  await newServer(page);
  for (const hash of [`#${token}`, "#broken"]) {
    await page.goto("about:blank");
    await openLink(page, hash);
    await page.evaluate(() => {
      document.documentElement.style.zoom = "2";
    });
    expect(await wide(page), hash).toBeLessThanOrEqual(0);
  }
});

test("the account is created with the keyboard alone, and the secret is nowhere afterwards", async ({ page }) => {
  const sent = await newServer(page);
  const asked: string[] = [];
  page.on("request", (request) => asked.push(request.url(), JSON.stringify(request.headers())));
  await openLink(page);
  await expect(page).toHaveURL(/\/setup$/);
  await expect(page.getByRole("button", { name: "Create account" })).toBeVisible();
  await expect(page.getByLabel("Password", { exact: true })).toBeFocused();

  // Back to the name, and forward again.
  await page.keyboard.press("Shift+Tab");
  await expect(page.getByLabel("Username")).toBeFocused();
  await page.keyboard.press("Tab");
  await page.keyboard.type("too short");
  await page.keyboard.press("Enter");
  await expect(page.getByRole("alert")).toHaveText("6 more characters.");
  await expect(page.getByLabel("Password", { exact: true })).toBeFocused();
  expect(sent).toEqual([]);

  await page.keyboard.press("ControlOrMeta+A");
  await page.keyboard.type(password);
  await page.keyboard.press("Tab");
  await expect(page.getByRole("button", { name: "Show password" })).toBeFocused();
  await page.keyboard.press("Space");
  await expect(page.getByLabel("Password", { exact: true })).toHaveAttribute("type", "text");
  await page.keyboard.press("Tab");
  await expect(page.getByRole("button", { name: "Create account" })).toBeFocused();
  await page.keyboard.press("Enter");

  await expect(page.getByRole("navigation", { name: "Primary" })).toBeVisible();
  await expect(page).toHaveURL(/:\d+\/$/);
  expect(sent).toEqual([{ token, username: "admin", password }]);

  // It went only in the body of the two requests, never in an address or a header.
  expect(asked.filter((text) => text.includes(token) || text.includes(password))).toEqual([]);
  const kept = await page.evaluate(() => JSON.stringify([{ ...localStorage }, { ...sessionStorage }, history.state, document.cookie]));
  expect(kept).not.toContain(token);
  expect(kept).not.toContain(password);

  // Back does not bring the page with the secret again.
  await page.goBack().catch(() => null);
  expect(page.url()).not.toContain(token);
});

test("a link that does not work names the command, and a new one in the same tab works", async ({ page }) => {
  await newServer(page, { good: false });
  for (const [width, height] of [
    [1280, 800],
    [390, 844],
  ]) {
    await page.setViewportSize({ width, height });
    await page.goto("about:blank");
    await openLink(page);
    await expect(page.getByRole("heading", { name: "This link does not work" })).toBeFocused();
    await expect(page.locator(".command-line")).toHaveText("sudo /opt/redgres/current/redgres setup-link");
    expect(await wide(page), `${width}px`).toBeLessThanOrEqual(0);
    const [panel, command, signIn] = await edges(page, [".login-panel-heading", ".copy-command", ".login-form > .text-button"]);
    expect(command.slice(1), `${width}px`).toEqual(panel.slice(1));
    expect(signIn.slice(1), `${width}px`).toEqual(panel.slice(1));
  }

  await page.route("**/api/v1/setup/check", (route) => route.fulfill({ status: 204 }));
  // Only what stands behind the # is another, so the browser does not load the page again.
  await page.evaluate(
    (next) => {
      window.location.hash = next;
    },
    "Zyx-_987".padEnd(43, "y"),
  );
  await expect(page.getByRole("button", { name: "Create account" })).toBeVisible();
  await expect(page.getByLabel("Password", { exact: true })).toBeFocused();
  await expect(page).toHaveURL(/\/setup$/);
});
