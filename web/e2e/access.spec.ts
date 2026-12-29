/**
 * Connection URLs, and PostgreSQL for other computers, in a real browser at every
 * documented viewport.
 */
import type { Locator, Page, Route } from "@playwright/test";
import { linesOf, test, expect } from "./e2e-fixtures";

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
    return (
      [...root.querySelectorAll<HTMLElement>("*")]
        // A URL scrolls inside its own line.
        .filter((element) => !element.closest(".ticket-url, .visually-hidden") && element.getClientRects().length > 0)
        .filter((element) => element.getBoundingClientRect().right > box.right + 1)
        .map((element) => element.className || element.tagName)
    );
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
      await expectWholeAddresses(section.locator(".address"), 4);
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
    expect(sent).toEqual([{ open: true, address: "203.0.113.7", sources: ["198.51.100.4"], owner_password: "owner-password" }]);
    await page.reload();
    await expect(section.getByRole("status")).toContainText("Applying the change");
    await expect(section.getByRole("status")).toContainText("Open to 2 addresses and 1 network", { timeout: 10_000 });
    const stored = await page.evaluate(() => JSON.stringify({ ...localStorage, ...sessionStorage }));
    expect(stored).not.toContain("owner-password");
  });

  for (const viewport of viewports) {
    test(`keeps the password and the buttons in view after a wrong one at ${viewport.width}x${viewport.height}`, async ({ shellPage: page }) => {
      await page.setViewportSize(viewport);
      await mockAccess(page, [closed]);
      const section = await openSettings(page);
      await page.route("**/api/v1/postgres/access", (route) =>
        route.request().method() === "PUT" ? json(route, { error: { code: "reauth_required", message: "no" } }, 403) : route.fallback(),
      );
      await section.getByRole("button", { name: "Open access" }).click();
      const dialog = page.getByRole("dialog");
      const field = dialog.getByLabel("Your Redgres password");
      const actions = dialog.locator(".form-actions");
      const covered = async () => {
        const [entry, bar] = [await field.boundingBox(), await actions.boundingBox()];
        return entry!.y + entry!.height - bar!.y;
      };
      // In a low window the dialog opens at its top, with its first field. It scrolls one frame after what it follows.
      await dialog.getByLabel("Addresses, one per line").fill("198.51.100.4");
      await page.keyboard.press("Tab");
      await page.keyboard.press("Tab");
      await expect(field).toBeFocused();
      await expect.poll(covered).toBeLessThanOrEqual(0);
      await page.keyboard.type("wrong");
      await page.keyboard.press("Enter");
      await expect(dialog.getByRole("alert")).toHaveText("Your Redgres password is incorrect.");
      await expect(field).toBeFocused();
      await expect.poll(covered).toBeLessThanOrEqual(0);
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

/** An address goes to the next line only after a colon, so an IPv4 one never does. */
async function expectWholeAddresses(addresses: Locator, count: number) {
  await expect(addresses).toHaveCount(count);
  for (const address of await addresses.all()) {
    const lines = await linesOf(address);
    expect(
      lines.slice(0, -1).filter((line) => !line.endsWith(":")),
      lines.join(" | "),
    ).toEqual([]);
  }
}

const longAddress = "2001:db8:85a3:8d3:1319:8a2e:370:7348/128";

async function mockSecurity(page: Page, names: string[], ready: Promise<void> = Promise.resolve()) {
  await page.route("**/api/v1/postgres/security", async (route) => {
    await ready;
    await json(route, {
      summary: {
        database_count: names.length,
        public_connect_count: 0,
        active_connection_count: 9,
        connection_group_count: 4,
        missing_password_count: 0,
      },
      databases: names.map((name) => ({
        name,
        owner: `${name}_app`,
        protected: name === "shop",
        public_can_connect: false,
        owner_is_superuser: false,
        owner_can_login: true,
        owner_createdb: true,
        owner_createrole: false,
        owner_replication: false,
        active_connections: 4,
        rotation_eligible: true,
      })),
      connections: ["172.18.0.4/32", "255.255.255.255/32", longAddress, "local"].map((client, index) => ({
        database: names[index % names.length],
        user: `${names[index % names.length]}_app`,
        client,
        application: ["node", "psql", "pgAdmin 4 - CONN:5012345", ""][index],
        state: ["idle", "idle in transaction", "idle in transaction (aborted)", "active"][index],
        count: 1200 + index,
      })),
      saved_credential: { status: "ok", reason: "" },
      truncated: false,
    });
  });
}

test.describe("the security overview", () => {
  for (const viewport of [...viewports, { width: 1024, height: 768 }]) {
    test(`shows its tables and addresses whole at ${viewport.width}x${viewport.height}`, async ({ shellPage: page }) => {
      await page.setViewportSize(viewport);
      await mockAccess(page, [open]);
      for (const names of [
        ["shop", "crm"],
        ["shop", database],
      ]) {
        await mockSecurity(page, names);
        await page.goto("/postgres/security");
        await expect(page.locator(".stat-strip dd").nth(2)).toHaveText("9");
        if (viewport.width < 768) {
          await expectWholeAddresses(page.getByRole("list", { name: "Connection groups" }).locator(".address"), 3);
          expect(await page.evaluate(() => document.documentElement.scrollWidth - window.innerWidth)).toBeLessThanOrEqual(0);
          continue;
        }
        const tables = await page.locator(".security-section .table-wrap").evaluateAll((frames) =>
          frames.map((frame) => ({
            over: frame.scrollWidth - frame.clientWidth,
            starts: Array.from(frame.querySelectorAll("thead th")).map((head) => Math.round(head.getBoundingClientRect().left)),
            // How far a cell's content reaches past its cell, and how near it comes to the line below.
            out: Math.max(...Array.from(frame.querySelectorAll("th, td")).map((cell) => cell.scrollWidth - cell.clientWidth)),
            room: Math.min(
              ...Array.from(frame.querySelectorAll("tbody td")).map((cell) => {
                const texts = document.createTreeWalker(cell, NodeFilter.SHOW_TEXT);
                const range = document.createRange();
                let lowest = 0;
                for (let text = texts.nextNode(); text; text = texts.nextNode()) {
                  // Words for a screen reader are outside of the box that hides them.
                  if (!text.parentElement!.closest(".visually-hidden")) {
                    range.selectNodeContents(text);
                    lowest = Math.max(lowest, range.getBoundingClientRect().bottom);
                  }
                }
                return cell.getBoundingClientRect().bottom - lowest;
              }),
            ),
          })),
        );
        expect(tables.map((table) => table.out)).toEqual([0, 0]);
        expect(Math.min(...tables.map((table) => table.room))).toBeGreaterThanOrEqual(8);
        const [answers, connections] = tables;
        expect(connections.over).toBe(0);
        if (viewport.width >= 1280) {
          expect(answers.over).toBe(0);
          expect(connections.starts.slice(0, 3)).toEqual(answers.starts.slice(0, 3));
        } else {
          // It scrolls, and by so much that nobody takes it for a mistake.
          expect(answers.over).toBeGreaterThan(40);
        }
        await expectWholeAddresses(page.getByRole("region", { name: "Connection groups table" }).locator(".address"), 3);
      }
    });
  }

  for (const viewport of [viewports[0], viewports[2], viewports[3]]) {
    test(`stays in its place while it loads at ${viewport.width}x${viewport.height}`, async ({ shellPage: page }) => {
      await page.setViewportSize(viewport);
      const places = () =>
        page.evaluate(() => {
          const section = document.querySelector(".security-section")!;
          // The table on a desktop, the list on a phone: the other one is hidden.
          const content = [...section.children].filter((node) => node.getBoundingClientRect().height > 0)[1];
          return [document.querySelector(".stat-strip")!, section, content].map((node) => Math.round(node.getBoundingClientRect().top));
        });
      for (const state of [open, closed]) {
        let [sendAccess, sendSecurity] = [() => {}, () => {}];
        const accessReady = new Promise<void>((done) => (sendAccess = done));
        await mockSecurity(page, ["shop", "crm"], new Promise<void>((done) => (sendSecurity = done)));
        await page.route("**/api/v1/postgres/access", async (route) => {
          await accessReady;
          await json(route, { access: state });
        });
        await page.goto("/postgres/security");
        await expect(page.getByText("Loading who may connect.")).toBeAttached();
        await expect(page.getByText("Loading security overview.")).toBeAttached();
        const before = await places();
        sendAccess();
        await expect(page.getByText(state.open ? "Open to 2 addresses and 1 network" : "Closed")).toBeVisible();
        await expect(page.getByText("Loading security overview.")).toBeAttached();
        expect(await places()).toEqual(before);
        sendSecurity();
        await expect(page.locator(".stat-strip dd").nth(2)).toHaveText("9");
        expect(await places()).toEqual(before);
      }
    });
  }

  test("says on a phone what Redgres did by itself in the same sentence", { tag: "@browsers" }, async ({ shellPage: page }) => {
    await page.setViewportSize({ width: 360, height: 800 });
    await mockSecurity(page, ["shop", "crm"]);
    for (const state of [
      { ...open, not_renewed_since: "2026-12-24T08:30:00Z" },
      { ...closed, closed_because: "too_many_roles" },
    ]) {
      await mockAccess(page, [state]);
      await page.goto("/postgres/security");
      const now = page.locator(".access-now");
      await expect(now).toContainText(state.open ? "Its rules are out of date." : "Redgres closed it by itself.");
      const lines = await linesOf(now);
      expect(lines[0]).toMatch(/^(Open|Closed)/);
      expect(lines.filter((line) => line.trimStart().startsWith("."))).toEqual([]);
    }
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

  test.describe("with a finger", () => {
    test.use({ hasTouch: true, viewport: { width: 390, height: 844 } });

    test("have two links that can be told apart where they stand below each other", { tag: "@browsers" }, async ({ shellPage: page }) => {
      await mockDatabase(page, "server");
      const ticket = await reveal(page);
      await ticket.getByRole("button", { name: "needs another address" }).scrollIntoViewIfNeeded();
      const hit = await ticket.locator(".url-reach .doc-link").evaluateAll((links) =>
        links.map((link) => {
          const { left, top, width, height } = link.getBoundingClientRect();
          return document.elementFromPoint(left + width / 2, top + height / 2) === link;
        }),
      );
      expect(hit).toEqual([true, true]);
    });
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
