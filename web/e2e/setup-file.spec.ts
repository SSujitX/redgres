import type { Page } from "@playwright/test";
import { expect, test } from "./e2e-fixtures";
import { backupFile, databases, newServer, noBackups, noRoom, openRestore, token, underWay } from "./new-server";

const name = "redgres-db1-2026-12-25.age";
const wide = (page: Page) => page.evaluate(() => document.documentElement.scrollWidth - window.innerWidth);
const whole = { name, size: 4_096, received: 4_096 };

/** Opens the chooser of the page and takes the file. */
async function choose(page: Page, button = "Choose file", file = backupFile()) {
  const chooser = page.waitForEvent("filechooser");
  await page.getByRole("button", { name: button }).click();
  await (await chooser).setFiles(file);
}

test("everything of the old server comes back with a file and no password on the page", async ({ page }) => {
  const server = await newServer(page);
  const sent: string[] = [];
  page.on("request", (request) => sent.push(request.url()));
  await openRestore(page);
  await choose(page);
  await expect(page.getByText("Waiting for the password.")).toBeVisible();
  expect(server.pieces).toEqual([0, 1_024, 2_048, 3_072]);
  await expect(page.locator(".command-line")).toHaveText("sudo /opt/redgres/current/redgres restore");
  await expect(page.locator("input:not([type=file])")).toHaveCount(0);

  // Root has typed it.
  server.restore = { state: "restoring", step: "databases", done: 5, total: 12 };
  await expect(page.getByText("Restoring the databases, 5 of 12.")).toBeVisible();
  // The service starts again, and everything on the page stays as it is.
  server.away = true;
  await page.waitForTimeout(5_000);
  await expect(page.getByText("Restoring the databases, 5 of 12.")).toBeVisible();
  await expect(page.getByText(/It starts again during a restore, so this page keeps asking/)).toBeVisible();
  await expect(page.getByRole("alert")).toHaveCount(0);
  server.away = false;
  server.restore = { state: "done", account: true, databases: databases.map((one) => ({ name: one, failed: "", detail: "", new_password: false })) };
  await expect(page.getByText(/Everything is back/)).toBeVisible();

  // A reload still knows that nothing is left to do here.
  await page.reload();
  await expect(page.getByRole("heading", { name: "The restore is over" })).toBeVisible();
  await expect(page.locator(".command-line")).toHaveCount(0);
  await page.getByRole("link", { name: "Sign in" }).click();
  await expect(page.getByRole("heading", { name: "Sign in" })).toBeVisible();
  expect(new URL(page.url()).pathname).toBe("/");
  // Neither the link nor the key of the file was ever in an address.
  expect(sent.filter((url) => url.includes(token) || url.includes(server.key))).toEqual([]);
});

test("after a reload in the middle the same link and the same file go on", async ({ page }) => {
  const server = await newServer(page);
  // The second piece never arrives.
  await page.route("**/api/v1/setup/file?offset=1024", () => {});
  await openRestore(page);
  await choose(page);
  await expect.poll(() => server.file?.received).toBe(1_024);
  await expect(page.getByText("Keep this page open.")).toBeVisible();
  const kept = await page.evaluate(() => JSON.stringify([{ ...localStorage }, { ...sessionStorage }, history.state, document.cookie]));
  expect(kept).not.toContain(token);
  expect(kept).not.toContain(server.key);

  // The browser asks first, because the sending ends.
  page.on("dialog", (dialog) => void dialog.accept());
  await page.reload();
  await expect(page.getByRole("heading", { name: "This page has forgotten your link" })).toBeVisible();
  await expect(page.locator(".command-line")).toHaveText("sudo /opt/redgres/current/redgres setup-link");
  await page.unroute("**/api/v1/setup/file?offset=1024");

  await page.goto("about:blank");
  await openRestore(page);
  await expect(page.getByText(`1.0 of 4.0\u00a0KB of ${name} are here. Choose the same file again, and it goes on where it stopped.`)).toBeVisible();
  // The same backup from a second download is another file.
  await choose(page, "Choose file", backupFile(name, 4_096, "b"));
  const question = page.getByRole("dialog", { name: "Send the other file?" });
  await expect(question).toContainText(`The server has a part of ${name}. This one has the same name, but it is another file. It takes its place.`);
  await question.getByRole("button", { name: "Cancel" }).click();
  await choose(page);
  await expect(page.getByText("Waiting for the password.")).toBeVisible();
  expect(server.pieces).toEqual([0, 1_024, 2_048, 3_072]);

  // Now all of it is there, and a reload loses only the view.
  await page.reload();
  await expect(page.getByRole("heading", { name: "The file is on the server" })).toBeVisible();
  await expect(page.locator(".command-line")).toHaveText("sudo /opt/redgres/current/redgres restore");
});

test("another file takes the place of one that is there only after a yes", async ({ page }) => {
  const server = await newServer(page);
  await openRestore(page);
  await choose(page);
  await expect(page.getByText("Waiting for the password.")).toBeVisible();
  await choose(page, "Choose another file", backupFile("other.age"));
  const question = page.getByRole("dialog", { name: "Send the other file?" });
  await expect(question).toContainText(`The server has ${name}. The other file takes its place.`);
  expect(server.begun).toHaveLength(2);

  // The server has no room for it, and still has the first one.
  server.refusal = noRoom;
  await question.getByRole("button", { name: "Send the other file" }).click();
  await expect(page.getByRole("alert")).toHaveText("The other file needs 9\u00a0GB on the server, and 4\u00a0GB are free.");
  await expect(page.getByText("Waiting for the password.")).toBeVisible();

  server.refusal = null;
  await choose(page, "Choose another file", backupFile("other.age"));
  await question.getByRole("button", { name: "Send the other file" }).click();
  await expect.poll(() => server.file).toMatchObject({ name: "other.age", size: 4_096, received: 4_096 });
  await expect(page.getByRole("alert")).toHaveCount(0);
});

test("a line that breaks is told, and the sending goes on by itself", async ({ page }) => {
  const server = await newServer(page);
  await openRestore(page);
  const chooser = page.waitForEvent("filechooser");
  await page.getByRole("button", { name: "Choose file" }).click();
  await page.route("**/api/v1/setup/file?**", (route) => route.abort("connectionreset"));
  await (await chooser).setFiles(backupFile());
  await expect(page.getByText("The connection was lost. This goes on by itself when it is back.")).toBeVisible();
  await page.unroute("**/api/v1/setup/file?**");
  await expect(page.getByText("Waiting for the password.")).toBeVisible();
  expect(server.pieces).toEqual([0, 1_024, 2_048, 3_072]);
});

test("the way of the file works with the keyboard alone", { tag: "@browsers" }, async ({ page }) => {
  await newServer(page);
  await page.goto(`/setup#${token}`);
  await expect(page.getByLabel("Password", { exact: true })).toBeFocused();
  for (const next of ["Show password", "Create account", "Restore from a backup file"]) {
    await page.keyboard.press("Tab");
    await expect(page.getByRole("button", { name: next })).toBeFocused();
  }
  await page.keyboard.press("Enter");
  await expect(page.getByRole("heading", { name: "Restore your server" })).toBeFocused();
  await expect(page.getByRole("button", { name: "Choose file" })).toBeVisible();
  // Waited for before the button is reached: a key is faster than the browser learns of it.
  const chooser = page.waitForEvent("filechooser");
  await page.keyboard.press("Tab");
  await expect(page.getByRole("button", { name: "Choose file" })).toBeFocused();
  await page.keyboard.press("Enter");
  await (await chooser).setFiles(backupFile());

  // The button is gone. The focus is at the step that comes, and not at the top of the page.
  const step = page.getByRole("region", { name: "Restore it on the server" });
  await expect(page.getByText("Waiting for the password.")).toBeVisible();
  await expect(page.locator(".step:focus, .step :focus")).toHaveCount(1);
  await expect(async () => {
    await page.keyboard.press("Tab");
    await expect(step.getByRole("button", { name: "Copy the command for the server" })).toBeFocused({ timeout: 100 });
  }).toPass();

  await page.keyboard.press("Tab");
  await expect(page.getByRole("button", { name: "Create a new account instead" })).toBeFocused();
  await page.keyboard.press("Enter");
  const question = page.getByRole("dialog", { name: "Create a new account instead?" });
  await expect(question).toBeVisible();
  await page.keyboard.press("Escape");
  await expect(question).toHaveCount(0);
  await expect(page.getByRole("button", { name: "Create a new account instead" })).toBeFocused();
});

test("the steps stand on the lines of the form, in both themes, on every width and at 200% zoom", async ({ page }) => {
  const server = await newServer(page, { file: whole });
  const states = [
    { restore: null, sees: "Waiting for the password." },
    { restore: { state: "restoring", step: "databases", done: 5, total: 12 }, sees: "Restoring the databases, 5 of 12." },
    { restore: { state: "failed", failed: "interrupted" }, sees: "The restore stopped." },
    {
      restore: {
        state: "done",
        account: true,
        databases: databases.map((one) => ({ name: one, failed: { crm: "extension_missing", wiki: "outside" }[one] ?? "", detail: "", new_password: false })),
        parts: [{ name: "account", failed: "internal", detail: "" }],
        left_count: 3,
      },
      sees: "10 of 12 databases are back.",
    },
    {
      restore: { state: "done", account: false, databases: [], parts: [{ name: "account", failed: "not_started", detail: "" }] },
      sees: "This command makes a link for a new account.",
    },
  ] as const;
  for (const theme of ["light", "dark"] as const) {
    await page.emulateMedia({ colorScheme: theme });
    for (const { restore, sees } of states) {
      server.restore = restore as typeof server.restore;
      await page.setViewportSize({ width: 1280, height: 800 });
      await page.goto("about:blank");
      await page.goto(`/setup#${token}`);
      const field = await page.getByLabel("Username").boundingBox();
      await page.getByRole("button", { name: "Restore from a backup file" }).click();
      await expect(page.getByText(sees)).toBeVisible();
      const heading = await page.locator(".login-panel-heading").boundingBox();
      const mark = await page.locator(".step-node").first().boundingBox();
      expect([heading?.x, mark?.x], sees).toEqual([field?.x, field?.x]);
      for (const [width, height] of [
        [360, 800],
        [768, 1024],
        [1280, 800],
        [1600, 1000],
      ]) {
        await page.setViewportSize({ width, height });
        expect(await wide(page), `${sees} ${width}px`).toBeLessThanOrEqual(0);
      }
      await page.setViewportSize({ width: 1280, height: 800 });
      await page.evaluate(() => {
        document.documentElement.style.zoom = "2";
      });
      expect(await wide(page), `${sees} at 200%`).toBeLessThanOrEqual(0);
    }
  }
});

test("the heading stands still on every page of the link, and no button is offered that the server would refuse", async ({ page }) => {
  await page.emulateMedia({ reducedMotion: "reduce" });
  const server = await newServer(page);
  server.refusal = noBackups("off");
  let go = () => {};
  await page.route("**/api/v1/setup/file", async (route) => {
    await new Promise<void>((resolve) => (go = resolve));
    await route.fallback();
  });
  const heading = page.locator(".login-panel-heading");
  const button = page.getByRole("button", { name: "Restore from a backup file" });
  for (const [width, height] of [
    [360, 800],
    [640, 400],
    [768, 1024],
    [1280, 800],
    [1600, 1000],
  ]) {
    await page.setViewportSize({ width, height });
    await page.goto("about:blank");
    await page.goto(`/setup#${token}`);
    await expect(button).toBeVisible();
    const y = (await heading.boundingBox())!.y;
    // The wordmark is as large as on every other width.
    expect((await page.locator(".brand-logo-login .brand-logo-image:visible").boundingBox())!.width, `${width}`).toBe(132);
    await button.focus();
    await page.keyboard.press("Enter");
    await expect(page.getByRole("region", { name: "Upload your backup" })).toBeVisible();
    await expect(page.getByRole("button", { name: "Choose file" })).toHaveCount(0);
    const top = () => heading.evaluate((node) => node.getBoundingClientRect().top + window.scrollY);
    expect(await top(), `steps at ${width}`).toBeCloseTo(y, 0);
    go();
    await expect(page.getByText("Backups are not set up on this server, so it cannot open a backup file.")).toBeVisible();
    expect(await top(), `refused at ${width}`).toBeCloseTo(y, 0);
  }
});

test("a server without room says how much is missing, and one that is being restored how to look at it", async ({ page }) => {
  const server = await newServer(page);
  await openRestore(page);
  await expect(page.getByRole("button", { name: "Choose file" })).toBeVisible();
  server.refusal = noRoom;
  await choose(page);
  await expect(page.getByRole("alert")).toHaveText("This file needs 9\u00a0GB on the server, and 4\u00a0GB are free.");

  server.refusal = underWay;
  await choose(page);
  await expect(page.getByRole("heading", { name: "A backup is being restored" })).toBeFocused();
  await expect(page.locator(".command-line")).toHaveText("sudo /opt/redgres/current/redgres restore");
});
