/** What needs the owner: the list on Overview, and the part of Settings that says where messages go. */
import type { Page } from "@playwright/test";
import { alertsNow, findings, life, mockAlerts, statusWith, ways } from "./alerts-data";
import { expect, test } from "./e2e-fixtures";

const sizes = [
  { width: 320, height: 700 },
  { width: 360, height: 800 },
  // A window of 1280 by 800 at 200%.
  { width: 640, height: 400 },
  { width: 768, height: 1024 },
  { width: 1280, height: 800 },
  { width: 1600, height: 1000 },
];

const ownerPassword = "a password only for the server";
const pageWidth = (page: Page) => page.evaluate(() => document.documentElement.scrollWidth);
const part = (page: Page) => page.getByRole("region", { name: "Alerts", exact: true });
const rowOf = (page: Page, name: string) =>
  part(page)
    .locator(".setting-row")
    .filter({ has: page.getByText(name, { exact: true }) });

test.beforeEach(async ({ page }) => {
  await page.clock.install({ time: new Date(alertsNow) });
});

test("Overview says first what needs the owner, and each line leads to the page that helps", async ({ shellPage: page }) => {
  await page.route(/\/api\/v1\/status(\?.*)?$/, (route) => route.fulfill({ json: statusWith(findings, { tool_links: "set_up" }) }));
  await page.goto("/");
  const list = page.getByRole("region", { name: "Needs a look" });
  await expect(list.getByRole("listitem")).toHaveText([
    "Only 4% of the disk with the databases and the backups is free, 3.2\u00a0GB. PostgreSQL stops when its disk is full. For 40 minutes.Updates and clean-up",
    "The last backup has no good copy of 2 databases. For 9 hours.Backup and restore",
    "Somebody signed in to the console from 2001:db8:85a3:8d3:1319:8a2e:370:7348, which was not seen in the last 90 days. 1 hour ago.Settings",
  ]);
  // What only happened is no fault, so the mark does not count it.
  await expect(page.getByRole("button", { name: "Health: Needs a look (2). Open Overview" })).toBeVisible();
  await expect(page.getByLabel("Tool links: Set up")).toBeVisible();
  for (const size of sizes) {
    await page.setViewportSize(size);
    expect(await pageWidth(page), `${size.width}`).toBeLessThanOrEqual(size.width);
    // The sentence and the page that helps never stand on each other.
    const over = await list.locator("li").evaluateAll(
      (items) =>
        items.filter((item) => {
          const text = item.querySelector("p")!.getBoundingClientRect();
          const link = item.querySelector("button")!.getBoundingClientRect();
          return link.left < text.right && link.right > text.left && link.top < text.bottom && link.bottom > text.top;
        }).length,
    );
    expect(over, `${size.width}`).toBe(0);
  }
  await list.getByRole("button", { name: "Settings" }).click();
  await expect(page).toHaveURL(/\/settings$/);
  await expect(page.getByRole("heading", { level: 2, name: "Your sign-in" })).toBeFocused();
});

test("Overview has no list when all is well, and a green mark when something only happened", async ({ shellPage: page }) => {
  await expect(page.getByRole("region", { name: "Needs a look" })).toHaveCount(0);
  await page.route(/\/api\/v1\/status(\?.*)?$/, (route) => route.fulfill({ json: statusWith([findings[2]]) }));
  await page.goto("/");
  await expect(page.getByRole("region", { name: "Good to know" }).getByRole("listitem")).toHaveCount(1);
  await expect(page.getByRole("button", { name: "Health: Healthy. Open Overview" })).toBeVisible();
});

test("the marks of the levels have shapes of their own when the system draws the colours", async ({ shellPage: page }) => {
  await page.emulateMedia({ forcedColors: "active" });
  await page.route(/\/api\/v1\/status(\?.*)?$/, (route) => route.fulfill({ json: statusWith(findings) }));
  await page.goto("/");
  const marks = page.locator(".finding-mark");
  await expect(marks).toHaveCount(3);
  const shapes = await marks.evaluateAll((items) =>
    items.map((item) => {
      const { borderRadius, transform, backgroundColor, borderTopColor } = getComputedStyle(item);
      return [borderRadius, transform === "none" ? "straight" : "turned", backgroundColor === borderTopColor ? "full" : "open"].join(" ");
    }),
  );
  expect(new Set(shapes).size, shapes.join(", ")).toBe(3);
});

for (const theme of ["light", "dark"] as const) {
  test(`five ways fit beside their buttons and never scroll sideways, ${theme}`, async ({ shellPage: page }) => {
    await page.emulateMedia({ colorScheme: theme });
    await mockAlerts(page, { ways, life });
    for (const size of sizes) {
      const label = `${size.width}`;
      await page.setViewportSize(size);
      await page.goto("/settings");
      await expect(part(page).getByRole("group")).toHaveCount(ways.length + 1);
      expect(await pageWidth(page), label).toBeLessThanOrEqual(size.width);
      // Three buttons in one line, and each has one place in every row.
      for (const name of ["Test", "Change", "Remove"]) {
        const lefts = await part(page)
          .getByRole("group")
          .getByRole("button", { name, exact: true })
          .evaluateAll((items) => items.map((item) => Math.round(item.getBoundingClientRect().left)));
        expect(new Set(lefts.slice(0, ways.length)).size, `${name} at ${label}`).toBe(1);
      }
      const lines = await part(page)
        .getByRole("group")
        .evaluateAll((groups) => groups.map((group) => new Set([...group.children].map((item) => Math.round(item.getBoundingClientRect().top))).size));
      expect(new Set(lines), label).toEqual(new Set([1]));
    }
    await expect(part(page).getByRole("button", { name: "Add a way" })).toHaveAttribute("aria-disabled", "true");
  });
}

test("each kind has its fields in a dialog that fits, also on a phone", async ({ shellPage: page }) => {
  const mock = await mockAlerts(page);
  for (const size of sizes) {
    await page.setViewportSize(size);
    await page.goto("/settings");
    await part(page).getByRole("button", { name: "Add a way" }).click();
    const dialog = page.getByRole("dialog", { name: "Where Redgres writes to" });
    await expect(dialog.getByLabel("Way", { exact: true })).toBeFocused();
    // On a phone it slides in from below the edge.
    await dialog.evaluate((node) => Promise.all(node.getAnimations().map((animation) => animation.finished)));
    for (const [kind, field] of [
      ["E-mail", "Mail server"],
      ["Telegram", "Token of the bot"],
      ["Discord", "Address of the webhook"],
      ["Slack", "Address of the webhook"],
      ["ntfy", "Address of the topic"],
      ["Another web address", "Web address"],
    ]) {
      await dialog.getByLabel("Way", { exact: true }).selectOption(kind);
      await expect(dialog.getByLabel(field, { exact: true })).toBeVisible();
      const box = (await dialog.boundingBox())!;
      expect([box.x >= 0, box.x + box.width <= size.width, box.y >= 0, box.y + box.height <= size.height], `${kind} at ${size.width}`).toEqual([
        true,
        true,
        true,
        true,
      ]);
      const wide = await dialog.evaluate((node) =>
        [...node.querySelectorAll("*")]
          .filter(
            (item) =>
              item.scrollWidth > item.clientWidth + 1 &&
              getComputedStyle(item).overflowX !== "visible" &&
              item.clientWidth > 0 &&
              !(item instanceof HTMLInputElement),
          )
          .map((item) => item.className),
      );
      expect(wide, `${kind} at ${size.width}`).toEqual([]);
    }
    // The button can be reached with the keyboard alone.
    await page.keyboard.press("Escape");
    await expect(dialog).toHaveCount(0);
    await expect(part(page).getByRole("button", { name: "Add a way" })).toBeFocused();
  }
  expect(mock.sent).toEqual([]);
});

test("a mailbox is added with the keyboard, what is wrong stands at the field, and the row says how the test went", async ({ shellPage: page }) => {
  const mock = await mockAlerts(page);
  await page.goto("/settings");
  await part(page).getByRole("button", { name: "Add a way" }).press("Enter");
  const dialog = page.getByRole("dialog", { name: "Where Redgres writes to" });
  const save = dialog.getByRole("button", { name: "Save and send a test" });
  await dialog.getByLabel("Write to").fill("me@example.com");
  await dialog.getByLabel("Mail server").fill("smtp.example");
  await dialog.getByLabel("Username").fill("alerts@example.com");
  await expect(dialog.getByLabel("Sender")).toHaveValue("alerts@example.com");
  await dialog.getByLabel("Password of the mailbox").fill("abcd efgh ijkl");
  await expect(save).toBeDisabled();
  await dialog.getByLabel("Your Redgres password").fill(ownerPassword);

  mock.answer = () => ({ status: 400, json: { error: { code: "validation_error", message: "Check the marked field", fields: { host: "invalid" } } } });
  await page.keyboard.press("Enter");
  await expect(dialog.getByLabel("Mail server")).toBeFocused();
  await expect(dialog.getByText("Enter the name of a mail server, such as smtp.example.com.")).toBeVisible();
  await expect(dialog.getByLabel("Your Redgres password")).toHaveValue(ownerPassword);

  await dialog.getByLabel("Mail server").fill("smtp.example.com");
  const way = { ...ways[0], to: "me@example.com", last_at: null };
  mock.answer = (path) => {
    if (path.endsWith("/test")) {
      mock.body = { ...mock.body, ways: [{ ...way, failed_at: alertsNow, failed: "sign_in_refused" }] };
      return null;
    }
    mock.body = { ...mock.body, ways: [way] };
    return { status: 201, json: { ...mock.body, added: way.id } };
  };
  await dialog.getByLabel("Mail server").press("Enter");
  await expect(dialog).toHaveCount(0);
  const row = rowOf(page, "E-mail to me@example.com");
  await expect(row.getByRole("alert")).toHaveText("The mail server refused the user name or the password. Many mail services want an app password here.");

  // The owner puts it right, and tries again without a password.
  mock.answer = () => {
    mock.body = { ...mock.body, ways: [{ ...way, last_at: alertsNow, failed: "" }] };
    return null;
  };
  await row.getByRole("button", { name: "Test" }).click();
  await expect(row).toContainText("The test is sent. Look whether it has arrived.");
  await expect(row.getByRole("alert")).toHaveCount(0);

  expect(mock.sent.map(({ method, path }) => `${method} ${path}`)).toEqual([
    "POST /ways",
    "POST /ways",
    `POST /ways/${way.id}/test`,
    `POST /ways/${way.id}/test`,
  ]);
  expect(mock.sent[1].body).toEqual({
    kind: "email",
    host: "smtp.example.com",
    port: 587,
    user: "alerts@example.com",
    password: "abcd efgh ijkl",
    from: "alerts@example.com",
    to: "me@example.com",
    owner_password: ownerPassword,
  });
  // Nothing of it stays in the browser.
  const kept = await page.evaluate(() => JSON.stringify([{ ...localStorage }, { ...sessionStorage }, document.body.innerText]));
  expect(kept).not.toContain("abcd efgh ijkl");
  expect(kept).not.toContain(ownerPassword);
});

test("the last way is not removed without a word, and the list has the focus after it", async ({ shellPage: page }) => {
  const mock = await mockAlerts(page, { ways: [ways[1]] });
  await page.goto("/settings");
  await rowOf(page, "Telegram").getByRole("button", { name: "Remove" }).click();
  const dialog = page.getByRole("dialog");
  await expect(dialog).toContainText("nobody is told");
  await dialog.getByLabel("Your Redgres password").fill(ownerPassword);
  mock.answer = () => {
    mock.body = { ...mock.body, ways: [] };
    return null;
  };
  await page.keyboard.press("Enter");
  await expect(rowOf(page, "Telegram")).toHaveCount(0);
  await expect(part(page).locator(".setting-rows")).toBeFocused();
  expect(mock.sent).toEqual([{ method: "DELETE", path: `/ways/${ways[1].id}`, body: { owner_password: ownerPassword } }]);
});

test("a damaged file is said at the top of the part, and a link leads to the article", async ({ shellPage: page }) => {
  await mockAlerts(page, { unreadable: true });
  await page.goto("/settings");
  await expect(part(page).getByRole("alert")).toHaveText("The file with these settings is damaged, so nobody is told anything. Set them up again.");
  await part(page).getByRole("button", { name: "What it checks" }).click();
  await expect(page.getByRole("heading", { level: 1, name: "Be told when something is wrong" })).toBeVisible();
});
