/** Settings: five parts on one page, and the ways that lead to each of them. */
import type { Page } from "@playwright/test";
import { test, expect } from "./e2e-fixtures";

const viewports = [
  { width: 360, height: 800 },
  { width: 640, height: 400 },
  { width: 768, height: 1024 },
  { width: 1280, height: 800 },
  { width: 1600, height: 1000 },
] as const;

const access = {
  available: true,
  open: true,
  applying: false,
  failed: "",
  closed_because: "",
  not_renewed_since: "",
  address: "203.0.113.7",
  suggested_address: "203.0.113.7",
  sources: ["198.51.100.4/32", "2001:db8:85a3:8d3:1319:8a2e:370:7348/128", "10.0.0.0/8", "172.16.0.0/12"],
  direct_port: "5432",
  pooled_port: "6432",
  certificate: "self_signed",
  your_address: "198.51.100.4",
};

/** The slowest answer decides how much the page grows above the part that is shown. */
async function mockAccess(page: Page, after = 0) {
  await page.route("**/api/v1/postgres/access", async (route) => {
    await new Promise((done) => setTimeout(done, after));
    await route.fulfill({ json: { access } });
  });
}

const heading = (page: Page, name: string) => page.getByRole("heading", { level: 2, name });

async function topOf(page: Page, name: string) {
  return Math.round((await heading(page, name).boundingBox())?.y ?? -1);
}

for (const { width, height } of viewports) {
  test(`every control ends at the same edge at ${width}x${height}`, async ({ shellPage: page }) => {
    await page.setViewportSize({ width, height });
    await mockAccess(page);
    await page.goto("/settings");
    await expect(page.getByRole("button", { name: "Close access" })).toBeVisible();
    await expect(page.getByRole("combobox", { name: "Server logs" })).toBeVisible();
    await expect(page.getByRole("button", { name: "Add a way" })).toBeVisible();
    expect(await page.evaluate(() => document.documentElement.scrollWidth - window.innerWidth)).toBeLessThanOrEqual(0);

    const page_ = page.locator(".settings-page");
    const rows = await page_.evaluate((root) =>
      [...root.querySelectorAll(".setting-row")].map((row) => {
        const box = row.getBoundingClientRect();
        const control = row.lastElementChild!.getBoundingClientRect();
        const name = row.firstElementChild!.getBoundingClientRect();
        return { left: Math.round(name.left), control: Math.round(control.right), row: Math.round(box.right) };
      }),
    );
    expect(rows).toHaveLength(15);
    expect(new Set(rows.map((row) => row.left)).size).toBe(1);
    expect(new Set(rows.map((row) => row.row)).size).toBe(1);
    if (width >= 768) {
      expect(rows.filter((row) => row.control !== row.row)).toEqual([]);
    }
    // Every part has one heading, and they stand in one line.
    const heads = await page_.locator("h2").evaluateAll((items) => items.map((item) => Math.round(item.getBoundingClientRect().left)));
    expect(heads).toHaveLength(5);
    expect(new Set(heads).size).toBe(1);
  });
}

test("a part that another page leads to stays below the top bar while the parts above it load", { tag: "@browsers" }, async ({ shellPage: page }) => {
  await page.setViewportSize({ width: 1280, height: 600 });
  await mockAccess(page, 700);
  await page.goto("/audit");
  await page.getByRole("button", { name: "Change how long they stay" }).click();
  await expect(page).toHaveURL(/\/settings$/);
  await expect(heading(page, "Logs and records")).toBeFocused();
  await expect(page.getByRole("combobox", { name: "Server logs" })).toBeAttached();
  const first = await topOf(page, "Logs and records");
  const bar = await page.evaluate(() => document.querySelector(".topbar")?.getBoundingClientRect().bottom ?? 0);
  expect(first).toBeGreaterThan(bar);
  await expect(page.getByRole("button", { name: "Close access" })).toBeAttached();
  expect(Math.abs((await topOf(page, "Logs and records")) - first)).toBeLessThanOrEqual(2);
  expect(first).toBeLessThan(300);
});

for (const viewport of viewports) {
  for (const last of ["postgres/access", "storage", "settings/changes", "alerts"]) {
    test(`a part comes as far up as the page allows at ${viewport.width}x${viewport.height} with ${last} last`, async ({
      shellPage: page,
    }) => {
      await page.setViewportSize(viewport);
      await mockAccess(page);
      await page.route(`**/api/v1/${last}`, async (route) => {
        await new Promise((done) => setTimeout(done, 300));
        await route.fallback();
      });
      await page.goto("/audit");
      const answered = page.waitForResponse(`**/api/v1/${last}`);
      await page.getByRole("button", { name: "Change how long they stay" }).click();
      await answered;
      await expect(page.getByRole("button", { name: "Close access" })).toBeAttached();
      await expect(page.getByRole("combobox", { name: "Server logs" })).toBeAttached();
      await expect(page.getByRole("switch", { name: "Delete Redis keys" })).toBeEnabled();
      await expect(page.getByRole("button", { name: "Add a way" })).toBeAttached();
      await expect
        .poll(() =>
          page.evaluate(() => {
            const bar = document.querySelector(".topbar")!.getBoundingClientRect().bottom;
            const below = document.getElementById("settings-records")!.getBoundingClientRect().top - bar;
            const rest = document.documentElement.scrollHeight - window.innerHeight - window.scrollY;
            return below >= 0 && Math.min(below - 32, rest) <= 1;
          }),
        )
        .toBe(true);
    });
  }
}

test("a part does not come back once the owner has scrolled on", async ({ shellPage: page }) => {
  await page.setViewportSize({ width: 360, height: 800 });
  await mockAccess(page, 700);
  await page.goto("/audit");
  await page.getByRole("button", { name: "Change how long they stay" }).click();
  await expect(heading(page, "Logs and records")).toBeFocused();
  await expect(page.getByRole("combobox", { name: "Server logs" })).toBeAttached();
  await page.mouse.move(180, 400);
  // Firefox goes one window at most with each turn of the wheel.
  await expect(async () => {
    await page.mouse.wheel(0, -5000);
    await expect.poll(() => page.evaluate(() => window.scrollY), { timeout: 300 }).toBe(0);
  }).toPass();
  await expect(page.getByRole("button", { name: "Close access" })).toBeAttached();
  expect(await page.evaluate(() => window.scrollY)).toBe(0);
});

test("a part is chosen for one visit only", async ({ shellPage: page }) => {
  const title = (name: string) => page.getByRole("heading", { level: 1, name });
  const menu = (name: string) => page.getByRole("navigation").first().getByRole("link", { name, exact: true });
  await page.setViewportSize({ width: 1280, height: 600 });
  await mockAccess(page);
  await page.goto("/audit");
  const lead = page.getByRole("button", { name: "Change how long they stay" });
  await lead.click();
  await expect(heading(page, "Logs and records")).toBeFocused();

  // Back, and forward again: each page starts at its own heading.
  await page.goBack();
  await expect(title("Audit")).toBeFocused();
  await page.goForward();
  await expect(title("Settings")).toBeFocused();

  await page.goBack();
  await lead.click();
  await expect(heading(page, "Logs and records")).toBeFocused();
  await menu("Audit").click();
  await expect(title("Audit")).toBeFocused();
  await menu("Settings").click();
  await expect(title("Settings")).toBeFocused();
  expect(await page.evaluate(() => window.scrollY)).toBe(0);
});

test("the password is changed from here, and the button has the focus again", async ({ shellPage: page }) => {
  await page.goto("/settings");
  const change = page.getByRole("region", { name: "Your sign-in" }).getByRole("button", { name: "Change password" });
  await change.press("Enter");
  await expect(page.getByRole("dialog")).toBeVisible();
  await page.keyboard.press("Escape");
  await expect(page.getByRole("dialog")).toHaveCount(0);
  await expect(change).toBeFocused();
});

for (const viewport of viewports) {
  test(`a switch does not move once it can be used at ${viewport.width}x${viewport.height}`, async ({ shellPage: page }) => {
    await page.setViewportSize(viewport);
    let answer = () => {};
    const waiting = new Promise<void>((done) => (answer = done));
    await page.route("**/api/v1/postgres/access", async (route) => {
      await waiting;
      await route.fulfill({ json: { access } });
    });
    await page.goto("/settings");
    await expect(page.getByRole("combobox", { name: "Server logs" })).toBeAttached();
    // The one among the alerts opens a question first, so it waits for nothing.
    const parts = page.locator(".settings-part:not([aria-labelledby='settings-alerts'])");
    const switches = parts.getByRole("switch");
    await expect(switches).toHaveCount(6);
    // The switches have their answer. What stands above them does not, and it can still push them down.
    for (const item of await switches.all()) {
      await expect(item).toBeDisabled();
    }
    // From the first moment on that a switch can be used, and long after it.
    const places = page.evaluate(
      () =>
        new Promise<number[][]>((done) => {
          const seen: number[][] = [];
          const look = () => {
            const items = [...document.querySelectorAll<HTMLButtonElement>('[role="switch"]:not([aria-labelledby="setting-sign-ins-name"])')];
            if (items.some((item) => !item.disabled)) {
              seen.push(items.map((item) => Math.round(item.getBoundingClientRect().top + window.scrollY)));
            }
            if (seen.length < 30) {
              requestAnimationFrame(look);
            } else {
              done(seen);
            }
          };
          look();
        }),
    );
    answer();
    await expect(page.getByRole("button", { name: "Close access" })).toBeAttached();
    expect(new Set((await places).map(String)).size).toBe(1);
  });
}
