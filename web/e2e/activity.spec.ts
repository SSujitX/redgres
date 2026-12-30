import type { Locator, Page } from "@playwright/test";
import {
  calmActivity,
  crowdedActivity,
  largeTables,
  mockActivity,
  noneLeft,
  noRoomForLocks,
  refused,
  session,
  slowQueries,
  stuckActivity,
  type ActivityAnswers,
} from "./activity-data";
import { CSRF_CANARY, expect, test } from "./e2e-fixtures";

const sizes = [
  { width: 360, height: 800 },
  { width: 640, height: 400 },
  { width: 768, height: 1024 },
  { width: 1280, height: 800 },
  { width: 1600, height: 1000 },
];
const pageWidth = (page: Page) => page.evaluate(() => document.documentElement.scrollWidth);
const part = (page: Page, name: string) => page.getByRole("region", { name });
const row = (page: Page, pid: number): Locator =>
  page
    .locator(".activity-row")
    .filter({ hasText: `process ${pid}` })
    .filter({ hasNotText: `Waits for process ${pid}` });

async function open(page: Page, answers: ActivityAnswers = {}) {
  await mockActivity(page, answers);
  await page.goto("/postgres/activity");
  await expect(page.getByRole("heading", { level: 1, name: "Activity" })).toBeVisible();
  return answers;
}

test("shows who keeps others waiting first, and everything fits on every screen", async ({ shellPage: page }) => {
  await open(page, { now: stuckActivity });
  for (const size of sizes) {
    await page.setViewportSize(size);
    await expect(page.locator(".activity-row")).toHaveCount(8);
    await expect(page.locator(".activity-row h3").first()).toHaveText("Keeps 3 others waiting");
    await expect(page.locator(".activity-row h3").nth(1)).toHaveText("Waits for process 4242 of shop_app, and keeps 1 other waiting");
    await expect(part(page, "Largest tables").getByRole("row")).toHaveCount(11);
    expect(await pageWidth(page), `${size.width}`).toBeLessThanOrEqual(size.width);
    for (const area of [".activity-row", ".activity-table", ".activity-head"]) {
      const inside = await page
        .locator(area)
        .evaluateAll((all) =>
          all.every((one) =>
            [one, ...one.querySelectorAll("*")].every((inner) => inner.getBoundingClientRect().right <= document.documentElement.clientWidth + 1),
          ),
        );
      expect(inside, `${area} at ${size.width}`).toBe(true);
    }
  }
  await expect(page.getByText("Almost all connections are in use.")).toBeVisible();
  await expect(page.getByText("1 connection keeps 3 others waiting.")).toBeVisible();
});

test("ends the connection that is to blame after a question, and tells what became of it", async ({ shellPage: page }) => {
  const answers = await open(page, { now: stuckActivity });
  const sent: unknown[] = [];
  await page.route("**/api/v1/postgres/activity/end", async (route) => {
    sent.push({ body: route.request().postDataJSON(), csrf: route.request().headers()["x-csrf-token"] });
    answers.now = { ...calmActivity, sessions: stuckActivity.sessions.filter(({ pid }) => pid > 4400 || pid === 3977) };
    await route.fulfill({ json: { stopped: true, request_id: "b".repeat(32) } });
  });
  // A connection that somebody left open has no query to cancel, and those of others have no button.
  await expect(row(page, 4242).getByRole("button")).toHaveText(["End connection"]);
  await expect(row(page, 4401).getByRole("button")).toHaveText(["Cancel query", "End connection"]);
  await expect(row(page, 4402).getByRole("button")).toHaveCount(0);
  await expect(row(page, 4402)).toContainText("PostgreSQL tidies up");

  await row(page, 4242)
    .getByRole("button", { name: /^End connection/ })
    .click();
  const dialog = page.getByRole("dialog", { name: "End this connection?" });
  await expect(dialog).toContainText("What it has changed and not saved yet is undone.");
  await expect(dialog).toContainText("12 minutes");
  await dialog.getByRole("button", { name: "Keep it running" }).click();
  await expect(dialog).toBeHidden();
  await expect(row(page, 4242).getByRole("button")).toBeFocused();
  expect(sent).toEqual([]);

  await page.keyboard.press("Enter");
  await dialog.getByRole("button", { name: "End connection" }).click();
  await expect(dialog).toBeHidden();
  await expect(part(page, "Right now").getByRole("status")).toHaveText("The connection of shop_app in shop has ended.");
  // The button that had the focus goes with its row. The heading has it then, and Tab goes on from there.
  await expect(page.getByRole("heading", { name: "Right now" })).toBeFocused();
  expect(sent).toEqual([{ body: { id: stuckActivity.sessions[0].id }, csrf: CSRF_CANARY }]);
  // The pointer is still where the button of the question was, over the list: so the row says it in its place first.
  await expect(row(page, 4242)).toContainText("Has ended");
  await page.mouse.move(5, 5);
  await expect(page.locator(".activity-row h3").first()).toHaveText("Transaction left open for 1 hour", { timeout: 10_000 });
});

test("a query that is over by itself is told, and a failure stays in the question", { tag: "@browsers" }, async ({ shellPage: page }) => {
  await page.setViewportSize({ width: 360, height: 780 });
  await open(page, {
    now: { ...calmActivity, sessions: [...Array.from({ length: 8 }, (_, index) => session({ pid: 100 + index, seconds: 60 - index })), session({ pid: 77 })] },
  });
  const answers = [
    { status: 503, json: refused("PostgreSQL is unavailable") },
    { status: 409, json: { error: { code: "conflict", message: "This has ended by itself in the meantime. Nothing was stopped." } } },
  ];
  await page.route("**/api/v1/postgres/activity/cancel", (route) => route.fulfill(answers.shift()!));
  await row(page, 77)
    .getByRole("button", { name: /^Cancel query/ })
    .click();
  const dialog = page.getByRole("dialog", { name: "Cancel this query?" });
  await dialog.getByRole("button", { name: "Cancel query" }).click();
  await expect(dialog.getByRole("alert")).toHaveText("PostgreSQL did not answer.");
  await dialog.getByRole("button", { name: "Cancel query" }).click();
  await expect(dialog).toBeHidden();
  // The row was far down. The words stand at the top of the list, and show there, not behind the bar of the page.
  const note = page.getByText("This has ended by itself in the meantime. Nothing was stopped.");
  await expect(note).toBeInViewport({ ratio: 1 });
  const seen = await note.evaluate((one) => {
    const { left, top, height } = one.getBoundingClientRect();
    return one.contains(document.elementFromPoint(left + 4, top + height / 2));
  });
  expect(seen).toBe(true);
});

test("rows keep their place under the pointer, and what is over says so", async ({ shellPage: page }) => {
  await page.setViewportSize({ width: 1280, height: 1000 });
  const one = session({ pid: 1, seconds: 30 });
  const two = session({ pid: 2, seconds: 20 });
  const answers = await open(page, { now: { ...calmActivity, sessions: [one, two] } });
  const button = row(page, 2).getByRole("button", { name: /^Cancel query/ });
  await button.hover();
  const before = await button.boundingBox();
  answers.now = { ...calmActivity, at: "2026-12-28T10:30:14Z", sessions: [session({ pid: 3, seconds: 90, blocks: true }), { ...two, seconds: 23 }] };
  await expect(page.locator(".activity-row h3")).toHaveText(["Has ended", "Has been running for 23 seconds", "Keeps others waiting"], { timeout: 8_000 });
  expect(await button.boundingBox()).toEqual(before);
  // Away from the list, it is put in order again.
  await page.mouse.move(5, 5);
  await expect(page.locator(".activity-row h3")).toHaveText(["Keeps others waiting", "Has been running for 23 seconds"], { timeout: 8_000 });
});

test("a job that keeps others waiting and works all the time stays one row, and can be ended", async ({ shellPage: page }) => {
  await page.setViewportSize({ width: 1280, height: 900 });
  let look = 0;
  const id = () => `900-1766900000000000-1766900000000001-${1766900000000001 + look}`;
  await open(page, {
    get now() {
      look += 1;
      const job = session({
        pid: 900,
        state: look % 2 ? "open" : "running",
        seconds: 0,
        transaction_seconds: 7_300 + look * 3,
        blocks: true,
        query: "UPDATE products SET stock = $1 WHERE id = $2",
      });
      return { ...calmActivity, sessions: [{ ...job, id: id() }, session({ pid: 901, seconds: 60 + look * 3, waits: "lock", blocked_by: [900] })] };
    },
  });
  const sent: unknown[] = [];
  await page.route("**/api/v1/postgres/activity/end", async (route) => {
    sent.push(route.request().postDataJSON());
    await route.fulfill({ json: { stopped: true, request_id: "b".repeat(32) } });
  });
  const button = row(page, 900).getByRole("button");
  await button.hover();
  const before = await button.boundingBox();
  const seen = look;
  await expect.poll(() => look, { timeout: 15_000 }).toBeGreaterThan(seen + 2);
  await expect(page.locator(".activity-row h3")).toHaveText(["Keeps 1 other waiting", "Waits for process 900 of shop_app"]);
  await expect(row(page, 900)).toContainText("Its transaction has been open for 2 hours, and it goes on working.");
  expect(await button.boundingBox()).toEqual(before);
  await button.click();
  await expect(page.getByRole("dialog")).toContainText("Transaction open for2 hours");
  const shown = [id()];
  await page.getByRole("dialog").getByRole("button", { name: "End connection" }).click();
  await expect(page.getByRole("dialog")).toBeHidden();
  expect(sent).toHaveLength(1);
  expect(
    String((sent[0] as { id: string }).id)
      .split("-")
      .slice(0, 3),
  ).toEqual(shown[0].split("-").slice(0, 3));
});

test("whoever is to blame shows below a long list that may not move", async ({ shellPage: page }) => {
  await page.setViewportSize({ width: 1280, height: 900 });
  const many = Array.from({ length: 30 }, (_, index) => session({ pid: 100 + index, seconds: 60 - index }));
  const answers = await open(page, { now: { ...calmActivity, sessions: many } });
  await expect(page.locator(".activity-row")).toHaveCount(12);
  await row(page, 102)
    .getByRole("button", { name: /^End connection/ })
    .focus();
  answers.now = {
    ...calmActivity,
    sessions: [session({ pid: 77, state: "open", seconds: 100, blocks: true }), ...many.map((one) => ({ ...one, waits: "lock" as const, blocked_by: [77] }))],
  };
  await expect(page.locator(".page-header")).toContainText("1 connection keeps 30 others waiting.", { timeout: 8_000 });
  await expect(page.locator(".activity-row")).toHaveCount(13);
  await expect(page.locator(".activity-row").last()).toContainText("Keeps 30 others waiting");
  await expect(page.locator(".activity-row").nth(2)).toContainText("process 102");
});

test("stays useful when PostgreSQL has no connection left or is away", async ({ shellPage: page }) => {
  const answers = await open(page, { status: 503, now: noneLeft });
  await expect(page.getByRole("alert")).toHaveText("All connections of PostgreSQL are in use, so Redgres gets none either. It keeps trying. What to do");
  await expect(page.getByRole("region")).toHaveCount(0);
  answers.status = 200;
  answers.now = stuckActivity;
  await expect(page.locator(".activity-row")).toHaveCount(8, { timeout: 10_000 });
  await expect(page.getByRole("alert")).toHaveCount(0);
  answers.status = 503;
  answers.now = refused("PostgreSQL is unavailable");
  await expect(page.getByRole("alert")).toHaveText("PostgreSQL did not answer, so there is nothing new to show.", { timeout: 10_000 });
  await expect(page.locator(".activity-row")).toHaveCount(8);
  await expect(page.getByText("What you see is from 10:30:10 UTC.")).toBeVisible();
});

test("shows who fills the room for the locks of all databases, and leads to what helps", async ({ shellPage: page }) => {
  const answers = await open(page, { now: crowdedActivity });
  const rows = page.locator(".activity-row");
  for (const size of sizes) {
    await page.setViewportSize(size);
    await expect(rows).toHaveCount(3);
    await expect(rows.locator("h3")).toHaveText(["Holds 14,876 locks", "Holds 9,214 locks", "Has been running for 6 seconds"]);
    expect(await pageWidth(page), `${size.width}`).toBeLessThanOrEqual(size.width);
  }
  await expect(page.getByText("2 connections hold many locks.")).toBeVisible();
  await expect(page.getByText("The room for locks is 96% used.")).toBeVisible();
  // It holds its locks without a query and without a transaction, so there is nothing to cancel.
  await expect(row(page, 5120).getByRole("button")).toHaveText(["End connection"]);

  answers.status = 503;
  answers.now = noRoomForLocks;
  const refusal = page.getByRole("alert");
  await expect(refusal).toContainText("no room for locks left", { timeout: 10_000 });
  await refusal.getByRole("button", { name: "What to do" }).click();
  await expect(page).toHaveURL(/\/docs$/);
  await expect(page.getByRole("heading", { name: "The room for locks is used up" })).toBeInViewport();
});

test("leads to the page Extensions while PostgreSQL does not count its queries", async ({ shellPage: page }) => {
  await open(page, { queries: { state: "off", since: null, sees_all: true, queries: [] } });
  await expect(page.getByText("No query runs for longer than a second, and nothing waits.")).toBeVisible();
  await part(page, "Queries that took the most time").getByRole("button", { name: "Extensions" }).click();
  await expect(page).toHaveURL(/\/postgres\/extensions$/);
});

test("shows ten of the queries and tables until asked for all, and leads to the database", async ({ shellPage: page }) => {
  await open(page, {});
  const queries = part(page, "Queries that took the most time");
  await expect(queries.locator("tbody tr")).toHaveCount(10);
  await queries.getByRole("button", { name: `Show all ${slowQueries.queries.length}` }).click();
  await expect(queries.locator("tbody tr")).toHaveCount(slowQueries.queries.length);
  const tables = part(page, "Largest tables");
  await expect(tables.locator("tbody tr")).toHaveCount(10);
  await expect(tables).toContainText("91.2M deleted rows still take room.");
  await expect(tables.getByRole("button", { name: `Show all ${largeTables.tables.length}` })).toBeVisible();
  await tables.getByRole("button", { name: "analytics" }).click();
  await expect(page).toHaveURL(/\/postgres$/);
});
