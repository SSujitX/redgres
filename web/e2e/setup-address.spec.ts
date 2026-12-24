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
      "This address is not encrypted, so a password you type or reveal here could be read on its way. Connect a domain: once you sign in there, this address closes by itself.",
    );
    const title = (await page.getByRole("heading", { name: "Overview", level: 1 }).boundingBox())!;
    const box = (await note.boundingBox())!;
    expect(box.x).toBeCloseTo(title.x, 0);
    expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(width);

    await page.route("**/api/v1/domain", (route) => route.fulfill({ json: { configured: false } }));
    await note.getByRole("button", { name: "Connect a domain" }).click();
    await expect(page.getByRole("heading", { name: "Domain & Network", level: 1 })).toBeVisible();
    await expect(note).toHaveCount(0);
  });
}
