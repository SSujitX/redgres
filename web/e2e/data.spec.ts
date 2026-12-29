/**
 * Looking at stored data and changing it: the rows of a table and the keys of
 * Redis, in a real browser at every documented viewport.
 */
import type { Locator, Page, Route } from "@playwright/test";
import { cutByTheBar, linesOf, test, expect } from "./e2e-fixtures";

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
  ...["city", "country", "plan", "note", "referrer", "campaign", "device", "agent", "billing_address_of_the_customer"].map((name) => ({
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
    billing_address_of_the_customer: null,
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
        size_bytes: 16_384 + index * 2_621_440,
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
      switches: ["postgres_row_edit", "postgres_row_delete", "postgres_truncate", "redis_key_edit", "redis_key_delete"].map((name) => ({
        name,
        allowed: true,
        set_by: "console",
      })),
    }),
  );
  return sent;
}

/** How far below the top bar a part of the page begins. */
function belowTheBar(part: Locator) {
  return part.evaluate((node) => Math.round(node.getBoundingClientRect().top - document.querySelector(".topbar")!.getBoundingClientRect().bottom));
}

async function openRows(page: Page) {
  await page.goto("/postgres");
  await page.getByRole("list", { name: "Databases" }).getByRole("button", { name: /^shop/ }).click();
  await page
    .getByRole("region", { name: "Tables" })
    .getByRole("button", { name: /^customers/ })
    .click();
  const sheet = page.getByRole("region", { name: "Rows for public.customers" });
  await expect(sheet.getByText(secretValue)).toBeVisible();
  // The page goes to the sheet, and everything moves until it is there.
  await expect.poll(() => belowTheBar(sheet)).toBe(12);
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

for (const [width, height] of [
  [360, 800],
  [768, 1024],
  [1280, 800],
  [1440, 900],
  [1920, 1080],
] as const) {
  test(`the top bar cuts through nothing above what was opened at ${width}x${height}`, async ({ shellPage: page }) => {
    await stubData(page);
    await page.setViewportSize({ width, height });
    await page.emulateMedia({ reducedMotion: "reduce" });
    /** Below the bar, with nothing above it in view; or the page is at its top, and the whole of it shows. */
    const expectClean = async (part: Locator, atTheTop: boolean, what: string) => {
      if (atTheTop) {
        await expect.poll(() => page.evaluate(() => window.scrollY), { message: what }).toBe(0);
      } else {
        await expect.poll(() => belowTheBar(part), { message: what }).toBe(12);
      }
      expect(await cutByTheBar(part), what).toEqual([]);
    };

    const rows = await openRows(page);
    await expectClean(rows, false, "a table");
    // The next one has two rows, and the page stays where it is.
    const small = rowsBody();
    await page.route("**/tables/public/orders/rows**", (route) =>
      route.fulfill({ json: { ...small, rows: small.rows.slice(1, 3), refs: ["ref-2", "ref-3"], cut: [[], []], total: 2 } }),
    );
    await rows.locator(".sheet-switch > select").selectOption({ label: "orders" });
    const orders = page.getByRole("region", { name: "Rows for public.orders" });
    await expect(orders.getByText("person.3@example.com")).toBeVisible();
    await expectClean(orders, false, "another table in its place");

    await expectClean(await openHash(page), true, "a key with four fields");
    const many = { ...keys[0], length: 60 };
    await page.route("**/api/v1/redis/keys**", (route) =>
      new URL(route.request().url()).pathname.endsWith("/keys") ? route.fulfill({ json: { keys: [many, ...keys.slice(1)], cursor: "" } }) : route.fallback(),
    );
    await page.route("**/api/v1/redis/keys/value**", (route) =>
      route.fulfill({
        json: {
          key: many,
          text: null,
          entries: Array.from({ length: 60 }, (_, index) => ({ field: `field_${index}`, value: "value of currency", cut: false, printable: true })),
          cursor: "",
        },
      }),
    );
    await page.goto("/redis/keys");
    await page.getByRole("button", { name: "storefront:config" }).click();
    const view = page.getByRole("region", { name: "Key storefront:config" });
    await expect(view.getByText("field_7", { exact: true })).toBeVisible();
    await expectClean(view, false, "a key with sixty fields");

    // Opened from far down a list, which is gone then.
    const users = Array.from({ length: 40 }, (_, index) => ({ username: `app_${index}`, enabled: true, key_pattern: "*", preset: "read-only" }));
    await page.route("**/api/v1/redis/users", (route) => route.fulfill({ json: { state: "ok", users, truncated: false } }));
    await page.route("**/api/v1/redis/users/app_30", (route) =>
      route.fulfill({ json: { state: "ok", user: { ...users[30], commands: ["get"], categories: [] } } }),
    );
    await page.goto("/redis");
    await page.locator(".browse-row", { hasText: "app_30" }).click();
    await expect(page.getByRole("button", { name: "Edit permissions" })).toBeVisible();
    await expectClean(page.locator(".open-item"), true, "a Redis user");
    await page.goto("/postgres");
    await expect(page.locator(".browse-row").first()).toBeVisible();
    await page.evaluate(() => window.scrollTo(0, 40));
    await page.locator(".browse-row", { hasText: "shop" }).click();
    await expect(page.getByRole("region", { name: "Tables" })).toBeVisible();
    await expectClean(page.locator(".open-item"), true, "a database");
  });
}

test("a box to choose with has the ground of the page, a line, and a mark of its own for one, some and all", async ({ shellPage: page }) => {
  await stubData(page);
  await page.setViewportSize({ width: 1280, height: 800 });
  /** How a box looks, and how clearly its line shows on the ground around it. */
  const look = (box: Locator) =>
    box.evaluate((node) => {
      const style = getComputedStyle(node);
      const pen = document.createElement("canvas").getContext("2d", { willReadFrequently: true })!;
      const light = (color: string) => {
        pen.fillStyle = color;
        pen.fillRect(0, 0, 1, 1);
        const [red, green, blue] = Array.from(pen.getImageData(0, 0, 1, 1).data, (part) =>
          part / 255 <= 0.04045 ? part / 3294.6 : ((part / 255 + 0.055) / 1.055) ** 2.4,
        );
        return 0.2126 * red + 0.7152 * green + 0.0722 * blue;
      };
      const token = (name: string) => {
        pen.fillStyle = getComputedStyle(document.documentElement).getPropertyValue(name);
        return light(pen.fillStyle);
      };
      const drawn = (name: string) => {
        const probe = document.body.appendChild(document.createElement("i"));
        probe.style.backgroundImage = `var(${name})`;
        const image = getComputedStyle(probe).backgroundImage;
        probe.remove();
        return image;
      };
      const [line, ground] = [light(style.borderTopColor), light(style.backgroundColor)];
      const { width, height } = node.getBoundingClientRect();
      return {
        size: [width, height],
        ground: ground === token("--surface") ? "page" : ground === token("--accent") ? "ink" : style.backgroundColor,
        contrast: (Math.max(line, token("--surface")) + 0.05) / (Math.min(line, token("--surface")) + 0.05),
        mark: ["--check-mark", "--some-mark"].find((name) => style.backgroundImage === drawn(name)) ?? style.backgroundImage,
      };
    });
  for (const colorScheme of ["light", "dark"] as const) {
    await page.emulateMedia({ colorScheme, reducedMotion: "reduce" });
    const sheet = await openRows(page);
    const [all, first, second] = [0, 1, 2].map((index) => sheet.getByRole("checkbox").nth(index));
    const empty = await look(first);
    expect(empty).toMatchObject({ size: [16, 16], ground: "page", mark: "none" });
    expect(empty.contrast, colorScheme).toBeGreaterThanOrEqual(3);
    const place = await second.boundingBox();
    await first.check();
    await page.mouse.move(0, 0);
    expect(await look(first)).toMatchObject({ size: [16, 16], ground: "ink", mark: "--check-mark" });
    expect(await look(all)).toMatchObject({ size: [16, 16], ground: "ink", mark: "--some-mark" });
    expect(await second.boundingBox()).toEqual(place);
    await all.click();
    await page.mouse.move(0, 0);
    expect(await look(all)).toMatchObject({ ground: "ink", mark: "--check-mark" });
    expect(await look(second)).toMatchObject({ ground: "ink", mark: "--check-mark" });
  }
  // The system draws them itself.
  await page.emulateMedia({ forcedColors: "active" });
  expect(
    await page
      .getByRole("checkbox")
      .first()
      .evaluate((node) => getComputedStyle(node).appearance),
  ).toBe("auto");
});

const longName = "customer_portal_reporting_archive_production_europe_west";

for (const { width, height } of viewports.slice(2)) {
  test(`one long key leaves every column where it is at ${width}x${height}`, async ({ shellPage: page }) => {
    await stubData(page);
    await page.setViewportSize({ width, height });
    const long = keys[1].name;
    /** The columns in the frame of the list, as far as they are in view. */
    const columns = async (names: typeof keys) => {
      await page.route("**/api/v1/redis/keys**", (route) =>
        new URL(route.request().url()).pathname.endsWith("/keys") ? route.fulfill({ json: { keys: names, cursor: "" } }) : route.fallback(),
      );
      await page.goto("/redis/keys");
      await expect(page.getByRole("button", { name: "storefront:config" })).toBeVisible();
      return page.locator(".key-sheet .row-grid-wrap").evaluate((frame) => {
        const edge = frame.getBoundingClientRect().left + frame.clientWidth;
        const heads = Array.from(frame.querySelectorAll("thead th:not(.grid-lead)"));
        return {
          starts: heads.map((head) => Math.round(head.getBoundingClientRect().left)),
          shown: heads.filter((head) => head.getBoundingClientRect().right <= edge + 0.5).map((head) => head.textContent!.trim()),
          over: frame.scrollWidth - frame.clientWidth,
        };
      });
    };
    const ordinary = await columns(keys.filter((item) => item.name !== long));
    const withLong = await columns(keys);
    expect(withLong).toEqual(ordinary);
    const facts = ["Key", "Type", "Holds", "Memory", "Expires"];
    if (width >= 1280) {
      expect(withLong.shown).toEqual([...facts, "Starts with"]);
      expect(withLong.over).toBe(0);
    } else {
      expect(withLong.shown.slice(0, facts.length)).toEqual(facts);
    }
    // The name is cut in the list. It is whole in its title, and in the key itself.
    await expect(page.getByRole("gridcell", { name: long, exact: true })).toHaveAttribute("title", long);
  });
}

test("a long field of a hash leaves its value in view", async ({ shellPage: page }) => {
  await stubData(page);
  const field = "checkout:very-long-setting-name-that-goes-on-for-longer-than-a-phone-is-wide";
  await page.route("**/api/v1/redis/keys/value**", (route) =>
    route.fulfill({
      json: { key: keys[0], text: null, entries: [{ field, value: `value of currency ${"and more ".repeat(18)}`, cut: false, printable: true }], cursor: "" },
    }),
  );
  for (const width of [320, 360, 768, 1280]) {
    await page.setViewportSize({ width, height: 800 });
    const view = await openHash(page);
    const frame = view.locator(".row-grid-wrap");
    expect(await frame.evaluate((node) => node.scrollWidth - node.clientWidth), `at ${width}px`).toBe(0);
    expect((await view.getByRole("columnheader", { name: "Value" }).boundingBox())!.width).toBeGreaterThan(110);
  }
});

test("the rows and the sizes of the tables each end below each other", async ({ shellPage: page }) => {
  await stubData(page);
  for (const [width, height] of [
    [360, 800],
    [768, 1024],
  ] as const) {
    await page.setViewportSize({ width, height });
    await page.goto("/postgres");
    await page.locator(".browse-row", { hasText: "shop" }).click();
    const items = page.getByRole("region", { name: "Tables" }).locator(".data-index-item");
    await expect(items).toHaveCount(6);
    const ends = await items.evaluateAll((all) =>
      all.map((item) =>
        [...item.querySelectorAll(".metric")].map((metric) => Math.round(item.getBoundingClientRect().right - metric.getBoundingClientRect().right)),
      ),
    );
    expect(ends, `${width}`).toEqual(Array(6).fill(ends[0]));
    expect(ends[0]).toHaveLength(2);
  }
});

test("a long name breaks between its words, and the strip shows it from its start", async ({ shellPage: page }) => {
  await stubData(page);
  const names = ["crm", "queue", "report", longName, "shop", "wiki"];
  await page.route("**/api/v1/postgres/databases", (route) =>
    route.fulfill({ json: { databases: names.map((name) => ({ name, owner: `${name}_app` })), truncated: false } }),
  );
  await page.route(`**/api/v1/postgres/databases/${longName}**`, (route) => {
    const path = new URL(route.request().url()).pathname;
    return path.endsWith("/tables")
      ? route.fulfill({
          json: {
            tables: ["table_with_a_name_that_is_rather_long_2026", "invoice-line-items.archive-of-the-year"].map((name) => ({
              schema: "reporting",
              name,
              estimated_rows: 1_204_800,
              size_bytes: 8_697_308_774,
            })),
            truncated: false,
          },
        })
      : route.fulfill({ json: { database: { name: longName, owner: `${longName}_app` }, saved_credential: { status: "missing", reason: "" } } });
  });
  await page.route("**/api/v1/redis/keys/groups**", (route) =>
    route.fulfill({
      json: {
        prefix: "",
        groups: ["storefront:", "session-of-the-european-storefront-that-has-a-long-name:"].map((prefix) => ({
          prefix,
          count: 50,
          deeper: false,
          printable: true,
        })),
        single: 0,
        scanned: 100,
        db_size: 100,
        complete: true,
      },
    }),
  );
  const brokenInside = async (list: Locator) => {
    const items = list.locator(".data-index-item > .identifier");
    await expect(items).toHaveCount(2);
    const lines = (await Promise.all((await items.all()).map(linesOf))).map((item) => item.slice(0, -1));
    expect(lines.flat().filter((line) => !/[_.:-]$/.test(line))).toEqual([]);
    return lines.flat().length;
  };
  for (const [width, height] of [
    [360, 800],
    [768, 1024],
  ] as const) {
    await page.setViewportSize({ width, height });
    await page.goto("/postgres");
    await page.locator(".browse-row", { hasText: longName }).click();
    // They are long enough to break, or this proves nothing.
    expect(await brokenInside(page.getByRole("region", { name: "Tables" }))).toBeGreaterThan(0);
    const strip = await page.locator(".strip-names").evaluate((node) => {
      const current = node.querySelector('[aria-current="true"]')!.getBoundingClientRect();
      const around = node.getBoundingClientRect();
      return { start: current.left - around.left, room: around.width - current.width };
    });
    expect(strip.room).toBeLessThan(0);
    // Clear of the fade, and not far from it.
    expect(strip.start).toBeGreaterThanOrEqual(32);
    expect(strip.start).toBeLessThanOrEqual(40);
    await page.goto("/redis/keys");
    expect(await brokenInside(page.getByRole("region", { name: "Groups" }))).toBeGreaterThan(0);
  }
});

test("the buttons of a database stand beside a short name and below a long one", async ({ shellPage: page }) => {
  await stubData(page);
  await page.route("**/api/v1/postgres/databases", (route) =>
    route.fulfill({ json: { databases: ["shop", longName].map((name) => ({ name, owner: `${name}_app` })), truncated: false } }),
  );
  await page.route(`**/api/v1/postgres/databases/${longName}`, (route) =>
    route.fulfill({ json: { database: { ...database, name: longName, owner: `${longName}_app` } } }),
  );
  await page.route(`**/api/v1/postgres/databases/${longName}/tables`, (route) => route.fulfill({ json: { tables: [], truncated: false } }));
  await page.route(`**/api/v1/postgres/databases/${longName}/connection`, (route) =>
    route.fulfill({
      json: {
        database: longName,
        owner: `${longName}_app`,
        saved_credential: { status: "present", reason: "" },
        masked_direct_url: `postgresql://${longName}_app:YOUR_PASSWORD@db.example.com:5432/${longName}`,
      },
    }),
  );
  await page.setViewportSize({ width: 640, height: 800 });
  for (const name of ["shop", longName]) {
    await page.goto("/postgres");
    await page.locator(".browse-row", { hasText: name }).click();
    await expect(page.getByRole("button", { name: "Duplicate" })).toBeVisible();
    const title = page.locator(".open-title h2");
    const [name_, acts] = [(await title.boundingBox())!, (await page.locator(".open-head .form-actions").boundingBox())!];
    if (name === "shop") {
      expect(Math.abs(name_.y - acts.y)).toBeLessThanOrEqual(8);
    } else {
      expect(acts.y).toBeGreaterThan(name_.y + name_.height);
      expect(Math.abs(acts.x - name_.x)).toBeLessThanOrEqual(1);
      expect((await linesOf(title)).length).toBeLessThanOrEqual(2);
    }
  }
});

for (const { width, height } of [viewports[0], viewports[1], viewports[3]]) {
  test(`nothing moves with the first letter of a value at ${width}x${height}`, async ({ shellPage: page }) => {
    await stubData(page);
    await page.setViewportSize({ width, height });
    const sheet = await openRows(page);
    await sheet.getByRole("button", { name: "Add row" }).click();
    const dialog = page.getByRole("dialog", { name: "Add a row" });
    // While it opens it is a little smaller.
    await dialog.evaluate((node) => Promise.all(node.getAnimations().map((animation) => animation.finished)));
    const places = () =>
      dialog.locator(".value-field :is(input, textarea, select)").evaluateAll((fields) => {
        const top = fields[0].closest(".value-fields")!.firstElementChild!.getBoundingClientRect().top;
        return fields.map((field) => {
          const box = field.getBoundingClientRect();
          return [Math.round(box.top - top), Math.round(box.height)];
        });
      });
    const before = await places();
    // The type stands on one line with the buttons, or begins where the name does.
    const heads = await dialog.locator(".value-field-head").evaluateAll((nodes) =>
      nodes.map((node) => {
        const text = (selector: string) => {
          const range = document.createRange();
          range.selectNodeContents(node.querySelector(selector)!);
          return [...range.getClientRects()].filter((box) => box.width > 0);
        };
        const [name, [type], [act]] = [text("label > .identifier"), text(".value-field-type"), text(".value-field-acts button")];
        const level = (other: DOMRect) => Math.abs(type.bottom - other.bottom) < 3.5;
        return { left: type.left - name[0].left, besideName: name.some(level), beside: type.bottom - act.bottom };
      }),
    );
    expect(heads.filter((head) => !head.besideName && Math.abs(head.left) > 0.5)).toEqual([]);
    if (width >= 600) {
      expect(heads.filter((head) => Math.abs(head.beside) > 0.5)).toEqual([]);
    }
    // Beside a long name there is the least room for the buttons.
    await dialog.getByLabel(/^billing_address/).fill("L");
    expect(await places()).toEqual(before);
    await dialog.getByLabel(/^billing_address/).fill("");
    await dialog.locator(".value-field", { hasText: "billing_address" }).getByRole("button", { name: "Clear" }).click();
    await dialog.getByLabel(/^city/).fill("L");
    await expect(dialog.getByRole("button", { name: "Clear" })).toHaveCount(1);
    await expect(dialog.getByRole("button", { name: "Set to NULL" })).toHaveCount(1);
    expect(await places()).toEqual(before);
    await dialog.getByRole("button", { name: "Clear" }).click();
    await expect(dialog.getByRole("button", { name: "Clear" })).toHaveCount(0);
    expect(await places()).toEqual(before);
  });
}

test("a changed cell is reviewed before it is saved", { tag: "@browsers" }, async ({ shellPage: page }) => {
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

test("rows can be changed without a mouse", { tag: "@browsers" }, async ({ shellPage: page }) => {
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

test("Back returns to what was open, and its name stays out of the history", async ({ shellPage: page }) => {
  await stubData(page);
  await page.route("**/api/v1/redis/users", (route) =>
    route.fulfill({ json: { state: "ok", users: [{ username: "mailer", enabled: true, key_pattern: "mail:*", preset: "read-only" }], truncated: false } }),
  );
  await page.route("**/api/v1/redis/users/mailer", (route) =>
    route.fulfill({
      json: { state: "ok", user: { username: "mailer", enabled: true, key_pattern: "mail:*", preset: "read-only", commands: ["get"], categories: [] } },
    }),
  );
  await page.setViewportSize({ width: 1280, height: 800 });
  const menu = (name: string) => page.getByRole("navigation", { name: "Primary" }).getByRole("link", { name, exact: true }).click();
  const kept = () => page.evaluate(() => JSON.stringify([history.state, location.href, document.title, { ...localStorage }, { ...sessionStorage }]));

  await menu("Databases");
  await page.locator(".browse-row", { hasText: "shop" }).click();
  await expect(page.getByRole("button", { name: /^customers/ })).toBeVisible();
  expect(await kept()).not.toContain("shop");
  await menu("ACL users");
  await page.locator(".browse-row", { hasText: "mailer" }).click();
  await expect(page.getByRole("button", { name: "Edit permissions" })).toBeVisible();
  await menu("Keys");
  const view = await openConfig(page);
  await expect(view.locator("td", { hasText: "value of currency" })).toBeVisible();
  await menu("Settings");
  await expect(page.getByRole("heading", { level: 1 })).toHaveText("Settings");

  await page.goBack();
  await expect(view.locator("td", { hasText: "value of currency" })).toBeVisible();
  await page.goBack();
  await expect(page.getByRole("button", { name: "Edit permissions" })).toBeVisible();
  await page.goBack();
  await expect(page.getByRole("button", { name: /^customers/ })).toBeVisible();
  expect(await kept()).not.toContain("shop");
  await page.goForward();
  await expect(page.getByRole("button", { name: "Edit permissions" })).toBeVisible();
  expect(await kept()).not.toContain("mailer");

  // The list is where the owner left it for, so Back does not open the database again.
  await page.goBack();
  await menu("Databases");
  await expect(page.locator(".browse-row[aria-current]")).toHaveCount(0);
  await menu("Audit");
  await page.goBack();
  await expect(page.locator(".browse-row", { hasText: "shop" })).toBeVisible();
  await expect(page.getByRole("button", { name: /^customers/ })).toHaveCount(0);

  // After a reload nothing is known, and the list is there.
  await page.locator(".browse-row", { hasText: "shop" }).click();
  await expect(page.getByRole("button", { name: /^customers/ })).toBeVisible();
  await page.reload();
  await expect(page.locator(".browse-row", { hasText: "shop" })).toBeVisible();
  await expect(page.getByRole("button", { name: /^customers/ })).toHaveCount(0);
});

test("unsaved changes are asked about before the page goes away", { tag: "@browsers" }, async ({ shellPage: page }) => {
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

test("what was typed in a dialog survives Back and the search key", async ({ shellPage: page }) => {
  await stubData(page);
  await page.setViewportSize({ width: 1280, height: 800 });
  await page.goto("/audit");
  await page.getByRole("navigation", { name: "Primary" }).getByRole("link", { name: "Databases" }).click();
  await page.locator(".browse-row").first().click();
  await page.getByRole("button", { name: /^customers/ }).click();
  await page.getByRole("button", { name: "Add row" }).click();
  const add = page.getByRole("dialog", { name: "Add a row" });
  await add.getByLabel(/^email/).fill("typed@example.com");
  await add.getByRole("button", { name: "Cancel" }).focus();
  await page.keyboard.press("/");
  await page.keyboard.press("Control+k");
  await expect(page.getByRole("dialog")).toHaveCount(1);
  await page.goBack();
  const question = page.getByRole("dialog", { name: "Leave without keeping it?" });
  await question.getByRole("button", { name: "Keep editing" }).click();
  await expect(question).toHaveCount(0);
  await expect(add.getByLabel(/^email/)).toHaveValue("typed@example.com");
  await expect(page).toHaveURL(/\/postgres$/);
  await page.goBack();
  await question.getByRole("button", { name: "Discard" }).click();
  await expect(page).toHaveURL(/\/audit$/);
});

for (const [width, height] of [
  [1280, 800],
  [360, 800],
] as const) {
  test(`the question about leaving lies above an open dialog at ${width}x${height}`, async ({ shellPage: page }) => {
    await stubData(page);
    await page.setViewportSize({ width, height });
    await page.goto("/audit");
    if (width < 768) {
      await page.getByRole("button", { name: "Open menu" }).click();
    }
    await page.getByRole("link", { name: "Databases" }).click();
    await page.locator(".browse-row").first().click();
    await page.getByRole("button", { name: /^customers/ }).click();
    await page.locator("td", { hasText: "person.2@example.com" }).dblclick();
    await page.keyboard.type("new@example.com");
    await page.keyboard.press("Enter");
    await page.getByRole("button", { name: "Review and save" }).click();
    const review = page.getByRole("dialog", { name: "Save 1 change?" });
    await expect(review).toBeVisible();
    await page.goBack();
    // A click only succeeds on what is really on top.
    await page.getByRole("dialog", { name: "Leave without saving?" }).getByRole("button", { name: "Stay" }).click();
    await review.getByLabel("Your Redgres password").click();
    await page.keyboard.type("typed after Stay");
    await expect(review.getByLabel("Your Redgres password")).toHaveValue("typed after Stay");
  });
}

test("the search icon goes under the top bar with its field", async ({ shellPage: page }) => {
  await stubData(page);
  await page.setViewportSize({ width: 360, height: 640 });
  const sheet = await openRows(page);
  // At the end of the page the bar covers the upper edge of the search row.
  await page.evaluate(() => window.scrollTo(0, document.documentElement.scrollHeight));
  const edge = await sheet.locator(".sheet-search > .ui-icon").evaluate((node) => {
    const icon = node.getBoundingClientRect();
    const bar = document.querySelector(".topbar")!.getBoundingClientRect();
    (node as SVGElement).style.pointerEvents = "auto";
    const top = document.elementFromPoint(icon.x + icon.width / 2, icon.y + 1);
    return { covered: icon.y + 1 < bar.bottom, by: top?.closest(".topbar") ? "bar" : top?.outerHTML.slice(0, 80) };
  });
  expect(edge).toEqual({ covered: true, by: "bar" });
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

/** Changes the `email` of the first rows with the keyboard alone. */
async function changeEmails(page: Page, sheet: Locator, count: number) {
  await sheet.locator('[data-cell="1:3"]').click();
  for (let row = 1; row <= count; row += 1) {
    await expect(sheet.locator(`[data-cell="${row}:3"]`)).toBeFocused();
    await page.keyboard.type(`new.${row}@example.com`);
    await page.keyboard.press("Enter");
    await page.keyboard.press("ArrowDown");
  }
  await expect(sheet.getByText(`${count} changes in ${count} rows`)).toBeVisible();
}

for (const { width, height } of [
  { width: 640, height: 400 },
  { width: 360, height: 640 },
]) {
  test(`the bar with the changes never covers the cell in focus at ${width}x${height}`, async ({ shellPage: page }) => {
    await stubData(page);
    await page.setViewportSize({ width, height });
    const sheet = await openRows(page);
    const covered = () =>
      page.evaluate(() => {
        const at = document.activeElement!.getBoundingClientRect();
        const top = document.elementFromPoint(at.left + 8, at.top + at.height / 2);
        return !document.activeElement!.contains(top);
      });
    await sheet.locator('[data-cell="1:3"]').click();
    await page.keyboard.type("new@example.com");
    await page.keyboard.press("Enter");
    await expect(sheet.getByText("1 change in 1 row")).toBeVisible();
    for (const key of ["", ...Array<string>(8).fill("ArrowDown"), ...Array<string>(8).fill("ArrowUp")]) {
      if (key) {
        await page.keyboard.press(key);
      }
      await expect.poll(covered).toBe(false);
    }
  });
}

for (const { width, height } of [
  { width: 360, height: 800 },
  { width: 640, height: 400 },
  { width: 1280, height: 800 },
]) {
  test(`a long review keeps its title, password and refusal in view at ${width}x${height}`, async ({ shellPage: page }) => {
    await stubData(page);
    await page.setViewportSize({ width, height });
    const sheet = await openRows(page);
    await changeEmails(page, sheet, 9);
    await page.route("**/customers/rows**", (route) =>
      route.request().method() === "PATCH" ? route.fulfill({ status: 403, json: { error: { code: "reauth_required", message: "no" } } }) : route.fallback(),
    );
    await sheet.getByRole("button", { name: "Review and save" }).click();
    const review = page.getByRole("dialog", { name: "Save 9 changes?" });
    const password = review.getByLabel("Your Redgres password");
    const inView = async () => {
      await expect(review.getByRole("heading", { name: "Save 9 changes?" })).toBeInViewport({ ratio: 1 });
      await expect(password).toBeInViewport({ ratio: 1 });
      await expect(review.getByRole("button", { name: "Save 9 changes" })).toBeInViewport({ ratio: 1 });
      // Only the list scrolls, from its start.
      expect(await review.evaluate((node) => node.scrollTop)).toBe(0);
      expect(await review.locator(".review").evaluate((node) => [node.scrollTop, node.scrollHeight > node.clientHeight])).toEqual([0, true]);
    };
    await expect(password).toBeFocused();
    await inView();
    const button = review.getByRole("button", { name: "Cancel" });
    await page.waitForTimeout(250);
    const before = await button.boundingBox();
    await password.fill("wrong");
    await page.keyboard.press("Enter");
    const alert = review.getByRole("alert");
    await expect(alert).toHaveText("Your Redgres password is incorrect.");
    await expect(alert).toBeInViewport({ ratio: 1 });
    await inView();
    await expect(password).toBeFocused();
    // Nothing covers the words.
    expect(
      await alert.evaluate((node) => {
        const at = node.getBoundingClientRect();
        return node.contains(document.elementFromPoint(at.left + at.width / 2, at.top + at.height / 2));
      }),
    ).toBe(true);
    // The buttons stay under the pointer.
    expect((await button.boundingBox())!.y).toBeCloseTo(before!.y, 0);
  });
}

test("a press beside a dialog leaves its keys working", async ({ shellPage: page }) => {
  await stubData(page);
  await page.setViewportSize({ width: 1280, height: 800 });
  const sheet = await openRows(page);
  await sheet.getByRole("button", { name: "Empty table" }).click();
  const dialog = page.getByRole("dialog", { name: "Empty customers?" });
  await page.mouse.click(1240, 780);
  await dialog.getByRole("heading").click();
  for (let press = 0; press < 6; press += 1) {
    await page.keyboard.press(press < 3 ? "Tab" : "Shift+Tab");
    expect(await dialog.evaluate((node) => node.contains(document.activeElement))).toBe(true);
  }
  await page.mouse.click(1240, 780);
  await page.keyboard.press("Escape");
  await expect(dialog).toBeHidden();
  await expect(sheet.getByRole("button", { name: "Empty table" })).toBeFocused();
});

test("closing a row with something entered asks first", async ({ shellPage: page }) => {
  await stubData(page);
  await page.setViewportSize({ width: 1280, height: 800 });
  const sheet = await openRows(page);
  await sheet.getByRole("button", { name: "Add row" }).click();
  const dialog = page.getByRole("dialog", { name: "Add a row" });
  await dialog.getByLabel(/^email/).fill("new@example.com");
  await page.keyboard.press("Escape");
  const question = page.getByRole("dialog", { name: "Close without keeping it?" });
  await expect(question.getByRole("button", { name: "Keep editing" })).toBeFocused();
  await page.keyboard.press("Escape");
  await expect(question).toBeHidden();
  await expect(dialog.getByLabel(/^email/)).toBeFocused();
  await page.keyboard.press("Escape");
  await question.getByRole("button", { name: "Discard" }).click();
  await expect(dialog).toBeHidden();
});

test("the chosen cell and its editor stay clear of the columns that do not scroll", async ({ shellPage: page }) => {
  await stubData(page);
  await page.setViewportSize({ width: 1280, height: 800 });
  const sheet = await openRows(page);
  await sheet.locator('[data-cell="2:3"]').click();
  await page.keyboard.press("End");
  const clear = () =>
    page.evaluate(() => {
      const leads = document.querySelectorAll("thead .grid-lead");
      const edge = leads[leads.length - 1].getBoundingClientRect().right;
      const wrap = document.querySelector(".row-grid-wrap")!.getBoundingClientRect();
      const node = document.querySelector(".cell-editor") ?? document.activeElement!;
      const at = node.getBoundingClientRect();
      return at.left >= edge - 1 && (at.right <= wrap.right + 1 || at.left <= edge + 1);
    });
  for (let press = 0; press < 9; press += 1) {
    expect(await clear()).toBe(true);
    await page.keyboard.press("Enter");
    await expect(page.locator(".cell-editor")).toBeVisible();
    expect(await clear()).toBe(true);
    await page.keyboard.press("Escape");
    await page.keyboard.press("ArrowLeft");
  }
});

test("nothing moves sideways when a database opens on a wide screen", async ({ shellPage: page }) => {
  await stubData(page);
  await page.setViewportSize({ width: 1920, height: 1080 });
  await page.goto("/postgres");
  const edges = (content: string) =>
    page.evaluate(
      (selectors) => selectors.map((selector) => Math.round(document.querySelector(selector)!.getBoundingClientRect().left)),
      [".search-trigger", content],
    );
  await expect(page.getByRole("list", { name: "Databases" })).toBeVisible();
  const list = await edges("main h1");
  expect(list[0]).toBe(list[1]);
  await page.getByRole("list", { name: "Databases" }).getByRole("button", { name: /^shop/ }).click();
  await expect(page.getByRole("region", { name: "Tables" })).toBeVisible();
  expect(await edges("main .open-item h2")).toEqual(list);
});

test("settings and removal lie above the rows, which take the wheel", async ({ shellPage: page }) => {
  await stubData(page);
  await page.setViewportSize({ width: 1280, height: 800 });
  await openRows(page);
  const more = page.getByText("Settings, extensions and data removal");
  await expect(page.getByRole("button", { name: "Delete database" })).toBeHidden();
  await more.click();
  await expect(page.getByRole("button", { name: "Delete database" })).toBeVisible();
  const order = await page.evaluate(() =>
    [".open-more", ".data-index", ".sheet"].map((selector) => document.querySelector(selector)!.getBoundingClientRect().top),
  );
  expect(order).toEqual([...order].sort((a, b) => a - b));
});

test.describe("with a finger", () => {
  test.use({ viewport: { width: 360, height: 800 }, hasTouch: true, isMobile: true });

  test("the lists beside a search show their words", async ({ shellPage: page }) => {
    await stubData(page);
    /** The room of the list for its words, less their width. */
    const spare = (list: Locator) =>
      list.evaluate((node: HTMLSelectElement) => {
        const style = getComputedStyle(node);
        const pen = document.createElement("canvas").getContext("2d")!;
        pen.font = `${style.fontWeight} ${style.fontSize} ${style.fontFamily}`;
        const sides = parseFloat(style.paddingLeft) + parseFloat(style.paddingRight) + 2 * parseFloat(style.borderLeftWidth);
        return node.getBoundingClientRect().width - sides - pen.measureText(node.selectedOptions[0].text).width;
      });
    const sheet = await openRows(page);
    expect(await spare(sheet.getByLabel("Search in"))).toBeGreaterThanOrEqual(0);
    await page.goto("/redis/keys");
    await expect(page.getByRole("button", { name: "storefront:config" })).toBeVisible();
    expect(await spare(page.locator(".sheet-search > select"))).toBeGreaterThanOrEqual(0);
  });

  test("everything in the data pages is large enough to hit", async ({ shellPage: page }) => {
    await stubData(page);
    /** The names of controls that take less than 44px of the screen, with the room added around them. */
    const small = (scope: Locator) =>
      scope.evaluate((root) =>
        Array.from(root.querySelectorAll<HTMLElement>("button, select, input, summary"))
          .filter((node) => node.checkVisibility({ opacityProperty: true }) && node.getClientRects().length > 0)
          // A box is hit through its label, and a hidden submit button not at all.
          .map((node) => (node.closest("label.grid-check") as HTMLElement | null) ?? node)
          .filter((node) => getComputedStyle(node).clipPath === "none")
          .map((node) => {
            const at = node.getBoundingClientRect();
            const around = getComputedStyle(node, "::before");
            const more = around.content !== "none" && around.position === "absolute" ? -2 * parseFloat(around.top) : 0;
            return { name: node.textContent || node.getAttribute("aria-label") || node.tagName, height: at.height + Math.max(0, more) };
          })
          .filter((item) => item.height < 43.5)
          .map((item) => `${item.name} ${item.height}`),
      );
    const sheet = await openRows(page);
    expect(await small(sheet)).toEqual([]);
    await sheet.getByRole("button", { name: "Add row" }).click();
    expect(await small(page.getByRole("dialog", { name: "Add a row" }))).toEqual([]);
    await page.goto("/redis/keys");
    await expect(page.getByRole("button", { name: "storefront:config" })).toBeVisible();
    expect(await small(page.locator(".keys-page"))).toEqual([]);
  });
});
