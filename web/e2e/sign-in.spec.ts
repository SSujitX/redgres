import { sessionWith, test, expect } from "./e2e-fixtures";
import type { Page } from "@playwright/test";

const viewports = [
  { width: 360, height: 800 },
  { width: 768, height: 1024 },
  { width: 1280, height: 800 },
] as const;

const key = "JBSWY3DPEHPK3PXPJBSWY3DPEHPK3PXP";
/** What the server makes of the address with that key. */
const start = {
  key,
  address: `otpauth://totp/Redgres:owner@console.example.com?issuer=Redgres&secret=${key}`,
  qr: (
    "11111110011010111110011000010001001111111 10000010111011000011100101111001101000001 " +
    "10111010011101100111100110111010001011101 10111010000111110111100001110111001011101 " +
    "10111010100011110111000100010101001011101 10000010000101000011101101011011001000001 " +
    "11111110101010101010101010101010101111111 00000000000001001111011011010111100000000 " +
    "10101010010011101101110111100111100010010 00100101011100011110111010001100011000100 " +
    "00011111000000011110111010001000101111011 11010000100110111110011111111110010000010 " +
    "11111111001110001101110011001111111001000 00010100011001010111010111111101100001001 " +
    "10000110011111110000111011100110111100011 00001001100000000101010101000110000010000 " +
    "01101111000111011000000011001111111100111 10100001111100110110011111001100101001001 " +
    "10001111111100101010011000100110110110011 01001100000011001111011111011110011101000 " +
    "01000111110101001011100110001000111111011 01011100110011011110111000001010101001011 " +
    "10100011010100110100011001001100011100111 00010101011000100110110111110110110100001 " +
    "10101111010111000101010010010101011000111 11101100000111000100000011101010011000010 " +
    "00000011110101110110010000100100100000111 01111101010111101110011111001101010100000 " +
    "11011011100011111100010001010101111001011 01100100010011010111110111000101100001011 " +
    "10000110011110111010111010000100111100111 01011000110100010101011101110101010100000 " +
    "10110111010100001001000101011100111110011 00000000100110111001111001101110100010111 " +
    "11111110000111010100001010000101101011111 10000010010011010000110111100110100010011 " +
    "10111010100101000000000010000000111111110 10111010011011101100011011001110100111111 " +
    "10111010101111110110000011100001100111011 10000010011001110001111111011101110101010 " +
    "11111110110111111001010111001101110011011"
  ).split(" "),
};
const codes = [
  "k7qd-3fzm-t9xw-h2ap",
  "p4mc-8ryn-e6sb-w3gu",
  "z9ht-2vka-n5jd-q8fx",
  "c6wb-7gpe-m3ru-y4tz",
  "s2nx-9dqh-a8kv-j5fc",
  "u5ej-4tzr-g7mw-b9pn",
  "f8ya-6csk-x2qd-v3hm",
  "r3gp-5wnt-d9eu-z6kb",
  "h7vf-2jxc-q4ya-s8wr",
  "m9td-3bku-p6zg-e5nx",
];
const wrongCode = { error: { code: "code_wrong", message: "This code does not fit. Each code works once, and for about a minute." } };

async function fits(page: Page) {
  expect(await page.evaluate(() => document.documentElement.scrollWidth - window.innerWidth)).toBeLessThanOrEqual(0);
}

test.describe("the code after the password", () => {
  async function toTheCode(page: Page, codeAnswers: { status: number; json: unknown }[]) {
    let signedIn = false;
    await page.route("**/api/v1/session", (route) =>
      signedIn ? route.fallback() : route.fulfill({ status: 401, json: { error: { code: "unauthorized", message: "" } } }),
    );
    await page.route("**/api/v1/auth/login", (route) => route.fulfill({ json: { step: "code" } }));
    await page.route("**/api/v1/auth/login/code", async (route) => {
      const answer = codeAnswers.shift()!;
      signedIn = answer.status === 200;
      await route.fulfill(answer);
    });
    await page.goto("/");
    await page.getByLabel("Username").fill("owner");
    await page.getByLabel("Password", { exact: true }).fill("the right one");
    await page.getByRole("button", { name: "Sign in" }).click();
    await expect(page.getByRole("heading", { name: "Enter your code" })).toBeVisible();
  }

  for (const viewport of viewports) {
    test(`fits ${viewport.width}x${viewport.height}, and opens the console`, async ({ shellPage: page }) => {
      await page.setViewportSize(viewport);
      await toTheCode(page, [
        { status: 401, json: wrongCode },
        { status: 200, json: { owner: { username: "owner" }, csrf_token: "c".repeat(64) } },
      ]);
      const field = page.getByLabel("Code from your app");
      await expect(field).toBeFocused();
      await fits(page);
      await field.fill("111111");
      await field.press("Enter");
      await expect(page.getByRole("alert")).toContainText("This code does not fit.");
      await expect(field).toBeFocused();
      await expect(field).toHaveValue("");
      await fits(page);
      await page.getByRole("button", { name: "Phone gone? Use a recovery code" }).click();
      await page.getByLabel("Recovery code").fill(codes[0]);
      await page.getByRole("button", { name: "Sign in" }).click();
      await expect(page.getByRole("button", { name: "owner" })).toBeVisible();
    });
  }
});

test("a session that another sign-in ended says when and from where", async ({ shellPage: page }) => {
  await page.route("**/api/v1/status**", (route) =>
    route.fulfill({
      status: 401,
      json: { error: { code: "unauthorized", message: "", fields: { reason: "signed_in_elsewhere", at: "2026-08-25T18:10:00Z", address: "203.0.113.7" } } },
    }),
  );
  await page.goto("/");
  await expect(page.getByLabel("Username")).toBeVisible();
  await expect(page.getByRole("alert")).toContainText(/^Somebody signed in from 203\.0\.113\.7 and that ended your session, 25 Aug/);
});

test("the last sign-in stands above the recent audit events, and a known password above everything", async ({ shellPage: page }) => {
  await page.setViewportSize(viewports[0]);
  const before = { at: "2026-08-25T18:10:00Z", address: "2001:db8:1234:5678:9abc:def0:1234:5678", failed: 3, had_password: 1 };
  await page.route("**/api/v1/session", (route) => route.fulfill({ json: sessionWith({ sign_in: before }) }));
  await page.goto("/");
  await expect(page.getByText(/^Last sign-in: 25 Aug.*, 3 failed since then\./)).toBeVisible();
  await fits(page);
  await page.getByRole("button", { name: "change your password" }).click();
  await expect(page.getByRole("dialog", { name: "Change password" })).toBeVisible();
});

for (const viewport of viewports) {
  test(`the second step is turned on at ${viewport.width}x${viewport.height}`, { tag: "@browsers" }, async ({ shellPage: page }) => {
    await page.setViewportSize(viewport);
    await page.route("**/api/v1/auth/two-step/start", (route) => route.fulfill({ json: start }));
    await page.route("**/api/v1/auth/two-step/on", (route) => route.fulfill({ json: { recovery_codes: codes } }));
    await page.goto("/settings");
    await page.getByRole("region", { name: "Your sign-in" }).getByRole("button", { name: "Turn on" }).click();
    const dialog = page.getByRole("dialog");
    await expect(dialog.getByLabel("Your Redgres password")).toBeFocused();
    await page.keyboard.type("secret");
    await page.keyboard.press("Enter");

    const picture = dialog.getByRole("img", { name: "QR code with the key for your app" });
    await expect(picture).toBeVisible();
    await expect(dialog.getByLabel("Code from your app")).toBeFocused();
    // A square on white, also in the dark theme: an app reads dark on light only. The dialog may still open.
    const [wide, high, ground] = await picture.evaluate((node) => {
      const box = node.getBoundingClientRect();
      return [Math.round(box.width), Math.round(box.height), getComputedStyle(node.querySelector("rect")!).fill];
    });
    expect([high, ground]).toEqual([wide, "rgb(255, 255, 255)"]);
    await fits(page);
    await page.keyboard.type("123456");
    await page.keyboard.press("Enter");

    await expect(dialog.getByRole("listitem")).toHaveText(codes);
    // Two columns, and no code wraps.
    const boxes = await dialog
      .getByRole("listitem")
      .evaluateAll((items) => items.map((item) => [item.scrollWidth <= item.clientWidth, Math.round(item.getBoundingClientRect().height)]));
    expect(boxes.every(([whole, height]) => whole && height === boxes[0][1])).toBe(true);
    await fits(page);
    await page.keyboard.press("Escape");
    await expect(page.getByRole("dialog", { name: "Close without keeping it?" })).toBeVisible();
    await page.getByRole("button", { name: "Back to the codes" }).click();
    const saved = page.waitForEvent("download");
    await dialog.getByRole("button", { name: "Save as a file" }).click();
    expect((await saved).suggestedFilename()).toBe("redgres-recovery-codes.txt");
    await dialog.getByRole("button", { name: "Done" }).click();
    await expect(page.getByRole("dialog")).toHaveCount(0);
  });
}

test("Escape closes a dialog also in the moment in which it takes the place of another one", { tag: "@browsers" }, async ({ shellPage: page }) => {
  await page.route("**/api/v1/auth/two-step/start", (route) => route.fulfill({ json: start }));
  await page.goto("/settings");
  await page.getByRole("region", { name: "Your sign-in" }).getByRole("button", { name: "Turn on" }).click();
  await expect(page.getByLabel("Your Redgres password")).toBeFocused();
  await page.evaluate(() => {
    new MutationObserver((_, observer) => {
      if (document.querySelector(".app-key")) {
        observer.disconnect();
        document.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape" }));
      }
    }).observe(document.body, { childList: true, subtree: true });
  });
  await page.keyboard.type("secret");
  await page.keyboard.press("Enter");
  await expect(page.getByRole("dialog")).toHaveCount(0);
  await expect(page.getByRole("button", { name: "Turn on" })).toBeFocused();
});

test("a saved password asks for the owner password again, and then shows by itself", { tag: "@browsers" }, async ({ shellPage: page }) => {
  let proved = false;
  let asked = 0;
  await page.route("**/api/v1/tools/pgadmin/credentials/reveal", (route) => {
    asked += 1;
    return proved
      ? route.fulfill({ json: { email: "owner@example.com", password: "kept-in-the-vault" } })
      : route.fulfill({ status: 403, json: { error: { code: "password_needed", message: "Type your password again." } } });
  });
  await page.route("**/api/v1/auth/confirm", (route) => {
    proved = route.request().postDataJSON().owner_password === "secret";
    return proved
      ? route.fulfill({ status: 204 })
      : route.fulfill({ status: 403, json: { error: { code: "reauth_required", message: "The password is wrong." } } });
  });
  await page.route("**/api/v1/session", (route) =>
    route.fulfill({ json: sessionWith({ tool_links: { pgadmin: "https://pgadmin.example.com" }, expert_tools: { pgadmin_login: true } }) }),
  );
  await page.goto("/postgres/pgadmin");
  await page.getByRole("button", { name: "Reveal login" }).click();
  const question = page.getByRole("dialog", { name: "Type your password again" });
  await expect(question.getByLabel("Your Redgres password")).toBeFocused();
  await page.keyboard.type("wrong");
  await page.keyboard.press("Enter");
  await expect(question.getByRole("alert")).toContainText("The password is wrong.");
  await page.keyboard.type("secret");
  await page.keyboard.press("Enter");
  await expect(page.getByText("owner@example.com")).toBeVisible();
  await expect(question).toHaveCount(0);
  expect(asked).toBe(2);
});
