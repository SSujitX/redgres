import type { Locator, Page } from "@playwright/test";
import type { Copies, SentCopy } from "../src/api/copies";
import { backups, backupsNow, copiesToServer, copiesToStorage, hostKey, longName, mockBackups, noCopies, publicKey, sentLastNight } from "./backups-data";
import { statusWith } from "./alerts-data";
import { expect, openSetupAddress, test } from "./e2e-fixtures";

const sizes = [
  { width: 360, height: 800 },
  // A window of 1280 by 800 at 200%.
  { width: 640, height: 400 },
  { width: 768, height: 1024 },
  { width: 1280, height: 800 },
  { width: 1600, height: 1000 },
];
const password = "a password only for the server";
const filePassword = "correct horse battery";

const card = (page: Page) => page.getByRole("region", { name: "Copies away from this server" });
const edges = (items: Locator, side: "left" | "right") =>
  items.evaluateAll((list, side) => [...new Set(list.map((item) => Math.round(item.getBoundingClientRect()[side] * 2) / 2))], side);
/** What stands out of its box or of the page. */
const cutOff = (box: Locator) =>
  box.evaluate((node) => {
    const right = Math.min(node.getBoundingClientRect().right, window.innerWidth) + 0.5;
    return [...node.querySelectorAll("p, dd, span, button, code, label, input, select")]
      .filter((one) => one.getBoundingClientRect().right > right)
      .map((one) => one.outerHTML.slice(0, 120));
  });

const running: SentCopy = {
  ...sentLastNight,
  backup_id: backups[0].id,
  backup_at: backups[0].made_at,
  running: true,
  started_at: "2026-12-25T14:09:20Z",
  ended_at: null,
  sent: 0.4 * 2 ** 30,
};
const failed: SentCopy = { ...running, running: false, ended_at: "2026-12-25T14:10:01Z", failed: "no_connection", again: "2026-12-25T14:15:01Z" };
const states: Record<string, Copies> = {
  off: noCopies,
  "to a storage": copiesToStorage,
  "to a server, under way": { ...copiesToServer, last: running },
  failed: { ...copiesToStorage, last: failed, not_deleted: "delete_refused" },
  "failed from the first one on": { ...copiesToServer, last: { ...failed, failed: "host_key_changed", again: null }, good: null },
  "none yet": { ...copiesToStorage, last: null, good: null },
  "without the helper": { ...copiesToStorage, available: false },
  "never installed": { ...noCopies, available: false },
  "with the longest names": {
    ...copiesToStorage,
    place: {
      ...copiesToStorage.place!,
      address: `${"a-long-name-of-a-storage-".repeat(2)}1.objects.example.com:9443`,
      bucket: longName.slice(0, 63).replaceAll(/[^a-z0-9]/g, "-"),
      folder: "a/folder/in-a-folder/".repeat(5) + "end",
    },
    last: { ...failed, failed: "address_refused" },
  },
};

test.beforeEach(async ({ page }) => {
  await page.clock.install({ time: new Date(backupsNow) });
});

for (const [state, copies] of Object.entries(states)) {
  test(`the card stands in its lines on every width, ${state}`, async ({ shellPage: page }) => {
    await mockBackups(page, { copies });
    for (const size of sizes) {
      const label = `${size.width}`;
      await page.setViewportSize(size);
      await page.goto("/backups");
      await expect(card(page)).toBeVisible();
      expect(await page.evaluate(() => document.documentElement.scrollWidth), label).toBeLessThanOrEqual(size.width);
      expect(await cutOff(card(page)), label).toEqual([]);
      // It begins and ends where the parts above and below it do.
      const parts = page.locator(".backup-list, .care-section[aria-labelledby=backup-copies]");
      expect([(await edges(parts, "left")).length, (await edges(parts, "right")).length], label).toEqual([1, 1]);
      // Its parts begin on one line.
      expect(await edges(card(page).locator(":scope > *, .copies-ways > button:first-child"), "left"), label).toHaveLength(1);
    }
  });
}

test("a storage is set up: the test says what is wrong, and the first copy goes", async ({ shellPage: page }) => {
  const server = await mockBackups(page);
  await page.goto("/backups");
  await expect(card(page)).toContainText("It is then still there when this server is lost.");
  await card(page).getByRole("button", { name: "Set up" }).click();
  const dialog = page.getByRole("dialog", { name: "Copies away from this server" });
  const button = (name: string) => dialog.getByRole("button", { name, exact: true });
  await expect(button("Test")).toBeDisabled();
  await dialog.getByLabel("Address").fill("https://s3.eu-central-1.amazonaws.com");
  await dialog.getByLabel("Bucket", { exact: true }).fill("shop-backups");
  await dialog.getByLabel("Folder in the bucket").fill("db1");
  await dialog.getByLabel("Access key ID").fill("AKIAEXAMPLE");
  await dialog.getByLabel("Secret access key").fill("not the secret");

  server.answer = () => ({
    status: 409,
    json: { error: { code: "conflict", message: "The place for the copies did not pass the test.", fields: { place: "key_refused" } } },
  });
  await page.keyboard.press("Enter");
  await expect(dialog.getByRole("alert")).toHaveText("The storage does not accept this key. Look at both halves of it.");
  await dialog.getByLabel("Secret access key").fill("the secret");
  server.answer = () => ({ json: { ok: true } });
  await button("Test").click();

  await expect(dialog).toContainText("Redgres can write, read and delete at shop-backups at https://s3.eu-central-1.amazonaws.com, folder db1.");
  await dialog.getByLabel("Password for the copies").fill(filePassword);
  await dialog.getByLabel("The same once more").fill("correct horse");
  await dialog.getByLabel("Your Redgres password").fill(password);
  await dialog.getByLabel("I have saved it somewhere else").check();
  await expect(button("Turn on")).toBeDisabled();
  await dialog.getByLabel("The same once more").fill(filePassword);
  await dialog.getByLabel("I have saved it somewhere else").uncheck();
  await expect(button("Turn on")).toBeDisabled();
  await dialog.getByLabel("I have saved it somewhere else").check();
  await dialog.getByLabel("Keep copies there for").selectOption("90 days");

  const on = { ...copiesToStorage, keep_days: 90, last: null, good: null };
  server.answer = () => ({ json: { copies: on } });
  await button("Turn on").click();
  await expect(dialog).toHaveCount(0);
  await expect(card(page).getByRole("status")).toContainText("is on its way");
  await expect(card(page)).toContainText("The newest of each of the last 90 days");
  await expect(card(page).getByRole("button", { name: "Copy now" })).toHaveAttribute("aria-disabled", "true");
  const put = server.sent.find(({ method }) => method === "PUT")!;
  expect(put.path).toBe("/copies");
  expect(put.body).toEqual({
    place: {
      kind: "s3",
      address: "https://s3.eu-central-1.amazonaws.com",
      folder: "db1",
      region: "",
      bucket: "shop-backups",
      user: "",
      sign_in: "key",
      host_key: "",
      key_id: "AKIAEXAMPLE",
      secret: "the secret",
    },
    file_password: filePassword,
    keep_days: 90,
    after_own: false,
    owner_password: password,
  });

  const there = { ...sentLastNight, backup_id: backups[0].id, backup_at: backups[0].made_at, ended_at: "2026-12-25T14:12:30Z" };
  server.body.copies = { ...on, last: there, good: there };
  await page.clock.runFor(10_000);
  await expect(card(page).getByRole("status")).toContainText("Last copy: today, 14:12");
  // Nothing of what was typed is left anywhere.
  const kept = await page.evaluate(() => JSON.stringify([{ ...localStorage }, { ...sessionStorage }, location.href]) + document.body.innerHTML);
  for (const secret of ["the secret", "AKIAEXAMPLE", filePassword, password]) {
    expect(kept.includes(secret), secret).toBe(false);
  }
});

test("a server with SFTP is set up with the keyboard alone: its key is looked at first", async ({ shellPage: page }) => {
  const server = await mockBackups(page);
  let accepted = false;
  server.answer = (path) => {
    if (path === "/copies/key") {
      return { json: { key: publicKey } };
    }
    if (!accepted) {
      accepted = true;
      return {
        status: 409,
        json: { error: { code: "conflict", message: "", fields: { place: "host_key_new", host_key: hostKey.line, fingerprint: hostKey.fingerprint } } },
      };
    }
    return { json: { ok: true } };
  };
  await page.goto("/backups");
  await card(page).getByRole("button", { name: "Set up" }).focus();
  await page.keyboard.press("Enter");
  const dialog = page.getByRole("dialog", { name: "Copies away from this server" });
  await dialog.getByRole("radio", { name: "Storage with S3" }).focus();
  await page.keyboard.press("ArrowDown");
  await expect(dialog.getByRole("radio", { name: "Server with SFTP" })).toBeChecked();
  await expect(dialog.getByText(publicKey)).toBeVisible();
  for (const [label, words] of [
    ["Address", "u123456.your-storagebox.de:23"],
    ["User", "u123456"],
  ]) {
    await page.keyboard.press("Tab");
    await expect(dialog.getByLabel(label, { exact: true })).toBeFocused();
    await page.keyboard.type(words);
  }
  await page.keyboard.press("Enter");
  await expect(dialog).toContainText("Look first whether it is the right one.");
  await expect(dialog).toContainText(hostKey.fingerprint);
  await expect(dialog.getByRole("button", { name: "Test" })).toBeDisabled();
  // The question is below the fold of a small window, and has the focus.
  await expect(dialog.getByLabel("I compared it, and this is my server")).toBeFocused();
  await expect(dialog.getByText(hostKey.fingerprint)).toBeInViewport({ ratio: 1 });
  await page.keyboard.press("Space");
  await dialog.getByLabel("User").focus();
  await page.keyboard.press("Enter");
  await expect(dialog.getByRole("button", { name: "Turn on" })).toBeVisible();
  expect(server.sent.at(-1)).toMatchObject({ method: "POST", path: "/copies/test", body: { place: { kind: "sftp", sign_in: "key", host_key: hostKey.line } } });
  // The second step takes the keys once it has the focus.
  await expect(dialog.locator(":focus")).toHaveCount(1);
  await page.keyboard.press("Escape");
  await page.getByRole("button", { name: "Discard" }).click();
  await expect(dialog).toHaveCount(0);
  await expect(card(page).getByRole("button", { name: "Set up" })).toBeFocused();
});

for (const size of sizes) {
  test(`every window of the copies fits ${size.width} by ${size.height}, with its button in reach`, async ({ shellPage: page }) => {
    const server = await mockBackups(page, { copies: copiesToServer });
    server.answer = (path) =>
      path === "/copies/key"
        ? { json: { key: publicKey } }
        : {
            status: 409,
            json: { error: { code: "conflict", message: "", fields: { place: "host_key_changed", host_key: hostKey.line, fingerprint: hostKey.fingerprint } } },
          };
    await page.setViewportSize(size);
    await page.goto("/backups");
    const fits = async (dialog: Locator, label: string) => {
      expect(await dialog.evaluate((box) => box.scrollWidth - box.clientWidth), label).toBeLessThanOrEqual(0);
      expect(await cutOff(dialog), label).toEqual([]);
      const fields = dialog.locator("input:not([type=radio], [type=checkbox]), select");
      expect([(await edges(fields, "left")).length, (await edges(fields, "right")).length], label).toEqual([1, 1]);
      const last = dialog.locator(".form-buttons > button").last();
      await last.scrollIntoViewIfNeeded();
      await expect(last, label).toBeInViewport({ ratio: 1 });
    };
    for (const [title, opener] of [
      ["Where the copies go", "Change the place"],
      ["How the copies are kept", "Change how they are kept"],
      ["Send no more copies?", "Turn off"],
    ]) {
      await card(page).getByRole("button", { name: opener }).click();
      const dialog = page.getByRole("dialog", { name: title });
      await dialog.getByLabel("Your Redgres password").fill(password);
      if (opener === "Change how they are kept") {
        await dialog.getByLabel("New password for the copies").fill(filePassword);
      }
      if (opener === "Change the place") {
        await expect(dialog.getByText(publicKey)).toBeVisible();
        await dialog.getByRole("button", { name: "Save" }).click();
        await expect(dialog).toContainText(hostKey.fingerprint);
      }
      await fits(dialog, title);
      await dialog.getByRole("button", { name: "Cancel" }).click();
      if (opener === "Change how they are kept") {
        await page.getByRole("button", { name: "Discard" }).click();
      }
      await expect(dialog).toHaveCount(0);
    }

    server.body.copies = noCopies;
    server.answer = () => ({ json: { ok: true } });
    await page.reload();
    await card(page).getByRole("button", { name: "Set up" }).click();
    const dialog = page.getByRole("dialog", { name: "Copies away from this server" });
    await fits(dialog, "the first step");
    for (const [label, words] of [
      ["Address", "s3.example.com"],
      ["Bucket", "shop-backups"],
      ["Access key ID", "a"],
      ["Secret access key", "b"],
    ]) {
      await dialog.getByLabel(label, { exact: true }).fill(words);
    }
    await dialog.getByRole("button", { name: "Test" }).click();
    await expect(dialog.getByRole("button", { name: "Turn on" })).toBeVisible();
    await fits(dialog, "the second step");
  });
}

test("without encryption no secret is asked for", async ({ shellPage: page }) => {
  await mockBackups(page);
  await openSetupAddress(page, "/backups");
  await card(page).getByRole("button", { name: "Set up" }).click();
  const dialog = page.getByRole("dialog");
  await expect(dialog.locator("input")).toHaveCount(0);
  await expect(dialog.getByRole("button", { name: "Test" })).toHaveCount(0);
});

test.describe("on a phone", () => {
  test.use({ hasTouch: true, viewport: { width: 360, height: 800 } });

  test("every button of the card is large enough to press", async ({ shellPage: page }) => {
    await mockBackups(page, { copies: { ...copiesToStorage, last: failed } });
    await page.goto("/backups");
    await expect(card(page).getByRole("button", { name: "Copy now" })).toBeVisible();
    for (const button of await card(page).locator("button:not(.link-button)").all()) {
      expect((await button.boundingBox())!.height, (await button.textContent()) ?? "").toBeGreaterThanOrEqual(44);
    }
  });
});

test("Overview says that no copy is outside, and leads to the page", async ({ shellPage: page }) => {
  let status = statusWith([{ id: "copy", level: "note", since: "2026-12-24T02:30:00Z", params: { reason: "none" } }]);
  await mockBackups(page);
  await page.route(/\/api\/v1\/status(\?.*)?$/, (route) => route.fulfill({ json: status }));
  await page.setViewportSize({ width: 360, height: 800 });
  await page.goto("/");
  const line = page.getByRole("main").getByText(/^No copies of the backups leave this server by themselves,/);
  await expect(line).toBeVisible();
  await expect(page.getByRole("button", { name: "Health: Healthy. Open Overview" })).toBeVisible();
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(360);
  await page.getByRole("main").getByRole("button", { name: "Backup and restore" }).click();
  await expect(page).toHaveURL(/\/backups$/);
  await expect(card(page)).toBeVisible();
  status = statusWith([]);
  await page.goto("/");
  await expect(page.getByLabel("Redis: Reachable")).toBeVisible();
  await expect(line).toHaveCount(0);
});
