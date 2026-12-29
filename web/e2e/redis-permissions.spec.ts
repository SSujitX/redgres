/** What a Redis user may do, what Redis refused it and what it stored, in a real browser. */
import type { Page, Route } from "@playwright/test";
import { expect, test } from "./e2e-fixtures";

const username = "storefront-of-the-second-warehouse";
const cache = ["del", "exists", "expire", "get", "scan", "set", "ttl"];
const app = ["del", "eval", "evalsha", "get", "set", "zrevrangebyscore"];

const json = (route: Route, body: unknown, status = 200) =>
  route.fulfill({ status, contentType: "application/json", headers: { "Cache-Control": "no-store" }, body: JSON.stringify(body) });

/** A user from before 1.6, with a rule that somebody added on the server. */
async function mockUser(page: Page) {
  const sent: unknown[] = [];
  let user = {
    username,
    enabled: true,
    key_pattern: "storefront:*",
    preset: "cache-read-write",
    protected: false,
    rule_fidelity: "limited",
    commands: cache,
    categories: [] as string[],
    by_hand: ["+client|no-evict", "~a-second-pattern-with-a-long-name:of-another-application:*"],
  };
  let keys = 12_840;
  const base = `**/api/v1/redis/users/${username}`;
  await page.route("**/api/v1/redis/users", (route) => json(route, { state: "ok", users: [user], truncated: false }));
  await page.route(base, (route) => {
    if (route.request().method() === "PATCH") {
      sent.push(route.request().postDataJSON());
      user = { ...user, preset: "app", rule_fidelity: "exact", commands: app, by_hand: [] };
      return json(route, { user, acl_persisted: true });
    }
    return json(route, { state: "ok", user });
  });
  await page.route(`${base}/connection`, (route) =>
    json(route, {
      username,
      saved_credential: { status: "present" },
      masked_url: `redis://${username}:********@127.0.0.1:6380/0`,
      masked_containers_url: `redis://${username}:********@redgres-redis:6379/0`,
      reach: "server",
    }),
  );
  await page.route(`${base}/refused`, (route) => {
    const at = { first_at: "2026-09-10T08:00:00Z", last_at: "2026-09-10T08:59:00Z" };
    return json(route, {
      refused:
        user.preset === "app"
          ? []
          : [
              { reason: "command", command: "evalsha", in_script: false, printable: true, count: 214, can_allow: true, ...at },
              { reason: "command", command: "flushdb", in_script: false, printable: true, count: 1, can_allow: false, ...at },
              {
                reason: "key",
                command: "get",
                name_start: "a-prefix-of-another-application:…",
                in_script: false,
                printable: true,
                count: 3,
                can_allow: false,
                ...at,
              },
            ],
    });
  });
  await page.route(`${base}/keys`, (route) =>
    json(route, { prefix: "storefront:", keys, bytes: keys * 410, complete: true, databases: [0, 1], others: ["reports"] }),
  );
  await page.route(`${base}/keys/clear`, (route) => {
    sent.push(route.request().postDataJSON());
    const deleted = keys;
    keys = 0;
    return json(route, { prefix: "storefront:", deleted, complete: true });
  });
  await page.route("**/api/v1/settings/changes", (route) => json(route, { switches: [{ name: "redis_key_delete", allowed: true, set_by: "console" }] }));
  return sent;
}

async function open(page: Page) {
  await page.goto("/redis");
  await page.getByRole("button", { name: new RegExp(`^${username}`) }).click();
  const details = page.getByRole("region", { name: "ACL user details" });
  await expect(details.getByRole("button", { name: "Allow evalsha" })).toBeVisible();
  await expect(details.getByText("12,840 keys")).toBeVisible();
  return details;
}

const tooWide = (page: Page, selector: string) =>
  page
    .locator(selector)
    .first()
    .evaluate((root) => {
      const box = root.getBoundingClientRect();
      return [...root.querySelectorAll<HTMLElement>("*")]
        .filter(
          (element) =>
            !element.closest(".visually-hidden, pre") && element.getClientRects().length > 0 && element.getBoundingClientRect().right > box.right + 1,
        )
        .map((element) => element.className || element.tagName);
    });

for (const [width, height] of [
  [1280, 800],
  [768, 1024],
  [360, 740],
] as const) {
  test(`the page of a user and its permissions fit at ${width} px`, async ({ shellPage: page }) => {
    await page.setViewportSize({ width, height });
    await mockUser(page);
    const details = await open(page);
    await details.locator("summary", { hasText: "Connect a container" }).click();
    expect(await tooWide(page, ".open-item")).toEqual([]);
    await details.getByRole("button", { name: "Edit permissions" }).click();
    const dialog = page.getByRole("dialog", { name: /permissions/i });
    await dialog.getByRole("radio", { name: /^Custom/ }).check();
    await dialog.getByRole("button", { name: /^Scripts/ }).click();
    await expect(dialog.getByRole("checkbox", { name: "evalsha" })).toBeVisible();
    expect(await tooWide(page, '[role="dialog"]')).toEqual([]);
    expect(await page.evaluate(() => document.documentElement.scrollWidth - window.innerWidth)).toBeLessThanOrEqual(0);
  });
}

test("a command that was refused is allowed with the same password, and rules by hand go only with a yes", async ({ shellPage: page }) => {
  const sent = await mockUser(page);
  const details = await open(page);
  await details.getByRole("button", { name: "Allow evalsha" }).click();
  const dialog = page.getByRole("dialog", { name: /permissions/i });
  await expect(dialog.getByRole("radio", { name: /^App with cache and jobs/ })).toBeChecked();
  await expect(dialog.getByText("+client|no-evict")).toBeVisible();
  const save = dialog.getByRole("button", { name: /^Save/ });
  await expect(save).toBeDisabled();
  await dialog.getByRole("checkbox", { name: "Take these rules away" }).check();
  await save.click();
  await expect(dialog).toHaveCount(0);
  await expect(details.getByText("Nothing was refused.")).toBeVisible();
  expect(sent).toEqual([
    {
      key_pattern: "storefront:*",
      preset: "app",
      drop_rules: ["+client|no-evict", "~a-second-pattern-with-a-long-name:of-another-application:*"],
    },
  ]);
});

test("the keys of a user are deleted after its prefix and the password, and the count follows", async ({ shellPage: page }) => {
  const sent = await mockUser(page);
  const details = await open(page);
  await details.getByRole("button", { name: "Delete keys" }).click();
  const dialog = page.getByRole("dialog", { name: "Delete all keys of this user?" });
  await expect(dialog).toContainText("12,840 keys");
  await expect(dialog).toContainText("reports");
  const confirm = dialog.getByRole("button", { name: "Delete keys" });
  await dialog.getByLabel("Confirm key prefix").fill("storefront");
  await dialog.getByLabel(/password/i).fill("owner password of the test");
  await expect(confirm).toBeDisabled();
  await dialog.getByLabel("Confirm key prefix").fill("storefront:");
  // In the page it is an outline. In the window it looks like in every window that deletes.
  const clear = "rgba(0, 0, 0, 0)";
  await expect(details.getByRole("button", { name: "Delete keys", includeHidden: true }).first()).toHaveCSS("background-color", clear);
  await expect(confirm).not.toHaveCSS("background-color", clear);
  const letters = (selector: string) =>
    dialog
      .locator(selector)
      .first()
      .evaluate((element) => getComputedStyle(element).fontSize);
  expect(await letters("p")).toBe(await letters("label"));
  await confirm.click();
  await expect(details.getByText("12,840 keys deleted.")).toBeVisible();
  await expect(details.getByText("No keys")).toBeVisible();
  expect(sent).toEqual([{ prefix_confirmation: "storefront:", owner_password: "owner password of the test" }]);
});
