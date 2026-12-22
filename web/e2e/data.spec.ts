/**
 * Looking at stored data and changing it: the rows of a table and the keys of
 * Redis, in a real browser at every documented viewport.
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

const secretValue = "stored-value-canary";

const details = [
  { name: "id", type: "bigint", nullable: false, has_default: true, primary_key: true, editable: true, sortable: true },
  { name: "email", type: "text", nullable: false, has_default: false, primary_key: false, editable: true, sortable: true },
  ...["city", "country", "plan", "note", "referrer", "campaign", "device", "agent"].map((name) => ({
    name,
    type: "character varying(200)",
    nullable: true,
    has_default: false,
    primary_key: false,
    editable: true,
    sortable: true,
  })),
];

function rowsBody() {
  const rows = Array.from({ length: 50 }, (_, index) => ({
    id: index + 1,
    email: index === 0 ? secretValue : `person.${index + 1}@example.com`,
    city: "Lisbon",
    country: "Portugal",
    plan: index % 3 === 0 ? null : "standard",
    note: "Asked for an invoice with the address of the company and not their own",
    referrer: "newsletter",
    campaign: "2026-autumn",
    device: "phone",
    agent: "Mozilla/5.0",
  }));
  return {
    columns: details.map((column) => column.name),
    column_details: details,
    rows,
    refs: rows.map((row) => `ref-${row.id}`),
    cut: rows.map(() => []),
    total: 1240,
    total_exact: true,
    offset: 0,
    limit: 50,
  };
}

const keyNames = ["currency", "locale", "checkout:very-long-setting-name-that-has-no-break-in-it", "theme"];

function key(name: string, type: string, length: number) {
  return { id: `id-${name}`, name, printable: true, type, ttl_ms: null, size_bytes: 4096, length, preview: secretValue };
}

const keys = [
  key("storefront:config", "hash", keyNames.length),
  key(`storefront:session:${"0123456789abcdef".repeat(4)}`, "string", 120),
  ...Array.from({ length: 48 }, (_, index) => key(`storefront:cart:${index + 1}`, "string", 40)),
];

type Sent = { method: string; path: string; body: unknown };

/** One database with one wide table, one Redis hash, and changes allowed. */
async function stubData(page: Page): Promise<Sent[]> {
  const sent: Sent[] = [];
  const answer = (body: unknown) => async (route: Route) => {
    const request = route.request();
    if (request.method() !== "GET") {
      sent.push({ method: request.method(), path: new URL(request.url()).pathname, body: request.postDataJSON() });
      await route.fulfill({ json: { updated: 1, deleted: 1, changed: 1 } });
      return;
    }
    await route.fulfill({ json: body });
  };
  const database = {
    name: "shop",
    owner: "shop_app",
    size_pretty: "214 MB",
    connection_count: 4,
    security: {
      public_can_connect: false,
      owner_is_superuser: false,
      owner_can_login: true,
      owner_createdb: false,
      owner_createrole: false,
      owner_replication: false,
    },
    saved_credential: { status: "present", reason: "" },
  };
  const names = ["shop", "crm", "wiki"];
  await page.route("**/api/v1/postgres/databases", answer({ databases: names.map((name) => ({ name, owner: `${name}_app` })), truncated: false }));
  await page.route("**/api/v1/postgres/databases/shop", answer({ database }));
  await page.route(
    "**/api/v1/postgres/databases/shop/connection",
    answer({
      database: "shop",
      owner: "shop_app",
      saved_credential: { status: "present", reason: "" },
      masked_direct_url: "postgresql://shop_app:YOUR_PASSWORD@db.example.com:5432/shop?sslmode=require",
    }),
  );
  await page.route(
    "**/api/v1/postgres/databases/shop/tables",
    answer({
      tables: ["customers", "order_items", "orders", "payments", "products", "shipments"].map((name, index) => ({
        schema: "public",
        name,
        estimated_rows: index * 1200,
      })),
      truncated: false,
    }),
  );
  await page.route("**/api/v1/postgres/databases/shop/tables/public/customers/rows**", answer(rowsBody()));
  await page.route("**/api/v1/redis/keys**", answer({ keys, cursor: "" }));
  await page.route(
    "**/api/v1/redis/keys/groups**",
    answer({
      prefix: "",
      groups: ["storefront:", "cache:", "queue:"].map((prefix) => ({ prefix, count: 50, deeper: false, printable: true })),
      single: 0,
      scanned: 150,
      db_size: 150,
      complete: true,
    }),
  );
  await page.route(
    "**/api/v1/redis/keys/value**",
    answer({
      key: keys[0],
      text: null,
      entries: keyNames.map((field) => ({ field, value: `value of ${field}`, cut: false, printable: true })),
      cursor: "",
    }),
  );
  await page.route(
    "**/api/v1/settings/changes",
    answer({
      switches: ["postgres_row_edit", "postgres_row_delete", "postgres_truncate", "redis_key_edit", "redis_key_delete"].map(
        (name) => ({ name, allowed: true, set_by: "console" }),
      ),
    }),
  );
  return sent;
}

async function openRows(page: Page) {
  await page.goto("/postgres");
  await page.getByRole("list", { name: "Databases" }).getByRole("button", { name: /^shop/ }).click();
  await page.getByRole("region", { name: "Tables" }).getByRole("button", { name: /^customers/ }).click();
  const sheet = page.getByRole("region", { name: "Rows for public.customers" });
  await expect(sheet.getByText(secretValue)).toBeVisible();
  return sheet;
}

async function openHash(page: Page) {
  await page.goto("/redis/keys");
  return openConfig(page);
}

async function openConfig(page: Page) {
  await page.getByRole("button", { name: "storefront:config" }).click();
  const view = page.getByRole("region", { name: "Key storefront:config" });
  await expect(view.getByText("value of currency")).toBeVisible();
  return view;
}

function pageOverflow(page: Page) {
  return page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth);
}

/** The sheet lies below `above` and is as wide; on a phone it uses a little of the margin too. */
async function expectBelow(sheet: Locator, above: string, width: number) {
  // Both in one step: the page may still be scrolling to the sheet.
  const [first, second] = await sheet.evaluate(
    (node, selector) =>
      [node.closest("main")!.querySelector(selector)!, node].map((item) => {
        const { x, y, right, bottom } = item.getBoundingClientRect();
        return { x, y, right, bottom };
      }),
    above,
  );
  const wider = width < 768 ? 8 : 0;
  expect(second.y).toBeGreaterThanOrEqual(first.bottom);
  expect(Math.abs(first.x - wider - second.x)).toBeLessThanOrEqual(1);
  expect(Math.abs(second.right - wider - first.right)).toBeLessThanOrEqual(1);
  expect(second.x).toBeGreaterThanOrEqual(0);
  expect(second.right).toBeLessThanOrEqual(width);
}

for (const { width, height } of viewports) {
  test(`rows open below the tables at ${width}x${height}`, async ({ shellPage: page }) => {
    await stubData(page);
    await page.setViewportSize({ width, height });
    const sheet = await openRows(page);
    await expectBelow(sheet, ".data-index", width);
    expect(await pageOverflow(page)).toBeLessThanOrEqual(0);
    // A wide table scrolls inside its own frame.
    const wrap = sheet.locator(".row-grid-wrap");
    expect(await wrap.evaluate((node) => node.scrollWidth > node.clientWidth)).toBe(true);

    await sheet.getByRole("button", { name: "Add row" }).click();
    const dialog = page.getByRole("dialog", { name: "Add a row" });
    await expect(dialog).toBeInViewport({ ratio: 1 });
    await expect(dialog.getByRole("button", { name: "Add row" })).toBeInViewport({ ratio: 1 });
  });

  test(`a key opens in full width at ${width}x${height}`, async ({ shellPage: page }) => {
    await stubData(page);
    await page.setViewportSize({ width, height });
    await page.goto("/redis/keys");
    await expect(page.getByRole("button", { name: "storefront:config" })).toBeVisible();
    expect(await pageOverflow(page)).toBeLessThanOrEqual(0);
    const view = await openHash(page);
    expect(await pageOverflow(page)).toBeLessThanOrEqual(0);
    await expectBelow(view, 'nav[aria-label="Key group"]', width);
  });
}

test("a changed cell is reviewed before it is saved", async ({ shellPage: page }) => {
  const sent = await stubData(page);
  await page.setViewportSize({ width: 1280, height: 800 });
  const sheet = await openRows(page);
  const cell = sheet.locator("td", { hasText: secretValue });
  const before = await cell.boundingBox();
  await cell.dblclick();
  const editor = sheet.getByLabel("email of id 1");
  await expect(editor).toBeFocused();
  await editor.fill("ada@example.com");
  // The editor lies over the cell: nothing around it moves.
  expect(await cell.boundingBox()).toEqual(before);
  await page.keyboard.press("Enter");
  await expect(sheet.locator("td", { hasText: "ada@example.com" })).toBeFocused();
  expect(sent).toHaveLength(0);

  await sheet.getByRole("button", { name: "Review and save" }).click();
  const review = page.getByRole("dialog", { name: "Save 1 change?" });
  await expect(review.locator("del")).toContainText(secretValue);
  await expect(review.locator("ins")).toContainText("ada@example.com");
  await expect(review.getByRole("button", { name: "Save change" })).toBeDisabled();
  await review.getByLabel("Your Redgres password").fill("owner-pass");
  await review.getByRole("button", { name: "Save change" }).click();
  await expect(sheet.getByText("1 row saved.")).toBeVisible();
  expect(sent).toEqual([
    {
      method: "PATCH",
      path: "/api/v1/postgres/databases/shop/tables/public/customers/rows",
      body: { owner_password: "owner-pass", changes: [{ ref: "ref-1", set: { email: "ada@example.com" } }] },
    },
  ]);
});

test("rows can be changed without a mouse", async ({ shellPage: page }) => {
  await stubData(page);
  await page.setViewportSize({ width: 1280, height: 800 });
  const sheet = await openRows(page);
  await expect(sheet).toBeFocused();
  const grid = sheet.getByRole("grid");
  for (let press = 0; press < 20; press += 1) {
    if (await grid.evaluate((node) => node.contains(document.activeElement))) {
      break;
    }
    await page.keyboard.press("Tab");
  }
  await expect(grid.locator('[data-cell="1:0"]')).toBeFocused();
  await page.keyboard.press("ArrowRight");
  await page.keyboard.press("ArrowRight");
  await page.keyboard.press("ArrowRight");
  await page.keyboard.press("ArrowDown");
  await page.keyboard.press("Enter");
  await expect(sheet.getByLabel("email of id 2")).toBeFocused();
  await page.keyboard.type("new@example.com");
  await page.keyboard.press("Enter");
  await expect(sheet.getByRole("group", { name: "Changes that are not saved" })).toContainText("1 change in 1 row");
  // One Tab leaves the grid again.
  await page.keyboard.press("Tab");
  expect(await grid.evaluate((node) => node.contains(document.activeElement))).toBe(false);
});

test("the column names stay while the rows scroll", async ({ shellPage: page }) => {
  await stubData(page);
  await page.setViewportSize({ width: 1280, height: 800 });
  const sheet = await openRows(page);
  const head = sheet.getByRole("columnheader", { name: /^email/ });
  await sheet.locator(".row-grid-wrap").evaluate((node) => {
    node.scrollTop = node.scrollHeight;
    node.scrollIntoView({ block: "end" });
  });
  await expect(sheet.getByText("person.50@example.com")).toBeInViewport();
  await expect(head).toBeInViewport();
});

test("unsaved changes are asked about before the page goes away", async ({ shellPage: page }) => {
  await stubData(page);
  await page.setViewportSize({ width: 1280, height: 800 });
  await page.goto("/postgres");
  await page.getByRole("navigation", { name: "Primary" }).getByRole("link", { name: "Keys" }).click();
  const view = await openConfig(page);
  await view.locator("td", { hasText: "value of currency" }).dblclick();
  await page.keyboard.type("EUR");
  await page.keyboard.press("Enter");
  await page.goBack();
  const question = page.getByRole("dialog", { name: "Leave without saving?" });
  await question.getByRole("button", { name: "Stay" }).click();
  await expect(view.locator("td", { hasText: "EUR" })).toBeVisible();
  await expect(page).toHaveURL(/\/redis\/keys$/);
});

test("stored values never reach the address or browser storage", async ({ shellPage: page }) => {
  await stubData(page);
  await page.setViewportSize({ width: 1280, height: 800 });
  const sheet = await openRows(page);
  await sheet.getByLabel("Search rows").fill(secretValue);
  await sheet.getByRole("button", { name: "Search", exact: true }).click();
  await expect(sheet.getByText("1,240 found")).toBeVisible();
  expect(page.url()).toMatch(/\/postgres$/);
  await openHash(page);
  expect(page.url()).toMatch(/\/redis\/keys$/);
  const kept = await page.evaluate(() => JSON.stringify([{ ...localStorage }, { ...sessionStorage }, history.state]));
  expect(kept).not.toContain(secretValue);
  expect(kept).not.toContain("storefront");
});
