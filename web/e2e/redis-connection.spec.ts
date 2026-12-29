/** The connection URLs on the page of a Redis user, in a real browser. */
import type { Page, Route } from "@playwright/test";
import { expect, pasted, test } from "./e2e-fixtures";

const username = "billing-queue-of-the-second-warehouse";
const password = "canary-password-32-characters-xx";
const url = `redis://${username}:${password}@127.0.0.1:6380/0`;
const containersUrl = `redis://${username}:${password}@redgres-redis:6379/0`;

const json = (route: Route, body: unknown, status = 200) =>
  route.fulfill({ status, contentType: "application/json", headers: { "Cache-Control": "no-store" }, body: JSON.stringify(body) });

/** `saved` can change while the page is open, as after Rotate. */
async function mockRedisUser(page: Page, state: { saved: string; enabled?: boolean; reach?: string; connectionAfter?: Promise<void> }) {
  const user = {
    username,
    enabled: state.enabled ?? true,
    key_pattern: "billing-queue:*",
    preset: "queue-worker",
    queue_kind: "lists",
    protected: false,
    rule_fidelity: "exact",
    commands: ["brpop", "llen", "lpush", "rpush"],
    categories: [],
  };
  const base = "**/api/v1/redis/users";
  const credential = { username, password, one_time: false, urls: { primary: url, containers: containersUrl, reach: state.reach ?? "server" } };
  await page.route(base, (route) => json(route, { state: "ok", users: [user], truncated: false }));
  await page.route(`${base}/${username}`, (route) => json(route, { state: "ok", user }));
  await page.route(`${base}/${username}/connection`, async (route) => {
    await state.connectionAfter;
    await json(route, {
      username,
      saved_credential: { status: state.saved },
      masked_url: url.replace(password, "********"),
      masked_containers_url: containersUrl.replace(password, "********"),
      reach: state.reach ?? "server",
    });
  });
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

for (const [width, height] of [
  [1440, 900],
  [1100, 800],
  [1024, 768],
  [768, 1024],
  [390, 844],
  [320, 640],
] as const) {
  test(`the URL of a Redis user fits at ${width} px`, async ({ shellPage: page }) => {
    await page.setViewportSize({ width, height });
    await mockRedisUser(page, { saved: "present" });
    const details = await openRedisUser(page);
    const block = details.locator(".db-connect");
    expect(await page.evaluate(() => document.documentElement.scrollWidth - window.innerWidth)).toBeLessThanOrEqual(0);
    const outside = await block.evaluate((root) => {
      const box = root.getBoundingClientRect();
      return (
        [...root.querySelectorAll<HTMLElement>("*")]
          .filter((element) => !element.closest(".visually-hidden") && element.getClientRects().length > 0)
          // A link counts the room for the finger around it as something of its own.
          .filter(
            (element) =>
              element.getBoundingClientRect().right > box.right + 1 ||
              (element.scrollWidth > element.clientWidth + 1 && getComputedStyle(element).display !== "inline" && !element.matches(".doc-link")),
          )
          .map((element) => element.className || element.tagName)
      );
    });
    expect(outside).toEqual([]);
    // The block stands on the same left edge as the name above and the facts below.
    const left = (selector: string) =>
      details
        .locator(selector)
        .first()
        .evaluate((element) => element.getBoundingClientRect().left);
    expect(await left(".db-connect")).toBeCloseTo(await left(".open-head"), 0);
    expect(await left(".db-connect")).toBeCloseTo(await left(".acl-access"), 0);
    // The actions stay in one line, except on the narrowest phones.
    const tops = await details
      .locator(".open-head .form-actions > button")
      .evaluateAll((buttons) => buttons.map((button) => button.getBoundingClientRect().top));
    expect(tops).toHaveLength(4);
    expect(new Set(tops.map(Math.round)).size).toBeLessThanOrEqual(width < 400 ? 2 : 1);
  });
}

for (const [width, height, enabled] of [
  [1440, 900, true],
  [1440, 900, false],
  [1024, 768, true],
  [390, 844, true],
  [390, 844, false],
] as const) {
  test(`nothing moves when the URL of a user that is ${enabled ? "enabled" : "disabled"} arrives, at ${width} px`, async ({ shellPage: page }) => {
    await page.setViewportSize({ width, height });
    let arrive = () => {};
    await mockRedisUser(page, { saved: "present", enabled, connectionAfter: new Promise((resolve) => (arrive = resolve)) });
    const details = await openRedisUser(page);
    const rotate = details.getByRole("button", { name: "Rotate" });
    await expect(details.getByText("Loading connection.")).toBeAttached();
    await expect(details.getByRole("button", { name: "Reveal" })).toBeDisabled();
    await expect(details).toHaveAttribute("aria-busy", "true");
    const places = async () => [await rotate.boundingBox(), await details.getByRole("button", { name: "Show these keys" }).boundingBox()];
    const before = await places();
    arrive();
    await expect(details.getByRole("button", { name: "Copy URL for programs" })).toBeEnabled();
    await expect(details).toHaveAttribute("aria-busy", "false");
    expect(await places()).toEqual(before);
  });
}

test("the ticket stands below the name, and closing it goes back to Reveal", async ({ shellPage: page }) => {
  await mockRedisUser(page, { saved: "present" });
  const details = await openRedisUser(page);
  const reveal = details.getByRole("button", { name: "Reveal" });
  await reveal.click();
  const ticket = details.getByRole("alertdialog");
  const name = details.getByRole("heading", { level: 2 }).first();
  expect((await ticket.boundingBox())!.y).toBeGreaterThan((await name.boundingBox())!.y);
  await ticket.getByRole("button", { name: "Done" }).click();
  await expect(reveal).toBeFocused();
});

test("copies the URLs with the password, and shows it nowhere", async ({ shellPage: page }) => {
  await mockRedisUser(page, { saved: "present" });
  const details = await openRedisUser(page);
  await details.getByRole("button", { name: "Copy URL for programs" }).click();
  await expect(details.getByRole("button", { name: "Copy URL for programs" })).toHaveText("Copied");
  expect(await pasted(page)).toBe(url);
  await details.getByRole("button", { name: "Copy URL for containers" }).click();
  await expect(details.getByRole("button", { name: "Copy URL for containers" })).toHaveText("Copied");
  expect(await pasted(page)).toBe(containersUrl);
  expect(await page.content()).not.toContain(password);
});

test("a user without a saved password gets one with Rotate, and the URL can be copied then", async ({ shellPage: page }) => {
  await mockRedisUser(page, { saved: "missing" });
  const details = await openRedisUser(page);
  await expect(details.getByRole("button", { name: "Copy URL for programs" })).toHaveCount(0);
  await details.locator(".db-connect").getByRole("button", { name: "Rotate" }).click();
  await page.getByLabel("Confirm username").fill(username);
  await page.getByRole("button", { name: "Rotate now" }).click();
  const ticket = page.getByRole("alertdialog", { name: /^Connect as/ });
  await expect(ticket).toContainText(password);
  await ticket.getByRole("button", { name: "Done" }).click();
  await expect(details.getByRole("button", { name: "Copy URL for programs" })).toBeEnabled();
  expect(await page.content()).not.toContain(password);
});
