/** The page of a database in a real browser: what somebody made by hand, the limit of connections, and each form of the URL. */
import type { Page } from "@playwright/test";
import { mockBackups } from "./backups-data";
import { byHand, databasePassword, foreignTables, shop, stubDatabase } from "./databases-data";
import { expect, test } from "./e2e-fixtures";

const viewports = [
  { width: 360, height: 800 },
  { width: 768, height: 1024 },
  { width: 1280, height: 800 },
] as const;

const row = (page: Page, name: string) => page.getByRole("list", { name: "Databases" }).getByRole("button", { name: new RegExp(`^${name}\\b`) });
const region = (page: Page) => page.getByRole("region", { name: "Database details" });

async function open(page: Page, name: string) {
  await page.goto("/postgres");
  await row(page, name).click();
  await expect(region(page).getByRole("heading", { name })).toBeVisible();
}

function sideways(page: Page) {
  return page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth);
}

for (const viewport of viewports) {
  test(`a database that was made by hand says so at ${viewport.width}x${viewport.height}`, async ({ shellPage: page }) => {
    await page.setViewportSize(viewport);
    await stubDatabase(page, { database: byHand });
    await page.goto("/postgres");
    const made = row(page, "customer_portal");
    await expect(made).toContainText("Made by hand, closed to Redgres");
    await expect(made).toContainText("Size unknown");
    await expect(row(page, "shop")).not.toContainText("Made by hand");
    expect(await sideways(page)).toBeLessThanOrEqual(0);
    await made.click();
    const note = page.getByRole("region", { name: "Made by hand" });
    await expect(note).toContainText("Redgres has no rights on its user customer_portal_owner");
    await expect(note).toContainText("runuser -u postgres -- psql");
    await expect(note).toContainText("closed to Redgres, so its size and tables are not shown");
    await expect(region(page)).toContainText("The tables are not loaded.");
    await expect(region(page).getByRole("button", { name: "Try again" })).toHaveCount(0);
    await expect(region(page).getByRole("button", { name: "Rotate", exact: true })).toHaveCount(0);
    await expect(region(page).getByRole("button", { name: "Duplicate" })).toHaveCount(0);
    expect(await sideways(page)).toBeLessThanOrEqual(0);
    await note.getByRole("button", { name: "What the command does" }).click();
    await expect(page.getByRole("heading", { name: "A database that was made by hand" })).toBeInViewport();
  });

  test(`tables of another user and a full limit fit ${viewport.width}x${viewport.height}`, async ({ shellPage: page }) => {
    await page.setViewportSize(viewport);
    const sent = await stubDatabase(page, { database: { ...shop, owner_connections: 20 }, tables: foreignTables });
    await open(page, "shop");
    await expect(region(page)).toContainText("All 20 connections of the user app_shop are in use");
    await expect(region(page)).toContainText("2 tables belong to the user postgres");
    await expect(region(page).getByRole("button", { name: /^invoices/ })).toBeDisabled();
    expect(await sideways(page)).toBeLessThanOrEqual(0);
    await region(page).getByRole("button", { name: "Change the limit" }).click();
    const dialog = page.getByRole("dialog", { name: "Change the connection limit" });
    await dialog.getByLabel("Connections at most").fill("501");
    await expect(dialog.getByRole("button", { name: "Save" })).toBeDisabled();
    await dialog.getByLabel("Connections at most").fill("60");
    expect(await dialog.evaluate((node) => node.scrollWidth - node.clientWidth)).toBeLessThanOrEqual(0);
    await dialog.getByRole("button", { name: "Save" }).press("Enter");
    await expect(dialog).toHaveCount(0);
    expect(sent).toEqual([{ method: "PUT", path: "/api/v1/postgres/databases/shop/connection-limit", body: { connection_limit: 60 } }]);
    await expect(region(page)).toContainText("20 of 60 connections in use");
    await expect(region(page)).not.toContainText("are in use, so");
  });

  test(`each form of the URL fits ${viewport.width}x${viewport.height}`, async ({ shellPage: page }) => {
    await page.setViewportSize(viewport);
    await stubDatabase(page, { database: shop });
    await open(page, "shop");
    await expect(region(page)).not.toContainText("uselibpqcompat");
    await expect(region(page)).toContainText("PHP, Laravel, or Go with lib/pq, such as Gitea or Grafana?");
    await expect(region(page)).toContainText("A copied URL contains the real password.");
    expect(await sideways(page)).toBeLessThanOrEqual(0);
    await region(page).getByText("PHP, Laravel", { exact: true }).click();
    await expect(region(page).getByRole("button", { name: "Copy the line for Laravel" })).toBeVisible();
    await expect(region(page).getByText("?sslmode=require")).toHaveCount(2);
    expect(await sideways(page)).toBeLessThanOrEqual(0);
    await region(page).getByText("Go with lib/pq", { exact: true }).click();
    await expect(region(page).getByText("?sslmode=require&binary_parameters=yes")).toHaveCount(2);
    expect(await sideways(page)).toBeLessThanOrEqual(0);
    await region(page).getByText("Node.js with pg", { exact: true }).click();
    await expect(region(page).getByText("?uselibpqcompat=true&sslmode=require")).toHaveCount(2);
    expect(await sideways(page)).toBeLessThanOrEqual(0);
    await region(page).getByRole("button", { name: "Reveal" }).click();
    const ticket = page.getByRole("alertdialog");
    await expect(ticket).toContainText(`${databasePassword}@127.0.0.1:5432/shop?uselibpqcompat=true&sslmode=require`);
    expect(await sideways(page)).toBeLessThanOrEqual(0);
    await ticket.getByRole("button", { name: "Done" }).click();
    // For this page only: the next visit begins with what most programs take.
    await open(page, "shop");
    await expect(region(page)).toContainText("?sslmode=require");
    await expect(region(page)).not.toContainText("uselibpqcompat");
    expect(await page.evaluate(() => JSON.stringify([{ ...localStorage }, { ...sessionStorage }]))).not.toContain("node");
  });

  test(`a saved password that PostgreSQL refuses has its way out at ${viewport.width}x${viewport.height}`, async ({ shellPage: page }) => {
    const refused =
      "The password that Redgres saved for app_shop is no longer the one that PostgreSQL has, so it is not shown. Rotate the password to get one that works.";
    await page.setViewportSize(viewport);
    await stubDatabase(page, { database: shop });
    await page.route("**/databases/shop/connection/reveal", (route) => route.fulfill({ status: 409, json: { error: { code: "conflict", message: refused } } }));
    await open(page, "shop");
    await region(page).getByRole("button", { name: "Reveal" }).click();
    const said = region(page).getByRole("alert");
    await expect(said).toContainText(refused);
    await expect(page.getByRole("alertdialog")).toHaveCount(0);
    expect(await sideways(page)).toBeLessThanOrEqual(0);
    const way = said.getByRole("button", { name: "Rotate now" });
    await expect(way).toBeInViewport();
    await way.press("Enter");
    const dialog = page.getByRole("dialog", { name: "Rotate password?" });
    await expect(dialog.getByLabel("Confirm database name")).toBeVisible();
    await page.keyboard.press("Escape");
    await expect(way).toBeFocused();
  });
}

test("a short name cuts no word below it, whatever room the buttons leave", async ({ shellPage: page }) => {
  await mockBackups(page);
  await stubDatabase(page, { database: { ...shop, name: "wiki", owner: "app_wiki" } });
  await open(page, "wiki");
  await expect(region(page).getByRole("button", { name: "Restore from a backup" })).toBeVisible();
  const facts = region(page).locator(".open-about");
  await expect(facts).toContainText("7 of 20 connections in use");
  // Where the buttons just fit beside the name, the title was narrower than the word "connections".
  for (let width = 600; width <= 1000; width += 8) {
    await page.setViewportSize({ width, height: 1024 });
    const past = await facts.evaluate((line) => {
      const words = document.createRange();
      words.selectNodeContents(line);
      return words.getBoundingClientRect().right - line.getBoundingClientRect().right;
    });
    expect(past, `at ${width}px`).toBeLessThanOrEqual(0.5);
  }
});

test("on a phone a dot stands between user, size and connections, and in the columns none", async ({ shellPage: page }) => {
  await stubDatabase(page, { database: shop });
  await page.goto("/postgres");
  const dots = () =>
    row(page, "shop")
      .locator(".browse-row-about > span")
      .evaluateAll((facts) => facts.map((fact) => getComputedStyle(fact, "::before").content));
  for (const [width, dot] of [
    [360, '"·"'],
    [639, '"·"'],
    [640, "none"],
    [1280, "none"],
  ] as const) {
    await page.setViewportSize({ width, height: 800 });
    await expect(row(page, "shop")).toBeVisible();
    expect(await dots(), `at ${width}px`).toEqual([dot, dot, dot]);
    expect(await sideways(page)).toBeLessThanOrEqual(0);
  }
});

test("a refused limit keeps the dialog and says why", async ({ shellPage: page }) => {
  await stubDatabase(page, {
    database: shop,
    refusal: { status: 503, message: "All 100 connections of PostgreSQL are in use. Stop a program that holds too many, then try again." },
  });
  await open(page, "shop");
  await region(page).getByText("Settings, extensions and data removal").click();
  await region(page).getByRole("button", { name: "Change the connection limit" }).click();
  const dialog = page.getByRole("dialog", { name: "Change the connection limit" });
  await dialog.getByLabel("No limit").check();
  await dialog.getByRole("button", { name: "Save" }).click();
  await expect(dialog).toContainText("All 100 connections of PostgreSQL are in use.");
  await dialog.getByRole("button", { name: "Cancel" }).click();
  await expect(region(page)).toContainText("7 of 20 connections in use");
});
