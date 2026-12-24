/** The connection URL on the page of a Redis user, in a real browser. */
import type { Page, Route } from "@playwright/test";
import { expect, test } from "./e2e-fixtures";

const username = "billing-queue-of-the-second-warehouse";
const password = "canary-password-32-characters-xx";
const url = `redis://${username}:${password}@127.0.0.1:6380/0`;

const json = (route: Route, body: unknown, status = 200) =>
  route.fulfill({ status, contentType: "application/json", headers: { "Cache-Control": "no-store" }, body: JSON.stringify(body) });

/** `saved` can change while the page is open, as after Rotate. */
async function mockRedisUser(page: Page, state: { saved: string; reach?: string }) {
  const user = {
    username,
    enabled: true,
    key_pattern: "billing-queue:*",
    preset: "queue-worker",
    queue_kind: "lists",
    protected: false,
    rule_fidelity: "exact",
    commands: ["brpop", "llen", "lpush", "rpush"],
    categories: [],
  };
  const base = "**/api/v1/redis/users";
  const credential = { username, password, one_time: false, urls: { primary: url, reach: state.reach ?? "server" } };
  await page.route(base, (route) => json(route, { state: "ok", users: [user], truncated: false }));
  await page.route(`${base}/${username}`, (route) => json(route, { state: "ok", user }));
  await page.route(`${base}/${username}/connection`, (route) =>
    json(route, {
      username,
      saved_credential: { status: state.saved },
      masked_url: url.replace(password, "********"),
      reach: state.reach ?? "server",
    }),
  );
  await page.route(`${base}/${username}/connection/reveal`, (route) => json(route, { credential }));
  await page.route(`${base}/${username}/credentials/rotate`, (route) => {
    state.saved = "present";
    return json(route, { user, credential, acl_persisted: true });
  });
}

async function openRedisUser(page: Page) {
  await page.goto("/redis");
  await page.getByRole("button", { name: new RegExp(`^${username}`) }).click();
  const details = page.getByRole("region", { name: "ACL user details" });
  await expect(details.locator(".db-connect")).toBeVisible();
  return details;
}

for (const [width, height] of [[1440, 900], [1100, 800], [1024, 768], [768, 1024], [390, 844], [320, 640]] as const) {
  test(`the URL of a Redis user fits at ${width} px`, async ({ shellPage: page }) => {
    await page.setViewportSize({ width, height });
    await mockRedisUser(page, { saved: "present" });
    const details = await openRedisUser(page);
    const block = details.locator(".db-connect");
    expect(await page.evaluate(() => document.documentElement.scrollWidth - window.innerWidth)).toBeLessThanOrEqual(0);
    const outside = await block.evaluate((root) => {
      const box = root.getBoundingClientRect();
      return [...root.querySelectorAll<HTMLElement>("*")]
        .filter((element) => !element.closest(".visually-hidden") && element.getClientRects().length > 0)
        .filter((element) => element.getBoundingClientRect().right > box.right + 1 || element.scrollWidth > element.clientWidth + 1 && getComputedStyle(element).display !== "inline")
        .map((element) => element.className || element.tagName);
    });
    expect(outside).toEqual([]);
    // The block stands on the same left edge as the name above and the facts below.
    const left = (selector: string) => details.locator(selector).first().evaluate((element) => element.getBoundingClientRect().left);
    expect(await left(".db-connect")).toBeCloseTo(await left(".open-head"), 0);
    expect(await left(".db-connect")).toBeCloseTo(await left(".acl-access"), 0);
    // The actions stay in one line, except on the narrowest phones.
    const tops = await details.locator(".open-head .form-actions > button").evaluateAll((buttons) => buttons.map((button) => button.getBoundingClientRect().top));
    expect(tops).toHaveLength(4);
    expect(new Set(tops.map(Math.round)).size).toBeLessThanOrEqual(width < 400 ? 2 : 1);
  });
}

test("copies the URL with the password, and shows it nowhere", async ({ shellPage: page, context }) => {
  await context.grantPermissions(["clipboard-read", "clipboard-write"]);
  await mockRedisUser(page, { saved: "present" });
  const details = await openRedisUser(page);
  await details.getByRole("button", { name: "Copy URL" }).click();
  await expect(details.getByRole("button", { name: "Copy URL" })).toHaveText("Copied");
  expect(await page.evaluate(() => navigator.clipboard.readText())).toBe(url);
  expect(await page.content()).not.toContain(password);
});

test("a user without a saved password gets one with Rotate, and the URL can be copied then", async ({ shellPage: page }) => {
  await mockRedisUser(page, { saved: "missing" });
  const details = await openRedisUser(page);
  await expect(details.getByRole("button", { name: "Copy URL" })).toHaveCount(0);
  await details.locator(".db-connect").getByRole("button", { name: "Rotate" }).click();
  await page.getByLabel("Confirm username").fill(username);
  await page.getByRole("button", { name: "Rotate now" }).click();
  const ticket = page.getByRole("alertdialog", { name: /^Connect as/ });
  await expect(ticket).toContainText(password);
  await ticket.getByRole("button", { name: "Done" }).click();
  await expect(details.getByRole("button", { name: "Copy URL" })).toBeEnabled();
  expect(await page.content()).not.toContain(password);
});
