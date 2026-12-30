/** As many databases and Redis users as Redgres promises to manage, in a real browser (NFR-003). */
import type { Page } from "@playwright/test";
import { backup, mockBackups } from "./backups-data";
import { expect, test } from "./e2e-fixtures";

const users = Array.from({ length: 5_000 }, (_, index) => {
  const username = `shop-${String(index).padStart(4, "0")}`;
  return {
    username,
    enabled: index % 50 !== 0,
    key_pattern: `${username}:*`,
    preset: "app",
    protected: false,
    rule_fidelity: "exact",
  };
});
const databases = Array.from({ length: 500 }, (_, index) => {
  const name = `shop_${String(index).padStart(3, "0")}`;
  return {
    name,
    owner: `app_${name}`,
    size: `${index + 8} MB`,
    size_bytes: (index + 8) << 20,
    connection_count: index % 7,
    managed: true,
  };
});

async function mockUsers(page: Page) {
  await page.route("**/api/v1/redis/users**", (route) => {
    const url = new URL(route.request().url());
    if (!url.pathname.endsWith("/users")) {
      const user = users.find(({ username }) => url.pathname.split("/")[5] === username);
      return url.pathname.endsWith(user?.username ?? "")
        ? route.fulfill({
            json: { state: "ok", user: { ...user, commands: ["get"], categories: [] } },
          })
        : route.fulfill({ json: {} });
    }
    const found = users.filter(({ username }) => username.includes(url.searchParams.get("q") ?? ""));
    const from = Number(url.searchParams.get("cursor") ?? 0);
    const more = from + 500 < found.length;
    return route.fulfill({
      json: {
        state: "ok",
        users: found.slice(from, from + 500),
        total: found.length,
        truncated: more,
        ...(more ? { next_cursor: String(from + 500) } : {}),
      },
    });
  });
}

/** Until the browser has drawn what the press changed. */
async function timed(page: Page, press: () => Promise<unknown>) {
  const before = Date.now();
  await press();
  await page.evaluate(() => new Promise((done) => requestAnimationFrame(() => setTimeout(done))));
  return Date.now() - before;
}

test("5,000 Redis users can be found, and all of them drawn", async ({ shellPage: page }) => {
  await mockUsers(page);
  await page.goto("/redis");
  // Looking through 5,000 buttons by their names takes longer than what is measured here.
  test.setTimeout(120_000);
  const row = (name: string) => page.locator(`[data-row="${name}"]`);
  await expect(page.getByText("500 of 5,000 users shown")).toBeVisible();

  const field = page.getByRole("searchbox", { name: "Search ACL users" });
  await field.fill("shop-4999");
  await field.press("Enter");
  await expect(page.getByText("1 user", { exact: true })).toBeVisible();
  await row("shop-4999").click();
  await expect(page.getByRole("region", { name: "ACL user details" }).getByRole("heading", { name: "shop-4999" })).toBeVisible();
  await page.getByRole("button", { name: "All users" }).click();
  await field.fill("");
  await expect(page.getByText("500 of 5,000 users shown")).toBeVisible();

  const took: number[] = [];
  for (let shown = 1_000; shown <= 5_000; shown += 500) {
    took.push(
      await timed(page, async () => {
        await page.locator(".browse-more button").click();
        await expect(page.locator(".browse-more p")).toHaveText(shown < 5_000 ? `${shown.toLocaleString("en-US")} of 5,000 users shown` : "5,000 users");
      }),
    );
  }
  await expect(page.locator("[data-row]")).toHaveCount(5_000);
  const opened = await timed(page, async () => {
    await row("shop-4321").click();
    await expect(page.locator(".open-title h2", { hasText: "shop-4321" })).toBeVisible();
  });
  // The rows stay, out of sight: taking 5,000 away and drawing them again would be most of the work.
  await expect(page.locator(".browse")).toBeHidden();
  await expect(page.locator("[data-row]")).toHaveCount(5_000);
  const back = await timed(page, async () => {
    await page.locator("button", { hasText: "All users" }).click();
    await expect(row("shop-4321")).toBeFocused();
  });
  test.info().annotations.push({
    type: "milliseconds",
    description: `each further 500 users ${took.join(", ")}; opening one ${opened}; back to all 5,000 ${back}`,
  });
  // A page that takes seconds for a press is broken, on a busy computer too.
  expect(Math.max(...took, opened, back)).toBeLessThan(5_000);
});

test("500 databases stand there before they are measured", async ({ shellPage: page }) => {
  let measured = false;
  await page.route("**/api/v1/postgres/databases", (route) =>
    route.fulfill({
      json: measured
        ? { databases }
        : {
            databases: databases.map((one, index) => (index < 40 ? one : { ...one, size: "", size_bytes: null })),
            sizes_pending: true,
          },
    }),
  );
  await page.goto("/postgres");
  const last = page.locator('[data-row="shop_499"]');
  await expect(last).toContainText("Measuring");
  await expect(page.locator('[data-row="shop_039"]')).toContainText("47.0 MB");
  measured = true;
  await expect(last).toContainText("507.0 MB");
});

test("one of 500 databases can be restored from two weeks of backups", async ({ shellPage: page }) => {
  const all = databases.map(({ name, size_bytes }) => ({ name, size_bytes, test: "passed" as const, restore: "" }));
  const backups = Array.from({ length: 14 }, (_, day) => backup(day + 1, `2026-12-${25 - day}T02:41:07Z`, { databases: all, newest_good: day === 0 }));
  await mockBackups(page, { backups });
  await page.goto("/backups");
  const list = page.locator(".backup-list");
  await expect(list).toContainText("500 databases");
  const what = page.getByLabel("What", { exact: true });
  const opened = await timed(page, async () => {
    await list
      .getByRole("button", { name: /Restore/ })
      .first()
      .click();
    await expect(what).toBeVisible();
  });
  const chosen = await timed(page, async () => {
    await what.selectOption({ label: "shop_499 (not on this server)" });
    await expect(page.getByText("is made on this server", { exact: false })).toBeVisible();
  });
  test.info().annotations.push({ type: "milliseconds", description: `opening the dialog ${opened}; choosing a database ${chosen}` });
  expect(Math.max(opened, chosen)).toBeLessThan(5_000);
});
