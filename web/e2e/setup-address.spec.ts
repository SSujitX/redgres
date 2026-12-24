import { expect, test, type Page } from "./e2e-fixtures";

const SETUP_ADDRESS = "http://203.0.113.10:8989";

/** Opens the console on the setup address. The browser gets it from the local server; nothing goes to that address. */
async function openSetupAddress(page: Page) {
  const local = new URL(page.url()).origin;
  await page.route(`${SETUP_ADDRESS}/**`, (route) => {
    const { pathname, search } = new URL(route.request().url());
    return pathname.startsWith("/api/") ? route.fallback() : route.continue({ url: `${local}${pathname}${search}` });
  });
  await page.goto(SETUP_ADDRESS);
  await expect(page.getByRole("button", { name: "owner" })).toBeVisible({ timeout: 15_000 });
}

for (const width of [390, 1440]) {
  test(`Overview says at ${width} that the setup address is not encrypted, and leads to the domain`, async ({ shellPage: page }) => {
    await page.setViewportSize({ width, height: 900 });
    const note = page.getByText("This address is not encrypted");
    await expect(page.getByRole("heading", { name: "Recent audit" })).toBeVisible();
    await expect(note).toHaveCount(0);

    await openSetupAddress(page);
    await expect(note).toHaveText(
      "This address is not encrypted, so a password you type or reveal here could be read on its way. Use your own domain instead.",
    );
    const title = (await page.getByRole("heading", { name: "Overview", level: 1 }).boundingBox())!;
    const box = (await note.boundingBox())!;
    expect(box.x).toBeCloseTo(title.x, 0);
    expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(width);

    await page.route("**/api/v1/domain", (route) => route.fulfill({ json: { configured: false } }));
    await note.getByRole("button", { name: "your own domain" }).click();
    await expect(page.getByRole("heading", { name: "Domain & Network", level: 1 })).toBeVisible();
    await expect(note).toHaveCount(0);
  });
}

for (const [width, height] of [
  [390, 800],
  [1440, 900],
]) {
  test(`closing the address at ${width} that the page is open on leaves only the way on`, async ({ shellPage: page }) => {
    await page.setViewportSize({ width, height });
    await page.route("**/api/v1/domain", (route) =>
      route.fulfill({
        json: {
          configured: true,
          zone: "example.com",
          hostname: "console.example.com",
          credential: "api_token",
          access: "allow",
          bootstrap_still_open: true,
          tls: { db: "issued", rs: "issued" },
        },
      }),
    );
    await openSetupAddress(page);
    await page.getByRole("button", { name: "your own domain" }).click();
    await page.getByRole("button", { name: "Close it now" }).click();
    await page.getByLabel("Confirm hostname").fill("console.example.com");
    await page.route("**/api/v1/domain/confirm-reachable", async (route) => {
      await route.fulfill({ json: { ok: true, bootstrap_still_open: false, bootstrap_closed: true } });
      await page.route(`${SETUP_ADDRESS}/**`, (later) => later.abort("connectionrefused"));
    });
    await page.getByRole("button", { name: "Close address" }).click();

    const note = page.getByText("The setup address is closed for good.");
    await expect(note).toBeVisible();
    await expect(page.getByRole("heading", { level: 1 })).toBeFocused();
    const main = page.getByRole("main");
    await expect(main.getByRole("button")).toHaveCount(0);
    await expect(main.getByRole("alert")).toHaveCount(0);
    await expect(main.getByRole("link", { name: "https://console.example.com" })).toBeVisible();
    expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(width);
    if (process.env.SETUP_PICTURES) {
      await page.screenshot({ path: `${process.env.SETUP_PICTURES}/closed-${width}.png` });
    }
  });
}
