import type { APIRequestContext, Page } from "@playwright/test";
import { test, expect } from "@playwright/test";

/**
 * The page API and MCP against a real server, with nothing mocked. It needs one with an
 * owner, so it runs only when these say where: docs/TESTING.md has the command.
 */
const server = process.env.REDGRES_SERVER_URL ?? "";
const password = process.env.REDGRES_SERVER_PASSWORD ?? "";
const username = process.env.REDGRES_SERVER_USER ?? "admin";

test.skip(server === "" || password === "", "needs REDGRES_SERVER_URL and REDGRES_SERVER_PASSWORD");
test.use({ baseURL: server });
// One owner has one session at a time.
test.describe.configure({ mode: "serial" });

async function signIn(page: Page, path: string) {
  await page.goto(path);
  await page.getByLabel("Username").fill(username);
  await page.getByLabel("Password", { exact: true }).fill(password);
  await page.getByRole("button", { name: "Sign in" }).click();
  await expect(page.getByRole("heading", { level: 1, name: "API and MCP" })).toBeVisible();
}

function callTool(request: APIRequestContext, key: string, name: string, args: object = {}) {
  return request.post(`${server}/mcp`, {
    headers: { Authorization: `Bearer ${key}`, Accept: "application/json, text/event-stream" },
    data: { jsonrpc: "2.0", id: 1, method: "tools/call", params: { name, arguments: args } },
  });
}

test("a key made in the page works over HTTP and MCP, shows its use, and stops when it is deleted", async ({ page, playwright }) => {
  // Without the cookie of the page, as a script has none.
  const request = await playwright.request.newContext();
  const name = `e2e ${Date.now()}`;
  await signIn(page, "/api-keys");
  await page.getByRole("button", { name: "New key" }).click();
  await page.getByLabel("Name", { exact: true }).fill(name);
  await page.getByLabel("Your Redgres password").fill(password);
  await page.getByRole("button", { name: "Make the key" }).click();
  const ticket = page.getByRole("alertdialog");
  const key = (await ticket.locator("dd").innerText()).trim();
  expect(key).toMatch(/^rgk_[A-Za-z0-9_-]{43}$/);
  await ticket.getByRole("button", { name: "I have copied it" }).click();
  expect(await page.content()).not.toContain(key);

  const row = page.getByRole("listitem").filter({ has: page.getByRole("heading", { name }) });
  await expect(row).toContainText("Never used");
  await expect(row).toContainText("Read PostgreSQL and Redis");

  const headers = { Authorization: `Bearer ${key}` };
  expect((await request.get(`${server}/api/v1/status`, { headers })).status()).toBe(200);
  const tool = await callTool(request, key, "redgres_status");
  expect(tool.status()).toBe(200);
  expect(await tool.text()).toContain("redgres_state");
  // It may only read, and nobody's key may manage keys.
  expect((await request.post(`${server}/api/v1/postgres/databases`, { headers, data: { name: "e2e_never" } })).status()).toBe(403);
  expect((await request.get(`${server}/api/v1/api-keys`, { headers })).status()).toBe(403);

  await page.getByRole("button", { name: "Refresh" }).click();
  await expect(row).not.toContainText("Never used");
  await expect(row).toContainText("UTC");

  await page.getByRole("link", { name: "Audit" }).click();
  await expect(page.getByText(`API key ${name}`).first()).toBeVisible();
  await page.goBack();

  await row.getByRole("button", { name: `Delete ${name}` }).click();
  await page.getByRole("button", { name: "Delete", exact: true }).click();
  await expect(row).toHaveCount(0);
  expect((await request.get(`${server}/api/v1/status`, { headers })).status()).toBe(401);
  expect((await callTool(request, key, "redgres_status")).status()).toBe(401);
  await request.dispose();
});

test("the reference has every call the server describes", async ({ page }) => {
  await signIn(page, "/api-keys/reference");
  const described = await page.evaluate(async () => {
    const answer = await fetch("/api/v1/openapi.json");
    const { paths } = (await answer.json()) as { paths: Record<string, Record<string, { summary: string }>> };
    return Object.entries(paths).flatMap(([path, item]) =>
      Object.entries(item).map(([method, operation]) => `${method.toUpperCase()} ${operation.summary} ${path}`),
    );
  });
  expect(described.length).toBeGreaterThan(60);
  const rows = page.locator(".operation-row");
  await expect(rows).toHaveCount(described.length);
  const shown = await rows.evaluateAll((items) =>
    items.map((item) => [...item.querySelectorAll(".operation-method, .operation-what")].map((part) => part.textContent).join(" ")),
  );
  expect(shown.sort()).toEqual(described.sort());

  for (const row of await rows.all()) {
    await row.click();
  }
  await expect(rows.and(page.locator('[aria-expanded="true"]'))).toHaveCount(described.length);
  const text = await page.locator(".reference-list").innerText();
  // Stored names and gaps in the description would show here.
  expect(text).not.toMatch(/undefined|\[object|change switch \w+_|any value/);
});
