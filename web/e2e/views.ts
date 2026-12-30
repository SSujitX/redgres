/**
 * What the console can show: every page, what opens over it, and what it says when something is wrong.
 * accessibility.spec.ts goes through all of it. A new page, window or state belongs in here.
 */
import { expect, type Locator, type Page } from "@playwright/test";
import { crowdedActivity, stuckActivity } from "./activity-data";
import { alertsNow, findings, mockAlerts, statusWith, ways } from "./alerts-data";
import {
  backupRun,
  backupsNow,
  copiesToServer,
  copiesToStorage,
  hostKey,
  keptCopy,
  keptDatabase,
  keptRedis,
  mockBackups,
  movedServer,
  noCopies,
  publicKey,
  restored,
  restoreRun,
  sentLastNight,
} from "./backups-data";
import { byHand, databasePassword, securityOf, stubDatabase } from "./databases-data";
import { badHealth, calmHealth, finishedDomain, mockDomain } from "./domain-data";
import { interceptShellAPIs, sessionWith } from "./e2e-fixtures";
import { extensionsAnswer, foreignExtensions, installed, mockExtensions, outdatedExtensions } from "./extensions-data";
import { backupFile, databases as restoredNames, newServer, openRestore, token } from "./new-server";
import { answerConsole, now, terminalPassword } from "./screenshots/data";
import { aptOutput, careRun, foreignState, hiddenStats, mockCare, mockStats, running, severalReleases, waitingState } from "./server-data";

export type View = {
  name: string;
  /** Goes there. What opened a window or a menu comes back, because the focus has to go there again. */
  open: (page: Page) => Promise<Locator | void>;
  /** Tab belongs to the shell of the server here. */
  shell?: true;
  /** Hundreds of buttons, and Tab goes to each. */
  long?: true;
  only?: "phone";
};

const wrongPassword = { status: 403, json: { error: { code: "reauth_required", message: "Owner password is incorrect" } } };
const notNow = { status: 503, json: { error: { code: "dependency_unavailable", message: "PostgreSQL is unavailable" } } };
const password = "a password only for the tests";

/** One call of each part: one with fields and a switch, one with a password in its answer, and one that no key may use. */
const callsOfTheApi = {
  servers: [{ url: "https://console.example.com" }],
  paths: {
    "/api/v1/postgres/databases/{db}/tables/{schema}/{table}/rows": {
      delete: {
        summary: "Delete rows of a table",
        description: "Deletes the rows that you name by their key.",
        tags: ["PostgreSQL"],
        parameters: ["db", "schema", "table"].map((name) => ({
          name,
          in: "path",
          required: true,
          schema: { type: "string", description: `Name of the ${name}` },
        })),
        requestBody: {
          content: {
            "application/json": {
              schema: {
                required: ["rows"],
                properties: { rows: { type: "array", maxItems: 100, items: { type: "object" }, description: "The key of each row" } },
              },
            },
          },
        },
        "x-redgres": { capabilities: ["postgres.destructive"], tool: "redgres_delete_rows", switch: "postgres_row_delete" },
      },
    },
    "/api/v1/redis/users/{username}/rotate": {
      post: { summary: "Rotate the password of a user", tags: ["Redis"], "x-redgres": { capabilities: ["redis.credentials"], secret: true } },
    },
    "/api/v1/status": { get: { summary: "Health of the services", tags: ["Server"], "x-redgres": { capabilities: ["platform.read"] } } },
    "/api/v1/terminal/open": {
      post: { summary: "Open the terminal", tags: ["Console"], "x-redgres": { console_only: "The terminal is a root shell." } },
    },
  },
};

/** The console with data in it, and with every right. Whatever a view needs beside that comes on top. */
export async function console_(page: Page) {
  await page.clock.setFixedTime(now);
  await interceptShellAPIs(page);
  await answerConsole(page);
  await mockDomain(page, calmHealth);
  await page.route("**/api/v1/postgres/security", (route) => route.fulfill({ json: securityOf(["bookshop", "museum"]) }));
  await page.route("**/api/v1/openapi.json", (route) => route.fulfill({ json: callsOfTheApi }));
  await page.route("**/api/v1/settings/changes", (route) =>
    route.fulfill({
      json: {
        switches: ["postgres_row_edit", "postgres_row_delete", "postgres_truncate", "postgres_drop", "redis_key_edit", "redis_key_delete"].map((name) => ({
          name,
          allowed: true,
          set_by: "console",
        })),
      },
    }),
  );
}

/** Each page by its path, with its heading. */
export const pages: Record<string, string> = {
  "/": "Overview",
  "/postgres": "Databases",
  "/postgres/activity": "Activity",
  "/postgres/security": "Security overview",
  "/postgres/extensions": "Extensions",
  "/postgres/pgadmin": "pgAdmin",
  "/redis/keys": "Keys",
  "/redis": "ACL users",
  "/redis/presets": "Permission presets",
  "/redis/insight": "Redis Insight",
  "/stats": "Live stats",
  "/backups": "Backup and restore",
  "/updates": "Updates and clean-up",
  "/logs": "Logs",
  "/audit": "Audit",
  "/terminal": "Terminal",
  "/domain": "Domain & Network",
  "/api-keys": "API and MCP",
  "/api-keys/reference": "API and MCP",
  "/settings": "Settings",
  "/docs": "Documentation",
};

export async function openPage(page: Page, path: string) {
  await page.goto(path);
  await expect(page.locator("main h1")).toHaveText(pages[path]);
  await expect(page.locator("main [aria-busy=true], main .loading-line")).toHaveCount(0);
}

/** Opens it as somebody does who has no mouse. */
async function press(control: Locator): Promise<Locator> {
  await control.focus();
  await control.press("Enter");
  return control;
}

const button = (page: Page | Locator, name: string | RegExp) => page.getByRole("button", { name, exact: typeof name === "string" });
const dialog = (page: Page) => page.getByRole("dialog").last();

/** A window that a control opens on a page, and then what is done in it. */
function windowOf(
  name: string,
  path: string,
  opener: (page: Page) => Locator,
  then?: (page: Page, box: Locator) => Promise<unknown>,
  before?: (page: Page) => Promise<unknown>,
): View {
  return {
    name,
    open: async (page) => {
      await before?.(page);
      await openPage(page, path);
      const control = await press(opener(page).first());
      await expect(dialog(page)).toBeVisible();
      await then?.(page, dialog(page));
      return control;
    },
  };
}

/** Sends it with a password that is wrong, so that the window says so. */
const refusedIn = (confirm: string) => async (_: Page, box: Locator) => {
  await box.getByLabel("Your Redgres password").fill(password);
  await button(box, confirm).click();
  await expect(box.getByRole("alert")).toBeVisible();
};

const signedOut = (page: Page) =>
  page.route("**/api/v1/session", (route) => route.fulfill({ status: 401, json: { error: { code: "unauthorized", message: "" } } }));

async function toTheCode(page: Page) {
  await signedOut(page);
  await page.route("**/api/v1/auth/login", (route) => route.fulfill({ json: { step: "code" } }));
  await page.goto("/");
  await signIn(page);
  await expect(page.getByRole("heading", { name: "Enter your code" })).toBeVisible();
}

async function signIn(page: Page) {
  await page.getByLabel("Username").fill("owner");
  await page.getByLabel("Password", { exact: true }).fill("a password of nobody");
  await button(page, "Sign in").click();
}

const refuseSignIn = (page: Page, status: number, headers: Record<string, string> = {}) =>
  page.route("**/api/v1/auth/login", (route) =>
    route.fulfill({
      status,
      headers,
      json: {
        error: { code: status === 429 ? "rate_limited" : "unauthorized", message: status === 429 ? "Too many attempts." : "Invalid username or password." },
      },
    }),
  );

/** The pages before the console: sign-in, code and setup. */
export const doors: View[] = [
  {
    name: "sign-in",
    open: async (page) => {
      await signedOut(page);
      await page.goto("/");
      await expect(page.getByLabel("Username")).toBeFocused();
    },
  },
  {
    name: "sign-in, refused",
    open: async (page) => {
      await signedOut(page);
      await refuseSignIn(page, 401);
      await page.goto("/");
      await signIn(page);
      await button(page, "Show password").click();
      await expect(page.getByRole("alert")).toContainText("Invalid username or password.");
    },
  },
  {
    name: "sign-in, locked",
    open: async (page) => {
      await signedOut(page);
      await refuseSignIn(page, 429, { "Retry-After": "840" });
      await page.goto("/");
      await signIn(page);
      await expect(button(page, "Sign in")).toBeDisabled();
    },
  },
  {
    name: "sign-in, after somebody else signed in",
    open: async (page) => {
      await page.route("**/api/v1/session", (route) =>
        route.fulfill({
          status: 401,
          json: {
            error: {
              code: "unauthorized",
              message: "",
              fields: { reason: "signed_in_elsewhere", at: "2026-12-30T09:10:00Z", address: "2001:db8:1234:5678:9abc:def0:1234:5678" },
            },
          },
        }),
      );
      await page.goto("/");
      await expect(page.getByLabel("Username")).toBeVisible();
    },
  },
  { name: "code", open: toTheCode },
  {
    name: "code, refused",
    open: async (page) => {
      await toTheCode(page);
      await page.route("**/api/v1/auth/login/code", (route) =>
        route.fulfill({
          status: 401,
          json: { error: { code: "code_wrong", message: "This code does not fit. Each code works once, and for about a minute." } },
        }),
      );
      await page.getByLabel("Code from your app").fill("111111");
      await button(page, "Sign in").click();
      await expect(page.getByRole("alert")).toContainText("This code does not fit.");
    },
  },
  {
    name: "code, with a recovery code",
    open: async (page) => {
      await toTheCode(page);
      await button(page, "Phone gone? Use a recovery code").click();
      await page.getByLabel("Recovery code").fill("k7qd-3fzm-t9xw-1000");
    },
  },
  {
    name: "setup",
    open: async (page) => {
      await newServer(page);
      await page.goto(`/setup#${token}`);
      await expect(button(page, "Create account")).toBeVisible();
      await page.getByLabel("Password", { exact: true }).fill("a long enough sentence");
    },
  },
  {
    name: "setup, with a password that is too short",
    open: async (page) => {
      await newServer(page);
      await page.goto(`/setup#${token}`);
      await expect(button(page, "Create account")).toBeVisible();
      await page.getByLabel("Username").fill("");
      await button(page, "Create account").click();
      await expect(page.getByRole("alert")).toBeVisible();
      await page.getByLabel("Username").fill("admin");
      await page.getByLabel("Password", { exact: true }).fill("short");
      await button(page, "Create account").click();
      await expect(page.getByRole("alert")).toBeVisible();
    },
  },
  {
    name: "setup, with a link that does not work",
    open: async (page) => {
      await newServer(page);
      await page.route("**/api/v1/setup/check", (route) => route.fulfill({ status: 403, json: { error: { code: "setup_link_invalid", message: "" } } }));
      await page.goto(`/setup#${token}`);
      await expect(page.getByRole("heading", { name: "This link does not work" })).toBeVisible();
    },
  },
  {
    name: "setup, when Redgres does not answer",
    open: async (page) => {
      await newServer(page);
      await page.route("**/api/v1/setup/check", (route) => route.abort());
      await page.goto(`/setup#${token}`);
      await expect(button(page, "Try again")).toBeVisible();
    },
  },
  {
    name: "setup, a file is asked for",
    open: async (page) => {
      await newServer(page);
      await openRestore(page);
      await expect(button(page, "Choose file")).toBeVisible();
    },
  },
  {
    name: "setup, another file with the same name",
    open: async (page) => {
      const { name } = backupFile();
      await newServer(page, { file: { name, size: 4_096, received: 1_024, begins: backupFile().buffer.subarray(0, 100).toString("base64") } });
      await openRestore(page);
      await page.locator("input[type=file]").setInputFiles(backupFile(name, 4_096, "b"));
      await expect(page.getByRole("dialog", { name: "Send the other file?" })).toBeVisible();
    },
  },
  {
    name: "setup, a new account instead",
    open: async (page) => {
      await newServer(page, { file: { name: backupFile().name, size: 4_096, received: 4_096 } });
      await openRestore(page);
      await button(page, "Create a new account instead").click();
      await expect(page.getByRole("dialog", { name: "Create a new account instead?" })).toBeVisible();
    },
  },
  {
    name: "setup, the file waits for its password",
    open: async (page) => {
      await newServer(page, { file: { name: backupFile().name, size: 4_096, received: 4_096 } });
      await openRestore(page);
      await expect(page.getByText("Waiting for the password.")).toBeVisible();
    },
  },
  {
    name: "setup, the restore is over",
    open: async (page) => {
      const databases = restoredNames.map((name) => ({
        name,
        failed: { crm: "extension_missing", wiki: "outside" }[name] ?? "",
        detail: "",
        new_password: false,
      }));
      const server = await newServer(page, { file: { name: backupFile().name, size: 4_096, received: 4_096 } });
      server.restore = {
        state: "done",
        account: true,
        databases,
        parts: [{ name: "account", failed: "internal", detail: "" }],
        left_count: 3,
      } as typeof server.restore;
      await openRestore(page);
      await expect(page.getByText("10 of 12 databases are back.")).toBeVisible();
    },
  },
];

async function openShop(page: Page) {
  await openPage(page, "/postgres");
  await button(page.getByRole("list", { name: "Databases" }), /^bookshop/).click();
  await expect(button(page, "Copy Pooled URL")).toBeVisible();
  await page.locator("summary", { hasText: "Settings, extensions and data removal" }).click();
  await expect(button(page.getByRole("region", { name: "Tables" }), /^orders/)).toBeVisible();
}

async function openRows(page: Page) {
  await openShop(page);
  await button(page.getByRole("region", { name: "Tables" }), /^orders/).click();
  const sheet = page.getByRole("region", { name: "Rows for public.orders" });
  await expect(sheet.getByText("SO-63418")).toBeVisible();
  return sheet;
}

async function changeARow(page: Page) {
  const sheet = await openRows(page);
  await sheet.locator("td", { hasText: "SO-63418" }).dblclick();
  await page.keyboard.type("SO-1");
  await page.keyboard.press("Enter");
  await expect(button(sheet, "Review and save")).toBeVisible();
}

/** Opens a part of a page first, and then the window over it. */
function windowIn(
  name: string,
  there: (page: Page) => Promise<unknown>,
  opener: (page: Page) => Locator,
  then?: (page: Page, box: Locator) => Promise<unknown>,
): View {
  return {
    name,
    open: async (page) => {
      await there(page);
      const control = await press(opener(page).first());
      await expect(dialog(page)).toBeVisible();
      await then?.(page, dialog(page));
      return control;
    },
  };
}

const revealed = {
  credential: {
    username: "app_bookshop",
    password: databasePassword,
    urls: {
      direct: `postgresql://app_bookshop:${databasePassword}@db.example.com:5432/bookshop?sslmode=require`,
      pooled: `postgresql://app_bookshop:${databasePassword}@db.example.com:6432/bookshop?sslmode=require`,
      reach: "network",
    },
  },
};

const value = {
  hash: { entries: ["usd", "gbp", "nok"].map((field) => ({ field, value: `1.${field.length}7`, cut: false, printable: true })) },
  text: { text: "EUR", entries: null },
};

async function openKey(page: Page, name: "bookshop:rates:eur" | "bookshop:currency") {
  await page.route("**/api/v1/redis/keys/value**", (route) =>
    route.fulfill({
      json: {
        key: {
          id: `key-${name}`,
          name,
          printable: true,
          type: name === "bookshop:currency" ? "string" : "hash",
          ttl_ms: 41 * 60_000,
          size_bytes: 1_434,
          length: 3,
          preview: null,
        },
        text: null,
        ...(name === "bookshop:currency" ? value.text : value.hash),
        cursor: "",
      },
    }),
  );
  await openPage(page, "/redis/keys");
  await button(page, name).click();
  await expect(page.getByRole("region", { name: `Key ${name}` })).toBeVisible();
}

/** The first of thousands. Whoever looks for one of them asks the server. */
async function manyUsers(page: Page) {
  const total = 5_000;
  const users = Array.from({ length: 30 }, (_, index) => {
    const username = `customer-${String(index).padStart(4, "0")}`;
    return { username, enabled: index !== 3, key_pattern: `${username}:*`, preset: "app", protected: false, rule_fidelity: "exact" };
  });
  await page.route("**/api/v1/redis/users**", (route) => {
    const asked = new URL(route.request().url()).searchParams;
    return asked.get("cursor")
      ? route.abort()
      : route.fulfill({ json: asked.get("q") ? { state: "ok", users: [], total: 0 } : { state: "ok", users, total, truncated: true, next_cursor: "30" } });
  });
  await openPage(page, "/redis");
  await expect(page.getByText("30 of 5,000 users shown")).toBeVisible();
}

const manyNames = Array.from({ length: 240 }, (_, index) => `customer_${String(index).padStart(3, "0")}`);

/** One update takes 100 of them. */
const lateInAll = extensionsAnswer(
  { vector: { ...installed(manyNames.map((name) => ({ name, version: "0.8.0" }))), version: "0.8.1" } },
  { databases: manyNames },
);

async function openUser(page: Page) {
  await openPage(page, "/redis");
  await button(page, /^mailing_queue/).click();
  await expect(button(page, "Allow zadd")).toBeVisible();
  await page.locator("summary", { hasText: "Connect a container" }).click();
}

const userDetails = (page: Page) => page.getByRole("region", { name: "ACL user details" });

async function openBackups(page: Page, change: Parameters<typeof mockBackups>[1] = {}) {
  await page.clock.setFixedTime(new Date(backupsNow));
  const mock = await mockBackups(page, change);
  await openPage(page, "/backups");
  return mock;
}

const copiesCard = (page: Page) => page.getByRole("region", { name: "Copies away from this server" });
const everythingKept = { kept: [keptDatabase, keptCopy, keptRedis], restore: restored };

async function openAlerts(page: Page) {
  await page.clock.setFixedTime(new Date(alertsNow));
  await mockAlerts(page, { ways });
  await openPage(page, "/settings");
}

const alertsPart = (page: Page) => page.getByRole("region", { name: "Alerts", exact: true });

async function openTerminal(page: Page) {
  await openPage(page, "/terminal");
  await page.getByLabel("Your Redgres password").fill(terminalPassword);
  await page.keyboard.press("Enter");
  await expect(page.locator(".xterm-rows")).toContainText(/Mounted on|UTC 2026/);
}

const qr = Array.from({ length: 41 }, (_, row) => Array.from({ length: 41 }, (_, column) => ((row * column + row) % 3 === 0 ? "1" : "0")).join(""));

export const views: View[] = [
  ...Object.keys(pages).map((path) => ({ name: `page ${path}`, open: (page: Page) => openPage(page, path) })),

  // What stands on a page once something is opened, or when there is something to tell.
  {
    name: "Overview with something to look at",
    open: async (page) => {
      await page.clock.setFixedTime(new Date(alertsNow));
      await page.route("**/api/v1/status**", (route) => route.fulfill({ json: statusWith(findings, { redis: "unavailable" }) }));
      await page.route("**/api/v1/session", (route) =>
        route.fulfill({
          json: sessionWith({ sign_in: { at: "2026-12-28T10:10:00Z", address: "2001:db8:1234:5678:9abc:def0:1234:5678", failed: 3, had_password: 1 } }),
        }),
      );
      await openPage(page, "/");
      await expect(button(page, "change your password")).toBeVisible();
    },
  },
  {
    name: "Overview after everything came from another server",
    open: async (page) => {
      await page.clock.setFixedTime(new Date(backupsNow));
      const why: Record<string, object> = { crm: { failed: "extension_missing", detail: "postgis" }, wiki: { failed: "outside" } };
      await mockBackups(page, { moved: { ...movedServer, databases: movedServer.databases.map((one) => ({ ...one, ...why[one.name] })) } });
      await openPage(page, "/");
      await expect(page.getByRole("region", { name: /^Restored from the backup of/ })).toContainText("crm");
    },
  },
  {
    name: "Overview while another program has the port of Redis",
    open: async (page) => {
      await page.route("**/api/v1/status**", (route) =>
        route.fulfill({
          json: statusWith(
            [
              { id: "redis_down", level: "serious", since: alertsNow, params: { reason: "other_program", account: "nobody" } },
              { id: "locks", level: "look", since: alertsNow, params: { percent: 96, database: "bookshop", user: "app_bookshop" } },
            ],
            { redis: "unavailable" },
          ),
        }),
      );
      await openPage(page, "/");
      await expect(page.getByText(/The user app_bookshop holds the most/)).toBeVisible();
    },
  },
  { name: "a database", open: openShop },
  {
    name: "a database that was made by hand",
    open: async (page) => {
      await stubDatabase(page, { database: byHand });
      await openPage(page, "/postgres");
      await button(page.getByRole("list", { name: "Databases" }), new RegExp(`^${byHand.name}`)).click();
      await expect(page.getByRole("region", { name: "Database details" }).getByRole("heading", { level: 2 })).toBeVisible();
    },
  },
  {
    name: "the password of a database",
    open: async (page) => {
      await page.route("**/connection/reveal", (route) => route.fulfill({ json: revealed }));
      await openShop(page);
      await button(page, "Reveal").click();
      await expect(page.getByRole("alertdialog")).toBeVisible();
    },
  },
  {
    name: "a saved password that PostgreSQL refuses",
    open: async (page) => {
      const message =
        "The password that Redgres saved for app_bookshop is no longer the one that PostgreSQL has, so it is not shown. Rotate the password to get one that works.";
      await page.route("**/connection/reveal", (route) => route.fulfill({ status: 409, json: { error: { code: "conflict", message } } }));
      await openShop(page);
      await button(page, "Reveal").click();
      await expect(button(page, "Rotate now")).toBeVisible();
    },
  },
  {
    name: "rows with a change",
    open: changeARow,
  },
  {
    name: "Activity with somebody who keeps others waiting",
    open: async (page) => {
      await page.route(/\/api\/v1\/postgres\/activity(\?live=1)?$/, (route) => route.fulfill({ json: stuckActivity }));
      await openPage(page, "/postgres/activity");
      await expect(page.getByText("1 connection keeps 3 others waiting.")).toBeVisible();
    },
  },
  {
    name: "Activity with somebody who holds many locks",
    open: async (page) => {
      await page.route(/\/api\/v1\/postgres\/activity(\?live=1)?$/, (route) => route.fulfill({ json: crowdedActivity }));
      await openPage(page, "/postgres/activity");
      await expect(page.getByText("2 connections hold many locks.")).toBeVisible();
    },
  },
  {
    name: "Activity after PostgreSQL went away",
    open: async (page) => {
      await openPage(page, "/postgres/activity");
      await page.route("**/api/v1/postgres/activity?live=1", (route) => route.fulfill(notNow));
      await expect(page.getByRole("alert")).toContainText("PostgreSQL did not answer", { timeout: 15_000 });
    },
  },
  {
    name: "Extensions with updates and the databases of one",
    open: async (page) => {
      await mockExtensions(page, outdatedExtensions);
      await openPage(page, "/postgres/extensions");
      await page.locator('.ext-act[aria-expanded="false"]').first().click();
      await expect(page.locator(".ext-databases")).toHaveCount(1);
    },
  },
  {
    name: "Extensions that Redgres does not manage",
    open: async (page) => {
      await mockExtensions(page, foreignExtensions);
      await openPage(page, "/postgres/extensions");
    },
  },
  {
    name: "Extensions with an update for hundreds of databases",
    open: async (page) => {
      await mockExtensions(page, lateInAll);
      await openPage(page, "/postgres/extensions");
      await page.locator('.ext-act[aria-expanded="false"]').first().click();
      await expect(page.locator(".ext-databases")).toHaveCount(1);
    },
  },
  { name: "a key with fields", open: (page) => openKey(page, "bookshop:rates:eur") },
  { name: "a key with a text", open: (page) => openKey(page, "bookshop:currency") },
  { name: "a Redis user", open: openUser },
  {
    name: "a long list of Redis users that does not go on",
    open: async (page) => {
      await manyUsers(page);
      await button(page, "Load more").click();
      await expect(page.getByRole("alert")).toBeVisible();
    },
  },
  {
    name: "a Redis user that nobody has",
    open: async (page) => {
      await manyUsers(page);
      const field = page.getByRole("searchbox", { name: "Search ACL users" });
      await field.fill("wordpress");
      await field.press("Enter");
      await expect(page.getByText("No ACL user has “wordpress” in the name.")).toBeVisible();
    },
  },
  {
    name: "Live stats without the server",
    open: async (page) => {
      await mockStats(page, hiddenStats);
      await openPage(page, "/stats");
      await page.route("**/api/v1/server/stats**", (route) => route.abort());
      await expect(page.locator("main")).toContainText("No answer from the server since", { timeout: 15_000 });
    },
  },
  { name: "Backup and restore after a restore", open: async (page) => void (await openBackups(page, { ...everythingKept, copies: copiesToStorage })) },
  {
    name: "Backup and restore while a backup runs",
    open: async (page) =>
      void (await openBackups(page, { backup: backupRun, copies: { ...copiesToServer, last: { ...sentLastNight, running: true, ended_at: null } } })),
  },
  { name: "Backup and restore while a restore runs", open: async (page) => void (await openBackups(page, { restore: restoreRun })) },
  { name: "Backup and restore on a new server", open: async (page) => void (await openBackups(page, { moved: movedServer })) },
  {
    name: "Updates with a newer Redgres and packages",
    open: async (page) => {
      await mockCare(page, { ...waitingState, release: severalReleases }, careRun({ action: "update", failed: "apt" }));
      await openPage(page, "/updates");
      await expect(button(page, "Upgrade to 1.5.0")).toBeVisible();
    },
  },
  {
    name: "Updates while something is installed",
    open: async (page) => {
      await page.route("**/api/v1/server/care/output**", (route) => route.fulfill({ json: { text: aptOutput, cut: false } }));
      await mockCare(page, waitingState, running({ action: "update", names: "all" }));
      await openPage(page, "/updates");
      await expect(page.getByRole("region", { name: "What the server does now" })).toBeVisible();
    },
  },
  {
    name: "Updates that Redgres cannot install",
    open: async (page) => {
      await mockCare(page, foreignState);
      await openPage(page, "/updates");
    },
  },
  {
    name: "a log with warnings",
    open: async (page) => {
      await openPage(page, "/logs");
      const choice = page.getByRole("combobox", { name: "Log" });
      if (await choice.isVisible()) {
        await choice.selectOption({ label: "Database server" });
      } else {
        await button(page.getByRole("navigation", { name: "Logs" }), "Database server").click();
      }
      await expect(page.getByText(/duration: 11791\.402 ms/)).toBeVisible();
    },
  },
  {
    name: "the terminal with the list of commands",
    shell: true,
    open: async (page) => {
      await openTerminal(page);
      await button(page, "Commands").click();
      await expect(page.locator(".terminal-commands")).toBeVisible();
    },
  },
  {
    name: "a domain with troubles",
    open: async (page) => {
      await mockDomain(page, badHealth);
      await openPage(page, "/domain");
      await expect(page.locator(".domain-trouble").first()).toBeVisible();
    },
  },
  {
    name: "a domain that is not set up",
    open: async (page) => {
      await page.route("**/api/v1/domain", (route) => route.fulfill({ json: { configured: false } }));
      await openPage(page, "/domain");
      await expect(page.getByRole("textbox", { name: "API token" })).toBeVisible();
    },
  },
  {
    name: "Settings with alerts, and what went wrong with them",
    open: async (page) => void (await openAlerts(page)),
  },
  {
    name: "the commands of the documentation",
    long: true,
    open: async (page) => {
      await openPage(page, "/docs");
      await page.locator('[data-article="commands"]').click();
      await expect(page.locator(".command-line").first()).toBeVisible();
    },
  },
  {
    name: "a call of the API",
    open: async (page) => {
      await openPage(page, "/api-keys/reference");
      for (const call of [/Delete rows of a table/, /Rotate the password of a user/]) {
        await button(page, call).click();
      }
      await expect(page.getByText("redgres_delete_rows")).toBeVisible();
    },
  },
  {
    name: "a new key for the API",
    open: async (page) => {
      await page.route("**/api/v1/api-keys", (route) =>
        route.request().method() === "POST"
          ? route.fulfill({
              status: 201,
              json: {
                key: {
                  id: "new",
                  name: "laptop",
                  prefix: "rgk_Ab3dE009",
                  capabilities: ["platform.read"],
                  created_at: "2026-12-30T10:42:00Z",
                  expires_at: "2027-03-30T10:42:00Z",
                  last_used_at: null,
                  last_used_from: "",
                  expired: false,
                },
                secret: "rgk_Ab3dE009QwErTyUiOpAsDfGhJkLzXcVbNm123456789",
              },
            })
          : route.fallback(),
      );
      await openPage(page, "/api-keys");
      await press(button(page, "New key").first());
      await page.getByLabel("Name", { exact: true }).fill("laptop");
      await page.getByLabel("Your Redgres password").fill(password);
      await button(page, "Make the key").click();
      await expect(page.getByRole("heading", { name: "This key is shown once. Copy it now." })).toBeVisible();
    },
  },

  // The shell.
  windowOf("Search", "/", (page) => button(page, "Search")),
  windowOf(
    "Search with hits",
    "/",
    (page) => button(page, "Search"),
    async (page, box) => {
      await page.route("**/api/v1/search**", (route) =>
        route.fulfill({
          json: {
            groups: [
              {
                id: "postgres_databases",
                label: "PostgreSQL databases",
                service: "postgres",
                status: "ok",
                truncated: false,
                hits: [{ type: "postgres_database", id: "backups_of_the_shop", label: "backups_of_the_shop", action: "open" }],
              },
              { id: "redis_acl_users", label: "Redis ACL users", service: "redis", status: "unavailable", truncated: false, hits: [] },
            ],
            limit: 20,
          },
        }),
      );
      await box.locator("input").fill("backup");
      await expect(box.getByText("backups_of_the_shop")).toBeVisible();
    },
  ),
  {
    name: "the menu of the owner",
    open: async (page) => {
      await openPage(page, "/");
      const control = await press(page.locator(".owner-button"));
      await expect(page.getByRole("menuitem", { name: "Sign out" })).toBeVisible();
      return control;
    },
  },
  {
    name: "the menu of a phone",
    only: "phone",
    open: async (page) => {
      await openPage(page, "/");
      const control = await press(button(page, "Open menu"));
      await expect(page.getByRole("dialog", { name: "Navigation" })).toBeVisible();
      return control;
    },
  },
  windowOf(
    "Change password",
    "/settings",
    (page) => button(page, "Change password"),
    async (page, box) => {
      await page.route("**/api/v1/auth/password", (route) => route.fulfill(wrongPassword));
      for (const field of await box.locator("input").all()) {
        await field.fill("a longer password of nobody");
      }
      await button(box, "Change password").click();
      await expect(box.getByRole("alert").first()).toBeVisible();
    },
  ),
  windowOf(
    "the question for the password again",
    "/postgres/pgadmin",
    (page) => button(page, "Reveal login"),
    undefined,
    (page) =>
      page.route("**/api/v1/tools/pgadmin/credentials/reveal", (route) =>
        route.fulfill({ status: 403, json: { error: { code: "password_needed", message: "Type your password again." } } }),
      ),
  ),

  // PostgreSQL.
  windowOf(
    "New database",
    "/postgres",
    (page) => button(page.locator("main"), "Create database"),
    async (_, box) => {
      await box.locator("input").first().fill("Not a name!");
    },
  ),
  windowIn("Duplicate a database", openShop, (page) => button(page, "Duplicate")),
  windowIn("Rotate the password of a database", openShop, (page) => button(page, "Rotate")),
  windowIn("the limit of connections", openShop, (page) => button(page, "Change the connection limit")),
  windowIn("Empty every table", openShop, (page) => button(page, "Empty tables")),
  windowIn("Delete a database", openShop, (page) => button(page, "Delete database")),
  windowIn(
    "a row",
    openRows,
    (page) => button(page, /^Open id/),
    (_, box) => expect(box.getByLabel("country")).toBeVisible(),
  ),
  windowIn("a new row", openRows, (page) => button(page, "Add row")),
  windowIn("Empty one table", openRows, (page) => button(page, "Empty table")),
  windowIn(
    "Save changes of rows",
    async (page) => {
      const sheet = await openRows(page);
      await sheet.locator("td", { hasText: "SO-63418" }).dblclick();
      await page.keyboard.type("SO-1");
      await page.keyboard.press("Enter");
    },
    (page) => button(page, "Review and save"),
  ),
  windowIn("the question about changes that are not saved", changeARow, (page) => button(page, "All databases")),
  windowIn(
    "Delete rows",
    async (page) => {
      const sheet = await openRows(page);
      await sheet.locator("tbody input[type=checkbox]").first().check();
    },
    (page) => button(page, /^Delete/).last(),
  ),
  windowOf(
    "End a connection",
    "/postgres/activity",
    (page) => button(page, /^End connection/),
    async (page, box) => {
      await page.route("**/api/v1/postgres/activity/end", (route) => route.fulfill(notNow));
      await button(box, "End connection").click();
      await expect(box.getByRole("alert")).toBeVisible();
    },
  ),
  windowOf(
    "Install an extension",
    "/postgres/extensions",
    (page) => button(page, "Install PostGIS"),
    async (page, box) => {
      await page.route("**/api/v1/server/care/*", (route) => (route.request().method() === "POST" ? route.fulfill(wrongPassword) : route.fallback()));
      await refusedIn("Install")(page, box);
    },
  ),
  windowOf(
    "Update an extension in a hundred databases",
    "/postgres/extensions",
    (page) => button(page, /^Update in all databases/),
    undefined,
    (page) => mockExtensions(page, lateInAll),
  ),
  windowOf(
    "Access from other computers",
    "/settings",
    (page) => button(page, "Change"),
    async (page, box) => {
      await page.route("**/api/v1/postgres/access", (route) => (route.request().method() === "GET" ? route.fallback() : route.fulfill(wrongPassword)));
      await refusedIn("Change access")(page, box);
    },
  ),
  windowOf("Close access", "/settings", (page) => button(page, "Close access")),

  // Redis.
  windowOf("New Redis user", "/redis", (page) => button(page, /^(New|Create)/)),
  windowIn(
    "the permissions of a Redis user",
    openUser,
    (page) => button(page, "Edit permissions"),
    async (_, box) => {
      await box.getByRole("radio", { name: /^Custom/ }).check();
      await box.locator('[aria-expanded="false"]').first().click();
    },
  ),
  windowIn("Rotate the password of a Redis user", openUser, (page) => button(userDetails(page), "Rotate")),
  windowIn("Delete a Redis user", openUser, (page) => button(userDetails(page), /^Delete( user)?$/)),
  windowIn("Delete the keys of a Redis user", openUser, (page) => button(userDetails(page), "Delete keys")),
  windowIn(
    "the expiry of a key",
    (page) => openKey(page, "bookshop:rates:eur"),
    (page) => button(page, /expiry/i),
  ),
  windowIn(
    "Delete a key",
    (page) => openKey(page, "bookshop:rates:eur"),
    (page) => button(page, "Delete key"),
  ),
  windowIn(
    "a field",
    (page) => openKey(page, "bookshop:rates:eur"),
    (page) => button(page, /^Open usd/),
  ),
  windowIn(
    "a new field",
    (page) => openKey(page, "bookshop:rates:eur"),
    (page) => button(page, /^Add/),
  ),
  windowIn(
    "Delete keys",
    async (page) => {
      await openPage(page, "/redis/keys");
      await page.locator("main tbody input[type=checkbox]").first().check();
    },
    (page) => button(page, /^Delete/).last(),
  ),

  // The server.
  windowOf(
    "Free up space",
    "/stats",
    (page) => button(page, "Free up space"),
    refusedIn("Free up"),
    async (page) => {
      (await mockCare(page)).refuse = wrongPassword;
    },
  ),
  windowOf(
    "Upgrade Redgres",
    "/updates",
    (page) => button(page, "Upgrade to 1.5.0"),
    undefined,
    (page) => mockCare(page, { ...waitingState, release: severalReleases }),
  ),
  windowOf(
    "Install updates",
    "/updates",
    (page) => button(page, /^Install/),
    undefined,
    (page) => mockCare(page),
  ),
  windowOf(
    "Clean up",
    "/updates",
    (page) => button(page, /^(Clean|Free) up/),
    undefined,
    (page) => mockCare(page),
  ),
  windowOf(
    "Restart",
    "/updates",
    (page) => button(page, /^Restart/),
    undefined,
    (page) => mockCare(page),
  ),

  // Backups.
  windowIn(
    "Restore",
    openBackups,
    (page) => button(page, /^Restore from the backup of/),
    async (_, box) => {
      await box.getByLabel("What", { exact: true }).selectOption("database storefront");
      await box.getByLabel("Your Redgres password").fill(password);
    },
  ),
  windowIn("Download a backup", openBackups, (page) => button(page, /^Download the backup of/)),
  windowIn("Upload a backup", openBackups, (page) => button(page, "Upload a backup")),
  windowIn("Automatic backups", openBackups, (page) => button(page, "Change automatic backups")),
  windowIn(
    "Undo a restore",
    (page) => openBackups(page, everythingKept),
    (page) => button(page, "Undo the restore of storefront"),
  ),
  windowIn(
    "Delete a kept database",
    (page) => openBackups(page, everythingKept),
    (page) => button(page, `Delete ${keptDatabase.name}`),
  ),
  windowIn(
    "a copy that takes the place of its database",
    (page) => openBackups(page, everythingKept),
    (page) => button(page, `Put it in place: ${keptCopy.name}`),
  ),
  windowIn("Delete a backup", openBackups, (page) => button(page, /^Delete the backup of/)),
  windowIn(
    "the first step to copies",
    (page) => openBackups(page, { copies: noCopies }),
    (page) => button(copiesCard(page), "Set up"),
  ),
  windowIn(
    "the place of the copies, whose key has changed",
    async (page) => {
      const mock = await openBackups(page, { copies: copiesToServer });
      mock.answer = (path) =>
        path === "/copies/key"
          ? { json: { key: publicKey } }
          : {
              status: 409,
              json: {
                error: { code: "conflict", message: "", fields: { place: "host_key_changed", host_key: hostKey.line, fingerprint: hostKey.fingerprint } },
              },
            };
    },
    (page) => button(copiesCard(page), "Change the place"),
    async (_, box) => {
      await expect(box.getByText(publicKey)).toBeVisible();
      await box.getByLabel("Your Redgres password").fill(password);
      await button(box, "Save").click();
      await expect(box).toContainText(hostKey.fingerprint);
    },
  ),
  windowIn(
    "how the copies are kept",
    (page) => openBackups(page, { copies: copiesToStorage }),
    (page) => button(copiesCard(page), "Change how they are kept"),
  ),
  windowIn(
    "no more copies",
    (page) => openBackups(page, { copies: copiesToStorage }),
    (page) => button(copiesCard(page), "Turn off"),
  ),

  // The domain, keys, settings and the terminal.
  windowOf("Disconnect the domain", "/domain", (page) => button(page, "Disconnect domain")),
  windowOf(
    "Replace the token",
    "/domain",
    (page) => button(page, "Replace the token"),
    undefined,
    (page) => mockDomain(page, { ...calmHealth, token: { state: "refused" } }),
  ),
  windowOf(
    "Close the setup address",
    "/domain",
    (page) => button(page, "Close it now"),
    undefined,
    (page) => mockDomain(page, calmHealth, { ...finishedDomain, bootstrap_still_open: true }),
  ),
  windowOf("New key", "/api-keys", (page) => button(page, "New key")),
  windowOf("Delete a key for the API", "/api-keys", (page) => button(page, /^Delete /)),
  windowOf(
    "Allow a change",
    "/settings",
    (page) => page.getByRole("switch", { checked: false }),
    undefined,
    (page) =>
      page.route("**/api/v1/settings/changes", (route) =>
        route.fulfill({
          json: { switches: ["postgres_row_edit", "postgres_drop", "redis_key_delete"].map((name) => ({ name, allowed: false, set_by: "console" })) },
        }),
      ),
  ),
  {
    name: "fewer logs",
    open: async (page) => {
      await openPage(page, "/settings");
      const choice = page.getByRole("combobox", { name: "Server logs" });
      await choice.focus();
      await choice.selectOption("256");
      await expect(dialog(page)).toBeVisible();
      return choice;
    },
  },
  windowOf("a new way for messages", "/settings", (page) => button(page, "Add a way")),
  windowIn("a way for messages", openAlerts, (page) => button(alertsPart(page), "Change")),
  windowIn("a way that goes", openAlerts, (page) => button(alertsPart(page), "Remove")),
  windowIn("the watch service", openAlerts, (page) => button(alertsPart(page), "Set up")),
  windowIn("sign-ins from a new address", openAlerts, (page) => page.getByRole("switch", { name: "Sign-ins from a new address" })),
  windowIn("the name of the server", openAlerts, (page) => button(alertsPart(page), "Change").last()),
  windowOf(
    "Turn on the second step",
    "/settings",
    (page) => button(page.getByRole("region", { name: "Your sign-in" }), "Turn on"),
    undefined,
    (page) => page.route("**/api/v1/auth/two-step", (route) => route.fulfill({ json: { on: false, since: null, recovery_codes_left: 0 } })),
  ),
  {
    name: "the second step, the picture and then the codes",
    open: async (page) => {
      const secret = "JBSWY3DPEHPK3PXPJBSWY3DPEHPK3PXP";
      await page.route("**/api/v1/auth/two-step", (route) => route.fulfill({ json: { on: false, since: null, recovery_codes_left: 0 } }));
      await page.route("**/api/v1/auth/two-step/start", (route) =>
        route.fulfill({ json: { key: secret, address: `otpauth://totp/Redgres:owner?secret=${secret}`, qr } }),
      );
      await openPage(page, "/settings");
      await button(page.getByRole("region", { name: "Your sign-in" }), "Turn on").click();
      await dialog(page).getByLabel("Your Redgres password").fill(password);
      await page.keyboard.press("Enter");
      await expect(page.getByRole("img", { name: "QR code with the key for your app" })).toBeVisible();
    },
  },
  windowOf(
    "new recovery codes",
    "/settings",
    (page) => button(page.getByRole("region", { name: "Your sign-in" }), /codes/),
    async (page, box) => {
      await page.route("**/api/v1/auth/two-step/recovery-codes", (route) =>
        route.fulfill({ json: { recovery_codes: Array.from({ length: 10 }, (_, index) => `k7qd-3fzm-t9xw-${1000 + index}`) } }),
      );
      await box.getByLabel("Your Redgres password").fill(password);
      await box.getByLabel("Code from your app").fill("123456");
      await button(box, "Make new codes").click();
      await expect(dialog(page).getByRole("listitem")).toHaveCount(10);
    },
  ),
  windowOf("Turn off the second step", "/settings", (page) => button(page.getByRole("region", { name: "Your sign-in" }), "Turn off")),
  {
    name: "many lines for the shell",
    shell: true,
    open: async (page) => {
      await openTerminal(page);
      await page.locator(".xterm-helper-textarea").evaluate((area) => {
        const clipboardData = new DataTransfer();
        clipboardData.setData("text/plain", "cd /srv/bookshop\ntar czf /root/files.tar.gz uploads\nls -l /root/files.tar.gz\n");
        area.dispatchEvent(new ClipboardEvent("paste", { clipboardData, bubbles: true, cancelable: true }));
      });
      await expect(page.getByRole("dialog", { name: "Paste 3 lines?" })).toBeVisible();
    },
  },
  {
    name: "End the shell",
    shell: true,
    open: async (page) => {
      await openTerminal(page);
      await page.route("**/api/v1/terminal", (route) =>
        route.fulfill({
          json: {
            terminal: {
              state: "ready",
              user: "root",
              host: "db-1",
              wait_seconds: 0,
              session: { started_at: "2026-12-30T10:36:08Z", attached: true, busy: true },
            },
          },
        }),
      );
      const control = await press(button(page, "End"));
      await expect(dialog(page)).toBeVisible();
      return control;
    },
  },
];
