import { badHealth, calmHealth, finishedDomain, limitedDomain, limitedHealth, mockDomain } from "./domain-data";
import { CSRF_CANARY, expect, test } from "./e2e-fixtures";

test("a domain that is well says until when, and asks for nothing", async ({ shellPage: page }) => {
  await mockDomain(page, calmHealth);
  await page.goto("/domain");
  await expect(page.getByText("Certificate valid until 3 April 2027")).toBeVisible();
  await expect(page.getByText("API token, accepted")).toBeVisible();
  await expect(page.getByText("Only allowed e-mail addresses")).toBeVisible();
  await expect(page.getByRole("button", { name: "Get it again" })).toHaveCount(0);
  await expect(page.locator(".domain-trouble")).toHaveCount(0);
});

for (const [width, height] of [
  [360, 800],
  [640, 400],
  [768, 1024],
  [1280, 800],
]) {
  test(`every trouble fits at ${width} and has beside it what helps`, async ({ shellPage: page }) => {
    await page.setViewportSize({ width, height });
    await mockDomain(page, badHealth);
    await page.goto("/domain");
    const troubles = page.locator(".domain-trouble");
    await expect(troubles).toHaveCount(3);
    await expect(troubles.nth(0)).toContainText("Everybody can reach the sign-in page.");
    await expect(troubles.nth(1)).toContainText("The certificate for db.example.com ran out on 20 December 2026.");
    await expect(troubles.nth(2)).toContainText("Cloudflare does not take the token any more.");
    await expect(troubles.nth(0).getByRole("link", { name: "Open Access at Cloudflare" })).toBeVisible();
    await expect(troubles.nth(1).getByRole("button", { name: "Get it again" })).toBeVisible();
    expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(width);

    const opener = troubles.nth(2).getByRole("button", { name: "Replace the token" });
    await opener.click();
    const dialog = page.getByRole("dialog", { name: "Replace the Cloudflare token" });
    const box = (await dialog.boundingBox())!;
    expect(box.x).toBeGreaterThanOrEqual(0);
    expect(box.x + box.width).toBeLessThanOrEqual(width);
    await page.keyboard.press("Escape");
    await expect(opener).toBeFocused();
  });
}

for (const width of [320, 360, 768]) {
  test(`how long to wait for Let's Encrypt fits at ${width}`, async ({ shellPage: page }) => {
    await page.setViewportSize({ width, height: 800 });
    await mockDomain(page, limitedHealth);
    await page.goto("/domain");
    await expect(page.locator(".domain-trouble")).toContainText("Try again after 28 December 2099, 10:04");
    await expect(page.getByRole("button", { name: "Get it again" })).toBeDisabled();
    expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(width);

    await mockDomain(page, { ...calmHealth, certificate: undefined }, limitedDomain);
    await page.reload();
    await expect(page.getByText("You can ask again after 28 December 2099, 10:04")).toBeVisible();
    await expect(page.getByRole("button", { name: "Issue TLS certificates" })).toBeDisabled();
    expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(width);
  });
}

test("a refused token leaves the old one, and a good one is tried at once", async ({ shellPage: page }) => {
  await mockDomain(page, { ...calmHealth, token: { state: "refused" } });
  const sent: { token: string; owner_password: string }[] = [];
  let good = false;
  await page.route("**/api/v1/domain/token", (route) => {
    expect(route.request().headers()["x-csrf-token"]).toBe(CSRF_CANARY);
    sent.push(route.request().postDataJSON());
    if (good) {
      return route.fulfill({ status: 202, json: { ok: true } });
    }
    const message = "Cloudflare does not know this token. Copy the whole line that Cloudflare shows after the token is made.";
    return route.fulfill({ status: 400, json: { error: { code: "validation_failed", message, fields: { token: message } } } });
  });
  await page.goto("/domain");
  await page.locator(".domain-trouble").getByRole("button", { name: "Replace the token" }).click();
  const dialog = page.getByRole("dialog");
  const field = dialog.getByLabel("New API token");
  await expect(field).toBeFocused();
  await field.fill("a-token-of-nobody");
  await dialog.getByLabel("Your Redgres password").fill("a password only for the server");
  await page.keyboard.press("Enter");
  await expect(dialog.getByText("Cloudflare does not know this token.")).toBeVisible();
  await expect(field).toBeFocused();
  await expect(dialog.getByLabel("Your Redgres password")).toHaveValue("");

  good = true;
  await field.fill("a-token-that-works");
  await dialog.getByLabel("Your Redgres password").fill("a password only for the server");
  await mockDomain(page, calmHealth, {
    ...finishedDomain,
    activity: { operation: "token", in_progress: true, steps: [{ id: "try_renewal", state: "running" }] },
  });
  await page.route("**/api/v1/domain/token", (route) => {
    sent.push(route.request().postDataJSON());
    return route.fulfill({ status: 202, json: { ok: true } });
  });
  await dialog.getByRole("button", { name: "Replace the token" }).click();
  await expect(dialog).toHaveCount(0);
  await expect(page.getByText("Redgres now tries a renewal with it")).toBeVisible();
  expect(sent.map((one) => one.token)).toEqual(["a-token-of-nobody", "a-token-that-works"]);

  await mockDomain(page, calmHealth, {
    ...finishedDomain,
    activity: { operation: "token", in_progress: false, steps: [{ id: "try_renewal", state: "done" }] },
  });
  await expect(page.getByText("The new token works.")).toBeVisible();
  await expect(page.locator(".domain-trouble")).toHaveCount(0);
  for (const kind of ["localStorage", "sessionStorage"] as const) {
    expect(await page.evaluate((name) => JSON.stringify(window[name]), kind)).not.toContain("a-token");
  }
});

test("a check that is not answered says so and changes nothing else", async ({ shellPage: page }) => {
  await mockDomain(page, null);
  await page.goto("/domain");
  await expect(page.getByText("What is true now could not be checked.")).toBeVisible();
  await expect(page.getByText("Certificate in use")).toBeVisible();
  await expect(page.locator(".domain-trouble")).toHaveCount(0);
});
