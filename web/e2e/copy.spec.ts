/**
 * Every way to copy, as somebody sees it who pastes afterwards. A page on the setup address has no clipboard of its own,
 * and Safari takes a value only from the press itself, so a value that comes later is asked for within the press.
 */
import type { Page } from "@playwright/test";
import { expect, openSetupAddress, pasted, test } from "./e2e-fixtures";

const username = "billing-queue";
const password = "canary-password-32-characters-xx";
const url = `redis://${username}:${password}@127.0.0.1:6380/0`;
const masked = url.replace(password, "********");

/** A Redis user whose URL is answered `after` this long, or only once the owner password was typed. */
async function mockUser(page: Page, { after = 0, asks = false } = {}) {
  const base = "**/api/v1/redis/users";
  const user = {
    username,
    enabled: true,
    key_pattern: `${username}:*`,
    preset: "queue-worker",
    queue_kind: "lists",
    protected: false,
    rule_fidelity: "exact",
    commands: ["lpush"],
    categories: [],
  };
  await page.route(base, (route) => route.fulfill({ json: { state: "ok", users: [user], truncated: false } }));
  await page.route(`${base}/${username}`, (route) => route.fulfill({ json: { state: "ok", user } }));
  await page.route(`${base}/${username}/connection`, (route) =>
    route.fulfill({ json: { username, saved_credential: { status: "present" }, masked_url: masked, masked_containers_url: masked, reach: "server" } }),
  );
  let locked = asks;
  await page.route("**/api/v1/auth/confirm", (route) => {
    locked = false;
    return route.fulfill({ status: 204 });
  });
  await page.route(`${base}/${username}/connection/reveal`, async (route) => {
    await new Promise((done) => setTimeout(done, after));
    await route.fulfill(
      locked
        ? { status: 403, json: { error: { code: "password_needed", message: "Owner password is needed" } } }
        : { json: { credential: { username, password, one_time: false, urls: { primary: url, containers: url, reach: "server" } } } },
    );
  });
}

/** Notes whether the press still counted whenever the page turned to the clipboard. */
async function watchClipboard(page: Page) {
  await page.addInitScript(() => {
    const asked: string[] = [];
    Object.assign(window, { asked });
    for (const name of ["write", "writeText"] as const) {
      const own = navigator.clipboard?.[name] as ((value: unknown) => Promise<void>) | undefined;
      if (own) {
        Object.defineProperty(navigator.clipboard, name, {
          value(value: unknown) {
            asked.push(`${name} ${navigator.userActivation.isActive ? "within the press" : "too late"}`);
            return own.call(navigator.clipboard, value);
          },
        });
      }
    }
  });
}

const ways = [
  { where: "over HTTPS", open: (page: Page, path: string) => page.goto(path), secure: true },
  { where: "on the setup address", open: openSetupAddress, secure: false },
];

for (const { where, open, secure } of ways) {
  test.describe(`copy ${where}`, { tag: "@browsers" }, () => {
    test.beforeEach(async ({ shellPage: page }) => {
      await watchClipboard(page);
    });

    test("a command", async ({ shellPage: page }) => {
      await page.route("**/api/v1/domain", (route) => route.fulfill({ json: { configured: false } }));
      await open(page, "/docs");
      expect(await page.evaluate(() => [window.isSecureContext, "clipboard" in navigator])).toEqual([secure, secure]);
      const article = page.locator('[data-article="logs"]');
      await article.click();
      const copy = page.getByRole("button", { name: "Copy: Make the console log more" });
      await copy.click();
      await expect(copy).toHaveText("Copied");
      expect(await pasted(page)).toMatch(/^sed -i .*\nprintf .*\nsystemctl restart redgres\.service$/);
    });

    // A server far away, and one that nobody waits for any more.
    for (const after of [0, 1500]) {
      test(`a URL whose password comes ${after} ms after the press`, async ({ shellPage: page }) => {
        await mockUser(page, { after });
        await open(page, "/redis");
        await page.getByRole("button", { name: new RegExp(`^${username}`) }).click();
        const details = page.getByRole("region", { name: "ACL user details" });
        const copy = details.locator(".db-connect").getByRole("button", { name: "Copy URL for programs" });
        const ticket = page.getByRole("alertdialog");
        await copy.click();
        await expect(copy.and(page.getByText("Copied")).or(ticket)).toBeVisible();
        if (secure) {
          expect(await page.evaluate(() => (window as unknown as { asked: string[] }).asked[0])).toBe("write within the press");
          await expect(ticket).toHaveCount(0);
        } else if (await ticket.isVisible()) {
          // Without a clipboard the press may be over by then. The value is there now, so the next one is in time.
          await expect(page.getByRole("alert")).toContainText("Use the copy buttons below.");
          await ticket.getByRole("button", { name: "Copy URL for programs" }).click();
          await expect(ticket.getByRole("button", { name: "Copy URL for programs" })).toHaveText("Copied");
        }
        expect(await pasted(page)).toBe(url);
      });
    }

    test("a URL for which the owner password is asked first", async ({ shellPage: page }) => {
      await mockUser(page, { asks: true });
      await open(page, "/redis");
      await page.getByRole("button", { name: new RegExp(`^${username}`) }).click();
      const details = page.getByRole("region", { name: "ACL user details" });
      const copy = details.locator(".db-connect").getByRole("button", { name: "Copy URL for programs" });
      const ticket = page.getByRole("alertdialog");
      await copy.click();
      const question = page.getByRole("dialog", { name: "Type your password again" });
      await question.getByLabel("Your Redgres password").fill("the owner password");
      await question.getByRole("button", { name: "Continue" }).click();
      await expect(question).toHaveCount(0);
      await expect(copy.and(page.getByText("Copied")).or(ticket)).toBeVisible();
      if (await ticket.isVisible()) {
        await ticket.getByRole("button", { name: "Copy URL for programs" }).click();
        await expect(ticket.getByRole("button", { name: "Copy URL for programs" })).toHaveText("Copied");
      }
      expect(await pasted(page)).toBe(url);
    });
  });
}
