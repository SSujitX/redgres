/**
 * Connection URLs, and PostgreSQL for other computers, in a real browser at every
 * documented viewport.
 */
import type { Locator, Page, Route } from "@playwright/test";
import { test, expect } from "./e2e-fixtures";

const viewports = [
  { width: 360, height: 800 },
  { width: 640, height: 400 },
  { width: 768, height: 1024 },
  { width: 1280, height: 800 },
  { width: 1600, height: 1000 },
] as const;

const closed = {
  available: true,
  open: false,
  applying: false,
  asked: "",
  failed: "",
  closed_because: "",
  not_renewed_since: "",
  address: "",
  suggested_address: "203.0.113.7",
  sources: [] as string[],
  direct_port: "5432",
  pooled_port: "6432",
  // The longest form of the page: the sentence about it needs room too.
  firewall: "none",
  certificate: "self_signed",
  your_address: "198.51.100.4",
};
const open = {
  ...closed,
  open: true,
  address: "203.0.113.7",
  sources: ["198.51.100.4/32", "172.16.0.0/12", "2001:db8:85a3:8d3:1319:8a2e:370:7348/128"],
};

const database = "customer_portal_reporting_archive_production_europe_west";
const password = "canary-7Yx2mQ9vK4tR8wZ1nB6cL3pD";
const direct = `postgresql://${database}_app:${password}@203.0.113.7:5432/${database}?sslmode=require`;

function json(route: Route, body: unknown, status = 200) {
  return route.fulfill({ status, contentType: "application/json", body: JSON.stringify(body) });
}

/** Each question takes the next state, and the last one stays. */
async function mockAccess(page: Page, states: (typeof closed)[]) {
  const sent: unknown[] = [];
  await page.route("**/api/v1/postgres/access", (route) => {
    if (route.request().method() === "PUT") {
      sent.push(route.request().postDataJSON());
      return json(route, { access: { ...closed, applying: true } }, 202);
    }
    return json(route, { access: states.length > 1 ? states.shift() : states[0] });
  });
  return sent;
}

async function mockDatabase(page: Page, reach: "server" | "network") {
  const base = "**/api/v1/postgres/databases";
  const from = (url: string) => (reach === "server" ? url.replace("203.0.113.7", "127.0.0.1") : url);
  const pooled = direct.replace(":5432", ":6432");
  await page.route(base, (route) => json(route, { databases: [{ name: database, owner: `${database}_app` }], truncated: false }));
  await page.route(`${base}/${database}`, (route) =>
    json(route, {
      database: {
        name: database,
        owner: `${database}_app`,
        connection_count: 2,
        security: { owner_can_login: true, owner_is_superuser: false, public_can_connect: false },
        saved_credential: { status: "present", reason: "" },
      },
    }),
  );
  await page.route(`${base}/${database}/tables`, (route) => json(route, { tables: [], truncated: false }));
  await page.route(`${base}/${database}/connection`, (route) =>
    json(route, {
      database,
      owner: `${database}_app`,
      saved_credential: { status: "present", reason: "" },
      masked_direct_url: from(direct).replace(password, "********"),
      masked_pooled_url: from(pooled).replace(password, "********"),
      reach,
    }),
  );
  await page.route(`${base}/${database}/connection/reveal`, (route) =>
    json(route, {
      resource: { type: "postgres_database", name: database },
      credential: {
        username: `${database}_app`,
        password,
        one_time: false,
        urls: { direct: from(direct), pooled: from(pooled), reach },
      },
    }),
  );
}

/** Nothing sticks out of the page, and no text out of its box. */
async function expectNothingSticksOut(page: Page, inside: Locator) {
  expect(await page.evaluate(() => document.documentElement.scrollWidth - window.innerWidth)).toBeLessThanOrEqual(0);
  const outside = await inside.evaluate((root) => {
    const box = root.getBoundingClientRect();
    return [...root.querySelectorAll<HTMLElement>("*")]
      // A URL scrolls inside its own line.
      .filter((element) => !element.closest(".ticket-url, .visually-hidden") && element.getClientRects().length > 0)
      .filter((element) => element.getBoundingClientRect().right > box.right + 1)
      .map((element) => element.className || element.tagName);
  });
  expect(outside).toEqual([]);
}

async function openSettings(page: Page) {
  await page.goto("/settings");
  const section = page.getByRole("group", { name: "Access from other computers" });
  await expect(section.getByRole("status")).toBeVisible();
  return section;
}

async function reveal(page: Page) {
  await page.goto("/postgres");
  await page.getByRole("button", { name: new RegExp(`^${database}`) }).click();
  await page.getByRole("button", { name: "Reveal" }).click();
  const ticket = page.getByRole("alertdialog");
  await expect(ticket).toBeVisible();
  return ticket;
}

test.describe("access from other computers", () => {
  for (const viewport of viewports) {
    test(`fits ${viewport.width}x${viewport.height}, closed, asking and open`, async ({ shellPage: page }) => {
      await page.setViewportSize(viewport);
      await mockAccess(page, [closed]);
      const section = await openSettings(page);
      await expectNothingSticksOut(page, section);
      await section.getByRole("button", { name: "Open access" }).click();
      const dialog = page.getByRole("dialog");
      await expectNothingSticksOut(page, dialog);
      // The button that sends stays in view, however long the form is.
      await expect(dialog.getByRole("button", { name: /^Open access/ })).toBeInViewport({ ratio: 1 });
      await dialog.getByRole("button", { name: "Cancel" }).click();
      await mockAccess(page, [open]);
      await expectNothingSticksOut(page, await openSettings(page));
    });
  }

  test("is opened with the keyboard alone, and survives a reload while it is applied", async ({ shellPage: page }) => {
    const applying = { ...closed, applying: true };
    const sent = await mockAccess(page, [closed, applying, applying, open]);
    const section = await openSettings(page);
    await section.getByRole("button", { name: "Open access" }).press("Enter");
    const dialog = page.getByRole("dialog", { name: "Open access from other computers" });
    await expect(dialog.getByLabel("Addresses, one per line")).toBeFocused();
    await page.keyboard.press("Tab");
    await expect(dialog.getByRole("button", { name: "Your address 198.51.100.4" })).toBeFocused();
    await page.keyboard.press("Enter");
    await expect(dialog.getByLabel("Addresses, one per line")).toBeFocused();
    await expect(dialog.getByLabel("Addresses, one per line")).toHaveValue("198.51.100.4");
    await page.keyboard.press("Tab");
    await page.keyboard.press("Tab");
    await expect(dialog.getByLabel("Your Redgres password")).toBeFocused();
    await page.keyboard.type("owner-password");
    await page.keyboard.press("Enter");
    await expect(dialog).toBeHidden();
    await expect(section.getByRole("status")).toContainText("Applying the change");
    await expect(section.getByRole("button", { name: "Open access" })).toBeFocused();
    expect(sent).toEqual([
      { open: true, address: "203.0.113.7", sources: ["198.51.100.4"], owner_password: "owner-password" },
    ]);
    await page.reload();
    await expect(section.getByRole("status")).toContainText("Applying the change");
    await expect(section.getByRole("status")).toContainText("Open to 2 addresses and 1 network", { timeout: 10_000 });
    const stored = await page.evaluate(() => JSON.stringify({ ...localStorage, ...sessionStorage }));
    expect(stored).not.toContain("owner-password");
  });

  for (const viewport of viewports) {
    test(`keeps the password and the buttons in view after a wrong one at ${viewport.width}x${viewport.height}`, async ({
      shellPage: page,
    }) => {
      await page.setViewportSize(viewport);
      await mockAccess(page, [closed]);
      const section = await openSettings(page);
      await page.route("**/api/v1/postgres/access", (route) =>
        route.request().method() === "PUT"
          ? json(route, { error: { code: "reauth_required", message: "no" } }, 403)
          : route.fallback(),
      );
      await section.getByRole("button", { name: "Open access" }).click();
      const dialog = page.getByRole("dialog");
      const field = dialog.getByLabel("Your Redgres password");
      const actions = dialog.locator(".form-actions");
      const covered = async () => {
        const [entry, bar] = [await field.boundingBox(), await actions.boundingBox()];
        return entry!.y + entry!.height - bar!.y;
      };
      // In a low window the dialog opens at its top, with its first field.
      await dialog.getByLabel("Addresses, one per line").fill("198.51.100.4");
      await page.keyboard.press("Tab");
      await page.keyboard.press("Tab");
      await expect(field).toBeFocused();
      expect(await covered()).toBeLessThanOrEqual(0);
      await page.keyboard.type("wrong");
      await page.keyboard.press("Enter");
      await expect(dialog.getByRole("alert")).toHaveText("Your Redgres password is incorrect.");
      await expect(field).toBeFocused();
      expect(await covered()).toBeLessThanOrEqual(0);
      const tops = await actions.getByRole("button").evaluateAll((buttons) => buttons.map((button) => button.getBoundingClientRect().top));
      expect(new Set(tops).size).toBe(1);
    });
  }

  test("tells its states apart without colors, and stands still without motion", async ({ shellPage: page }) => {
    await page.emulateMedia({ forcedColors: "active", reducedMotion: "reduce" });
    await mockAccess(page, [{ ...open, sources: ["0.0.0.0/0", "::/0"] }]);
    const section = await openSettings(page);
    await expect(section.getByRole("status")).toContainText("Open to every address");
    await mockAccess(page, [{ ...closed, applying: true }]);
    await openSettings(page);
    expect(await section.locator(".spinner").evaluate((icon) => getComputedStyle(icon).animationName)).toBe("none");
  });
});

test.describe("connection URLs", () => {
  for (const viewport of viewports) {
    test(`keep their buttons in line at ${viewport.width}x${viewport.height}`, async ({ shellPage: page }) => {
      await page.setViewportSize(viewport);
      await mockDatabase(page, "network");
      const ticket = await reveal(page);
      await expectNothingSticksOut(page, ticket);
      const edges = await ticket.getByRole("button", { name: /^Copy / }).evaluateAll((buttons) =>
        buttons.map((button) => {
          const { left, right } = button.getBoundingClientRect();
          return [Math.round(left), Math.round(right)];
        }),
      );
      expect(edges).toHaveLength(4);
      expect(new Set(edges.map(String)).size).toBe(1);
      await expect(ticket).not.toContainText("on this server only");
      await ticket.getByRole("button", { name: "Done" }).click();
      await expect(ticket).toHaveCount(0);
      await expectNothingSticksOut(page, page.getByRole("region", { name: "Database details" }));
    });
  }

  test("lead from this server only to the setting that opens it, and leave no password behind", async ({ shellPage: page }) => {
    await mockDatabase(page, "server");
    const ticket = await reveal(page);
    await expect(ticket).toContainText(password);
    await ticket.getByRole("button", { name: "open access" }).click();
    await expect(page).toHaveURL(/\/settings$/);
    await expect(page.getByRole("heading", { name: "PostgreSQL" })).toBeFocused();
    await expect(page.getByRole("group", { name: "Access from other computers" })).toBeInViewport();
    expect(await page.content()).not.toContain(password);
  });

  test("tell the security overview, which leads to the same setting", async ({ shellPage: page }) => {
    await mockAccess(page, [open]);
    await page.goto("/postgres/security");
    const line = page.getByText(/^Access from other computers:/);
    await expect(line).toContainText("Open to 2 addresses and 1 network");
    await page.getByRole("button", { name: "Change in Settings" }).press("Enter");
    await expect(page.getByRole("heading", { name: "PostgreSQL" })).toBeFocused();
    await page.goBack();
    await expect(line).toBeVisible();
  });
});
